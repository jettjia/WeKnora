package ontology

// 推演沙盘引擎测试:克隆抽样/step 推进/L1 行动效果/L2 规则传播(延迟·冷却·去重)/
// 检查点恢复与对比/事件排期/态势与风险/KPI/图谱/清理/审计。抽样经 sandboxSampleFn
// 注入确定性数据,不依赖真实源库。

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/types"
)

// sandboxFixture 供应链式双对象世界:物料需求计划(planned_qty, net_qty) + 库存(available_qty)。
type sandboxFixture struct {
	eng         *Engine
	dom         *Domain
	objMRP      *Object
	objInv      *Object
	actProd     *Action // 规则型:下达生产计划(SET planned_qty = param WHERE net_qty = param)
	samplerHits []string
}

func setupSandbox(t *testing.T) *sandboxFixture {
	t.Helper()
	eng, _ := newTestEngine(t)
	ctx := context.Background()
	const tenant = uint64(91)
	const user = "tester"

	dom, err := eng.CreateDomain(ctx, tenant, user, &Domain{Name: "沙盘域", Status: StatusActive})
	require.NoError(t, err)
	// 规则型行动需要真实连接+结构快照白名单(平台安全红线,沙盘同样遵守)
	conn := &Connection{
		TenantID: tenant, Name: "演示库", Kind: ConnKindDB, DBType: "mysql",
		Host: "127.0.0.1", Port: 3306, Database: "demo",
		StructureSnapshot: types.JSON(`[{"name":"mrp","columns":[{"name":"material_code"},{"name":"net_qty"},{"name":"planned_qty"}]}]`),
	}
	require.NoError(t, eng.repo.CreateConnection(context.Background(), conn))
	mrp, err := eng.CreateObject(ctx, tenant, user, &Object{DomainID: dom.ID, Name: "物料需求计划", Status: ObjectPublished})
	require.NoError(t, err)
	inv, err := eng.CreateObject(ctx, tenant, user, &Object{DomainID: dom.ID, Name: "库存", Status: ObjectPublished})
	require.NoError(t, err)
	for _, a := range []struct {
		obj  *Object
		name string
		bind string
		mask string
	}{{mrp, "净需求", "演示库.mrp.net_qty", ""}, {mrp, "计划数量", "演示库.mrp.planned_qty", ""}, {mrp, "物料编码", "演示库.mrp.material_code", "mask"},
		{inv, "可用量", "演示库.inv.available_qty", ""}, {inv, "物料编码", "演示库.inv.material_code", "hash"}} {
		_, err := eng.CreateAttribute(ctx, tenant, user, &Attribute{ObjectID: a.obj.ID, Name: a.name, Type: AttrDecimal, Bind: a.bind, Mask: a.mask})
		require.NoError(t, err)
	}
	rel, err := eng.CreateRelation(ctx, tenant, user, &Relation{
		DomainID: dom.ID, Name: "驱动补货", FromObjectID: mrp.ID, ToObjectID: inv.ID, Status: ObjectPublished})
	require.NoError(t, err)
	_ = rel

	act, err := eng.CreateAction(ctx, tenant, user, &Action{
		DomainID: dom.ID, Name: "下达生产计划", TargetObjectID: mrp.ID, Binding: ActionBindingRules,
		BindingConfig: mustJSON(t, map[string]any{
			"connectionId": conn.ID,
			"table":        "mrp",
			"effects":      []map[string]any{{"column": "planned_qty", "param": "qty"}},
			"where":        []map[string]any{{"column": "material_code", "param": "code"}},
		}),
		ParamsSchema: mustJSON(t, []map[string]any{
			{"name": "qty", "type": "number"},
			{"name": "code", "type": "string"},
		}),
		Risk: "low", Status: ObjectPublished,
	})
	require.NoError(t, err)

	f := &sandboxFixture{eng: eng, dom: dom, objMRP: mrp, objInv: inv, actProd: act}
	// 确定性抽样:mrp 2 行 / inv 3 行(净需求 40 触发规则)
	eng.sandboxSampleFn = func(_ context.Context, _ uint64, _, objectName, _ string, limit int) (*QueryResult, error) {
		f.samplerHits = append(f.samplerHits, objectName)
		res := &QueryResult{Source: "测试源 · 只读"}
		switch objectName {
		case "物料需求计划":
			res.Columns = []string{"material_code", "net_qty", "planned_qty"}
			res.Rows = []map[string]any{
				{"material_code": "M-001", "net_qty": float64(120), "planned_qty": float64(0)},
				{"material_code": "M-002", "net_qty": float64(40), "planned_qty": float64(0)},
			}
		case "库存":
			res.Columns = []string{"material_code", "available_qty"}
			res.Rows = []map[string]any{
				{"material_code": "M-001", "available_qty": float64(500)},
				{"material_code": "M-002", "available_qty": float64(80)},
				{"material_code": "M-003", "available_qty": float64(30)},
			}
		default:
			return nil, errSandboxNotFound()
		}
		return res, nil
	}
	return f
}

