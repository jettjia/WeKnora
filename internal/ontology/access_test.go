package ontology

// 提问者权限边界回归:智能体绑定域只是能力范围,数据访问还要校验
// 提问者本人在目标域的 viewer/editor 授权。

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/types"
)

func newTestEngineEnforce(t *testing.T, enforce bool) (*Engine, *Repository) {
	t.Helper()
	eng, repo := newTestEngine(t)
	eng.cfg.EnforceDomainGrants = enforce
	return eng, repo
}

func TestDomainAccessEnforcement(t *testing.T) {
	ctx := context.Background()
	eng, _ := newTestEngineEnforce(t, true)
	const tenant = uint64(130)

	dom, err := eng.CreateDomain(ctx, tenant, "owner", &Domain{Name: "销售域", Status: StatusActive})
	require.NoError(t, err)

	// 建域者自动获得 owner grant
	require.NoError(t, eng.AuthorizeDomainAccess(ctx, tenant, "owner", dom.ID, GrantViewer))
	require.NoError(t, eng.AuthorizeDomainAccess(ctx, tenant, "owner", dom.ID, GrantOwner))

	// 未授权用户:即使租户角色是 contributor 也不能读
	require.ErrorIs(t, eng.AuthorizeDomainAccess(ctx, tenant, "stranger", dom.ID, GrantViewer), ErrForbidden)
	require.ErrorIs(t, eng.AuthorizeDomainAccess(ctx, tenant, "", dom.ID, GrantViewer), ErrForbidden)

	// viewer grant 可读不可写
	_, err = eng.CreateGrant(ctx, tenant, "owner", &Grant{
		DomainID: dom.ID, SubjectType: SubjectUser, SubjectID: "viewer",
		SubjectName: "viewer", Role: GrantViewer,
	})
	require.NoError(t, err)
	require.NoError(t, eng.AuthorizeDomainAccess(ctx, tenant, "viewer", dom.ID, GrantViewer))
	require.ErrorIs(t, eng.AuthorizeDomainAccess(ctx, tenant, "viewer", dom.ID, GrantEditor), ErrForbidden)

	// 空间管理员绕过域 grant
	adminCtx := types.WithCaller(ctx, types.Caller{TenantID: tenant, UserID: "admin", Role: types.TenantRoleAdmin})
	require.NoError(t, eng.AuthorizeDomainAccess(adminCtx, tenant, "admin", dom.ID, GrantEditor))
	sysCtx := context.WithValue(ctx, types.SystemAdminContextKey, true)
	require.NoError(t, eng.AuthorizeDomainAccess(sysCtx, tenant, "sysadmin", dom.ID, GrantEditor))

	// 角色主体 grant:平台角色 viewer 的用户也获得授权
	_, err = eng.CreateGrant(ctx, tenant, "owner", &Grant{
		DomainID: dom.ID, SubjectType: SubjectRole, SubjectID: string(types.TenantRoleViewer),
		SubjectName: "viewer", Role: GrantViewer,
	})
	require.NoError(t, err)
	roleCtx := context.WithValue(ctx, types.TenantRoleContextKey, types.TenantRoleViewer)
	require.NoError(t, eng.AuthorizeDomainAccess(roleCtx, tenant, "roleuser", dom.ID, GrantViewer))

	// 关闭强制后回退旧行为
	eng.cfg.EnforceDomainGrants = false
	require.NoError(t, eng.AuthorizeDomainAccess(ctx, tenant, "stranger", dom.ID, GrantViewer))
}

func TestAuthorizedDomainScopeFilters(t *testing.T) {
	ctx := context.Background()
	eng, _ := newTestEngineEnforce(t, true)
	const tenant = uint64(131)

	domA, err := eng.CreateDomain(ctx, tenant, "owner", &Domain{Name: "域A", Status: StatusActive})
	require.NoError(t, err)
	domB, err := eng.CreateDomain(ctx, tenant, "owner", &Domain{Name: "域B", Status: StatusActive})
	require.NoError(t, err)
	_, err = eng.CreateGrant(ctx, tenant, "owner", &Grant{
		DomainID: domB.ID, SubjectType: SubjectUser, SubjectID: "alice",
		SubjectName: "alice", Role: GrantViewer,
	})
	require.NoError(t, err)

	// 只保留有授权的域,并返回规范 ID
	got, err := eng.AuthorizedDomainScope(ctx, tenant, "alice", []string{"域A", "域B"}, GrantViewer)
	require.NoError(t, err)
	require.Equal(t, []string{domB.ID}, got)

	// 绑定域全部无授权 → 拒绝
	_, err = eng.AuthorizedDomainScope(ctx, tenant, "alice", []string{"域A"}, GrantViewer)
	require.ErrorIs(t, err, ErrForbidden)
	_, err = eng.AuthorizedDomainScope(ctx, tenant, "alice", nil, GrantViewer)
	require.ErrorIs(t, err, ErrForbidden)

	// 管理员不受域 grant 限制
	adminCtx := types.WithCaller(ctx, types.Caller{TenantID: tenant, UserID: "admin", Role: types.TenantRoleAdmin})
	got, err = eng.AuthorizedDomainScope(adminCtx, tenant, "admin", []string{"域A", "域B"}, GrantViewer)
	require.NoError(t, err)
	require.ElementsMatch(t, []string{domA.ID, domB.ID}, got)

	// 关闭强制时原样返回
	eng.cfg.EnforceDomainGrants = false
	got, err = eng.AuthorizedDomainScope(ctx, tenant, "alice", []string{"域A", "域B"}, GrantViewer)
	require.NoError(t, err)
	require.Equal(t, []string{"域A", "域B"}, got)
}

