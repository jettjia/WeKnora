package ontology

// 治理审计与批次收尾功能的单元测试:脱敏候选启发式、对齐与合并、知识缺口、
// 版本对比(含旧快照兼容)、域包导入导出往返、TTL 导入解析、提案评论、
// 角色主体授权、KB 词频抽取、图谱端点、纯函数(pascal/extractKeywords/PII)。

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/types"
)

func TestMaskCandidatesHeuristics(t *testing.T) {
	ctx := context.Background()
	eng, _ := newTestEngine(t)
	const tenant = uint64(9)
	const user = "tester"

	dom, err := eng.CreateDomain(ctx, tenant, user, &Domain{Name: "客户域", Status: StatusActive})
	require.NoError(t, err)
	obj, err := eng.CreateObject(ctx, tenant, user, &Object{DomainID: dom.ID, Name: "客户"})
	require.NoError(t, err)
	mk := func(name, bind string) {
		_, err := eng.CreateAttribute(ctx, tenant, user, &Attribute{ObjectID: obj.ID, Name: name, Bind: bind})
		require.NoError(t, err)
	}
	mk("手机号", "crm.customer.phone")
	mk("身份证号", "crm.customer.idcard")
	mk("订单金额", "crm.customer.amount") // 非 PII
	mk("邮箱", "crm.customer.email")
	mk("已脱敏手机", "") // 名字含「手机」但先设 mask
	attrs, _ := eng.repo.ListAttributes(ctx, tenant, obj.ID)
	for i := range attrs {
		if attrs[i].Name == "已脱敏手机" {
			attrs[i].Mask = MaskMask
			_, _ = eng.UpdateAttribute(ctx, tenant, user, &attrs[i])
		}
	}

	cands, err := eng.MaskCandidates(ctx, tenant)
	require.NoError(t, err)
	got := map[string]string{}
	for _, c := range cands {
		got[c.AttrName] = c.Suggest
	}
	require.Equal(t, MaskMask, got["手机号"])
	require.Equal(t, MaskHash, got["身份证号"])
	require.Equal(t, MaskMask, got["邮箱"])
	require.NotContains(t, got, "订单金额")
	require.NotContains(t, got, "已脱敏手机")

	// PII 纯函数边界:table_name 不误报,真实姓名命中
	level, _ := matchPII("table_name", "", "")
	require.Empty(t, level)
	level, _ = matchPII("real_name", "", "")
	require.Equal(t, MaskMask, level)
}

// An email table's metadata columns are not email addresses. The old keyword
// "email"/"邮件" matched every column and produced ten false candidates,
// including date, size, status and backup_timepoint_id.
func TestMaskPIIHeuristicsIgnoreEmailTableMetadata(t *testing.T) {
	for _, tc := range []struct{ name, bind string }{
		{"邮件 ID", "灾备演示库.email.id"},
		{"邮件主题", "灾备演示库.email.email_subject"},
		{"邮件日期", "灾备演示库.email.email_date"},
		{"邮件大小", "灾备演示库.email.email_size"},
		{"邮件状态", "灾备演示库.email.email_status"},
		{"是否重要", "灾备演示库.email.is_important"},
		{"所属时间点ID", "灾备演示库.email.backup_timepoint_id"},
		{"邮箱数量", "灾备演示库.exchange_server.mailbox_count"},
		{"服务器地址", "灾备演示库.recovery_server.server_address"},
	} {
		level, _ := matchPII(tc.name, "", tc.bind)
		require.Empty(t, level, "%s must not be classified as PII", tc.name)
	}

	for _, tc := range []struct{ name, bind string }{
		{"邮箱", "crm.customer.email"},
		{"邮箱名称", "灾备演示库.email.mailbox_name"},
		{"发件人", "灾备演示库.email.email_sender"},
		{"家庭住址", "crm.customer.home_address"},
	} {
		level, _ := matchPII(tc.name, "", tc.bind)
		require.Equal(t, MaskMask, level, "%s must remain a mask candidate", tc.name)
	}
}

