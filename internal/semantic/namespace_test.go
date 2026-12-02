package semantic

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	cubeclient "github.com/Tencent/WeKnora/internal/semantic/cubeclient"
)

func TestCubeNameHelpers(t *testing.T) {
	assert.Equal(t, "t7_orders", CubeName(7, "orders"))
	assert.True(t, ReservedCubeName("t7_orders"))
	assert.False(t, ReservedCubeName("orders"))

	tenant, slug, ok := SplitCubeName("t7_orders")
	assert.True(t, ok)
	assert.Equal(t, uint64(7), tenant)
	assert.Equal(t, "orders", slug)

	_, _, ok = SplitCubeName("orders")
	assert.False(t, ok)
}

func TestNamespaceModelDocRewritesIdentityJoinAndSQLRefs(t *testing.T) {
	doc, err := ParseModelYAML(`cubes:
  - name: orders
    sql: SELECT o.* FROM public.orders o
    measures:
      - name: customer_name
        sql: '{customers}.name'
    joins:
      - name: customers
        sql: '{CUBE}.customer_id = {customers}.id'
        relationship: many_to_one
`)
	require.NoError(t, err)
	require.NoError(t, NamespaceModelDoc(doc, 7))
	require.Len(t, doc.Cubes, 1)
	assert.Equal(t, "t7_orders", doc.Cubes[0].Name)
	require.Len(t, doc.Cubes[0].Joins, 1)
	assert.Equal(t, "t7_customers", doc.Cubes[0].Joins[0].Name)
	assert.Contains(t, doc.Cubes[0].Joins[0].SQL, "t7_customers")
	require.Len(t, doc.Cubes[0].Measures, 1)
	assert.Contains(t, doc.Cubes[0].Measures[0].SQL, "{t7_customers}.name")
}

func TestUnnamespaceModelDocReturnsTenantLocalForm(t *testing.T) {
	doc, err := ParseModelYAML(`cubes:
  - name: t7_orders
    measures:
      - name: customer_name
        sql: '{t7_customers}.name'
    joins:
      - name: t7_customers
        sql: '{CUBE}.customer_id = {t7_customers}.id'
`)
	require.NoError(t, err)
	require.NoError(t, UnnamespaceModelDoc(doc, 7))
	assert.Equal(t, "orders", doc.Cubes[0].Name)
	assert.Equal(t, "customers", doc.Cubes[0].Joins[0].Name)
	assert.Contains(t, doc.Cubes[0].Measures[0].SQL, "{customers}.name")
}

func TestMapMetaForTenant(t *testing.T) {
	meta := &cubeclient.MetaResponse{Cubes: []cubeclient.MetaCube{{
		Name:     "t7_orders",
		Measures: []cubeclient.MetaMember{{Name: "t7_orders.count"}},
	}}}
	other := cubeclient.MetaCube{Name: "t8_orders"} // shared from another workspace
	meta.Cubes = append(meta.Cubes, other)
	MapMetaForTenant(meta, 7)
	assert.Equal(t, "orders", meta.Cubes[0].Name)
	assert.Equal(t, "orders.count", meta.Cubes[0].Measures[0].Name)
	assert.Equal(t, "t8_orders", meta.Cubes[1].Name)
}

func TestTranslatePreviewQuery(t *testing.T) {
	q := &PreviewQuery{
		Measures:   []string{"orders.count"},
		Dimensions: []string{"orders.status"},
		Filters: []QueryFilter{{
			Member: "orders.status", Operator: "equals", Values: []string{"paid"},
			Or: []QueryFilter{{Member: "orders.channel", Operator: "equals", Values: []string{"web"}}},
		}},
		TimeDimensions: []TimeDimension{{Dimension: "orders.created_at", Granularity: "month"}},
		Order:          map[string]string{"orders.created_at": "desc"},
	}
	mapping := map[string]string{"orders": "t7_orders"}
	out := TranslatePreviewQuery(q, mapping)
	assert.Equal(t, []string{"t7_orders.count"}, out.Measures)
	assert.Equal(t, []string{"t7_orders.status"}, out.Dimensions)
	assert.Equal(t, "t7_orders.status", out.Filters[0].Member)
	assert.Equal(t, "t7_orders.channel", out.Filters[0].Or[0].Member)
	assert.Equal(t, "t7_orders.created_at", out.TimeDimensions[0].Dimension)
	assert.Equal(t, "desc", out.Order["t7_orders.created_at"])
}

func TestReservedCubePrefixIsRejected(t *testing.T) {
	e := newOfflineTestEngine(t)
	_, err := e.CreateModel(context.Background(), "u1", 7, &SaveModelInput{
		DraftYAML: `cubes:
  - name: t7_orders
    title: Orders
    sql: SELECT 1
    data_source: sales_db
`,
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "不可用")
}

func TestSameSlugAcrossTenantsPublishesDistinctCubeNames(t *testing.T) {
	e, f := newTestEngine(t)
	ctx := context.Background()
	m7 := seedConnectionAndModel(t, e, 7, testDraftYAML, nil, "")
	m8 := seedConnectionAndModel(t, e, 8, testDraftYAML, nil, "")
	f.setMeasures(CubeName(7, "orders"), 1)
	f.setMeasures(CubeName(8, "orders"), 1)

	_, err := e.Publish(ctx, "u1", 7, m7.ID, "")
	require.NoError(t, err)
	_, err = e.Publish(ctx, "u1", 8, m8.ID, "")
	require.NoError(t, err)

	for _, tc := range []struct {
		tenant uint64
	}{{7}, {8}} {
		b, err := os.ReadFile(filepath.Join(e.deployer.autoDir(), CubeName(tc.tenant, "orders")+".yaml"))
		require.NoError(t, err)
		doc, err := ParseModelYAML(string(b))
		require.NoError(t, err)
		assert.Equal(t, CubeName(tc.tenant, "orders"), doc.Cubes[0].Name)
	}
}

func TestSameSlugAcrossTenantsReconcilesExistingFilesWithoutConflict(t *testing.T) {
	e, _ := newTestEngine(t)
	ctx := context.Background()
	require.NoError(t, e.repo.db.Create(&SemanticModel{
		TenantID: 7, Name: "orders", Status: ModelStatusPublished,
		PublishedYAML: "cubes:\n  - name: orders\n",
	}).Error)
	require.NoError(t, e.repo.db.Create(&SemanticModel{
		TenantID: 8, Name: "orders", Status: ModelStatusPublished,
		PublishedYAML: "cubes:\n  - name: orders\n",
	}).Error)

	require.NoError(t, e.ReconcileDeployedFiles(ctx))

	for _, tc := range []struct {
		tenant uint64
	}{{7}, {8}} {
		b, err := os.ReadFile(filepath.Join(e.deployer.autoDir(), CubeName(tc.tenant, "orders")+".yaml"))
		require.NoError(t, err)
		doc, err := ParseModelYAML(string(b))
		require.NoError(t, err)
		assert.Equal(t, CubeName(tc.tenant, "orders"), doc.Cubes[0].Name)
	}
}
