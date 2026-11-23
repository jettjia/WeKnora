package ontology

// 推演沙盘(参照 OntoFlow 沙盘推演模块):把已发布本体按业务范围抽样克隆成
// 隔离世界,行动前先看清因果影响。数据放置红线:
//   - 克隆与变更只发生在 simulation_* 表(服务端),源库零写入(本文件不调用 runAction*);
//   - 出 API 的属性值按属性 mask 设置渲染,计算用原值;
//   - 世界到期由 CleanupExpiredWorlds 清理(Register 启动时触发)。
// 传播链语义: L1=行动直接效果(规则型按 BindingConfig.Effects 对克隆实体求值;
// API/MCP 型仅登记不执行), L2=域级传播规则(when 命中 → 延迟 delay_ticks 进未来
// 事件 → 到期对 then 目标实体生效), 全过程写 simulation_effects(传播过程/因果链)。

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
)

const (
	sandboxMaxSample     = 50 // 每对象克隆上限硬顶(与下推行数上限一致)
	sandboxDefaultSample = 20
	sandboxTickMinutes   = 30
	sandboxRetentionH    = 168 // 7 天
	sandboxMaxEffects    = 500 // 单世界效果留存上限(防膨胀)
	sandboxKpiHistCap    = 200
)

// ---- 世界配置/态势 ----

func defaultWorldConfig() WorldConfig {
	return WorldConfig{TickMinutes: sandboxTickMinutes, SamplePerObject: sandboxDefaultSample, Kpis: []WorldKpi{}}
}

func parseWorldConfig(raw types.JSON) WorldConfig {
	cfg := defaultWorldConfig()
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &cfg)
	}
	if cfg.SamplePerObject <= 0 {
		cfg.SamplePerObject = sandboxDefaultSample
	} else if cfg.SamplePerObject > sandboxMaxSample {
		// 超上限夹到上限,不静默回落默认值(调用方明确要大样本时,给到能给的更大样本)
		cfg.SamplePerObject = sandboxMaxSample
	}
	if cfg.TickMinutes <= 0 {
		cfg.TickMinutes = sandboxTickMinutes
	}
	if cfg.Kpis == nil {
		cfg.Kpis = []WorldKpi{}
	}
	return cfg
}

// ---- 审计辅助 ----

func (e *Engine) sandboxAudit(ctx context.Context, tenantID uint64, userID, action, target string, detail map[string]any) {
	e.audit(ctx, tenantID, userID, action, target, detail)
}

// ---- 数值/匹配工具 ----

// normalizeKpiFilterOp 归一 KPI filter 操作符别名(=、==、eq、!= 等写法)。
// 未知操作符返回 false:建世界时点名拒绝,而不是让 default 分支把 KPI 静默清零。
func normalizeKpiFilterOp(op string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(op)) {
	case "equals", "=", "==", "eq":
		return "equals", true
	case "notequals", "!=", "<>", "neq", "ne":
		return "notEquals", true
	case ">", "gt":
		return "gt", true
	case ">=", "gte":
		return "gte", true
	case "<", "lt":
		return "lt", true
	case "<=", "lte":
		return "lte", true
	}
	return "", false
}

// sandboxKpiFilterPass KPI 行过滤:attr 支持物理列名(经 colMap)与业务属性名双键;
// equals/notEquals 字符串大小写不敏感比较,gt/gte/lt/lte 数值比较(任一侧不可数值
// 或实体缺该属性 → 视为不匹配,避免被过滤的行悄悄混进 KPI)。
func sandboxKpiFilterPass(attrs map[string]any, colMap map[string]string, object string, f *WorldKpiFilter) bool {
	if f == nil || strings.TrimSpace(f.Attr) == "" {
		return true
	}
	raw, ok := attrs[colMap[object+"."+f.Attr]]
	if !ok {
		raw, ok = attrs[f.Attr]
	}
	if !ok {
		return false
	}
	op, known := normalizeKpiFilterOp(f.Op)
	if !known {
		return false
	}
	want := strings.TrimSpace(f.Value)
	sv := strings.TrimSpace(fmt.Sprintf("%v", raw))
	switch op {
	case "equals", "notEquals":
		eq := strings.EqualFold(sv, want)
		if op == "equals" {
			return eq
		}
		return !eq
	case "gt", "gte", "lt", "lte":
		fv, ok1 := toFloat(raw)
		tv, err2 := strconv.ParseFloat(want, 64)
		if !ok1 || err2 != nil {
			return false
		}
		switch op {
		case "gt":
			return fv > tv
		case "gte":
			return fv >= tv
		case "lt":
			return fv < tv
		default:
			return fv <= tv
		}
	default:
		return false
	}
}

func toFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case float32:
		return float64(x), true
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		return f, err == nil
	}
	return 0, false
}

func fmtVal(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	if f, ok := toFloat(v); ok {
		return strconv.FormatFloat(f, 'f', -1, 64)
	}
	b, _ := json.Marshal(v)
	return string(b)
}

// numOrString 数值保真:可解析为数字的字符串还原为 float64,避免效果值污染列类型。
func numOrString(s string) any {
	if f, ok := toFloat(s); ok {
		return f
	}
	return s
}

// evalMatch 条件求值:数值优先比较,不可数值时退化为字符串比较。
func evalMatch(op, raw, thresh string) bool {
	switch op {
	case "notEmpty":
		return strings.TrimSpace(raw) != ""
	}
	if op != "eq" && op != "ne" {
		if vf, ok1 := toFloat(raw); ok1 {
			if tf, ok2 := toFloat(thresh); ok2 {
				switch op {
				case "lt":
					return vf < tf
				case "lte":
					return vf <= tf
				case "gt":
					return vf > tf
				case "gte":
					return vf >= tf
				}
			}
		}
	}
	switch op {
	case "lt":
		return raw < thresh
	case "lte":
		return raw <= thresh
	case "gt":
		return raw > thresh
	case "gte":
		return raw >= thresh
	case "eq":
		return raw == thresh
	case "ne":
		return raw != thresh
	}
	return false
}

// ---- 建世界 ----

// CreateWorld 按域抽样克隆已发布对象实体,形成隔离世界(tick=0)。
func (e *Engine) CreateWorld(ctx context.Context, tenantID uint64, userID string, domainID, name string, cfg *WorldConfig) (*SimulationWorld, error) {
	dom, err := e.repo.GetDomain(ctx, tenantID, domainID)
	if err != nil {
		return nil, ErrNotFound
	}
	if err := e.sandboxGate(ctx, tenantID, userID, domainID, GrantViewer); err != nil {
		return nil, err
	}
	if strings.TrimSpace(name) == "" {
		name = "沙盘-" + dom.Name + "-" + time.Now().Format("0102-1504")
	}
	c := defaultWorldConfig()
	if cfg != nil {
		if cfg.TickMinutes > 0 {
			c.TickMinutes = cfg.TickMinutes
		}
		if cfg.SamplePerObject > 0 && cfg.SamplePerObject <= sandboxMaxSample {
			c.SamplePerObject = cfg.SamplePerObject
		}
		if cfg.Kpis != nil {
			c.Kpis = cfg.Kpis
		}
	}

	objs, _ := e.repo.ListObjects(ctx, tenantID, domainID)
	cloneTargets := []Object{}
	// KPI 校验索引:对象名 → {业务属性名, 物理列名} 全集
	kpiAttrSets := map[string]map[string]bool{}
	for _, o := range objs {
		if o.Status != ObjectPublished {
			continue
		}
		attrs, _ := e.repo.ListAttributes(ctx, tenantID, o.ID)
		for _, a := range attrs {
			if strings.TrimSpace(a.Bind) != "" {
				cloneTargets = append(cloneTargets, o)
				break
			}
		}
		set := kpiAttrSets[o.Name]
		if set == nil {
			set = map[string]bool{}
			kpiAttrSets[o.Name] = set
		}
		for _, a := range attrs {
			if n := strings.TrimSpace(a.Name); n != "" {
				set[n] = true
			}
			if c := physicalColumnOf(a.Bind); c != "" {
				set[c] = true
			}
		}
	}
	if len(cloneTargets) == 0 {
		return nil, fmt.Errorf("域内没有已发布且绑定物理字段的对象,无法构建世界")
	}
	// KPI 定义点名校验:对象/属性写错时拒绝建世界,而不是静默聚合出 0。
	if cfg != nil {
		for _, k := range cfg.Kpis {
			set, ok := kpiAttrSets[strings.TrimSpace(k.Object)]
			if !ok {
				return nil, fmt.Errorf("KPI「%s」的对象「%s」不存在或未发布", k.Name, k.Object)
			}
			if !set[strings.TrimSpace(k.Attr)] {
				return nil, fmt.Errorf("KPI「%s」的属性「%s」在对象「%s」上不存在(用业务属性名或物理列名)", k.Name, k.Attr, k.Object)
			}
			if k.Filter != nil && strings.TrimSpace(k.Filter.Attr) != "" {
				if !set[strings.TrimSpace(k.Filter.Attr)] {
					return nil, fmt.Errorf("KPI「%s」的过滤属性「%s」在对象「%s」上不存在", k.Name, k.Filter.Attr, k.Object)
				}
				if _, ok := normalizeKpiFilterOp(k.Filter.Op); !ok {
					return nil, fmt.Errorf("KPI「%s」的过滤操作符「%s」不支持(可用 equals/notEquals/gt/gte/lt/lte 或 =/!=/>/>=/</<=)", k.Name, k.Filter.Op)
				}
			}
		}
	}

	w := &SimulationWorld{
		ID:             newID(),
		TenantID:       tenantID,
		DomainID:       domainID,
		Name:           name,
		Status:         WorldActive,
		Tick:           0,
		SimTime:        time.Now(),
		RetentionHours: sandboxRetentionH,
		CreatedBy:      userID,
	}
	cfgJ, _ := json.Marshal(c)
	w.Config = types.JSON(cfgJ)
	p0, _ := json.Marshal(WorldPosture{Status: PostureNormal, Controllability: "high", Health: "A", Risks: []EntityRisk{}, Summary: "世界已构建,尚未行动"})
	w.Posture = types.JSON(p0)

	entities := []SimulationEntity{}
	cloneNotes := []string{}
	for _, o := range cloneTargets {
		res, err := e.sandboxSampleObject(ctx, tenantID, userID, o.Name, domainID, c.SamplePerObject)
		if err != nil {
			cloneNotes = append(cloneNotes, fmt.Sprintf("%s: %v", o.Name, err))
			continue
		}
		for i, row := range res.Rows {
			ent := SimulationEntity{
				ID:         newID(),
				TenantID:   tenantID,
				WorldID:    w.ID,
				ObjectName: o.Name,
				EntityKey:  fmt.Sprintf("%s#%02d", o.Name, i+1),
				Label:      entityLabelOf(row, i),
			}
			aJ, _ := json.Marshal(row)
			ent.Attrs = types.JSON(aJ)
			vJ, _ := json.Marshal([]RuleViolation{})
			ent.Violations = types.JSON(vJ)
			entities = append(entities, ent)
		}
	}
	if len(entities) == 0 {
		return nil, fmt.Errorf("所有对象下推抽样均失败,世界构建中止: %s", strings.Join(cloneNotes, "; "))
	}
	if err := e.repo.DB().WithContext(ctx).Create(w).Error; err != nil {
		return nil, err
	}
	if err := e.repo.DB().WithContext(ctx).CreateInBatches(entities, 100).Error; err != nil {
		return nil, err
	}
	e.sandboxRecompute(ctx, w)
	e.sandboxAudit(ctx, tenantID, userID, AuditSandboxCreate, "sandbox:"+w.ID,
		map[string]any{"domain": dom.Name, "entities": len(entities), "objects": len(cloneTargets), "skipped": cloneNotes})
	return e.getWorld(ctx, tenantID, w.ID)
}

