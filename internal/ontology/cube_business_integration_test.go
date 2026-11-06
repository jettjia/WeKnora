//go:build disposable_db

package ontology

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/ontology/dbinspector"
	"github.com/Tencent/WeKnora/internal/testutil/disposablecube"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// Monthly sales is authored and published just like a business model. SQLite is
// scratch metadata only; the only business executor is the fixture's real Cube.
func TestDisposableCubeBusinessMonthlySales(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	_, here, _, ok := runtime.Caller(0)
	require.True(t, ok)
	files := map[string][]byte{}
	for _, name := range []string{"cube.js", "runtime.js", "runtime-ontology.js"} {
		data, err := os.ReadFile(filepath.Join(filepath.Dir(here), "../../deploy/cube", name))
		require.NoError(t, err)
		files[name] = data
	}
	var business *monthlySalesFixture
	var admissions atomic.Int64
	fixture := disposablecube.StartGoverned(t, files, func(setup disposablecube.GovernedSetup) http.Handler {
		db, err := setup.Admin(ctx)
		require.NoError(t, err)
		defer db.Close()
		for _, statement := range monthlySalesSourceSQL {
			if _, err := db.ExecContext(ctx, statement); err != nil {
				t.Fatal("owned monthly sales source setup failed (details withheld)")
			}
		}
		business = newMonthlySalesFixture(t, setup)
		router := gin.New()
		router.POST("/internal/ontology/cube/admit", func(c *gin.Context) {
			business.e.CubeAdmission(c)
			if c.Writer.Status() == http.StatusOK {
				admissions.Add(1)
			}
		})
		return router
	})
	require.NoError(t, fixture.VerifyReaderReadOnly(ctx))
	require.NoError(t, fixture.WaitReady(ctx))
	client, err := fixture.Client(ctx)
	require.NoError(t, err)
	business.e.cube.loader = client

	// Independent reference only: SELECT on this fixture's ownership-checked
	// Admin, never the production query path or a replacement Cube loader.
	db, err := fixture.Admin(ctx)
	require.NoError(t, err)
	defer db.Close()
	rows, err := db.QueryContext(ctx, `SELECT c.id,c.name,SUM(o.amount),COUNT(*),DATE_FORMAT(o.ordered_at,'%Y-%m-01T00:00:00.000')
FROM orders o JOIN customers c ON c.id=o.customer_id
WHERE o.org='orgA' AND c.org='orgA' AND o.status='completed' AND o.is_deleted=0
AND o.ordered_at >= '2026-10-01 00:00:00' AND o.ordered_at < '2026-11-01 00:00:00'
GROUP BY c.id,c.name,DATE_FORMAT(o.ordered_at,'%Y-%m-01T00:00:00.000')
ORDER BY SUM(o.amount) DESC,c.id ASC LIMIT 5`)
	require.NoError(t, err)
	var oracle []monthlySalesRow
	for rows.Next() {
		var row monthlySalesRow
		require.NoError(t, rows.Scan(&row.id, &row.name, &row.total, &row.count, &row.month))
		oracle = append(oracle, row)
	}
	require.NoError(t, rows.Err())
	require.NoError(t, rows.Close())
	require.Equal(t, monthlySalesExpected, oracle, "independent SELECT must agree with the static business answer")

	query := business.query()
	business.assertQuery(t, ctx, business.view, query, monthlySalesExpected)
	require.Positive(t, admissions.Load(), "positive business query must pass the actual runtime admission handler")
	// Equal totals at both the top and cutoff make ID ordering observable. A
	// sixth qualifying customer ensures LIMIT and OFFSET are real pagination.
	query.Limit = 2
	business.assertQuery(t, ctx, business.view, query, monthlySalesExpected[:2])
	query.Offset = 2
	business.assertQuery(t, ctx, business.view, query, monthlySalesExpected[2:4])
	query.Limit, query.Offset = 1, 4
	business.assertQuery(t, ctx, business.view, query, monthlySalesExpected[4:])
	query.Offset = 5
	business.assertQuery(t, ctx, business.view, query, []monthlySalesRow{{"A06", "Foxtrot", "300.00", "1", "2026-10-01T00:00:00.000"}})

	// Publish a genuinely different mapping through the normal pipeline. v2
	// changes sales from SUM to MAX; the already-loaded v1 must remain SUM.
	old := business.view
	business.mapping.Metrics[0].Aggregation = "max"
	_, err = business.e.SaveCubeObjectMapping(ctx, publishedTestTenant, "owner", business.order.ID, business.mapping)
	require.NoError(t, err)
	v2 := business.publish(t)
	require.NotEqual(t, old.VersionID(), v2.VersionID())
	require.NotEqual(t, old.state.Cube.ArtifactID, v2.state.Cube.ArtifactID)
	business.assertQuery(t, ctx, old, business.query(), monthlySalesExpected)
	business.assertQuery(t, ctx, v2, business.query(), []monthlySalesRow{
		{"A02", "Shared", "1000.10", "1", "2026-10-01T00:00:00.000"},
		{"A03", "Charlie", "800.20", "1", "2026-10-01T00:00:00.000"},
		{"A01", "Shared", "600.05", "2", "2026-10-01T00:00:00.000"},
		{"A04", "Delta", "500.50", "1", "2026-10-01T00:00:00.000"},
		{"A05", "Echo", "300.00", "1", "2026-10-01T00:00:00.000"},
	})

	t.Run("missing-joined-policy", func(t *testing.T) {
		require.NoError(t, business.e.RevokeCubeReadPolicy(ctx, publishedTestTenant, "owner", business.customer.ID, "reader"))
		result, err := business.e.QueryCubePublishedView(ctx, publishedTestTenant, "reader", old, business.query(), []string{business.domain.ID})
		require.Error(t, err)
		require.Nil(t, result)
		business.savePolicy(t, business.customer.ID, "reader", business.customerPolicy)
	})
	t.Run("no-grant", func(t *testing.T) {
		result, err := business.e.QueryCubePublishedView(ctx, publishedTestTenant, "ungranted", old, business.query(), []string{business.domain.ID})
		require.ErrorIs(t, err, ErrForbidden)
		require.Nil(t, result)
	})
	t.Run("revoked-grant-after-warm-query", func(t *testing.T) {
		business.assertQuery(t, ctx, old, business.query(), monthlySalesExpected)
		require.NoError(t, business.e.DeleteGrant(ctx, publishedTestTenant, "owner", business.grant.ID))
		result, err := business.e.QueryCubePublishedView(ctx, publishedTestTenant, "reader", old, business.query(), []string{business.domain.ID})
		require.ErrorIs(t, err, ErrForbidden)
		require.Nil(t, result)
	})
}

