package ontology

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
)

// GraphRAG 社区层测试(community.go)。分层:
//   1. 算法层:手工构造 PublishedReadView,验证划分/确定性/跳过/预算;
//   2. 生命周期层:newTestEngine + 真实发布,验证构建/幂等/检索/授权裁剪/
//      跨引擎水合/LLM 升级 seam。

// communityManualView 算法层测试用的最小视图:只填算法读的字段。
func communityManualView(domains []Domain, objects []Object, relations []Relation) *PublishedReadView {
	v := &PublishedReadView{
		state:   &elementState{Objects: objects, Relations: relations},
		domains: make(map[string]Domain, len(domains)),
		objects: make(map[string]Object, len(objects)),
	}
	for _, d := range domains {
		v.domains[d.ID] = d
	}
	for _, o := range objects {
		v.objects[o.ID] = o
	}
	return v
}

func communityTriangleFixtures() ([]Domain, []Object, []Relation) {
	dom := Domain{ID: "dom-1", TenantID: 7, Name: "供应链域", Status: StatusActive}
	objects := make([]Object, 0, 6)
	relations := make([]Relation, 0, 6)
	// 两个三角形:客户/订单/商品 与 供应商/原料/仓库,之间无边。
	names := []string{"客户", "订单", "商品", "供应商", "原料", "仓库"}
	for i, n := range names {
		objects = append(objects, Object{
			ID: fmt.Sprintf("obj-%d", i), TenantID: 7, DomainID: dom.ID, Name: n,
			Description: n + "的主数据对象",
		})
	}
	tri := func(a, b, c int) {
		relations = append(relations,
			Relation{ID: fmt.Sprintf("rel-%d-%d", a, b), TenantID: 7, DomainID: dom.ID, Name: fmt.Sprintf("r%d%d", a, b),
				FromObjectID: objects[a].ID, ToObjectID: objects[b].ID, ViaType: ViaForeignKey, ViaNote: "t.f"},
			Relation{ID: fmt.Sprintf("rel-%d-%d", b, c), TenantID: 7, DomainID: dom.ID, Name: fmt.Sprintf("r%d%d", b, c),
				FromObjectID: objects[b].ID, ToObjectID: objects[c].ID, ViaType: ViaForeignKey, ViaNote: "t.f"},
			Relation{ID: fmt.Sprintf("rel-%d-%d", a, c), TenantID: 7, DomainID: dom.ID, Name: fmt.Sprintf("r%d%d", a, c),
				FromObjectID: objects[a].ID, ToObjectID: objects[c].ID, ViaType: ViaForeignKey, ViaNote: "t.f"},
		)
	}
	tri(0, 1, 2)
	tri(3, 4, 5)
	return []Domain{dom}, objects, relations
}

func TestCommunityTwoClusters(t *testing.T) {
	domains, objects, relations := communityTriangleFixtures()
	view := communityManualView(domains, objects, relations)
	clusters, q, skipped := buildDomainCommunities(view, "dom-1")
	require.Empty(t, skipped)
	require.Len(t, clusters, 2)
	for _, c := range clusters {
		require.Len(t, c.memberIDs, 3)
	}
	// 模块度:两个全连通三角形应显著高于 0.3。
	require.Greater(t, q, 0.3, "modularity=%v", q)
}

func TestCommunityDeterministic(t *testing.T) {
	domains, objects, relations := communityTriangleFixtures()
	view := communityManualView(domains, objects, relations)
	var first []communityCluster
	var firstQ float64
	for i := 0; i < 5; i++ {
		clusters, q, skipped := buildDomainCommunities(view, "dom-1")
		require.Empty(t, skipped)
		if i == 0 {
			first, firstQ = clusters, q
			continue
		}
		require.Equal(t, first, clusters, "run %d partition diverged", i)
		require.Equal(t, firstQ, q)
	}
}

