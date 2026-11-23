package ontology

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/Tencent/WeKnora/internal/logger"
)

// P2 §6.1 ir_rule 文法与组合语义(docs/design/ontology-platform-refactor-plan.md)。
//
// 文法(v4 必修⑥,宁严勿松):
//	domain  := '[' term (',' term)* ']'          —— 仅隐式 AND
//	term    := '[' field ',' op ',' value ']'
//	field   := <ir_model_fields.name>(限当前模型) | company_id
//	op      := '=' | '!=' | 'in' | 'not in'
//	value   := literal | company_ids | user.company_ids | [(6,0,ids)]
//
// 组合语义(Odoo 实际行为):
//	global=true 规则彼此 AND,作用于所有主体;用户所属组的非全局规则彼此 OR;
//	有效行域 = AND(全局组, 用户组规则 OR);无适用组规则时仅全局生效;
//	模型存在组规则而用户不在任何适用组 → 默认拒绝;perm_read=false 不进读路径。
//
// 安全红线:只投影「AND 语义可完整表达」的规则——任何 OR/组歧义 → needs_review。
// 组合语义的完整实现(含用户组 OR 分支与默认拒绝)在派生步(③);本文件的
// 分类器是它的前置:dry_run 必须先把 187 条规则的「可机械翻译性」量化。

// irRuleTerm is one parsed ['field','op',value] element.
type irRuleTerm struct {
	Field     string
	Op        string
	Value     string // 值表达式的 canonical 文本(诊断用)
	ValueKind string // literal | company_ids | m2m_command
	Trivial   bool   // (1,'=',1):恒真,AND 组合下无约束
}

// irRuleDomain is a parsed domain_force. ImplicitAND=false 即超出文法。
type irRuleDomain struct {
	Terms       []irRuleTerm
	ImplicitAND bool
	TrivialTrue bool // 整条域就是 (1,'=',1)
}

type irRuleParser struct {
	s   string
	pos int
}

var irRuleSupportedOps = map[string]bool{"=": true, "!=": true, "in": true, "not in": true}

// parseIrDomain parses the supported subset; ANY construct outside the grammar
// (显式 &/|/!、不支持的 op、算术拼接、未知引用形态)返回 error —— 调用方一律
// needs_review,绝不猜测语义。
func parseIrDomain(domain string) (*irRuleDomain, error) {
	p := &irRuleParser{s: domain}
	p.skipWS()
	d, err := p.parseList()
	if err != nil {
		return nil, err
	}
	p.skipWS()
	if p.pos != len(p.s) {
		return nil, fmt.Errorf("trailing characters at %d", p.pos)
	}
	return d, nil
}

func (p *irRuleParser) skipWS() {
	for p.pos < len(p.s) && (p.s[p.pos] == ' ' || p.s[p.pos] == '\t' || p.s[p.pos] == '\n' || p.s[p.pos] == '\r') {
		p.pos++
	}
}

func (p *irRuleParser) peek() byte {
	if p.pos < len(p.s) {
		return p.s[p.pos]
	}
	return 0
}

func (p *irRuleParser) expect(ch byte) error {
	p.skipWS()
	if p.peek() != ch {
		return fmt.Errorf("expected %q at %d, got %q", ch, p.pos, string(p.peek()))
	}
	p.pos++
	return nil
}

func (p *irRuleParser) parseList() (*irRuleDomain, error) {
	if err := p.expect('['); err != nil {
		return nil, err
	}
	d := &irRuleDomain{ImplicitAND: true}
	p.skipWS()
	if p.peek() == ']' {
		p.pos++
		return d, nil
	}
	for {
		p.skipWS()
		switch {
		case p.peek() == '\'' || p.peek() == '"':
			// 引号包裹的显式连接词或域内字面量结构——只认 '&'|'|' 为不支持。
			token, err := p.parseString()
			if err != nil {
				return nil, err
			}
			if token == "&" || token == "|" || token == "!" {
				return nil, fmt.Errorf("explicit %q operator outside supported AND grammar", token)
			}
			return nil, fmt.Errorf("unsupported top-level token %q", token)
		case p.peek() == '&' || p.peek() == '|':
			return nil, fmt.Errorf("explicit %q operator outside supported AND grammar", string(p.peek()))
		case p.peek() == '!':
			return nil, fmt.Errorf("explicit ! operator outside supported AND grammar")
		case p.peek() == '[' || p.peek() == '(':
			term, err := p.parseTerm()
			if err != nil {
				return nil, err
			}
			d.Terms = append(d.Terms, *term)
		default:
			return nil, fmt.Errorf("unsupported element at %d", p.pos)
		}
		p.skipWS()
		if p.peek() == ',' {
			p.pos++
			continue
		}
		if p.peek() == ']' {
			p.pos++
			break
		}
		return nil, fmt.Errorf("expected ',' or ']' at %d", p.pos)
	}
	if len(d.Terms) == 1 && d.Terms[0].Trivial {
		d.TrivialTrue = true
	}
	return d, nil
}

