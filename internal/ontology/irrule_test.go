package ontology

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func mustParseIrDomain(t *testing.T, domain string) *irRuleDomain {
	t.Helper()
	d, err := parseIrDomain(domain)
	require.NoError(t, err)
	return d
}

func TestParseIrDomainGrammar(t *testing.T) {
	// 隐式 AND + company_ids 引用(旧式与 user. 前缀同义)。
	d := mustParseIrDomain(t, `[('company_id', 'in', company_ids)]`)
	require.Len(t, d.Terms, 1)
	require.Equal(t, "company_id", d.Terms[0].Field)
	require.Equal(t, "company_ids", d.Terms[0].ValueKind)

	d = mustParseIrDomain(t, `[('company_id','in',user.company_ids), ('state','=','posted')]`)
	require.Len(t, d.Terms, 2)
	require.Equal(t, "'posted'", d.Terms[1].Value) // 诊断值保留引号(canonical 文本)

	// 元组值 + not in。
	d = mustParseIrDomain(t, `[('state','not in',('cancel','draft'))]`)
	require.Equal(t, "literal", d.Terms[0].ValueKind)
	require.Contains(t, d.Terms[0].Value, "cancel")

	// 恒真惯用法 (1,'=',1)。
	d = mustParseIrDomain(t, `[(1,'=',1)]`)
	require.True(t, d.TrivialTrue)

	// m2m 命令形态在文法内(但分类器单独标注意义)。
	d = mustParseIrDomain(t, `[('tag_ids','in',[(6,0,[1,2])])]`)
	require.Equal(t, "m2m_command", d.Terms[0].ValueKind)

	// 显式 OR/AND/NOT 超出文法(宁严勿松)。
	for _, bad := range []string{
		`['|',('a','=','b'),('c','=','d')]`,
		`['&',('a','=','b'),('c','=','d')]`,
		`['!',('a','=','b')]`,
		`[('a','|','b')]`,
	} {
		_, err := parseIrDomain(bad)
		require.Error(t, err, bad)
	}
	// 不支持的 op。
	_, err := parseIrDomain(`[('x','child_of',[user.partner_id.id])]`)
	require.Error(t, err)
	// 算术拼接超出文法。
	_, err = parseIrDomain(`[('company_id','in',company_ids + [False])]`)
	require.Error(t, err)
	// 非 company_ids 的用户引用超出文法。
	_, err = parseIrDomain(`[('partner_id','in',[user.commercial_partner_id.id])]`)
	require.Error(t, err)
}

func TestClassifyIrRuleStrictness(t *testing.T) {
	fields := map[string]map[string]bool{"account.move": {"state": true, "company_id": true}}
	// global ∧ perm_read ∧ 文法内 ∧ 字段可解析 → translatable。
	v := classifyIrRule(irRuleRow{ID: 1, Model: "account.move", Global: true, PermRead: true,
		Domain: `[('state','in',('posted','draft'))]`}, fields)
	require.Equal(t, "translatable", v.Class)
	// company_id 豁免字段解析。
	v = classifyIrRule(irRuleRow{ID: 2, Model: "account.move", Global: true, PermRead: true,
		Domain: `[('company_id','in',company_ids)]`}, fields)
	require.Equal(t, "translatable", v.Class)
	// 组规则 → needs_review(宁严勿松)。
	v = classifyIrRule(irRuleRow{ID: 3, Model: "account.move", Global: false, PermRead: true,
		GroupNames: []string{"销售/用户"}, Domain: `[(1,'=',1)]`}, fields)
	require.Equal(t, "needs_review", v.Class)
	require.Contains(t, v.Reason, "group_rule")
	// 只写规则 → 不进读路径。
	v = classifyIrRule(irRuleRow{ID: 4, Model: "account.move", Global: true, PermRead: false,
		Domain: `[(1,'=',1)]`}, fields)
	require.Equal(t, "needs_review", v.Class)
	require.Contains(t, v.Reason, "perm_read_false")
	// 未知字段。
	v = classifyIrRule(irRuleRow{ID: 5, Model: "account.move", Global: true, PermRead: true,
		Domain: `[('nope','=','x')]`}, fields)
	require.Equal(t, "needs_review", v.Class)
	require.Contains(t, v.Reason, "unknown_field:nope")
	// 解析失败。
	v = classifyIrRule(irRuleRow{ID: 6, Model: "account.move", Global: true, PermRead: true,
		Domain: `['|',('a','=','b'),('c','=','d')]`}, fields)
	require.Equal(t, "needs_review", v.Class)
	require.Contains(t, v.Reason, "parse_error")
}