func TestExecuteObjectQueryEnforcesQuestionerGrant(t *testing.T) {
	ctx := context.Background()
	eng, _ := newTestEngineEnforce(t, true)
	const tenant = uint64(132)

	require.NoError(t, eng.repo.DB().Exec(`CREATE TABLE knowledges (
		id TEXT, tenant_id INTEGER, knowledge_base_id TEXT, title TEXT, type TEXT,
		file_name TEXT, created_at DATETIME, deleted_at DATETIME)`).Error)
	require.NoError(t, eng.repo.DB().Exec(`INSERT INTO knowledges
		(id, tenant_id, knowledge_base_id, title, type, file_name, deleted_at)
		VALUES ('k1', 132, 'kb1', '张三的秘密', 'file', 'a.pdf', NULL)`).Error)

	dom, err := eng.CreateDomain(ctx, tenant, "owner", &Domain{Name: "知识域", Status: StatusActive})
	require.NoError(t, err)
	conn := &Connection{ID: newID(), TenantID: tenant, Name: "kbconn", Kind: ConnKindKB, Database: "kb1"}
	require.NoError(t, eng.repo.CreateConnection(ctx, conn))
	obj, err := eng.CreateObject(ctx, tenant, "owner", &Object{DomainID: dom.ID, Name: "文档", Status: ObjectPublished})
	require.NoError(t, err)
	_, err = eng.CreateAttribute(ctx, tenant, "owner", &Attribute{
		ObjectID: obj.ID, Name: "标题", Type: AttrString, Bind: "kbconn.knowledges.title", Mask: MaskMask,
	})
	require.NoError(t, err)

	// 智能体绑定域中存在该对象,但提问者没有域授权 → 拒绝
	_, err = eng.ExecuteObjectQueryScoped(ctx, tenant, "stranger", "文档", nil, 10, nil)
	require.ErrorIs(t, err, ErrForbidden)

	// 补 viewer 授权后放行,脱敏仍生效
	_, err = eng.CreateGrant(ctx, tenant, "owner", &Grant{
		DomainID: dom.ID, SubjectType: SubjectUser, SubjectID: "alice",
		SubjectName: "alice", Role: GrantViewer,
	})
	require.NoError(t, err)
	res, err := eng.ExecuteObjectQueryScoped(ctx, tenant, "alice", "文档", nil, 10, nil)
	require.NoError(t, err)
	require.Len(t, res.Rows, 1)
	require.Equal(t, "张****密", res.Rows[0]["title"])
}

func TestRunActionRequiresEditorGrant(t *testing.T) {
	ctx := context.Background()
	eng, _ := newTestEngineEnforce(t, true)
	const tenant = uint64(133)

	dom, err := eng.CreateDomain(ctx, tenant, "owner", &Domain{Name: "行动域", Status: StatusActive})
	require.NoError(t, err)
	// 直接落库一个已发布行动,避免走绑定契约校验;执行前会先过权限门。
	a := &Action{ID: newID(), TenantID: tenant, DomainID: dom.ID, Name: "测试行动",
		Binding: "unknown", Status: ObjectPublished, CreatedAt: time.Now()}
	require.NoError(t, eng.repo.CreateAction(ctx, a))

	_, err = eng.RunAction(ctx, tenant, "stranger", a.ID, nil, "test")
	require.ErrorIs(t, err, ErrForbidden)

	// viewer 只能读,不能执行写操作
	_, err = eng.CreateGrant(ctx, tenant, "owner", &Grant{
		DomainID: dom.ID, SubjectType: SubjectUser, SubjectID: "viewer",
		SubjectName: "viewer", Role: GrantViewer,
	})
	require.NoError(t, err)
	_, err = eng.RunAction(ctx, tenant, "viewer", a.ID, nil, "test")
	require.ErrorIs(t, err, ErrForbidden)

	// editor 通过权限门,进入绑定分发(未知绑定 → 业务失败而非权限失败)
	_, err = eng.CreateGrant(ctx, tenant, "owner", &Grant{
		DomainID: dom.ID, SubjectType: SubjectUser, SubjectID: "editor",
		SubjectName: "editor", Role: GrantEditor,
	})
	require.NoError(t, err)
	_, err = eng.RunAction(ctx, tenant, "editor", a.ID, nil, "test")
	require.ErrorIs(t, err, ErrInvalid, "editor 通过权限门后仍须满足冻结契约")
	require.NotErrorIs(t, err, ErrForbidden)
}

