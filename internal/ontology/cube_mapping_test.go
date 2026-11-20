package ontology

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/cubemodel"
	"github.com/Tencent/WeKnora/internal/ontology/dbinspector"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func cubeMappingFixture(t *testing.T) (*Engine, *Repository, *Object, []Attribute, *Connection) {
	t.Helper()
	ctx := context.Background()
	e, r := newTestEngine(t)
	d, err := e.CreateDomain(ctx, 7, "owner", &Domain{Name: "Cube domain", Status: StatusDraft})
	require.NoError(t, err)
	o, err := e.CreateObject(ctx, 7, "owner", &Object{DomainID: d.ID, Name: "Records"})
	require.NoError(t, err)
	attrs := []Attribute{}
	for _, a := range []Attribute{{Name: "ID", Type: AttrString, Bind: "source.records.id"}, {Name: "Amount", Type: AttrDecimal, Bind: "source.records.amount"}} {
		a.ObjectID = o.ID
		saved, err := e.CreateAttribute(ctx, 7, "owner", &a)
		require.NoError(t, err)
		attrs = append(attrs, *saved)
	}
	structure, err := json.Marshal([]SnapshotTable{{Schema: "ExactSchema", Name: "records", Columns: []dbinspector.ColumnSchema{{Name: "id"}, {Name: "amount"}}}})
	require.NoError(t, err)
	conn := &Connection{ID: newID(), TenantID: 7, Name: "source", Kind: ConnKindDB, DBType: "postgres", StructureSnapshot: structure}
	require.NoError(t, r.CreateConnection(ctx, conn))
	return e, r, o, attrs, conn
}

func cubeDefinition(attrs []Attribute) CubeObjectMappingDefinition {
	return CubeObjectMappingDefinition{PrimaryKeyAttributeIDs: []string{attrs[0].ID}, Metrics: []CubeMetricMapping{}, Joins: []CubeJoinMapping{}}
}

func TestCubeMappingSaveRequiresLiveEditorAndScopes(t *testing.T) {
	ctx := context.Background()
	e, r, o, attrs, _ := cubeMappingFixture(t)
	e.cfg.EnforceDomainGrants = false
	definition := cubeDefinition(attrs)
	for _, user := range []string{"", "viewer", "stranger"} {
		_, err := e.SaveCubeObjectMapping(ctx, 7, user, o.ID, definition)
		require.ErrorIs(t, err, ErrForbidden)
	}
	row, err := e.SaveCubeObjectMapping(ctx, 7, "owner", o.ID, definition)
	require.NoError(t, err)
	require.Equal(t, o.DomainID, row.DomainID)
	created := row.CreatedAt
	_, err = r.GetCubeObjectMapping(ctx, 8, o.ID)
	require.ErrorIs(t, err, ErrNotFound)
	_, err = e.SaveCubeObjectMapping(ctx, 8, "admin", o.ID, definition)
	require.ErrorIs(t, err, ErrNotFound)
	rows, err := r.ListCubeObjectMappings(ctx, 7, "other-domain")
	require.NoError(t, err)
	require.Empty(t, rows)
	row, err = e.SaveCubeObjectMapping(ctx, 7, "owner", o.ID, definition)
	require.NoError(t, err)
	require.Equal(t, created, row.CreatedAt)
	require.NoError(t, r.db.Where("tenant_id = ? AND domain_id = ?", 7, o.DomainID).Delete(&Grant{}).Error)
	_, err = e.SaveCubeObjectMapping(ctx, 7, "owner", o.ID, definition)
	require.ErrorIs(t, err, ErrForbidden)
	e.actionIdentityResolver = func(context.Context, uint64, string) (types.TenantRole, bool, error) { return "", false, ErrForbidden }
	_, err = e.SaveCubeObjectMapping(ctx, 7, "admin", o.ID, definition)
	require.ErrorIs(t, err, ErrForbidden)
}

