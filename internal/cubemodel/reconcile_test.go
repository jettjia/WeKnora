package cubemodel

import (
	"strings"
	"testing"
)

func TestReconcileSQLOnScopeDeclaration(t *testing.T) {
	// 与生成的 Cube 模型同源:同一 scope 谓词(cubeColumn=false 裸列),同一转义。
	postgres := sample()
	postgres.Objects[0].Dialect = "postgres"
	postgres.Objects[0].Schema = "public"
	postgres.Objects[0].Table = "sale_order_line"
	postgres.Objects[0].Where = []ScopeFilterSpec{{AttributeID: "flag", Operator: "equals", Values: []string{"out_invoice"}}}
	// total(sum) + scope
	total := MetricSpec{ID: "total", Type: "sum", AttributeID: "amount",
		Filters: []ScopeFilterSpec{{AttributeID: "flag", Operator: "equals", Values: []string{"posted"}}}}
	got, err := ReconcileSQL(postgres.Objects[0], total)
	if err != nil {
		t.Fatal(err)
	}
	want := `SELECT SUM(CASE WHEN "Flag" = 'posted' THEN "Amount" END) AS reconcile_value FROM (SELECT * FROM "public"."sale_order_line" WHERE "Flag" = 'out_invoice') s`
	if got != want {
		t.Fatalf("sum reconcile mismatch:\n got %s\nwant %s", got, want)
	}
	// count + scope
	count := MetricSpec{ID: "count", Type: "count",
		Filters: []ScopeFilterSpec{{AttributeID: "flag", Operator: "notEquals", Values: []string{"draft", "cancel"}}}}
	got, err = ReconcileSQL(postgres.Objects[0], count)
	if err != nil {
		t.Fatal(err)
	}
	want = `SELECT COUNT(CASE WHEN "Flag" NOT IN ('draft', 'cancel') THEN 1 END) AS reconcile_value FROM (SELECT * FROM "public"."sale_order_line" WHERE "Flag" = 'out_invoice') s`
	if got != want {
		t.Fatalf("count reconcile mismatch:\n got %s\nwant %s", got, want)
	}
	// 无 scope 的度量保留对象行域;行域也无时退化为普通聚合
	plain := MetricSpec{ID: "avg", Type: "avg", AttributeID: "amount"}
	got, err = ReconcileSQL(postgres.Objects[0], plain)
	if err != nil {
		t.Fatal(err)
	}
	want = `SELECT AVG("Amount") AS reconcile_value FROM (SELECT * FROM "public"."sale_order_line" WHERE "Flag" = 'out_invoice') s`
	if got != want {
		t.Fatalf("scoped-object plain metric mismatch:\n got %s\nwant %s", got, want)
	}
	bare := postgres.Objects[0]
	bare.Where = nil
	got, err = ReconcileSQL(bare, plain)
	if err != nil {
		t.Fatal(err)
	}
	want = `SELECT AVG("Amount") AS reconcile_value FROM (SELECT * FROM "public"."sale_order_line") s`
	if got != want {
		t.Fatalf("plain reconcile mismatch:\n got %s\nwant %s", got, want)
	}
	// MySQL 方言反引号 + 字面量 f-string 转义一致
	mysql := sample().Objects[0]
	mysql.Where = []ScopeFilterSpec{{AttributeID: "flag", Operator: "equals", Values: []string{"it's{x}"}}}
	got, err = ReconcileSQL(mysql, MetricSpec{ID: "count", Type: "count"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "`Flag` = 'it''s{{x}}'") {
		t.Fatalf("mysql escaping mismatch: %s", got)
	}
}

func TestReconcileSQLRejectsInvalidSpecs(t *testing.T) {
	o := sample().Objects[0]
	if _, err := ReconcileSQL(o, MetricSpec{ID: "bad", Type: "sum", AttributeID: "nope"}); err == nil {
		t.Fatal("unknown attribute must error")
	}
	if _, err := ReconcileSQL(o, MetricSpec{ID: "bad", Type: "median"}); err == nil {
		t.Fatal("unsupported aggregation must error")
	}
	bad := o
	bad.Where = []ScopeFilterSpec{{AttributeID: "nope", Operator: "equals", Values: []string{"x"}}}
	if _, err := ReconcileSQL(bad, MetricSpec{ID: "count", Type: "count"}); err == nil {
		t.Fatal("unknown where attribute must error")
	}
}

func TestWhereProbeSQL(t *testing.T) {
	o := sample().Objects[0]
	o.Where = []ScopeFilterSpec{{AttributeID: "flag", Operator: "equals", Values: []string{"out_invoice"}}}
	got, err := WhereProbeSQL(o)
	if err != nil {
		t.Fatal(err)
	}
	// 有界:内层 LIMIT 1;判定对象是候选 where 本身(裸列,非 Cube 引用)。
	want := "SELECT COUNT(*) AS reconcile_value FROM (SELECT 1 FROM `Sales`.`Order` WHERE `Flag` = 'out_invoice' LIMIT 1) s"
	if got != want {
		t.Fatalf("probe mismatch:\n got %s\nwant %s", got, want)
	}
	if _, err := WhereProbeSQL(sample().Objects[0]); err == nil {
		t.Fatal("probe without a row domain must error")
	}
}
