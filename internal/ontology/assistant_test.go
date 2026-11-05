package ontology

// 业务建模助手服务层测试：内置注册、域授权、结构快照读取、草稿创建。

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/types"
)

func TestBusinessModelingAssistantRegistered(t *testing.T) {
	agent := types.GetBuiltinAgent(types.BuiltinBusinessModelingAssistantID, 1)
	require.NotNil(t, agent)
	require.True(t, agent.IsBuiltin)
	require.Equal(t, "业务建模助手", agent.Name)
	require.Contains(t, agent.Config.AllowedTools, "ontology_modeling")
	// 内部助手不进入智能体列表
	require.NotContains(t, types.GetBuiltinAgentIDs(), types.BuiltinBusinessModelingAssistantID)
	// 无 model_id 时走工作区模型回退
	require.True(t, types.UsesWorkspaceModelFallback(agent))
}

func TestAssistantSnapshotAndDrafts(t *testing.T) {
	ctx := context.Background()
	eng, _ := newTestEngineEnforce(t, true)
	const tenant = uint64(140)

	dom, err := eng.CreateDomain(ctx, tenant, "owner", &Domain{Name: "供应链域", Status: StatusActive})
	require.NoError(t, err)
	conn := &Connection{
		ID: newID(), TenantID: tenant, Name: "supply", Kind: ConnKindDB, DBType: "mysql", Database: "demo",
		StructureSnapshot: types.JSON(`[{"schema":"demo","name":"supplier","columns":[
			{"name":"supplier_code","data_type":"varchar","primary_key":true,"nullable":false},
			{"name":"supplier_name","data_type":"varchar","nullable":false},
			{"name":"phone","data_type":"varchar","nullable":true}
		]}]`),
	}
	require.NoError(t, eng.repo.CreateConnection(ctx, conn))

	// 无域授权：连快照都不能看
	_, err = eng.AssistantSnapshot(ctx, tenant, "stranger", dom.ID)
	require.ErrorIs(t, err, ErrForbidden)

	snap, err := eng.AssistantSnapshot(ctx, tenant, "owner", dom.ID)
	require.NoError(t, err)
	require.NotNil(t, snap.Domain)
	require.Equal(t, dom.Name, snap.Domain.Name)
	require.NotEmpty(t, snap.Connections)
	require.Contains(t, snap.Connections[0].Tables, "supplier")

	// 结构快照只读，不碰数据行；PII 列标记为敏感
	info, err := eng.AssistantInspectTable(ctx, tenant, "owner", dom.ID, conn.ID, "supplier")
	require.NoError(t, err)
	require.Len(t, info.Columns, 3)
	var sensitive bool
	for _, c := range info.Columns {
		if c.Name == "phone" {
			sensitive = c.Sensitive
		}
	}
	require.True(t, sensitive, "phone 应被识别为敏感列")

	// 无域 editor 授权不能建草稿
	_, err = eng.AssistantDraftObjects(ctx, tenant, "stranger", dom.ID, conn.ID, []string{"supplier"})
	require.ErrorIs(t, err, ErrForbidden)

	objs, err := eng.AssistantDraftObjects(ctx, tenant, "owner", dom.ID, conn.ID, []string{"supplier"})
	require.NoError(t, err)
	require.Len(t, objs, 1)
	require.Equal(t, ObjectDraft, objs[0].Status)
	attrs, err := eng.repo.ListAttributes(ctx, tenant, objs[0].ID)
	require.NoError(t, err)
	require.Len(t, attrs, 3)

	// 属性草稿
	createdAttr, err := eng.AssistantDraftAttribute(ctx, tenant, "owner", &Attribute{
		ObjectID: objs[0].ID, Name: "等级", Type: AttrString,
	})
	require.NoError(t, err)
	require.NotEmpty(t, createdAttr.ID)

	// 同域内关系草稿
	other, err := eng.CreateObject(ctx, tenant, "owner", &Object{
		DomainID: dom.ID, Name: "采购订单", Status: ObjectDraft,
	})
	require.NoError(t, err)
	rel, err := eng.AssistantDraftRelation(ctx, tenant, "owner", &Relation{
		DomainID: dom.ID, Name: "供应商-采购订单", FromObjectID: objs[0].ID, ToObjectID: other.ID,
		ViaType: ViaForeignKey, ViaNote: "supplier.supplier_code → purchase_order.supplier_code",
	})
	require.NoError(t, err)
	require.Equal(t, ObjectDraft, rel.Status)

	// 跨域关系拒绝
	otherDom, err := eng.CreateDomain(ctx, tenant, "owner", &Domain{Name: "其他域", Status: StatusActive})
	require.NoError(t, err)
	foreign, err := eng.CreateObject(ctx, tenant, "owner", &Object{
		DomainID: otherDom.ID, Name: "外部对象", Status: ObjectDraft,
	})
	require.NoError(t, err)
	_, err = eng.AssistantDraftRelation(ctx, tenant, "owner", &Relation{
		DomainID: dom.ID, Name: "跨域", FromObjectID: objs[0].ID, ToObjectID: foreign.ID,
	})
	require.ErrorContains(t, err, "同一个业务域")

	// CQ 草稿
	cq, err := eng.AssistantDraftCQ(ctx, tenant, "owner", &CompetencyQuestion{
		DomainID: dom.ID, Question: "供应商的主联系人是谁？", Priority: "P1",
	})
	require.NoError(t, err)
	require.NotEmpty(t, cq.ID)

	// 校验只读
	blockers, err := eng.AssistantValidate(ctx, tenant, "owner", dom.ID)
	require.NoError(t, err)
	require.NotNil(t, blockers)
}

func TestAssistantDomainListScopesByGrant(t *testing.T) {
	ctx := context.Background()
	eng, _ := newTestEngineEnforce(t, true)
	const tenant = uint64(141)
	domA, err := eng.CreateDomain(ctx, tenant, "owner", &Domain{Name: "域A", Status: StatusActive})
	require.NoError(t, err)
	domB, err := eng.CreateDomain(ctx, tenant, "owner", &Domain{Name: "域B", Status: StatusActive})
	require.NoError(t, err)
	_, err = eng.CreateGrant(ctx, tenant, "owner", &Grant{
		DomainID: domB.ID, SubjectType: SubjectUser, SubjectID: "alice",
		SubjectName: "alice", Role: GrantViewer,
	})
	require.NoError(t, err)

	snap, err := eng.AssistantSnapshot(ctx, tenant, "alice", "")
	require.NoError(t, err)
	require.Len(t, snap.Domains, 1)
	require.Equal(t, domB.ID, snap.Domains[0].ID)

	// 无权域不能看
	_, err = eng.AssistantSnapshot(ctx, tenant, "alice", domA.ID)
	require.ErrorIs(t, err, ErrForbidden)
}
