package ontology

// 场景预设:把"真实业务场景"固化成可一键应用的推演剧本。解析器只依赖已发布
// 模型元数据(对象/属性/行动绑定),解析不到目标时如实返回未就绪原因,不硬造。
// 应用 = 建世界(克隆态) + 排期行动事件,全部落在 simulation_*,源库零写入。

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"
)

// SandboxScenarioStep 场景剧本的一个已解析步骤。
type SandboxScenarioStep struct {
	Kind       string         `json:"kind"` // action-event
	ActionID   string         `json:"actionId,omitempty"`
	ActionName string         `json:"actionName,omitempty"`
	TickDue    int64          `json:"tickDue"`
	Deadline   bool           `json:"deadline"`
	Summary    string         `json:"summary"`
}

// SandboxScenario 场景卡(列表返回给前端选择)。
type SandboxScenario struct {
	Key           string               `json:"key"`
	Title         string               `json:"title"`
	Description   string               `json:"description"`
	Ready         bool                 `json:"ready"`
	Missing       []string             `json:"missing,omitempty"`
	Plan          []SandboxScenarioStep `json:"plan,omitempty"`
	SuggestedRule string               `json:"suggestedRule,omitempty"`
}

type sandboxRecipe struct {
	key, title, description        string
	objectKeywords                 []string // 目标对象名/属性名关键词
	actionKeywords                 []string // 行动名关键词(可选,命中优先)
	attrKeywords                   []string // 触发属性关键词(用于建议规则)
	ruleWhenValue                  string   // 建议规则阈值
	requireAttrMatch               bool     // 是否要求对象含关键词属性
}

var sandboxRecipes = []sandboxRecipe{
	{key: "inventory_shock", title: "低库存冲击生产",
		description:    "对库存类对象执行一次补货/计划行动,观察库存下降后向下游生产/需求的规则传导。",
		objectKeywords: []string{"库存", "stock", "inventory", "可用", "物料"},
		actionKeywords: []string{"采购", "补货", "计划", "申请", "生产", "purchase", "replenish", "plan"},
		attrKeywords:   []string{"库存", "stock", "可用", "数量", "qty"},
		ruleWhenValue:  "50", requireAttrMatch: false},
	{key: "equipment_overheat", title: "设备超温连锁工单",
		description:    "对设备/传感器对象执行状态变更行动,观察超阈值后工单与联动规则的传播。",
		objectKeywords: []string{"设备", "传感器", "工单", "equipment", "sensor", "work"},
		actionKeywords: []string{"工单", "维保", "状态", "检修", "更新", "work", "maintenance"},
		attrKeywords:   []string{"温度", "temperature", "振动", "vibration"},
		ruleWhenValue:  "75", requireAttrMatch: true},
	{key: "supplier_delay", title: "供应商延期冲击交付",
		description:    "对采购/订单类对象执行延期相关行动,观察缺口向生产计划与需求的传导。",
		objectKeywords: []string{"采购", "供应商", "订单", "purchase", "supplier", "order"},
		actionKeywords: []string{"采购", "供应商", "订单", "关闭", "提交", "purchase", "supplier", "order"},
		attrKeywords:   []string{"交期", "状态", "status", "date"},
		ruleWhenValue:  "", requireAttrMatch: false},
}

type sandboxResolvedAction struct {
	act        *Action
	cfg        ActionBindingConfig
	objectName string
}