func errSandboxNotFound() error { return ErrNotFound }

func mustJSON(t *testing.T, v any) (raw []byte) {
	t.Helper()
	raw, err := json.Marshal(v)
	require.NoError(t, err)
	return
}

func (f *sandboxFixture) world(t *testing.T, ctx context.Context) *SimulationWorld {
	t.Helper()
	w, err := f.eng.CreateWorld(ctx, 91, "tester", f.dom.ID, "", nil)
	require.NoError(t, err)
	return w
}

func attrsOf(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	m := map[string]any{}
	require.NoError(t, json.Unmarshal(raw, &m))
	return m
}

func TestSandboxCloneAndState(t *testing.T) {
	ctx := context.Background()
	f := setupSandbox(t)
	w := f.world(t, ctx)

	require.EqualValues(t, 0, w.Tick)
	require.Equal(t, WorldActive, w.Status)

	rows, err := f.eng.sandboxRawEntities(ctx, w)
	require.NoError(t, err)
	require.Len(t, rows, 5, "mrp 2 行 + 库存 3 行")
	mrp := 0
	inv := 0
	for _, r := range rows {
		switch r.ObjectName {
		case "物料需求计划":
			mrp++
			require.NotEmpty(t, r.Label, "应从物料编码列取名")
		case "库存":
			inv++
		}
	}
	require.Equal(t, 2, mrp)
	require.Equal(t, 3, inv)
	// 抽样上限生效:limit 传入 = config 值(默认 20)
	require.Equal(t, []string{"物料需求计划", "库存"}, f.samplerHits)

	// mask 渲染:GetWorldState 出参中 material_code 被掩码/哈希,引擎内部原值
	state, err := f.eng.GetWorldState(ctx, 91, "tester", w.ID)
	require.NoError(t, err)
	ents := state["entities"].([]SandboxEntityView)
	for _, v := range ents {
		code, _ := v.Attrs["material_code"].(string)
		require.NotEqual(t, "M-001", code, "出参不应带原值")
	}
	raws, _ := f.eng.sandboxRawEntities(ctx, w)
	codes := map[string]bool{}
	for _, r := range raws {
		codes[fmtVal(attrsOf(t, r.Attrs)["material_code"])] = true
	}
	require.True(t, codes["M-001"], "引擎内部保留原值供计算")

	// 初始态势正常
	p := parseWorldPosture(w.Posture)
	require.Equal(t, PostureNormal, p.Status)
}

func TestSandboxApplyAndPreview(t *testing.T) {
	ctx := context.Background()
	f := setupSandbox(t)
	w := f.world(t, ctx)

	// 预览:不落任何变更
	prev, err := f.eng.PreviewSimAction(ctx, 91, "tester", w.ID, f.actProd.ID,
		map[string]any{"qty": float64(60), "code": "M-001"}, "")
	require.NoError(t, err)
	require.Len(t, prev.Effects, 1)
	require.Equal(t, "0", fmtVal(prev.Effects[0]["before"].(map[string]any)["planned_qty"]))
	require.Equal(t, "60", fmtVal(prev.Effects[0]["after"].(map[string]any)["planned_qty"]))
	rows, _ := f.eng.sandboxRawEntities(ctx, w)
	for _, r := range rows {
		if r.ObjectName == "物料需求计划" {
			require.Equal(t, float64(0), attrsOf(t, r.Attrs)["planned_qty"], "预览不得变更实体")
		}
	}

	// 执行:planned_qty 落地 + L1 效果
	res, err := f.eng.ApplySimAction(ctx, 91, "tester", w.ID, f.actProd.ID,
		map[string]any{"qty": float64(60), "code": "M-001"}, "")
	require.NoError(t, err)
	require.Len(t, res.Effects, 1)
	rows, _ = f.eng.sandboxRawEntities(ctx, w)
	changed := 0
	for _, r := range rows {
		if v := attrsOf(t, r.Attrs)["planned_qty"]; v == float64(60) {
			changed++
		}
	}
	require.Equal(t, 1, changed, "只有 WHERE 匹配的实体被变更")

	// 效果留痕
	efs, _ := f.eng.sandboxRecentEffects(ctx, w, 10)
	require.Len(t, efs, 1)
	require.Equal(t, EffectL1, efs[0].Level)
	require.Equal(t, f.actProd.ID, efs[0].ActionID)

	// WHERE 定位不匹配 → 硬错误(0 行命中,与生产行动语义一致)
	_, err = f.eng.ApplySimAction(ctx, 91, "tester", w.ID, f.actProd.ID,
		map[string]any{"qty": float64(1), "code": "M-XXX"}, "")
	require.Error(t, err)
	require.Contains(t, err.Error(), "没有匹配的目标实体")
	rows, _ = f.eng.sandboxRawEntities(ctx, w)
	for _, r := range rows {
		require.NotEqual(t, float64(1), attrsOf(t, r.Attrs)["planned_qty"])
	}
}

