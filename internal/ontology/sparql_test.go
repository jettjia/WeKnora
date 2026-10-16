package ontology

import (
	"strings"
	"testing"
)

func TestValidateSparqlQuery(t *testing.T) {
	// SELECT 无 LIMIT → 自动追加 LIMIT 100
	q, err := validateSparqlQuery("SELECT ?s WHERE { ?s ?p ?o }")
	if err != nil || !strings.HasSuffix(q, "LIMIT 100") {
		t.Fatalf("LIMIT 治理失败: q=%q err=%v", q, err)
	}
	// 已有 LIMIT 不重复追加
	q2, _ := validateSparqlQuery("SELECT ?s WHERE { ?s ?p ?o } LIMIT 5")
	if strings.Count(strings.ToUpper(q2), "LIMIT") != 1 {
		t.Fatalf("LIMIT 重复: %q", q2)
	}
	// ASK 不加 LIMIT
	q3, _ := validateSparqlQuery("ASK { ?s ?p ?o }")
	if strings.Contains(strings.ToUpper(q3), "LIMIT") {
		t.Fatalf("ASK 被加 LIMIT: %q", q3)
	}
	// PREFIX 前置合法
	if _, err := validateSparqlQuery("PREFIX rdfs: <http://www.w3.org/2000/01/rdf-schema#> SELECT ?s WHERE { ?s ?p ?o }"); err != nil {
		t.Fatalf("PREFIX+SELECT 被拒: %v", err)
	}
	// 写操作全拒
	for _, bad := range []string{
		"INSERT DATA { <a> <b> <c> }",
		"DELETE WHERE { ?s ?p ?o }",
		"LOAD <http://example.com/x>",
		"SELECT ?s WHERE { ?s ?p ?o }; DELETE WHERE { ?s ?p ?o }",
		"DROP ALL",
		"select ?s where { ?s ?p ?o } insert data { <a> <b> <c> }",
		"CONSTRUCT { ?s ?p ?o } WHERE { ?s ?p ?o }",
		"清空图",
	} {
		if _, err := validateSparqlQuery(bad); err == nil {
			t.Fatalf("应被拒绝: %q", bad)
		}
	}
}

func TestSparqlTemplates(t *testing.T) {
	ts := SparqlTemplates()
	if len(ts) < 4 {
		t.Fatalf("模板数 = %d, want >= 4", len(ts))
	}
	hasPlaceholder := false
	for _, tp := range ts {
		if !strings.Contains(tp.Query, "SELECT") && !strings.Contains(tp.Query, "ASK") {
			t.Fatalf("模板 %s 不是只读查询", tp.ID)
		}
		if tp.ID == "class-props" && strings.Contains(tp.Query, "{{class}}") {
			hasPlaceholder = true
		}
		if strings.Contains(tp.Query, "\r") {
			t.Fatalf("模板 %s 含 CR", tp.ID)
		}
	}
	if !hasPlaceholder {
		t.Fatal("class-props 模板缺少 {{class}} 占位符")
	}
}
