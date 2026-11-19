package ontology

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/ontology/dbinspector"
)

// F3 关系候选推断：库不声明外键时（实测 9 个演示连接 FK 全为 0），
// `*_id`/`*_key` 命名约定仍能给出 N:1 候选；候选只进预览，采纳走独立
// 端点，写成 inferred 草稿关系（仅模型导航，不冒充声明外键）。
func candidatesTestSnapshot() []SnapshotTable {
	return []SnapshotTable{
		{
			Schema: "demo", Name: "customers",
			Columns: []dbinspector.ColumnSchema{
				{Name: "id", DataType: "bigint", ColumnType: "bigint", PrimaryKey: true},
				{Name: "name", DataType: "varchar", ColumnType: "varchar(128)"},
			},
		},
		{
			Schema: "demo", Name: "orders",
			Columns: []dbinspector.ColumnSchema{
				{Name: "id", DataType: "bigint", ColumnType: "bigint", PrimaryKey: true},
				{Name: "customer_id", DataType: "bigint", ColumnType: "bigint", Comment: "客户ID"},
				{Name: "contact_key", DataType: "bigint", ColumnType: "bigint"},
				{Name: "amount", DataType: "decimal", ColumnType: "decimal(10,2)"},
			},
		},
		{
			Schema: "demo", Name: "payments",
			Columns: []dbinspector.ColumnSchema{
				{Name: "id", DataType: "bigint", ColumnType: "bigint", PrimaryKey: true},
				{Name: "order_id", DataType: "bigint", ColumnType: "bigint", Comment: "订单ID"},
			},
		},
		{
			// 独立端点对 shipments→orders,且 order_id 无列注释:
			// 覆盖命名优先级的"已建模属性中文名"分支(orders→customers 对
			// 已被 customer_id 占用,contact_key 生成时即被配对去重)。
			Schema: "demo", Name: "shipments",
			Columns: []dbinspector.ColumnSchema{
				{Name: "id", DataType: "bigint", ColumnType: "bigint", PrimaryKey: true},
				{Name: "order_id", DataType: "bigint", ColumnType: "bigint"},
			},
		},
	}
}

func TestAutoDraftCandidatesInferredFromNaming(t *testing.T) {
	domain := &Domain{ID: "dom", TenantID: 7, Name: "销售域"}
	conn := autoDraftTestConn()
	existing := autoDraftExisting{attrs: map[string][]Attribute{}}

	plan, err := buildAutoDraftPlan(domain, conn, candidatesTestSnapshot(), nil, existing)
	require.NoError(t, err)
	// 无声明外键 → plan.Relations 为空，候选 2 条：orders.customer_id→customers.id、
	// orders.contact_key→customers(无单主键外无 id 列? customers 有 id 列) 、payments.order_id→orders.id
	require.Empty(t, plan.Relations)
	byPick := map[string]AutoDraftCandidateRelation{}
	for _, c := range plan.Candidates {
		byPick[c.SourceTable+"."+c.SourceColumn] = c
	}
	orderCust := byPick["orders.customer_id"]
	require.Equal(t, "customers", orderCust.TargetTable)
	require.Equal(t, "id", orderCust.TargetColumn)
	require.Equal(t, "Orders", orderCust.FromObject)
	require.Equal(t, "Customers", orderCust.ToObject)
	require.Equal(t, "N:1", orderCust.Cardinality)
	payOrder := byPick["payments.order_id"]
	require.Equal(t, "orders", payOrder.TargetTable)
	require.Equal(t, "id", payOrder.TargetColumn)
	require.NotEmpty(t, orderCust.Reason)
}

