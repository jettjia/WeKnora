package ontology

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/cubemodel"
	"github.com/Tencent/WeKnora/internal/ontology/dbinspector"
	"github.com/Tencent/WeKnora/internal/semantic/cubeclient"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

type cubeQueryFakeLoader struct {
	load  func(context.Context, cubeclient.GovernedQuery) (*cubeclient.GovernedLoadResponse, error)
	calls int
}

func (f *cubeQueryFakeLoader) GovernedLoad(ctx context.Context, q cubeclient.GovernedQuery) (*cubeclient.GovernedLoadResponse, error) {
	f.calls++
	return f.load(ctx, q)
}

func cubeQueryFixture(t *testing.T) (*Engine, *Repository, *PublishedReadView, *cubeQueryFakeLoader) {
	t.Helper()
	e, r, st := publishedTestEngine(t)
	e.actionIdentityResolver = func(context.Context, uint64, string) (types.TenantRole, bool, error) {
		return types.TenantRoleViewer, false, nil
	}
	require.NoError(t, r.DB().Create(&Grant{ID: newID(), TenantID: publishedTestTenant, DomainID: "sales", SubjectType: SubjectUser, SubjectID: "reader", Role: GrantViewer}).Error)
	st.Attributes[0].Bind = "source.records.record_title"
	structure, err := json.Marshal([]SnapshotTable{{Schema: "public", Name: "records", Columns: []dbinspector.ColumnSchema{{Name: "record_title"}, {Name: "amount"}}}})
	require.NoError(t, err)
	conn := &Connection{ID: "cube-source", TenantID: publishedTestTenant, Name: "source", Kind: ConnKindDB, DBType: "postgres", Database: "business", Status: ConnOK, StructureSnapshot: structure}
	require.NoError(t, r.CreateConnection(context.Background(), conn))
	st.Attributes = append(st.Attributes, Attribute{ID: "amount", TenantID: publishedTestTenant, ObjectID: "order", Name: "金额", Type: AttrDecimal, Bind: "source.records.amount", SortOrder: 1})
	target, err := resolveDBReadTarget(conn, st.Attributes)
	require.NoError(t, err)
	st.Bindings = nil
	for _, a := range st.Attributes {
		st.Bindings = append(st.Bindings, PublishedBinding{AttributeID: a.ID, ConnectionID: conn.ID, ConnectionName: conn.Name, TargetHash: connectionTargetHash(conn), DBReadTarget: target})
	}
	definition := CubeObjectMappingDefinition{PrimaryKeyAttributeIDs: []string{"title"}, Metrics: []CubeMetricMapping{{MetricID: "total", Aggregation: "count"}}}
	mappings := []PublishedCubeObjectMapping{{ObjectID: "order", DomainID: "sales", Definition: normalizeCubeDefinition(definition)}}
	spec, err := cubeSourceFromSnapshot(st, publishedTestTenant, mappings, map[string]string{conn.ID: "postgres"})
	require.NoError(t, err)
	artifact, err := cubemodel.Build(spec)
	require.NoError(t, err)
	st.Cube = &CubePublication{Format: 1, ArtifactID: artifact.ID, Spec: artifact.Manifest.Source, Mappings: mappings}
	version := publishedTestVersion(t, r, st, "cube-v1")
	view, err := e.LoadPublishedReadView(context.Background(), publishedTestTenant, version.ID)
	require.NoError(t, err)
	raw, err := json.Marshal(CubePolicyDefinition{Format: 1, AttributeIDs: []string{"title", "amount"}, MetricIDs: []string{"total"}, AllowAll: true, Filters: []CubeRowFilter{}})
	require.NoError(t, err)
	require.NoError(t, r.DB().Create(&CubeReadPolicy{TenantID: publishedTestTenant, ObjectID: "order", UserID: "reader", Definition: raw}).Error)
	fake := &cubeQueryFakeLoader{load: func(_ context.Context, q cubeclient.GovernedQuery) (*cubeclient.GovernedLoadResponse, error) {
		row := map[string]any{"rogue.member": "never-return", "sql": "never-return"}
		for _, member := range q.Dimensions {
			row[member] = "value"
		}
		for _, member := range q.Measures {
			row[member] = json.Number("3")
		}
		return &cubeclient.GovernedLoadResponse{Data: []map[string]any{row}}, nil
	}}
	e.cube = &cubeRuntime{config: CubeConfig{Enabled: true, URL: "http://cube.invalid/cubejs-api/v1", Secret: "test-only", AdmissionKey: "test-only"}, loader: fake}
	return e, r, view, fake
}

