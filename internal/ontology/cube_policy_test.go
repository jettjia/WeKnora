package ontology

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/cubemodel"
	"github.com/Tencent/WeKnora/internal/ontology/dbinspector"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
	"gorm.io/gorm"
)

func cubeSecuritySecret(t *testing.T) string {
	t.Helper()
	b := make([]byte, 32)
	_, err := rand.Read(b)
	require.NoError(t, err)
	return hex.EncodeToString(b)
}

type cubeSecurityFixture struct {
	e              *Engine
	r              *Repository
	view           *PublishedReadView
	password       string
	hiddenPassword string
}

// Entirely synthetic: SQLite is metadata only. Neither Cube nor a real source
// driver can be called through this fixture, even on a regression/fallback.
func newCubeSecurityFixture(t *testing.T) *cubeSecurityFixture {
	t.Helper()
	ctx := context.Background()
	e, r, st := publishedTestEngine(t)
	e.cfg.SecretKey = cubeSecuritySecret(t)
	e.dbReadOpen = func(context.Context, *Connection) (*gorm.DB, func(), error) {
		t.Error("unexpected real-source read attempt")
		return nil, nil, fmt.Errorf("source read forbidden in fixture")
	}
	// A nil loader is intentional: admission/material generation does not load data.
	e.cube = &cubeRuntime{config: CubeConfig{Enabled: true, Secret: cubeSecuritySecret(t), AdmissionKey: cubeSecuritySecret(t)}}
	password, hiddenPassword := cubeSecuritySecret(t), cubeSecuritySecret(t)
	encrypted, err := encryptSecret(e.cfg.SecretKey, password)
	require.NoError(t, err)
	hiddenEncrypted, err := encryptSecret(e.cfg.SecretKey, hiddenPassword)
	require.NoError(t, err)
	structure, err := json.Marshal([]SnapshotTable{
		{Schema: "public", Name: "records", Columns: []dbinspector.ColumnSchema{{Name: "title"}, {Name: "amount"}}},
		{Schema: "public", Name: "customers", Columns: []dbinspector.ColumnSchema{{Name: "id"}, {Name: "name"}}},
	})
	require.NoError(t, err)
	conn := &Connection{ID: "security-source", TenantID: publishedTestTenant, Name: "source", Kind: ConnKindDB, DBType: "postgres", Host: "business.invalid", Database: "business", Username: "reader-only", PasswordEnc: encrypted, Status: ConnOK, StructureSnapshot: structure}
	require.NoError(t, r.CreateConnection(ctx, conn))
	hiddenStructure, err := json.Marshal([]SnapshotTable{{Schema: "public", Name: "hidden", Columns: []dbinspector.ColumnSchema{{Name: "id"}}}})
	require.NoError(t, err)
	hidden := &Connection{ID: "hidden-source", TenantID: publishedTestTenant, Name: "hidden", Kind: ConnKindDB, DBType: "postgres", Host: "hidden.invalid", Database: "unrelated", Username: "hidden-user", PasswordEnc: hiddenEncrypted, Status: ConnOK, StructureSnapshot: hiddenStructure}
	require.NoError(t, r.CreateConnection(ctx, hidden))
	st.Objects = append(st.Objects, Object{ID: "hidden", TenantID: publishedTestTenant, DomainID: "sales", Name: "Hidden", Status: ObjectPublished})
	st.Attributes = append(st.Attributes,
		Attribute{ID: "amount", TenantID: publishedTestTenant, ObjectID: "order", Name: "Amount", Type: AttrDecimal, Bind: "source.records.amount"},
		Attribute{ID: "customer-id", TenantID: publishedTestTenant, ObjectID: "customer", Name: "Customer ID", Type: AttrString, Bind: "source.customers.id"},
		Attribute{ID: "customer-name", TenantID: publishedTestTenant, ObjectID: "customer", Name: "Customer name", Type: AttrString, Bind: "source.customers.name"},
		Attribute{ID: "hidden-id", TenantID: publishedTestTenant, ObjectID: "hidden", Name: "Hidden ID", Type: AttrString, Bind: "hidden.hidden.id"},
	)
	st.Metrics = append(st.Metrics, Metric{ID: "sum-amount", TenantID: publishedTestTenant, ObjectID: "order", Name: "Amount sum", Expr: "not executable"})
	st.Bindings = nil
	for _, objectID := range []string{"order", "customer", "hidden"} {
		attrs := []Attribute{}
		for _, a := range st.Attributes {
			if a.ObjectID == objectID {
				attrs = append(attrs, a)
			}
		}
		source := conn
		if objectID == "hidden" {
			source = hidden
		}
		target, err := resolveDBReadTarget(source, attrs)
		require.NoError(t, err)
		for _, a := range attrs {
			st.Bindings = append(st.Bindings, PublishedBinding{AttributeID: a.ID, ConnectionID: source.ID, ConnectionName: source.Name, TargetHash: connectionTargetHash(source), DBReadTarget: target})
		}
	}
	mappings := []PublishedCubeObjectMapping{
		{ObjectID: "order", DomainID: "sales", Definition: CubeObjectMappingDefinition{PrimaryKeyAttributeIDs: []string{"title"}, Metrics: []CubeMetricMapping{{MetricID: "total", Aggregation: "count"}, {MetricID: "sum-amount", Aggregation: "sum", AttributeID: "amount"}}, Joins: []CubeJoinMapping{{RelationID: "placed", ToObjectID: "customer", FromAttributeID: "title", ToAttributeID: "customer-id", Relationship: "one_to_one"}}}},
		{ObjectID: "customer", DomainID: "sales", Definition: CubeObjectMappingDefinition{PrimaryKeyAttributeIDs: []string{"customer-id"}, Metrics: []CubeMetricMapping{}, Joins: []CubeJoinMapping{}}},
		{ObjectID: "hidden", DomainID: "sales", Definition: CubeObjectMappingDefinition{PrimaryKeyAttributeIDs: []string{"hidden-id"}, Metrics: []CubeMetricMapping{}, Joins: []CubeJoinMapping{}}},
	}
	spec, err := cubeSourceFromSnapshot(st, publishedTestTenant, mappings, map[string]string{conn.ID: "postgres", hidden.ID: "postgres"})
	require.NoError(t, err)
	artifact, err := cubemodel.Build(spec)
	require.NoError(t, err)
	st.Cube = &CubePublication{Format: 1, ArtifactID: artifact.ID, Spec: artifact.Manifest.Source, Mappings: mappings}
	version := publishedTestVersion(t, r, st, "security-v1")
	view, err := e.LoadPublishedReadView(ctx, publishedTestTenant, version.ID)
	require.NoError(t, err)
	require.NoError(t, r.DB().Create(&Grant{ID: newID(), TenantID: publishedTestTenant, DomainID: "sales", SubjectType: SubjectUser, SubjectID: "reader", Role: GrantViewer}).Error)
	f := &cubeSecurityFixture{e: e, r: r, view: view, password: password, hiddenPassword: hiddenPassword}
	cubeSecuritySetPolicy(t, f, "order", CubePolicyDefinition{Format: 1, AttributeIDs: []string{"title", "amount"}, MetricIDs: []string{"total", "sum-amount"}, AllowAll: true})
	cubeSecuritySetPolicy(t, f, "customer", CubePolicyDefinition{Format: 1, AttributeIDs: []string{"customer-id", "customer-name"}, AllowAll: true})
	return f
}

