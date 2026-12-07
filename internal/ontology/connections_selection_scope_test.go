package ontology

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestExplicitTableSelectionAdoptsTablesMissingFromOldSnapshot(t *testing.T) {
	stored, err := json.Marshal([]SnapshotTable{
		{Schema: "scp_ftest", Name: "bsm_user"},
		{Schema: "scp_ftest", Name: "bsm_user_role"},
	})
	require.NoError(t, err)
	c := &Connection{StructureSnapshot: stored}
	selected := []SnapshotTable{
		{Schema: "scp_ftest", Name: "bsm_user"},
		{Schema: "scp_ftest", Name: "bsm_user_role"},
		{Schema: "scp_ftest", Name: "bsm_role"},
	}

	got, withheld := applyStoredSnapshotScope(c, selected, false, []string{"bsm_user", "bsm_user_role", "bsm_role"})
	require.Len(t, got, 3)
	require.Equal(t, "bsm_role", got[2].Name)
	require.Empty(t, withheld)
}

func TestUnscopedRefreshStillKeepsStoredSelectionAndReportsWithheldTables(t *testing.T) {
	stored, err := json.Marshal([]SnapshotTable{{Schema: "scp_ftest", Name: "bsm_user"}})
	require.NoError(t, err)
	c := &Connection{StructureSnapshot: stored}
	full := []SnapshotTable{
		{Schema: "scp_ftest", Name: "bsm_user"},
		{Schema: "scp_ftest", Name: "bsm_role"},
	}

	got, withheld := applyStoredSnapshotScope(c, full, false, nil)
	require.Len(t, got, 1)
	require.Equal(t, "bsm_user", got[0].Name)
	require.Equal(t, []string{"scp_ftest.bsm_role"}, withheld)
}

func TestFullRereadAdoptsEverySourceTable(t *testing.T) {
	stored, err := json.Marshal([]SnapshotTable{{Schema: "scp_ftest", Name: "bsm_user"}})
	require.NoError(t, err)
	c := &Connection{StructureSnapshot: stored}
	full := []SnapshotTable{
		{Schema: "scp_ftest", Name: "bsm_user"},
		{Schema: "scp_ftest", Name: "bsm_role"},
	}

	got, withheld := applyStoredSnapshotScope(c, full, true, nil)
	require.Len(t, got, 2)
	require.Empty(t, withheld)
}
