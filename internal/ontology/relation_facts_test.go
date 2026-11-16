package ontology

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/Tencent/WeKnora/internal/ontology/dbinspector"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

func TestQueryRelationFactsSingleHop(t *testing.T) {
	e, r, st := publishedTestEngine(t)
	ctx := context.Background()
	st.Attributes = []Attribute{
		{ID: "order_id", TenantID: publishedTestTenant, ObjectID: "order", Name: "订单号", Type: AttrString, Bind: "source.orders.order_id"},
		{ID: "order_customer", TenantID: publishedTestTenant, ObjectID: "order", Name: "客户ID", Type: AttrString, Bind: "source.orders.customer_id"},
		{ID: "customer_id", TenantID: publishedTestTenant, ObjectID: "customer", Name: "客户ID", Type: AttrString, Bind: "source.customers.customer_id"},
		{ID: "customer_name", TenantID: publishedTestTenant, ObjectID: "customer", Name: "客户名称", Type: AttrString, Bind: "source.customers.name", Note: "客户主数据"},
	}
	st.Relations = []Relation{{
		ID: "placed", TenantID: publishedTestTenant, DomainID: "sales", Name: "下单客户",
		FromObjectID: "order", ToObjectID: "customer", Cardinality: "1:N", ViaType: "fk",
		ViaNote: "source.orders.order_id → source.customers.customer_id", Status: ObjectPublished,
	}}
	structure, err := json.Marshal([]SnapshotTable{
		{Schema: "other", Name: "orders", Columns: []dbinspector.ColumnSchema{{Name: "order_id"}, {Name: "customer_id"}}},
		{Schema: "other", Name: "customers", Columns: []dbinspector.ColumnSchema{{Name: "customer_id"}, {Name: "name"}}},
	})
	require.NoError(t, err)
	conn := &Connection{ID: "relation-source", TenantID: publishedTestTenant, Name: "source", Kind: ConnKindDB, DBType: "postgres", Database: "other", Status: ConnOK, StructureSnapshot: structure}
	require.NoError(t, r.CreateConnection(ctx, conn))
	orders := []Attribute{st.Attributes[0], st.Attributes[1]}
	customers := []Attribute{st.Attributes[2], st.Attributes[3]}
	orderTarget, err := resolveDBReadTarget(conn, orders)
	require.NoError(t, err)
	customerTarget, err := resolveDBReadTarget(conn, customers)
	require.NoError(t, err)
	st.Bindings = []PublishedBinding{
		{AttributeID: "order_id", ConnectionID: conn.ID, ConnectionName: conn.Name, TargetHash: connectionTargetHash(conn), DBReadTarget: orderTarget},
		{AttributeID: "order_customer", ConnectionID: conn.ID, ConnectionName: conn.Name, TargetHash: connectionTargetHash(conn), DBReadTarget: orderTarget},
		{AttributeID: "customer_id", ConnectionID: conn.ID, ConnectionName: conn.Name, TargetHash: connectionTargetHash(conn), DBReadTarget: customerTarget},
		{AttributeID: "customer_name", ConnectionID: conn.ID, ConnectionName: conn.Name, TargetHash: connectionTargetHash(conn), DBReadTarget: customerTarget},
	}
	v := publishedTestVersion(t, r, st, "relation-v1")
	view, err := e.LoadPublishedReadView(ctx, publishedTestTenant, v.ID)
	require.NoError(t, err)
	require.NoError(t, r.DB().Create(&Grant{ID: newID(), TenantID: publishedTestTenant, DomainID: "sales", SubjectType: SubjectUser, SubjectID: "reader", Role: GrantViewer}).Error)

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: gormlogger.Discard})
	require.NoError(t, err)
	pool, err := db.DB()
	require.NoError(t, err)
	pool.SetMaxOpenConns(1)
	require.NoError(t, db.Exec(`ATTACH DATABASE ':memory:' AS other`).Error)
	require.NoError(t, db.Exec(`CREATE TABLE other.orders (order_id TEXT, customer_id TEXT)`).Error)
	require.NoError(t, db.Exec(`INSERT INTO other.orders VALUES ('O-1','C-1')`).Error)
	require.NoError(t, db.Exec(`CREATE TABLE other.customers (customer_id TEXT, name TEXT)`).Error)
	require.NoError(t, db.Exec(`INSERT INTO other.customers VALUES ('O-1','Acme')`).Error)
	e.dbReadOpen = func(context.Context, *Connection) (*gorm.DB, func(), error) {
		return db, func() {}, nil
	}

	result, err := e.QueryRelationFacts(ctx, publishedTestTenant, "reader", view, RelationFactQuery{
		RelationID: "placed", Filters: map[string]string{"订单号": "O-1"}, Limit: 10,
	}, []string{"sales"})
	require.NoError(t, err)
	require.Len(t, result.Rows, 1)
	require.Equal(t, "Acme", result.Rows[0]["name"])
	require.Contains(t, result.Fields, QueryField{ID: "customer_name", Name: "客户名称", Object: "客户", Kind: "attribute", Type: AttrString, Note: "客户主数据"})
	require.Empty(t, result.SQL, "relation reads do not echo source SQL")

	_, err = e.QueryRelationFacts(ctx, publishedTestTenant, "reader", view, RelationFactQuery{
		RelationID: "placed", Filters: map[string]string{"订单号": "missing"},
	}, []string{"sales"})
	require.ErrorContains(t, err, "没有匹配行")
}
