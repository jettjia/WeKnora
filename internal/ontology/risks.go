package ontology

// 治理增强(借鉴 open_bkn bkn-specification 案例包):风险登记表、行动影响声明、
// 域使用指南(SKILL)、.ontology 规格导出。四者均为纯增量,不改既有执行语义。

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
)

// ---- 风险登记表 ----

type RiskTypeInput struct {
	Name     string `json:"name"`
	Level    string `json:"level"`
	Triggers string `json:"triggers"`
	Policy   string `json:"policy"`
	Status   string `json:"status"`
}

func (e *Engine) ListRiskTypes(ctx context.Context, tenantID uint64) ([]RiskType, error) {
	out := []RiskType{}
	err := e.repo.DB().WithContext(ctx).Where("tenant_id = ?", tenantID).Order("created_at DESC").Find(&out).Error
	return out, err
}

func (e *Engine) CreateRiskType(ctx context.Context, tenantID uint64, userID string, in *RiskTypeInput) (*RiskType, error) {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" {
		return nil, fmt.Errorf("风险名称必填")
	}
	if in.Level == "" {
		in.Level = RiskMid
	}
	switch in.Level {
	case RiskHigh, RiskMid, RiskLow:
	default:
		return nil, fmt.Errorf("风险等级须为 high/mid/low")
	}
	if in.Status == "" {
		in.Status = ObjectPublished
	}
	rt := &RiskType{ID: newID(), TenantID: tenantID, Name: in.Name, Level: in.Level,
		Triggers: in.Triggers, Policy: in.Policy, Status: in.Status, CreatedBy: userID}
	if err := e.repo.DB().WithContext(ctx).Create(rt).Error; err != nil {
		return nil, err
	}
	e.audit(ctx, tenantID, userID, "risktype.create", "risktype:"+rt.Name, map[string]any{"level": rt.Level})
	return rt, nil
}

func (e *Engine) UpdateRiskType(ctx context.Context, tenantID uint64, userID, id string, in *RiskTypeInput) (*RiskType, error) {
	rt := &RiskType{}
	if err := e.repo.DB().WithContext(ctx).Where("tenant_id = ? AND id = ?", tenantID, id).First(rt).Error; err != nil {
		return nil, ErrNotFound
	}
	if in.Name != "" {
		rt.Name = in.Name
	}
	if in.Level != "" {
		rt.Level = in.Level
	}
	rt.Triggers = in.Triggers
	rt.Policy = in.Policy
	rt.UpdatedAt = time.Now()
	if err := e.repo.DB().WithContext(ctx).Save(rt).Error; err != nil {
		return nil, err
	}
	e.audit(ctx, tenantID, userID, "risktype.update", "risktype:"+rt.Name, nil)
	return rt, nil
}

func (e *Engine) DeleteRiskType(ctx context.Context, tenantID uint64, userID, id string) error {
	if err := e.repo.DB().WithContext(ctx).Where("tenant_id = ? AND id = ?", tenantID, id).Delete(&RiskType{}).Error; err != nil {
		return err
	}
	e.audit(ctx, tenantID, userID, "risktype.delete", "risktype:"+id, nil)
	// 引用该风险的行动解除引用(行动不删)
	e.repo.DB().WithContext(ctx).Model(&Action{}).Where("tenant_id = ? AND risk_type_id = ?", tenantID, id).
		Update("risk_type_id", "")
	return nil
}

// RiskTypePolicy 行动引用的风险类型视图(审批/详情用)。
type RiskTypePolicy struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Level    string `json:"level"`
	Policy   string `json:"policy"`
	Triggers string `json:"triggers"`
}

// RiskPolicyFor 返回行动引用的风险控制策略(无引用返回 nil)。
func (e *Engine) RiskPolicyFor(ctx context.Context, tenantID uint64, action *Action) *RiskTypePolicy {
	if action == nil || action.RiskTypeID == "" {
		return nil
	}
	rt := &RiskType{}
	if err := e.repo.DB().WithContext(ctx).Where("tenant_id = ? AND id = ?", tenantID, action.RiskTypeID).First(rt).Error; err != nil {
		return nil
	}
	return &RiskTypePolicy{ID: rt.ID, Name: rt.Name, Level: rt.Level, Policy: rt.Policy, Triggers: rt.Triggers}
}

// ---- 行动影响声明 ----