type monthlySalesRow struct{ id, name, total, count, month string }

var monthlySalesExpected = []monthlySalesRow{
	{"A01", "Shared", "1000.10", "2", "2026-10-01T00:00:00.000"},
	{"A02", "Shared", "1000.10", "1", "2026-10-01T00:00:00.000"},
	{"A03", "Charlie", "800.20", "1", "2026-10-01T00:00:00.000"},
	{"A04", "Delta", "500.50", "1", "2026-10-01T00:00:00.000"},
	{"A05", "Echo", "300.00", "1", "2026-10-01T00:00:00.000"},
}

var monthlySalesSourceSQL = []string{
	`CREATE TABLE customers(id VARCHAR(16) PRIMARY KEY,name VARCHAR(64) NOT NULL,org VARCHAR(16) NOT NULL)`,
	`CREATE TABLE orders(id BIGINT PRIMARY KEY,customer_id VARCHAR(16) NOT NULL,org VARCHAR(16) NOT NULL,amount DECIMAL(18,2) NOT NULL,ordered_at DATETIME(3) NOT NULL,status VARCHAR(16) NOT NULL,is_deleted INT NOT NULL)`,
	`INSERT INTO customers VALUES ('A01','Shared','orgA'),('A02','Shared','orgA'),('A03','Charlie','orgA'),('A04','Delta','orgA'),('A05','Echo','orgA'),('A06','Foxtrot','orgA'),('B01','Shared','orgB')`,
	`INSERT INTO orders VALUES
(1,'A01','orgA',600.05,'2026-10-01 00:00:00.000','completed',0),
(2,'A01','orgA',400.05,'2026-10-31 23:59:59.999','completed',0),
(3,'A02','orgA',1000.10,'2026-10-15 12:00:00.000','completed',0),
(4,'A03','orgA',800.20,'2026-10-12 12:00:00.000','completed',0),
(5,'A04','orgA',500.50,'2026-10-20 12:00:00.000','completed',0),
(6,'A05','orgA',300.00,'2026-10-22 12:00:00.000','completed',0),
(7,'A06','orgA',300.00,'2026-10-23 12:00:00.000','completed',0),
(8,'A06','orgA',90000.01,'2026-09-30 23:59:59.999','completed',0),
(9,'A06','orgA',90000.02,'2026-11-01 00:00:00.000','completed',0),
(10,'A06','orgA',90000.03,'2026-10-02 00:00:00.000','pending',0),
(11,'A06','orgA',90000.04,'2026-10-03 00:00:00.000','cancelled',0),
(12,'A06','orgA',90000.05,'2026-10-04 00:00:00.000','completed',1),
(13,'B01','orgB',90000.06,'2026-10-05 00:00:00.000','completed',0),
(14,'A06','orgB',90000.07,'2026-10-06 00:00:00.000','completed',0),
(15,'B01','orgA',90000.08,'2026-10-07 00:00:00.000','completed',0)`,
}

