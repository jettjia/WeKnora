package tools

// 业务建模助手工具的最小烟雾测试：snapshot 能返回域上下文。

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/Tencent/WeKnora/internal/ontology"
	"github.com/Tencent/WeKnora/internal/ontology/dbinspector"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestOntologyModelingToolSnapshot(t *testing.T) {
	eng := newKGToolFixture(t)
	ctx := context.Background()
	const tenant = uint64(150)
	dom, err := eng.CreateDomain(ctx, tenant, "tester", &ontology.Domain{
		Name: "建模工具域", Status: ontology.StatusActive,
	})
	require.NoError(t, err)

	raw, _ := json.Marshal(map[string]any{"action": "snapshot", "domain_id": dom.ID})
	res, err := NewOntologyModelingTool().Execute(
		callerCtx(tenant, "tester", types.TenantRoleContributor), raw)
	require.NoError(t, err)
	require.True(t, res.Success, res.Error)
	require.Contains(t, res.Output, "建模工具域")
}

func TestOntologyModelingToolAutoDraftPreviewApply(t *testing.T) {
	eng := newKGToolFixture(t)
	ctx := context.Background()
	const tenant = uint64(151)
	dom, err := eng.CreateDomain(ctx, tenant, "tester", &ontology.Domain{
		Name: "自动草稿工具域", Status: ontology.StatusActive,
	})
	require.NoError(t, err)
	snapshot, err := json.Marshal([]ontology.SnapshotTable{
		{
			Schema: "demo", Name: "customers",
			Columns: []dbinspector.ColumnSchema{
				{Name: "id", DataType: "bigint", ColumnType: "bigint", PrimaryKey: true},
				{Name: "name", DataType: "varchar", ColumnType: "varchar(128)", Comment: "客户名称"},
			},
		},
	})
	require.NoError(t, err)
	conn := &ontology.Connection{
		ID: "conn-tool-auto", TenantID: tenant, Name: "erp", Kind: ontology.ConnKindDB,
		DBType: "mysql", Database: "demo", Status: ontology.ConnOK,
		StructureSnapshot: types.JSON(snapshot),
	}
	require.NoError(t, eng.Repo().CreateConnection(ctx, conn))

	raw, _ := json.Marshal(map[string]any{
		"action": "auto_draft_preview", "domain_id": dom.ID, "connection_id": conn.ID,
	})
	res, err := NewOntologyModelingTool().Execute(callerCtx(tenant, "tester", types.TenantRoleContributor), raw)
	require.NoError(t, err)
	require.True(t, res.Success, res.Error)
	var preview struct {
		PlanHash string                   `json:"planHash"`
		Counts   ontology.AutoDraftCounts `json:"counts"`
	}
	require.NoError(t, json.Unmarshal([]byte(res.Output), &preview))
	require.NotEmpty(t, preview.PlanHash)
	require.Equal(t, 1, preview.Counts.ObjectsNew)
	require.Equal(t, 2, preview.Counts.AttributesNew)

	raw, _ = json.Marshal(map[string]any{
		"action": "auto_draft_apply", "domain_id": dom.ID, "connection_id": conn.ID,
		"plan_hash": preview.PlanHash,
	})
	res, err = NewOntologyModelingTool().Execute(callerCtx(tenant, "tester", types.TenantRoleContributor), raw)
	require.NoError(t, err)
	require.True(t, res.Success, res.Error)
	objects, err := eng.Repo().ListObjects(ctx, tenant, dom.ID)
	require.NoError(t, err)
	require.Len(t, objects, 1)

	res, err = NewOntologyModelingTool().Execute(callerCtx(tenant, "tester", types.TenantRoleContributor), raw)
	require.NoError(t, err)
	require.False(t, res.Success)
	require.Contains(t, res.Error, "重新预览")
}