func TestAutoDraftCandidateApplyWritesInferredRelation(t *testing.T) {
	e, r := newTestEngine(t)
	ctx := context.Background()
	const tenant = uint64(7)
	const user = "editor"
	dom, err := e.CreateDomain(ctx, tenant, user, &Domain{Name: "销售域", Status: StatusActive})
	require.NoError(t, err)
	require.NoError(t, r.DB().Create(&Grant{ID: newID(), TenantID: tenant, DomainID: dom.ID, SubjectType: SubjectUser, SubjectID: user, Role: GrantEditor}).Error)
	conn := autoDraftTestConn()
	conn.TenantID = tenant
	snapshot, err := jsonMarshalSnapshot(candidatesTestSnapshot())
	require.NoError(t, err)
	conn.StructureSnapshot = snapshot
	require.NoError(t, r.CreateConnection(ctx, conn))

	plan, err := e.PreviewAutoDraft(ctx, tenant, user, dom.ID, AutoDraftRequest{ConnectionID: conn.ID})
	require.NoError(t, err)
	require.NotEmpty(t, plan.Candidates)

	// 端点对象未创建时，采纳被拒绝并提示先应用对象草稿
	custEarly := candidateBySource(t, plan, "orders.customer_id")
	_, err = e.ApplyAutoDraftCandidates(ctx, tenant, user, dom.ID, AutoDraftCandidateApplyRequest{
		ConnectionID: conn.ID, PlanHash: plan.PlanHash, Picks: []AutoDraftCandidateRelation{custEarly},
	})
	require.ErrorContains(t, err, "端点对象尚未创建")

	// 先应用对象草稿，端点存在后采纳候选
	_, err = e.ApplyAutoDraft(ctx, tenant, user, dom.ID, AutoDraftRequest{ConnectionID: conn.ID, PlanHash: plan.PlanHash})
	require.NoError(t, err)
	plan, err = e.PreviewAutoDraft(ctx, tenant, user, dom.ID, AutoDraftRequest{ConnectionID: conn.ID})
	require.NoError(t, err)
	cust := candidateBySource(t, plan, "orders.customer_id")
	created, err := e.ApplyAutoDraftCandidates(ctx, tenant, user, dom.ID, AutoDraftCandidateApplyRequest{
		ConnectionID: conn.ID, PlanHash: plan.PlanHash, Picks: []AutoDraftCandidateRelation{cust},
	})
	require.NoError(t, err)
	require.Equal(t, 1, created)

	rels, err := e.repo.ListRelations(ctx, tenant, dom.ID)
	require.NoError(t, err)
	require.Len(t, rels, 1)
	require.Equal(t, ViaInferred, rels[0].ViaType)
	require.Equal(t, ObjectDraft, rels[0].Status)
	require.Contains(t, rels[0].ViaNote, "命名约定推断")
	require.Equal(t, "Customers（客户ID）", rels[0].Name, "列注释进业务名,不回退机器列名")

	// 同端点已存在：已采纳的候选不再出现；其他端点对仍可出候选
	plan2, err := e.PreviewAutoDraft(ctx, tenant, user, dom.ID, AutoDraftRequest{ConnectionID: conn.ID})
	require.NoError(t, err)
	for _, c := range plan2.Candidates {
		require.NotEqual(t, "orders.customer_id", c.SourceTable+"."+c.SourceColumn, "已采纳端点对不再出候选")
	}
	require.NotEmpty(t, plan2.Candidates, "payments.order_id→orders 等其他端点对仍是候选")
	created, err = e.ApplyAutoDraftCandidates(ctx, tenant, user, dom.ID, AutoDraftCandidateApplyRequest{
		ConnectionID: conn.ID, PlanHash: plan2.PlanHash, Picks: []AutoDraftCandidateRelation{cust},
	})
	require.Error(t, err, "勾选项已不在预览中 → 要求重新预览")
	require.Zero(t, created)

	// planHash 过期 → 409 语义
	_, err = e.ApplyAutoDraftCandidates(ctx, tenant, user, dom.ID, AutoDraftCandidateApplyRequest{
		ConnectionID: conn.ID, PlanHash: "stale", Picks: []AutoDraftCandidateRelation{cust},
	})
	require.ErrorIs(t, err, ErrAutoDraftStale)
}