// ComposeActionImpact 按绑定配置合成影响声明(open_bkn impact contract 的等价物)。
// 已声明的 Impact 优先(允许人写得更业务化);否则按绑定自动合成。
func ComposeActionImpact(a *Action) string {
	if strings.TrimSpace(a.Impact) != "" {
		return strings.TrimSpace(a.Impact)
	}
	var cfg ActionBindingConfig
	_ = jsonUnmarshalStrict(a.BindingConfig, &cfg)
	switch a.Binding {
	case ActionBindingRules:
		setCols := make([]string, 0, len(cfg.Effects))
		for _, eff := range cfg.Effects {
			setCols = append(setCols, eff.Column)
		}
		whereCols := make([]string, 0, len(cfg.Where))
		for _, w := range cfg.Where {
			whereCols = append(whereCols, w.Column)
		}
		return fmt.Sprintf("受治理 UPDATE %s:将更新字段 [%s](按 %s 定位,影响行数≤1);数据留在源库,平台不落任何业务数据",
			cfg.Table, strings.Join(setCols, ", "), strings.Join(whereCols, ", "))
	case ActionBindingAPI:
		method := cfg.Method
		if method == "" {
			method = "POST"
		}
		return fmt.Sprintf("受治理 API 调用 %s %s(审批通过后按冻结参数外呼,全程留痕)", method, cfg.URL)
	case ActionBindingMCP:
		return fmt.Sprintf("调用 MCP 服务工具 %s(服务端审计留痕)", cfg.ToolName)
	}
	return ""
}

func jsonUnmarshalStrict(raw types.JSON, out any) error {
	if len(raw) == 0 {
		return nil
	}
	return json.Unmarshal(raw, out)
}

// ApplyActionImpact 创建/更新行动时落影响声明:显式声明优先,否则按绑定合成。
func ApplyActionImpact(a *Action) {
	if strings.TrimSpace(a.Impact) == "" {
		a.Impact = composeBindingImpact(a)
	}
}

func composeBindingImpact(a *Action) string {
	saved := a.Impact
	a.Impact = ""
	composed := ComposeActionImpact(a)
	a.Impact = saved
	return composed
}

// ---- 域使用指南(SKILL) ----

// GenerateSkillDoc 按域当前内容自动生成使用指南(open_bkn SKILL.md 的等价物)。
func (e *Engine) GenerateSkillDoc(ctx context.Context, tenantID uint64, domainID string) (string, error) {
	dom, err := e.repo.GetDomain(ctx, tenantID, domainID)
	if err != nil {
		return "", err
	}
	objs, _ := e.repo.ListObjects(ctx, tenantID, domainID)
	rels, _ := e.repo.ListRelations(ctx, tenantID, domainID)
	acts, _ := e.repo.ListActions(ctx, tenantID, domainID)
	cqs, _ := e.repo.ListCQs(ctx, tenantID, domainID)

	var b strings.Builder
	fmt.Fprintf(&b, "# %s · Agent 使用指南\n\n> 本指南由业务建模模块按域内容自动生成,可在下方编辑补充业务口径。\n\n", dom.Name)
	b.WriteString("## 一、能回答什么\n\n")
	if len(cqs) == 0 {
		b.WriteString("- (尚未登记能力问题;建议按业务口径补充 Competency Questions)\n")
	}
	for _, cq := range cqs {
		ans := map[string]string{"ok": "可答", "partial": "部分可答", "no": "不可答", "": "待定"}[cq.Status]
		fmt.Fprintf(&b, "- %s(%s)\n", cq.Question, ans)
	}
	b.WriteString("\n## 二、业务对象\n\n")
	b.WriteString("| 对象 | 说明 |\n|---|---|\n")
	for _, o := range objs {
		if o.Status != ObjectPublished {
			continue
		}
		desc := o.Description
		if len(desc) > 40 {
			desc = desc[:40] + "…"
		}
		fmt.Fprintf(&b, "| %s | %s |\n", o.Name, desc)
	}
	b.WriteString("\n## 三、关系链路\n\n")
	pub := map[string]bool{}
	for _, o := range objs {
		pub[o.ID] = o.Status == ObjectPublished
	}
	nameOf := map[string]string{}
	for _, o := range objs {
		nameOf[o.ID] = o.Name
	}
	for _, r := range rels {
		if r.Status != ObjectPublished || !pub[r.FromObjectID] || !pub[r.ToObjectID] {
			continue
		}
		fmt.Fprintf(&b, "- %s —[%s]→ %s(%s)\n", nameOf[r.FromObjectID], r.Name, nameOf[r.ToObjectID], r.ViaType)
	}
	b.WriteString("\n## 四、可执行行动(全部受治理:低风险直执行/中风险先审批)\n\n")
	sort.Slice(acts, func(i, j int) bool { return acts[i].Name < acts[j].Name })
	for _, a := range acts {
		if a.Status != ObjectPublished {
			continue
		}
		fmt.Fprintf(&b, "- **%s**(%s,风险=%s):%s\n  影响:%s\n", a.Name, a.Binding, a.Risk, a.Description, ComposeActionImpact(&a))
	}
	fmt.Fprintf(&b, "\n## 五、纪律\n\n1. 先查证据(kg_search/kg_query_sql)再下结论,数字必须来自查询结果;\n2. 中风险行动如实告知审批单号,绝不虚构执行结果;\n3. 回答引用对象名/字段名,便于追问追溯。\n")
	return b.String(), nil
}