func cubeSecuritySetPolicy(t *testing.T, f *cubeSecurityFixture, objectID string, p CubePolicyDefinition) {
	t.Helper()
	if p.MetricIDs == nil {
		p.MetricIDs = []string{}
	}
	if p.Filters == nil {
		p.Filters = []CubeRowFilter{}
	}
	raw, err := json.Marshal(p)
	require.NoError(t, err)
	require.NoError(t, f.r.DB().Where("tenant_id = ? AND object_id = ? AND user_id = ?", publishedTestTenant, objectID, "reader").Delete(&CubeReadPolicy{}).Error)
	require.NoError(t, f.r.DB().Create(&CubeReadPolicy{TenantID: publishedTestTenant, ObjectID: objectID, UserID: "reader", Definition: raw}).Error)
}
func cubeSecurityMaterial(t *testing.T, f *cubeSecurityFixture) *cubeMaterial {
	t.Helper()
	m, err := f.e.cubeMaterialFor(context.Background(), publishedTestTenant, "reader", f.view)
	require.NoError(t, err)
	return m
}
func cubeSecurityModelDocument(t *testing.T, m *cubeMaterial, objectID string) map[string]any {
	t.Helper()
	filename := ""
	for _, mapping := range m.Artifact.Manifest.Models {
		if mapping.ObjectID == objectID {
			filename = mapping.File
		}
	}
	for _, file := range m.Files {
		if file.FileName == filename {
			var doc map[string]any
			require.NoError(t, yaml.Unmarshal([]byte(file.Content), &doc))
			return doc["cubes"].([]any)[0].(map[string]any)
		}
	}
	t.Fatalf("missing effective model %s", objectID)
	return nil
}
func cubeSecurityMember(t *testing.T, m *cubeMaterial, objectID, id string) string {
	t.Helper()
	for _, model := range m.Artifact.Manifest.Models {
		if model.ObjectID == objectID {
			for _, entry := range append(append([]cubemodel.MemberMapping{}, model.Dimensions...), model.Measures...) {
				if entry.ID == id {
					return entry.Name
				}
			}
		}
	}
	t.Fatalf("missing member %s", id)
	return ""
}
func cubeSecurityMask(t *testing.T, f *cubeSecurityFixture, id, bind, mask string) {
	t.Helper()
	require.NoError(t, f.r.DB().Create(&Attribute{ID: id, TenantID: publishedTestTenant, ObjectID: "order", Name: "live alias", Bind: bind, Mask: mask}).Error)
}

