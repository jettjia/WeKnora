package ontology

// 孪生应用测试:CRUD 校验/发布撤回/软删/模板一键建屏(绑定解析到已发布对象)/
// 组件数据解析(stat 聚合/alarm 阈值/graph 注入)/路由参数与列名形态(物理列↔业务名)。

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/types"
)

func twinFixture(t *testing.T) (*Engine, *Domain) {
	t.Helper()
	eng, _ := newTestEngine(t)
	ctx := context.Background()
	dom, err := eng.CreateDomain(ctx, 92, "tester", &Domain{Name: "孪生域", Status: StatusActive})
	require.NoError(t, err)
	return eng, dom
}

func mustPages(t *testing.T, pages []TwinPage) types.JSON {
	t.Helper()
	b, err := json.Marshal(pages)
	require.NoError(t, err)
	return types.JSON(b)
}

func TestTwinBoardCrudAndPublish(t *testing.T) {
	ctx := context.Background()
	eng, dom := twinFixture(t)

	pages := []TwinPage{{Key: "home", Title: "首页", Widgets: []TwinWidget{
		{I: "s1", Type: "stat", Title: "库存水位", X: 0, Y: 0, W: 6, H: 3},
	}}}
	b, err := eng.SaveTwinBoard(ctx, 92, "tester", &TwinBoard{
		DomainID: dom.ID, Title: "仓储看板", Pages: mustPages(t, pages), RefreshSec: 10})
	require.NoError(t, err)
	require.Equal(t, TwinDraft, b.Status)
	require.NotEmpty(t, b.ID)

	// 保存校验:未知组件类型拒绝
	bad := []TwinPage{{Key: "home", Title: "首页", Widgets: []TwinWidget{{I: "x", Type: "hologram"}}}}
	_, err = eng.SaveTwinBoard(ctx, 92, "tester", &TwinBoard{ID: b.ID, DomainID: dom.ID,
		Title: "仓储看板", Pages: mustPages(t, bad), RefreshSec: 10})
	require.Error(t, err)

	// 重复 key 拒绝
	dup := []TwinPage{
		{Key: "a", Title: "A"}, {Key: "a", Title: "B"},
	}
	_, err = eng.SaveTwinBoard(ctx, 92, "tester", &TwinBoard{ID: b.ID, DomainID: dom.ID,
		Title: "x", Pages: mustPages(t, dup), RefreshSec: 10})
	require.Error(t, err, "页签 key 重复应拒绝")

	// 组件 id 重复拒绝
	dupW := []TwinPage{{Key: "home", Title: "首页", Widgets: []TwinWidget{
		{I: "w", Type: "stat"}, {I: "w", Type: "stat"},
	}}}
	_, err = eng.SaveTwinBoard(ctx, 92, "tester", &TwinBoard{ID: b.ID, DomainID: dom.ID,
		Title: "x", Pages: mustPages(t, dupW), RefreshSec: 10})
	require.Error(t, err)

	// 越界几何自动收敛(不报错)
	auto := []TwinPage{{Key: "home", Title: "首页", Widgets: []TwinWidget{{I: "g", Type: "graph", W: 99, H: -1}}}}
	saved, err := eng.SaveTwinBoard(ctx, 92, "tester", &TwinBoard{ID: b.ID, DomainID: dom.ID,
		Title: "x", Pages: mustPages(t, auto), RefreshSec: 10})
	require.NoError(t, err)
	var savedPages []TwinPage
	require.NoError(t, json.Unmarshal(saved.Pages, &savedPages))
	require.Equal(t, 12, savedPages[0].Widgets[0].W, "W 越界收敛到 12")
	require.Equal(t, 3, savedPages[0].Widgets[0].H, "H 越界收敛到 3")

	// 发布/撤回/软删
	pub, err := eng.PublishTwinBoard(ctx, 92, "tester", b.ID)
	require.NoError(t, err)
	require.Equal(t, TwinPublished, pub.Status)
	require.NotNil(t, pub.PublishedAt)
	require.NoError(t, eng.RevokeTwinBoard(ctx, 92, "tester", b.ID))
	rev, _ := eng.GetTwinBoard(ctx, 92, b.ID)
	require.Equal(t, TwinDraft, rev.Status)
	require.NoError(t, eng.DeleteTwinBoard(ctx, 92, "tester", b.ID))
	_, err = eng.GetTwinBoard(ctx, 92, b.ID)
	require.Error(t, err, "软删后不可见")
}