func TestCubeQueryBusinessAndLegacy(t *testing.T) {
	e, _, view, fake := cubeQueryFixture(t)
	original := fake.load
	fake.load = func(ctx context.Context, q cubeclient.GovernedQuery) (*cubeclient.GovernedLoadResponse, error) {
		sec := cubeclient.SecurityContextFromContext(ctx)
		require.Equal(t, "reader", sec.Sub)
		require.Equal(t, publishedTestTenant, sec.TenantID)
		require.Equal(t, view.VersionID(), sec.ModelVersionID)
		require.Equal(t, view.state.Cube.ArtifactID, sec.ArtifactID)
		require.NotEmpty(t, sec.PolicyRevision)
		require.NotEmpty(t, sec.BindingRevision)
		require.NotEmpty(t, sec.EffectiveHash)
		require.True(t, q.Ungrouped)
		require.Equal(t, 100, q.Limit)
		require.Len(t, q.Order, 1)
		return original(ctx, q)
	}
	b := CubeBusinessQuery{Kind: "detail", ObjectID: "order", AttributeIDs: []string{"title", "amount"}, Limit: 999}
	result, err := e.QueryCubePublishedView(context.Background(), publishedTestTenant, "reader", view, b, nil)
	require.NoError(t, err)
	require.Equal(t, []string{"title", "amount"}, result.Columns)
	require.Equal(t, map[string]any{"title": "value", "amount": "value"}, result.Rows[0])
	require.Len(t, result.Fields, 2)
	require.Equal(t, QueryField{ID: "title", Name: "标题", Object: "订单", Kind: "attribute", Type: AttrString}, result.Fields[0])
	require.Equal(t, QueryField{ID: "amount", Name: "金额", Object: "订单", Kind: "attribute", Type: AttrDecimal}, result.Fields[1])
	require.Empty(t, result.SQL)
	require.Equal(t, "cube", result.Metadata.Executor)
	require.Equal(t, "unknown", result.Metadata.Coverage)
	require.Equal(t, 1, result.Metadata.ReturnedRows)
	require.False(t, result.Metadata.Truncated)
	fake.load = func(ctx context.Context, q cubeclient.GovernedQuery) (*cubeclient.GovernedLoadResponse, error) {
		require.Equal(t, 50, q.Limit)
		require.Len(t, q.Filters, 1)
		require.Equal(t, "equals", q.Filters[0].Operator)
		require.Equal(t, []string{"x';select secret"}, q.Filters[0].Values)
		return original(ctx, q)
	}
	for _, key := range []string{"title", "标题", "record_title"} {
		result, err = e.QueryPublishedView(context.Background(), publishedTestTenant, "reader", view, "purchase", map[string]string{key: "x';select secret"}, 999, nil)
		require.NoError(t, err)
		require.Equal(t, []string{"record_title", "amount"}, result.Columns)
		require.Equal(t, "value", result.Rows[0]["record_title"])
		require.NotContains(t, result.Rows[0], "title")
	}
}

func TestCubeQueryAggregateAndLimits(t *testing.T) {
	e, _, view, fake := cubeQueryFixture(t)
	original := fake.load
	fake.load = func(ctx context.Context, q cubeclient.GovernedQuery) (*cubeclient.GovernedLoadResponse, error) {
		require.False(t, q.Ungrouped)
		require.Len(t, q.Measures, 1)
		require.Len(t, q.Dimensions, 1)
		require.Len(t, q.Order, 1)
		return original(ctx, q)
	}
	b := CubeBusinessQuery{Kind: "aggregate", ObjectID: "order", MetricIDs: []string{"total"}, GroupByIDs: []string{"amount"}, Limit: 1, Offset: 10000}
	result, err := e.QueryCubePublishedView(context.Background(), publishedTestTenant, "reader", view, b, nil)
	require.NoError(t, err)
	require.Equal(t, json.Number("3"), result.Rows[0]["total"])
	fields := map[string]QueryField{}
	for _, field := range result.Fields {
		fields[field.ID] = field
	}
	require.Equal(t, QueryField{ID: "total", Name: "订单总量", Object: "订单", Kind: "metric", Aggregation: "count"}, fields["total"])
	require.Equal(t, "金额", fields["amount"].Name)
	require.True(t, result.Metadata.Truncated)
	require.Equal(t, "partial", result.Metadata.Coverage)
	b.Offset = 10001
	_, err = e.QueryCubePublishedView(context.Background(), publishedTestTenant, "reader", view, b, nil)
	require.Error(t, err)
	require.Equal(t, 1, fake.calls)
}

