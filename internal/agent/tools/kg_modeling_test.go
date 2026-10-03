package tools

// 批次B2 交互改造的守卫测试:kg 能力跟随域绑定而非工具勾选;viewer 不可建模;
// 行动执行受域范围裁剪(绑定域之外一律拒绝)。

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

// TestKGModelingRoleGuard viewer 只读身份调用建模工具 → 权限不足;贡献者可建模。
func TestKGModelingRoleGuard(t *testing.T) {
	eng := newKGToolFixture(t)
	ctx := callerCtx(71, "viewer-user", types.TenantRoleViewer)
	_, err := eng.CreateDomain(ctx, uint64(71), "admin", &ontology.Domain{Name: "销售域", Status: ontology.StatusActive})
	require.NoError(t, err)

	tool := NewKgCreateObjectTool().WithDomainScope([]string{"销售域"})
	res, err := tool.Execute(callerCtx(71, "viewer-user", types.TenantRoleViewer),
		json.RawMessage(`{"name":"会员日"}`))
	require.NoError(t, err)
	require.False(t, res.Success)
	require.Contains(t, res.Error, "权限不足")

	// 贡献者可建模(走真实链路)
	res2, err := tool.Execute(callerCtx(71, "editor-user", types.TenantRoleContributor),
		json.RawMessage(`{"name":"会员日","description":"会员日活动对象"}`))
	require.NoError(t, err)
	require.True(t, res2.Success, res2.Output)

	// 未绑定域的智能体:domainScope 为空 = 全部域(服务端注入逻辑保证不绑不注入),
	// 这里直接验证空 scope 也能建模(与"剥离后不注册"的注入语义互补)
	toolNoScope := NewKgCreateObjectTool()
	res3, err := toolNoScope.Execute(callerCtx(71, "editor-user", types.TenantRoleContributor),
		json.RawMessage(`{"name":"积分规则"}`))
	require.NoError(t, err)
	require.True(t, res3.Success)
	_ = eng
}

// TestKGRunActionDomainGuard 行动执行域裁剪:绑定「销售域」的智能体不能执行「物流域」的行动。
func TestKGRunActionDomainGuard(t *testing.T) {
	eng := newKGToolFixture(t)
	const tenant = uint64(72)
	ctx := callerCtx(tenant, "editor", types.TenantRoleContributor)

	domA, err := eng.CreateDomain(ctx, tenant, "admin", &ontology.Domain{Name: "销售域", Status: ontology.StatusActive})
	require.NoError(t, err)
	domB, err := eng.CreateDomain(ctx, tenant, "admin", &ontology.Domain{Name: "物流域", Status: ontology.StatusActive})
	require.NoError(t, err)
	objB, err := eng.CreateObject(ctx, tenant, "admin", &ontology.Object{DomainID: domB.ID, Name: "发货单"})
	require.NoError(t, err)
	actB, err := eng.CreateAction(ctx, tenant, "admin", &ontology.Action{
		DomainID: domB.ID, Name: "改派承运商", TargetObjectID: objB.ID,
		Binding: ontology.ActionBindingAPI, Status: ontology.ObjectPublished,
	})
	require.NoError(t, err)

	// 绑定销售域的智能体:行动不在范围内 → 拒绝
	tool := NewKgRunActionTool().WithDomainScope([]string{"销售域"})
	res, err := tool.Execute(ctx, json.RawMessage(`{"action_id":"`+actB.ID+`","params":{}}`))
	require.NoError(t, err)
	require.False(t, res.Success)
	require.Contains(t, res.Error, "不在本智能体绑定的业务域范围内")
	_ = domA

	// 绑定物流域 → 可达执行语义(未被域裁剪拦截;此处 api 无服务 → 执行层失败而非裁剪失败)
	toolB := NewKgRunActionTool().WithDomainScope([]string{"物流域"})
	res2, err := toolB.Execute(ctx, json.RawMessage(`{"action_id":"`+actB.ID+`","params":{}}`))
	require.NoError(t, err)
	require.True(t, res2.Success) // 工具本身成功,结果里是执行层信息
	var out map[string]any
	require.NoError(t, json.Unmarshal([]byte(res2.Output), &out))
	require.Contains(t, []any{true, false}, out["ok"])
}