type monthlySalesFixture struct {
	e               *Engine
	domain          *Domain
	order, customer *Object
	attrs           map[string]*Attribute
	total, count    *Metric
	placed          *Relation
	grant           *Grant
	mapping         CubeObjectMappingDefinition
	customerPolicy  CubePolicyDefinition
	view            *PublishedReadView
}

func newMonthlySalesFixture(t *testing.T, setup disposablecube.GovernedSetup) *monthlySalesFixture {
	t.Helper()
	ctx := context.Background()
	e, r := newTestEngine(t)
	e.cfg.SecretKey = cubeSecuritySecret(t)
	e.cfg.EnforceDomainGrants = true
	e.actionIdentityResolver = func(_ context.Context, _ uint64, user string) (types.TenantRole, bool, error) {
		if user == "owner" {
			return types.TenantRoleContributor, false, nil
		}
		return types.TenantRoleViewer, false, nil
	}
	e.dbReadOpen = func(context.Context, *Connection) (*gorm.DB, func(), error) {
		t.Error("business query attempted a direct database opener")
		return nil, nil, errors.New("direct database opener forbidden in monthly sales acceptance")
	}
	e.cube = &cubeRuntime{config: CubeConfig{Enabled: true, Secret: setup.Secret, AdmissionKey: setup.AdmissionKey}}
	f := &monthlySalesFixture{e: e, attrs: map[string]*Attribute{}}

	// Local projection protocol only, not the developer's engine endpoint.
	var mu sync.Mutex
	var receipt ProjectionReceipt
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch req.URL.Path {
		case "/api/weknora/published/capabilities":
			_ = json.NewEncoder(w).Encode(map[string]bool{publishedProjectionCapability: true})
		case "/api/weknora/published/replace":
			var pkg ProjectionPackage
			if json.NewDecoder(req.Body).Decode(&pkg) != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			receipt = ProjectionReceipt{Key: pkg.Key, Generation: pkg.Generation, VersionID: pkg.VersionID, Version: pkg.Version, SnapshotHash: pkg.SnapshotHash, PayloadHash: pkg.PayloadHash}
			_ = json.NewEncoder(w).Encode(receipt)
		case "/api/weknora/published/status":
			_ = json.NewEncoder(w).Encode(receipt)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)
	e.ec = NewEngineClient(server.URL, 5*time.Second)
	var err error
	f.domain, err = e.CreateDomain(ctx, publishedTestTenant, "owner", &Domain{Name: "Monthly sales", Status: StatusActive})
	require.NoError(t, err)
	f.customer, err = e.CreateObject(ctx, publishedTestTenant, "owner", &Object{DomainID: f.domain.ID, Name: "Customer"})
	require.NoError(t, err)
	f.order, err = e.CreateObject(ctx, publishedTestTenant, "owner", &Object{DomainID: f.domain.ID, Name: "Order"})
	require.NoError(t, err)
	for _, field := range []struct {
		key, table, column, typ string
		object                  *Object
	}{
		{"customerID", "customers", "id", AttrString, f.customer},
		{"customerName", "customers", "name", AttrString, f.customer},
		{"customerOrg", "customers", "org", AttrString, f.customer},
		{"orderID", "orders", "id", AttrInteger, f.order},
		{"orderCustomerID", "orders", "customer_id", AttrString, f.order},
		{"orderOrg", "orders", "org", AttrString, f.order},
		{"amount", "orders", "amount", AttrDecimal, f.order},
		{"orderedAt", "orders", "ordered_at", AttrDate, f.order},
		{"status", "orders", "status", AttrString, f.order},
		{"isDeleted", "orders", "is_deleted", AttrInteger, f.order},
	} {
		f.attrs[field.key], err = e.CreateAttribute(ctx, publishedTestTenant, "owner", &Attribute{ObjectID: field.object.ID, Name: field.key, Type: field.typ, Bind: "source." + field.table + "." + field.column})
		require.NoError(t, err)
	}
	conn, err := e.CreateConnection(ctx, publishedTestTenant, "owner", &ConnectionInput{Name: "source", Kind: ConnKindDB, DBType: "mysql", Host: setup.NetworkHost, Port: setup.Port, Database: setup.Database, Username: setup.Username, Password: setup.Password})
	require.NoError(t, err)
	require.NotEmpty(t, conn.PasswordEnc)
	require.NotEqual(t, setup.Password, conn.PasswordEnc)
	structure, err := json.Marshal([]SnapshotTable{
		{Schema: setup.Database, Name: "customers", Columns: []dbinspector.ColumnSchema{{Name: "id"}, {Name: "name"}, {Name: "org"}}},
		{Schema: setup.Database, Name: "orders", Columns: []dbinspector.ColumnSchema{{Name: "id"}, {Name: "customer_id"}, {Name: "org"}, {Name: "amount"}, {Name: "ordered_at"}, {Name: "status"}, {Name: "is_deleted"}}},
	})
	require.NoError(t, err)
	conn.StructureSnapshot, conn.Status = structure, ConnOK
	require.NoError(t, r.SaveConnection(ctx, conn))
	f.total, err = e.CreateMetric(ctx, publishedTestTenant, "owner", &Metric{ObjectID: f.order.ID, Name: "Sales", Expr: "Sales amount (display only)"})
	require.NoError(t, err)
	f.count, err = e.CreateMetric(ctx, publishedTestTenant, "owner", &Metric{ObjectID: f.order.ID, Name: "Order count", Expr: "Order count (display only)"})
	require.NoError(t, err)
	f.placed, err = e.CreateRelation(ctx, publishedTestTenant, "owner", &Relation{DomainID: f.domain.ID, Name: "Order customer", FromObjectID: f.order.ID, ToObjectID: f.customer.ID, Cardinality: "N:1", ViaType: ViaForeignKey, ViaNote: "orders.customer_id = customers.id"})
	require.NoError(t, err)
	_, err = e.SaveCubeObjectMapping(ctx, publishedTestTenant, "owner", f.customer.ID, CubeObjectMappingDefinition{PrimaryKeyAttributeIDs: []string{f.id("customerID")}})
	require.NoError(t, err)
	f.mapping = CubeObjectMappingDefinition{PrimaryKeyAttributeIDs: []string{f.id("orderID")}, Metrics: []CubeMetricMapping{{MetricID: f.total.ID, Aggregation: "sum", AttributeID: f.id("amount")}, {MetricID: f.count.ID, Aggregation: "count"}}, Joins: []CubeJoinMapping{{RelationID: f.placed.ID, ToObjectID: f.customer.ID, FromAttributeID: f.id("orderCustomerID"), ToAttributeID: f.id("customerID"), Relationship: "many_to_one"}}}
	_, err = e.SaveCubeObjectMapping(ctx, publishedTestTenant, "owner", f.order.ID, f.mapping)
	require.NoError(t, err)
	f.grant, err = e.CreateGrant(ctx, publishedTestTenant, "owner", &Grant{DomainID: f.domain.ID, SubjectType: SubjectUser, SubjectID: "reader", Role: GrantViewer})
	require.NoError(t, err)
	f.savePolicy(t, f.order.ID, "reader", CubePolicyDefinition{Format: 1, AttributeIDs: []string{f.id("orderID"), f.id("orderCustomerID"), f.id("orderOrg"), f.id("amount"), f.id("orderedAt"), f.id("status"), f.id("isDeleted")}, MetricIDs: []string{f.total.ID, f.count.ID}, Filters: []CubeRowFilter{{AttributeID: f.id("orderOrg"), Operator: "equals", Values: []string{"orgA"}}}})
	f.customerPolicy = CubePolicyDefinition{Format: 1, AttributeIDs: []string{f.id("customerID"), f.id("customerName"), f.id("customerOrg")}, Filters: []CubeRowFilter{{AttributeID: f.id("customerOrg"), Operator: "equals", Values: []string{"orgA"}}}}
	f.savePolicy(t, f.customer.ID, "reader", f.customerPolicy)
	f.view = f.publish(t)
	return f
}