// parseTerm parses ('field','op',value) —— Odoo 惯用圆括号(方括号同义接受);
// field may be the literal number 1 (Odoo's tautology idiom (1,'=',1)).
func (p *irRuleParser) parseTerm() (*irRuleTerm, error) {
	p.skipWS()
	open := p.peek()
	if open != '(' && open != '[' {
		return nil, fmt.Errorf("expected term at %d, got %q", p.pos, string(open))
	}
	p.pos++
	p.skipWS()
	term := &irRuleTerm{}
	// field: quoted identifier or the number 1 (tautology).
	if p.peek() == '\'' || p.peek() == '"' {
		field, err := p.parseString()
		if err != nil {
			return nil, err
		}
		term.Field = field
	} else if p.peek() >= '0' && p.peek() <= '9' {
		num, err := p.parseNumber()
		if err != nil {
			return nil, err
		}
		term.Field = num
	} else {
		return nil, fmt.Errorf("unsupported field form at %d", p.pos)
	}
	if err := p.expect(','); err != nil {
		return nil, err
	}
	op, err := p.parseString()
	if err != nil {
		return nil, err
	}
	term.Op = op
	if err := p.expect(','); err != nil {
		return nil, err
	}
	value, kind, err := p.parseValue()
	if err != nil {
		return nil, err
	}
	term.Value, term.ValueKind = value, kind
	p.skipWS()
	closeCh := byte(')')
	if open == '[' {
		closeCh = ']'
	}
	if err := p.expect(closeCh); err != nil {
		return nil, err
	}
	// 恒真惯用法 (1,'=',1)。
	if term.Field == "1" && term.Op == "=" && term.Value == "1" {
		term.Trivial = true
	}
	if !irRuleSupportedOps[term.Op] {
		return nil, fmt.Errorf("unsupported op %q", term.Op)
	}
	return term, nil
}

func (p *irRuleParser) parseString() (string, error) {
	p.skipWS()
	quote := p.peek()
	if quote != '\'' && quote != '"' {
		return "", fmt.Errorf("expected quoted string at %d", p.pos)
	}
	p.pos++
	var b strings.Builder
	for p.pos < len(p.s) {
		ch := p.s[p.pos]
		if ch == '\\' && p.pos+1 < len(p.s) {
			b.WriteByte(p.s[p.pos+1])
			p.pos += 2
			continue
		}
		if ch == quote {
			p.pos++
			return b.String(), nil
		}
		b.WriteByte(ch)
		p.pos++
	}
	return "", fmt.Errorf("unterminated string at %d", p.pos)
}

func (p *irRuleParser) parseNumber() (string, error) {
	p.skipWS()
	start := p.pos
	for p.pos < len(p.s) && ((p.s[p.pos] >= '0' && p.s[p.pos] <= '9') || p.s[p.pos] == '.' || p.s[p.pos] == '-') {
		p.pos++
	}
	if p.pos == start {
		return "", fmt.Errorf("expected number at %d", p.pos)
	}
	return p.s[start:p.pos], nil
}

