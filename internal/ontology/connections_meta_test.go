package ontology

import (
	"encoding/json"
	"testing"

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