// sandboxSampleObject 世界克隆抽样:默认走白名单下推;测试可注入 sandboxSampleFn。
// userID 是沙盘创建者,源库抽样同样受其域授权约束。
func (e *Engine) sandboxSampleObject(ctx context.Context, tenantID uint64, userID, objectName, domainID string, limit int) (*QueryResult, error) {
	if e.sandboxSampleFn != nil {
		return e.sandboxSampleFn(ctx, tenantID, userID, objectName, domainID, limit)
	}
	return e.ExecuteObjectQueryScoped(ctx, tenantID, userID, objectName, nil, limit, []string{domainID})
}

// entityLabelOf 从克隆行里挑可读标签:优先列名含 name/名称 的非数值列,否则首个非数值列。
func entityLabelOf(row map[string]any, seq int) string {
	best := ""
	for col, v := range row {
		lc := strings.ToLower(col)
		s := strings.TrimSpace(fmtVal(v))
		if s == "" {
			continue
		}
		if _, isNum := toFloat(v); isNum {
			continue
		}
		if strings.Contains(lc, "name") || strings.Contains(col, "名称") {
			return truncRunes(s, 40)
		}
		if best == "" {
			best = s
		}
	}
	if best != "" {
		return truncRunes(best, 40)
	}
	return fmt.Sprintf("实体#%02d", seq+1)
}

// ---- 查询 ----

func (e *Engine) getWorld(ctx context.Context, tenantID uint64, id string) (*SimulationWorld, error) {
	w := &SimulationWorld{}
	if err := e.repo.DB().WithContext(ctx).Where("tenant_id = ? AND id = ?", tenantID, id).First(w).Error; err != nil {
		return nil, ErrNotFound
	}
	return w, nil
}

// sandboxGate 沙盘世界级域授权：世界携带业务域数据（实体按 mask 渲染），
// 每个端点都必须过域授权矩阵。此前仅场景应用与报告有校验，其余端点存在
// 同租户越权旁路（2026-11-19 两轮测评连续点名"沙盘旁路"）。agent 的
// sim_* 工具直接调引擎方法，因此授权放在引擎层而非 HTTP 层。
func (e *Engine) sandboxGate(ctx context.Context, tenantID uint64, userID, domainID, role string) error {
	return e.authorizeActionPrincipal(ctx, tenantID, userID, domainID, role)
}

// ListWorlds 世界列表(含归档)。只返回用户在其域上至少可查看的世界,
// 世界名/进度对无授权者不可见。
func (e *Engine) ListWorlds(ctx context.Context, tenantID uint64, userID string) ([]SimulationWorld, error) {
	out := []SimulationWorld{}
	err := e.repo.DB().WithContext(ctx).Where("tenant_id = ?", tenantID).Order("updated_at DESC").Limit(100).Find(&out).Error
	if err != nil {
		return out, err
	}
	visible := map[string]bool{}
	kept := out[:0]
	for _, w := range out {
		ok, seen := visible[w.DomainID]
		if !seen {
			ok = e.sandboxGate(ctx, tenantID, userID, w.DomainID, GrantViewer) == nil
			visible[w.DomainID] = ok
		}
		if ok {
			kept = append(kept, w)
		}
	}
	return kept, nil
}

// SandboxEntityView 实体出参:attrs 按 mask 渲染后的视图。
type SandboxEntityView struct {
	ID         string          `json:"id"`
	ObjectName string          `json:"objectName"`
	EntityKey  string          `json:"entityKey"`
	Label      string          `json:"label"`
	Attrs      map[string]any  `json:"attrs"`
	Violations []RuleViolation `json:"violations"`
}

// GetWorldState 世界全景:实体(mask 后)/态势/事件/近 tick 效果/KPI 历史。
func (e *Engine) GetWorldState(ctx context.Context, tenantID uint64, userID, id string) (map[string]any, error) {
	w, err := e.getWorld(ctx, tenantID, id)
	if err != nil {
		return nil, err
	}
	if err := e.sandboxGate(ctx, tenantID, userID, w.DomainID, GrantViewer); err != nil {
		return nil, err
	}
	cfg := parseWorldConfig(w.Config)
	rows, _ := e.sandboxRawEntities(ctx, w)
	ents := e.sandboxEntityViews(rows, w, true)
	pending, _ := e.sandboxEvents(ctx, w, EventPending)
	recent, _ := e.sandboxRecentEffects(ctx, w, 12)
	posture := parseWorldPosture(w.Posture)
	kpis, _ := e.sandboxKpiHist(ctx, w, 24)
	return map[string]any{
		"world": w, "entities": ents, "posture": posture,
		"pendingEvents": pending, "recentEffects": recent,
		"config": cfg, "kpiHist": kpis, "tickMinutes": cfg.TickMinutes,
	}, nil
}

// sandboxRawEntities 世界实体原始行(引擎内部计算用,含未 mask 的值)。
func (e *Engine) sandboxRawEntities(ctx context.Context, w *SimulationWorld) ([]SimulationEntity, error) {
	rows := []SimulationEntity{}
	err := e.repo.DB().WithContext(ctx).Where("world_id = ?", w.ID).Order("object_name, entity_key").Find(&rows).Error
	return rows, err
}

// sandboxEntityViews 原始行 → 视图(masked=true 按属性 mask 渲染)。
func (e *Engine) sandboxEntityViews(rows []SimulationEntity, w *SimulationWorld, masked bool) []SandboxEntityView {
	maskByCol := map[string]string{}
	if masked {
		if m, err := e.sandboxMaskCols(context.Background(), w.TenantID, w.DomainID); err == nil {
			maskByCol = m
		} else {
			maskByCol = nil
		}
	}
	out := make([]SandboxEntityView, 0, len(rows))
	for _, r := range rows {
		attrs := map[string]any{}
		_ = json.Unmarshal(r.Attrs, &attrs)
		viol := []RuleViolation{}
		_ = json.Unmarshal(r.Violations, &viol)
		if masked {
			for col, mv := range maskByCol {
				if v, ok := attrs[col]; ok {
					attrs[col] = maskValue(mv, fmtVal(v))
				}
			}
		}
		out = append(out, SandboxEntityView{ID: r.ID, ObjectName: r.ObjectName, EntityKey: r.EntityKey,
			Label: r.Label, Attrs: attrs, Violations: viol})
	}
	return out
}

// sandboxMaskCols 域内全部已发布属性 → 物理列名→mask 设置。
func (e *Engine) sandboxMaskCols(ctx context.Context, tenantID uint64, domainID string) (map[string]string, error) {
	objs, _ := e.repo.ListObjects(ctx, tenantID, domainID)
	out := map[string]string{}
	for _, o := range objs {
		attrs, _ := e.repo.ListAttributes(ctx, tenantID, o.ID)
		for _, a := range attrs {
			if a.Mask == "" || strings.TrimSpace(a.Bind) == "" {
				continue
			}
			parts := strings.SplitN(a.Bind, ".", 3)
			if len(parts) == 3 {
				out[parts[2]] = a.Mask
			}
		}
	}
	return out, nil
}

func (e *Engine) sandboxEvents(ctx context.Context, w *SimulationWorld, status string) ([]SimulationEvent, error) {
	out := []SimulationEvent{}
	q := e.repo.DB().WithContext(ctx).Where("world_id = ?", w.ID)
	if status != "" {
		q = q.Where("status = ?", status)
	}
	err := q.Order("tick_due, created_at").Limit(100).Find(&out).Error
	return out, err
}

func (e *Engine) sandboxRecentEffects(ctx context.Context, w *SimulationWorld, limit int) ([]SimulationEffect, error) {
	out := []SimulationEffect{}
	err := e.repo.DB().WithContext(ctx).Where("world_id = ?", w.ID).Order("tick DESC, created_at DESC").Limit(limit).Find(&out).Error
	return out, err
}

func (e *Engine) sandboxKpiHist(ctx context.Context, w *SimulationWorld, limit int) ([]SimulationKpiHist, error) {
	out := []SimulationKpiHist{}
	err := e.repo.DB().WithContext(ctx).Where("world_id = ?", w.ID).Order("tick DESC").Limit(limit).Find(&out).Error
	return out, err
}

func parseWorldPosture(raw types.JSON) WorldPosture {
	p := WorldPosture{Status: PostureNormal, Controllability: "high", Health: "A", Risks: []EntityRisk{}}
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &p)
	}
	if p.Risks == nil {
		p.Risks = []EntityRisk{}
	}
	return p
}

// ---- 推进(step) ----

