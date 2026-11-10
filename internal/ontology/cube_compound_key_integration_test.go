//go:build disposable_db

package ontology

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/cubemodel"
	"github.com/Tencent/WeKnora/internal/ontology/dbinspector"
	"github.com/Tencent/WeKnora/internal/testutil/disposablecube"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// A compound primary key must reach Cube as several primary_key dimensions.
// Cube then ANDs them for row counting and ungrouped deduplication, so SUM and
// COUNT stay per row instead of per first-key duplicating or dropping rows.
func TestDisposableCubeCompoundPrimaryKey(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	_, here, _, ok := runtime.Caller(0)
	require.True(t, ok)
	files := map[string][]byte{}
	for _, name := range []string{"cube.js", "runtime.js", "runtime-ontology.js"} {
		data, err := os.ReadFile(filepath.Join(filepath.Dir(here), "../../deploy/cube", name))
		require.NoError(t, err)
		files[name] = data
	}
	var e *Engine
	fixture := disposablecube.StartGoverned(t, files, func(setup disposablecube.GovernedSetup) http.Handler {
		db, err := setup.Admin(ctx)
		require.NoError(t, err)
		defer db.Close()
		// Two rows share the first key column: only (id, line) is unique.
		for _, statement := range []string{
			"CREATE TABLE invoice_lines(doc_id VARCHAR(16) NOT NULL,line_no INT NOT NULL,org VARCHAR(16) NOT NULL,amount DECIMAL(18,2) NOT NULL,PRIMARY KEY(doc_id,line_no))",
			"INSERT INTO invoice_lines VALUES('A',1,'orgA',5.05),('A',2,'orgA',20.20),('B',1,'orgA',10.10),('C',1,'orgB',900.99)",
		} {
			if _, err = db.ExecContext(ctx, statement); err != nil {
				t.Fatal("owned compound-key source setup failed (details withheld)")
			}
		}
		e = newCompoundKeyFixture(t, &setup)
		router := gin.New()
		router.POST("/internal/ontology/cube/admit", e.CubeAdmission)
		return router
	})
	require.NoError(t, fixture.VerifyReaderReadOnly(ctx))
	require.NoError(t, fixture.WaitReady(ctx))
	client, err := fixture.Client(ctx)
	require.NoError(t, err)
	e.cube.loader = client

	view, err := e.LoadPublishedReadView(ctx, publishedTestTenant, "")
	require.NoError(t, err)

	detail, err := e.QueryCubePublishedView(ctx, publishedTestTenant, "reader", view,
		CubeBusinessQuery{Kind: "detail", ObjectID: "line", AttributeIDs: []string{"id", "line", "amount"}}, []string{"sales"})
	require.NoError(t, err)
	require.Len(t, detail.Rows, 3, "orgA lines; each (id,line) appears once")
	seen := map[string]bool{}
	for _, row := range detail.Rows {
		key := row["id"].(string) + ":" + jsonString(row["line"])
		require.False(t, seen[key], "duplicate compound key %s", key)
		seen[key] = true
	}
	require.True(t, seen["A:1"] && seen["A:2"] && seen["B:1"])

	agg, err := e.QueryCubePublishedView(ctx, publishedTestTenant, "reader", view,
		CubeBusinessQuery{Kind: "aggregate", ObjectID: "line", MetricIDs: []string{"sum-amount", "rows"}}, []string{"sales"})
	require.NoError(t, err)
	require.Len(t, agg.Rows, 1)
	productionDecimal(t, agg.Rows[0]["sum-amount"], "35.35")
	productionDecimal(t, agg.Rows[0]["rows"], "3")
}

func jsonString(value any) string {
	switch v := value.(type) {
	case string:
		return v
	default:
		encoded, _ := json.Marshal(v)
		return string(encoded)
	}
}

