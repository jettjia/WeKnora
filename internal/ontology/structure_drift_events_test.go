package ontology

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/ontology/dbinspector"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestStructureDriftEventLifecycleIsIdempotentAndTenantScoped(t *testing.T) {
	e, r := newTestEngine(t)
	ctx := context.Background()
	baseline, err := json.Marshal([]SnapshotTable{{Schema: "app", Name: "orders", Columns: []dbinspector.ColumnSchema{{Name: "amount", DataType: "decimal"}}}})
	require.NoError(t, err)
	changed := []SnapshotTable{{Schema: "app", Name: "orders", Columns: []dbinspector.ColumnSchema{{Name: "amount", DataType: "text"}}}}
	diff := &StructureDiff{NeedsFix: true, AffectedBindings: []StructureAffectedBinding{{
		AttributeID: "amount", ObjectID: "orders", SourcePath: "source.orders.amount", ExpectedType: "decimal", Reason: "column_type_changed",
	}}}
	baselineHash := structureSnapshotDigest(baseline)
	write := func(observed []SnapshotTable, d *StructureDiff) {
		t.Helper()
		err := r.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			return e.syncStructureDriftEvents(ctx, tx, 7, "source-id", baselineHash, observed, d, "tester")
		})
		require.NoError(t, err)
	}
	write(changed, diff)
	first, err := e.ListStructureDriftEvents(ctx, 7, "source-id", 20)
	require.NoError(t, err)
	require.Len(t, first, 1)
	require.Equal(t, structureDriftActive, first[0].Status)
	require.Equal(t, "decimal", first[0].ExpectedType)
	firstSeen := first[0].FirstSeenAt

	write(changed, diff)
	second, err := e.ListStructureDriftEvents(ctx, 7, "source-id", 20)
	require.NoError(t, err)
	require.Len(t, second, 1, "repeated sweeps update the same event")
	require.Equal(t, firstSeen, second[0].FirstSeenAt)

	// A failed inspection is only history; it cannot clear the active latch.
	require.NoError(t, e.recordStructureCheckFailure(ctx, 7, "source-id", "system"))
	stillActive, err := e.ListStructureDriftEvents(ctx, 7, "source-id", 20)
	require.NoError(t, err)
	require.Equal(t, structureDriftActive, stillActive[0].Status)

	// The original declared type returns, so a successful observation resolves it.
	var restored []SnapshotTable
	require.NoError(t, json.Unmarshal(baseline, &restored))
	write(restored, &StructureDiff{})
	resolved, err := e.ListStructureDriftEvents(ctx, 7, "source-id", 20)
	require.NoError(t, err)
	require.Len(t, resolved, 1)
	require.Equal(t, structureDriftResolved, resolved[0].Status)
	require.Equal(t, structureDriftRestored, resolved[0].Resolution)

	otherTenant, err := e.ListStructureDriftEvents(ctx, 8, "source-id", 20)
	require.NoError(t, err)
	require.Empty(t, otherTenant)
}

func TestRepublishResolvesOnlyBindingsNoLongerUsingDriftedPath(t *testing.T) {
	e, r := newTestEngine(t)
	ctx := context.Background()
	event := StructureDriftEvent{
		ID: "drift-one", TenantID: 7, Fingerprint: "fingerprint-one", ConnectionID: "conn-one",
		AttributeID: "attr-one", ObjectID: "object-one", SourcePath: "source.orders.amount",
		ExpectedType: "decimal", DriftType: "column_type_changed", BaselineHash: "baseline",
		Status: structureDriftActive, FirstSeenAt: time.Now().UTC(), LastSeenAt: time.Now().UTC(),
	}
	require.NoError(t, r.DB().Create(&event).Error)
	state := &elementState{
		Attributes: []Attribute{{ID: "attr-one", ObjectID: "object-one", Bind: "source.orders.net_amount"}},
		Bindings:   []PublishedBinding{{AttributeID: "attr-one", ConnectionID: "conn-one"}},
	}
	require.NoError(t, e.resolveRepublishedStructureDrifts(ctx, 7, state, "publisher"))
	var got StructureDriftEvent
	require.NoError(t, r.DB().Where("id = ?", event.ID).First(&got).Error)
	require.Equal(t, structureDriftResolved, got.Status)
	require.Equal(t, structureDriftRepublished, got.Resolution)
	require.Equal(t, "publisher", got.ResolvedBy)
}