func TestCubeQueryRejectsBeforeLoad(t *testing.T) {
	for _, test := range []struct {
		name   string
		b      CubeBusinessQuery
		mutate func(*testing.T, *Engine, *Repository, *PublishedReadView)
	}{
		{name: "unknown-attribute", b: CubeBusinessQuery{Kind: "detail", ObjectID: "order", AttributeIDs: []string{"title", "arbitrary.sql"}}},
		{name: "name-not-ID", b: CubeBusinessQuery{Kind: "detail", ObjectID: "订单", AttributeIDs: []string{"title"}}},
		{name: "raw-operator", b: CubeBusinessQuery{Kind: "detail", ObjectID: "order", AttributeIDs: []string{"title"}, Filters: []CubeQueryFilter{{AttributeID: "title", Operator: "sql", Values: []string{"1=1"}}}}},
		{name: "unselected-order", b: CubeBusinessQuery{Kind: "detail", ObjectID: "order", AttributeIDs: []string{"title"}, Order: []CubeQueryOrder{{MemberID: "amount", Direction: "asc"}}}},
		{name: "masked-filter", b: CubeBusinessQuery{Kind: "detail", ObjectID: "order", AttributeIDs: []string{"title"}, Filters: []CubeQueryFilter{{AttributeID: "amount", Operator: "equals", Values: []string{"1"}}}}, mutate: cubeQueryMaskAmount},
		{name: "masked-group", b: CubeBusinessQuery{Kind: "aggregate", ObjectID: "order", MetricIDs: []string{"total"}, GroupByIDs: []string{"amount"}}, mutate: cubeQueryMaskAmount},
		{name: "masked-order", b: CubeBusinessQuery{Kind: "detail", ObjectID: "order", AttributeIDs: []string{"title", "amount"}, Order: []CubeQueryOrder{{MemberID: "amount", Direction: "asc"}}}, mutate: cubeQueryMaskAmount},
		{name: "masked-key", b: CubeBusinessQuery{Kind: "detail", ObjectID: "order", AttributeIDs: []string{"title", "amount"}}, mutate: func(t *testing.T, _ *Engine, r *Repository, _ *PublishedReadView) {
			require.NoError(t, r.DB().Create(&Attribute{ID: "title", TenantID: publishedTestTenant, ObjectID: "order", Mask: MaskMask}).Error)
		}},
		{name: "missing-policy", b: CubeBusinessQuery{Kind: "detail", ObjectID: "order", AttributeIDs: []string{"title"}}, mutate: func(t *testing.T, _ *Engine, r *Repository, _ *PublishedReadView) {
			require.NoError(t, r.DB().Where("user_id = ?", "reader").Delete(&CubeReadPolicy{}).Error)
		}},
		{name: "fake-relation", b: CubeBusinessQuery{Kind: "detail", ObjectID: "order", AttributeIDs: []string{"title"}, RelationIDs: []string{"placed"}}},
	} {
		t.Run(test.name, func(t *testing.T) {
			e, r, view, fake := cubeQueryFixture(t)
			if test.mutate != nil {
				test.mutate(t, e, r, view)
			}
			_, err := e.QueryCubePublishedView(context.Background(), publishedTestTenant, "reader", view, test.b, nil)
			require.Error(t, err)
			require.Zero(t, fake.calls)
		})
	}
}
func cubeQueryMaskAmount(t *testing.T, _ *Engine, r *Repository, _ *PublishedReadView) {
	t.Helper()
	require.NoError(t, r.DB().Create(&Attribute{ID: "amount", TenantID: publishedTestTenant, ObjectID: "order", Name: "金额", Type: AttrDecimal, Bind: "source.records.amount", Mask: MaskHash}).Error)
}

