package ontology

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestStructureRefreshChangeIsDeduplicated(t *testing.T) {
	eng, repo := newTestEngine(t)
	ctx := context.Background()
	tenant := uint64(10001)
	conn := &Connection{ID: "conn-1", TenantID: tenant, Name: "漂移验证库", Kind: ConnKindDB, Status: ConnOK}

	first := &StructureDiff{Summary: "offset 1"}
	second := &StructureDiff{Summary: "offset 2"}
	eng.logStructureRefreshChange(ctx, tenant, "editor", conn, first)
	eng.logStructureRefreshChange(ctx, tenant, "editor", conn, second)

	changes, err := repo.ListChanges(ctx, tenant, "", ChangePending)
	require.NoError(t, err)
	require.Len(t, changes, 1)
	require.Equal(t, "连接", changes[0].Section)
	require.Equal(t, "编辑", changes[0].Op)
	require.Contains(t, changes[0].Description, "连接「漂移验证库」重新读取结构：offset 2")
}