func TestUnmaskedPIIAttributeIsBlockedUntilMasked(t *testing.T) {
	unmasked := []Attribute{{Name: "姓名", Bind: "crm.customer.name"}}
	attr, blocked := unmaskedPIIAttribute(unmasked)
	require.True(t, blocked)
	require.Equal(t, "姓名", attr.Name)

	masked := []Attribute{{Name: "姓名", Bind: "crm.customer.name", Mask: MaskMask}}
	_, blocked = unmaskedPIIAttribute(masked)
	require.False(t, blocked, "an explicit mask must pass the read guard")

	metadata := []Attribute{{Name: "邮箱数量", Bind: "crm.customer.mailbox_count"}}
	_, blocked = unmaskedPIIAttribute(metadata)
	require.False(t, blocked, "metadata-shaped fields are not PII")
}

func TestAlignmentAndMerge(t *testing.T) {
	ctx := context.Background()
	eng, _ := newTestEngine(t)
	const tenant = uint64(9)
	const user = "tester"

	dom, _ := eng.CreateDomain(ctx, tenant, user, &Domain{Name: "商品域", Status: StatusActive})
	a, _ := eng.CreateObject(ctx, tenant, user, &Object{DomainID: dom.ID, Name: "商品"})
	b, _ := eng.CreateObject(ctx, tenant, user, &Object{DomainID: dom.ID, Name: "商品信息"})
	c, _ := eng.CreateObject(ctx, tenant, user, &Object{DomainID: dom.ID, Name: "订单"})
	// 同源绑定:a/b 都绑定同一字段
	for _, o := range []*Object{a, b} {
		_, err := eng.CreateAttribute(ctx, tenant, user, &Attribute{
			ObjectID: o.ID, Name: "商品编号", Bind: "erp.product.item_no", Required: true,
		})
		require.NoError(t, err)
	}
	// c 挂关系到 a(合并后应指向 b 的保留者)
	_, err := eng.CreateRelation(ctx, tenant, user, &Relation{
		DomainID: dom.ID, Name: "包含", FromObjectID: c.ID, ToObjectID: b.ID,
		ViaType: ViaForeignKey, ViaNote: "order.item_no",
	})
	require.NoError(t, err)

	cands, err := eng.AlignmentCandidates(ctx, tenant)
	require.NoError(t, err)
	require.NotEmpty(t, cands)
	// 找到 b 的候选
	var pair *AlignmentCandidate
	for i := range cands {
		if cands[i].MergeID == b.ID || cands[i].KeepID == b.ID {
			pair = &cands[i]
		}
	}
	require.NotNil(t, pair, "商品/商品信息 应出现在候选里")
	// 合并:保留 a,并入 b
	kept, err := eng.MergeObjects(ctx, tenant, user, a.ID, b.ID)
	require.NoError(t, err)
	require.Equal(t, a.ID, kept.ID)
	// b 的关系端点迁移到 a
	rels, _ := eng.repo.ListRelations(ctx, tenant, dom.ID)
	found := false
	for _, r := range rels {
		if r.Name == "包含" {
			found = true
			require.Equal(t, a.ID, r.ToObjectID)
		}
	}
	require.True(t, found)
	// b 已删除
	gone, err := eng.repo.GetObject(ctx, tenant, b.ID)
	require.Error(t, err)
	require.Nil(t, gone)
	// 变更记录:合并落草稿区
	changes, _ := eng.repo.ListChanges(ctx, tenant, dom.ID, ChangePending)
	merged := false
	for _, ch := range changes {
		if ch.Op == "合并" {
			merged = true
		}
	}
	require.True(t, merged)
}

func TestKnowledgeGaps(t *testing.T) {
	ctx := context.Background()
	eng, _ := newTestEngine(t)
	const tenant = uint64(9)
	const user = "tester"

	dom, _ := eng.CreateDomain(ctx, tenant, user, &Domain{Name: "缺口域", Status: StatusActive})
	obj, _ := eng.CreateObject(ctx, tenant, user, &Object{DomainID: dom.ID, Name: "裸对象"})
	_, _ = eng.CreateObject(ctx, tenant, user, &Object{DomainID: dom.ID, Name: "孤立对象"}) // 制造孤岛场景
	_, err := eng.CreateAttribute(ctx, tenant, user, &Attribute{
		ObjectID: obj.ID, Name: "手机号", Bind: "crm.c.phone", Required: false,
	})
	require.NoError(t, err)
	_, _ = eng.CreateCQ(ctx, tenant, user, &CompetencyQuestion{DomainID: dom.ID, Question: "不命中的问题"})

	gaps, err := eng.KnowledgeGaps(ctx, tenant)
	require.NoError(t, err)
	kinds := map[string]bool{}
	for _, g := range gaps {
		kinds[g.Kind] = true
	}
	require.True(t, kinds["能力问题·未可答"], "CQ 不可答应产生缺口")
	// 无属性对象/孤岛对象
	require.True(t, kinds["关系·孤岛对象"])
	// 脱敏缺口:手机号绑定未脱敏
	require.True(t, kinds["脱敏·疑似敏感未脱敏"])
	// 严重度排序:第一条应为 high
	if len(gaps) > 0 {
		require.Equal(t, "high", gaps[0].Severity)
	}
}

