package tools

// 业务建模助手工具的最小烟雾测试：snapshot 能返回域上下文。

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/Tencent/WeKnora/internal/ontology"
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