func newCompoundKeyFixture(t *testing.T, setup *disposablecube.GovernedSetup) *Engine {
	t.Helper()
	ctx := context.Background()
	e, r, st := publishedTestEngine(t)
	e.cfg.SecretKey = cubeSecuritySecret(t)
	e.actionIdentityResolver = func(context.Context, uint64, string) (types.TenantRole, bool, error) {
		return types.TenantRoleViewer, false, nil
	}
	require.NoError(t, r.DB().Create(&Grant{ID: newID(), TenantID: publishedTestTenant, DomainID: "sales", SubjectType: SubjectUser, SubjectID: "reader", Role: GrantViewer}).Error)
	st.Objects = []Object{{ID: "line", TenantID: publishedTestTenant, DomainID: "sales", Name: "Invoice line", Status: ObjectPublished}}
	st.Attributes = []Attribute{
		{ID: "id", TenantID: publishedTestTenant, ObjectID: "line", Name: "ID", Type: AttrString, Bind: "source.invoice_lines.doc_id"},
		{ID: "line", TenantID: publishedTestTenant, ObjectID: "line", Name: "Line", Type: AttrInteger, Bind: "source.invoice_lines.line_no"},
		{ID: "org", TenantID: publishedTestTenant, ObjectID: "line", Name: "Organization", Type: AttrString, Bind: "source.invoice_lines.org"},
		{ID: "amount", TenantID: publishedTestTenant, ObjectID: "line", Name: "Amount", Type: AttrDecimal, Bind: "source.invoice_lines.amount"},
	}
	st.Metrics = []Metric{{ID: "sum-amount", TenantID: publishedTestTenant, ObjectID: "line", Name: "Total"}, {ID: "rows", TenantID: publishedTestTenant, ObjectID: "line", Name: "Rows"}}
	// The default fixture's relation/action/shape/question all target object
	// "order", which this state replaces; the snapshot must still be complete
	// (non-nil) to load, so point them at the surviving object instead.
	for i := range st.Relations {
		st.Relations[i].FromObjectID, st.Relations[i].ToObjectID = "line", "line"
	}
	for i := range st.Actions {
		st.Actions[i].TargetObjectID = "line"
	}
	for i := range st.Shapes {
		st.Shapes[i].TargetObjectID = "line"
	}
	st.Vocabularies, st.Terms = []Vocabulary{}, []VocabularyTerm{}
	structure, err := json.Marshal([]SnapshotTable{{Schema: "acceptance", Name: "invoice_lines", Columns: []dbinspector.ColumnSchema{{Name: "doc_id"}, {Name: "line_no"}, {Name: "org"}, {Name: "amount"}}}})
	require.NoError(t, err)
	conn := &Connection{ID: "compound-source", TenantID: publishedTestTenant, Name: "source", Kind: ConnKindDB, DBType: "mysql", Host: setup.NetworkHost, Port: setup.Port, Database: setup.Database, Username: setup.Username, Status: ConnOK, StructureSnapshot: structure}
	conn.PasswordEnc, err = encryptSecret(e.cfg.SecretKey, setup.Password)
	require.NoError(t, err)
	require.NoError(t, r.CreateConnection(ctx, conn))
	target, err := resolveDBReadTarget(conn, st.Attributes)
	require.NoError(t, err)
	st.Bindings = nil
	for _, a := range st.Attributes {
		st.Bindings = append(st.Bindings, PublishedBinding{AttributeID: a.ID, ConnectionID: conn.ID, ConnectionName: conn.Name, TargetHash: connectionTargetHash(conn), DBReadTarget: target})
	}
	definition := normalizeCubeDefinition(CubeObjectMappingDefinition{
		PrimaryKeyAttributeIDs: []string{"id", "line"},
		Metrics:                []CubeMetricMapping{{MetricID: "sum-amount", Aggregation: "sum", AttributeID: "amount"}, {MetricID: "rows", Aggregation: "count"}},
	})
	mappings := []PublishedCubeObjectMapping{{ObjectID: "line", DomainID: "sales", Definition: definition}}
	spec, err := cubeSourceFromSnapshot(st, publishedTestTenant, mappings, map[string]string{conn.ID: "mysql"})
	require.NoError(t, err)
	artifact, err := cubemodel.Build(spec)
	require.NoError(t, err)
	st.Cube = &CubePublication{Format: 1, ArtifactID: artifact.ID, Spec: artifact.Manifest.Source, Mappings: mappings}
	version := publishedTestVersion(t, r, st, "compound-key")
	_, err = e.LoadPublishedReadView(ctx, publishedTestTenant, version.ID)
	require.NoError(t, err)
	raw, err := json.Marshal(CubePolicyDefinition{Format: 1, AttributeIDs: []string{"id", "line", "org", "amount"}, MetricIDs: []string{"sum-amount", "rows"}, Filters: []CubeRowFilter{{AttributeID: "org", Operator: "equals", Values: []string{"orgA"}}}})
	require.NoError(t, err)
	require.NoError(t, r.DB().Create(&CubeReadPolicy{TenantID: publishedTestTenant, ObjectID: "line", UserID: "reader", Definition: raw}).Error)
	e.cube = &cubeRuntime{config: CubeConfig{Enabled: true, Secret: setup.Secret, AdmissionKey: setup.AdmissionKey}}
	return e
}
// Real ERP schemas use non-ASCII physical names. The generator quotes them
// exactly, and Cube's f-string template must still receive them as SQL
// identifiers rather than as template expressions.
func TestDisposableCubeUnicodeIdentifiers(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	_, here, _, ok := runtime.Caller(0)
	require.True(t, ok)
	files := map[string][]byte{}
	for _, name := range []string{"cube.js", "runtime.js", "runtime-ontology.js"} {
		data, err := os.ReadFile(filepath.Join(filepath.Dir(here), "../../deploy/cube", name))
		require.NoError(t, err)
		files[name] = data
	}
	var e *Engine
	fixture := disposablecube.StartGoverned(t, files, func(setup disposablecube.GovernedSetup) http.Handler {
		db, err := setup.Admin(ctx)
		require.NoError(t, err)
		defer db.Close()
		for _, statement := range []string{
			"CREATE TABLE `订单`(`订单号` VARCHAR(16) NOT NULL,`客户编号` VARCHAR(16) NOT NULL,`金额` DECIMAL(18,2) NOT NULL,PRIMARY KEY(`订单号`))",
			"INSERT INTO `订单` VALUES('A',1,100.50),('B',1,200.25),('C',2,900.99)",
		} {
			if _, err = db.ExecContext(ctx, statement); err != nil {
				t.Fatal("owned unicode-identifier source setup failed (details withheld)")
			}
		}
		e = newUnicodeIdentifierFixture(t, &setup)
		router := gin.New()
		router.POST("/internal/ontology/cube/admit", e.CubeAdmission)
		return router
	})
	require.NoError(t, fixture.VerifyReaderReadOnly(ctx))
	require.NoError(t, fixture.WaitReady(ctx))
	client, err := fixture.Client(ctx)
	require.NoError(t, err)
	e.cube.loader = client

	view, err := e.LoadPublishedReadView(ctx, publishedTestTenant, "")
	require.NoError(t, err)
	result, err := e.QueryCubePublishedView(ctx, publishedTestTenant, "reader", view,
		CubeBusinessQuery{Kind: "detail", ObjectID: "orders", AttributeIDs: []string{"order-id", "amount"}}, []string{"sales"})
	require.NoError(t, err)
	require.Len(t, result.Rows, 3)
	require.Equal(t, "900.99", jsonString(result.Rows[2]["amount"]))

	agg, err := e.QueryCubePublishedView(ctx, publishedTestTenant, "reader", view,
		CubeBusinessQuery{Kind: "aggregate", ObjectID: "orders", MetricIDs: []string{"total"}, Filters: []CubeQueryFilter{{AttributeID: "customer", Operator: "equals", Values: []string{"1"}}}}, []string{"sales"})
	require.NoError(t, err)
	productionDecimal(t, agg.Rows[0]["total"], "300.75")
}