func TestVersionCompareAndSnapshotAttributes(t *testing.T) {
	ctx := context.Background()
	eng, _ := newTestEngine(t)
	const tenant = uint64(9)
	const user = "tester"

	dom, _ := eng.CreateDomain(ctx, tenant, user, &Domain{Name: "对比域", Status: StatusActive})
	obj, _ := eng.CreateObject(ctx, tenant, user, &Object{DomainID: dom.ID, Name: "客户"})
	_, err := eng.CreateAttribute(ctx, tenant, user, &Attribute{
		ObjectID: obj.ID, Name: "客户名", Bind: "crm.customer.name", Required: true,
	})
	require.NoError(t, err)
	v1, err := eng.Publish(ctx, tenant, user, "first")
	require.NoError(t, err)
	require.True(t, v1.Published)

	// 新增对象 → v2
	_, err = eng.CreateObject(ctx, tenant, user, &Object{DomainID: dom.ID, Name: "联系人"})
	require.NoError(t, err)
	v2, err := eng.Publish(ctx, tenant, user, "add contact")
	require.NoError(t, err)
	require.True(t, v2.Published)

	versions, _ := eng.repo.ListVersions(ctx, tenant)
	var oldV, newV Version
	for _, v := range versions {
		if v.Version == "v1.0.0" {
			oldV = v
		}
		if v.Version == "v1.1.0" {
			newV = v
		}
	}
	diff, err := eng.CompareVersions(ctx, tenant, oldV.ID, newV.ID)
	require.NoError(t, err)
	require.Equal(t, "v1.0.0", diff.FromVersion)
	require.Equal(t, "v1.1.0", diff.ToVersion)
	require.Contains(t, diff.Objects.Added, "联系人")
	require.Empty(t, diff.Objects.Removed)
	// 新快照包含属性 → 属性对比可用且无变化
	require.Len(t, diff.Attributes.Added, 0)
}

func TestExportImportRoundTrip(t *testing.T) {
	ctx := context.Background()
	eng, _ := newTestEngine(t)
	const tenant = uint64(9)
	const user = "tester"

	dom, _ := eng.CreateDomain(ctx, tenant, user, &Domain{Name: "导出域", Status: StatusActive})
	obj, _ := eng.CreateObject(ctx, tenant, user, &Object{DomainID: dom.ID, Name: "订单"})
	_, err := eng.CreateAttribute(ctx, tenant, user, &Attribute{
		ObjectID: obj.ID, Name: "订单号", Bind: "oms.order.order_no", Required: true,
	})
	require.NoError(t, err)
	_, err = eng.CreateVocabulary(ctx, tenant, user, &Vocabulary{DomainID: dom.ID, Name: "订单状态"}, []string{"待支付", "已付款"})
	require.NoError(t, err)

	pkg, err := eng.ExportDomain(ctx, tenant, dom.ID)
	require.NoError(t, err)
	require.Equal(t, "weknora-ontology-package/1", pkg.Format)
	require.Len(t, pkg.Objects, 1)
	require.Len(t, pkg.Attributes, 1)
	raw, err := json.Marshal(pkg)
	require.NoError(t, err)

	// 导入到新域(预览 → 应用)
	dom2, _ := eng.CreateDomain(ctx, tenant, user, &Domain{Name: "导入目标域", Status: StatusActive})
	prev, err := eng.PreviewImport(ctx, tenant, dom2.ID, "package", string(raw))
	require.NoError(t, err)
	require.Equal(t, 1, prev.Objects.New)
	apply, err := eng.ApplyImport(ctx, tenant, user, dom2.ID, "package", string(raw), "")
	require.NoError(t, err)
	require.Equal(t, 1, apply.Objects.New)
	require.Equal(t, 1, apply.Attributes.New)
	// 导入的对象是草稿
	objs, _ := eng.repo.ListObjects(ctx, tenant, dom2.ID)
	require.Len(t, objs, 1)
	require.Equal(t, ObjectDraft, objs[0].Status)
	attrs, _ := eng.repo.ListAttributes(ctx, tenant, objs[0].ID)
	require.Len(t, attrs, 1)
	require.Equal(t, "oms.order.order_no", attrs[0].Bind)
	// 词表也导入
	vocabs, _ := eng.repo.ListVocabularies(ctx, tenant, dom2.ID)
	require.Len(t, vocabs, 1)
	terms, _ := eng.repo.ListTerms(ctx, tenant, vocabs[0].ID)
	require.Len(t, terms, 2)
	// origin=import 落草稿区
	changes, _ := eng.repo.ListChanges(ctx, tenant, dom2.ID, ChangePending)
	imported := false
	for _, ch := range changes {
		if ch.Origin == OriginImport {
			imported = true
		}
	}
	require.True(t, imported)
}

