package ontology

// 假设注入(what-if):直接修改克隆实体的属性值,再由既有规则/传播机制推演后果。
// 红线与行动施加一致:只写 simulation_* 克隆态;掩码列拒绝修改,推演态不得成为脱敏绕道。

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
)

// hypothesisActionID 是假设注入在 simulation_effects.action_id 里的占位来源,
// 传播图据此渲染"假设注入"节点而不是空标签行动。
const hypothesisActionID = "hypothesis"

// ApplyHypothesis 假设注入:变更合入克隆实体 attrs 并写一条 L1 效果进因果链,
// 随后全量重算态势/KPI,让既有规则立即评估"假设成立后"的世界。
func (e *Engine) ApplyHypothesis(ctx context.Context, tenantID uint64, userID, worldID, entityID string, changes map[string]any) (*SandboxApplyResult, error) {
	w, err := e.getWorld(ctx, tenantID, worldID)
	if err != nil {
		return nil, err
	}
	if err := e.sandboxGate(ctx, tenantID, userID, w.DomainID, GrantEditor); err != nil {
		return nil, err
	}
	if w.Status != WorldActive {
		return nil, fmt.Errorf("世界已归档,不能注入假设")
	}
	if len(changes) == 0 {
		return nil, fmt.Errorf("没有提供任何假设变更")
	}
	if len(changes) > 10 {
		return nil, fmt.Errorf("单次假设注入最多 10 个字段")
	}
	ent := &SimulationEntity{}
	if err := e.repo.DB().WithContext(ctx).Where("world_id = ? AND id = ?", w.ID, entityID).First(ent).Error; err != nil {
		return nil, ErrNotFound
	}
	maskedKeys := e.sandboxMaskedKeysForObject(ctx, tenantID, w.DomainID, ent.ObjectName)
	for k := range changes {
		if maskedKeys[strings.ToLower(strings.TrimSpace(k))] {
			return nil, fmt.Errorf("字段「%s」是脱敏列:假设注入禁止修改掩码属性,否则推演态会成为脱敏绕道", k)
		}
	}
	attrs := map[string]any{}
	_ = json.Unmarshal(ent.Attrs, &attrs)
	before := map[string]any{}
	after := map[string]any{}
	for k, v := range changes {
		key := strings.TrimSpace(k)
		before[key] = numOrString(fmtVal(attrs[key]))
		after[key] = numOrString(fmtVal(v))
		attrs[key] = after[key]
	}
	aJ, _ := json.Marshal(attrs)
	if err := e.repo.DB().WithContext(ctx).Model(&SimulationEntity{}).Where("id = ?", ent.ID).
		Updates(map[string]any{"attrs": types.JSON(aJ), "updated_at": time.Now()}).Error; err != nil {
		return nil, err
	}
	desc := fmt.Sprintf("假设注入「%s」: %s", ent.Label, changesSummary(before, after))
	refs := map[string]any{"object": ent.ObjectName, "entityKey": ent.EntityKey}
	detail := map[string]any{"hypothesis": true, "desc": desc}
	res := &SandboxApplyResult{ActionID: hypothesisActionID, Tick: w.Tick,
		Effects: []map[string]any{{"entityId": ent.ID, "refs": refs, "before": before, "after": after, "detail": detail}},
		Observation: []string{desc}}
	refsJ, _ := json.Marshal(refs)
	beforeJ, _ := json.Marshal(before)
	afterJ, _ := json.Marshal(after)
	detailJ, _ := json.Marshal(detail)
	e.sandboxEffectRaw(ctx, w, w.Tick, EffectL1, hypothesisActionID, "", refsJ, beforeJ, afterJ, detailJ)
	e.sandboxRecompute(ctx, w)
	e.sandboxAudit(ctx, tenantID, userID, AuditSandboxHypothesis, "sandbox:"+w.ID,
		map[string]any{"entity": ent.EntityKey, "object": ent.ObjectName, "changes": changes})
	return res, nil
}

// sandboxMaskedKeysForObject 指定对象的全部掩码键(物理列名 + 业务属性名,小写)。
// 假设注入的两个入口键都要拦:克隆 attrs 键是物理列,而 UI/调用方可能传业务属性名。
func (e *Engine) sandboxMaskedKeysForObject(ctx context.Context, tenantID uint64, domainID, objectName string) map[string]bool {
	out := map[string]bool{}
	objs, _ := e.repo.ListObjects(ctx, tenantID, domainID)
	for _, o := range objs {
		if !strings.EqualFold(o.Name, objectName) {
			continue
		}
		attrs, _ := e.repo.ListAttributes(ctx, tenantID, o.ID)
		for _, a := range attrs {
			if a.Mask == "" || strings.TrimSpace(a.Bind) == "" {
				continue
			}
			parts := strings.SplitN(a.Bind, ".", 3)
			if len(parts) == 3 {
				out[strings.ToLower(parts[2])] = true
			}
			out[strings.ToLower(a.Name)] = true
		}
	}
	return out
}

// changesSummary 生成"col: old → new"的稳定排序摘要(审计/效果复用同一条)。
func changesSummary(before, after map[string]any) string {
	keys := make([]string, 0, len(after))
	for k := range after {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s: %v → %v", k, before[k], after[k]))
	}
	return strings.Join(parts, "; ")
}