func TestTwinTemplate(t *testing.T) {
	ctx := context.Background()
	eng, dom := twinFixture(t)

	// 无已发布对象 → 拒绝
	_, err := eng.CreateTwinBoardFromTemplate(ctx, 92, "tester", "smart-factory", dom.ID, "X")
	require.Error(t, err)

	obj, err := eng.CreateObject(ctx, 92, "tester", &Object{DomainID: dom.ID, Name: "设备", Status: ObjectPublished})
	require.NoError(t, err)
	require.NoError(t, eng.repo.DB().WithContext(ctx).Model(&Object{}).Where("id = ?", obj.ID).
		Update("status", ObjectPublished).Error)
	obj2, err := eng.CreateObject(ctx, 92, "tester", &Object{DomainID: dom.ID, Name: "产量", Status: ObjectPublished})
	require.NoError(t, err)
	_ = obj2

	b, err := eng.CreateTwinBoardFromTemplate(ctx, 92, "tester", "smart-factory", dom.ID, "产线大屏")
	require.NoError(t, err)
	require.Equal(t, TwinDraft, b.Status)
	var pages []TwinPage
	require.NoError(t, json.Unmarshal(b.Pages, &pages))
	require.Len(t, pages, 2)                 // 首页 + 生产分析
	require.Len(t, pages[0].Widgets, 8)      // 场景+统计+双图表+告警+图谱+OEE环形+台账
	// 绑定解析到已发布对象;ring 已是合法组件类型
	for _, w := range pages[0].Widgets {
		require.NotEmpty(t, w.Binding.Object, w.I)
	}
	// 同提示组件绑定同一对象(场景/统计/告警/图谱/台账→设备;图表/环形→产量)
	byID := map[string]TwinWidget{}
	for _, w := range pages[0].Widgets {
		byID[w.I] = w
	}
	require.Equal(t, byID["scene"].Binding.Object, byID["stat"].Binding.Object)
	require.Equal(t, byID["chart-out"].Binding.Object, byID["ring"].Binding.Object)
	require.NotEqual(t, byID["scene"].Binding.Object, byID["chart-out"].Binding.Object)
	// 模板列表
	tpl := ListTwinTemplates()
	require.GreaterOrEqual(t, len(tpl), 3)

	// 未知模板
	_, err = eng.CreateTwinBoardFromTemplate(ctx, 92, "tester", "nope", dom.ID, "X")
	require.Error(t, err)
}