func TestCubeMappingJoinMembershipAndExplicitTarget(t *testing.T) {
	ctx := context.Background()
	e, r, o, attrs, _ := cubeMappingFixture(t)
	to, err := e.CreateObject(ctx, 7, "owner", &Object{DomainID: o.DomainID, Name: "Target"})
	require.NoError(t, err)
	toAttr, err := e.CreateAttribute(ctx, 7, "owner", &Attribute{ObjectID: to.ID, Name: "ID", Type: AttrString, Bind: "source.records.id"})
	require.NoError(t, err)
	relation := &Relation{ID: newID(), TenantID: 7, DomainID: o.DomainID, Name: "Target relation", FromObjectID: o.ID, ToObjectID: to.ID}
	require.NoError(t, r.CreateRelation(ctx, relation))
	definition := cubeDefinition(attrs)
	definition.Joins = []CubeJoinMapping{{RelationID: relation.ID, ToObjectID: to.ID, FromAttributeID: attrs[0].ID, ToAttributeID: toAttr.ID, Relationship: "many_to_one"}}
	_, err = e.SaveCubeObjectMapping(ctx, 7, "owner", o.ID, definition)
	require.NoError(t, err)
	// A conceptual target or relation does not implicitly select it for Cube.
	_, err = r.snapshotTenant(ctx, 7)
	require.ErrorIs(t, err, ErrInvalid)
	_, err = e.SaveCubeObjectMapping(ctx, 7, "owner", to.ID, CubeObjectMappingDefinition{PrimaryKeyAttributeIDs: []string{toAttr.ID}})
	require.NoError(t, err)
	st, err := r.snapshotTenant(ctx, 7)
	require.NoError(t, err)
	require.Len(t, st.Cube.Spec.Objects, 2)
	for _, mutate := range []func(*CubeObjectMappingDefinition){
		func(d *CubeObjectMappingDefinition) { d.Joins[0].ToObjectID = o.ID },
		func(d *CubeObjectMappingDefinition) { d.Joins[0].FromAttributeID = toAttr.ID },
		func(d *CubeObjectMappingDefinition) { d.Joins[0].ToAttributeID = attrs[0].ID },
		func(d *CubeObjectMappingDefinition) { d.Joins[0].Relationship = "many_to_many" },
		func(d *CubeObjectMappingDefinition) { d.Joins = append(d.Joins, d.Joins[0]) },
	} {
		bad := normalizeCubeDefinition(definition)
		mutate(&bad)
		_, err = e.SaveCubeObjectMapping(ctx, 7, "owner", o.ID, bad)
		require.ErrorIs(t, err, ErrInvalid)
	}
}

func TestCubeMappingDefinitionStrictJSON(t *testing.T) {
	good := `{"primaryKeyAttributeIds":["id"],"metrics":[{"metricId":"m","aggregation":"count","attributeId":""}],"joins":[]}`
	var definition CubeObjectMappingDefinition
	require.NoError(t, json.Unmarshal([]byte(good), &definition))
	for _, raw := range []string{
		`null`, `{}`, `[]`, good + ` {}`,
		strings.Replace(good, `"joins":[]`, `"joins":null`, 1),
		strings.Replace(good, `"joins":[]`, `"joins":[],"joins":[]`, 1),
		strings.Replace(good, `"joins":[]`, `"Joins":[]`, 1),
		strings.Replace(good, `"joins":[]`, `"joins":[],"sql":"secret-canary"`, 1),
		strings.Replace(good, `"aggregation":"count"`, `"aggregation":null`, 1),
		strings.Replace(good, `"aggregation":"count"`, `"aggregation":"count","aggregation":"sum"`, 1),
		strings.Replace(good, `"attributeId":""`, `"attributeId":"","sql":"x"`, 1),
		strings.Replace(good, `["id"]`, `[null]`, 1),
	} {
		err := json.Unmarshal([]byte(raw), &definition)
		require.Error(t, err, raw)
		require.NotContains(t, err.Error(), "secret-canary")
	}
}