func TestSandboxRulePropagationAndPosture(t *testing.T) {
	ctx := context.Background()
	f := setupSandbox(t)
	w := f.world(t, ctx)

	// KPI 定义(库存总量),验证传播前后的 KPI 历史
	w, err := f.eng.UpdateWorldKpis(ctx, 91, "tester", w.ID, []WorldKpi{
		{Name: "总可用量", Object: "库存", Attr: "available_qty", Agg: "sum"},
	})
	require.NoError(t, err)

	// L2 规则:净需求 < 100 → 1 tick 后 对库存可用量 delta +10(延迟传播)
	_, err = f.eng.SaveSimRule(ctx, 91, "tester", &SimulationRule{
		DomainID: f.dom.ID, Name: "净需求偏低→补货", Enabled: true, Priority: 10,
		WhenObject: "物料需求计划", WhenAttr: "net_qty", WhenOp: "lt", WhenValue: "100",
		ThenObject: "库存", ThenAttr: "available_qty", ThenEffect: RuleEffectDelta, ThenValue: "10",
		DelayTicks: 1,
	})
	require.NoError(t, err)

	// tick1: 规则命中 → 未来事件
	w, err = f.eng.StepWorld(ctx, 91, "tester", w.ID, 1)
	require.NoError(t, err)
	require.EqualValues(t, 1, w.Tick)
	pending, _ := f.eng.sandboxEvents(ctx, w, EventPending)
	require.Len(t, pending, 1, "规则命中应生成延迟未来事件")
	require.Equal(t, EventKindRule, pending[0].Kind)

	// 态势转关注 + 风险 TOP 非空 + violations 写入
	p := parseWorldPosture(w.Posture)
	require.Equal(t, PostureWatch, p.Status)
	require.NotEmpty(t, p.Risks)
	rows, _ := f.eng.sandboxRawEntities(ctx, w)
	violCount := 0
	for _, r := range rows {
		var v []RuleViolation
		require.NoError(t, json.Unmarshal(r.Violations, &v))
		violCount += len(v)
	}
	require.Equal(t, 1, violCount, "仅 M-002(net_qty=40<100) 命中")

	// tick2: 未来事件到期执行 → L2 效果(作用于下游对象全部 3 个库存实体) + 库存变更
	w, err = f.eng.StepWorld(ctx, 91, "tester", w.ID, 1)
	require.NoError(t, err)
	efs, _ := f.eng.sandboxRecentEffects(ctx, w, 10)
	l2 := 0
	for _, ef := range efs {
		if ef.Level == EffectL2 {
			l2++
		}
	}
	require.Equal(t, 3, l2, "规则传播作用于下游对象全部克隆实体")
	rows, _ = f.eng.sandboxRawEntities(ctx, w)
	for _, r := range rows {
		if r.ObjectName == "库存" && fmtVal(attrsOf(t, r.Attrs)["material_code"]) == "M-002" {
			require.Equal(t, float64(90), attrsOf(t, r.Attrs)["available_qty"], "80+10 传播生效")
		}
	}

	// KPI 历史:定义时 tick0 一条 + 每 tick 一条;tick2 传播生效后总量 +30
	hist, _ := f.eng.sandboxKpiHist(ctx, w, 24)
	require.Len(t, hist, 3)
	vals0 := map[string]any{}
	require.NoError(t, json.Unmarshal(hist[2].Values, &vals0))
	vals1 := map[string]any{}
	require.NoError(t, json.Unmarshal(hist[1].Values, &vals1))
	vals2 := map[string]any{}
	require.NoError(t, json.Unmarshal(hist[0].Values, &vals2))
	require.Equal(t, float64(610), vals0["总可用量"])
	require.Equal(t, float64(610), vals1["总可用量"])
	require.Equal(t, float64(640), vals2["总可用量"])
}

func TestSandboxRuleCooldownAndDedup(t *testing.T) {
	ctx := context.Background()
	f := setupSandbox(t)
	w := f.world(t, ctx)
	_, err := f.eng.SaveSimRule(ctx, 91, "tester", &SimulationRule{
		DomainID: f.dom.ID, Name: "冷却规则", Enabled: true, CooldownTicks: 5,
		WhenObject: "物料需求计划", WhenAttr: "net_qty", WhenOp: "lt", WhenValue: "100",
		ThenObject: "库存", ThenAttr: "available_qty", ThenEffect: RuleEffectDelta, ThenValue: "1",
		DelayTicks: 1,
	})
	require.NoError(t, err)

	// tick1 命中,生成事件;tick2 执行并再次求值 → 冷却中不应再生成
	w, _ = f.eng.StepWorld(ctx, 91, "tester", w.ID, 1)
	pending, _ := f.eng.sandboxEvents(ctx, w, EventPending)
	require.Len(t, pending, 1)
	w, _ = f.eng.StepWorld(ctx, 91, "tester", w.ID, 1)
	pending, _ = f.eng.sandboxEvents(ctx, w, EventPending)
	require.Empty(t, pending, "冷却期内不应再次生成规则事件")

	// 禁用规则后不再触发
	rules, _ := f.eng.ListSimRules(ctx, 91, "tester", f.dom.ID)
	rules[0].Enabled = false
	_, err = f.eng.SaveSimRule(ctx, 91, "tester", &rules[0])
	require.NoError(t, err)
	w, _ = f.eng.StepWorld(ctx, 91, "tester", w.ID, 1)
	pending, _ = f.eng.sandboxEvents(ctx, w, EventPending)
	require.Empty(t, pending)
}

