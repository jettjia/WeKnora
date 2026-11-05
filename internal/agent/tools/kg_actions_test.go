package tools

// 行动执行工具的守卫测试(批次B1):行动必须在智能体绑定的业务域范围内。
// 建模工具(批次B2 初版)已按用户拍板移除——建模走业务建模人工操作。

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

func newKGToolFixture(t *testing.T) *ontology.Engine {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "kg.db")), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(ontology.ModuleModels()...))
	eng, err := ontology.NewEngine(ontology.Config{Enabled: true, AuditLimit: 50}, db)
	require.NoError(t, err)
	ontology.SetDefault(eng)
	t.Cleanup(func() { ontology.SetDefault(nil) })
	return eng
}

func callerCtx(tenant uint64, user string, role types.TenantRole) context.Context {
	ctx := context.Background()
	ctx = context.WithValue(ctx, types.TenantIDContextKey, tenant)
	ctx = context.WithValue(ctx, types.UserIDContextKey, user)
	return types.WithCaller(ctx, types.Caller{TenantID: tenant, UserID: user, Role: role})
}

// TestKGRunActionDomainGuard 行动执行域裁剪:绑定「销售域」的智能体不能执行「物流域」的行动。
func TestKGRunActionDomainGuard(t *testing.T) {
	eng := newKGToolFixture(t)
	const tenant = uint64(72)
	ctx := callerCtx(tenant, "editor", types.TenantRoleContributor)
	require.NoError(t, eng.Repo().DB().AutoMigrate(&types.User{}, &types.TenantMember{}))
	require.NoError(t, eng.Repo().DB().Create(&types.User{ID: "editor", Username: "editor", Email: "editor@example.invalid", PasswordHash: "test", IsActive: true}).Error)
	require.NoError(t, eng.Repo().DB().Create(&types.TenantMember{UserID: "editor", TenantID: tenant, Role: types.TenantRoleContributor, Status: types.TenantMemberStatusActive}).Error)

	domA, err := eng.CreateDomain(ctx, tenant, "admin", &ontology.Domain{Name: "销售域", Status: ontology.StatusActive})
	require.NoError(t, err)
	domB, err := eng.CreateDomain(ctx, tenant, "admin", &ontology.Domain{Name: "物流域", Status: ontology.StatusActive})
	require.NoError(t, err)
	_, err = eng.CreateGrant(ctx, tenant, "admin", &ontology.Grant{DomainID: domB.ID, SubjectType: ontology.SubjectUser, SubjectID: "editor", Role: ontology.GrantEditor})
	require.NoError(t, err)
	objB, err := eng.CreateObject(ctx, tenant, "admin", &ontology.Object{DomainID: domB.ID, Name: "发货单", Status: ontology.ObjectPublished})
	require.NoError(t, err)
	actB, err := eng.CreateAction(ctx, tenant, "admin", &ontology.Action{
		DomainID: domB.ID, Name: "改派承运商", TargetObjectID: objB.ID,
		Binding: ontology.ActionBindingAPI, Status: ontology.ObjectPublished, ApprovalRequired: true,
		BindingConfig: types.JSON(`{"source":"inline","url":"http://example.invalid/action","method":"POST","authType":"none"}`),
		ParamsSchema:  types.JSON(`[]`),
	})
	require.NoError(t, err)

	tool := NewKgRunActionTool().WithWorkspace().WithDomainScope([]string{"销售域"})
	res, err := tool.Execute(ctx, json.RawMessage(`{"action_id":"`+actB.ID+`","params":{}}`))
	require.NoError(t, err)
	require.False(t, res.Success)
	require.Contains(t, res.Error, "不在本智能体绑定的业务域范围内")
	_ = domA

	toolB := NewKgRunActionTool().WithWorkspace().WithDomainScope([]string{"物流域"})
	res2, err := toolB.Execute(ctx, json.RawMessage(`{"action_id":"`+actB.ID+`","params":{}}`))
	require.NoError(t, err)
	require.True(t, res2.Success)
	var out map[string]any
	require.NoError(t, json.Unmarshal([]byte(res2.Output), &out))
	require.Equal(t, true, out["pending"])
	require.NotEmpty(t, out["runId"])
}
