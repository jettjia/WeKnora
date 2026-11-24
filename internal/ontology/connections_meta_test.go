package ontology

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/ontology/dbinspector"
	"github.com/Tencent/WeKnora/internal/types"
)

func TestSnapshotMetadataRoundTripDiffAndFilter(t *testing.T) {
	legacy := []SnapshotTable{{
		Schema: "demo", Name: "orders",
		Columns: []dbinspector.ColumnSchema{{Name: "id", DataType: "bigint", PrimaryKey: true}},
	}}
	legacyRaw, err := json.Marshal(legacy)
	require.NoError(t, err)
	conn := &Connection{StructureSnapshot: types.JSON(legacyRaw)}

	enriched := []SnapshotTable{{
		Schema: "demo", Name: "orders", Comment: "订单主表",
		Columns: []dbinspector.ColumnSchema{
			{Name: "id", DataType: "bigint", ColumnType: "bigint", Comment: "主键", PrimaryKey: true},
			{Name: "customer_id", DataType: "bigint", ColumnType: "bigint", Comment: "客户"},
		},
		ForeignKeys: []dbinspector.ForeignKeySchema{{
			Name: "fk_orders_customer", Schema: "demo", Table: "orders",
			Columns: []string{"customer_id"}, RefSchema: "demo", RefTable: "customers", RefColumns: []string{"id"},
		}},
	}}

	// Comments and FKs are descriptive metadata: they must not force a
	// "needs fix" decision on refresh.
	diff := diffStructure(conn, enriched)
	require.False(t, diff.NeedsFix)
	require.Empty(t, diff.Changed)
	require.Equal(t, 1, diff.Total)

	raw, err := json.Marshal(enriched)
	require.NoError(t, err)
	var back []SnapshotTable
	require.NoError(t, json.Unmarshal(raw, &back))
	require.Equal(t, "订单主表", back[0].Comment)
	require.Equal(t, "主键", back[0].Columns[0].Comment)
	require.Equal(t, "bigint", back[0].Columns[0].ColumnType)
	require.Len(t, back[0].ForeignKeys, 1)
	require.Equal(t, []string{"customer_id"}, back[0].ForeignKeys[0].Columns)

	// SetConnectionTables / filterSelectedTables unmarshal and re-marshal the
	// snapshot; every new field must survive that round trip.
	filtered := filterSelectedTables(&Connection{StructureSnapshot: types.JSON(raw)}, enriched)
	require.Len(t, filtered, 1)
	require.Equal(t, "订单主表", filtered[0].Comment)
	require.Len(t, filtered[0].ForeignKeys, 1)
}

func TestDiffStructureReportsColumnAddsAndRemovals(t *testing.T) {
	old, err := json.Marshal([]SnapshotTable{{
		Schema: "demo", Name: "orders",
		Columns: []dbinspector.ColumnSchema{{Name: "id", DataType: "bigint"}, {Name: "legacy", DataType: "text"}},
	}})
	require.NoError(t, err)
	conn := &Connection{StructureSnapshot: types.JSON(old)}
	diff := diffStructure(conn, []SnapshotTable{{
		Schema: "demo", Name: "orders",
		Columns: []dbinspector.ColumnSchema{{Name: "id", DataType: "bigint"}, {Name: "created_at", DataType: "timestamp"}},
	}})
	require.True(t, diff.NeedsFix)
	require.Equal(t, []string{"demo.orders.created_at"}, diff.AddedColumns)
	require.Equal(t, []string{"demo.orders.legacy"}, diff.RemovedColumns)
	require.Contains(t, diff.Summary, "新增字段 1")
	require.Contains(t, diff.Summary, "移除字段 1")
}

func TestListStructureChecksIsTenantScopedAndNewestFirst(t *testing.T) {
	e, r := newTestEngine(t)
	ctx := context.Background()
	require.NoError(t, r.db.WithContext(ctx).Create(&[]StructureCheck{
		{ID: "check-old", TenantID: 7, ConnectionID: "source", CheckedAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), Diff: types.JSON(`{"summary":"old"}`)},
		{ID: "check-new", TenantID: 7, ConnectionID: "source", CheckedAt: time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC), Diff: types.JSON(`{"summary":"new"}`)},
		{ID: "check-other", TenantID: 8, ConnectionID: "source", CheckedAt: time.Date(2026, 1, 3, 0, 0, 0, 0, time.UTC), Diff: types.JSON(`{"summary":"other"}`)},
	}).Error)

	rows, err := e.ListStructureChecks(ctx, 7, "source", 20)
	require.NoError(t, err)
	require.Len(t, rows, 2)
	require.Equal(t, "check-new", rows[0].ID)
	require.Equal(t, "check-old", rows[1].ID)
}