func TestCubePolicyDecodeStrictAndExplicitScope(t *testing.T) {
	good := `{"format":1,"attributeIds":["z","a"],"metricIds":["metric"],"allowAll":true,"filters":[]}`
	p, err := decodeCubePolicy([]byte(good))
	require.NoError(t, err)
	require.Equal(t, []string{"a", "z"}, p.AttributeIDs)
	validFilter := `{"format":1,"attributeIds":["id"],"metricIds":[],"allowAll":false,"filters":[{"attributeId":"tenant","operator":"equals","values":["x'; SELECT 1"]}]}`
	p, err = decodeCubePolicy([]byte(validFilter))
	require.NoError(t, err)
	require.Equal(t, []string{"x'; SELECT 1"}, p.Filters[0].Values, "values remain data, never raw expressions")
	cases := map[string]string{
		"null": "null", "empty": "{}", "trailing": good + ` {}`,
		"unknown":          strings.Replace(good, `"filters":[]`, `"filters":[],"sql":"canary-secret"`, 1),
		"duplicate":        strings.Replace(good, `"format":1`, `"format":1,"format":1`, 1),
		"case alias":       strings.Replace(good, `"attributeIds"`, `"AttributeIds"`, 1),
		"nested alias":     strings.Replace(validFilter, `"attributeId"`, `"AttributeId"`, 1),
		"nested unknown":   strings.Replace(validFilter, `"operator":"equals"`, `"operator":"equals","sql":"x"`, 1),
		"null scalar":      strings.Replace(good, `"allowAll":true`, `"allowAll":null`, 1),
		"empty members":    strings.Replace(good, `["z","a"]`, `[]`, 1),
		"duplicate member": strings.Replace(good, `["z","a"]`, `["a","a"]`, 1),
		"no row scope":     strings.Replace(good, `"allowAll":true`, `"allowAll":false`, 1),
		"both row scopes":  strings.Replace(validFilter, `"allowAll":false`, `"allowAll":true`, 1),
		"raw operator":     strings.Replace(validFilter, `"equals"`, `"SQL"`, 1),
		"date count":       strings.Replace(validFilter, `"equals"`, `"inDateRange"`, 1),
		"no filter values": strings.Replace(validFilter, `["x'; SELECT 1"]`, `[]`, 1),
		"huge value":       strings.Replace(validFilter, `x'; SELECT 1`, strings.Repeat("x", 1025), 1),
		"byte bounds":      strings.Repeat(" ", 32769),
	}
	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := decodeCubePolicy([]byte(raw))
			require.ErrorIs(t, err, ErrInvalid)
			require.NotContains(t, err.Error(), "canary-secret")
		})
	}
}

