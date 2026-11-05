package ontology

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os/exec"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func rdfTestVersion(t *testing.T, st *elementState) *Version {
	t.Helper()
	raw, err := json.Marshal(st)
	require.NoError(t, err)
	hash, err := snapshotContentHash(raw)
	require.NoError(t, err)
	return &Version{ID: "v1", TenantID: publishedTestTenant, Version: "v1.0.0", Snapshot: raw, ContentHash: hash}
}
func TestPublishedRDFPurePinnedAndStableIdentity(t *testing.T) {
	e, r, st := publishedTestEngine(t)
	st.Attributes[0].Required = true
	st.Objects[1].Name = st.Objects[0].Name
	st.Shapes[0].Constraints = types.JSON(`[{"type":"minCount","value":1},{"type":"datatype","value":"xsd:string"}]`)
	v := rdfTestVersion(t, st)
	original := append([]byte(nil), v.Snapshot...)
	domains, hash, err := renderPublishedProjection(v)
	require.NoError(t, err)
	require.Len(t, domains, 1)
	require.Len(t, hash, 64)
	require.Contains(t, domains[0].SchemaTTL, publishedIRI("sales", "object", "order"))
	require.Contains(t, domains[0].SchemaTTL, publishedIRI("sales", "object", "customer"))
	require.Contains(t, domains[0].ShapesTTL, "sh:minCount 1")
	require.NotContains(t, domains[0].SchemaTTL, "sh:NodeShape")
	require.NotContains(t, domains[0].VocabTTL, "owl:Class")
	require.NoError(t, r.DB().Create(&Object{ID: "workspace", TenantID: publishedTestTenant, DomainID: "sales", Name: "工作区新增"}).Error)
	require.NoError(t, r.DB().Model(&Domain{}).Where("id = ?", "sales").Update("name", "工作区改名").Error)
	// Even deleted live domains cannot influence a pure renderer. Query access,
	// not serialization of immutable history, is responsible for deletion gates.
	require.NoError(t, r.DB().Delete(&Domain{}, "id = ?", "sales").Error)
	_ = e
	again, h, err := renderPublishedProjection(v)
	require.NoError(t, err)
	require.Equal(t, domains, again)
	require.Equal(t, hash, h)
	require.Equal(t, original, []byte(v.Snapshot))
	st.Objects[0].Name = "重命名<&>\"\n"
	st.Attributes[0].Name = "新属性名"
	renamed, _, err := renderPublishedProjection(rdfTestVersion(t, st))
	require.NoError(t, err)
	require.Contains(t, renamed[0].SchemaTTL, publishedIRI("sales", "object", "order"))
	require.Contains(t, renamed[0].SchemaTTL, publishedIRI("sales", "attribute", "title"))
	require.Contains(t, renamed[0].SchemaTTL, ttlLit(st.Objects[0].Name))
	// Replacement with an empty model removes all resources; replaying v1
	// (rollback) reconstructs byte-identical content without reading workspace.
	empty := &elementState{Format: 2, Domains: []Domain{}, Objects: []Object{}, Attributes: []Attribute{}, Relations: []Relation{}, Actions: []Action{}, Metrics: []Metric{}, Vocabularies: []Vocabulary{}, Terms: []VocabularyTerm{}, Shapes: []Shape{}, Questions: []CompetencyQuestion{}, Bindings: []PublishedBinding{}}
	ds, emptyHash, err := renderPublishedProjection(rdfTestVersion(t, empty))
	require.NoError(t, err)
	require.NotNil(t, ds)
	require.Empty(t, ds)
	sum := sha256.Sum256([]byte("[]"))
	require.Equal(t, hex.EncodeToString(sum[:]), emptyHash)
	rollback, rh, err := renderPublishedProjection(v)
	require.NoError(t, err)
	require.Equal(t, domains, rollback)
	require.Equal(t, hash, rh)
	_, _, err = renderPublishedProjection(nil)
	require.Error(t, err)
	v.ContentHash = "tampered"
	_, _, err = renderPublishedProjection(v)
	require.Error(t, err)
}

func TestPublishedRDFDomainIsolationAndOrdering(t *testing.T) {
	st := publishedTestState()
	st.Domains = append(st.Domains, Domain{ID: "aaa", TenantID: publishedTestTenant, Name: "保密域"})
	st.Objects = append(st.Objects, Object{ID: "private", TenantID: publishedTestTenant, DomainID: "aaa", Name: "绝密端点", Description: "绝密描述", Status: ObjectPublished})
	st.Attributes = append(st.Attributes, Attribute{ID: "secret", TenantID: publishedTestTenant, ObjectID: "private", Name: "绝密属性", Type: AttrString})
	st.Relations = append(st.Relations, Relation{ID: "cross", TenantID: publishedTestTenant, DomainID: "sales", Name: "引用", FromObjectID: "order", ToObjectID: "private", Description: "不要转发", Status: ObjectPublished})
	st.Objects[0].ParentID = "private"
	first, h, err := renderPublishedProjection(rdfTestVersion(t, st))
	require.NoError(t, err)
	require.Equal(t, "aaa", first[0].DomainID)
	require.Equal(t, "sales", first[1].DomainID)
	local := first[1].SchemaTTL + first[1].VocabTTL + first[1].ShapesTTL
	for _, secret := range []string{"绝密端点", "绝密描述", "绝密属性", "/object/private", "/attribute/secret", "不要转发"} {
		require.NotContains(t, local, secret)
	}
	require.Contains(t, local, `wk:crossDomain true ; wk:targetDomainID "aaa"`)
	require.Contains(t, local, "rdfs:domain "+publishedIRI("sales", "object", "order"))
	st.Domains[0], st.Domains[1] = st.Domains[1], st.Domains[0]
	st.Objects[0], st.Objects[2] = st.Objects[2], st.Objects[0]
	reversed, h2, err := renderPublishedProjection(rdfTestVersion(t, st))
	require.NoError(t, err)
	require.Equal(t, first, reversed)
	require.Equal(t, h, h2)
	require.NotEqual(t, publishedIRI("a/b", "object", "c"), publishedIRI("a", "object", "b/c"))
	require.Contains(t, publishedIRI("a>", "object", "x#%"), "a%3E/object/x%23%25")
}