func TestSandboxEvents(t *testing.T) {
	ctx := context.Background()
	f := setupSandbox(t)
	w := f.world(t, ctx)

	// 排期到 tick 3
	ev, err := f.eng.ScheduleEvent(ctx, 91, "tester", w.ID, f.actProd.ID,
		map[string]any{"qty": float64(77), "code": "M-002"}, "", 3, true)
	require.NoError(t, err)
	require.True(t, ev.Deadline)

	// 排期过去 tick → 拒绝
	_, err = f.eng.ScheduleEvent(ctx, 91, "tester", w.ID, f.actProd.ID, nil, "", 0, false)
	require.Error(t, err)

	// step 3 → 事件执行,planned_qty=77 落在 tick3
	w, err = f.eng.StepWorld(ctx, 91, "tester", w.ID, 3)
	require.NoError(t, err)
	require.EqualValues(t, 3, w.Tick)
	rows, _ := f.eng.sandboxRawEntities(ctx, w)
	found := false
	for _, r := range rows {
		if v := attrsOf(t, r.Attrs)["planned_qty"]; v == float64(77) {
			found = true
		}
	}
	require.True(t, found, "排期行动应在到期 tick 执行")
	// 时机感知:deadline 已执行,pending 清空
	pending, _ := f.eng.sandboxEvents(ctx, w, EventPending)
	require.Empty(t, pending)

	// 取消机制
	ev2, _ := f.eng.ScheduleEvent(ctx, 91, "tester", w.ID, f.actProd.ID,
		map[string]any{"qty": float64(5), "code": "M-001"}, "", 5, false)
	require.NoError(t, f.eng.CancelEvent(ctx, 91, "tester", w.ID, ev2.ID))
	w, _ = f.eng.StepWorld(ctx, 91, "tester", w.ID, 3)
	rows, _ = f.eng.sandboxRawEntities(ctx, w)
	for _, r := range rows {
		require.NotEqual(t, float64(5), attrsOf(t, r.Attrs)["planned_qty"], "已取消事件不应执行")
	}
}

func TestSandboxCheckpoints(t *testing.T) {
	ctx := context.Background()
	f := setupSandbox(t)
	w := f.world(t, ctx)

	// 分支 A:下达生产计划
	_, err := f.eng.ApplySimAction(ctx, 91, "tester", w.ID, f.actProd.ID,
		map[string]any{"qty": float64(60), "code": "M-001"}, "")
	require.NoError(t, err)
	cpA, err := f.eng.SaveCheckpoint(ctx, 91, "tester", w.ID, "A")
	require.NoError(t, err)
	require.EqualValues(t, 0, cpA.Tick)

	// 推进 1 tick 后走分支 B(与 A 不同 tick,保证恢复可清理晚于快照的效果)
	w, err = f.eng.StepWorld(ctx, 91, "tester", w.ID, 1)
	require.NoError(t, err)
	_, err = f.eng.ApplySimAction(ctx, 91, "tester", w.ID, f.actProd.ID,
		map[string]any{"qty": float64(99), "code": "M-002"}, "")
	require.NoError(t, err)
	cpB, err := f.eng.SaveCheckpoint(ctx, 91, "tester", w.ID, "B")
	require.NoError(t, err)
	require.EqualValues(t, 1, cpB.Tick)

	// 对比 A vs B:planned_qty 差异非空
	cmp, err := f.eng.CompareCheckpoints(ctx, 91, "tester", w.ID, cpA.ID, cpB.ID)
	require.NoError(t, err)
	diffs := cmp["diffs"].([]map[string]any)
	require.NotEmpty(t, diffs)
	found := false
	for _, d := range diffs {
		if d["attr"] == "planned_qty" {
			found = true
		}
	}
	require.True(t, found, "应包含 planned_qty 差异")

	// 恢复 A:M-002 的 planned_qty 回 0,晚于 A 的效果被清空
	w, err = f.eng.RestoreCheckpoint(ctx, 91, "tester", w.ID, cpA.ID)
	require.NoError(t, err)
	require.EqualValues(t, 0, w.Tick)
	rows, _ := f.eng.sandboxRawEntities(ctx, w)
	for _, r := range rows {
		require.NotEqual(t, float64(99), attrsOf(t, r.Attrs)["planned_qty"])
	}
	efs, _ := f.eng.sandboxRecentEffects(ctx, w, 20)
	for _, ef := range efs {
		require.LessOrEqual(t, ef.Tick, int64(0), "恢复后晚于检查点的效果应清空")
	}
}