func (f *monthlySalesFixture) id(key string) string { return f.attrs[key].ID }
func (f *monthlySalesFixture) savePolicy(t *testing.T, object, user string, policy CubePolicyDefinition) {
	t.Helper()
	_, err := f.e.SaveCubeReadPolicy(context.Background(), publishedTestTenant, "owner", object, user, policy)
	require.NoError(t, err)
}
func (f *monthlySalesFixture) publish(t *testing.T) *PublishedReadView {
	t.Helper()
	result, err := f.e.Publish(context.Background(), publishedTestTenant, "owner", "monthly sales acceptance")
	require.NoError(t, err)
	require.True(t, result.Published, "blockers: %v", result.Blockers)
	require.True(t, result.ProjectOK, "projection: %s/%s", result.ProjectionStatus, result.ProjectionError)
	view, err := f.e.LoadPublishedReadView(context.Background(), publishedTestTenant, "")
	require.NoError(t, err)
	return view
}
func (f *monthlySalesFixture) query() CubeBusinessQuery {
	return CubeBusinessQuery{Kind: "aggregate", ObjectID: f.order.ID, MetricIDs: []string{f.total.ID, f.count.ID}, GroupByIDs: []string{f.id("customerID"), f.id("customerName")}, RelationIDs: []string{f.placed.ID}, TimeDimension: &CubeQueryTimeDimension{AttributeID: f.id("orderedAt"), DateRange: []string{"2026-10-01", "2026-10-31"}, Granularity: "month"}, Filters: []CubeQueryFilter{{AttributeID: f.id("status"), Operator: "equals", Values: []string{"completed"}}, {AttributeID: f.id("isDeleted"), Operator: "equals", Values: []string{"0"}}}, Order: []CubeQueryOrder{{MemberID: f.total.ID, Direction: "desc"}, {MemberID: f.id("customerID"), Direction: "asc"}}, Limit: 5}
}
func (f *monthlySalesFixture) assertQuery(t *testing.T, ctx context.Context, view *PublishedReadView, query CubeBusinessQuery, want []monthlySalesRow) {
	t.Helper()
	result, err := f.e.QueryCubePublishedView(ctx, publishedTestTenant, "reader", view, query, []string{f.domain.ID})
	require.NoError(t, err)
	require.Equal(t, []string{f.id("customerID"), f.id("customerName"), f.total.ID, f.count.ID, f.id("orderedAt")}, result.Columns)
	require.Len(t, result.Rows, len(want))
	for i, expected := range want {
		row := result.Rows[i]
		require.Len(t, row, 5, "only publication-stable output IDs may be returned")
		require.Equal(t, expected.id, row[f.id("customerID")])
		require.Equal(t, expected.name, row[f.id("customerName")])
		require.Equal(t, expected.month, row[f.id("orderedAt")])
		productionDecimal(t, row[f.total.ID], expected.total)
		productionDecimal(t, row[f.count.ID], expected.count)
	}
	require.Empty(t, result.SQL)
	require.Equal(t, "cube", result.Metadata.Executor)
	require.Equal(t, view.VersionID(), result.Metadata.ModelVersionID)
	require.Equal(t, view.state.Cube.ArtifactID, result.Metadata.ArtifactID)
	require.Equal(t, len(want), result.Metadata.ReturnedRows)
	require.False(t, result.Metadata.ObservedAt.IsZero())
	if len(want) >= query.Limit || query.Offset > 0 {
		require.Equal(t, "partial", result.Metadata.Coverage)
	} else {
		require.Equal(t, "unknown", result.Metadata.Coverage)
	}
	require.Equal(t, len(want) >= query.Limit, result.Metadata.Truncated, "limit reached is conservative truncation, not a proven total")
}