func (e *Engine) GetDomainSkill(ctx context.Context, tenantID uint64, domainID string) (string, bool, error) {
	dom, err := e.repo.GetDomain(ctx, tenantID, domainID)
	if err != nil {
		return "", false, err
	}
	if strings.TrimSpace(dom.SkillDoc) != "" {
		return dom.SkillDoc, false, nil
	}
	doc, err := e.GenerateSkillDoc(ctx, tenantID, domainID)
	return doc, true, err
}

func (e *Engine) SaveDomainSkill(ctx context.Context, tenantID uint64, userID, domainID, content string) error {
	dom, err := e.repo.GetDomain(ctx, tenantID, domainID)
	if err != nil {
		return err
	}
	dom.SkillDoc = content
	dom.UpdatedAt = time.Now()
	if err := e.repo.DB().WithContext(ctx).Model(&Domain{}).Where("id = ?", dom.ID).
		Update("skill_doc", content).Error; err != nil {
		return err
	}
	e.audit(ctx, tenantID, userID, "domain.skill", "domain:"+dom.Name, map[string]any{"chars": len(content)})
	return nil
}

// ---- .ontology 规格导出 ----

// ExportDomainOntology 渲染域的 .ontology 规格声明(单文件 markdown,可进 Git/AI 起草)。
func (e *Engine) ExportDomainOntology(ctx context.Context, tenantID uint64, domainID string) (string, error) {
	dom, err := e.repo.GetDomain(ctx, tenantID, domainID)
	if err != nil {
		return "", err
	}
	objs, _ := e.repo.ListObjects(ctx, tenantID, domainID)
	rels, _ := e.repo.ListRelations(ctx, tenantID, domainID)
	acts, _ := e.repo.ListActions(ctx, tenantID, domainID)
	cqs, _ := e.repo.ListCQs(ctx, tenantID, domainID)
	nameOf := map[string]string{}
	attrOf := map[string][]Attribute{}
	var metrics []Metric
	for _, o := range objs {
		nameOf[o.ID] = o.Name
		attrs, _ := e.repo.ListAttributes(ctx, tenantID, o.ID)
		attrOf[o.ID] = attrs
		ms, _ := e.repo.ListMetrics(ctx, tenantID, o.ID)
		metrics = append(metrics, ms...)
	}

	var b strings.Builder
	fmt.Fprintf(&b, "---\ntype: ontology\nid: %s\nname: %s\nformat: ontology\ntags: [WeKnora, 本体建模]\n---\n\n", dom.ID, dom.Name)
	fmt.Fprintf(&b, "# %s · 本体规格(.ontology)\n\n%s\n\n版本 IRI:%s\n\n", dom.Name, dom.Description, dom.IRI)

	b.WriteString("## Object Types\n\n")
	for _, o := range objs {
		fmt.Fprintf(&b, "---\ntype: object_type\nid: %s\nname: %s\n---\n\n## ObjectType: %s\n\n%s\n\n### Data Properties\n\n", o.ID, o.Name, o.Name, o.Description)
		b.WriteString("| Name | Display Name | Type | Required | Bind | Mask |\n|---|---|---|---|---|---|\n")
		for _, a := range attrOf[o.ID] {
			fmt.Fprintf(&b, "| %s | %s | %s | %v | %s | %s |\n", a.Name, a.Name, a.Type, a.Required, a.Bind, a.Mask)
		}
		b.WriteString("\n")
	}
	b.WriteString("## Relation Types\n\n")
	for _, r := range rels {
		fmt.Fprintf(&b, "---\ntype: relation_type\nid: %s\nname: %s\n---\n\n| Source | Target | Type | Via | Mapping |\n|---|---|---|---|---|\n| %s | %s | %s | %s | %s |\n\n",
			r.ID, r.Name, nameOf[r.FromObjectID], nameOf[r.ToObjectID], r.Status, r.ViaType, r.ViaNote)
	}
	b.WriteString("## Action Types\n\n")
	for _, a := range acts {
		fmt.Fprintf(&b, "---\ntype: action_type\nid: %s\nname: %s\n---\n\n绑定:%s · 风险:%s · 需审批:%v\n\n%s\n\n影响声明:%s\n\n",
			a.ID, a.Name, a.Binding, a.Risk, a.ApprovalRequired, a.Description, ComposeActionImpact(&a))
	}
	b.WriteString("## Metrics\n\n")
	for _, m := range metrics {
		fmt.Fprintf(&b, "- **%s**:%s\n", m.Name, m.Expr)
	}
	b.WriteString("\n## Competency Questions\n\n")
	for _, cq := range cqs {
		fmt.Fprintf(&b, "- %s(可答性:%s)\n", cq.Question, cq.Status)
	}
	if strings.TrimSpace(dom.SkillDoc) != "" {
		fmt.Fprintf(&b, "\n## Skill(使用指南)\n\n%s\n", dom.SkillDoc)
	}
	return b.String(), nil
}