func TestTTLImport(t *testing.T) {
	ctx := context.Background()
	eng, _ := newTestEngine(t)
	const tenant = uint64(9)
	const user = "tester"
	dom, _ := eng.CreateDomain(ctx, tenant, user, &Domain{Name: "TTL域", Status: StatusActive})

	ttl := "@prefix kg: <http://weknora.dev/kg#> .\n" +
		"@prefix owl: <http://www.w3.org/2002/07/owl#> .\n" +
		"@prefix xsd: <http://www.w3.org/2001/XMLSchema#> .\n" +
		"@prefix rdfs: <http://www.w3.org/2000/01/rdf-schema#> .\n\n" +
		"kg:domain-TTL域 a kg:Domain ; rdfs:label \"TTL域\" ; rdfs:comment \"\" .\n\n" +
		"kg:Customer a owl:Class ; rdfs:label \"客户\" ; rdfs:comment \"购买方\" .\n" +
		"kg:Order a owl:Class ; rdfs:label \"订单\" .\n" +
		"kg:customerName a owl:DatatypeProperty ; rdfs:label \"客户名称\" ; rdfs:domain kg:Customer ; rdfs:range xsd:string .\n" +
		"kg:places a owl:ObjectProperty ; rdfs:label \"下单\" ; rdfs:domain kg:Customer ; rdfs:range kg:Order .\n"

	prev, err := eng.PreviewImport(ctx, tenant, dom.ID, "ttl", ttl)
	require.NoError(t, err)
	require.Equal(t, 2, prev.Objects.New)
	apply, err := eng.ApplyImport(ctx, tenant, user, dom.ID, "ttl", ttl, "")
	require.NoError(t, err)
	require.Equal(t, 2, apply.Objects.New)
	require.Equal(t, 1, apply.Attributes.New)
	require.Equal(t, 1, apply.Relations.New)
	objs, _ := eng.repo.ListObjects(ctx, tenant, dom.ID)
	names := map[string]bool{}
	for _, o := range objs {
		names[o.Name] = true
	}
	require.True(t, names["客户"])
	require.True(t, names["订单"])
}

func TestProposalComments(t *testing.T) {
	ctx := context.Background()
	eng, _ := newTestEngine(t)
	const tenant = uint64(9)
	const user = "tester"
	dom, _ := eng.CreateDomain(ctx, tenant, user, &Domain{Name: "评论域", Status: StatusActive})
	_, err := eng.CreateObject(ctx, tenant, user, &Object{DomainID: dom.ID, Name: "商品"})
	require.NoError(t, err)
	p, err := eng.SubmitProposal(ctx, tenant, user, "首个提案")
	require.NoError(t, err)

	cm, err := eng.AddProposalComment(ctx, tenant, user, p.ID, "属性绑定还没补齐,请先补")
	require.NoError(t, err)
	require.Equal(t, "属性绑定还没补齐,请先补", cm.Content)
	list, err := eng.repo.ListProposalComments(ctx, tenant, p.ID)
	require.NoError(t, err)
	require.Len(t, list, 1)
	_, err = eng.AddProposalComment(ctx, tenant, user, p.ID, "  ")
	require.Error(t, err)
}

