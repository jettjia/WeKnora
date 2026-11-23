package ontology

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// 自愈节奏与生产退避无关:测试把 30s/2min/10min 换成毫秒级,
// 只验证"degraded 后自动跟到恢复/耗尽"的机制本身。
func fastProjectionRetryDelay(t *testing.T) {
	t.Helper()
	original := projectionRetryDelay
	projectionRetryDelay = func(int) time.Duration { return 2 * time.Millisecond }
	t.Cleanup(func() { projectionRetryDelay = original })
}

func auditActionExists(t *testing.T, e *Engine, action string) bool {
	t.Helper()
	var count int64
	require.NoError(t, e.repo.db.WithContext(context.Background()).
		Model(&AuditLog{}).Where("action = ?", action).Count(&count).Error)
	return count > 0
}

// 发布遇到引擎 503 → degraded → 自动重试在引擎恢复后跟到 synced,
// 并留下 projection.auto_recovered 审计。
func TestProjectionAutoRetryRecoversWhenEngineReturns(t *testing.T) {
	fastProjectionRetryDelay(t)
	ctx := context.Background()
	fake := &projectionFake{fail: true}
	e := newProjectionTestEngine(t, fake)
	deliveryObject(t, e)
	deliveryPublish(t, e)

	state, err := e.ProjectionStatus(ctx, 7)
	require.NoError(t, err)
	require.Equal(t, "degraded", state.Status, "发布在引擎不可用时降级并武装自愈")

	// 尽快放开故障开关:无论第一次自动重试命中前还是命中后放开,
	// 接下来的自动轮次都应把投影跟到 synced——全程没有任何手工 retry。
	require.Eventually(t, func() bool {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		fake.fail = false
		return true
	}, 2*time.Second, 5*time.Millisecond)

	// 窗口 20s(工程债②):5s 窗在整包回归的高负载下会假红(实测 6.16s 超窗),
	// 误导判断;轮询本身 10ms,窗口只放大容忍上限,快路径不变。
	require.Eventually(t, func() bool {
		st, err := e.ProjectionStatus(ctx, 7)
		return err == nil && st != nil && st.Status == "synced"
	}, 20*time.Second, 10*time.Millisecond, "自愈循环应把投影跟到 synced")

	// 审计写在状态确认之后落库,同样以轮询等待自愈循环收尾。
	require.Eventually(t, func() bool {
		return auditActionExists(t, e, AuditProjectionAutoRecovered)
	}, 20*time.Second, 10*time.Millisecond, "恢复成功应留 projection.auto_recovered 审计")
}

// 引擎持续不可用:3 次退避重试全部失败后停止,状态保持 degraded 可见,
// 并留下 projection.auto_retry_exhausted 审计供失败率统计。
func TestProjectionAutoRetryExhaustsAndStaysDegraded(t *testing.T) {
	fastProjectionRetryDelay(t)
	ctx := context.Background()
	fake := &projectionFake{fail: true}
	e := newProjectionTestEngine(t, fake)
	deliveryObject(t, e)
	deliveryPublish(t, e)

	require.Eventually(t, func() bool {
		return auditActionExists(t, e, AuditProjectionAutoRetryExhausted)
	}, 5*time.Second, 10*time.Millisecond, "退避耗尽后应落 exhausted 审计")

	state, err := e.ProjectionStatus(ctx, 7)
	require.NoError(t, err)
	require.Equal(t, "degraded", state.Status, "耗尽后保持 degraded,等待人工介入")
	require.True(t, auditActionExists(t, e, AuditProjectionAutoRetryExhausted))
}

// 同一租户重复 degraded 不叠加并发调度循环:活跃循环存在时,后续调度被
// 单飞去重;循环退出后允许再次武装。用可阻塞的退避注入把"活跃窗口"固定住。
func TestProjectionAutoRetrySingleFlightPerTenant(t *testing.T) {
	fake := &projectionFake{fail: true}
	e := newProjectionTestEngine(t, fake)
	deliveryObject(t, e)

	step := make(chan struct{})
	original := projectionRetryDelay
	projectionRetryDelay = func(int) time.Duration { <-step; return time.Millisecond }
	t.Cleanup(func() { projectionRetryDelay = original })

	require.True(t, e.scheduleProjectionRetry(7), "首个调度应派发循环")
	require.False(t, e.scheduleProjectionRetry(7), "活跃循环期间重复调度应被去重")

	close(step) // 放行循环:三次退避重试全部失败后退出
	require.Eventually(t, func() bool {
		e.projectionRetryMu.Lock()
		defer e.projectionRetryMu.Unlock()
		return !e.projectionRetryActive[7]
	}, 5*time.Second, 5*time.Millisecond, "退避耗尽后循环应退出并清理标记")
	require.True(t, auditActionExists(t, e, AuditProjectionAutoRetryExhausted))
}