// ListSandboxScenarios 解析域内可用的场景卡:每张卡给出将执行的具体步骤。
// 只读元数据 + 行动绑定配置,不触碰业务数据。
func (e *Engine) ListSandboxScenarios(ctx context.Context, tenantID uint64, userID, domainID string) ([]SandboxScenario, error) {
	if err := e.authorizeActionPrincipal(ctx, tenantID, userID, domainID, GrantViewer); err != nil {
		return nil, err
	}
	actions, err := e.sandboxPublishedRuleActions(ctx, tenantID, domainID)
	if err != nil {
		return nil, err
	}
	objAttrs := e.sandboxObjectAttrNames(ctx, tenantID, domainID)
	out := make([]SandboxScenario, 0, len(sandboxRecipes))
	for _, recipe := range sandboxRecipes {
		sc := SandboxScenario{Key: recipe.key, Title: recipe.title, Description: recipe.description, Missing: []string{}}
		act := pickRecipeAction(actions, recipe, objAttrs)
		if act == nil {
			sc.Missing = append(sc.Missing, "没有已发布且规则绑定("+recipe.objectKeywords[0]+"类)的行动")
			out = append(out, sc)
			continue
		}
		sc.Plan = append(sc.Plan, SandboxScenarioStep{Kind: "action-event", ActionID: act.act.ID,
			ActionName: act.act.Name, TickDue: 1,
			Summary: fmt.Sprintf("T+1 对「%s」执行「%s」(目标实体应用时自动定位)", act.objectName, act.act.Name)})
		if recipe.requireAttrMatch {
			hit := matchAttrKeywords(objAttrs[act.objectName], recipe.attrKeywords)
			if hit == "" {
				sc.Missing = append(sc.Missing, "目标对象缺少触发属性("+strings.Join(recipe.attrKeywords, "/")+")")
			}
		}
		if recipe.ruleWhenValue != "" {
			if hit := matchAttrKeywords(objAttrs[act.objectName], recipe.attrKeywords); hit != "" {
				sc.SuggestedRule = fmt.Sprintf("建议规则:「%s.%s」< %s 时向下游传导(在规则系统里按需创建)",
					act.objectName, hit, recipe.ruleWhenValue)
			}
		}
		sc.Ready = len(sc.Missing) == 0
		out = append(out, sc)
	}
	return out, nil
}

// ApplySandboxScenario 按场景建世界并排期步骤:世界克隆 → 从克隆实体定位目标
// 与 WHERE 参数 → 排期行动事件。参数取自克隆态,不触碰业务库。
func (e *Engine) ApplySandboxScenario(ctx context.Context, tenantID uint64, userID, domainID, key string) (*SimulationWorld, []string, error) {
	recipes := map[string]sandboxRecipe{}
	for _, r := range sandboxRecipes {
		recipes[r.key] = r
	}
	recipe, ok := recipes[key]
	if !ok {
		return nil, nil, ErrNotFound
	}
	scenarios, err := e.ListSandboxScenarios(ctx, tenantID, userID, domainID)
	if err != nil {
		return nil, nil, err
	}
	var sc *SandboxScenario
	for i := range scenarios {
		if scenarios[i].Key == key {
			sc = &scenarios[i]
			break
		}
	}
	if sc == nil || !sc.Ready {
		return nil, nil, fmt.Errorf("场景「%s」在当前域不可用", key)
	}
	w, err := e.CreateWorld(ctx, tenantID, userID, domainID,
		fmt.Sprintf("%s-%s", recipe.title, time.Now().Format("0102-1504")), nil)
	if err != nil {
		return nil, nil, err
	}
	applied := []string{}
	ents, _ := e.sandboxRawEntities(ctx, w)
	for _, step := range sc.Plan {
		if step.Kind != "action-event" {
			continue
		}
		act, cfg, ok2 := e.sandboxActionConfig(ctx, tenantID, w.DomainID, step.ActionID)
		if !ok2 {
			continue
		}
		targetName := e.sandboxActionTargetObjectName(ctx, tenantID, act)
		ent := pickEntityForAction(ents, targetName, cfg.Where)
		if ent == nil {
			applied = append(applied, fmt.Sprintf("「%s」跳过:世界内没有 %s 实体", act.Name, targetName))
			continue
		}
		params := map[string]any{}
		attrs := map[string]any{}
		_ = json.Unmarshal(ent.Attrs, &attrs)
		for _, wh := range cfg.Where {
			if v, ok2 := attrs[wh.Column]; ok2 {
				params[wh.Param] = numOrString(fmtVal(v))
			}
		}
		if _, err := e.ScheduleEvent(ctx, tenantID, userID, w.ID, act.ID, params, ent.EntityKey, step.TickDue, step.Deadline); err != nil {
			applied = append(applied, fmt.Sprintf("「%s」排期失败: %v", act.Name, err))
			continue
		}
		applied = append(applied, fmt.Sprintf("T+%d 已排期「%s」→ %s", step.TickDue, act.Name, ent.EntityKey))
	}
	e.sandboxAudit(ctx, tenantID, userID, AuditSandboxScenario, "sandbox:"+w.ID,
		map[string]any{"scenario": key, "applied": applied})
	return w, applied, nil
}

// ---- 解析辅助 ----