func TestSandboxKpiAndGraphs(t *testing.T) {
	ctx := context.Background()
	f := setupSandbox(t)
	w := f.world(t, ctx)

	// KPI 定义更新 + 重算
	w, err := f.eng.UpdateWorldKpis(ctx, 91, "tester", w.ID, []WorldKpi{
		{Name: "总可用量", Object: "库存", Attr: "available_qty", Agg: "sum", Unit: "件"},
		{Name: "物料数", Object: "库存", Attr: "material_code", Agg: "count"},
	})
	require.NoError(t, err)
	hist, _ := f.eng.sandboxKpiHist(ctx, w, 5)
	require.NotEmpty(t, hist)
	vals := map[string]any{}
	require.NoError(t, json.Unmarshal(hist[0].Values, &vals))
	require.Equal(t, float64(610), vals["总可用量"], "500+80+30")
	require.Equal(t, float64(3), vals["物料数"])

	// 世界模型图:2 超节点 + 1 关系边
	g, err := f.eng.SandboxWorldGraph(ctx, 91, "tester", w.ID)
	require.NoError(t, err)
	require.Len(t, g["nodes"].([]map[string]any), 2)
	require.Len(t, g["edges"].([]map[string]any), 1)

	// 传播链:先制造效果再取图
	_, err = f.eng.ApplySimAction(ctx, 91, "tester", w.ID, f.actProd.ID,
		map[string]any{"qty": float64(10), "code": "M-001"}, "")
	require.NoError(t, err)
	pg, err := f.eng.SandboxPropagationGraph(ctx, 91, "tester", w.ID, 0, 0)
	require.NoError(t, err)
	kinds := map[string]int{}
	for _, n := range pg["nodes"].([]map[string]any) {
		kinds[n["kind"].(string)]++
	}
	require.GreaterOrEqual(t, kinds["SimAction"], 1)
	require.GreaterOrEqual(t, kinds["SimEntity"], 1)
	relNames := map[string]bool{}
	for _, e := range pg["edges"].([]map[string]any) {
		relNames[e["name"].(string)] = true
	}
	require.True(t, relNames["MODIFIES"], "L1 边语义=MODIFIES")
}

func TestSandboxSuggestAndCleanup(t *testing.T) {
	ctx := context.Background()
	f := setupSandbox(t)

	// 规则建议:来自行动 WHERE + 关系邻接
	sugs, err := f.eng.SuggestSimRules(ctx, 91, "tester", f.dom.ID)
	require.NoError(t, err)
	require.NotEmpty(t, sugs)
	require.Equal(t, "物料需求计划", sugs[0].WhenObject)
	require.Equal(t, "库存", sugs[0].ThenObject)
	require.False(t, sugs[0].Enabled, "建议不自动启用")

	// 采纳建议 → 保存生效
	sug := sugs[0]
	sug.Enabled = true
	sug.WhenValue = "50"
	saved, err := f.eng.SaveSimRule(ctx, 91, "tester", &sug)
	require.NoError(t, err)
	require.NotEmpty(t, saved.ID)

	// 非法算子拒绝
	bad := *saved
	bad.ID = ""
	bad.WhenOp = "like"
	_, err = f.eng.SaveSimRule(ctx, 91, "tester", &bad)
	require.Error(t, err)

	// 删除(软删)后列表为空
	require.NoError(t, f.eng.DeleteSimRule(ctx, 91, "tester", saved.ID))
	rules, _ := f.eng.ListSimRules(ctx, 91, "tester", f.dom.ID)
	require.Empty(t, rules)

	// 到期清理:retention=0 + updated_at 推老 → 归档清数据
	w := f.world(t, ctx)
	require.NoError(t, f.eng.repo.DB().Exec("UPDATE simulation_worlds SET retention_hours = 0, updated_at = datetime('now','-1 hour') WHERE id = ?", w.ID).Error)
	n := f.eng.CleanupExpiredWorlds(ctx, 91)
	require.Equal(t, 1, n)
	rows, _ := f.eng.sandboxRawEntities(ctx, w)
	require.Empty(t, rows, "到期世界数据应清空")
	w2, err := f.eng.getWorld(ctx, 91, w.ID)
	require.NoError(t, err)
	require.Equal(t, WorldArchived, w2.Status)
}

func TestSandboxArchiveGuard(t *testing.T) {
	ctx := context.Background()
	f := setupSandbox(t)
	w := f.world(t, ctx)
	require.NoError(t, f.eng.ArchiveWorld(ctx, 91, "tester", w.ID))
	_, err := f.eng.StepWorld(ctx, 91, "tester", w.ID, 1)
	require.Error(t, err, "归档后不能推进")
	_, err = f.eng.ApplySimAction(ctx, 91, "tester", w.ID, f.actProd.ID, map[string]any{"qty": 1, "code": "M-001"}, "")
	require.Error(t, err, "归档后不能施加行动")
}