func TestCommunitySkips(t *testing.T) {
	dom := Domain{ID: "dom-1", TenantID: 7, Name: "空域", Status: StatusActive}
	// 空域。
	view := communityManualView([]Domain{dom}, nil, nil)
	_, _, skipped := buildDomainCommunities(view, "dom-1")
	require.Contains(t, skipped, "无已发布对象")

	// 无关系边。
	objs := []Object{{ID: "obj-a", TenantID: 7, DomainID: dom.ID, Name: "孤儿"}}
	view = communityManualView([]Domain{dom}, objs, nil)
	_, _, skipped = buildDomainCommunities(view, "dom-1")
	require.Contains(t, skipped, "无对象间关系边")

	// 只有自环的关系同样视为无边。
	objs = []Object{
		{ID: "obj-a", TenantID: 7, DomainID: dom.ID, Name: "A"},
		{ID: "obj-b", TenantID: 7, DomainID: dom.ID, Name: "B"},
	}
	selfOnly := []Relation{{
		ID: "rel-self", TenantID: 7, DomainID: dom.ID, Name: "自环",
		FromObjectID: "obj-a", ToObjectID: "obj-a", ViaType: ViaForeignKey, ViaNote: "t.f",
	}}
	view = communityManualView([]Domain{dom}, objs, selfOnly)
	_, _, skipped = buildDomainCommunities(view, "dom-1")
	require.Contains(t, skipped, "无对象间关系边")

	// 规模门槛。
	old := communityTestMaxGraphNodes
	communityTestMaxGraphNodes = 3
	defer func() { communityTestMaxGraphNodes = old }()
	four := []Object{
		{ID: "obj-a", TenantID: 7, DomainID: dom.ID, Name: "A"},
		{ID: "obj-b", TenantID: 7, DomainID: dom.ID, Name: "B"},
		{ID: "obj-c", TenantID: 7, DomainID: dom.ID, Name: "C"},
		{ID: "obj-d", TenantID: 7, DomainID: dom.ID, Name: "D"},
	}
	edges := []Relation{{
		ID: "rel-1", TenantID: 7, DomainID: dom.ID, Name: "r",
		FromObjectID: "obj-a", ToObjectID: "obj-b", ViaType: ViaForeignKey, ViaNote: "t.f",
	}}
	view = communityManualView([]Domain{dom}, four, edges)
	_, _, skipped = buildDomainCommunities(view, "dom-1")
	require.Contains(t, skipped, "超过规模门槛")
}

func TestCommunityBudgetCap(t *testing.T) {
	old := communityTestMaxPerDomain
	communityTestMaxPerDomain = 1
	defer func() { communityTestMaxPerDomain = old }()
	domains, objects, relations := communityTriangleFixtures()
	view := communityManualView(domains, objects, relations)
	clusters, _, skipped := buildDomainCommunities(view, "dom-1")
	require.Empty(t, skipped)
	require.Len(t, clusters, 1, "预算截断后只保留规模最大的社区")
	require.Len(t, clusters[0].memberIDs, 3)
}

// communitySeedPublished 生命周期层夹具:两个域,域A=两个三角形(6 对象),
// 域B=1 个孤立对象(应被跳过)。发布并返回已加载视图。
func communitySeedPublished(t *testing.T, eng *Engine, tenant uint64) *PublishedReadView {
	t.Helper()
	ctx := context.Background()
	domA, err := eng.CreateDomain(ctx, tenant, "tester", &Domain{Name: "供应链域", Status: StatusActive})
	require.NoError(t, err)
	domB, err := eng.CreateDomain(ctx, tenant, "tester", &Domain{Name: "独立域", Status: StatusActive})
	require.NoError(t, err)
	names := []string{"客户", "订单", "商品", "供应商", "原料", "仓库"}
	ids := make([]string, 0, len(names))
	for _, n := range names {
		o, err := eng.CreateObject(ctx, tenant, "tester", &Object{DomainID: domA.ID, Name: n})
		require.NoError(t, err)
		ids = append(ids, o.ID)
	}
	tri := func(a, b, c int) {
		for _, pair := range [][2]int{{a, b}, {b, c}, {a, c}} {
			_, err := eng.CreateRelation(ctx, tenant, "tester", &Relation{
				DomainID: domA.ID, Name: fmt.Sprintf("r%d%d", pair[0], pair[1]),
				FromObjectID: ids[pair[0]], ToObjectID: ids[pair[1]],
				ViaType: ViaForeignKey, ViaNote: "销售主库.t.f",
			})
			require.NoError(t, err)
		}
	}
	tri(0, 1, 2)
	tri(3, 4, 5)
	_, err = eng.CreateObject(ctx, tenant, "tester", &Object{DomainID: domB.ID, Name: "孤立对象"})
	require.NoError(t, err)
	ver, err := eng.Publish(ctx, tenant, "tester", "v1")
	require.NoError(t, err)
	require.True(t, ver.Published, "blockers=%v", ver.Blockers)
	view, err := eng.LoadPublishedReadView(ctx, tenant, "")
	require.NoError(t, err)
	return view
}

