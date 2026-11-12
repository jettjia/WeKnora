package ontology

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

// The connection card showed "已映射 5（125%）" because bindings that no longer
// resolve against the current snapshot were still counted. A stale binding is a
// real state worth seeing, but it must not push a ratio past 100%: the label is
// snapshot coverage, and a number over 100% reads as a counting bug.
func TestMappedStatsNeverExceedsSnapshotSize(t *testing.T) {
	snapshot, err := json.Marshal([]SnapshotTable{
		{Schema: "demo", Name: "orders", Columns: nil},
		{Schema: "demo", Name: "customers", Columns: nil},
		{Schema: "demo", Name: "products", Columns: nil},
		{Schema: "demo", Name: "suppliers", Columns: nil},
	})
	require.NoError(t, err)
	conn := &Connection{Name: "source", StructureSnapshot: snapshot}

	binds := []string{
		"source.orders.id",
		"source.orders.total",
		"source.customers.id",
		"source.dropped_table.id", // no longer in the snapshot
		"source.legacy_view.col",  // no longer in the snapshot
		"other.orders.id",         // a different connection
	}
	mapped, total := mappedStats(conn, binds)
	require.Equal(t, 4, total)
	require.Equal(t, 2, mapped, "only tables present in the snapshot count as mapped")
	require.LessOrEqual(t, mapped, total)

	// A binding for a table that exists in the snapshot still counts once, no
	// matter how many of its columns are bound.
	mapped, total = mappedStats(conn, []string{"source.products.id", "source.products.name", "source.products.price"})
	require.Equal(t, 4, total)
	require.Equal(t, 1, mapped)

	// No snapshot means no coverage claim at all.
	mapped, total = mappedStats(&Connection{Name: "source"}, []string{"source.orders.id"})
	require.Zero(t, total)
	require.Zero(t, mapped)
}