// 命名优先级（G 批次验收建议）:列注释 → 已建模属性的中文名 → 机器列名。
// 演示库列注释普遍为空,属性中文名让业务命名在无注释库上也可见。
func TestAutoDraftCandidateApplyNamingPriority(t *testing.T) {
	e, r := newTestEngine(t)
	ctx := context.Background()
	const tenant = uint64(7)
	const user = "editor"
	dom, err := e.CreateDomain(ctx, tenant, user, &Domain{Name: "命名域", Status: StatusActive})
	require.NoError(t, err)
	require.NoError(t, r.DB().Create(&Grant{ID: newID(), TenantID: tenant, DomainID: dom.ID, SubjectType: SubjectUser, SubjectID: user, Role: GrantEditor}).Error)
	conn := autoDraftTestConn()
	conn.TenantID = tenant
	snapshot, err := jsonMarshalSnapshot(candidatesTestSnapshot())
	require.NoError(t, err)
	conn.StructureSnapshot = snapshot
	require.NoError(t, r.CreateConnection(ctx, conn))

	plan, err := e.PreviewAutoDraft(ctx, tenant, user, dom.ID, AutoDraftRequest{ConnectionID: conn.ID})
	require.NoError(t, err)
	_, err = e.ApplyAutoDraft(ctx, tenant, user, dom.ID, AutoDraftRequest{ConnectionID: conn.ID, PlanHash: plan.PlanHash})
	require.NoError(t, err)

	// 自动草稿的属性名是机器名;模拟导入模型带的中文属性名。
	// customer_id 故意取与列注释不同的名字,验证注释优先。
	require.NoError(t, r.DB().Model(&Attribute{}).Where("tenant_id = ? AND bind LIKE ?", tenant, "%.customer_id").Update("name", "客户编号").Error)
	require.NoError(t, r.DB().Model(&Attribute{}).Where("tenant_id = ? AND bind LIKE ?", tenant, "%.shipments.order_id").Update("name", "运单关联订单").Error)

	plan, err = e.PreviewAutoDraft(ctx, tenant, user, dom.ID, AutoDraftRequest{ConnectionID: conn.ID})
	require.NoError(t, err)
	created, err := e.ApplyAutoDraftCandidates(ctx, tenant, user, dom.ID, AutoDraftCandidateApplyRequest{
		ConnectionID: conn.ID, PlanHash: plan.PlanHash,
		Picks: []AutoDraftCandidateRelation{
			candidateBySource(t, plan, "orders.customer_id"),
			candidateBySource(t, plan, "shipments.order_id"),
		},
	})
	require.NoError(t, err)
	require.Equal(t, 2, created)

	rels, err := e.repo.ListRelations(ctx, tenant, dom.ID)
	require.NoError(t, err)
	require.Len(t, rels, 2)
	nameByKey := map[string]string{}
	for _, rel := range rels {
		switch {
		case strings.Contains(rel.ViaNote, "orders.customer_id"):
			nameByKey["customer_id"] = rel.Name
		case strings.Contains(rel.ViaNote, "shipments.order_id"):
			nameByKey["shipments.order_id"] = rel.Name
		}
	}
	require.Equal(t, "Customers（客户ID）", nameByKey["customer_id"], "列注释优先于已建模属性名")
	require.Equal(t, "Orders（运单关联订单）", nameByKey["shipments.order_id"], "无注释落已建模属性中文名,不再裸用机器列名")
}

// 评审 P1：存量域的既有对象识别——TTL/Excel 导入的对象是中文名（订单），
// 表名是英文（orders），只按名字匹配会全部 action=create：重复建对象 +
// 候选关系因「端点未创建」永远无法采纳。按属性 Bind 中段（表名）识别。
func TestAutoDraftMatchesExistingObjectsByBind(t *testing.T) {
	domain := &Domain{ID: "dom", TenantID: 7, Name: "售后域"}
	conn := autoDraftTestConn()
	existing := autoDraftExisting{
		objects: []Object{{ID: "obj-orders", TenantID: 7, DomainID: "dom", Name: "订单", Status: StatusActive}},
		attrs: map[string][]Attribute{
			"obj-orders": {
				{ObjectID: "obj-orders", Name: "客户ID", Bind: "售后库.orders.customer_id"},
				{ObjectID: "obj-orders", Name: "金额", Bind: "售后库.orders.amount"},
			},
		},
	}

	plan, err := buildAutoDraftPlan(domain, conn, candidatesTestSnapshot(), nil, existing)
	require.NoError(t, err)
	byTable := map[string]AutoDraftObject{}
	for _, o := range plan.Objects {
		byTable[o.Table] = o
	}
	require.Equal(t, autoDraftActionKeep, byTable["orders"].Action, "orders 已由「订单」建模 → 复用不重建")
	require.Equal(t, "obj-orders", byTable["orders"].ObjectID)
	require.Equal(t, "订单", byTable["orders"].Name, "命中后沿用既有对象名")
	require.Equal(t, autoDraftActionNew, byTable["customers"].Action, "没有绑定证据的表仍建新对象")
	require.Equal(t, 1, countAutoDraftPlan(plan).ObjectsExisting)
	require.True(t, containsIssue(plan.Issues, "object_matched_by_bind"), "识别命中要给 warning 说明只补差量")
}