func TestGraphAndRoleGrant(t *testing.T) {
	ctx := context.Background()
	eng, _ := newTestEngine(t)
	const tenant = uint64(9)
	const user = "tester"
	dom, _ := eng.CreateDomain(ctx, tenant, user, &Domain{Name: "图谱域", Status: StatusActive})
	a, _ := eng.CreateObject(ctx, tenant, user, &Object{DomainID: dom.ID, Name: "客户"})
	b, _ := eng.CreateObject(ctx, tenant, user, &Object{DomainID: dom.ID, Name: "订单"})
	_, err := eng.CreateAttribute(ctx, tenant, user, &Attribute{ObjectID: a.ID, Name: "客户名", Bind: "crm.c.name"})
	require.NoError(t, err)
	_, err = eng.CreateRelation(ctx, tenant, user, &Relation{
		DomainID: dom.ID, Name: "下单", FromObjectID: a.ID, ToObjectID: b.ID,
		ViaType: ViaForeignKey, ViaNote: "order.customer_id",
	})
	require.NoError(t, err)

	g, err := eng.DomainGraph(ctx, tenant, dom.ID)
	require.NoError(t, err)
	require.Len(t, g.Nodes, 2)
	require.Len(t, g.Edges, 1)
	nodeAttrs := map[string]int{}
	for _, n := range g.Nodes {
		nodeAttrs[n.Name] = n.AttrCount
	}
	require.Equal(t, 1, nodeAttrs["客户"])

	// 角色主体授权:contributor 平台角色 → viewer 域角色
	require.NoError(t, eng.repo.CreateGrant(ctx, &Grant{
		ID: newID(), TenantID: tenant, DomainID: dom.ID,
		SubjectType: SubjectRole, SubjectID: "viewer", Role: GrantViewer,
	}))
	role, err := eng.domainRoleFor(ctx, tenant, "someone", false, dom.ID)
	require.NoError(t, err)
	require.Equal(t, GrantViewer, role)
}

func TestExtractKeywords(t *testing.T) {
	kws := extractKeywords("Q3 销售报表 orders overview 销售报表")
	require.Contains(t, kws, "q3")
	require.Contains(t, kws, "报表")
	require.NotContains(t, kws, "销售报") // 分词按连续中文段,「报表」来自第二段? 实际「销售报表」是连续段,会有 销/售/报/表 bigrams
}

func TestPascalCamelI18n(t *testing.T) {
	require.Equal(t, "TradeOrder", pascal("trade_order"))
	// 中文直接透传(IRI 本地名允许非 ASCII;与 ProjectTTL 现状一致)
	require.Equal(t, "订单编号", camel("订单编号"))
	require.Equal(t, "orderNo", camel("order no"))
}

// §5.3 选表建模:勾选需要的表才生成对象(销售域只挑销售订单/客户,不是全部表)。
func TestAiDraftTableSelection(t *testing.T) {
	ctx := context.Background()
	eng, _ := newTestEngine(t)
	const tenant = uint64(21)
	const user = "tester"

	dom, _ := eng.CreateDomain(ctx, tenant, user, &Domain{Name: "销售域", Status: StatusActive})
	conn := &Connection{ID: newID(), TenantID: tenant, Name: "销售主库", Kind: "db", DBType: "mysql", Database: "sales",
		StructureSnapshot: types.JSON(`[{"schema":"sales","name":"sales_order","columns":[{"name":"order_no"},{"name":"amount"}]},{"schema":"sales","name":"customer","columns":[{"name":"cust_name"}]},{"schema":"sales","name":"goods","columns":[{"name":"sku"}]}]`)}
	require.NoError(t, eng.repo.CreateConnection(ctx, conn))

	// 只勾 sales_order + customer → goods 不建对象
	created, err := eng.AiDraft(ctx, tenant, user, dom.ID, conn.ID, []string{"sales_order", "customer"})
	require.NoError(t, err)
	require.Len(t, created, 2)
	objs, _ := eng.repo.ListObjects(ctx, tenant, dom.ID)
	names := map[string]bool{}
	for _, o := range objs {
		names[o.Name] = true
		attrs, _ := eng.repo.ListAttributes(ctx, tenant, o.ID)
		require.NotEmpty(t, attrs, "选表建模应带属性绑定建议")
		for _, a := range attrs {
			require.NotEmpty(t, a.Bind)
		}
	}
	require.True(t, names["SalesOrder"], "sales_order → SalesOrder")
	require.True(t, names["Customer"])
	require.False(t, names["Goods"], "未勾选的表不应建对象")

	// 自动归纳(空 tables)已按用户拍板移除 → 明确拒绝
	_, err = eng.AiDraft(ctx, tenant, user, dom.ID, conn.ID, nil)
	require.ErrorContains(t, err, "自动归纳已移除")
}