// StepWorld 推进 n 个 tick:到期事件执行 → 规则求值生成未来事件 → 态势/风险/KPI 重算。
func (e *Engine) StepWorld(ctx context.Context, tenantID uint64, userID, worldID string, n int) (*SimulationWorld, error) {
	if n <= 0 {
		n = 1
	}
	if n > 50 {
		n = 50
	}
	w, err := e.getWorld(ctx, tenantID, worldID)
	if err != nil {
		return nil, err
	}
	if err := e.sandboxGate(ctx, tenantID, userID, w.DomainID, GrantEditor); err != nil {
		return nil, err
	}
	if w.Status != WorldActive {
		return nil, fmt.Errorf("世界已归档,不能推进")
	}
	rules, _ := e.sandboxActiveRules(ctx, w.TenantID, w.DomainID)
	fired := 0
	for i := 0; i < n; i++ {
		w.Tick++
		// ① 到期事件执行(行动/规则后果)
		due := []SimulationEvent{}
		e.repo.DB().WithContext(ctx).Where("world_id = ? AND status = ? AND tick_due <= ?", w.ID, EventPending, w.Tick).
			Order("tick_due, created_at").Find(&due)
		for _, ev := range due {
			e.sandboxExecuteEvent(ctx, w, ev)
			fired++
		}
		// ② 规则求值:antecedent 命中 → 生成延迟未来事件(冷却/去重后)
		e.sandboxEvaluateRules(ctx, w, rules)
		// ③ 态势/风险/KPI 重算 + 历史(同时持久化 tick/sim_time)
		e.sandboxRecompute(ctx, w)
	}
	e.sandboxAudit(ctx, tenantID, userID, AuditSandboxStep, "sandbox:"+w.ID,
		map[string]any{"steps": n, "tick": w.Tick, "fired": fired})
	return e.getWorld(ctx, tenantID, w.ID)
}

// sandboxExecuteEvent 执行到期事件:行动型→按 payload 参数求值;规则型→对目标实体施加 then 效果。
func (e *Engine) sandboxExecuteEvent(ctx context.Context, w *SimulationWorld, ev SimulationEvent) {
	payload := map[string]any{}
	_ = json.Unmarshal(ev.Payload, &payload)
	switch ev.Kind {
	case EventKindAction:
		actionID, _ := payload["actionId"].(string)
		params, _ := payload["params"].(map[string]any)
		entityKey, _ := payload["entityKey"].(string)
		if _, _, err := e.sandboxApplyActionAt(ctx, w, actionID, params, entityKey, w.Tick); err != nil {
			// 事件执行失败:记录失败效果并标记完成(避免死循环重试)
			e.sandboxEffect(ctx, w, w.Tick, EffectL1, actionID, "", nil, nil, nil,
				map[string]any{"error": err.Error(), "event": ev.ID, "desc": "排期行动执行失败: " + err.Error()})
		}
	case EventKindRule:
		ruleID, _ := payload["ruleId"].(string)
		rule := e.sandboxRuleByID(ctx, w.TenantID, ruleID)
		if rule != nil && rule.Enabled {
			colMap := e.sandboxAttrColMap(ctx, w)
			e.sandboxApplyRuleConsequent(ctx, w, *rule, payload, colMap[rule.ThenObject+"."+rule.ThenAttr])
		}
	}
	e.repo.DB().WithContext(ctx).Model(&SimulationEvent{}).Where("id = ?", ev.ID).
		Updates(map[string]any{"status": EventExecuted, "updated_at": time.Now()})
}

// sandboxApplyRuleConsequent 规则后果落地:对 then_object 实体施加效果并记录 L2。
func (e *Engine) sandboxApplyRuleConsequent(ctx context.Context, w *SimulationWorld, rule SimulationRule, payload map[string]any, col string) {
	ents, _ := e.sandboxRawEntities(ctx, w)
	targets := e.sandboxPickByObject(ents, rule.ThenObject)
	if len(targets) == 0 {
		return
	}
	if len(targets) > 5 {
		targets = targets[:5] // 单次传播触达上限,防级联爆炸
	}
	summary, _ := payload["summary"].(string)
	for _, ent := range targets {
		attrs := map[string]any{}
		_ = json.Unmarshal(ent.Attrs, &attrs)
		before := fmtVal(attrs[col])
		if before == "" || before == "null" {
			before = fmtVal(attrs[rule.ThenAttr]) // 双键兼容
		}
		after, deltaDesc, ok := applyValueEffect(rule.ThenEffect, before, rule.ThenValue)
		if !ok {
			// 不可数值运算(文本列做 delta 等):记录 skipped 效果,让用户看到原因而非静默吞掉
			detailJ, _ := json.Marshal(map[string]any{"rule": rule.Name,
				"desc":    fmt.Sprintf("规则「%s」命中,但目标属性「%s」不可数值运算(当前值: %s)", rule.Name, rule.ThenAttr, before),
				"skipped": true, "summary": summary})
			refsJ, _ := json.Marshal(map[string]any{"object": ent.ObjectName, "entityKey": ent.EntityKey, "via": rule.ViaRelation})
			e.sandboxEffectRaw(ctx, w, w.Tick, EffectL2, "", rule.ID, refsJ, nil, nil, detailJ)
			continue
		}
		if col != "" {
			attrs[col] = numOrString(after)
		}
		attrs[rule.ThenAttr] = numOrString(after)
		aJ, _ := json.Marshal(attrs)
		e.repo.DB().WithContext(ctx).Model(&SimulationEntity{}).Where("id = ?", ent.ID).
			Updates(map[string]any{"attrs": types.JSON(aJ), "updated_at": time.Now()})
		refsJ, _ := json.Marshal(map[string]any{"object": ent.ObjectName, "entityKey": ent.EntityKey, "via": rule.ViaRelation, "delta": deltaDesc})
		detailJ, _ := json.Marshal(map[string]any{"rule": rule.Name,
			"desc":    fmt.Sprintf("规则「%s」传播生效(%s%s)", rule.Name, deltaDesc, effectColLabel(rule.ThenAttr)),
			"summary": summary})
		beforeJ, _ := json.Marshal(map[string]any{rule.ThenAttr: before})
		afterJ, _ := json.Marshal(map[string]any{rule.ThenAttr: after})
		e.sandboxEffectRaw(ctx, w, w.Tick, EffectL2, "", rule.ID, refsJ, beforeJ, afterJ, detailJ)
	}
}

// sandboxEvaluateRules 逐条规则求值:命中且冷却已过且无同规则待发事件 → 生成延迟未来事件。
func (e *Engine) sandboxEvaluateRules(ctx context.Context, w *SimulationWorld, rules []SimulationRule) {
	if len(rules) == 0 {
		return
	}
	ents, _ := e.sandboxRawEntities(ctx, w)
	colMap := e.sandboxAttrColMap(ctx, w)
	pending, _ := e.sandboxEvents(ctx, w, EventPending)
	pendingRule := map[string]bool{}
	for _, ev := range pending {
		if ev.Kind == EventKindRule {
			var p map[string]any
			_ = json.Unmarshal(ev.Payload, &p)
			if rid, _ := p["ruleId"].(string); rid != "" {
				pendingRule[rid] = true
			}
		}
	}
	hist, _ := e.sandboxRecentEffects(ctx, w, sandboxMaxEffects)
	lastFire := map[string]int64{}
	for _, ef := range hist {
		if ef.Level == EffectL2 && ef.RuleID != "" && ef.Tick > lastFire[ef.RuleID] {
			lastFire[ef.RuleID] = ef.Tick
		}
	}
	for _, rule := range rules {
		if !rule.Enabled || pendingRule[rule.ID] {
			continue
		}
		if rule.CooldownTicks > 0 && lastFire[rule.ID] > 0 && w.Tick-lastFire[rule.ID] < int64(rule.CooldownTicks) {
			continue
		}
		hits := e.sandboxRuleHits(ctx, w, ents, rule, colMap[rule.WhenObject+"."+rule.WhenAttr])
		if len(hits) == 0 {
			continue
		}
		payload := map[string]any{"ruleId": rule.ID, "tick": w.Tick, "hits": len(hits),
			"summary": fmt.Sprintf("规则「%s」命中 %d 个实体(%s %s %s)", rule.Name, len(hits), rule.WhenAttr, rule.WhenOp, rule.WhenValue)}
		raw, _ := json.Marshal(payload)
		ev := SimulationEvent{ID: newID(), TenantID: w.TenantID, WorldID: w.ID,
			TickDue: w.Tick + int64(maxInt(rule.DelayTicks, 0)), Kind: EventKindRule,
			Payload: types.JSON(raw), Status: EventPending}
		e.repo.DB().WithContext(ctx).Create(&ev)
	}
}

// sandboxRuleHits 求值规则前件:命中实体列表(同时把违反写入 violations,观察卡数据源)。
func (e *Engine) sandboxRuleHits(ctx context.Context, w *SimulationWorld, ents []SimulationEntity, rule SimulationRule, col string) []SimulationEntity {
	hits := []SimulationEntity{}
	for _, ent := range ents {
		if ent.ObjectName != rule.WhenObject {
			continue
		}
		attrs := map[string]any{}
		_ = json.Unmarshal(ent.Attrs, &attrs)
		raw := fmtVal(attrs[col])
		if raw == "" || raw == "null" {
			raw = fmtVal(attrs[rule.WhenAttr]) // 双键兼容:物理列缺省回退业务名(测试克隆)
		}
		if evalMatch(rule.WhenOp, raw, rule.WhenValue) {
			hits = append(hits, ent)
			viol := []RuleViolation{}
			_ = json.Unmarshal(ent.Violations, &viol)
			viol = append(viol, RuleViolation{Rule: rule.Name, Attr: rule.WhenAttr, Value: raw,
				Op: rule.WhenOp, Thresh: rule.WhenValue, Tick: w.Tick})
			if len(viol) > 10 {
				viol = viol[len(viol)-10:]
			}
			vj, _ := json.Marshal(viol)
			e.repo.DB().WithContext(ctx).Model(&SimulationEntity{}).Where("id = ?", ent.ID).
				Updates(map[string]any{"violations": types.JSON(vj), "updated_at": time.Now()})
		}
	}
	return hits
}

// sandboxPickByObject 按对象名挑实体(保序)。
func (e *Engine) sandboxPickByObject(ents []SimulationEntity, objectName string) []SimulationEntity {
	out := []SimulationEntity{}
	for _, ent := range ents {
		if strings.EqualFold(ent.ObjectName, objectName) {
			out = append(out, ent)
		}
	}
	return out
}

func (e *Engine) sandboxActiveRules(ctx context.Context, tenantID uint64, domainID string) ([]SimulationRule, error) {
	out := []SimulationRule{}
	err := e.repo.DB().WithContext(ctx).Where("tenant_id = ? AND domain_id = ? AND enabled = ? AND deleted_at IS NULL",
		tenantID, domainID, true).Order("priority, created_at").Find(&out).Error
	return out, err
}