// sandboxPublishedRuleActions 已发布且规则绑定的行动,连带 BindingConfig 与目标对象名。
func (e *Engine) sandboxPublishedRuleActions(ctx context.Context, tenantID uint64, domainID string) ([]sandboxResolvedAction, error) {
	acts, err := e.repo.ListActions(ctx, tenantID, domainID)
	if err != nil {
		return nil, err
	}
	out := []sandboxResolvedAction{}
	for i := range acts {
		a := acts[i]
		if a.Status != ObjectPublished || a.Binding != ActionBindingRules {
			continue
		}
		cfg := ActionBindingConfig{}
		if len(a.BindingConfig) > 0 {
			if err := json.Unmarshal(a.BindingConfig, &cfg); err != nil {
				continue
			}
		}
		out = append(out, sandboxResolvedAction{act: &a, cfg: cfg,
			objectName: e.sandboxActionTargetObjectName(ctx, tenantID, &a)})
	}
	return out, nil
}

// sandboxActionConfig 单个行动的绑定配置(应用阶段复用)。
func (e *Engine) sandboxActionConfig(ctx context.Context, tenantID uint64, domainID, actionID string) (*Action, ActionBindingConfig, bool) {
	acts, err := e.repo.ListActions(ctx, tenantID, domainID)
	if err != nil {
		return nil, ActionBindingConfig{}, false
	}
	for i := range acts {
		if acts[i].ID == actionID && acts[i].Status == ObjectPublished && acts[i].Binding == ActionBindingRules {
			cfg := ActionBindingConfig{}
			if len(acts[i].BindingConfig) > 0 {
				_ = json.Unmarshal(acts[i].BindingConfig, &cfg)
			}
			return &acts[i], cfg, true
		}
	}
	return nil, ActionBindingConfig{}, false
}

// sandboxObjectAttrNames 域内对象 → 属性名清单(大小写不敏感匹配用原样)。
func (e *Engine) sandboxObjectAttrNames(ctx context.Context, tenantID uint64, domainID string) map[string][]string {
	objs, _ := e.repo.ListObjects(ctx, tenantID, domainID)
	out := map[string][]string{}
	for _, o := range objs {
		if o.Status != ObjectPublished {
			continue
		}
		attrs, _ := e.repo.ListAttributes(ctx, tenantID, o.ID)
		names := make([]string, 0, len(attrs))
		for _, a := range attrs {
			names = append(names, a.Name)
		}
		out[o.Name] = names
	}
	return out
}

// pickRecipeAction 为配方选行动:行动名/目标对象名命中关键词者优先,否则取唯一规则行动。
func pickRecipeAction(actions []sandboxResolvedAction, recipe sandboxRecipe, objAttrs map[string][]string) *sandboxResolvedAction {
	var hit, fallback *sandboxResolvedAction
	for i := range actions {
		a := actions[i]
		objHit := containsKeyword(a.objectName, recipe.objectKeywords) || attrsContain(objAttrs[a.objectName], recipe.objectKeywords)
		if !objHit {
			continue
		}
		if fallback == nil {
			fallback = &actions[i]
		}
		if containsKeyword(a.act.Name, recipe.actionKeywords) || containsKeyword(a.objectName, recipe.actionKeywords) {
			hit = &actions[i]
			break
		}
	}
	if hit != nil {
		return hit
	}
	return fallback
}

// pickEntityForAction 从克隆实体中选行动目标:优先 WHERE 列全匹配,否则该对象第一个实体。
func pickEntityForAction(ents []SimulationEntity, targetObjectName string, wheres []RuleWhere) *SimulationEntity {
	candidates := []SimulationEntity{}
	for _, ent := range ents {
		if strings.EqualFold(ent.ObjectName, targetObjectName) {
			candidates = append(candidates, ent)
		}
	}
	if len(candidates) == 0 {
		return nil
	}
	for i := range candidates {
		attrs := map[string]any{}
		_ = json.Unmarshal(candidates[i].Attrs, &attrs)
		ok := true
		for _, wh := range wheres {
			if _, exists := attrs[wh.Column]; !exists {
				ok = false
				break
			}
		}
		if ok {
			return &candidates[i]
		}
	}
	return &candidates[0]
}

func containsKeyword(s string, keywords []string) bool {
	ls := strings.ToLower(s)
	for _, kw := range keywords {
		if strings.Contains(ls, strings.ToLower(kw)) {
			return true
		}
	}
	return false
}

func attrsContain(attrs []string, keywords []string) bool {
	for _, a := range attrs {
		if containsKeyword(a, keywords) {
			return true
		}
	}
	return false
}

func matchAttrKeywords(attrs []string, keywords []string) string {
	sorted := append([]string(nil), attrs...)
	sort.Strings(sorted)
	for _, a := range sorted {
		if containsKeyword(a, keywords) {
			return a
		}
	}
	return ""
}