func TestCubeQueryRechecksLiveControls(t *testing.T) {
	for _, test := range []struct {
		name   string
		change func(*testing.T, *Repository)
	}{
		{"mask", func(t *testing.T, r *Repository) {
			require.NoError(t, r.DB().Create(&Attribute{ID: "title", TenantID: publishedTestTenant, ObjectID: "order", Mask: MaskMask}).Error)
		}},
		{"policy", func(t *testing.T, r *Repository) {
			require.NoError(t, r.DB().Where("user_id = ?", "reader").Delete(&CubeReadPolicy{}).Error)
		}},
		{"credential", func(t *testing.T, r *Repository) {
			require.NoError(t, r.DB().Model(&Connection{}).Where("id = ?", "cube-source").Update("password_enc", "rotated").Error)
		}},
		{"source-off", func(t *testing.T, r *Repository) {
			require.NoError(t, r.DB().Model(&Connection{}).Where("id = ?", "cube-source").Update("status", ConnOff).Error)
		}},
		{"domain", func(t *testing.T, r *Repository) {
			require.NoError(t, r.DB().Where("id = ?", "sales").Delete(&Domain{}).Error)
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			e, r, view, fake := cubeQueryFixture(t)
			original := fake.load
			fake.load = func(ctx context.Context, q cubeclient.GovernedQuery) (*cubeclient.GovernedLoadResponse, error) {
				test.change(t, r)
				return original(ctx, q)
			}
			result, err := e.QueryCubePublishedView(context.Background(), publishedTestTenant, "reader", view, CubeBusinessQuery{Kind: "detail", ObjectID: "order", AttributeIDs: []string{"title"}}, nil)
			require.Error(t, err)
			require.Nil(t, result)
			require.Equal(t, 1, fake.calls)
		})
	}
}

func TestCubeQueryCancellationAndUpstreamErrors(t *testing.T) {
	e, _, view, fake := cubeQueryFixture(t)
	b := CubeBusinessQuery{Kind: "detail", ObjectID: "order", AttributeIDs: []string{"title"}}
	fake.load = func(context.Context, cubeclient.GovernedQuery) (*cubeclient.GovernedLoadResponse, error) {
		return nil, errors.New("password=secret SELECT physical_table")
	}
	result, err := e.QueryCubePublishedView(context.Background(), publishedTestTenant, "reader", view, b, nil)
	require.Error(t, err)
	require.Nil(t, result)
	require.NotContains(t, err.Error(), "secret")
	require.NotContains(t, err.Error(), "physical")
	ctx, cancel := context.WithCancel(context.Background())
	fake.load = func(context.Context, cubeclient.GovernedQuery) (*cubeclient.GovernedLoadResponse, error) {
		cancel()
		return &cubeclient.GovernedLoadResponse{Data: []map[string]any{}}, nil
	}
	result, err = e.QueryCubePublishedView(ctx, publishedTestTenant, "reader", view, b, nil)
	require.ErrorIs(t, err, context.Canceled)
	require.Nil(t, result)
	fake.load = func(context.Context, cubeclient.GovernedQuery) (*cubeclient.GovernedLoadResponse, error) {
		return &cubeclient.GovernedLoadResponse{Data: []map[string]any{{"unexpected": strings.Repeat("x", 2<<20)}}}, nil
	}
	_, err = e.QueryCubePublishedView(context.Background(), publishedTestTenant, "reader", view, b, nil)
	require.Error(t, err)
}

func TestCubeQueryCapabilitySelectionAndAliasAmbiguity(t *testing.T) {
	e, _, view, fake := cubeQueryFixture(t)
	// A publication can contain both mapped and unmapped objects. The legacy
	// target must not acquire Cube just because another object opted in.
	require.True(t, cubeMappedObject(view, "order"))
	require.False(t, cubeMappedObject(view, "customer"))
	_, err := e.QueryPublishedView(context.Background(), publishedTestTenant, "reader", view, "customer", nil, 1, nil)
	require.Error(t, err)
	require.Zero(t, fake.calls)
	// The physical column is also an attribute ID/name alias of another member.
	// Reject rather than silently choosing ID precedence for a legacy filter.
	attrs := append([]Attribute{}, view.attributes["order"]...)
	attrs[1].Name = "record_title"
	view.attributes["order"] = attrs
	_, err = e.QueryPublishedView(context.Background(), publishedTestTenant, "reader", view, "order", map[string]string{"record_title": "value"}, 1, nil)
	require.Error(t, err)
	require.Zero(t, fake.calls)
	// A mapped target must not fall back to direct SQL when Cube is unavailable.
	e.cube = nil
	_, err = e.QueryPublishedView(context.Background(), publishedTestTenant, "reader", view, "order", nil, 1, nil)
	require.Error(t, err)
	require.Zero(t, fake.calls)
}