func (e *Engine) sandboxRuleByID(ctx context.Context, tenantID uint64, id string) *SimulationRule {
	r := &SimulationRule{}
	if err := e.repo.DB().WithContext(ctx).Where("tenant_id = ? AND id = ?", tenantID, id).First(r).Error; err != nil {
		return nil
	}
	return r
}

// ---- 施加行动(模拟) ----

// SandboxApplyResult 行动模拟结果(预览/执行共用)。
type SandboxApplyResult struct {
	ActionID    string           `json:"actionId"`
	Tick        int64            `json:"tick"`
	Effects     []map[string]any `json:"effects"`
	Observation []string         `json:"observation"`
	Propagated  int              `json:"propagated"`
}

// PreviewSimAction 模拟预览:不落任何变更,给出 before/after + 条件检查 + 下游 L2 预估。
func (e *Engine) PreviewSimAction(ctx context.Context, tenantID uint64, userID, worldID, actionID string, params map[string]any, entityKey string) (*SandboxApplyResult, error) {
	w, err := e.getWorld(ctx, tenantID, worldID)
	if err != nil {
		return nil, err
	}
	if err := e.sandboxGate(ctx, tenantID, userID, w.DomainID, GrantViewer); err != nil {
		return nil, err
	}
	res, obs, err := e.sandboxComputeAction(ctx, w, actionID, params, entityKey)
	if err != nil {
		return nil, err
	}
	res.Observation = append(res.Observation, obs...)
	downstream := e.sandboxPreviewPropagation(ctx, w, res.Effects)
	res.Propagated = len(downstream)
	res.Observation = append(res.Observation, downstream...)
	return res, nil
}

// ApplySimAction 在沙盘内执行行动:规则型→对克隆实体求值;API/MCP→登记不执行。
func (e *Engine) ApplySimAction(ctx context.Context, tenantID uint64, userID, worldID, actionID string, params map[string]any, entityKey string) (*SandboxApplyResult, error) {
	w, err := e.getWorld(ctx, tenantID, worldID)
	if err != nil {
		return nil, err
	}
	if err := e.sandboxGate(ctx, tenantID, userID, w.DomainID, GrantEditor); err != nil {
		return nil, err
	}
	if w.Status != WorldActive {
		return nil, fmt.Errorf("世界已归档,不能施加行动")
	}
	res, obs, err := e.sandboxApplyActionAt(ctx, w, actionID, params, entityKey, w.Tick)
	if err != nil {
		return nil, err
	}
	res.Observation = append(res.Observation, obs...)
	downstream := e.sandboxPreviewPropagation(ctx, w, res.Effects)
	res.Propagated = len(downstream)
	res.Observation = append(res.Observation, downstream...)
	e.sandboxRecompute(ctx, w)
	e.sandboxAudit(ctx, tenantID, userID, AuditSandboxApply, "sandbox:"+w.ID,
		map[string]any{"action": actionID, "tick": w.Tick, "effects": len(res.Effects)})
	return res, nil
}

// sandboxApplyActionAt 在指定 tick 执行行动(立即或事件到期):落效果 + 变更实体。
func (e *Engine) sandboxApplyActionAt(ctx context.Context, w *SimulationWorld, actionID string, params map[string]any, entityKey string, tick int64) (*SandboxApplyResult, []string, error) {
	res, obs, err := e.sandboxComputeAction(ctx, w, actionID, params, entityKey)
	if err != nil {
		return nil, nil, err
	}
	res.Tick = tick
	for _, eff := range res.Effects {
		if entID, _ := eff["entityId"].(string); entID != "" {
			if after, ok := eff["after"].(map[string]any); ok && len(after) > 0 {
				// 变更实体:after 键合入当前 attrs(条件不满足的已标 skipped,不写)
				row := &SimulationEntity{}
				if err := e.repo.DB().WithContext(ctx).Where("id = ?", entID).First(row).Error; err == nil {
					attrs := map[string]any{}
					_ = json.Unmarshal(row.Attrs, &attrs)
					for k, v := range after {
						attrs[k] = v
					}
					aJ, _ := json.Marshal(attrs)
					e.repo.DB().WithContext(ctx).Model(&SimulationEntity{}).Where("id = ?", entID).
						Updates(map[string]any{"attrs": types.JSON(aJ), "updated_at": time.Now()})
				}
			}
		}
		refsJ, _ := json.Marshal(eff["refs"])
		beforeJ, _ := json.Marshal(eff["before"])
		afterJ, _ := json.Marshal(eff["after"])
		detailJ, _ := json.Marshal(eff["detail"])
		e.sandboxEffectRaw(ctx, w, tick, EffectL1, actionID, "", refsJ, beforeJ, afterJ, detailJ)
	}
	return res, obs, nil
}

// sandboxComputeAction 行动求值核心:规则型=Effects 对目标实体 before/after;API/MCP=登记不执行。
func (e *Engine) sandboxComputeAction(ctx context.Context, w *SimulationWorld, actionID string, params map[string]any, entityKey string) (*SandboxApplyResult, []string, error) {
	acts, _ := e.repo.ListActions(ctx, w.TenantID, w.DomainID)
	var act *Action
	for i := range acts {
		if acts[i].ID == actionID {
			act = &acts[i]
			break
		}
	}
	if act == nil || act.Status != ObjectPublished {
		return nil, nil, fmt.Errorf("行动不存在或未发布")
	}
	ents, _ := e.sandboxRawEntities(ctx, w)
	obs := []string{}
	res := &SandboxApplyResult{ActionID: actionID, Effects: []map[string]any{}, Observation: obs}

	switch act.Binding {
	case ActionBindingRules:
		var cfg ActionBindingConfig
		if len(act.BindingConfig) > 0 {
			if err := json.Unmarshal(act.BindingConfig, &cfg); err != nil {
				return nil, nil, fmt.Errorf("行动规则配置解析失败: %v", err)
			}
		}
		if len(cfg.Effects) == 0 {
			return nil, nil, fmt.Errorf("行动没有配置规则效果(Effects)")
		}
		targetName := e.sandboxActionTargetObjectName(ctx, w.TenantID, act)
		targets := e.sandboxResolveTargets(ents, targetName, cfg.Where, params, entityKey)
		if len(targets) == 0 {
			return nil, nil, fmt.Errorf("没有匹配的目标实体(行动 WHERE 参数与克隆实体不匹配,可显式指定目标)")
		}
		for _, ent := range targets {
			attrs := map[string]any{}
			_ = json.Unmarshal(ent.Attrs, &attrs)
			before := map[string]any{}
			after := map[string]any{}
			for _, ef := range cfg.Effects {
				v, ok := params[ef.Param]
				if !ok {
					continue
				}
				before[ef.Column] = numOrString(fmtVal(attrs[ef.Column]))
				after[ef.Column] = numOrString(fmtVal(v))
			}
			condOK := true
			for _, wh := range cfg.Where {
				got := fmtVal(attrs[wh.Column])
				want, has := params[wh.Param]
				if has && want != nil && got != fmtVal(want) {
					condOK = false
					obs = append(obs, fmt.Sprintf("%s 行定位不匹配: %s=%s(要求 %s)", ent.Label, wh.Column, got, fmtVal(want)))
				}
			}
			detail := map[string]any{"action": act.Name, "desc": fmt.Sprintf("行动「%s」直接效果", act.Name), "conditionsOK": condOK}
			if !condOK {
				detail["skipped"] = true
			}
			res.Effects = append(res.Effects, map[string]any{"entityId": ent.ID,
				"refs":   map[string]any{"object": ent.ObjectName, "entityKey": ent.EntityKey},
				"before": before, "after": after, "detail": detail})
		}
	case ActionBindingAPI, ActionBindingMCP:
		// 外部行动:沙盘只登记,不执行(红线)
		obs = append(obs, "外部行动("+string(act.Binding)+"):沙盘仅登记意图,不产生真实调用")
		seen := 0
		for _, ent := range ents {
			if seen >= 5 {
				break
			}
			if e.sandboxActionTargetObjectName(ctx, w.TenantID, act) != ent.ObjectName {
				continue
			}
			res.Effects = append(res.Effects, map[string]any{"entityId": ent.ID,
				"refs":   map[string]any{"object": ent.ObjectName, "entityKey": ent.EntityKey},
				"before": map[string]any{}, "after": map[string]any{},
				"detail": map[string]any{"action": act.Name, "external": true, "binding": act.Binding,
					"desc": "外部行动「" + act.Name + "」已登记(沙盘不执行)"}})
			seen++
		}
		if len(res.Effects) == 0 {
			res.Effects = append(res.Effects, map[string]any{
				"refs": map[string]any{"object": "-"},
				"detail": map[string]any{"action": act.Name, "external": true, "binding": act.Binding,
					"desc": "外部行动「" + act.Name + "」已登记(沙盘不执行)"}})
		}
	default:
		return nil, nil, fmt.Errorf("行动绑定类型 %s 暂不支持沙盘模拟", act.Binding)
	}
	return res, obs, nil
}

// sandboxResolveTargets 规则型行动目标实体:显式 entityKey 优先,否则按 WHERE 参数全匹配。
func (e *Engine) sandboxResolveTargets(ents []SimulationEntity, targetObjectName string, wheres []RuleWhere, params map[string]any, entityKey string) []SimulationEntity {
	if entityKey != "" {
		for _, ent := range ents {
			if ent.EntityKey == entityKey {
				return []SimulationEntity{ent}
			}
		}
		return nil
	}
	out := []SimulationEntity{}
	for _, ent := range ents {
		if targetObjectName != "" && ent.ObjectName != targetObjectName {
			continue
		}
		ok := true
		for _, wh := range wheres {
			attrs := map[string]any{}
			_ = json.Unmarshal(ent.Attrs, &attrs)
			got := fmtVal(attrs[wh.Column])
			want, has := params[wh.Param]
			if !has || (want != nil && got != fmtVal(want)) {
				ok = false
				break
			}
		}
		if ok {
			out = append(out, ent)
		}
	}
	return out
}

// sandboxActionTargetObjectName 行动目标对象名(TargetObjectID → Object.Name)。
func (e *Engine) sandboxActionTargetObjectName(ctx context.Context, tenantID uint64, act *Action) string {
	obj, err := e.repo.GetObject(ctx, tenantID, act.TargetObjectID)
	if err != nil {
		return ""
	}
	return obj.Name
}