func TestCommunityBuildIdempotentAndSearch(t *testing.T) {
	eng, _ := newTestEngine(t)
	const tenant = uint64(7)
	view := communitySeedPublished(t, eng, tenant)

	n, err := eng.BuildCommunitySummaries(context.Background(), tenant, view)
	require.NoError(t, err)
	require.Equal(t, 2, n, "两个三角形社区;孤立域被跳过")
	rows, err := eng.repo.ListCommunitySummaries(context.Background(), tenant, view.VersionID())
	require.NoError(t, err)
	require.Len(t, rows, 2)
	require.Equal(t, "供应链域", view.domains[rows[0].DomainID].Name)
	for _, row := range rows {
		require.Equal(t, communityModelExtractive, row.Model)
		require.Equal(t, 3, row.MemberCount)
		require.Contains(t, row.Summary, "内部关系")
	}
	firstSummary := rows[0].Summary

	// 幂等:同版本重建,行集合不变。
	n, err = eng.BuildCommunitySummaries(context.Background(), tenant, view)
	require.NoError(t, err)
	require.Equal(t, 2, n)
	rows2, err := eng.repo.ListCommunitySummaries(context.Background(), tenant, view.VersionID())
	require.NoError(t, err)
	require.Len(t, rows2, 2)
	require.Equal(t, firstSummary, rows2[0].Summary)

	// 检索:命中社区 Kind。
	hits, counts, _, err := eng.SearchPublishedViewDetailed(
		context.Background(), tenant, view, "客户 订单", "", 8, nil)
	require.NoError(t, err)
	communityCount := 0
	var communityHit *SearchHit
	for i := range hits {
		if hits[i].Kind == "社区" {
			communityCount++
			communityHit = &hits[i]
		}
	}
	require.Equal(t, counts["社区"], communityCount)
	require.NotNil(t, communityHit, "hits=%v", hits)
	require.Equal(t, "供应链域", communityHit.DomainName)
	require.Contains(t, communityHit.ElementID, "community:")
	require.Contains(t, communityHit.Detail, "客户")

	// 授权裁剪:scope 到无社区的其他域 → 无社区命中。
	hits, _, _, err = eng.SearchPublishedViewDetailed(
		context.Background(), tenant, view, "客户 订单", "", 8, []string{"独立域"})
	require.NoError(t, err)
	for _, h := range hits {
		require.NotEqual(t, "社区", h.Kind, "scope 外的社区不得命中")
	}
}

func TestCommunityHydrateAcrossEngine(t *testing.T) {
	eng, repo := newTestEngine(t)
	const tenant = uint64(7)
	view := communitySeedPublished(t, eng, tenant)
	_, err := eng.BuildCommunitySummaries(context.Background(), tenant, view)
	require.NoError(t, err)

	// 第二个引擎共享同一数据库(模拟进程重启):视图缓存为空,必须走水合路径。
	eng2 := &Engine{cfg: eng.cfg, repo: repo, publishedViews: newPublishedViewCache()}
	view2, err := eng2.LoadPublishedReadView(context.Background(), tenant, "")
	require.NoError(t, err)
	hits, _, _, err := eng2.SearchPublishedViewDetailed(
		context.Background(), tenant, view2, "客户 订单", "", 8, nil)
	require.NoError(t, err)
	found := false
	for _, h := range hits {
		if h.Kind == "社区" {
			found = true
		}
	}
	require.True(t, found, "水合路径应命中社区")
}

type fakeCommunitySummarizer struct {
	model string
	fail  bool
	calls int
}

func (f *fakeCommunitySummarizer) Model() string { return f.model }

func (f *fakeCommunitySummarizer) SummarizeCommunity(_ context.Context, req CommunitySummaryRequest) (string, error) {
	f.calls++
	if f.fail {
		return "", fmt.Errorf("LLM 不可用")
	}
	return "LLM 摘要·" + req.DomainName + "·" + req.Members[0].Name, nil
}