// ---- 体验层:场景预设 / 假设注入 / KPI 对比 / 决策分叉 / 报告 ----

func TestSandboxScenarios(t *testing.T) {
	ctx := context.Background()
	f := setupSandbox(t)

	cards, err := f.eng.ListSandboxScenarios(ctx, 91, "tester", f.dom.ID)
	require.NoError(t, err)
	byKey := map[string]SandboxScenario{}
	for _, c := range cards {
		byKey[c.Key] = c
	}
	// fixture:库存类对象(物料需求计划) + 规则行动「下达生产计划」→ 低库存场景就绪
	inv := byKey["inventory_shock"]
	require.True(t, inv.Ready, "低库存场景应就绪: %v", inv.Missing)
	require.Len(t, inv.Plan, 1)
	require.Equal(t, f.actProd.ID, inv.Plan[0].ActionID)
	require.NotEmpty(t, inv.Title)
	// 其余两个场景在 fixture 域解析不到目标,应如实未就绪并给出原因
	for _, key := range []string{"equipment_overheat", "supplier_delay"} {
		require.False(t, byKey[key].Ready, "%s 不应就绪", key)
		require.NotEmpty(t, byKey[key].Missing)
	}

	// 应用:建世界 + T+1 排期行动事件
	w, applied, err := f.eng.ApplySandboxScenario(ctx, 91, "tester", f.dom.ID, "inventory_shock")
	require.NoError(t, err)
	require.NotEmpty(t, applied)
	require.Contains(t, w.Name, "低库存冲击生产")
	pending, _ := f.eng.sandboxEvents(ctx, w, EventPending)
	require.Len(t, pending, 1, "应排期 1 个行动事件")
	require.Equal(t, int64(1), pending[0].TickDue)

	// 未知场景 → 未找到
	_, _, err = f.eng.ApplySandboxScenario(ctx, 91, "tester", f.dom.ID, "no_such")
	require.ErrorIs(t, err, ErrNotFound)
}

func TestSandboxHypothesis(t *testing.T) {
	ctx := context.Background()
	f := setupSandbox(t)
	w := f.world(t, ctx)
	ents, _ := f.eng.sandboxRawEntities(ctx, w)
	var invEnt *SimulationEntity
	for i := range ents {
		if ents[i].ObjectName == "库存" && attrsOf(t, ents[i].Attrs)["available_qty"] != nil {
			invEnt = &ents[i]
			break
		}
	}
	require.NotNil(t, invEnt)

	// 正常注入:改克隆态 + 写 L1 效果(来源=假设) + 态势重算
	res, err := f.eng.ApplyHypothesis(ctx, 91, "tester", w.ID, invEnt.ID,
		map[string]any{"available_qty": float64(5)})
	require.NoError(t, err)
	require.Len(t, res.Effects, 1)
	require.Equal(t, hypothesisActionID, res.ActionID)
	row := &SimulationEntity{}
	require.NoError(t, f.eng.repo.DB().Where("id = ?", invEnt.ID).First(row).Error)
	require.InDelta(t, float64(5), attrsOf(t, row.Attrs)["available_qty"].(float64), 1e-9)
	effs, _ := f.eng.sandboxRecentEffects(ctx, w, 10)
	require.NotEmpty(t, effs)
	require.Equal(t, hypothesisActionID, effs[0].ActionID)
	var detail map[string]any
	require.NoError(t, json.Unmarshal(effs[0].Detail, &detail))
	require.Equal(t, true, detail["hypothesis"])

	// 掩码列拒绝:material_code 是 hash 列(物理列名与业务属性名都要拦)
	_, err = f.eng.ApplyHypothesis(ctx, 91, "tester", w.ID, invEnt.ID, map[string]any{"material_code": "X"})
	require.ErrorContains(t, err, "脱敏")
	_, err = f.eng.ApplyHypothesis(ctx, 91, "tester", w.ID, invEnt.ID, map[string]any{"物料编码": "X"})
	require.ErrorContains(t, err, "脱敏")

	// 归档世界拒绝
	require.NoError(t, f.eng.ArchiveWorld(ctx, 91, "tester", w.ID))
	_, err = f.eng.ApplyHypothesis(ctx, 91, "tester", w.ID, invEnt.ID, map[string]any{"available_qty": 1})
	require.Error(t, err)
}