// parseValue classifies the value expression. Outside the grammar → error.
func (p *irRuleParser) parseValue() (string, string, error) {
	p.skipWS()
	switch ch := p.peek(); {
	case ch == '\'' || ch == '"':
		s, err := p.parseString()
		if err != nil {
			return "", "", err
		}
		return "'" + s + "'", "literal", nil
	case ch == '-' || (ch >= '0' && ch <= '9'):
		n, err := p.parseNumber()
		if err != nil {
			return "", "", err
		}
		return n, "literal", nil
	case ch == '(':
		// 元组:字面量元组 ('a','b') 或 m2m 命令 (6,0,ids)。
		elements, kind, err := p.parseTuple()
		if err != nil {
			return "", "", err
		}
		return "(" + strings.Join(elements, ",") + ")", kind, nil
	case ch == '[':
		// 列表值:仅接受 m2m 命令形态 [(6,0,[...])]。
		elements, kind, err := p.parseTuple() // 列表与元组在文法内同构
		if err != nil {
			return "", "", err
		}
		return "[" + strings.Join(elements, ",") + "]", kind, nil
	case isIdentStart(ch):
		ref, err := p.parseIdentifier()
		if err != nil {
			return "", "", err
		}
		// 计算上下文变量:company_ids(旧式)与 user.company_ids 同义;
		// 其余引用(user.*、环境变量、算术拼接)一律超出文法。
		if ref == "company_ids" || ref == "user.company_ids" {
			return ref, "company_ids", nil
		}
		return "", "", fmt.Errorf("unsupported value reference %q", ref)
	default:
		return "", "", fmt.Errorf("unsupported value at %d", p.pos)
	}
}

func (p *irRuleParser) parseTuple() ([]string, string, error) {
	open := p.peek()
	if err := p.expect(open); err != nil {
		return nil, "", err
	}
	closeCh := byte(')')
	if open == '[' {
		closeCh = ']'
	}
	var elements []string
	kind := "literal"
	p.skipWS()
	if p.peek() == closeCh {
		p.pos++
		return elements, kind, nil
	}
	for {
		p.skipWS()
		// m2m 命令识别:(6, 0, [ids]) / (6,0,ids)。
		if p.peek() >= '0' && p.peek() <= '9' {
			num, err := p.parseNumber()
			if err != nil {
				return nil, "", err
			}
			if num == "6" {
				kind = "m2m_command"
			}
			elements = append(elements, num)
		} else if p.peek() == '\'' || p.peek() == '"' {
			s, err := p.parseString()
			if err != nil {
				return nil, "", err
			}
			elements = append(elements, "'"+s+"'")
		} else if p.peek() == '[' || p.peek() == '(' {
			inner, innerKind, err := p.parseTuple()
			if err != nil {
				return nil, "", err
			}
			if innerKind == "m2m_command" {
				kind = "m2m_command"
			}
			elements = append(elements, strings.Join(inner, ","))
		} else if isIdentStart(p.peek()) {
			ref, err := p.parseIdentifier()
			if err != nil {
				return nil, "", err
			}
			if ref != "company_ids" && ref != "user.company_ids" && ref != "False" && ref != "True" && ref != "None" {
				return nil, "", fmt.Errorf("unsupported tuple reference %q", ref)
			}
			elements = append(elements, ref)
		} else {
			return nil, "", fmt.Errorf("unsupported tuple element at %d", p.pos)
		}
		p.skipWS()
		if p.peek() == ',' {
			p.pos++
			continue
		}
		if p.peek() == closeCh {
			p.pos++
			break
		}
		return nil, "", fmt.Errorf("expected ',' or %q at %d", string(closeCh), p.pos)
	}
	return elements, kind, nil
}

func (p *irRuleParser) parseIdentifier() (string, error) {
	p.skipWS()
	start := p.pos
	for p.pos < len(p.s) && (isIdentPart(p.s[p.pos]) || p.s[p.pos] == '.') {
		p.pos++
	}
	if p.pos == start {
		return "", fmt.Errorf("expected identifier at %d", p.pos)
	}
	return p.s[start:p.pos], nil
}