func TestCreateGrantRejectsUnsupportedSubjects(t *testing.T) {
	ctx := context.Background()
	eng, _ := newTestEngine(t)
	const tenant = uint64(135)
	dom, err := eng.CreateDomain(ctx, tenant, "owner", &Domain{Name: "授权域", Status: StatusActive})
	require.NoError(t, err)

	// group 主体没有成员解析,写入只会产生永不生效的假授权
	_, err = eng.CreateGrant(ctx, tenant, "owner", &Grant{
		DomainID: dom.ID, SubjectType: SubjectGroup, SubjectID: "sales-team",
		SubjectName: "sales-team", Role: GrantViewer,
	})
	require.ErrorIs(t, err, ErrInvalid)
	require.Contains(t, err.Error(), "用户组授权暂不支持")

	// 未知角色同样不能被写入
	_, err = eng.CreateGrant(ctx, tenant, "owner", &Grant{
		DomainID: dom.ID, SubjectType: SubjectUser, SubjectID: "u1",
		SubjectName: "u1", Role: "superuser",
	})
	require.ErrorIs(t, err, ErrInvalid)
	require.Contains(t, err.Error(), "未知域角色")
}

// REST 的域/对象读路由也不能绕过提问者域授权。
func TestRESTDomainReadsEnforceGrants(t *testing.T) {
	ctx := context.Background()
	eng, _ := newTestEngineEnforce(t, true)
	const tenant = uint64(136)
	dom, err := eng.CreateDomain(ctx, tenant, "owner", &Domain{Name: "只读域", Status: StatusActive})
	require.NoError(t, err)
	obj, err := eng.CreateObject(ctx, tenant, "owner", &Object{
		DomainID: dom.ID, Name: "只读对象", Status: ObjectPublished,
	})
	require.NoError(t, err)

	router := restRouterForUser(t, eng, tenant, "stranger")
	for _, path := range []string{
		"/api/v1/ontology/domains/" + dom.ID + "/graph",
		"/api/v1/ontology/domains/" + dom.ID + "/graph/path?from=a&to=b",
		"/api/v1/ontology/objects/" + obj.ID + "/live-sample",
		"/api/v1/ontology/objects/" + obj.ID + "/instances",
		"/api/v1/ontology/objects/" + obj.ID + "/instance-graph",
	} {
		w, _ := doGET(router, path)
		require.Equal(t, http.StatusForbidden, w.Code, path)
	}
	w, _ := doJSON(router, http.MethodPost, "/api/v1/ontology/domains/"+dom.ID+"/sparql",
		map[string]any{"query": "SELECT * WHERE { ?s ?p ?o } LIMIT 1"})
	require.Equal(t, http.StatusForbidden, w.Code)

	// 补 viewer 授权后同一路由放行(图查询返回 200)
	_, err = eng.CreateGrant(ctx, tenant, "owner", &Grant{
		DomainID: dom.ID, SubjectType: SubjectUser, SubjectID: "alice",
		SubjectName: "alice", Role: GrantViewer,
	})
	require.NoError(t, err)
	router = restRouterForUser(t, eng, tenant, "alice")
	w, _ = doGET(router, "/api/v1/ontology/domains/"+dom.ID+"/graph")
	require.Equal(t, http.StatusOK, w.Code)
}

func restRouterForUser(t *testing.T, eng *Engine, tenant uint64, userID string) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	auth := func(c *gin.Context) {
		c.Set(types.TenantIDContextKey.String(), tenant)
		c.Set(types.UserIDContextKey.String(), userID)
		c.Next()
	}
	passthrough := func(c *gin.Context) { c.Next() }
	registerRoutes(r.Group("/api/v1", auth), NewHandler(eng), passthrough, passthrough, passthrough)
	return r
}
