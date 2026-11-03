package ontology

// PROV-O 投影回归:输出必须是引擎可解析的 Turtle,且不能再用
// prov:Publish / prov:generatedBy / prov:generated N row(s) /
// kg:Ontology/published 这类非法或非 PROV-O 的构造。

import (
	"regexp"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// provTermAllowlist 是投影允许出现的 PROV-O 词表项。新增谓词必须同步这里,
// 避免再把非 PROV-O 的 prov:* 写进输出。
var provTermAllowlist = map[string]bool{
	"Activity":          true,
	"Entity":            true,
	"SoftwareAgent":     true,
	"Person":            true,
	"used":              true,
	"wasAssociatedWith": true,
	"generated":         true,
	"endedAtTime":       true,
	"wasGeneratedBy":    true,
	"wasAttributedTo":   true,
	"generatedAtTime":   true,
}

func TestProvProjectionIsLegalTurtleShape(t *testing.T) {
	at := time.Date(2026, 11, 3, 10, 30, 0, 0, time.FixedZone("CST", 8*3600))
	query := provProjection(AuditLog{
		ID: "audit-12345678", UserID: "alice@example.com", Action: "kg.query",
		Target: "tool:kg_query_sql", CreatedAt: at,
	}, "kg_query_sql", 5)

	// 旧的非法/非标准构造必须消失
	for _, bad := range []string{
		"prov:Publish", "prov:generatedBy", "row(s)", "kg:Ontology/published",
		"kg:User/", "kg:Tool/", `"2026-11-03T10:30:00"`,
	} {
		require.NotContains(t, query, bad)
	}

	require.Contains(t, query, "kg:activity-audit-12 a prov:Activity")
	require.Contains(t, query, "prov:used kg:entity-source-tool-kg_query_sql")
	require.Contains(t, query, "prov:wasAssociatedWith kg:agent-weknora, kg:agent-tool-kg_query_sql, kg:agent-user-alice-example.com")
	require.Contains(t, query, "prov:generated kg:entity-result-audit-12")
	require.Contains(t, query, `"2026-11-03T10:30:00+08:00"^^xsd:dateTime`)
	require.Contains(t, query, "prov:wasGeneratedBy kg:activity-audit-12")
	require.Contains(t, query, "prov:wasAttributedTo kg:agent-weknora, kg:agent-user-alice-example.com")
	require.Contains(t, query, `kg:rowCount "5"^^xsd:integer`)
	require.Contains(t, query, "kg:agent-user-alice-example.com a prov:Person")

	publish := provProjection(AuditLog{
		ID: "pub-12345678", UserID: "张三", Action: AuditVersionPublish,
		Target: "version:v1.0.0", CreatedAt: at,
	}, "", 0)
	require.NotContains(t, publish, "prov:Publish")
	require.NotContains(t, publish, "rowCount")
	require.Contains(t, publish, "kg:activity-pub-1234 a prov:Activity")
	require.Contains(t, publish, "kg:entity-source-ontology-draft")
	require.Contains(t, publish, `kg:operation "version.publish"`)
	require.Contains(t, publish, "kg:agent-user-张三 a prov:Person")

	// 本地名必须符合 Turtle PN_LOCAL:非空、不以 . / - / _ 开头、不以 . 结尾
	kgLocal := regexp.MustCompile(`kg:([^\s;,\.\)]+)`)
	for _, m := range kgLocal.FindAllStringSubmatch(query+publish, -1) {
		require.Regexp(t, `^[\p{L}\p{N}_][\p{L}\p{N}_.-]*$`, m[1], "非法 kg 本地名")
	}
	// 只允许白名单内的 PROV-O 词表项
	provTerm := regexp.MustCompile(`prov:([A-Za-z]+)`)
	for _, m := range provTerm.FindAllStringSubmatch(query+publish, -1) {
		require.True(t, provTermAllowlist[m[1]], "非 PROV-O 词表项: prov:%s", m[1])
	}
}

func TestSanitizeIRIFrag(t *testing.T) {
	require.Equal(t, "alice-example.com", sanitizeIRIFrag("alice@example.com"))
	require.Equal(t, "张三", sanitizeIRIFrag("张三"))
	require.Equal(t, "hidden", sanitizeIRIFrag(".hidden."))
	require.Equal(t, "a-b", sanitizeIRIFrag("a/b"))
	require.Equal(t, "unknown", sanitizeIRIFrag(""))
	require.Equal(t, "unknown", sanitizeIRIFrag("..."))
	require.Equal(t, "audit-12", shortAuditID("audit-12345678"))
	require.Equal(t, "short", shortAuditID("short"))
	require.Equal(t, "unknown", shortAuditID(""))
}