func TestCubeMappingMembershipAndShape(t *testing.T) {
	ctx := context.Background()
	e, r, o, attrs, _ := cubeMappingFixture(t)
	metric := &Metric{ID: newID(), TenantID: 7, ObjectID: o.ID, Name: "Amount", Expr: "SQL is a legacy display definition, never executable"}
	require.NoError(t, r.CreateMetric(ctx, metric))
	valid := cubeDefinition(attrs)
	valid.Metrics = []CubeMetricMapping{{MetricID: metric.ID, Aggregation: "sum", AttributeID: attrs[1].ID}}
	_, err := e.SaveCubeObjectMapping(ctx, 7, "owner", o.ID, valid)
	require.NoError(t, err)
	for _, mutate := range []func(*CubeObjectMappingDefinition){
		func(d *CubeObjectMappingDefinition) { d.PrimaryKeyAttributeIDs = nil },
		func(d *CubeObjectMappingDefinition) { d.PrimaryKeyAttributeIDs = []string{attrs[0].ID, attrs[0].ID} },
		func(d *CubeObjectMappingDefinition) { d.PrimaryKeyAttributeIDs = []string{"unknown"} },
		func(d *CubeObjectMappingDefinition) { d.Metrics[0].MetricID = "foreign" },
		func(d *CubeObjectMappingDefinition) { d.Metrics[0].Aggregation = "SELECT secret-canary" },
		func(d *CubeObjectMappingDefinition) { d.Metrics[0].AttributeID = attrs[0].ID },
		func(d *CubeObjectMappingDefinition) { d.Metrics[0].Aggregation = "count" },
		func(d *CubeObjectMappingDefinition) { d.Metrics = append(d.Metrics, d.Metrics[0]) },
		func(d *CubeObjectMappingDefinition) {
			d.Joins = []CubeJoinMapping{{RelationID: "missing", ToObjectID: o.ID, FromAttributeID: attrs[0].ID, ToAttributeID: attrs[0].ID, Relationship: "one_to_one"}}
		},
	} {
		d := normalizeCubeDefinition(valid)
		mutate(&d)
		_, err := e.SaveCubeObjectMapping(ctx, 7, "owner", o.ID, d)
		require.ErrorIs(t, err, ErrInvalid)
		require.NotContains(t, err.Error(), "secret-canary")
	}
}

func TestCubeMappingPublicationExplicitPinnedAndStable(t *testing.T) {
	ctx := context.Background()
	e, r, o, attrs, conn := cubeMappingFixture(t)
	before, err := r.snapshotTenant(ctx, 7)
	require.NoError(t, err)
	require.Nil(t, before.Cube)
	raw, err := json.Marshal(before)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "cubeCapability")
	_, err = e.SaveCubeObjectMapping(ctx, 7, "owner", o.ID, cubeDefinition(attrs))
	require.NoError(t, err)
	st, err := r.snapshotTenant(ctx, 7)
	require.NoError(t, err)
	require.NotNil(t, st.Cube)
	require.Equal(t, "ExactSchema", st.Cube.Spec.Objects[0].Schema)
	require.Equal(t, conn.ID, st.Cube.Spec.Objects[0].DatasourceID)
	require.Equal(t, connectionTargetHash(conn), st.Cube.Spec.Datasources[0].TargetHash)
	artifact, err := cubemodel.Build(st.Cube.Spec)
	require.NoError(t, err)
	require.Equal(t, artifact.ID, st.Cube.ArtifactID)
	raw, err = json.Marshal(st)
	require.NoError(t, err)
	decoded, err := decodePublishedSnapshot(raw, 7)
	require.NoError(t, err)
	require.Equal(t, st.Cube.ArtifactID, decoded.Cube.ArtifactID)
	// Stored target validation and historical decode never use mutable connections.
	require.NoError(t, r.db.Model(&Connection{}).Where("id = ?", conn.ID).Updates(map[string]any{"host": "new-host", "structure_snapshot": "[]"}).Error)
	_, err = decodePublishedSnapshot(raw, 7)
	require.NoError(t, err)
	_, err = r.snapshotTenant(ctx, 7)
	require.ErrorIs(t, err, ErrInvalid)
	// Legacy snapshot decode does not invent a capability.
	legacy, err := json.Marshal(before)
	require.NoError(t, err)
	decoded, err = decodePublishedSnapshot(legacy, 7)
	require.NoError(t, err)
	require.Nil(t, decoded.Cube)
}