// 评审 P1 验收：存量中文域不应用对象草稿也能直接采纳候选，且命中中文属性名。
func TestAutoDraftCandidateAdoptOnExistingDomain(t *testing.T) {
	e, r := newTestEngine(t)
	ctx := context.Background()
	const tenant = uint64(7)
	const user = "editor"
	dom, err := e.CreateDomain(ctx, tenant, user, &Domain{Name: "售后存量域", Status: StatusActive})
	require.NoError(t, err)
	require.NoError(t, r.DB().Create(&Grant{ID: newID(), TenantID: tenant, DomainID: dom.ID, SubjectType: SubjectUser, SubjectID: user, Role: GrantEditor}).Error)
	conn := autoDraftTestConn()
	conn.TenantID = tenant
	snapshot, err := jsonMarshalSnapshot(candidatesTestSnapshot())
	require.NoError(t, err)
	conn.StructureSnapshot = snapshot
	require.NoError(t, r.CreateConnection(ctx, conn))

	// 存量对象：中文「订单」「客户」+ 中文属性名，Bind 指向各自表
	obj := Object{ID: newID(), TenantID: tenant, DomainID: dom.ID, Name: "订单", Status: StatusActive}
	require.NoError(t, r.CreateObject(ctx, &obj))
	require.NoError(t, r.CreateAttribute(ctx, &Attribute{ID: newID(), TenantID: tenant, ObjectID: obj.ID,
		Name: "客户ID", Type: "bigint", Bind: conn.Name + ".orders.customer_id"}))
	cust := Object{ID: newID(), TenantID: tenant, DomainID: dom.ID, Name: "客户", Status: StatusActive}
	require.NoError(t, r.CreateObject(ctx, &cust))
	require.NoError(t, r.CreateAttribute(ctx, &Attribute{ID: newID(), TenantID: tenant, ObjectID: cust.ID,
		Name: "客户名称", Type: "varchar", Bind: conn.Name + ".customers.name"}))

	plan, err := e.PreviewAutoDraft(ctx, tenant, user, dom.ID, AutoDraftRequest{ConnectionID: conn.ID})
	require.NoError(t, err)
	created, err := e.ApplyAutoDraftCandidates(ctx, tenant, user, dom.ID, AutoDraftCandidateApplyRequest{
		ConnectionID: conn.ID, PlanHash: plan.PlanHash,
		Picks: []AutoDraftCandidateRelation{candidateBySource(t, plan, "orders.customer_id")},
	})
	require.NoError(t, err, "端点对象已由 Bind 识别，候选可直接采纳，无需先应用对象草稿")
	require.Equal(t, 1, created)

	rels, err := e.repo.ListRelations(ctx, tenant, dom.ID)
	require.NoError(t, err)
	require.Len(t, rels, 1)
	require.Equal(t, "客户（客户ID）", rels[0].Name, "采纳命名=既有对象中文名×中文属性名")
}

// 评审 P2：重名且无列名可用时不再拼出 `Orders ()` / `Orders ( #2)`。
func TestUniqueAutoDraftRelationNameWithoutColumn(t *testing.T) {
	used := map[string]bool{}
	require.Equal(t, "Orders", uniqueAutoDraftRelationName("Orders", "", used))
	require.Equal(t, "Orders（2）", uniqueAutoDraftRelationName("Orders", "", used))
	require.Equal(t, "Orders（3）", uniqueAutoDraftRelationName("Orders", "", used))
}

func containsIssue(issues []AutoDraftIssue, code string) bool {
	for _, i := range issues {
		if i.Code == code {
			return true
		}
	}
	return false
}

func candidateBySource(t *testing.T, plan *AutoDraftPlan, key string) AutoDraftCandidateRelation {
	t.Helper()
	for _, c := range plan.Candidates {
		if c.SourceTable+"."+c.SourceColumn == key {
			return c
		}
	}
	t.Fatalf("candidate %s not found in plan", key)
	return AutoDraftCandidateRelation{}
}