func TestStructureDriftSweepRecordsFailedInspections(t *testing.T) {
	e, r := newTestEngine(t)
	ctx := context.Background()
	require.NoError(t, r.CreateConnection(ctx, &Connection{
		ID: "drift-source", TenantID: 7, Name: "source", Kind: ConnKindDB, DBType: "postgres",
		Host: "127.0.0.1", Port: 1, Database: "missing", Username: "reader", PasswordEnc: "invalid",
		Status: ConnOK,
	}))
	e.runStructureDriftSweep(ctx)
	rows, err := e.ListStructureChecks(ctx, 7, "drift-source", 20)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, "failed", rows[0].Status)
	require.Equal(t, "source_unavailable", rows[0].FailureCode)
	require.Empty(t, rows[0].SnapshotHash)
}

func TestAttachAffectedBindingsUsesStableOntologyIDs(t *testing.T) {
	e, r := newTestEngine(t)
	ctx := context.Background()
	objects := []Object{
		{ID: "object-orders", TenantID: 7, DomainID: "domain", Name: "订单"},
		{ID: "object-customer", TenantID: 7, DomainID: "domain", Name: "客户"},
	}
	attrs := []Attribute{
		{ID: "attr-removed", TenantID: 7, ObjectID: "object-orders", Name: "旧字段", Bind: "source.orders.legacy"},
		{ID: "attr-type", TenantID: 7, ObjectID: "object-orders", Name: "金额", Bind: "source.orders.amount"},
		{ID: "attr-unaffected", TenantID: 7, ObjectID: "object-customer", Name: "名称", Bind: "source.customers.name"},
	}
	require.NoError(t, r.db.Create(&objects).Error)
	require.NoError(t, r.db.Create(&attrs).Error)
	old, err := json.Marshal([]SnapshotTable{{Schema: "app", Name: "orders", Columns: []dbinspector.ColumnSchema{
		{Name: "legacy", DataType: "text"}, {Name: "amount", DataType: "integer"},
	}}, {Schema: "app", Name: "customers", Columns: []dbinspector.ColumnSchema{{Name: "name", DataType: "text"}}}})
	require.NoError(t, err)
	conn := &Connection{Name: "source", StructureSnapshot: types.JSON(old)}
	diff := diffStructure(conn, []SnapshotTable{{Schema: "app", Name: "orders", Columns: []dbinspector.ColumnSchema{{Name: "amount", DataType: "decimal"}}},
		{Schema: "app", Name: "customers", Columns: []dbinspector.ColumnSchema{{Name: "name", DataType: "text"}}}})
	require.NoError(t, e.attachAffectedBindings(ctx, 7, conn, diff))
	require.Len(t, diff.AffectedBindings, 2)
	require.Equal(t, "attr-removed", diff.AffectedBindings[0].AttributeID)
	require.Equal(t, "column_removed", diff.AffectedBindings[0].Reason)
	require.Equal(t, "attr-type", diff.AffectedBindings[1].AttributeID)
	require.Equal(t, "column_type_changed", diff.AffectedBindings[1].Reason)
}

func TestCapabilityStructureIgnoresDescriptiveMetadata(t *testing.T) {
	base := []SnapshotTable{{
		Schema: "demo", Name: "orders",
		Columns: []dbinspector.ColumnSchema{
			{Name: "id", DataType: "bigint", PrimaryKey: true},
			{Name: "amount", DataType: "decimal", Nullable: true},
		},
	}}
	enriched := []SnapshotTable{{
		Schema: "demo", Name: "orders", Comment: "订单主表（注释变化不应使能力证据失效）",
		Columns: []dbinspector.ColumnSchema{
			{Name: "id", DataType: "bigint", ColumnType: "bigint", Comment: "主键", PrimaryKey: true},
			{Name: "amount", DataType: "decimal", ColumnType: "decimal(10,2)", Comment: "金额", Nullable: true},
		},
		ForeignKeys: []dbinspector.ForeignKeySchema{{
			Name: "fk_orders_customer", Schema: "demo", Table: "orders",
			Columns: []string{"amount"}, RefSchema: "demo", RefTable: "customers", RefColumns: []string{"id"},
		}},
	}}
	baseRaw, err := json.Marshal(base)
	require.NoError(t, err)
	enrichedRaw, err := json.Marshal(enriched)
	require.NoError(t, err)
	require.JSONEq(t, string(capabilityStructure(baseRaw)), string(capabilityStructure(enrichedRaw)))
	require.NotEqual(t, string(baseRaw), string(enrichedRaw))
}