func TestCubeMappingPublicationStrictAndTamperRejection(t *testing.T) {
	ctx := context.Background()
	e, r, o, attrs, _ := cubeMappingFixture(t)
	_, err := e.SaveCubeObjectMapping(ctx, 7, "owner", o.ID, cubeDefinition(attrs))
	require.NoError(t, err)
	st, err := r.snapshotTenant(ctx, 7)
	require.NoError(t, err)
	raw, err := json.Marshal(st)
	require.NoError(t, err)
	for _, corrupt := range []string{
		strings.Replace(string(raw), `"cubeCapability":{`, `"cubeCapability":null,"ignored":{`, 1),
		strings.Replace(string(raw), `"format":1,"artifactId"`, `"format":1,"format":1,"artifactId"`, 1),
		strings.Replace(string(raw), `"format":1,"artifactId"`, `"format":2,"artifactId"`, 1),
		strings.Replace(string(raw), `"cubeCapability":{`, `"cubeCapability":{"sql":"secret-canary",`, 1),
		strings.Replace(string(raw), `"schema":"ExactSchema"`, `"schema":"other"`, 1),
		strings.Replace(string(raw), `"tenant_id":7`, `"tenant_id":8`, 1),
		strings.Replace(string(raw), `"target_hash":"`, `"target_hash":"0`, 1),
		strings.Replace(string(raw), `"primary_key_ids":[`, `"primary_key_ids":null,"bad":[`, 1),
	} {
		require.NotEqual(t, string(raw), corrupt)
		_, err := decodePublishedSnapshot([]byte(corrupt), 7)
		require.ErrorIs(t, err, ErrInvalid)
		require.NotContains(t, err.Error(), "secret-canary")
	}
	legacy := `{"format":2,"cubeCapability":null}`
	var state elementState
	require.Error(t, json.Unmarshal([]byte(legacy), &state))
	legacy = `{"format":2,"format":2}`
	require.Error(t, json.Unmarshal([]byte(legacy), &state))
}

func TestCubeMappingRollbackRestoresOptInsAndClearsLegacy(t *testing.T) {
	ctx := context.Background()
	e, r, o, attrs, _ := cubeMappingFixture(t)
	legacy, err := r.snapshotTenant(ctx, 7)
	require.NoError(t, err)
	_, err = e.SaveCubeObjectMapping(ctx, 7, "owner", o.ID, cubeDefinition(attrs))
	require.NoError(t, err)
	frozen, err := r.snapshotTenant(ctx, 7)
	require.NoError(t, err)
	originalID := frozen.Cube.ArtifactID
	// New object and opt-in must disappear on rollback; a different tenant's
	// mapping and runtime read policies must not be touched.
	other, err := e.CreateObject(ctx, 7, "owner", &Object{DomainID: o.DomainID, Name: "New object"})
	require.NoError(t, err)
	require.NoError(t, r.db.Create(&CubeObjectMapping{TenantID: 7, ObjectID: other.ID, DomainID: o.DomainID, Definition: types.JSON(`{}`)}).Error)
	require.NoError(t, r.db.Create(&CubeObjectMapping{TenantID: 8, ObjectID: "foreign", DomainID: "foreign", Definition: types.JSON(`{}`)}).Error)
	require.NoError(t, r.db.Exec(`INSERT INTO ontology_cube_read_policies (tenant_id, object_id, user_id, definition) VALUES (?, ?, ?, ?)`, 7, o.ID, "reader", `{}`).Error)
	require.NoError(t, r.restoreTenant(ctx, 7, frozen))
	rows, err := r.ListCubeObjectMappings(ctx, 7, "")
	require.NoError(t, err)
	require.Len(t, rows, 1)
	restored, err := r.snapshotTenant(ctx, 7)
	require.NoError(t, err)
	require.Equal(t, originalID, restored.Cube.ArtifactID)
	_, err = r.GetCubeObjectMapping(ctx, 8, "foreign")
	require.NoError(t, err)
	var policies int64
	require.NoError(t, r.db.Table("ontology_cube_read_policies").Where("tenant_id = ?", 7).Count(&policies).Error)
	require.EqualValues(t, 1, policies)
	// Format-2 snapshots predating Cube explicitly remove later opt-ins.
	require.NoError(t, r.restoreTenant(ctx, 7, legacy))
	_, err = r.GetCubeObjectMapping(ctx, 7, o.ID)
	require.ErrorIs(t, err, ErrNotFound)
	restored, err = r.snapshotTenant(ctx, 7)
	require.NoError(t, err)
	require.Nil(t, restored.Cube)
	// The historical bounded format-0 path has the same no-opt-in semantics.
	_, err = e.SaveCubeObjectMapping(ctx, 7, "owner", o.ID, cubeDefinition(attrs))
	require.NoError(t, err)
	legacy.Format = 0
	require.NoError(t, r.restoreTenant(ctx, 7, legacy))
	_, err = r.GetCubeObjectMapping(ctx, 7, o.ID)
	require.ErrorIs(t, err, ErrNotFound)
}

