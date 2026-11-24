package ontology

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// newTestEngine builds the module over a scratch sqlite database.
func newTestEngine(t *testing.T) (*Engine, *Repository) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "ont.db")), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(ModuleModels()...))
	cfg := Config{Enabled: true, EngineURL: "http://127.0.0.1:1", Timeout: 0, AuditLimit: 50}
	eng, err := NewEngine(cfg, db)
	require.NoError(t, err)
	eng.actionIdentityResolver = testActionIdentity
	eng.publishConnectionProbe = func(context.Context, *Connection) (int64, error) { return 0, nil }
	return eng, eng.repo
}

// Tests that exercise live identity resolution override this narrow fixture.
func testActionIdentity(_ context.Context, _ uint64, userID string) (types.TenantRole, bool, error) {
	if userID == "admin" || userID == "approver" {
		return types.TenantRoleAdmin, false, nil
	}
	return types.TenantRoleContributor, false, nil
}

// TestModuleLifecycle walks 建域 → 建对象 → 绑定 → 关系 → 词表 → 约束 → CQ →
// 发布 → 回滚, the §7 pipeline's modeling half, over a real (degraded-engine) engine.
func TestModuleLifecycle(t *testing.T) {
	ctx := context.Background()
	eng, _ := newTestEngine(t)
	const tenant = uint64(7)
	const user = "tester"

	dom, err := eng.CreateDomain(ctx, tenant, user, &Domain{Name: "交易域", Status: StatusActive})
	require.NoError(t, err)

	obj, err := eng.CreateObject(ctx, tenant, user, &Object{DomainID: dom.ID, Name: "订单"})
	require.NoError(t, err)
	attr, err := eng.CreateAttribute(ctx, tenant, user, &Attribute{
		ObjectID: obj.ID, Name: "订单号", Type: AttrString, Required: true,
	})
	require.NoError(t, err)
	// 必填未绑定 → BLOCKER
	ver, err := eng.Publish(ctx, tenant, user, "first")
	require.NoError(t, err)
	require.False(t, ver.Published)
	require.Len(t, ver.Blockers, 1)

	// 绑定后 BLOCKER 清零，发布 v1.0.0
	attr.Bind = "销售主库.订单表.订单号"
	_, err = eng.UpdateAttribute(ctx, tenant, user, attr)
	require.NoError(t, err)
	vocab, err := eng.CreateVocabulary(ctx, tenant, user, &Vocabulary{DomainID: dom.ID, Name: "订单状态"}, []string{"待支付", "已付款", "已取消"})
	require.NoError(t, err)
	attr.Type = AttrEnum
	attr.VocabID = vocab.ID
	_, err = eng.UpdateAttribute(ctx, tenant, user, attr)
	require.NoError(t, err)
	rel, err := eng.CreateRelation(ctx, tenant, user, &Relation{
		DomainID: dom.ID, Name: "提交", ViaType: ViaForeignKey, ViaNote: "订单表.customer_id",
	})
	_ = rel
	ver, err = eng.Publish(ctx, tenant, user, "v1")
	require.NoError(t, err)
	require.True(t, ver.Published)
	require.Equal(t, "v1.0.0", ver.Version)
	require.True(t, ver.Hash != "")

	// 约束模块：从本体重新生成 NodeShape，TTL 投影包含 sh:targetClass / sh:in 词表跟随
	shapes, err := eng.RegenerateShapes(ctx, tenant, user, dom.ID, "strict")
	require.NoError(t, err)
	require.Len(t, shapes, 1)
	ttl, err := eng.DomainTTL(ctx, tenant, dom.ID)
	require.NoError(t, err)
	require.Contains(t, ttl, "sh:targetClass")
	require.Contains(t, ttl, "sh:in")
	require.Contains(t, ttl, "skos:prefLabel")

	// CQ 追溯：命中 订单+订单号 → 部分可答（2 hits）
	cq, err := eng.CreateCQ(ctx, tenant, user, &CompetencyQuestion{
		DomainID: dom.ID, Question: "上个月订单表里订单号最晚的是哪个？", Priority: "P1",
	})
	require.NoError(t, err)
	require.Equal(t, CQPartial, cq.Status)

	// 授权矩阵
	g, err := eng.CreateGrant(ctx, tenant, user, &Grant{
		DomainID: dom.ID, SubjectType: SubjectUser, SubjectID: "lin", SubjectName: "林悦", Role: GrantViewer,
	})
	require.NoError(t, err)
	role, err := eng.myDomainRole(ctx, tenant, "lin", false, dom.ID)
	require.NoError(t, err)
	require.Equal(t, GrantViewer, role)
	require.NoError(t, eng.DeleteGrant(ctx, tenant, user, g.ID))

	// 引擎离线降级：建模不受影响，状态标记 degraded
	require.True(t, eng.ec.Degraded())

	// 发布 v1.0.0 后再发一个 minor → v1.1.0；回滚产生 rollback 版本
	obj2, err := eng.CreateObject(ctx, tenant, user, &Object{DomainID: dom.ID, Name: "商品"})
	require.NoError(t, err)
	ver2, err := eng.Publish(ctx, tenant, user, "add goods")
	require.NoError(t, err)
	require.True(t, ver2.Published)
	require.Equal(t, "v1.1.0", ver2.Version)
	versions, err := eng.repo.ListVersions(ctx, tenant)
	require.NoError(t, err)
	require.Len(t, versions, 2)
	first := versions[len(versions)-1] // DESC 排序：最旧 = v1.0.0
	require.Equal(t, "v1.0.0", first.Version)
	rb, err := eng.Rollback(ctx, tenant, user, first.ID)
	require.NoError(t, err)
	require.Equal(t, VersionRollback, rb.Kind)
	// 快照重放把 v1.0.0 时刻状态带回来：v1.0.0 之后新建的「商品」消失
	gone, err := eng.repo.GetObject(ctx, tenant, obj2.ID)
	require.Error(t, err)
	require.Nil(t, gone)

	// 审计与变更
	audits, err := eng.repo.ListAudits(ctx, tenant, 50)
	require.NoError(t, err)
	require.NotEmpty(t, audits)
	changes, err := eng.repo.ListChanges(ctx, tenant, "", "")
	require.NoError(t, err)
	require.NotEmpty(t, changes)
}