func TestCommunityLLMUpgrade(t *testing.T) {
	eng, _ := newTestEngine(t)
	const tenant = uint64(7)
	view := communitySeedPublished(t, eng, tenant)
	_, err := eng.BuildCommunitySummaries(context.Background(), tenant, view)
	require.NoError(t, err)
	rows, err := eng.repo.ListCommunitySummaries(context.Background(), tenant, view.VersionID())
	require.NoError(t, err)

	fake := &fakeCommunitySummarizer{model: "fake-llm"}
	eng.SetCommunitySummarizer(fake)
	eng.upgradeCommunitySummaries(context.Background(), tenant, view, view.communities, rows)

	rows2, err := eng.repo.ListCommunitySummaries(context.Background(), tenant, view.VersionID())
	require.NoError(t, err)
	require.Len(t, rows2, 2)
	require.Equal(t, 2, fake.calls)
	for _, row := range rows2 {
		require.Equal(t, "fake-llm", row.Model)
		require.Contains(t, row.Summary, "LLM 摘要")
	}

	// 失败路径:保留 extractive,不 panic,不产生半升级状态。
	eng3, _ := newTestEngine(t)
	view3 := communitySeedPublished(t, eng3, 8)
	_, err = eng3.BuildCommunitySummaries(context.Background(), 8, view3)
	require.NoError(t, err)
	rows3, err := eng3.repo.ListCommunitySummaries(context.Background(), 8, view3.VersionID())
	require.NoError(t, err)
	failing := &fakeCommunitySummarizer{model: "bad-llm", fail: true}
	eng3.SetCommunitySummarizer(failing)
	eng3.upgradeCommunitySummaries(context.Background(), 8, view3, view3.communities, rows3)
	rows4, err := eng3.repo.ListCommunitySummaries(context.Background(), 8, view3.VersionID())
	require.NoError(t, err)
	for _, row := range rows4 {
		require.Equal(t, communityModelExtractive, row.Model)
	}
}

// TestCommunityPublishHookBuildsAndSearchHits 发布钩子构建:发布完成后行即
// 存在(写上下文构建),检索只水合并命中;检索路径本身零写入(由
// TestPublishedReadsDoNotWriteWorkspace 守卫,水合只有 SELECT)。
func TestCommunityPublishHookBuildsAndSearchHits(t *testing.T) {
	eng, _ := newTestEngine(t)
	const tenant = uint64(7)
	view := communitySeedPublished(t, eng, tenant)
	// 发布钩子已构建:无需任何显式动作。
	rows, err := eng.repo.ListCommunitySummaries(context.Background(), tenant, view.VersionID())
	require.NoError(t, err)
	require.Len(t, rows, 2, "发布后社区行即存在")

	hits, _, _, err := eng.SearchPublishedViewDetailed(
		context.Background(), tenant, view, "客户 订单", "", 8, nil)
	require.NoError(t, err)
	found := false
	for _, h := range hits {
		if h.Kind == "社区" {
			found = true
		}
	}
	require.True(t, found, "发布后检索应命中社区")
}

// TestCommunitySearchWithoutBuildDegrades 无行时检索安静降级:
// 不报错、无社区命中、且不产生任何写入(无行→只记日志)。
func TestCommunitySearchWithoutBuildDegrades(t *testing.T) {
	eng, _ := newTestEngine(t)
	const tenant = uint64(7)
	view := communitySeedPublished(t, eng, tenant)
	require.NoError(t, eng.repo.ReplaceCommunitySummaries(
		context.Background(), tenant, view.VersionID(), nil))
	// 视图缓存里可能已有水合文档:构造新引擎强制冷加载(模拟重启后无行)。
	eng2 := &Engine{cfg: eng.cfg, repo: eng.repo, publishedViews: newPublishedViewCache()}
	view2, err := eng2.LoadPublishedReadView(context.Background(), tenant, "")
	require.NoError(t, err)
	hits, _, _, err := eng2.SearchPublishedViewDetailed(
		context.Background(), tenant, view2, "客户 订单", "", 8, nil)
	require.NoError(t, err)
	for _, h := range hits {
		require.NotEqual(t, "社区", h.Kind, "无行时不得有社区命中")
	}
	rows, err := eng2.repo.ListCommunitySummaries(context.Background(), tenant, view2.VersionID())
	require.NoError(t, err)
	require.Len(t, rows, 0, "检索路径不得写入(构建只在发布/重建)")
}
