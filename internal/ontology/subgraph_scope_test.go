package ontology

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

const subgraphScopeTenant = uint64(99)

// All fixtures use the same enterprise and a scratch SQLite database. Explicit
// timestamps make discovery/creation order assertions independent of the clock.
type subgraphScopeFixture struct {
	t    *testing.T
	eng  *Engine
	tick int
}

func newSubgraphScopeFixture(t *testing.T) *subgraphScopeFixture {
	t.Helper()
	eng, _ := newTestEngine(t)
	return &subgraphScopeFixture{t: t, eng: eng}
}

func (f *subgraphScopeFixture) stamp() time.Time {
	f.tick++
	return time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration(f.tick) * time.Second)
}

func (f *subgraphScopeFixture) domain(name string) *Domain {
	f.t.Helper()
	d := &Domain{ID: newID(), TenantID: subgraphScopeTenant, Name: name, Status: StatusActive, CreatedAt: f.stamp()}
	require.NoError(f.t, f.eng.repo.CreateDomain(f.t.Context(), d))
	return d
}

func (f *subgraphScopeFixture) object(d *Domain, name, status string) *Object {
	f.t.Helper()
	o := &Object{ID: newID(), TenantID: subgraphScopeTenant, DomainID: d.ID, Name: name, Status: status, CreatedAt: f.stamp()}
	require.NoError(f.t, f.eng.repo.CreateObject(f.t.Context(), o))
	f.attribute(o.ID, name+"属性")
	return o
}

func (f *subgraphScopeFixture) attribute(objectID, name string) {
	f.t.Helper()
	require.NoError(f.t, f.eng.repo.CreateAttribute(f.t.Context(), &Attribute{
		ID: newID(), TenantID: subgraphScopeTenant, ObjectID: objectID, Name: name,
		Type: AttrString, Required: true, Bind: "source." + objectID + ".value", Mask: MaskHash, CreatedAt: f.stamp(),
	}))
}

func (f *subgraphScopeFixture) relation(d *Domain, from, to, name, status string) {
	f.t.Helper()
	require.NoError(f.t, f.eng.repo.CreateRelation(f.t.Context(), &Relation{
		ID: newID(), TenantID: subgraphScopeTenant, DomainID: d.ID, Name: name,
		FromObjectID: from, ToObjectID: to, Status: status, CreatedAt: f.stamp(),
	}))
}

func subgraphScopeNode(o *Object, d *Domain, depth int) SubgraphNode {
	return SubgraphNode{
		Kind: "对象", ID: o.ID, Name: o.Name, DomainID: o.DomainID, DomainName: d.Name, Depth: depth,
		Attributes: []HitAttr{{Name: o.Name + "属性", Type: AttrString, Required: true,
			Bind: "source." + o.ID + ".value", Mask: MaskHash}},
	}
}

