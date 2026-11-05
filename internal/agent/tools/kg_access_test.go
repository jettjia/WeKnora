package tools

// kg_* 工具的提问者权限边界:智能体绑定域之外,还要按当前用户的域授权裁剪。

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/Tencent/WeKnora/internal/ontology"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func newKGToolFixtureEnforce(t *testing.T) *ontology.Engine {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "kg-access.db")), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(ontology.ModuleModels()...))
	eng, err := ontology.NewEngine(ontology.Config{
		Enabled: true, AuditLimit: 50, EnforceDomainGrants: true,
	}, db)
	require.NoError(t, err)
	ontology.SetDefault(eng)
	t.Cleanup(func() { ontology.SetDefault(nil) })
	return eng
}

func TestKgSearchEnforcesQuestionerGrant(t *testing.T) {
	eng := newKGToolFixtureEnforce(t)
	ctx := context.Background()
	const tenant = uint64(134)

	dom, err := eng.CreateDomain(ctx, tenant, "owner", &ontology.Domain{
		Name: "销售域", Status: ontology.StatusActive,
	})
	require.NoError(t, err)
	_, err = eng.CreateObject(ctx, tenant, "owner", &ontology.Object{
		DomainID: dom.ID, Name: "客户", Status: ontology.ObjectPublished,
	})
	require.NoError(t, err)

	raw, _ := json.Marshal(map[string]any{"query": "客户"})
	tool := NewKgSearchTool().WithWorkspace().WithDomainScope([]string{dom.Name})

	// 能使用该智能体,但没有域授权 → 工具拒绝,不能靠智能体绑定域越权
	res, err := tool.Execute(callerCtx(tenant, "stranger", types.TenantRoleContributor), raw)
	require.NoError(t, err)
	require.False(t, res.Success)
	require.Contains(t, res.Error, "无权访问")

	// 补 viewer 授权后同一提问者可以检索
	_, err = eng.CreateGrant(ctx, tenant, "owner", &ontology.Grant{
		DomainID: dom.ID, SubjectType: ontology.SubjectUser, SubjectID: "alice",
		SubjectName: "alice", Role: ontology.GrantViewer,
	})
	require.NoError(t, err)
	res, err = tool.Execute(callerCtx(tenant, "alice", types.TenantRoleContributor), raw)
	require.NoError(t, err)
	require.True(t, res.Success, res.Error)
	require.Contains(t, res.Output, "客户")
}