func TestCubePolicySaveRequiresLiveOwnerAndSubjectAndMembership(t *testing.T) {
	ctx := context.Background()
	e, r, o, attrs, _ := cubeMappingFixture(t)
	require.NoError(t, r.DB().Model(&Domain{}).Where("id = ?", o.DomainID).Update("status", StatusActive).Error)
	require.NoError(t, r.DB().Create(&Grant{ID: newID(), TenantID: 7, DomainID: o.DomainID, SubjectType: SubjectUser, SubjectID: "reader", Role: GrantViewer}).Error)
	p := CubePolicyDefinition{Format: 1, AttributeIDs: []string{attrs[0].ID}, AllowAll: true}
	for _, user := range []string{"", "stranger", "reader"} {
		_, err := e.SaveCubeReadPolicy(ctx, 7, user, o.ID, "reader", p)
		require.ErrorIs(t, err, ErrForbidden)
	}
	_, err := e.SaveCubeReadPolicy(ctx, 7, "owner", o.ID, "stranger", p)
	require.ErrorIs(t, err, ErrForbidden)
	row, err := e.SaveCubeReadPolicy(ctx, 7, "owner", o.ID, "reader", p)
	require.NoError(t, err)
	require.Equal(t, "reader", row.UserID)
	for _, bad := range []CubePolicyDefinition{
		{Format: 1, AttributeIDs: []string{"other-object-id"}, AllowAll: true},
		{Format: 1, AttributeIDs: []string{attrs[0].ID}, MetricIDs: []string{"other-metric"}, AllowAll: true},
		{Format: 1, AttributeIDs: []string{attrs[0].ID}, Filters: []CubeRowFilter{{AttributeID: "outside", Operator: "equals", Values: []string{"x"}}}},
	} {
		_, err := e.SaveCubeReadPolicy(ctx, 7, "owner", o.ID, "reader", bad)
		require.ErrorIs(t, err, ErrInvalid)
	}
	require.NoError(t, r.DB().Model(&Attribute{}).Where("id = ?", attrs[0].ID).Update("mask", MaskHash).Error)
	p.AllowAll = false
	p.Filters = []CubeRowFilter{{AttributeID: attrs[0].ID, Operator: "equals", Values: []string{"x"}}}
	_, err = e.SaveCubeReadPolicy(ctx, 7, "owner", o.ID, "reader", p)
	require.ErrorIs(t, err, ErrInvalid)
	require.NoError(t, r.DB().Where("subject_id = ?", "reader").Delete(&Grant{}).Error)
	p.AllowAll = true
	p.Filters = nil
	_, err = e.SaveCubeReadPolicy(ctx, 7, "owner", o.ID, "reader", p)
	require.ErrorIs(t, err, ErrForbidden)
	_, err = e.SaveCubeReadPolicy(ctx, 8, "admin", o.ID, "admin", p)
	require.ErrorIs(t, err, ErrNotFound)
}

func TestCubeMaterialPrivateDefaultsAndLeastPrivilege(t *testing.T) {
	f := newCubeSecurityFixture(t)
	m := cubeSecurityMaterial(t, f)
	require.Len(t, m.Models, 2)
	require.Len(t, m.Connections, 1)
	require.NotContains(t, m.Connections, "hidden-source")
	require.Len(t, m.Files, 2)
	// The artifact stays complete, but the effective repository must not ask
	// Cube's compiler to resolve a datasource without an explicit read policy.
	require.Len(t, m.Artifact.Manifest.Models, 3)
	for _, mapping := range m.Artifact.Manifest.Models {
		if mapping.ObjectID == "hidden" {
			for _, file := range m.Files {
				require.NotEqual(t, mapping.File, file.FileName)
			}
		}
	}
	order := cubeSecurityModelDocument(t, m, "order")
	require.Equal(t, true, order["public"])
	require.Len(t, order["joins"], 1)
	require.NotEmpty(t, m.PolicyRevision)
	require.NotEmpty(t, m.BindingRevision)
	require.NotEmpty(t, m.EffectiveHash)
	again := cubeSecurityMaterial(t, f)
	require.Equal(t, m.EffectiveHash, again.EffectiveHash)
	for _, file := range m.Files {
		require.NotContains(t, file.Content, f.password)
		require.NotContains(t, file.Content, f.hiddenPassword)
		require.NotContains(t, file.Content, "hidden.invalid")
	}
}

func TestCubeMaterialOmitsRevokedModelAndPrunesReferences(t *testing.T) {
	f := newCubeSecurityFixture(t)
	before := cubeSecurityMaterial(t, f)
	require.NoError(t, f.r.DB().Where("object_id = ?", "customer").Delete(&CubeReadPolicy{}).Error)
	after := cubeSecurityMaterial(t, f)
	require.Equal(t, before.Artifact.ID, after.Artifact.ID)
	require.Len(t, after.Artifact.Manifest.Models, 3)
	require.Len(t, after.Models, 1)
	require.Len(t, after.Files, 1)
	require.NotEqual(t, before.EffectiveHash, after.EffectiveHash)
	order := cubeSecurityModelDocument(t, after, "order")
	require.NotContains(t, order, "joins")
	for _, model := range after.Artifact.Manifest.Models {
		if model.ObjectID != "order" {
			require.NotEqual(t, model.File, after.Files[0].FileName)
		}
	}
}

