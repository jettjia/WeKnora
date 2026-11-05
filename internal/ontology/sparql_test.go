package ontology

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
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

func TestPublishedSparqlLimitGovernance(t *testing.T) {
	for _, query := range []string{
		"PREFIX rdfs: <http://www.w3.org/2000/01/rdf-schema#> SELECT ?s WHERE { ?s ?p ?o }",
		"# comment\nPREFIX : <https://example.com/> SELECT ?s WHERE { ?s ?p ?o } # LIMIT 3",
		"SELECT ?s WHERE { { SELECT ?s WHERE { ?s ?p ?o } LIMIT 1 } }",
		`SELECT ?s WHERE { ?s ?p "LIMIT 3 SERVICE DELETE GRAPH" }`,
	} {
		q, err := validateSparqlQuery(query)
		require.NoError(t, err)
		require.True(t, strings.HasSuffix(q, "\nLIMIT 100"), q)
	}
	q, err := validateSparqlQuery("PREFIX : <https://example.com/> ASK { ?s ?p ?o }")
	require.NoError(t, err)
	require.NotContains(t, q, "LIMIT")
	q, err = validateSparqlQuery("SELECT ?s WHERE { ?s ?p ?o } LIMIT 7 # tail")
	require.NoError(t, err)
	require.NotContains(t, q, "LIMIT 100")
	for _, q := range []string{
		"SELECT ?s FROM <https://other/> WHERE { ?s ?p ?o }",
		"SELECT ?s WHERE { GRAPH ?g { ?s ?p ?o } }",
		"SELECT ?s WHERE { SERVICE <https://example.com/> { ?s ?p ?o } }",
		"SELECT ?s WHERE { ?s ?p ?o } ; CLEAR ALL",
		"WITH <https://example.com/> DELETE { ?s ?p ?o } WHERE { ?s ?p ?o }",
	} {
		_, err := validateSparqlQuery(q)
		require.Error(t, err, q)
	}
}

func TestPublishedSparqlCacheDetachedAndLRU(t *testing.T) {
	c := &sparqlCache{max: 2, ttl: time.Minute, entries: map[string]sparqlCacheEntry{}}
	original := &SparqlResult{Columns: []string{"a"}, Rows: []map[string]any{{"cell": map[string]any{"list": []any{map[string]any{"value": "original"}}, "typed": []map[string]string{{"a": "b"}}}}}}
	c.put("a", original)
	original.Columns[0] = "changed"
	original.Rows[0]["cell"].(map[string]any)["list"].([]any)[0].(map[string]any)["value"] = "changed"
	hit, ok := c.get("a")
	require.True(t, ok)
	require.True(t, hit.Cached)
	require.Equal(t, "a", hit.Columns[0])
	require.Equal(t, "original", hit.Rows[0]["cell"].(map[string]any)["list"].([]any)[0].(map[string]any)["value"])
	hit.Rows[0]["cell"].(map[string]any)["typed"].([]map[string]string)[0]["a"] = "changed"
	again, _ := c.get("a")
	require.Equal(t, "b", again.Rows[0]["cell"].(map[string]any)["typed"].([]map[string]string)[0]["a"])
	c.put("a", again)
	c.put("a", again)
	require.Equal(t, []string{"a"}, c.order)
	c.put("b", again)
	c.get("a")
	c.put("c", again)
	_, ok = c.get("b")
	require.False(t, ok)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 30; j++ {
				c.put("a", again)
				if r, ok := c.get("a"); ok {
					r.Rows[0]["cell"] = "local"
				}
			}
		}()
	}
	wg.Wait()
	c.mu.Lock()
	entry := c.entries["a"]
	entry.at = time.Now().Add(-2 * time.Minute)
	c.entries["a"] = entry
	c.mu.Unlock()
	_, ok = c.get("a")
	require.False(t, ok)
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
		if strings.Contains(tp.Query, "semantica.local") {
			t.Fatalf("模板 %s 仍使用旧引擎命名空间", tp.ID)
		}
		if _, err := validateSparqlQuery(tp.Query); err != nil {
			t.Fatalf("模板 %s 校验失败: %v", tp.ID, err)
		}
		if strings.Contains(tp.Query, "\r") {
			t.Fatalf("模板 %s 含 CR", tp.ID)
		}
	}
	if !hasPlaceholder {
		t.Fatal("class-props 模板缺少 {{class}} 占位符")
	}
}
