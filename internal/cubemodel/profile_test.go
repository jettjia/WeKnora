package cubemodel

import (
	"strings"
	"testing"
)

func TestProfileScanSQLSingleScan(t *testing.T) {
	o := sample().Objects[0]
	o.Dialect = "postgres"
	o.Schema = "public"
	o.Table = "account_move"
	o.Where = []ScopeFilterSpec{{AttributeID: "flag", Operator: "equals", Values: []string{"out_invoice"}}}
	// amount 列无 scope 引用,扫描应附带 where 列(flag)以计算命中率
	got, err := ProfileScanSQL(o, AttributeSpec{ID: "amount", Column: "Amount", Type: "number"}, 100000)
	if err != nil {
		t.Fatal(err)
	}
	want := `SELECT "Amount" AS v, COUNT(*) AS c, SUM(CASE WHEN "Flag" = 'out_invoice' THEN 1 ELSE 0 END) AS hc FROM (SELECT "Amount", "Flag" FROM "public"."account_move" LIMIT 100000) s GROUP BY "Amount" ORDER BY c DESC LIMIT 34`
	if got != want {
		t.Fatalf("profile scan mismatch:\n got %s\nwant %s", got, want)
	}
	// 被画像列本身就是 where 引用列:内层不重复选列
	got, err = ProfileScanSQL(o, AttributeSpec{ID: "flag", Column: "Flag", Type: "string"}, 100000)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, `(SELECT "Flag" FROM "public"."account_move" LIMIT 100000)`) {
		t.Fatalf("where-column dedup failed: %s", got)
	}
	// 无 where:无 hc 列
	bare := o
	bare.Where = nil
	got, err = ProfileScanSQL(bare, AttributeSpec{ID: "amount", Column: "Amount", Type: "number"}, 1000)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(got, "hc") || strings.Contains(got, "SUM") {
		t.Fatalf("no-where scan must omit hit column: %s", got)
	}
	if !strings.HasSuffix(got, "LIMIT 34") {
		t.Fatalf("fan-out bound missing: %s", got)
	}
}

func TestProfileScanSQLRejectsBadInput(t *testing.T) {
	o := sample().Objects[0]
	if _, err := ProfileScanSQL(o, AttributeSpec{ID: "nope", Column: "X", Type: "string"}, 100); err == nil {
		t.Fatal("unknown attribute must error")
	}
	if _, err := ProfileScanSQL(o, AttributeSpec{ID: "amount", Column: "Amount", Type: "number"}, 0); err == nil {
		t.Fatal("non-positive sample must error")
	}
	bad := o
	bad.Where = []ScopeFilterSpec{{AttributeID: "nope", Operator: "equals", Values: []string{"x"}}}
	if _, err := ProfileScanSQL(bad, AttributeSpec{ID: "amount", Column: "Amount", Type: "number"}, 100); err == nil {
		t.Fatal("unknown where attribute must error")
	}
}

func TestEstimateRowsSQL(t *testing.T) {
	pg := sample().Objects[0]
	pg.Dialect = "postgres"
	pg.Schema = "public"
	pg.Table = "orders"
	if got := EstimateRowsSQL(pg); got != `SELECT reltuples::bigint AS est FROM pg_class WHERE oid = to_regclass('"public"."orders"')` {
		t.Fatalf("postgres estimate mismatch: %s", got)
	}
	my := sample().Objects[0]
	my.Dialect = "mysql"
	my.Schema = ""
	if got := EstimateRowsSQL(my); got != "SELECT TABLE_ROWS AS est FROM information_schema.TABLES WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'Order'" {
		t.Fatalf("mysql estimate mismatch: %s", got)
	}
	if got := EstimateRowsSQL(func() ObjectSpec { x := sample().Objects[0]; x.Dialect = "sqlserver"; return x }()); got != "" {
		t.Fatalf("unsupported dialect must yield empty, got %s", got)
	}
}

func TestObjectWhereSQL(t *testing.T) {
	o := sample().Objects[0]
	if got, err := ObjectWhereSQL(o); err != nil || got != "" {
		t.Fatalf("empty where mismatch: %q %v", got, err)
	}
	o.Where = []ScopeFilterSpec{{AttributeID: "flag", Operator: "equals", Values: []string{"posted"}}}
	got, err := ObjectWhereSQL(o)
	if err != nil || got != "`Flag` = 'posted'" {
		t.Fatalf("where mismatch: %q %v", got, err)
	}
}