func TestSandboxCompareKpiDelta(t *testing.T) {
	ctx := context.Background()
	f := setupSandbox(t)
	w, err := f.eng.CreateWorld(ctx, 91, "tester", f.dom.ID, "", &WorldConfig{
		TickMinutes: 30, SamplePerObject: 20,
		Kpis: []WorldKpi{{Name: "总可用量", Object: "库存", Attr: "可用量", Agg: "sum", Target: 600}},
	})
	require.NoError(t, err)
	cp, err := f.eng.SaveCheckpoint(ctx, 91, "tester", w.ID, "T0")
	require.NoError(t, err)

	// 注入假设:M-003 库存 30 → 130(总可用量 610 → 710);推进 1 tick 让"当前"
	// 侧读到新 tick 的 KPI 行(同 tick 多行不依赖 created_at 精度)。
	ents, _ := f.eng.sandboxRawEntities(ctx, w)
	for i := range ents {
		if attrsOf(t, ents[i].Attrs)["available_qty"] == float64(30) {
			_, err = f.eng.ApplyHypothesis(ctx, 91, "tester", w.ID, ents[i].ID, map[string]any{"available_qty": float64(130)})
			require.NoError(t, err)
		}
	}
	_, err = f.eng.StepWorld(ctx, 91, "tester", w.ID, 1)
	require.NoError(t, err)
	out, err := f.eng.CompareCheckpoints(ctx, 91, "tester", w.ID, cp.ID, "current")
	require.NoError(t, err)
	kpis, ok := out["kpi"].([]map[string]any)
	require.True(t, ok)
	require.Len(t, kpis, 1)
	require.Equal(t, "总可用量", kpis[0]["name"])
	from, okF := kpis[0]["from"].(float64)
	to, okT := kpis[0]["to"].(float64)
	require.True(t, okF && okT, "KPI 两侧都应有值: %v", kpis[0])
	require.InDelta(t, 610.0, from, 1e-9)
	require.InDelta(t, 710.0, to, 1e-9)
	require.InDelta(t, 100.0, kpis[0]["delta"].(float64), 1e-9)
}

func TestSandboxKpiHistPrune(t *testing.T) {
	ctx := context.Background()
	f := setupSandbox(t)
	w, err := f.eng.CreateWorld(ctx, 91, "tester", f.dom.ID, "", &WorldConfig{
		TickMinutes: 30, SamplePerObject: 20,
		Kpis: []WorldKpi{{Name: "总可用量", Object: "库存", Attr: "可用量", Agg: "sum"}},
	})
	require.NoError(t, err)
	// 6 × 50 tick = 300 次重算 → 修剪到 cap(200)
	for i := 0; i < 6; i++ {
		_, err = f.eng.StepWorld(ctx, 91, "tester", w.ID, 50)
		require.NoError(t, err)
	}
	var n int64
	f.eng.repo.DB().Model(&SimulationKpiHist{}).Where("world_id = ?", w.ID).Count(&n)
	require.LessOrEqual(t, n, int64(sandboxKpiHistCap), "KPI 历史应修剪到上限")
}

func TestSandboxForkFromDecision(t *testing.T) {
	ctx := context.Background()
	f := setupSandbox(t)

	// 行动类审计(kg.action,Target=action:<名>) → 分叉
	f.eng.audit(ctx, 91, "tester", "kg.action", "action:下达生产计划", map[string]any{"run": "r-1", "httpStatus": float64(200)})
	audits, _ := f.eng.repo.ListAudits(ctx, 91, 10)
	var auditID string
	for _, a := range audits {
		if a.Action == "kg.action" {
			auditID = a.ID
		}
	}
	require.NotEmpty(t, auditID)
	w, act, err := f.eng.CreateWorldFromDecision(ctx, 91, "tester", auditID, "")
	require.NoError(t, err)
	require.Equal(t, f.actProd.ID, act.ID)
	require.Contains(t, w.Name, "分叉·下达生产计划")
	cps, _ := f.eng.ListCheckpoints(ctx, 91, "tester", w.ID)
	require.Len(t, cps, 1, "分叉应自动保存基线检查点")
	require.Equal(t, "分叉基线 T0", cps[0].Name)

	// 非行动类决策 → 明确报错
	f.eng.audit(ctx, 91, "tester", "kg.query", "tool:kg_query", map[string]any{"rows": float64(3)})
	audits, _ = f.eng.repo.ListAudits(ctx, 91, 10)
	var qID string
	for _, a := range audits {
		if a.Action == "kg.query" {
			qID = a.ID
		}
	}
	_, _, err = f.eng.CreateWorldFromDecision(ctx, 91, "tester", qID, "")
	require.ErrorContains(t, err, "行动类决策")

	// 未知审计 → 未找到
	_, _, err = f.eng.CreateWorldFromDecision(ctx, 91, "tester", "no-such-audit", "")
	require.ErrorIs(t, err, ErrNotFound)
}