// Keep this compile-time assertion close to the fake: the adapter must use only
// the governed load API, never the client's SQL or unrestricted load methods.
var _ cubeLoader = (*cubeQueryFakeLoader)(nil)

// A model that picks IDs from kg_search routinely omits the primary key. The
// plan adds the root grain instead of rejecting the query, so paging stays
// correct; an explicitly selected key keeps the caller's column order.
func TestCubeQueryDetailAddsMissingPrimaryKey(t *testing.T) {
	e, _, view, fake := cubeQueryFixture(t)
	var sawDimensions []string
	original := fake.load
	fake.load = func(ctx context.Context, q cubeclient.GovernedQuery) (*cubeclient.GovernedLoadResponse, error) {
		sawDimensions = append([]string{}, q.Dimensions...)
		return original(ctx, q)
	}
	result, err := e.QueryCubePublishedView(context.Background(), publishedTestTenant, "reader", view,
		CubeBusinessQuery{Kind: "detail", ObjectID: "order", AttributeIDs: []string{"amount"}}, nil)
	require.NoError(t, err)
	require.Equal(t, []string{"amount", "title"}, result.Columns,
		"the grain is appended after the caller's own selection")
	require.Len(t, sawDimensions, 2, "Cube must receive both the value column and the key")

	// Already selected: order is preserved and the key is not duplicated.
	result, err = e.QueryCubePublishedView(context.Background(), publishedTestTenant, "reader", view,
		CubeBusinessQuery{Kind: "detail", ObjectID: "order", AttributeIDs: []string{"title", "amount"}}, nil)
	require.NoError(t, err)
	require.Equal(t, []string{"title", "amount"}, result.Columns)
}

// The convenience must not widen authority: a primary key the reader may not
// see still fails the whole plan rather than being quietly added.
func TestCubeQueryDetailPrimaryKeyStillHonoursPolicy(t *testing.T) {
	e, r, view, fake := cubeQueryFixture(t)
	// Grant amount only; the key is outside the policy.
	raw, err := json.Marshal(CubePolicyDefinition{Format: 1, AttributeIDs: []string{"amount"}, MetricIDs: []string{"total"}, AllowAll: true, Filters: []CubeRowFilter{}})
	require.NoError(t, err)
	require.NoError(t, r.DB().Model(&CubeReadPolicy{}).Where("object_id = ? AND user_id = ?", "order", "reader").Update("definition", raw).Error)
	_, err = e.QueryCubePublishedView(context.Background(), publishedTestTenant, "reader", view,
		CubeBusinessQuery{Kind: "detail", ObjectID: "order", AttributeIDs: []string{"amount"}}, nil)
	require.Error(t, err)
	require.Zero(t, fake.calls, "an unauthorized key must be rejected before any load")
}

// Aggregates are unaffected: grouping never gains an implicit key column.
func TestCubeQueryAggregateDoesNotAddPrimaryKey(t *testing.T) {
	e, _, view, fake := cubeQueryFixture(t)
	var dimensions []string
	original := fake.load
	fake.load = func(ctx context.Context, q cubeclient.GovernedQuery) (*cubeclient.GovernedLoadResponse, error) {
		dimensions = append([]string{}, q.Dimensions...)
		return original(ctx, q)
	}
	_, err := e.QueryCubePublishedView(context.Background(), publishedTestTenant, "reader", view,
		CubeBusinessQuery{Kind: "aggregate", ObjectID: "order", MetricIDs: []string{"total"}, GroupByIDs: []string{"amount"}}, nil)
	require.NoError(t, err)
	require.Len(t, dimensions, 1, "only the requested group-by column")
}