func TestCubeMappingSQLiteMigration(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "cube.db")), &gorm.Config{})
	require.NoError(t, err)
	up, err := os.ReadFile("../../migrations/fork-sqlite/000025_ontology_cube_models.up.sql")
	require.NoError(t, err)
	require.NoError(t, db.Exec(string(up)).Error)
	for _, table := range []string{"ontology_cube_object_mappings", "ontology_cube_read_policies"} {
		require.True(t, db.Migrator().HasTable(table))
	}
	row := CubeObjectMapping{TenantID: 7, ObjectID: "object", DomainID: "domain", Definition: types.JSON(`{"primaryKeyAttributeIds":["id"],"metrics":[],"joins":[]}`)}
	require.NoError(t, db.Create(&row).Error)
	require.Error(t, db.Create(&row).Error)
	row.TenantID = 8
	require.NoError(t, db.Create(&row).Error)
	down, err := os.ReadFile("../../migrations/fork-sqlite/000025_ontology_cube_models.down.sql")
	require.NoError(t, err)
	require.NoError(t, db.Exec(string(down)).Error)
	for _, table := range []string{"ontology_cube_object_mappings", "ontology_cube_read_policies"} {
		require.False(t, db.Migrator().HasTable(table))
	}
}

func TestCubeMappingScopeValidationAndPublication(t *testing.T) {
	ctx := context.Background()
	e, r, o, attrs, _ := cubeMappingFixture(t)
	metric := &Metric{ID: newID(), TenantID: 7, ObjectID: o.ID, Name: "Amount"}
	require.NoError(t, r.CreateMetric(ctx, metric))
	valid := cubeDefinition(attrs)
	valid.Where = []CubeScopeFilter{{AttributeID: attrs[0].ID, Operator: "equals", Values: []string{"out_invoice"}}}
	valid.Metrics = []CubeMetricMapping{{MetricID: metric.ID, Aggregation: "sum", AttributeID: attrs[1].ID,
		Filters: []CubeScopeFilter{{AttributeID: attrs[0].ID, Operator: "notEquals", Values: []string{"draft"}}}}}
	_, err := e.SaveCubeObjectMapping(ctx, 7, "owner", o.ID, valid)
	require.NoError(t, err)
	for _, mutate := range []func(*CubeObjectMappingDefinition){
		func(d *CubeObjectMappingDefinition) { d.Where[0].AttributeID = "unknown-attribute" },
		func(d *CubeObjectMappingDefinition) { d.Where[0].Operator = "=" },
		func(d *CubeObjectMappingDefinition) { d.Where[0].Values = nil },
		func(d *CubeObjectMappingDefinition) { d.Where[0].Operator = "gt"; d.Where[0].Values = []string{"1", "2"} },
		func(d *CubeObjectMappingDefinition) { d.Metrics[0].Filters[0].AttributeID = "unknown-attribute" },
		func(d *CubeObjectMappingDefinition) { d.Metrics[0].Filters[0].Operator = "contains" },
	} {
		bad := normalizeCubeDefinition(valid)
		mutate(&bad)
		_, err := e.SaveCubeObjectMapping(ctx, 7, "owner", o.ID, bad)
		require.ErrorIs(t, err, ErrInvalid)
	}
	// Scopes flow into the typed generator spec and survive snapshot decode.
	st, err := r.snapshotTenant(ctx, 7)
	require.NoError(t, err)
	require.Equal(t, []cubemodel.ScopeFilterSpec{{AttributeID: attrs[0].ID, Operator: "equals", Values: []string{"out_invoice"}}}, st.Cube.Spec.Objects[0].Where)
	require.Equal(t, []cubemodel.ScopeFilterSpec{{AttributeID: attrs[0].ID, Operator: "notEquals", Values: []string{"draft"}}}, st.Cube.Spec.Objects[0].Metrics[0].Filters)
	// A legacy definition without scope fields still decodes unchanged.
	legacy := normalizeCubeDefinition(cubeDefinition(attrs))
	raw, err := json.Marshal(legacy)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "where")
	require.NotContains(t, string(raw), "filters")
	var decoded CubeObjectMappingDefinition
	require.NoError(t, json.Unmarshal(raw, &decoded))
	require.Equal(t, legacy, normalizeCubeDefinition(decoded))
}