func TestSandboxReport(t *testing.T) {
	ctx := context.Background()
	f := setupSandbox(t)
	w, _, err := f.eng.ApplySandboxScenario(ctx, 91, "tester", f.dom.ID, "inventory_shock")
	require.NoError(t, err)
	// 推进到 T2 让排期行动落地,并注入一个假设
	_, err = f.eng.StepWorld(ctx, 91, "tester", w.ID, 2)
	require.NoError(t, err)
	ents, _ := f.eng.sandboxRawEntities(ctx, w)
	for i := range ents {
		if ents[i].ObjectName == "库存" {
			_, err = f.eng.ApplyHypothesis(ctx, 91, "tester", w.ID, ents[i].ID, map[string]any{"available_qty": float64(999)})
			require.NoError(t, err)
			break
		}
	}
	text, err := f.eng.SandboxReport(ctx, 91, "tester", w.ID)
	require.NoError(t, err)
	for _, section := range []string{
		"# 沙盘推演报告", "## 世界概要", "## 态势与风险", "## KPI",
		"## 行动与假设", "## 规则传播", "业务数据库零写入", "假设注入",
	} {
		require.Contains(t, text, section, "报告缺章节: %s", section)
	}
}

// G0 沙盘旁路修补:世界级操作必须过域授权矩阵——无授权用户连列表都看不到,
// viewer 可读不可写,editor/owner 才能推进与注入。此前仅场景应用与报告有校验。
func TestSandboxWorldAuthorization(t *testing.T) {
	f := setupSandbox(t)
	ctx := context.Background()
	const outsider = "stranger"
	const viewer = "viewer"
	require.NoError(t, f.eng.repo.DB().Create(&Grant{ID: newID(), TenantID: 91, DomainID: f.dom.ID,
		SubjectType: SubjectUser, SubjectID: viewer, Role: GrantViewer}).Error)

	// 无授权:列表不可见、建世界被拒
	worlds, err := f.eng.ListWorlds(ctx, 91, outsider)
	require.NoError(t, err)
	require.Empty(t, worlds, "无授权用户看不到任何世界")
	_, err = f.eng.CreateWorld(ctx, 91, outsider, f.dom.ID, "", nil)
	require.Error(t, err, "无授权用户不能创建世界")

	// tester 建世界后:viewer 可读不可写
	_, err = f.eng.CreateWorld(ctx, 91, "tester", f.dom.ID, "", nil)
	require.NoError(t, err)
	worlds, err = f.eng.ListWorlds(ctx, 91, viewer)
	require.NoError(t, err)
	require.NotEmpty(t, worlds)
	w := worlds[0]
	_, err = f.eng.GetWorldState(ctx, 91, viewer, w.ID)
	require.NoError(t, err, "viewer 可以读世界状态")
	_, err = f.eng.StepWorld(ctx, 91, viewer, w.ID, 1)
	require.Error(t, err, "viewer 不能推进世界")
	_, err = f.eng.ApplyHypothesis(ctx, 91, viewer, w.ID, "any-entity", map[string]any{"x": 1.0})
	require.Error(t, err, "viewer 不能注入假设")
	_, err = f.eng.ApplySimAction(ctx, 91, viewer, w.ID, f.actProd.ID, nil, "")
	require.Error(t, err, "viewer 不能施加行动")

	// owner(建域者 tester):读写皆可
	_, err = f.eng.StepWorld(ctx, 91, "tester", w.ID, 1)
	require.NoError(t, err)
}

func TestSandboxKpiFilterOpAliasesAndUnknownRejected(t *testing.T) {
	// 别名归一:=/==/eq → equals,!=/<>/neq → notEquals,>/>=/</<= 直映射。
	for op, want := range map[string]string{
		"=": "equals", "==": "equals", " eq ": "equals", "EQ": "equals",
		"!=": "notEquals", "<>": "notEquals", "neq": "notEquals",
		">": "gt", ">=": "gte", "<": "lt", "<=": "lte",
	} {
		got, ok := normalizeKpiFilterOp(op)
		require.True(t, ok, op)
		require.Equal(t, want, got, op)
	}
	_, ok := normalizeKpiFilterOp("contains")
	require.False(t, ok)

	// 运行时:别名照常生效,未知操作符按不匹配处理(绝不误收行)。
	attrs := map[string]any{"state": "sale"}
	colMap := map[string]string{"销售订单.state": "state"}
	require.True(t, sandboxKpiFilterPass(attrs, colMap, "销售订单", &WorldKpiFilter{Attr: "state", Op: "=", Value: "sale"}))
	require.True(t, sandboxKpiFilterPass(attrs, colMap, "销售订单", &WorldKpiFilter{Attr: "state", Op: "eq", Value: "SALE"}))
	require.False(t, sandboxKpiFilterPass(attrs, colMap, "销售订单", &WorldKpiFilter{Attr: "state", Op: "like", Value: "sale"}))

	// 建世界:未知操作符点名拒绝,而不是 KPI 静默清零。
	f := setupSandbox(t)
	_, err := f.eng.CreateWorld(context.Background(), 91, "tester", f.dom.ID, "", &WorldConfig{
		Kpis: []WorldKpi{{Name: "可用量", Object: "库存", Attr: "available_qty", Agg: "sum",
			Filter: &WorldKpiFilter{Attr: "available_qty", Op: "like", Value: "100"}}},
	})
	require.ErrorContains(t, err, "过滤操作符")
}
