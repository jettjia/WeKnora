package ontology

// 决策分叉:从治理审计的行动类决策(kg.action)一键创建沙盘世界。
// 语义:审计里只有行动名与运行结果,没有参数快照,所以分叉只负责"回到当时的
// 决策点"——克隆世界 + 分叉基线检查点 + 预选行动;参数由用户在沙盘里自行给出,
// 试出与真实执行不同的替代方案。全程仅写 simulation_*,源库零写入。

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// CreateWorldFromDecision 从行动类决策创建沙盘世界并保存"分叉基线 T0"检查点。
// 返回世界与预选行动(前端据此打开行动对话框)。
func (e *Engine) CreateWorldFromDecision(ctx context.Context, tenantID uint64, userID, auditID, name string) (*SimulationWorld, *Action, error) {
	var a AuditLog
	if err := e.repo.DB().WithContext(ctx).Where("tenant_id = ? AND id = ?", tenantID, auditID).First(&a).Error; err != nil {
		return nil, nil, ErrNotFound
	}
	if a.Action != "kg.action" {
		return nil, nil, fmt.Errorf("只有行动类决策(kg.action)可以分叉到沙盘,该决策类型是 %s", a.Action)
	}
	actionName := strings.TrimPrefix(a.Target, "action:")
	if actionName == "" || actionName == a.Target {
		return nil, nil, fmt.Errorf("决策缺少行动目标,无法分叉")
	}
	act, domainID, err := e.sandboxActionByName(ctx, tenantID, actionName)
	if err != nil {
		return nil, nil, err
	}
	if name == "" {
		name = fmt.Sprintf("分叉·%s-%s", actionName, time.Now().Format("0102-1504"))
	}
	w, err := e.CreateWorld(ctx, tenantID, userID, domainID, name, nil)
	if err != nil {
		return nil, nil, err
	}
	if _, err := e.SaveCheckpoint(ctx, tenantID, userID, w.ID, "分叉基线 T0"); err != nil {
		return nil, nil, err
	}
	e.sandboxAudit(ctx, tenantID, userID, AuditSandboxCreate, "sandbox:"+w.ID,
		map[string]any{"from_decision": auditID, "action": actionName, "domain": domainID})
	return w, act, nil
}

// sandboxActionByName 按名称在租户全部域内解析已发布行动(审计只存名字)。
func (e *Engine) sandboxActionByName(ctx context.Context, tenantID uint64, name string) (*Action, string, error) {
	doms, err := e.repo.ListDomains(ctx, tenantID)
	if err != nil {
		return nil, "", err
	}
	for _, d := range doms {
		acts, _ := e.repo.ListActions(ctx, tenantID, d.ID)
		for i := range acts {
			if acts[i].Name == name && acts[i].Status == ObjectPublished {
				return &acts[i], d.ID, nil
			}
		}
	}
	return nil, "", fmt.Errorf("决策引用的行动「%s」不存在或未发布,无法分叉", name)
}