func TestGetSubgraphScopedCenterDomainOnly(t *testing.T) {
	f := newSubgraphScopeFixture(t)
	domA, domB := f.domain("域A"), f.domain("域B")
	// Create B's same-name object first: domain order still decides an unscoped
	// name lookup, while an ID or a domain name/ID selects the actual owner.
	centerB := f.object(domB, "同名中心", ObjectPublished)
	centerA := f.object(domA, "同名中心", ObjectPublished)
	local := f.object(domA, "本域邻居", ObjectPublished)
	last := f.object(domA, "本域末端", ObjectPublished)
	remote := f.object(domB, "外域邻居", ObjectPublished)
	bridged := f.object(domA, "仅跨域可达", ObjectPublished)
	draftOnly := f.object(domA, "仅草稿关系可达", ObjectPublished)
	f.relation(domA, centerA.ID, local.ID, "本域一跳", ObjectPublished)
	f.relation(domA, centerA.ID, centerB.ID, "跨域出边", ObjectPublished)
	f.relation(domA, centerB.ID, centerA.ID, "跨域入边", ObjectPublished)
	f.relation(domA, local.ID, last.ID, "本域二跳", ObjectPublished)
	f.relation(domA, centerB.ID, bridged.ID, "跨域绕回本域", ObjectPublished)
	f.relation(domB, centerA.ID, local.ID, "外域声明的本域边", ObjectPublished)
	f.relation(domB, centerB.ID, remote.ID, "域B本地边", ObjectPublished)
	f.relation(domA, centerA.ID, draftOnly.ID, "草稿关系", ObjectDraft)

	wantA := &Subgraph{
		Center: centerA.Name, Depth: 2,
		Nodes: []SubgraphNode{subgraphScopeNode(centerA, domA, 0), subgraphScopeNode(local, domA, 1), subgraphScopeNode(last, domA, 2)},
		Edges: []SubgraphEdge{{From: centerA.ID, To: local.ID, Relation: "本域一跳"}, {From: local.ID, To: last.ID, Relation: "本域二跳"}},
	}
	wantB := &Subgraph{
		Center: centerB.Name, Depth: 1,
		Nodes: []SubgraphNode{subgraphScopeNode(centerB, domB, 0), subgraphScopeNode(remote, domB, 1)},
		Edges: []SubgraphEdge{{From: centerB.ID, To: remote.ID, Relation: "域B本地边"}},
	}
	var attributeObjectIDs []string
	queries := f.eng.repo.DB().Callback().Query()
	require.NoError(t, queries.After("gorm:query").Register("test:subgraph_mixed_attributes", func(tx *gorm.DB) {
		if tx.Statement.Table == "ontology_attributes" {
			for _, v := range tx.Statement.Vars {
				if id, ok := v.(string); ok {
					attributeObjectIDs = append(attributeObjectIDs, id)
				}
			}
		}
	}))
	t.Cleanup(func() { _ = queries.Remove("test:subgraph_mixed_attributes") })
	for _, tc := range []struct {
		name   string
		center string
		scope  []string
		want   *Subgraph
	}{
		{"all_domains", centerA.Name, nil, wantA},
		{"empty_scope", centerA.Name, []string{}, wantA},
		{"both_domains_reversed", centerA.Name, []string{domB.ID, domA.ID}, wantA},
		{"domain_id", centerA.Name, []string{domA.ID}, wantA},
		{"domain_name", centerA.ID, []string{domA.Name}, wantA},
		{"same_name_in_B", centerB.Name, []string{domB.Name}, wantB},
		{"object_id_in_B", centerB.ID, nil, wantB},
	} {
		t.Run(tc.name, func(t *testing.T) {
			attributeObjectIDs = nil
			got, err := f.eng.GetSubgraphScoped(t.Context(), subgraphScopeTenant, tc.center, 5, tc.scope)
			require.NoError(t, err)
			require.Equal(t, tc.want, got, "只输出中心真实所属域的已发布子图，不能经外域绕回")
			wantIDs := make([]string, 0, len(tc.want.Nodes))
			for _, node := range tc.want.Nodes {
				wantIDs = append(wantIDs, node.ID)
			}
			require.ElementsMatch(t, wantIDs, attributeObjectIDs, "混合有效/无效候选时也只能读取有效节点的属性")
		})
	}
	for _, scope := range [][]string{{domA.ID}, {"不存在的域"}} {
		got, err := f.eng.GetSubgraphScoped(t.Context(), subgraphScopeTenant, centerB.ID, 2, scope)
		require.ErrorContains(t, err, "未找到已发布的对象")
		require.Nil(t, got)
	}
}

func TestGetSubgraphScopedInvalidEndpoints(t *testing.T) {
	for _, endpoint := range []string{"cross_domain", "draft", "missing", "deleted"} {
		for _, incoming := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/incoming=%t", endpoint, incoming), func(t *testing.T) {
				f := newSubgraphScopeFixture(t)
				domA, domB := f.domain("域A"), f.domain("域B")
				center := f.object(domA, "中心", ObjectPublished)
				unreachable := f.object(domA, "异常端点后的本域对象", ObjectPublished)
				var invalidID string
				switch endpoint {
				case "cross_domain":
					invalidID = f.object(domB, "外域对象", ObjectPublished).ID
				case "draft":
					invalidID = f.object(domA, "草稿对象", ObjectDraft).ID
				case "missing":
					invalidID = newID()
					f.attribute(invalidID, "孤儿属性")
				case "deleted":
					deleted := f.object(domA, "已删除对象", ObjectPublished)
					invalidID = deleted.ID
					// Leave stale relations/attributes in this scratch DB deliberately.
					require.NoError(t, f.eng.repo.DB().Delete(deleted).Error)
				}
				from, to := center.ID, invalidID
				if incoming {
					from, to = to, from
				}
				f.relation(domA, from, to, "异常端点边", ObjectPublished)
				f.relation(domA, invalidID, unreachable.ID, "不可穿过异常端点", ObjectPublished)

				var attributeObjectIDs []string
				queries := f.eng.repo.DB().Callback().Query()
				require.NoError(t, queries.After("gorm:query").Register("test:subgraph_attributes", func(tx *gorm.DB) {
					if tx.Statement.Table == "ontology_attributes" {
						for _, v := range tx.Statement.Vars {
							if id, ok := v.(string); ok {
								attributeObjectIDs = append(attributeObjectIDs, id)
							}
						}
					}
				}))
				t.Cleanup(func() { _ = queries.Remove("test:subgraph_attributes") })

				got, err := f.eng.GetSubgraphScoped(t.Context(), subgraphScopeTenant, center.ID, 5, []string{domA.ID, domB.ID})
				require.NoError(t, err)
				assert.Equal(t, &Subgraph{Center: center.Name, Nodes: []SubgraphNode{subgraphScopeNode(center, domA, 0)},
					Edges: []SubgraphEdge{}, Depth: 0}, got, "异常端点的节点和边均不可见，不能继续展开")
				assert.Equal(t, []string{center.ID}, attributeObjectIDs, "必须先过滤端点，不能读取外域、草稿或孤儿属性")
			})
		}
	}
}