// C1 报告:sqlite 夹具模拟 odoo 元数据表,dry_run 全程只读。
func TestDryRunPolicyDerivation(t *testing.T) {
	e, _ := newTestEngine(t)
	ctx := context.Background()
	src, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "irrule.db")), &gorm.Config{})
	require.NoError(t, err)
	statements := []string{
		`CREATE TABLE ir_model (id INTEGER PRIMARY KEY, model TEXT)`,
		`CREATE TABLE ir_rule (id INTEGER PRIMARY KEY, model_id INTEGER, "global" BOOLEAN, perm_read BOOLEAN, active BOOLEAN, domain_force TEXT)`,
		`CREATE TABLE rule_group_rel (rule_group_id INTEGER, group_id INTEGER)`,
		`CREATE TABLE res_groups (id INTEGER PRIMARY KEY, name TEXT)`,
		`CREATE TABLE ir_model_fields (id INTEGER PRIMARY KEY, model_id INTEGER, name TEXT)`,
		`INSERT INTO ir_model VALUES (1,'account.move'),(2,'sale.order')`,
		// account.move:1 条可翻译 global、1 条只写、1 条失效。
		`INSERT INTO ir_rule VALUES (11,1,1,1,1,'[(''state'',''in'',(''posted'',''draft''))]')`,
		`INSERT INTO ir_rule VALUES (12,1,1,0,1,'[(1,''='',1)]')`,
		`INSERT INTO ir_rule VALUES (13,1,1,1,0,'[(''state'',''='',''x'')]')`,
		// sale.order:1 条组规则(挂两组)、1 条含显式 OR。
		`INSERT INTO ir_rule VALUES (21,2,0,1,1,'[(1,''='',1)]')`,
		`INSERT INTO ir_rule VALUES (22,2,1,1,1,'[''|'',(''a'',''='',''b''),(''c'',''='',''d'')]')`,
		`INSERT INTO rule_group_rel VALUES (21,101),(21,102)`,
		`INSERT INTO res_groups VALUES (101,'销售/用户'),(102,'销售/经理')`,
		`INSERT INTO ir_model_fields VALUES (1,1,'state'),(2,1,'company_id'),(3,2,'name')`,
	}
	for _, statement := range statements {
		require.NoError(t, src.Exec(statement).Error, statement)
	}
	e.dbReadOpen = func(context.Context, *Connection) (*gorm.DB, func(), error) {
		return src, func() {}, nil
	}
	require.NoError(t, e.repo.CreateConnection(ctx, &Connection{ID: newID(), TenantID: 91,
		Name: "src", Kind: ConnKindDB, DBType: "postgres", Status: ConnOK}))
	conns, err := e.repo.ListConnections(ctx, 91)
	require.NoError(t, err)
	require.NotEmpty(t, conns)

	report, err := e.DryRunPolicyDerivation(ctx, 91, conns[0].ID)
	require.NoError(t, err)
	require.Equal(t, 5, report.Total)
	require.Equal(t, 1, report.Translatable, "仅规则 11 完全落进文法")
	require.Equal(t, 4, report.NeedsReview)
	// byModel 汇总。
	byModel := map[string]PolicyDryRunModel{}
	for _, row := range report.ByModel {
		byModel[row.Model] = row
	}
	require.Equal(t, 3, byModel["account.move"].Total)
	require.Equal(t, 1, byModel["account.move"].Translatable)
	require.Equal(t, 2, byModel["sale.order"].Total)
	// byGroup:组规则归组计数,映射未配置恒 false。
	require.Len(t, report.ByGroup, 2)
	for _, g := range report.ByGroup {
		require.Equal(t, 1, g.Rules)
		require.False(t, g.Mapped)
	}
	// 样本携带原因码。
	require.NotEmpty(t, report.Samples)
	_ = time.Now
}