func TestPublishedQueryStopsBeforeCubeLoadWhenBindingHasActiveDrift(t *testing.T) {
	e, r, view, loader := cubeQueryFixture(t)
	event := StructureDriftEvent{
		ID: "drift-active", TenantID: publishedTestTenant, Fingerprint: "fingerprint-active",
		ConnectionID: "cube-source", AttributeID: "title", ObjectID: "order",
		SourcePath: "source.records.record_title", DriftType: "column_removed",
		Status: structureDriftActive, FirstSeenAt: time.Now().UTC(), LastSeenAt: time.Now().UTC(),
	}
	require.NoError(t, r.DB().Create(&event).Error)

	_, err := e.QueryCubePublishedView(context.Background(), publishedTestTenant, "reader", view,
		CubeBusinessQuery{Kind: "aggregate", ObjectID: "order", MetricIDs: []string{"total"}}, nil)
	problem, ok := ProblemOf(err)
	require.True(t, ok)
	require.Equal(t, "source_schema_drift", problem.Code)
	require.True(t, problem.Terminal)
	require.Zero(t, loader.calls, "a drifted object must be blocked before the upstream query")

	// The active incident is attribute-scoped: unrelated objects in the same
	// tenant/domain remain available.
	require.NoError(t, e.guardPublishedStructureDrift(context.Background(), publishedTestTenant, view, []string{"unrelated-object"}))
}

func TestDirectPublishedReadStopsBeforeOpeningSourceWhenBindingHasActiveDrift(t *testing.T) {
	e, r, state := publishedTestEngine(t)
	ctx := context.Background()
	structure, err := json.Marshal([]SnapshotTable{{Schema: "app", Name: "records", Columns: []dbinspector.ColumnSchema{{Name: "title", DataType: "text"}}}})
	require.NoError(t, err)
	conn := &Connection{ID: "direct-source", TenantID: publishedTestTenant, Name: "source", Kind: ConnKindDB, DBType: "postgres", Database: "app", Status: ConnOK, StructureSnapshot: structure}
	require.NoError(t, r.CreateConnection(ctx, conn))
	target, err := resolveDBReadTarget(conn, state.Attributes)
	require.NoError(t, err)
	state.Bindings = []PublishedBinding{{AttributeID: "title", ConnectionID: conn.ID, ConnectionName: conn.Name,
		TargetHash: connectionTargetHash(conn), DBReadTarget: target}}
	version := publishedTestVersion(t, r, state, "drift-v1")
	view, err := e.LoadPublishedReadView(ctx, publishedTestTenant, version.ID)
	require.NoError(t, err)
	require.NoError(t, r.DB().Create(&Grant{ID: newID(), TenantID: publishedTestTenant, DomainID: "sales", SubjectType: SubjectUser, SubjectID: "reader", Role: GrantViewer}).Error)
	require.NoError(t, r.DB().Create(&StructureDriftEvent{
		ID: "direct-drift", TenantID: publishedTestTenant, Fingerprint: "direct-fingerprint",
		ConnectionID: conn.ID, AttributeID: "title", ObjectID: "order", SourcePath: "source.records.title",
		DriftType: "column_removed", Status: structureDriftActive, FirstSeenAt: time.Now().UTC(), LastSeenAt: time.Now().UTC(),
	}).Error)
	opened := 0
	e.dbReadOpen = func(context.Context, *Connection) (*gorm.DB, func(), error) {
		opened++
		return nil, func() {}, nil
	}
	_, err = e.QueryPublishedView(ctx, publishedTestTenant, "reader", view, "订单", nil, 10, []string{"sales"})
	problem, ok := ProblemOf(err)
	require.True(t, ok)
	require.Equal(t, "source_schema_drift", problem.Code)
	require.Zero(t, opened, "the direct source reader must not open for a drifted object")
}