func TestTwinDataResolution(t *testing.T) {
	ctx := context.Background()
	eng, dom := twinFixture(t)

	obj, err := eng.CreateObject(ctx, 92, "tester", &Object{DomainID: dom.ID, Name: "库存", Status: ObjectPublished})
	require.NoError(t, err)
	_, err = eng.CreateAttribute(ctx, 92, "tester", &Attribute{ObjectID: obj.ID, Name: "可用量", Type: AttrDecimal, Bind: "源库.inv.available_qty"})
	require.NoError(t, err)
	_, err = eng.CreateAttribute(ctx, 92, "tester", &Attribute{ObjectID: obj.ID, Name: "物料名称", Type: AttrString, Bind: "源库.inv.material_name"})
	require.NoError(t, err)

	// 注入确定性实例数据(行键=业务属性名,与 instances 契约一致;可用量列带 mask 视图外其他均为明文)
	eng.twinInstancesFn = func(_ context.Context, _ uint64, objectID string, q InstancesQuery) (*InstancePage, error) {
		return &InstancePage{
			Source: "测试源 · 只读", Total: 4,
			Columns: []InstanceColumn{
				{Name: "可用量", Column: "available_qty", Type: "decimal"},
				{Name: "物料名称", Column: "material_name", Type: "string"},
			},
			Rows: []map[string]any{
				{"可用量": float64(500), "物料名称": "主控芯片"},
				{"可用量": float64(80), "物料名称": "温度传感器"},
				{"可用量": float64(30), "物料名称": "外壳"},
				{"可用量": float64(10), "物料名称": "螺钉"},
			},
		}, nil
	}
	eng.twinGraphFn = func(_ context.Context, _ uint64, _ string, _ int) (*InstanceGraph, error) {
		return &InstanceGraph{Source: "测试源", Nodes: []InstanceNode{{ID: "n1"}}, Edges: []InstanceEdge{{ID: "e1"}}}, nil
	}

	b, err := eng.SaveTwinBoard(ctx, 92, "tester", &TwinBoard{
		DomainID: dom.ID, Title: "数据看板", Pages: mustPages(t, []TwinPage{{Key: "home", Title: "首页",
			Widgets: []TwinWidget{
				{I: "s", Type: "stat", Title: "总量", Binding: TwinWidgetBinding{Kind: "stat", Object: "库存", Attr: "available_qty", Agg: "sum"}},
				{I: "c", Type: "stat", Title: "物料数", Binding: TwinWidgetBinding{Kind: "stat", Object: "库存", Agg: "count"}},
				{I: "a", Type: "alarm", Title: "低量告警", Binding: TwinWidgetBinding{Kind: "alarm", Object: "库存", Attr: "", AlarmAttr: "available_qty", AlarmOp: "lt", AlarmValue: "100"}},
				{I: "ch", Type: "chart", Title: "分布", Binding: TwinWidgetBinding{Kind: "chart", Object: "库存"}},
				{I: "g", Type: "graph", Title: "图谱", Binding: TwinWidgetBinding{Kind: "graph", Object: "库存"}},
			}}}), RefreshSec: 10})
	require.NoError(t, err)

	// 物理列名 available_qty 应自动映射到业务名「可用量」
	items, err := eng.TwinBoardData(ctx, 92, b.ID, []TwinDataReq{
		{WidgetID: "s", Binding: TwinWidgetBinding{Kind: "stat", Object: "库存", Attr: "available_qty", Agg: "sum"}},
		{WidgetID: "c", Binding: TwinWidgetBinding{Kind: "stat", Object: "库存", Agg: "count"}},
		{WidgetID: "a", Binding: TwinWidgetBinding{Kind: "alarm", Object: "库存", AlarmAttr: "available_qty", AlarmOp: "lt", AlarmValue: "100"}},
		{WidgetID: "ch", Binding: TwinWidgetBinding{Kind: "chart", Object: "库存"}},
		{WidgetID: "g", Binding: TwinWidgetBinding{Kind: "graph", Object: "库存"}},
		{WidgetID: "bad", Binding: TwinWidgetBinding{Kind: "stat", Object: "不存在的对象"}},
	})
	require.NoError(t, err)
	byID := map[string]TwinDataItem{}
	for _, it := range items {
		byID[it.WidgetID] = it
	}
	require.InDelta(t, 620.0, byID["s"].Value.(float64), 0.001, "sum=500+80+30+10")
	require.InDelta(t, 4.0, byID["c"].Value.(float64), 0.001)
	require.Equal(t, 3, byID["a"].Alerts, "<100 命中 3 行(80/30/10)")
	require.Len(t, byID["ch"].Rows, 4)
	require.NotNil(t, byID["g"].Graph)
	require.NotEmpty(t, byID["bad"].Error, "未绑定对象应带错误信息而非整体失败")
}