func TestCubeMaterialExcludesMaskedAttributeAndDerivedMetricAndAliases(t *testing.T) {
	for _, alias := range []bool{false, true} {
		t.Run(fmt.Sprintf("alias=%v", alias), func(t *testing.T) {
			f := newCubeSecurityFixture(t)
			before := cubeSecurityMaterial(t, f)
			id := "amount"
			if alias {
				id = "replacement-amount"
			}
			cubeSecurityMask(t, f, id, "renamed.any.amount", MaskHash)
			m := cubeSecurityMaterial(t, f)
			require.NotEqual(t, before.PolicyRevision, m.PolicyRevision)
			order := cubeSecurityModelDocument(t, m, "order")
			policy := order["access_policy"].([]any)[0].(map[string]any)
			includes := policy["member_level"].(map[string]any)["includes"].([]any)
			amount := cubeSecurityMember(t, m, "order", "amount")
			sum := cubeSecurityMember(t, m, "order", "sum-amount")
			// The masked column is exposed only as a dimension the backend masks
			// on output; aggregating its raw values must stay impossible.
			require.Contains(t, includes, amount)
			require.NotContains(t, includes, sum)
			require.Contains(t, includes, cubeSecurityMember(t, m, "order", "title"))
			for _, key := range []string{"dimensions", "measures"} {
				for _, raw := range order[key].([]any) {
					member := raw.(map[string]any)
					if member["name"] == sum {
						require.Equal(t, false, member["public"], "excluded members must stay private")
					}
				}
			}
		})
	}
}

func TestCubeMaterialPrunesUnusableJoinSQL(t *testing.T) {
	for _, restriction := range []string{"masked source", "masked target", "ungranted source", "ungranted target", "missing target policy"} {
		t.Run(restriction, func(t *testing.T) {
			f := newCubeSecurityFixture(t)
			switch restriction {
			case "masked source":
				cubeSecurityMask(t, f, "title", "source.records.title", MaskHash)
			case "masked target":
				require.NoError(t, f.r.DB().Create(&Attribute{ID: "customer-id", TenantID: publishedTestTenant, ObjectID: "customer", Bind: "source.customers.id", Mask: MaskMask}).Error)
			case "ungranted source":
				cubeSecuritySetPolicy(t, f, "order", CubePolicyDefinition{Format: 1, AttributeIDs: []string{"amount"}, AllowAll: true})
			case "ungranted target":
				cubeSecuritySetPolicy(t, f, "customer", CubePolicyDefinition{Format: 1, AttributeIDs: []string{"customer-name"}, AllowAll: true})
			case "missing target policy":
				require.NoError(t, f.r.DB().Where("object_id = ?", "customer").Delete(&CubeReadPolicy{}).Error)
			}
			m, err := f.e.cubeMaterialFor(context.Background(), publishedTestTenant, "reader", f.view)
			if err != nil {
				return
			} // Rejecting the entire material is also fail closed.
			order := cubeSecurityModelDocument(t, m, "order")
			joins, exists := order["joins"]
			if exists {
				require.Empty(t, joins, "unusable raw join SQL must not reach Cube planner")
			}
		})
	}
}

func TestCubeMaterialMaskedPrimaryKeyExcludesEveryMeasure(t *testing.T) {
	f := newCubeSecurityFixture(t)
	cubeSecurityMask(t, f, "title", "source.records.title", MaskHash)
	m, err := f.e.cubeMaterialFor(context.Background(), publishedTestTenant, "reader", f.view)
	if err != nil {
		return
	} // Blanket material denial is also safe.
	order := cubeSecurityModelDocument(t, m, "order")
	policy := order["access_policy"].([]any)[0].(map[string]any)
	includes := policy["member_level"].(map[string]any)["includes"].([]any)
	for _, id := range []string{"total", "sum-amount"} {
		name := cubeSecurityMember(t, m, "order", id)
		require.NotContains(t, includes, name, "masked grain must not be counted or aggregated")
		for _, raw := range order["measures"].([]any) {
			member := raw.(map[string]any)
			if member["name"] == name {
				require.Equal(t, false, member["public"])
			}
		}
	}
}

