package ontology

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

// A refresh that silently drops tables the source exposes makes a new table
// permanently invisible, and the publish error it caused named no table at all.
// The saved selection must keep bounding the snapshot, but the excluded tables
// have to be reported so a modeler can adopt them deliberately.
func TestWithheldTablesReportsExcludedSourceTables(t *testing.T) {
	stored, err := json.Marshal([]SnapshotTable{{Schema: "demo_maintenance", Name: "equipment"}})
	require.NoError(t, err)
	c := &Connection{StructureSnapshot: stored}
	full := []SnapshotTable{
		{Schema: "demo_maintenance", Name: "equipment"},
		{Schema: "demo_maintenance", Name: "equipment_metric_hour"},
	}

	got := withheldTables(c, full)
	require.Equal(t, []string{"demo_maintenance.equipment_metric_hour"}, got,
		"the source table excluded by the saved selection must be reported")

	kept := filterSelectedTables(c, full)
	require.Len(t, kept, 1)
	require.Equal(t, "equipment", kept[0].Name,
		"the saved selection still bounds the ordinary refresh")
}

// With no stored snapshot everything is adopted, and nothing is "withheld".
func TestWithheldTablesEmptyWithoutStoredSnapshot(t *testing.T) {
	c := &Connection{}
	require.Empty(t, withheldTables(c, []SnapshotTable{{Schema: "s", Name: "t"}}))
	require.Len(t, filterSelectedTables(c, []SnapshotTable{{Schema: "s", Name: "t"}}), 1)
}