func TestPublishedRDFSupportedAndRejectedSavedSHACL(t *testing.T) {
	for _, raw := range []string{
		`[{"type":"maxCount","attributeId":"title","value":2,"note":"最多两条"},{"type":"in","attributeId":"title","value":["甲","乙"]}]`,
		`[{"type":"datatype","attributeId":"title","value":"xsd:string"},{"type":"minCount","attributeId":"title","value":0}]`,
	} {
		st := publishedTestState()
		st.Shapes[0].Constraints = types.JSON(raw)
		ds, _, err := renderPublishedProjection(rdfTestVersion(t, st))
		require.NoError(t, err)
		require.Contains(t, ds[0].ShapesTTL, "/shape/order-shape>")
		require.Contains(t, ds[0].ShapesTTL, "sh:path "+publishedIRI("sales", "attribute", "title"))
	}
	for _, raw := range []string{
		`[{"type":"minCount","value":1}]`,
		`[{"type":"maxCount","value":2}]`,
		`[{"type":"pattern","attributeId":"title","value":".*"}]`,
		`[{"type":"minCount","attributeId":"secret","value":1}]`,
		`[{"type":"minCount","attributeId":"title","value":-1}]`,
		`[{"type":"minCount","attributeId":"title","value":null}]`,
		`[{"type":"minCount","attributeId":"title","value":1.5}]`,
		`[{"type":"datatype","attributeId":"title","value":"xsd:anyURI"}]`,
		`[{"type":"in","attributeId":"title","value":"not-array"}]`,
		`[{"type":"in","attributeId":"title","value":[null]}]`,
		`[{"type":"minCount","field":"标题","value":1}]`,
		`null`, `{}`, `not-json`,
	} {
		t.Run(raw, func(t *testing.T) {
			st := publishedTestState()
			st.Shapes[0].Constraints = types.JSON(raw)
			if !json.Valid(st.Shapes[0].Constraints) {
				_, err := publishedShapeConstraints(st.Shapes[0], st.Attributes, nil)
				require.Error(t, err)
				return
			}
			ds, h, err := renderPublishedProjection(rdfTestVersion(t, st))
			require.Error(t, err)
			require.Nil(t, ds)
			require.Empty(t, h)
		})
	}
	st := publishedTestState()
	st.Attributes[0].Type = "unsupported"
	_, _, err := renderPublishedProjection(rdfTestVersion(t, st))
	require.Error(t, err)
}

func TestPublishedRDFVocabAndPythonHashParity(t *testing.T) {
	st := publishedTestState()
	st.Attributes[0].Type = AttrEnum
	st.Attributes[0].VocabID = "status"
	st.Terms = append(st.Terms, VocabularyTerm{ID: "child", TenantID: publishedTestTenant, VocabularyID: "status", Label: "子项<&>\u2028", ParentID: "paid"})
	st.Shapes[0].Constraints = types.JSON(`[{"type":"in","value":["子项<&>\u2028","已付款"]}]`)
	ds, hash, err := renderPublishedProjection(rdfTestVersion(t, st))
	require.NoError(t, err)
	require.Contains(t, ds[0].VocabTTL, "skos:broader "+publishedIRI("sales", "term", "paid"))
	require.Contains(t, ds[0].ShapesTTL, `sh:in ( "子项<&>\u2028" "已付款" )`)
	for _, ttl := range []string{ds[0].SchemaTTL, ds[0].VocabTTL, ds[0].ShapesTTL} {
		require.True(t, strings.HasPrefix(ttl, publishedPrefixes))
	}
	// Domain IDs are raw strings in the payload rows; include a real Unicode
	// separator as well as the escaped separator embedded in Turtle literals.
	st.Domains = append(st.Domains, Domain{ID: "z\u2028", TenantID: publishedTestTenant, Name: "分隔域"})
	ds, hash, err = renderPublishedProjection(rdfTestVersion(t, st))
	require.NoError(t, err)
	rows := make([][]string, 0, len(ds))
	for _, d := range ds {
		rows = append(rows, []string{d.DomainID, d.SchemaTTL, d.VocabTTL, d.ShapesTTL})
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	require.NoError(t, enc.Encode(rows))
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 unavailable for cross-language hash assertion")
	}
	cmd := exec.CommandContext(context.Background(), py, "-I", "-c", `import sys,json,hashlib; print(hashlib.sha256(json.dumps(json.load(sys.stdin),ensure_ascii=False,separators=(',',':')).encode()).hexdigest())`)
	cmd.Stdin = &buf
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, string(out))
	require.Equal(t, hash, strings.TrimSpace(string(out)))
}
