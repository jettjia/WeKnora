package ontology

import (
	"context"
	"time"

	"github.com/Tencent/WeKnora/internal/logger"
)

// 投影降级自愈：syncProjection 以 degraded 收场后自动重试,指数退避
// 30s/2min/10min,共 3 次。手工 POST /projection/retry 保留;进程重启另有
// StartupReproject 兜底。多副本部署时 sync_attempt_id 的 claim 防重复同步,
// 本调度器只负责让"某一个进程"持续跟到恢复为止。
var projectionRetryBackoff = []time.Duration{30 * time.Second, 2 * time.Minute, 10 * time.Minute}

// projectionRetryDelay 是退避时长的注入缝:生产按表取值,测试替换成毫秒级,
// 避免单测真睡。attempt 从 0 起。
var projectionRetryDelay = func(attempt int) time.Duration {
	if attempt >= 0 && attempt < len(projectionRetryBackoff) {
		return projectionRetryBackoff[attempt]
	}
	return time.Second
}

// scheduleProjectionRetry 为该租户武装一轮自愈。同一租户同一时刻最多一个
// 调度循环;新一轮 degraded 到来时若上一轮还在跑,由循环自身基于最新状态续命,
// 不叠加并发重试。返回值表示是否真正派发了新循环(单飞去重)。
func (e *Engine) scheduleProjectionRetry(tenantID uint64) bool {
	e.projectionRetryMu.Lock()
	if e.projectionRetryActive == nil {
		e.projectionRetryActive = map[uint64]bool{}
	}
	if e.projectionRetryActive[tenantID] {
		e.projectionRetryMu.Unlock()
		return false
	}
	e.projectionRetryActive[tenantID] = true
	e.projectionRetryMu.Unlock()
	go e.runProjectionRetries(tenantID)
	return true
}

func (e *Engine) runProjectionRetries(tenantID uint64) {
	defer func() {
		e.projectionRetryMu.Lock()
		delete(e.projectionRetryActive, tenantID)
		e.projectionRetryMu.Unlock()
	}()
	for attempt := 0; attempt < len(projectionRetryBackoff); attempt++ {
		// 先退避再重试:刚 degraded 的瞬间不值得立刻再打一次;
		// 30s/2min/10min 让短暂抖动在第一次重试就被消化。
		time.Sleep(projectionRetryDelay(attempt))
		// 发布请求的上下文可能早已结束;自愈在独立有界上下文里执行。
		ctx, cancel := context.WithTimeout(context.WithoutCancel(context.Background()), 30*time.Second)
		state, err := e.RetryProjection(ctx, tenantID)
		if err == nil && state != nil && state.Status == "synced" {
			// 审计要在 cancel 之前写:ctx 一旦取消,审计落库会跟着失败。
			logger.Infof(ctx, "[ontology] 投影自愈成功 tenant=%d generation=%d(第 %d 次自动重试)", tenantID, state.Generation, attempt+1)
			e.audit(ctx, tenantID, "", AuditProjectionAutoRecovered, "projection", map[string]any{
				"generation": state.Generation, "attempt": attempt + 1,
			})
			cancel()
			return
		}
		code := ""
		if state != nil {
			code = state.ErrorCode
		}
		logger.Warnf(ctx, "[ontology] 投影自动重试 %d/%d 未恢复 tenant=%d code=%s err=%v",
			attempt+1, len(projectionRetryBackoff), tenantID, code, err)
		cancel()
	}
	// 退避耗尽:保持 degraded,状态对总览横幅与 /health 继续可见;落审计供失败率统计。
	ctx, cancel := context.WithTimeout(context.WithoutCancel(context.Background()), 5*time.Second)
	defer cancel()
	e.audit(ctx, tenantID, "", AuditProjectionAutoRetryExhausted, "projection", nil)
	logger.Warnf(ctx, "[ontology] 投影自愈退避耗尽,保持 degraded 等待人工介入 tenant=%d", tenantID)
}
