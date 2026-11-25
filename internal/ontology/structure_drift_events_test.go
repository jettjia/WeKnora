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

// 回归:中间巡检把漂移后的快照(类型 T_bad)采纳为新基线后,源恢复到原声明
// 类型 T_good 时,不得新建以 T_bad 为期望类型的 active 事件把查询继续锁死。
// 2026-11-25 端到端实测发现:旧逻辑在恢复刷新时新建 expectedType=T_bad 的
// active 事件,导致源已恢复但门禁仍拦。
func TestRestoreAfterAdoptedDriftedBaselineResolvesAndDoesNotRelatch(t *testing.T) {
	e, r := newTestEngine(t)
	ctx := context.Background()
	// 基线(模型声明): decimal
	good := []SnapshotTable{{Schema: "app", Name: "orders", Columns: []dbinspector.ColumnSchema{
		{Name: "amount", DataType: "decimal"}}}}
	// 漂移后: text
	bad := []SnapshotTable{{Schema: "app", Name: "orders", Columns: []dbinspector.ColumnSchema{
		{Name: "amount", DataType: "text"}}}}
	affected := &StructureDiff{NeedsFix: true, AffectedBindings: []StructureAffectedBinding{{
		AttributeID: "amount", ObjectID: "orders", SourcePath: "src.orders.amount",
		ExpectedType: "decimal", Reason: "column_type_changed",
	}}}
	goodJSON, _ := json.Marshal(good)
	goodHash := structureSnapshotDigest(goodJSON)
	badJSON, _ := json.Marshal(bad)
	badHash := structureSnapshotDigest(badJSON)

	write := func(baseline []SnapshotTable, baselineHash string, observed []SnapshotTable, d *StructureDiff) {
		t.Helper()
		err := r.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			return e.syncStructureDriftEvents(ctx, tx, 7, "src-id", baselineHash, observed, d, "tester")
		})
		require.NoError(t, err)
	}

	// 1) 漂移检测: baseline=decimal, observed=text → active(expected=decimal)
	write(good, goodHash, bad, affected)
	first, err := e.ListStructureDriftEvents(ctx, 7, "src-id", 20)
	require.NoError(t, err)
	require.Len(t, first, 1)
	require.Equal(t, structureDriftActive, first[0].Status)

	// 2) 中间巡检采纳漂移快照(adopt): baseline=text, observed=text → 无 diff,
	//    但模拟实现中事件保持 active(基线哈希更新不影响既有事件)
	write(bad, badHash, bad, &StructureDiff{})

	// 3) 源恢复: baseline=text(漂移基线), observed=decimal → 不得新建 active,
	//    且旧 active 事件应被解除
	write(bad, badHash, good, &StructureDiff{})

	events, err := e.ListStructureDriftEvents(ctx, 7, "src-id", 20)
	require.NoError(t, err)
	for _, ev := range events {
		require.Equal(t, structureDriftResolved, ev.Status,
			"恢复后不得残留 active 事件: %s expected=%s", ev.ID, ev.ExpectedType)
	}
}

// 回归(2026-11-25 第二测试方端到端二次重放发现):decimal→text→decimal
// 完整循环后,proven 集合已含 {decimal,text};此时源再次 decimal→text,
// 旧逻辑以"observed∈proven"跳过建事件——漂移检测对该属性永久失明。
// 修复后:路径无 active 事件且源确为漂移类型时必须重建 active 事件。
func TestReDriftAfterFullCycleStillDetected(t *testing.T) {
	e, r := newTestEngine(t)
	ctx := context.Background()
	good := []SnapshotTable{{Schema: "app", Name: "orders", Columns: []dbinspector.ColumnSchema{
		{Name: "amount", DataType: "decimal"}}}}
	bad := []SnapshotTable{{Schema: "app", Name: "orders", Columns: []dbinspector.ColumnSchema{
		{Name: "amount", DataType: "text"}}}}
	driftToText := &StructureDiff{NeedsFix: true, AffectedBindings: []StructureAffectedBinding{{
		AttributeID: "amount", ObjectID: "orders", SourcePath: "src.orders.amount",
		ExpectedType: "decimal", Reason: "column_type_changed",
	}}}
	goodJSON, _ := json.Marshal(good)
	goodHash := structureSnapshotDigest(goodJSON)
	badJSON, _ := json.Marshal(bad)
	badHash := structureSnapshotDigest(badJSON)

	write := func(baselineHash string, observed []SnapshotTable, d *StructureDiff) {
		t.Helper()
		require.NoError(t, r.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			return e.syncStructureDriftEvents(ctx, tx, 7, "src-id", baselineHash, observed, d, "tester")
		}))
	}

	// 1) 漂移: decimal→text → active(expected=decimal)
	write(goodHash, bad, driftToText)
	// 2) 恢复: baseline=text(已采纳), observed=decimal → 旧事件解除,无新事件
	write(badHash, good, &StructureDiff{})
	events, err := e.ListStructureDriftEvents(ctx, 7, "src-id", 20)
	require.NoError(t, err)
	for _, ev := range events {
		require.Equal(t, structureDriftResolved, ev.Status, "恢复后不得残留 active")
	}

	// 3) 再次漂移: decimal→text(两种类型都已在 proven 里) → 必须重建 active
	write(goodHash, bad, driftToText)
	events, err = e.ListStructureDriftEvents(ctx, 7, "src-id", 20)
	require.NoError(t, err)
	hasActive := false
	for _, ev := range events {
		if ev.Status == structureDriftActive && ev.SourcePath == "src.orders.amount" {
			hasActive = true
			require.Equal(t, "decimal", ev.ExpectedType, "再漂移事件的期望类型应为当前声明类型")
		}
	}
	require.True(t, hasActive, "完整漂移循环后再次漂移必须重建 active 事件,不得被 proven 豁免吞掉")
}