func TestGetSubgraphScopedTraversalOrderAndDepth(t *testing.T) {
	f := newSubgraphScopeFixture(t)
	dom := f.domain("遍历域")
	center := f.object(dom, "C", ObjectPublished)
	b := f.object(dom, "B", ObjectPublished)
	a := f.object(dom, "A", ObjectPublished) // Created after B, discovered before B.
	d := f.object(dom, "D", ObjectPublished)
	e := f.object(dom, "E", ObjectPublished)
	end := f.object(dom, "F", ObjectPublished)
	g := f.object(dom, "G", ObjectPublished)
	h := f.object(dom, "H", ObjectPublished)
	f.relation(dom, center.ID, a.ID, "C-A", ObjectPublished)
	f.relation(dom, center.ID, b.ID, "C-B", ObjectPublished)
	f.relation(dom, b.ID, d.ID, "B-D", ObjectPublished) // Earlier relation, later frontier node.
	f.relation(dom, a.ID, d.ID, "A-D", ObjectPublished)
	f.relation(dom, b.ID, a.ID, "B-A", ObjectPublished)
	f.relation(dom, d.ID, e.ID, "D-E", ObjectPublished)
	f.relation(dom, e.ID, end.ID, "E-F", ObjectPublished)
	f.relation(dom, end.ID, g.ID, "F-G", ObjectPublished)
	f.relation(dom, g.ID, h.ID, "G-H", ObjectPublished)
	f.relation(dom, d.ID, d.ID, "D-D", ObjectPublished)
	f.relation(dom, a.ID, a.ID, "A-A", ObjectPublished)

	nodes := []SubgraphNode{
		subgraphScopeNode(center, dom, 0), subgraphScopeNode(a, dom, 1), subgraphScopeNode(b, dom, 1),
		subgraphScopeNode(d, dom, 2), subgraphScopeNode(e, dom, 3), subgraphScopeNode(end, dom, 4), subgraphScopeNode(g, dom, 5),
	}
	edges := []SubgraphEdge{
		{From: center.ID, To: a.ID, Relation: "C-A"}, {From: center.ID, To: b.ID, Relation: "C-B"},
		{From: a.ID, To: d.ID, Relation: "A-D"}, {From: a.ID, To: b.ID, Relation: "B-A"},
		{From: a.ID, To: a.ID, Relation: "A-A"}, {From: b.ID, To: d.ID, Relation: "B-D"},
		{From: d.ID, To: e.ID, Relation: "D-E"}, {From: d.ID, To: d.ID, Relation: "D-D"},
		{From: e.ID, To: end.ID, Relation: "E-F"}, {From: end.ID, To: g.ID, Relation: "F-G"},
	}
	nodeCounts := map[int]int{1: 3, 2: 4, 3: 5, 4: 6, 5: 7}
	edgeCounts := map[int]int{1: 2, 2: 6, 3: 8, 4: 9, 5: 10}
	for _, depth := range []int{-1, 0, 1, 2, 3, 4, 5, 6} {
		t.Run(fmt.Sprintf("depth=%d", depth), func(t *testing.T) {
			normalized := depth
			if normalized <= 0 || normalized > 5 {
				normalized = 2
			}
			got, err := f.eng.GetSubgraphScoped(t.Context(), subgraphScopeTenant, center.ID, depth, nil)
			require.NoError(t, err)
			require.Equal(t, &Subgraph{Center: center.Name, Nodes: nodes[:nodeCounts[normalized]],
				Edges: edges[:edgeCounts[normalized]], Depth: normalized}, got,
				"保留 BFS 发现序、关系创建序和既有遍历方向；环/菱形节点和边不能重复")
		})
	}
}