// Metadata/material/query planning only. Explicitly safe to select offline;
// this proves normal publication setup, not real Cube execution or SQL results.
func TestDisposableCubeBusinessMonthlySalesMaterial(t *testing.T) {
	f := newMonthlySalesFixture(t, disposablecube.GovernedSetup{Secret: cubeSecuritySecret(t), AdmissionKey: cubeSecuritySecret(t), NetworkHost: "owned-offline.invalid", Port: 3306, Database: "acceptance", Username: "synthetic-reader", Password: cubeSecuritySecret(t)})
	material, err := f.e.cubeMaterialFor(context.Background(), publishedTestTenant, "reader", f.view)
	require.NoError(t, err)
	require.Len(t, material.Models, 2)
	plan, err := buildCubeQuery(f.view, material, f.query(), map[string]bool{f.domain.ID: true})
	require.NoError(t, err)
	require.Len(t, plan.query.Measures, 2)
	require.Len(t, plan.query.Dimensions, 2)
	require.Len(t, plan.query.Filters, 2)
	require.Equal(t, "month", plan.query.TimeDimensions[0].Granularity)
	require.Equal(t, []string{"2026-10-01", "2026-10-31"}, plan.query.TimeDimensions[0].DateRange)
	require.Equal(t, 5, plan.query.Limit)
	require.False(t, plan.query.Ungrouped)
	require.Equal(t, "desc", plan.query.Order[0].Direction)
	require.Equal(t, "asc", plan.query.Order[1].Direction)
	require.Nil(t, f.e.cube.loader, "offline contract must never execute a source query")
}