// sandboxPreviewPropagation 预估下游 L2:受影响对象上的已启用规则 → 描述性行(不落库)。
func (e *Engine) sandboxPreviewPropagation(ctx context.Context, w *SimulationWorld, effects []map[string]any) []string {
	out := []string{}
	rules, _ := e.sandboxActiveRules(ctx, w.TenantID, w.DomainID)
	if len(rules) == 0 {
		return out
	}
	touched := map[string]bool{}
	for _, ef := range effects {
		if refs, ok := ef["refs"].(map[string]any); ok {
			if o, _ := refs["object"].(string); o != "" {
				touched[strings.ToLower(o)] = true
			}
		}
	}
	for _, r := range rules {
		if touched[strings.ToLower(r.WhenObject)] {
			out = append(out, fmt.Sprintf("预估传播:规则「%s」可能在 %d tick 后触发 → %s.%s %s(前件 %s %s %s)",
				r.Name, r.DelayTicks, r.ThenObject, r.ThenAttr, effectDesc(r.ThenEffect, r.ThenValue), r.WhenAttr, opLabel(r.WhenOp), r.WhenValue))
		}
	}
	if len(out) > 5 {
		out = out[:5]
	}
	return out
}

// ---- 效果/态势/KPI ----

func (e *Engine) sandboxEffect(ctx context.Context, w *SimulationWorld, tick int64, level, actionID, ruleID string, refs, before, after, detail any) {
	rJ, _ := json.Marshal(refs)
	bJ, _ := json.Marshal(before)
	aJ, _ := json.Marshal(after)
	dJ, _ := json.Marshal(detail)
	e.sandboxEffectRaw(ctx, w, tick, level, actionID, ruleID, rJ, bJ, aJ, dJ)
}

func (e *Engine) sandboxEffectRaw(ctx context.Context, w *SimulationWorld, tick int64, level, actionID, ruleID string, refs, before, after, detail types.JSON) {
	ef := SimulationEffect{ID: newID(), TenantID: w.TenantID, WorldID: w.ID, Tick: tick,
		Level: level, ActionID: actionID, RuleID: ruleID, EntityRefs: refs, Before: before, After: after, Detail: detail}
	e.repo.DB().WithContext(ctx).Create(&ef)
	var cnt int64
	e.repo.DB().WithContext(ctx).Model(&SimulationEffect{}).Where("world_id = ?", w.ID).Count(&cnt)
	if cnt > sandboxMaxEffects {
		keep := []string{}
		e.repo.DB().WithContext(ctx).Model(&SimulationEffect{}).Select("id").Where("world_id = ?", w.ID).
			Order("tick DESC, created_at DESC").Limit(sandboxMaxEffects).Scan(&keep)
		e.repo.DB().WithContext(ctx).Where("world_id = ? AND id NOT IN ?", w.ID, keep).Delete(&SimulationEffect{})
	}
}

func (e *Engine) sandboxObjectDegree(ctx context.Context, tenantID uint64, domainID string) map[string]int {
	rels, _ := e.repo.ListRelations(ctx, tenantID, domainID)
	objs, _ := e.repo.ListObjects(ctx, tenantID, domainID)
	nameByID := map[string]string{}
	for _, o := range objs {
		nameByID[o.ID] = o.Name
	}
	deg := map[string]int{}
	for _, r := range rels {
		if r.Status != ObjectPublished {
			continue
		}
		if n, ok := nameByID[r.FromObjectID]; ok {
			deg[n]++
		}
		if n, ok := nameByID[r.ToObjectID]; ok {
			deg[n]++
		}
	}
	return deg
}

// sandboxAttrColMap 业务属性名 → 物理列名(按域对象属性表;克隆 attrs 键=物理列)。
// physicalColumnOf 从三段式绑定 "connection.table.column" 取物理列名;非三段返回空。
func physicalColumnOf(bind string) string {
	parts := strings.Split(strings.TrimSpace(bind), ".")
	if len(parts) == 3 {
		return parts[2]
	}
	return ""
}

func (e *Engine) sandboxAttrColMap(ctx context.Context, w *SimulationWorld) map[string]string {
	colMap := map[string]string{}
	objs, _ := e.repo.ListObjects(ctx, w.TenantID, w.DomainID)
	objIDs := map[string]string{}
	for i := range objs {
		objIDs[objs[i].Name] = objs[i].ID
	}
	seen := map[string]bool{}
	for i := range objs {
		atrs, _ := e.repo.ListAttributes(ctx, w.TenantID, objs[i].ID)
		for _, a := range atrs {
			if a.Bind == "" || seen[objs[i].Name+"."+a.Name] {
				continue
			}
			seen[objs[i].Name+"."+a.Name] = true
			parts := strings.Split(a.Bind, ".")
			if len(parts) == 3 {
				colMap[objs[i].Name+"."+a.Name] = parts[2]
			}
		}
	}
	return colMap
}

// sandboxRecompute 态势/风险/KPI 全量重算并持久化(world.posture/sim_time + violations + kpi_hist)。
func (e *Engine) sandboxRecompute(ctx context.Context, w *SimulationWorld) {
	cfg := parseWorldConfig(w.Config)
	rules, _ := e.sandboxActiveRules(ctx, w.TenantID, w.DomainID)
	degree := e.sandboxObjectDegree(ctx, w.TenantID, w.DomainID)
	ents, _ := e.sandboxRawEntities(ctx, w)
	colMap := e.sandboxAttrColMap(ctx, w)

	alerts := 0
	risks := []EntityRisk{}
	for _, ent := range ents {
		attrs := map[string]any{}
		_ = json.Unmarshal(ent.Attrs, &attrs)
		viol := []RuleViolation{}
		for _, rule := range rules {
			if ent.ObjectName != rule.WhenObject {
				continue
			}
			raw := fmtVal(attrs[colMap[rule.WhenObject+"."+rule.WhenAttr]])
			if raw == "" || raw == "null" {
				raw = fmtVal(attrs[rule.WhenAttr]) // 双键兼容
			}
			if evalMatch(rule.WhenOp, raw, rule.WhenValue) {
				alerts++
				viol = append(viol, RuleViolation{Rule: rule.Name, Attr: rule.WhenAttr, Value: raw,
					Op: rule.WhenOp, Thresh: rule.WhenValue, Tick: w.Tick})
			}
		}
		vj, _ := json.Marshal(viol)
		e.repo.DB().WithContext(ctx).Model(&SimulationEntity{}).Where("id = ?", ent.ID).
			Updates(map[string]any{"violations": types.JSON(vj)})
		if len(viol) > 0 {
			deg := degree[ent.ObjectName]
			reasons := []string{}
			for _, v := range viol {
				reasons = append(reasons, fmt.Sprintf("%s %s %s(当前 %s)", v.Attr, opLabel(v.Op), v.Thresh, v.Value))
			}
			risks = append(risks, EntityRisk{ObjectName: ent.ObjectName, EntityKey: ent.EntityKey,
				Label: ent.Label, Score: riskScore(len(viol), deg), Reasons: reasons})
		}
	}
	sort.Slice(risks, func(i, j int) bool { return risks[i].Score > risks[j].Score })
	if len(risks) > 3 {
		risks = risks[:3]
	}
	posture := WorldPosture{Risks: risks}
	switch {
	case alerts == 0:
		posture.Status = PostureNormal
		posture.Health = "A"
		posture.Controllability = "high"
		posture.Summary = "态势平稳,无活跃告警"
	case alerts <= 3:
		posture.Status = PostureWatch
		posture.Health = "B"
		posture.Controllability = "medium"
		posture.Summary = fmt.Sprintf("需关注: %d 条规则告警,建议在窗口内干预", alerts)
	default:
		posture.Status = PostureAlert
		posture.Health = "C"
		posture.Controllability = "low"
		posture.Summary = fmt.Sprintf("告警 %d 条,优先处理最高风险实体", alerts)
	}
	pJ, _ := json.Marshal(posture)
	simTime := w.CreatedAt.Add(time.Duration(w.Tick) * time.Duration(cfg.TickMinutes) * time.Minute)
	e.repo.DB().WithContext(ctx).Model(&SimulationWorld{}).Where("id = ?", w.ID).
		Updates(map[string]any{"posture": types.JSON(pJ), "tick": w.Tick, "sim_time": simTime, "updated_at": time.Now()})
	w.Posture = types.JSON(pJ)
	w.SimTime = simTime

	if len(cfg.Kpis) > 0 {
		// 业务属性名 → 物理列名映射(克隆 attrs 键=物理列,如 温度→temperature)
		colMap := e.sandboxAttrColMap(ctx, w)
		values := map[string]any{}
		var kpiNotes []string
		for _, k := range cfg.Kpis {
			col := colMap[k.Object+"."+k.Attr]
			var sum, cnt, num float64
			for _, ent := range ents {
				if !strings.EqualFold(ent.ObjectName, k.Object) {
					continue
				}
				attrs := map[string]any{}
				_ = json.Unmarshal(ent.Attrs, &attrs)
				if !sandboxKpiFilterPass(attrs, colMap, k.Object, k.Filter) {
					continue
				}
				cnt++
				// 双键兼容:生产克隆键=物理列名,测试/直查克隆键=业务属性名
				if f, ok := toFloat(attrs[col]); ok {
					sum += f
					num++
				} else if f, ok := toFloat(attrs[k.Attr]); ok {
					sum += f
					num++
				}
			}
			switch k.Agg {
			case "count":
				values[k.Name] = cnt
			case "avg":
				if num > 0 {
					values[k.Name] = sum / num
				} else {
					values[k.Name] = 0
				}
			default:
				values[k.Name] = sum
			}
			// P0-G5 无静默零:KPI 定义了对象/属性但克隆实体全被过滤 → 静默 0
			// 会污染推演结论,在态势摘要里点名,而不是让 0 冒充事实。
			if k.Filter != nil && strings.TrimSpace(k.Filter.Attr) != "" && cnt == 0 && len(ents) > 0 {
				kpiNotes = append(kpiNotes, fmt.Sprintf("KPI「%s」过滤后未命中任何实体,值 0 不是事实", k.Name))
			}
		}
		vJ, _ := json.Marshal(values)
		e.repo.DB().WithContext(ctx).Create(&SimulationKpiHist{ID: newID(), TenantID: w.TenantID,
			WorldID: w.ID, Tick: w.Tick, Values: types.JSON(vJ)})
		e.sandboxPruneKpiHist(ctx, w.ID)
		// 态势摘要点名静默零(在态势已落库后补写,避免重排主流程)。
		if len(kpiNotes) > 0 {
			var posture WorldPosture
			if json.Unmarshal(w.Posture, &posture) == nil {
				posture.Summary = strings.TrimSpace(posture.Summary + "；" + strings.Join(kpiNotes, "；"))
				if pJ2, err := json.Marshal(posture); err == nil {
					e.repo.DB().WithContext(ctx).Model(&SimulationWorld{}).Where("id = ?", w.ID).
						Update("posture", types.JSON(pJ2))
					w.Posture = types.JSON(pJ2)
				}
			}
		}
	}
}