func TestGetSubgraphScopedCycleEdgesWithoutNewNodes(t *testing.T) {
	f := newSubgraphScopeFixture(t)
	dom := f.domain("闭环域")
	center := f.object(dom, "C", ObjectPublished)
	a, b := f.object(dom, "A", ObjectPublished), f.object(dom, "B", ObjectPublished)
	f.relation(dom, center.ID, a.ID, "C-A", ObjectPublished)
	f.relation(dom, center.ID, b.ID, "C-B", ObjectPublished)
	f.relation(dom, a.ID, b.ID, "A-B", ObjectPublished)
	f.relation(dom, b.ID, b.ID, "B-B", ObjectPublished)
	got, err := f.eng.GetSubgraphScoped(t.Context(), subgraphScopeTenant, center.ID, 5, nil)
	require.NoError(t, err)
	require.Equal(t, &Subgraph{
		Center: center.Name, Depth: 1,
		Nodes: []SubgraphNode{subgraphScopeNode(center, dom, 0), subgraphScopeNode(a, dom, 1), subgraphScopeNode(b, dom, 1)},
		Edges: []SubgraphEdge{
			{From: center.ID, To: a.ID, Relation: "C-A"}, {From: center.ID, To: b.ID, Relation: "C-B"},
			{From: a.ID, To: b.ID, Relation: "A-B"}, {From: b.ID, To: b.ID, Relation: "B-B"},
		},
	}, got, "没有新候选节点的层仍须输出有效闭环边")
}

func TestGetSubgraphBatchQueriesIndependentOfWidth(t *testing.T) {
	for _, width := range []int{1, 8, 32} {
		t.Run(fmt.Sprintf("width=%d", width), func(t *testing.T) {
			f := newSubgraphScopeFixture(t)
			dom := f.domain("批量域")
			center := f.object(dom, "中心", ObjectPublished)
			previous := center
			for depth := 1; depth <= 3; depth++ {
				var first *Object
				for i := 0; i < width; i++ {
					node := f.object(dom, fmt.Sprintf("D%d-N%d", depth, i), ObjectPublished)
					f.relation(dom, previous.ID, node.ID, node.Name, ObjectPublished)
					if first == nil {
						first = node
					}
				}
				previous = first
			}
			counts := map[string]int{}
			queries := f.eng.repo.DB().Callback().Query()
			require.NoError(t, queries.Before("gorm:query").Register("test:subgraph_width", func(tx *gorm.DB) {
				counts[tx.Statement.Table]++
			}))
			t.Cleanup(func() { _ = queries.Remove("test:subgraph_width") })
			got, err := f.eng.GetSubgraphScoped(t.Context(), subgraphScopeTenant, center.ID, 3, nil)
			require.NoError(t, err)
			require.Len(t, got.Nodes, 1+3*width)
			require.Len(t, got.Edges, 3*width)
			require.Equal(t, 3, got.Depth)
			require.Equal(t, map[string]int{"ontology_domains": 1, "ontology_objects": 4,
				"ontology_attributes": 4, "ontology_relations": 3}, counts, "每层最多一批关系/对象/属性查询，不随宽度增长")
		})
	}
}

func TestGetSubgraphScopedPropagatesQueryErrors(t *testing.T) {
	for _, tc := range []struct {
		name  string
		table string
		nth   int
	}{
		{"domains", "ontology_domains", 1},
		{"center_lookup", "ontology_objects", 1},
		{"center_attributes", "ontology_attributes", 1},
		{"first_relations", "ontology_relations", 1},
		{"first_neighbors", "ontology_objects", 2},
		{"first_attributes", "ontology_attributes", 2},
		{"second_relations", "ontology_relations", 2},
		{"second_neighbors", "ontology_objects", 3},
		{"second_attributes", "ontology_attributes", 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newSubgraphScopeFixture(t)
			dom := f.domain("错误测试域")
			center := f.object(dom, "中心", ObjectPublished)
			neighbor := f.object(dom, "邻居", ObjectPublished)
			last := f.object(dom, "末端", ObjectPublished)
			f.relation(dom, center.ID, neighbor.ID, "一跳", ObjectPublished)
			f.relation(dom, neighbor.ID, last.ID, "二跳", ObjectPublished)
			wantErr := errors.New("injected subgraph query failure")
			seen, injected := 0, false
			queries := f.eng.repo.DB().Callback().Query()
			require.NoError(t, queries.Before("gorm:query").Register("test:subgraph_query_error", func(tx *gorm.DB) {
				if tx.Statement.Table == tc.table {
					seen++
					if seen == tc.nth {
						injected = true
						tx.AddError(wantErr)
					}
				}
			}))
			t.Cleanup(func() { _ = queries.Remove("test:subgraph_query_error") })
			got, err := f.eng.GetSubgraphScoped(t.Context(), subgraphScopeTenant, center.ID, 2, nil)
			require.True(t, injected, "目标查询必须执行")
			assert.ErrorIs(t, err, wantErr, "不能把数据库失败吞掉或伪装成未找到对象")
			assert.Nil(t, got, "查询出错时不能返回部分子图作为成功结果")
		})
	}
}
