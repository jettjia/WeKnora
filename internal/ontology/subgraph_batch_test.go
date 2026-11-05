package ontology

// TASK-2 回归:正常本域已发布图的分层批量查询必须与旧逐节点 BFS 输出一致,
// 且查询次数不随节点数增长。异常端点的过滤语义由 subgraph_scope_test.go 单独断言。

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// legacyGetSubgraphScoped 是修复前的逐节点 BFS,仅用于正常本域图的等价性断言。
func legacyGetSubgraphScoped(ctx context.Context, e *Engine, tenantID uint64, centerObject string, maxDepth int, domainIDs []string) (*Subgraph, error) {
	if maxDepth <= 0 || maxDepth > 5 {
		maxDepth = 2
	}
	domains, err := e.repo.ListDomains(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	if len(domainIDs) > 0 {
		domains = filterDomainsByNameOrID(domains, domainIDs)
	}
	var centerObj *Object
	var centerDomain *Domain
	for i := range domains {
		d := &domains[i]
		objs, _ := e.repo.ListObjects(ctx, tenantID, d.ID)
		for j := range objs {
			o := &objs[j]
			if o.Status == ObjectPublished && (o.Name == centerObject || o.ID == centerObject) {
				centerObj = o
				centerDomain = d
				break
			}
		}
		if centerObj != nil {
			break
		}
	}
	if centerObj == nil {
		return nil, fmt.Errorf("未找到已发布的对象: %s", centerObject)
	}
	nodes := []SubgraphNode{}
	edges := []SubgraphEdge{}
	visited := map[string]bool{centerObj.ID: true}
	addedEdges := map[string]bool{}
	queue := []struct {
		obj   *Object
		dom   *Domain
		depth int
	}{{centerObj, centerDomain, 0}}
	centerAttrs, _ := e.repo.ListAttributes(ctx, tenantID, centerObj.ID)
	hitAttrs := make([]HitAttr, 0, len(centerAttrs))
	for _, a := range centerAttrs {
		hitAttrs = append(hitAttrs, HitAttr{Name: a.Name, Type: a.Type, Required: a.Required, Bind: a.Bind, Mask: a.Mask})
	}
	nodes = append(nodes, SubgraphNode{Kind: "对象", ID: centerObj.ID, Name: centerObj.Name,
		DomainID: centerDomain.ID, DomainName: centerDomain.Name, Attributes: hitAttrs, Depth: 0})
	actualDepth := 0
	for len(queue) > 0 {
		curr := queue[0]
		queue = queue[1:]
		if curr.depth >= maxDepth {
			continue
		}
		rels, _ := e.repo.ListRelations(ctx, tenantID, curr.dom.ID)
		for _, rel := range rels {
			if rel.Status != ObjectPublished {
				continue
			}
			var neighborID string
			if rel.FromObjectID == curr.obj.ID {
				neighborID = rel.ToObjectID
			} else if rel.ToObjectID == curr.obj.ID {
				neighborID = rel.FromObjectID
			} else {
				continue
			}
			if addedEdges[rel.ID] {
				continue
			}
			addedEdges[rel.ID] = true
			edges = append(edges, SubgraphEdge{From: curr.obj.ID, To: neighborID, Relation: rel.Name})
			if visited[neighborID] {
				continue
			}
			neighborObj, err := e.repo.GetObject(ctx, tenantID, neighborID)
			if err != nil || neighborObj.Status != ObjectPublished {
				continue
			}
			visited[neighborID] = true
			neighborAttrs, _ := e.repo.ListAttributes(ctx, tenantID, neighborID)
			nHitAttrs := make([]HitAttr, 0, len(neighborAttrs))
			for _, a := range neighborAttrs {
				nHitAttrs = append(nHitAttrs, HitAttr{Name: a.Name, Type: a.Type, Required: a.Required, Bind: a.Bind, Mask: a.Mask})
			}
			nodes = append(nodes, SubgraphNode{Kind: "对象", ID: neighborID, Name: neighborObj.Name,
				DomainID: curr.dom.ID, DomainName: curr.dom.Name, Attributes: nHitAttrs, Depth: curr.depth + 1})
			queue = append(queue, struct {
				obj   *Object
				dom   *Domain
				depth int
			}{neighborObj, curr.dom, curr.depth + 1})
			if curr.depth+1 > actualDepth {
				actualDepth = curr.depth + 1
			}
		}
	}
	return &Subgraph{Center: centerObj.Name, Nodes: nodes, Edges: edges, Depth: actualDepth}, nil
}

func TestGetSubgraphBatchEquivalent(t *testing.T) {
	ctx := context.Background()
	eng, _ := newTestEngine(t)
	const tenant = uint64(97)
	const user = "tester"
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	tick := 0
	stamp := func() time.Time { tick++; return base.Add(time.Duration(tick) * time.Second) }

	dom, err := eng.CreateDomain(ctx, tenant, user, &Domain{Name: "批量域", Status: StatusActive, CreatedAt: stamp()})
	require.NoError(t, err)

	mkObj := func(name, status string) *Object {
		o, err := eng.CreateObject(ctx, tenant, user, &Object{DomainID: dom.ID, Name: name, Status: status, CreatedAt: stamp()})
		require.NoError(t, err)
		for i, order := range []int{2, 0, 1, 1} {
			_, err = eng.CreateAttribute(ctx, tenant, user, &Attribute{
				ObjectID: o.ID, Name: fmt.Sprintf("%s属性%d", name, i), Type: AttrString,
				SortOrder: order, CreatedAt: stamp(),
			})
			require.NoError(t, err)
		}
		return o
	}
	center := mkObj("中心", ObjectPublished)
	layer1 := []*Object{}
	for i := 1; i <= 5; i++ {
		layer1 = append(layer1, mkObj(fmt.Sprintf("N%d", i), ObjectPublished))
	}
	layer2 := []*Object{}
	for i := 1; i <= 5; i++ {
		layer2 = append(layer2, mkObj(fmt.Sprintf("M%d", i), ObjectPublished))
	}
	layer3 := []*Object{}
	for i := 1; i <= 5; i++ {
		layer3 = append(layer3, mkObj(fmt.Sprintf("K%d", i), ObjectPublished))
	}

	mkRel := func(from, to *Object, name string) {
		_, err := eng.CreateRelation(ctx, tenant, user, &Relation{
			DomainID: dom.ID, Name: name, FromObjectID: from.ID, ToObjectID: to.ID,
			Status: ObjectPublished, CreatedAt: stamp()})
		require.NoError(t, err)
	}
	for _, n := range layer1 {
		mkRel(center, n, "中心到"+n.Name)
	}
	for _, m := range layer2 {
		mkRel(layer1[0], m, "N1到"+m.Name)
	}
	for _, k := range layer3 {
		mkRel(layer2[0], k, "M1到"+k.Name)
	}
	mkRel(layer2[1], layer1[1], "M2回N2") // 环
	mkRel(layer1[1], layer2[0], "N2到M1") // 菱形共享节点

	for _, depth := range []int{-1, 0, 1, 2, 3, 5, 6} {
		want, err := legacyGetSubgraphScoped(ctx, eng, tenant, "中心", depth, nil)
		require.NoError(t, err)
		got, err := eng.GetSubgraphScoped(ctx, tenant, "中心", depth, nil)
		require.NoError(t, err)
		require.Equal(t, want, got, "depth=%d 输出必须与旧实现一致", depth)
	}

	// 查询次数:depth=3 时应为 3(中心定位+中心属性+域列表)+ 3×3 层 = 12
	queries := 0
	require.NoError(t, eng.repo.DB().Callback().Query().Before("gorm:query").
		Register("test:count_subgraph", func(*gorm.DB) { queries++ }))
	t.Cleanup(func() { _ = eng.repo.DB().Callback().Query().Remove("test:count_subgraph") })
	queries = 0
	_, err = eng.GetSubgraphScoped(ctx, tenant, "中心", 3, nil)
	require.NoError(t, err)
	require.LessOrEqual(t, queries, 12, "depth=3 的 DB 往返次数应与节点数无关")
}

func TestGetSubgraphDraftCenterScoped(t *testing.T) {
	ctx := context.Background()
	eng, _ := newTestEngine(t)
	const tenant = uint64(98)
	const user = "tester"
	domA, err := eng.CreateDomain(ctx, tenant, user, &Domain{Name: "域A", Status: StatusActive})
	require.NoError(t, err)
	domB, err := eng.CreateDomain(ctx, tenant, user, &Domain{Name: "域B", Status: StatusActive})
	require.NoError(t, err)
	_, err = eng.CreateObject(ctx, tenant, user, &Object{DomainID: domA.ID, Name: "同名对象", Status: ObjectDraft})
	require.NoError(t, err)
	objB, err := eng.CreateObject(ctx, tenant, user, &Object{DomainID: domB.ID, Name: "同名对象", Status: ObjectPublished})
	require.NoError(t, err)

	_, err = eng.GetSubgraphScoped(ctx, tenant, "同名对象", 2, []string{"域A"})
	require.ErrorContains(t, err, "未找到已发布的对象", "草稿对象不可作为中心对象")
	got, err := eng.GetSubgraphScoped(ctx, tenant, "同名对象", 2, []string{"域B"})
	require.NoError(t, err)
	require.Equal(t, objB.ID, got.Nodes[0].ID, "域限定时只能命中该域的已发布对象")

	// kg_search 走 SearchPublishedScoped:草稿域无结果,已发布域有结果(C1)
	draftHits, err := eng.SearchPublishedScoped(ctx, tenant, "同名对象", []string{"域A"})
	require.NoError(t, err)
	require.Empty(t, draftHits, "草稿对象不应出现在 kg_search 结果")
	pubHits, err := eng.SearchPublishedScoped(ctx, tenant, "同名对象", []string{"域B"})
	require.NoError(t, err)
	require.NotEmpty(t, pubHits, "已发布对象应可被 kg_search 命中")
}