func newUnicodeIdentifierFixture(t *testing.T, setup *disposablecube.GovernedSetup) *Engine {
	t.Helper()
	ctx := context.Background()
	e, r, st := publishedTestEngine(t)
	e.cfg.SecretKey = cubeSecuritySecret(t)
	e.actionIdentityResolver = func(context.Context, uint64, string) (types.TenantRole, bool, error) {
		return types.TenantRoleViewer, false, nil
	}
	require.NoError(t, r.DB().Create(&Grant{ID: newID(), TenantID: publishedTestTenant, DomainID: "sales", SubjectType: SubjectUser, SubjectID: "reader", Role: GrantViewer}).Error)
	st.Objects = []Object{{ID: "orders", TenantID: publishedTestTenant, DomainID: "sales", Name: "订单", Status: ObjectPublished}}
	st.Attributes = []Attribute{
		{ID: "order-id", TenantID: publishedTestTenant, ObjectID: "orders", Name: "订单号", Type: AttrString, Bind: "source.订单.订单号"},
		{ID: "customer", TenantID: publishedTestTenant, ObjectID: "orders", Name: "客户编号", Type: AttrString, Bind: "source.订单.客户编号"},
		{ID: "amount", TenantID: publishedTestTenant, ObjectID: "orders", Name: "金额", Type: AttrDecimal, Bind: "source.订单.金额"},
	}
	st.Metrics = []Metric{{ID: "total", TenantID: publishedTestTenant, ObjectID: "orders", Name: "金额合计"}}
	for i := range st.Relations {
		st.Relations[i].FromObjectID, st.Relations[i].ToObjectID = "orders", "orders"
	}
	for i := range st.Actions {
		st.Actions[i].TargetObjectID = "orders"
	}
	for i := range st.Shapes {
		st.Shapes[i].TargetObjectID = "orders"
	}
	st.Vocabularies, st.Terms = []Vocabulary{}, []VocabularyTerm{}
	structure, err := json.Marshal([]SnapshotTable{{Schema: "acceptance", Name: "订单", Columns: []dbinspector.ColumnSchema{{Name: "订单号"}, {Name: "客户编号"}, {Name: "金额"}}}})
	require.NoError(t, err)
	conn := &Connection{ID: "unicode-source", TenantID: publishedTestTenant, Name: "source", Kind: ConnKindDB, DBType: "mysql", Host: setup.NetworkHost, Port: setup.Port, Database: setup.Database, Username: setup.Username, Status: ConnOK, StructureSnapshot: structure}
	conn.PasswordEnc, err = encryptSecret(e.cfg.SecretKey, setup.Password)
	require.NoError(t, err)
	require.NoError(t, r.CreateConnection(ctx, conn))
	target, err := resolveDBReadTarget(conn, st.Attributes)
	require.NoError(t, err)
	st.Bindings = nil
	for _, a := range st.Attributes {
		st.Bindings = append(st.Bindings, PublishedBinding{AttributeID: a.ID, ConnectionID: conn.ID, ConnectionName: conn.Name, TargetHash: connectionTargetHash(conn), DBReadTarget: target})
	}
	definition := normalizeCubeDefinition(CubeObjectMappingDefinition{
		PrimaryKeyAttributeIDs: []string{"order-id"},
		Metrics:                []CubeMetricMapping{{MetricID: "total", Aggregation: "sum", AttributeID: "amount"}},
	})
	mappings := []PublishedCubeObjectMapping{{ObjectID: "orders", DomainID: "sales", Definition: definition}}
	spec, err := cubeSourceFromSnapshot(st, publishedTestTenant, mappings, map[string]string{conn.ID: "mysql"})
	require.NoError(t, err)
	artifact, err := cubemodel.Build(spec)
	require.NoError(t, err)
	st.Cube = &CubePublication{Format: 1, ArtifactID: artifact.ID, Spec: artifact.Manifest.Source, Mappings: mappings}
	version := publishedTestVersion(t, r, st, "unicode-identifiers")
	_, err = e.LoadPublishedReadView(ctx, publishedTestTenant, version.ID)
	require.NoError(t, err)
	raw, err := json.Marshal(CubePolicyDefinition{Format: 1, AttributeIDs: []string{"order-id", "customer", "amount"}, MetricIDs: []string{"total"}, AllowAll: true, Filters: []CubeRowFilter{}})
	require.NoError(t, err)
	require.NoError(t, r.DB().Create(&CubeReadPolicy{TenantID: publishedTestTenant, ObjectID: "orders", UserID: "reader", Definition: raw}).Error)
	e.cube = &cubeRuntime{config: CubeConfig{Enabled: true, Secret: setup.Secret, AdmissionKey: setup.AdmissionKey}}
	return e
}