func isIdentStart(ch byte) bool {
	return ch == '_' || (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z')
}

func isIdentPart(ch byte) bool { return isIdentStart(ch) || (ch >= '0' && ch <= '9') }

// ---- 分类与 dry_run ----

type irRuleRow struct {
	ID         int64
	Model      string
	Global     bool
	PermRead   bool
	Active     bool
	Domain     string
	GroupNames []string
}

type irRuleVerdict struct {
	Row    irRuleRow
	Class  string // translatable | needs_review
	Reason string // 首个原因;多原因以「;」拼接(诊断全量,判定取最严)
}

// classifyIrRule 宁严勿松:translatable 仅当 global ∧ perm_read ∧ 域完全落在
// 文法内 ∧ 字段可在当前模型解析。组规则(OR/组歧义)与只写规则一律 needs_review。
func classifyIrRule(row irRuleRow, fieldsByModel map[string]map[string]bool) irRuleVerdict {
	verdict := irRuleVerdict{Row: row, Class: "translatable"}
	reasons := []string{}
	fail := func(reason string) {
		reasons = append(reasons, reason)
		verdict.Class = "needs_review"
	}
	if !row.PermRead {
		fail("perm_read_false(只约束写,不进读路径)")
	}
	if !row.Global {
		fail("group_rule(组规则 OR/组歧义,宁严勿松)")
	}
	domain, err := parseIrDomain(row.Domain)
	if err != nil {
		fail("parse_error:" + clipRunes(err.Error(), 120))
	} else {
		fields := fieldsByModel[row.Model]
		for _, term := range domain.Terms {
			if term.Trivial {
				continue // (1,'=',1):AND 下的无约束,可安全投影
			}
			if fields != nil && !fields[term.Field] && term.Field != "company_id" {
				fail("unknown_field:" + term.Field)
			}
			if term.ValueKind == "m2m_command" {
				fail("m2m_command_value(需要 Many2many 语义,超出 AND 投影)")
			}
		}
	}
	verdict.Reason = strings.Join(reasons, "; ")
	return verdict
}

// irGroupName renders one res_groups.name cell: modern Odoo stores a JSONB i18n
// object {"en_US":…,"zh_CN":…}; plain text passes through untouched.
func irGroupName(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if !strings.HasPrefix(trimmed, "{") {
		return trimmed
	}
	var i18n map[string]string
	if json.Unmarshal([]byte(trimmed), &i18n) != nil {
		return trimmed
	}
	if v := i18n["zh_CN"]; v != "" {
		return v
	}
	if v := i18n["en_US"]; v != "" {
		return v
	}
	for _, v := range i18n {
		return v
	}
	return ""
}

// PolicyDryRunReport is the C1 report: 187 条规则的可翻译性量化,byGroup 支撑
// 组映射的客户配置成本评估(⚑4)。
type PolicyDryRunReport struct {
	Total        int                  `json:"total"`
	Translatable int                  `json:"translatable"`
	NeedsReview  int                  `json:"needs_review"`
	ByModel      []PolicyDryRunModel  `json:"byModel"`
	ByGroup      []PolicyDryRunGroup  `json:"byGroup"`
	Samples      []PolicyDryRunSample `json:"samples"`
}

type PolicyDryRunModel struct {
	Model        string `json:"model"`
	Total        int    `json:"total"`
	Translatable int    `json:"translatable"`
	NeedsReview  int    `json:"needs_review"`
}

type PolicyDryRunGroup struct {
	Group  string `json:"group"`
	Rules  int    `json:"rules"`
	Mapped bool   `json:"mapped"` // res_groups→本体成员映射未配置前恒 false(⚑4)
}

type PolicyDryRunSample struct {
	RuleID int64  `json:"ruleId"`
	Model  string `json:"model"`
	Class  string `json:"class"`
	Reason string `json:"reason,omitempty"`
	Domain string `json:"domain"`
}

// DryRunPolicyDerivation reads ir_rule/ir_model_fields/res_groups from the
// given source connection and classifies every rule. Pure platform reads;
// 逐组 dry_run 通过前派生策略不生成(§6.1 红线)。
func (e *Engine) DryRunPolicyDerivation(ctx context.Context, tenantID uint64, connectionID string) (*PolicyDryRunReport, error) {
	conn, err := e.repo.GetConnection(ctx, tenantID, connectionID)
	if err != nil {
		return nil, err
	}
	if conn == nil || conn.Kind != ConnKindDB {
		return nil, invalidInput("策略派生 dry-run 只支持数据库连接")
	}
	open := e.dbReadOpen
	if open == nil {
		open = e.openDBRead
	}
	db, cleanup, err := open(ctx, conn)
	if err != nil {
		return nil, err
	}
	defer cleanup()

	// 1) 规则本体。
	type ruleScan struct {
		ID       *int64
		Model    *string
		Global   *bool
		PermRead *bool
		Active   *bool
		Domain   *string
	}
	ruleRows := []ruleScan{}
	if err := db.WithContext(ctx).Raw(`SELECT r.id, m.model, r."global", r.perm_read, r.active, r.domain_force AS domain
		FROM ir_rule r JOIN ir_model m ON m.id = r.model_id ORDER BY r.id`).
		Scan(&ruleRows).Error; err != nil {
		return nil, err
	}
	// 2) 组归属。
	type groupScan struct {
		RuleID    *int64
		GroupName *string
	}
	groupRows := []groupScan{}
	// 关系表在 Odoo 各版本间叫法不一(新版 ir_rule_group_rel / 本环境 rule_group_rel,
	// rule_group_id 即 ir_rule.id);组名是 JSONB i18n 对象,由 Go 侧解析。
	if err := db.WithContext(ctx).Raw(`SELECT rel.rule_group_id AS rule_id, g.name AS group_name
		FROM rule_group_rel rel JOIN res_groups g ON g.id = rel.group_id ORDER BY rel.rule_group_id`).
		Scan(&groupRows).Error; err != nil {
		return nil, err
	}
	groupsByRule := map[int64][]string{}
	for _, gr := range groupRows {
		if gr.RuleID == nil || gr.GroupName == nil {
			continue
		}
		name := irGroupName(*gr.GroupName)
		if name != "" {
			groupsByRule[*gr.RuleID] = append(groupsByRule[*gr.RuleID], name)
		}
	}
	// 3) 模型字段全集(限规则涉及的模型)。
	type fieldScan struct {
		Model     *string
		FieldName *string
	}
	fieldRows := []fieldScan{}
	if err := db.WithContext(ctx).Raw(`SELECT m.model, f.name AS field_name FROM ir_model_fields f
		JOIN ir_model m ON m.id = f.model_id
		WHERE m.model IN (SELECT DISTINCT m2.model FROM ir_rule r2 JOIN ir_model m2 ON m2.id = r2.model_id)`).
		Scan(&fieldRows).Error; err != nil {
		return nil, err
	}
	fieldsByModel := map[string]map[string]bool{}
	for _, fr := range fieldRows {
		if fr.Model == nil || fr.FieldName == nil {
			continue
		}
		if fieldsByModel[*fr.Model] == nil {
			fieldsByModel[*fr.Model] = map[string]bool{}
		}
		fieldsByModel[*fr.Model][*fr.FieldName] = true
	}

	report := &PolicyDryRunReport{ByModel: []PolicyDryRunModel{}, ByGroup: []PolicyDryRunGroup{}, Samples: []PolicyDryRunSample{}}
	modelRows := map[string]*PolicyDryRunModel{}
	groupRuleCount := map[string]int{}
	byModelOrder := []string{}
	for _, rr := range ruleRows {
		if rr.ID == nil || rr.Model == nil || rr.Global == nil || rr.PermRead == nil || rr.Active == nil || rr.Domain == nil {
			continue
		}
		row := irRuleRow{ID: *rr.ID, Model: *rr.Model, Global: *rr.Global, PermRead: *rr.PermRead,
			Active: *rr.Active, Domain: *rr.Domain, GroupNames: groupsByRule[*rr.ID]}
		verdict := classifyIrRule(row, fieldsByModel)
		if !row.Active {
			// 失效规则不进读路径,也不算可翻译:归 needs_review 并注明。
			verdict.Class = "needs_review"
			verdict.Reason = strings.Join([]string{"inactive_rule(规则已停用)", verdict.Reason}, "; ")
		}
		report.Total++
		if verdict.Class == "translatable" {
			report.Translatable++
		} else {
			report.NeedsReview++
		}
		mr, ok := modelRows[row.Model]
		if !ok {
			mr = &PolicyDryRunModel{Model: row.Model}
			modelRows[row.Model] = mr
			byModelOrder = append(byModelOrder, row.Model)
		}
		mr.Total++
		if verdict.Class == "translatable" {
			mr.Translatable++
		} else {
			mr.NeedsReview++
		}
		if !row.Global {
			for _, g := range row.GroupNames {
				groupRuleCount[g]++
			}
		}
		if verdict.Class == "needs_review" && len(report.Samples) < 12 {
			report.Samples = append(report.Samples, PolicyDryRunSample{
				RuleID: row.ID, Model: row.Model, Class: verdict.Class, Reason: verdict.Reason,
				Domain: clipRunes(row.Domain, 160),
			})
		}
	}
	for _, model := range byModelOrder {
		report.ByModel = append(report.ByModel, *modelRows[model])
	}
	for group, count := range groupRuleCount {
		report.ByGroup = append(report.ByGroup, PolicyDryRunGroup{Group: group, Rules: count, Mapped: false})
	}
	sort.Slice(report.ByGroup, func(i, j int) bool { return report.ByGroup[i].Rules > report.ByGroup[j].Rules })
	logger.Infof(ctx, "[ontology] policy derivation dry-run: total=%d translatable=%d needs_review=%d",
		report.Total, report.Translatable, report.NeedsReview)
	return report, nil
}