func TestCubeMaterialRowScopeUsesOnlyTrustedMembersAndLiteralValues(t *testing.T) {
	f := newCubeSecurityFixture(t)
	literal := "x'; SELECT secret"
	cubeSecuritySetPolicy(t, f, "order", CubePolicyDefinition{Format: 1, AttributeIDs: []string{"title", "amount"}, Filters: []CubeRowFilter{{AttributeID: "title", Operator: "equals", Values: []string{literal}}}})
	m := cubeSecurityMaterial(t, f)
	order := cubeSecurityModelDocument(t, m, "order")
	policy := order["access_policy"].([]any)[0].(map[string]any)
	row := policy["row_level"].(map[string]any)
	require.NotContains(t, row, "allow_all")
	filters := row["filters"].([]any)
	require.Len(t, filters, 1)
	filter := filters[0].(map[string]any)
	require.Equal(t, cubeSecurityMember(t, m, "order", "title"), filter["member"])
	require.Equal(t, "equals", filter["operator"])
	require.Equal(t, []any{literal}, filter["values"])
}

// This checks the trusted compiler-input contract only. yaml.Unmarshal is not
// Cube's f-string/JavaScript compiler; an actual pinned Cube 1.8.18 integration
// must additionally prove these values round-trip as literals before rollout.
func TestCubeMaterialPolicyValuesEscapeCompilerMetacharacters(t *testing.T) {
	f := newCubeSecurityFixture(t)
	values := []string{
		`{SECURITY_CONTEXT.tenant_id}`,
		`{process.mainModule.require('child_process').execSync('not-executed')}`,
		`{{already_double}}`,
		`plain } closing { opening`,
		`a"quote'and\\backslash`,
		`\\n\\x7b\\u007b`,
		`\\{SECURITY_CONTEXT.user_id}`,
	}
	cubeSecuritySetPolicy(t, f, "order", CubePolicyDefinition{Format: 1, AttributeIDs: []string{"title"}, Filters: []CubeRowFilter{{AttributeID: "title", Operator: "equals", Values: values}}})
	m := cubeSecurityMaterial(t, f)
	require.Equal(t, values, m.Models["order"].Policy.Filters[0].Values, "normal policy values must not be rewritten")
	order := cubeSecurityModelDocument(t, m, "order")
	policy := order["access_policy"].([]any)[0].(map[string]any)
	filters := policy["row_level"].(map[string]any)["filters"].([]any)
	encoded := filters[0].(map[string]any)["values"].([]any)
	require.Len(t, encoded, len(values))
	for i, value := range values {
		want := strings.NewReplacer(`\`, `\\`, `{`, `{{`, `}`, `}}`).Replace(value)
		require.Equal(t, want, encoded[i], "Cube f-string input must not contain caller expressions")
	}
}

func TestCubeMaterialRejectsStaleRowScopeAndMissingAuthority(t *testing.T) {
	for _, change := range []string{"row mask", "unknown attribute", "unknown metric", "revoked policy", "revoked grant", "disabled source", "target changed", "nil runtime", "missing secret"} {
		t.Run(change, func(t *testing.T) {
			f := newCubeSecurityFixture(t)
			switch change {
			case "row mask":
				cubeSecuritySetPolicy(t, f, "order", CubePolicyDefinition{Format: 1, AttributeIDs: []string{"title"}, Filters: []CubeRowFilter{{AttributeID: "amount", Operator: "equals", Values: []string{"1"}}}})
				cubeSecurityMask(t, f, "amount", "source.records.amount", MaskHash)
			case "unknown attribute":
				cubeSecuritySetPolicy(t, f, "order", CubePolicyDefinition{Format: 1, AttributeIDs: []string{"not-published"}, AllowAll: true})
			case "unknown metric":
				cubeSecuritySetPolicy(t, f, "order", CubePolicyDefinition{Format: 1, AttributeIDs: []string{"title"}, MetricIDs: []string{"not-published"}, AllowAll: true})
			case "revoked policy":
				require.NoError(t, f.r.DB().Where("user_id = ?", "reader").Delete(&CubeReadPolicy{}).Error)
			case "revoked grant":
				require.NoError(t, f.r.DB().Where("subject_id = ?", "reader").Delete(&Grant{}).Error)
			case "disabled source":
				require.NoError(t, f.r.DB().Model(&Connection{}).Where("id = ?", "security-source").Update("status", ConnOff).Error)
			case "target changed":
				require.NoError(t, f.r.DB().Model(&Connection{}).Where("id = ?", "security-source").Update("host", "changed.invalid").Error)
			case "nil runtime":
				f.e.cube = nil
			case "missing secret":
				f.e.cube.config.Secret = ""
			}
			_, err := f.e.cubeMaterialFor(context.Background(), publishedTestTenant, "reader", f.view)
			require.Error(t, err)
		})
	}
}