// sandboxPruneKpiHist 裁剪 KPI 历史到最新 sandboxKpiHistCap 行(防长推演膨胀)。
func (e *Engine) sandboxPruneKpiHist(ctx context.Context, worldID string) {
	var ids []string
	e.repo.DB().WithContext(ctx).Model(&SimulationKpiHist{}).Where("world_id = ?", worldID).
		Order("tick DESC, created_at DESC").Offset(sandboxKpiHistCap).Limit(1000).Pluck("id", &ids)
	if len(ids) > 0 {
		e.repo.DB().WithContext(ctx).Where("id IN ?", ids).Delete(&SimulationKpiHist{})
	}
}

// riskScore = 违规数权重 × 关系度中心性。
func riskScore(violations, degree int) float64 {
	base := 0.35 + 0.2*float64(minInt(violations, 3))
	centrality := 0.5 + 0.5*float64(minInt(degree, 6))/6.0
	return base * centrality * 2.0
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func opLabel(op string) string {
	switch op {
	case "lt":
		return "<"
	case "lte":
		return "≤"
	case "gt":
		return ">"
	case "gte":
		return "≥"
	case "eq":
		return "="
	case "ne":
		return "≠"
	case "notEmpty":
		return "非空"
	}
	return op
}

func effectColLabel(col string) string { return " → " + col }

func effectDesc(effect, value string) string {
	switch effect {
	case RuleEffectSet:
		return "置为 " + value
	case RuleEffectPct:
		return "变化 " + value + "%"
	default:
		return "增减 " + value
	}
}

// applyValueEffect 对字符串化原值施加效果算子,返回(新值, 描述, 是否可施加)。
func applyValueEffect(effect, before, value string) (string, string, bool) {
	switch effect {
	case RuleEffectSet:
		return value, "置为 " + value, true
	case RuleEffectPct:
		bf, ok1 := toFloat(before)
		pf, ok2 := toFloat(value)
		if !ok1 || !ok2 {
			return before, "", false
		}
		nv := bf * (1 + pf/100)
		return strconv.FormatFloat(nv, 'f', -1, 64), fmt.Sprintf("%+.1f%%", pf), true
	default: // delta
		bf, ok1 := toFloat(before)
		vf, ok2 := toFloat(value)
		if !ok1 || !ok2 {
			return before, "", false
		}
		nv := bf + vf
		return strconv.FormatFloat(nv, 'f', -1, 64), fmt.Sprintf("%+g", vf), true
	}
}

// ---- 事件排期 ----

// ScheduleEvent 把行动排期到未来 tick(进「未来事件」,到期执行)。
func (e *Engine) ScheduleEvent(ctx context.Context, tenantID uint64, userID, worldID, actionID string, params map[string]any, entityKey string, tickDue int64, deadline bool) (*SimulationEvent, error) {
	w, err := e.getWorld(ctx, tenantID, worldID)
	if err != nil {
		return nil, err
	}
	if err := e.sandboxGate(ctx, tenantID, userID, w.DomainID, GrantEditor); err != nil {
		return nil, err
	}
	if tickDue <= w.Tick {
		return nil, fmt.Errorf("排期 tick 必须大于当前 tick(%d)", w.Tick)
	}
	payload := map[string]any{"actionId": actionID, "params": params, "entityKey": entityKey}
	raw, _ := json.Marshal(payload)
	ev := SimulationEvent{ID: newID(), TenantID: w.TenantID, WorldID: w.ID, TickDue: tickDue,
		Kind: EventKindAction, Deadline: deadline, Payload: types.JSON(raw), Status: EventPending, CreatedBy: userID}
	if err := e.repo.DB().WithContext(ctx).Create(&ev).Error; err != nil {
		return nil, err
	}
	e.sandboxAudit(ctx, tenantID, userID, AuditSandboxSchedule, "sandbox:"+w.ID,
		map[string]any{"action": actionID, "tickDue": tickDue})
	return &ev, nil
}

// CancelEvent 取消待执行事件。
func (e *Engine) CancelEvent(ctx context.Context, tenantID uint64, userID, worldID, eventID string) error {
	w, err := e.getWorld(ctx, tenantID, worldID)
	if err != nil {
		return err
	}
	if err := e.sandboxGate(ctx, tenantID, userID, w.DomainID, GrantEditor); err != nil {
		return err
	}
	return e.repo.DB().WithContext(ctx).Model(&SimulationEvent{}).
		Where("world_id = ? AND id = ? AND status = ?", worldID, eventID, EventPending).
		Updates(map[string]any{"status": EventCancelled, "updated_at": time.Now()}).Error
}

// ---- 检查点 ----

type sandboxSnapshot struct {
	Tick     int64              `json:"tick"`
	Posture  WorldPosture       `json:"posture"`
	Entities []SimulationEntity `json:"entities"`
	// Kpis 保存检查点时刻的 KPI 值:同 tick 内多次重算会让"按 tick 回查"读到
	// 检查点之后的新值,对比必须用快照(旧检查点无此字段时回退按 tick 查)。
	Kpis map[string]float64 `json:"kpis,omitempty"`
}

// SaveCheckpoint 保存检查点(实体状态+tick+态势)。
func (e *Engine) SaveCheckpoint(ctx context.Context, tenantID uint64, userID, worldID, name string) (*SimulationCheckpoint, error) {
	w, err := e.getWorld(ctx, tenantID, worldID)
	if err != nil {
		return nil, err
	}
	if err := e.sandboxGate(ctx, tenantID, userID, w.DomainID, GrantEditor); err != nil {
		return nil, err
	}
	if strings.TrimSpace(name) == "" {
		name = fmt.Sprintf("T%d", w.Tick)
	}
	rows, _ := e.sandboxRawEntities(ctx, w)
	snap := sandboxSnapshot{Tick: w.Tick, Posture: parseWorldPosture(w.Posture), Entities: rows}
	if hist, err := e.sandboxKpiHist(ctx, w, 1); err == nil && len(hist) > 0 {
		kv := map[string]float64{}
		if json.Unmarshal(hist[0].Values, &kv) == nil {
			snap.Kpis = kv
		}
	}
	sJ, _ := json.Marshal(snap)
	cp := SimulationCheckpoint{ID: newID(), TenantID: w.TenantID, WorldID: w.ID, Name: name, Tick: w.Tick, Snapshot: types.JSON(sJ)}
	if err := e.repo.DB().WithContext(ctx).Create(&cp).Error; err != nil {
		return nil, err
	}
	e.sandboxAudit(ctx, tenantID, userID, AuditSandboxCheckpoint, "sandbox:"+w.ID,
		map[string]any{"checkpoint": name, "tick": w.Tick})
	return &cp, nil
}

// ListCheckpoints 检查点列表。
func (e *Engine) ListCheckpoints(ctx context.Context, tenantID uint64, userID, worldID string) ([]SimulationCheckpoint, error) {
	w, err := e.getWorld(ctx, tenantID, worldID)
	if err != nil {
		return nil, err
	}
	if err := e.sandboxGate(ctx, tenantID, userID, w.DomainID, GrantViewer); err != nil {
		return nil, err
	}
	out := []SimulationCheckpoint{}
	err = e.repo.DB().WithContext(ctx).Where("world_id = ?", worldID).Order("tick, created_at").Find(&out).Error
	return out, err
}

// RestoreCheckpoint 恢复到检查点:实体回滚、该 tick 之后的效果/事件清空。
func (e *Engine) RestoreCheckpoint(ctx context.Context, tenantID uint64, userID, worldID, checkpointID string) (*SimulationWorld, error) {
	w, err := e.getWorld(ctx, tenantID, worldID)
	if err != nil {
		return nil, err
	}
	if err := e.sandboxGate(ctx, tenantID, userID, w.DomainID, GrantEditor); err != nil {
		return nil, err
	}
	cp := &SimulationCheckpoint{}
	if err := e.repo.DB().WithContext(ctx).Where("world_id = ? AND id = ?", worldID, checkpointID).First(cp).Error; err != nil {
		return nil, ErrNotFound
	}
	snap := sandboxSnapshot{}
	if err := json.Unmarshal(cp.Snapshot, &snap); err != nil {
		return nil, fmt.Errorf("检查点快照损坏")
	}
	db := e.repo.DB().WithContext(ctx)
	db.Where("world_id = ?", w.ID).Delete(&SimulationEntity{})
	db.Where("world_id = ?", w.ID).Delete(&SimulationEvent{})
	db.Where("world_id = ? AND tick > ?", w.ID, snap.Tick).Delete(&SimulationEffect{})
	db.Where("world_id = ? AND tick > ?", w.ID, snap.Tick).Delete(&SimulationKpiHist{})
	if len(snap.Entities) > 0 {
		for i := range snap.Entities {
			snap.Entities[i].ID = newID()
			snap.Entities[i].CreatedAt = time.Now()
			snap.Entities[i].UpdatedAt = time.Now()
		}
		db.CreateInBatches(snap.Entities, 100)
	}
	db.Model(&SimulationWorld{}).Where("id = ?", w.ID).
		Updates(map[string]any{"tick": snap.Tick, "updated_at": time.Now()})
	e.sandboxAudit(ctx, tenantID, userID, AuditSandboxRestore, "sandbox:"+w.ID,
		map[string]any{"checkpoint": cp.Name, "tick": snap.Tick})
	return e.getWorld(ctx, tenantID, w.ID)
}

// CompareCheckpoints 分支对比:两检查点(或 current)实体级 diff + 态势对比 + KPI 对比。
func (e *Engine) CompareCheckpoints(ctx context.Context, tenantID uint64, userID, worldID, aID, bID string) (map[string]any, error) {
	world, err := e.getWorld(ctx, tenantID, worldID)
	if err != nil {
		return nil, err
	}
	if err := e.sandboxGate(ctx, tenantID, userID, world.DomainID, GrantViewer); err != nil {
		return nil, err
	}
	load := func(id string) (*sandboxSnapshot, string, int64, error) {
		if id == "current" {
			w, err := e.getWorld(ctx, tenantID, worldID)
			if err != nil {
				return nil, "", 0, err
			}
			rows, _ := e.sandboxRawEntities(ctx, w)
			snap := sandboxSnapshot{Tick: w.Tick, Posture: parseWorldPosture(w.Posture), Entities: rows}
			if hist, err := e.sandboxKpiHist(ctx, w, 1); err == nil && len(hist) > 0 {
				kv := map[string]float64{}
				if json.Unmarshal(hist[0].Values, &kv) == nil {
					snap.Kpis = kv
				}
			}
			return &snap, "当前", w.Tick, nil
		}
		cp := &SimulationCheckpoint{}
		if err := e.repo.DB().WithContext(ctx).Where("world_id = ? AND id = ?", worldID, id).First(cp).Error; err != nil {
			return nil, "", 0, ErrNotFound
		}
		snap := sandboxSnapshot{}
		if err := json.Unmarshal(cp.Snapshot, &snap); err != nil {
			return nil, "", 0, fmt.Errorf("检查点快照损坏")
		}
		return &snap, cp.Name, cp.Tick, nil
	}
	sa, na, ta, err := load(aID)
	if err != nil {
		return nil, err
	}
	sb, nb, tb, err := load(bID)
	if err != nil {
		return nil, err
	}
	keyOf := func(ent SimulationEntity) string { return ent.ObjectName + "|" + ent.EntityKey }
	mapA := map[string]SimulationEntity{}
	for _, ent := range sa.Entities {
		mapA[keyOf(ent)] = ent
	}
	diffs := []map[string]any{}
	for _, eb := range sb.Entities {
		ea, ok := mapA[keyOf(eb)]
		if !ok {
			diffs = append(diffs, map[string]any{"entity": eb.EntityKey, "object": eb.ObjectName, "label": eb.Label, "kind": "新增"})
			continue
		}
		ma := map[string]any{}
		mb := map[string]any{}
		_ = json.Unmarshal(ea.Attrs, &ma)
		_ = json.Unmarshal(eb.Attrs, &mb)
		for col, vb := range mb {
			if fmtVal(ma[col]) != fmtVal(vb) {
				diffs = append(diffs, map[string]any{"entity": eb.EntityKey, "object": eb.ObjectName, "label": eb.Label,
					"kind": "变更", "attr": col, "from": fmtVal(ma[col]), "to": fmtVal(vb)})
			}
		}
	}
	// KPI 对比优先用快照值(检查点时刻),旧检查点无快照时回退按 tick 回查。
	va := sa.Kpis
	if va == nil {
		va = e.sandboxKpiValuesAt(ctx, world, ta)
	}
	vb := sb.Kpis
	if vb == nil {
		vb = e.sandboxKpiValuesAt(ctx, world, tb)
	}
	return map[string]any{
		"a":     map[string]any{"name": na, "tick": ta, "posture": sa.Posture},
		"b":     map[string]any{"name": nb, "tick": tb, "posture": sb.Posture},
		"diffs": diffs,
		"kpi":   e.sandboxCompareKpis(ctx, world, va, vb),
	}, nil
}

// sandboxCompareKpis 逐指标输出 from/to/delta(值来自检查点快照或回退查询)。
func (e *Engine) sandboxCompareKpis(ctx context.Context, w *SimulationWorld, va, vb map[string]float64) []map[string]any {
	cfg := parseWorldConfig(w.Config)
	if len(cfg.Kpis) == 0 {
		return []map[string]any{}
	}
	out := make([]map[string]any, 0, len(cfg.Kpis))
	for _, k := range cfg.Kpis {
		item := map[string]any{"name": k.Name, "target": k.Target}
		if f, ok := va[k.Name]; ok {
			item["from"] = f
		}
		if f, ok := vb[k.Name]; ok {
			item["to"] = f
		}
		fa, oka := va[k.Name]
		fb, okb := vb[k.Name]
		if oka && okb {
			item["delta"] = fb - fa
		}
		out = append(out, item)
	}
	return out
}

// sandboxKpiValuesAt 旧检查点无 KPI 快照时的回退:取 ≤ tick 的最新一行。
func (e *Engine) sandboxKpiValuesAt(ctx context.Context, w *SimulationWorld, tick int64) map[string]float64 {
	row := &SimulationKpiHist{}
	if err := e.repo.DB().WithContext(ctx).Where("world_id = ? AND tick <= ?", w.ID, tick).
		Order("tick DESC, created_at DESC").First(row).Error; err != nil {
		return map[string]float64{}
	}
	out := map[string]float64{}
	_ = json.Unmarshal(row.Values, &out)
	return out
}

// ---- 规则系统 ----

// ListSimRules 域级规则列表。
func (e *Engine) ListSimRules(ctx context.Context, tenantID uint64, userID, domainID string) ([]SimulationRule, error) {
	if err := e.sandboxGate(ctx, tenantID, userID, domainID, GrantViewer); err != nil {
		return nil, err
	}
	out := []SimulationRule{}
	err := e.repo.DB().WithContext(ctx).Where("tenant_id = ? AND domain_id = ? AND deleted_at IS NULL",
		tenantID, domainID).Order("priority, created_at").Find(&out).Error
	return out, err
}

// SaveSimRule 新建/更新规则。
func (e *Engine) SaveSimRule(ctx context.Context, tenantID uint64, userID string, rule *SimulationRule) (*SimulationRule, error) {
	if rule.WhenObject == "" || rule.WhenAttr == "" || rule.ThenObject == "" || rule.ThenAttr == "" {
		return nil, fmt.Errorf("规则的 when/then 对象与属性必填")
	}
	if err := e.sandboxGate(ctx, tenantID, userID, rule.DomainID, GrantEditor); err != nil {
		return nil, err
	}
	switch rule.WhenOp {
	case "lt", "lte", "gt", "gte", "eq", "ne", "notEmpty":
	default:
		return nil, fmt.Errorf("不支持的条件算子 %q", rule.WhenOp)
	}
	switch rule.ThenEffect {
	case RuleEffectDelta, RuleEffectSet, RuleEffectPct:
	default:
		return nil, fmt.Errorf("不支持的效果算子 %q", rule.ThenEffect)
	}
	if rule.DelayTicks < 0 {
		rule.DelayTicks = 1
	}
	if rule.Priority == 0 {
		rule.Priority = 100
	}
	if rule.ID == "" {
		rule.ID = newID()
		rule.TenantID = tenantID
		rule.CreatedBy = userID
		if err := e.repo.DB().WithContext(ctx).Create(rule).Error; err != nil {
			return nil, err
		}
	} else {
		if err := e.repo.DB().WithContext(ctx).Model(&SimulationRule{}).Where("tenant_id = ? AND id = ?", tenantID, rule.ID).
			Updates(map[string]any{"name": rule.Name, "enabled": rule.Enabled, "priority": rule.Priority,
				"cooldown_ticks": rule.CooldownTicks, "when_object": rule.WhenObject, "when_attr": rule.WhenAttr,
				"when_op": rule.WhenOp, "when_value": rule.WhenValue, "then_object": rule.ThenObject,
				"then_attr": rule.ThenAttr, "then_effect": rule.ThenEffect, "then_value": rule.ThenValue,
				"via_relation": rule.ViaRelation, "delay_ticks": rule.DelayTicks, "note": rule.Note,
				"updated_at": time.Now()}).Error; err != nil {
			return nil, err
		}
	}
	e.sandboxAudit(ctx, tenantID, userID, AuditSandboxRuleUpdate, "sandbox-rule:"+rule.ID,
		map[string]any{"name": rule.Name, "enabled": rule.Enabled})
	return rule, nil
}

// DeleteSimRule 删除规则(软删)。
func (e *Engine) DeleteSimRule(ctx context.Context, tenantID uint64, userID, id string) error {
	rule := &SimulationRule{}
	if err := e.repo.DB().WithContext(ctx).Where("tenant_id = ? AND id = ?", tenantID, id).First(rule).Error; err != nil {
		return ErrNotFound
	}
	if err := e.sandboxGate(ctx, tenantID, userID, rule.DomainID, GrantEditor); err != nil {
		return err
	}
	now := time.Now()
	return e.repo.DB().WithContext(ctx).Model(&SimulationRule{}).
		Where("tenant_id = ? AND id = ?", tenantID, id).Update("deleted_at", &now).Error
}

// SuggestSimRules 从行动条件+已发布关系生成候选规则(人工采纳,不落库)。
func (e *Engine) SuggestSimRules(ctx context.Context, tenantID uint64, userID, domainID string) ([]SimulationRule, error) {
	if err := e.sandboxGate(ctx, tenantID, userID, domainID, GrantViewer); err != nil {
		return nil, err
	}
	out := []SimulationRule{}
	acts, _ := e.repo.ListActions(ctx, tenantID, domainID)
	rels, _ := e.repo.ListRelations(ctx, tenantID, domainID)
	objs, _ := e.repo.ListObjects(ctx, tenantID, domainID)
	nameByID := map[string]string{}
	for _, o := range objs {
		nameByID[o.ID] = o.Name
	}
	adj := map[string][][2]string{} // 源对象 → [(关系名, 目标对象名)]
	for _, r := range rels {
		if r.Status != ObjectPublished {
			continue
		}
		fn, ok1 := nameByID[r.FromObjectID]
		tn, ok2 := nameByID[r.ToObjectID]
		if ok1 && ok2 {
			adj[fn] = append(adj[fn], [2]string{r.Name, tn})
		}
	}
	for _, act := range acts {
		if act.Status != ObjectPublished || act.Binding != ActionBindingRules {
			continue
		}
		var cfg ActionBindingConfig
		if len(act.BindingConfig) == 0 || json.Unmarshal(act.BindingConfig, &cfg) != nil {
			continue
		}
		if len(cfg.Where) == 0 {
			continue
		}
		targetName := e.sandboxActionTargetObjectName(ctx, tenantID, &act)
		neigh := adj[targetName]
		if len(neigh) == 0 {
			continue
		}
		wh := cfg.Where[0]
		for _, edge := range neigh {
			out = append(out, SimulationRule{
				DomainID: domainID,
				Name:     fmt.Sprintf("建议: %s 偏低时通知 %s(源自行动 %s)", targetName, edge[1], act.Name),
				Enabled:  false, Priority: 100, CooldownTicks: 5,
				WhenObject: targetName, WhenAttr: wh.Column, WhenOp: "lt", WhenValue: "0",
				ThenObject: edge[1], ThenAttr: "signal", ThenEffect: RuleEffectSet, ThenValue: "1",
				ViaRelation: edge[0], DelayTicks: 1,
				Note: "由行动「" + act.Name + "」的 WHERE 条件自动建议;采纳前请修改阈值、目标属性与效果值",
			})
		}
		if len(out) >= 10 {
			break
		}
	}
	if len(out) > 10 {
		out = out[:10]
	}
	return out, nil
}

// ---- 图谱数据 ----

// SandboxWorldGraph 世界模型图:对象超节点(实体数/违规数)+已发布关系边。
func (e *Engine) SandboxWorldGraph(ctx context.Context, tenantID uint64, userID, worldID string) (map[string]any, error) {
	w, err := e.getWorld(ctx, tenantID, worldID)
	if err != nil {
		return nil, err
	}
	if err := e.sandboxGate(ctx, tenantID, userID, w.DomainID, GrantViewer); err != nil {
		return nil, err
	}
	ents, _ := e.sandboxRawEntities(ctx, w)
	rels, _ := e.repo.ListRelations(ctx, tenantID, w.DomainID)
	objs, _ := e.repo.ListObjects(ctx, tenantID, w.DomainID)
	nameByID := map[string]string{}
	for _, o := range objs {
		nameByID[o.ID] = o.Name
	}
	stats := map[string]*struct {
		Entities int
		Violate  int
	}{}
	for _, ent := range ents {
		st, ok := stats[ent.ObjectName]
		if !ok {
			st = &struct {
				Entities int
				Violate  int
			}{}
			stats[ent.ObjectName] = st
		}
		st.Entities++
		viol := []RuleViolation{}
		_ = json.Unmarshal(ent.Violations, &viol)
		if len(viol) > 0 {
			st.Violate++
		}
	}
	nodes := []map[string]any{}
	for name, st := range stats {
		nodes = append(nodes, map[string]any{"id": name, "name": name,
			"entities": st.Entities, "violate": st.Violate})
	}
	edges := []map[string]any{}
	for _, r := range rels {
		fn, ok1 := nameByID[r.FromObjectID]
		tn, ok2 := nameByID[r.ToObjectID]
		if !ok1 || !ok2 {
			continue
		}
		if _, live1 := stats[fn]; !live1 {
			continue
		}
		if _, live2 := stats[tn]; !live2 {
			continue
		}
		edges = append(edges, map[string]any{"id": r.ID, "name": r.Name, "from": fn, "to": tn, "via": r.ViaType})
	}
	return map[string]any{"worldId": w.ID, "tick": w.Tick, "nodes": nodes, "edges": edges}, nil
}

// SandboxPropagationGraph 推演传播因果链:行动/规则节点 → 实体(指定 tick 窗口)。
func (e *Engine) SandboxPropagationGraph(ctx context.Context, tenantID uint64, userID, worldID string, fromTick, toTick int64) (map[string]any, error) {
	w, err := e.getWorld(ctx, tenantID, worldID)
	if err != nil {
		return nil, err
	}
	if err := e.sandboxGate(ctx, tenantID, userID, w.DomainID, GrantViewer); err != nil {
		return nil, err
	}
	if toTick <= 0 {
		toTick = w.Tick
	}
	if fromTick < 0 {
		fromTick = 0
	}
	efs := []SimulationEffect{}
	e.repo.DB().WithContext(ctx).Where("world_id = ? AND tick >= ? AND tick <= ?", w.ID, fromTick, toTick).
		Order("tick, created_at").Limit(200).Find(&efs)
	nodes := []map[string]any{}
	edges := []map[string]any{}
	seen := map[string]bool{}
	addNode := func(id, kind, label string, extra map[string]any) {
		if seen[id] {
			return
		}
		seen[id] = true
		n := map[string]any{"id": id, "kind": kind, "label": label}
		for k, v := range extra {
			n[k] = v
		}
		nodes = append(nodes, n)
	}
	actNames := map[string]string{}
	if acts, err := e.repo.ListActions(ctx, tenantID, w.DomainID); err == nil {
		for _, a := range acts {
			actNames[a.ID] = a.Name
		}
	}
	ruleNames := map[string]string{}
	if rules, err := e.ListSimRules(ctx, tenantID, userID, w.DomainID); err == nil {
		for _, r := range rules {
			ruleNames[r.ID] = r.Name
		}
	}
	for _, ef := range efs {
		var refs, detail, after map[string]any
		_ = json.Unmarshal(ef.EntityRefs, &refs)
		_ = json.Unmarshal(ef.Detail, &detail)
		_ = json.Unmarshal(ef.After, &after)
		desc, _ := detail["desc"].(string)
		var srcID string
		if ef.ActionID == hypothesisActionID {
			srcID = "act:" + ef.ActionID
			addNode(srcID, "SimAction", "假设注入", nil)
		} else if ef.ActionID != "" {
			srcID = "act:" + ef.ActionID
			addNode(srcID, "SimAction", "行动: "+actNames[ef.ActionID], nil)
		} else if ef.RuleID != "" {
			srcID = "rule:" + ef.RuleID
			addNode(srcID, "SimRule", "规则: "+ruleNames[ef.RuleID], nil)
		} else {
			srcID = "sys:" + ef.ID
			addNode(srcID, "SimEvent", "系统事件", nil)
		}
		obj, _ := refs["object"].(string)
		ekey, _ := refs["entityKey"].(string)
		tgtID := "ent:" + obj + "|" + ekey
		chg := ""
		if after != nil {
			b, _ := json.Marshal(after)
			if len(b) > 2 && string(b) != "{}" {
				chg = string(b)
			}
		}
		addNode(tgtID, "SimEntity", obj+" · "+ekey, map[string]any{"tick": ef.Tick, "change": chg})
		rel := "PRODUCES"
		if ef.Level == EffectL2 {
			rel = "CAUSES"
		} else {
			rel = "MODIFIES"
		}
		edges = append(edges, map[string]any{"id": ef.ID, "from": srcID, "to": tgtID, "name": rel,
			"tick": ef.Tick, "level": ef.Level, "desc": desc})
	}
	return map[string]any{"worldId": w.ID, "tick": w.Tick, "fromTick": fromTick, "toTick": toTick,
		"nodes": nodes, "edges": edges}, nil
}

// ---- 世界实体钻取 ----

// SandboxWorldEntities 某对象(或全部)的实体清单(mask 渲染)。
func (e *Engine) SandboxWorldEntities(ctx context.Context, tenantID uint64, userID, worldID, objectName string) ([]SandboxEntityView, error) {
	w, err := e.getWorld(ctx, tenantID, worldID)
	if err != nil {
		return nil, err
	}
	if err := e.sandboxGate(ctx, tenantID, userID, w.DomainID, GrantViewer); err != nil {
		return nil, err
	}
	rows, err := e.sandboxRawEntities(ctx, w)
	if err != nil {
		return nil, err
	}
	out := []SandboxEntityView{}
	for _, v := range e.sandboxEntityViews(rows, w, true) {
		if objectName == "" || strings.EqualFold(v.ObjectName, objectName) {
			out = append(out, v)
		}
	}
	return out, nil
}

// ---- KPI 定义维护 ----

// UpdateWorldKpis 更新 KPI 定义并重算当前 tick。
func (e *Engine) UpdateWorldKpis(ctx context.Context, tenantID uint64, userID, worldID string, kpis []WorldKpi) (*SimulationWorld, error) {
	w, err := e.getWorld(ctx, tenantID, worldID)
	if err != nil {
		return nil, err
	}
	if err := e.sandboxGate(ctx, tenantID, userID, w.DomainID, GrantEditor); err != nil {
		return nil, err
	}
	cfg := parseWorldConfig(w.Config)
	if kpis == nil {
		kpis = []WorldKpi{}
	}
	cfg.Kpis = kpis
	cJ, _ := json.Marshal(cfg)
	e.repo.DB().WithContext(ctx).Model(&SimulationWorld{}).Where("id = ?", w.ID).
		Updates(map[string]any{"config": types.JSON(cJ), "updated_at": time.Now()})
	w.Config = types.JSON(cJ)
	e.sandboxRecompute(ctx, w)
	return e.getWorld(ctx, tenantID, w.ID)
}

// ---- 归档/清理 ----

// ArchiveWorld 归档世界(只读保留)。
func (e *Engine) ArchiveWorld(ctx context.Context, tenantID uint64, userID, worldID string) error {
	w, err := e.getWorld(ctx, tenantID, worldID)
	if err != nil {
		return err
	}
	if err := e.sandboxGate(ctx, tenantID, userID, w.DomainID, GrantEditor); err != nil {
		return err
	}
	if err := e.repo.DB().WithContext(ctx).Model(&SimulationWorld{}).
		Where("tenant_id = ? AND id = ?", tenantID, worldID).
		Updates(map[string]any{"status": WorldArchived, "updated_at": time.Now()}).Error; err != nil {
		return err
	}
	e.sandboxAudit(ctx, tenantID, userID, AuditSandboxArchive, "sandbox:"+worldID, nil)
	return nil
}

// CleanupExpiredWorlds 到期世界清理(清空世界数据,世界行转归档)。
func (e *Engine) CleanupExpiredWorlds(ctx context.Context, tenantID uint64) int {
	all := []SimulationWorld{}
	e.repo.DB().WithContext(ctx).Where("tenant_id = ? AND status = ?", tenantID, WorldActive).Find(&all)
	n := 0
	for _, w := range all {
		if !time.Now().After(w.UpdatedAt.Add(time.Duration(w.RetentionHours) * time.Hour)) {
			continue
		}
		db := e.repo.DB().WithContext(ctx)
		db.Where("world_id = ?", w.ID).Delete(&SimulationEntity{})
		db.Where("world_id = ?", w.ID).Delete(&SimulationEvent{})
		db.Where("world_id = ?", w.ID).Delete(&SimulationEffect{})
		db.Where("world_id = ?", w.ID).Delete(&SimulationCheckpoint{})
		db.Where("world_id = ?", w.ID).Delete(&SimulationKpiHist{})
		db.Model(&SimulationWorld{}).Where("id = ?", w.ID).
			Updates(map[string]any{"status": WorldArchived, "updated_at": time.Now()})
		n++
	}
	return n
}