// An unbound controlled vocabulary is still domain content: TTL/RDF exports
// must carry its concepts even when no attribute references it.
func TestAddTermValidatesAndNormalizesParent(t *testing.T) {
	ctx := context.Background()
	eng, _ := newTestEngine(t)
	const tenant = uint64(92)
	dom, err := eng.CreateDomain(ctx, tenant, "tester", &Domain{Name: "概念域"})
	require.NoError(t, err)
	voc, err := eng.CreateVocabulary(ctx, tenant, "tester", &Vocabulary{DomainID: dom.ID, Name: "词表"}, nil)
	require.NoError(t, err)

	// 历史数据与导入脚本用名称引用父级:应规范化成术语 id,而不是把名称存进 parent_id
	parent, err := eng.AddTerm(ctx, tenant, "tester", voc.ID, "物料需求计划(MRP)", "")
	require.NoError(t, err)
	child, err := eng.AddTerm(ctx, tenant, "tester", voc.ID, "净需求", "物料需求计划(MRP)")
	require.NoError(t, err)
	require.Equal(t, parent.ID, child.ParentID)

	// 空名称 / 不存在的父级必须拒绝,避免脏数据再次进入导出链路
	_, err = eng.AddTerm(ctx, tenant, "tester", voc.ID, "   ", "")
	require.ErrorIs(t, err, ErrInvalid)
	_, err = eng.AddTerm(ctx, tenant, "tester", voc.ID, "孤儿", "不存在的父级")
	require.ErrorIs(t, err, ErrInvalid)
	_, err = eng.RenameTerm(ctx, tenant, "tester", parent.ID, "  ")
	require.ErrorIs(t, err, ErrInvalid)
}

func TestDomainTTLIncludesUnboundVocabulary(t *testing.T) {
	ctx := context.Background()
	eng, _ := newTestEngine(t)
	const tenant = uint64(91)
	dom, err := eng.CreateDomain(ctx, tenant, "tester", &Domain{Name: "词表域"})
	require.NoError(t, err)
	_, err = eng.CreateVocabulary(ctx, tenant, "tester", &Vocabulary{DomainID: dom.ID, Name: "未使用词表"}, []string{"甲", "乙"})
	require.NoError(t, err)

	ttl, err := eng.DomainTTL(ctx, tenant, dom.ID)
	require.NoError(t, err)
	require.Contains(t, ttl, "skos:ConceptScheme")
	require.Contains(t, ttl, "甲")
	require.Contains(t, ttl, "乙")
}
