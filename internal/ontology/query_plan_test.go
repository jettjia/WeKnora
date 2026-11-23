package ontology

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/cubemodel"
	"github.com/Tencent/WeKnora/internal/ontology/dbinspector"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func planTestView() *PublishedReadView {
	spec := cubemodel.SourceSpec{TenantID: 91, Objects: []cubemodel.ObjectSpec{{
		ID: "obj-am", Name: "发票", Dialect: "postgres", Table: "account_move",
		Attributes: []cubemodel.AttributeSpec{
			{ID: "a-am", Column: "amount", Type: "number"},
			{ID: "a-mt", Column: "move_type", Type: "string"},
		},
		Where: []cubemodel.ScopeFilterSpec{{AttributeID: "a-mt", Operator: "equals", Values: []string{"out_invoice"}}},
		Metrics: []cubemodel.MetricSpec{{
			ID: "m-inv", Type: "sum", AttributeID: "a-am",
			Filters: []cubemodel.ScopeFilterSpec{{AttributeID: "a-mt", Operator: "equals", Values: []string{"posted"}}},
		}},
	}}}
	return &PublishedReadView{versionID: "ver-1", state: &elementState{Cube: &CubePublication{Spec: spec}}}
}

// B1(v4 必修④):planId 是 canonical 语义哈希——同参数+同版本 → 同 planId;
// modelVersion 变了 → planId 变。运行时字段(artifact 等)不在 IR 里,无从参与。
func TestSemanticPlanIDCanonical(t *testing.T) {
	view := planTestView()
	business := CubeBusinessQuery{Kind: "aggregate", ObjectID: "obj-am", MetricIDs: []string{"m-inv"}}
	first := buildSemanticPlan(view, business, &cubeMaterial{}, map[string]bool{"obj-am": true})
	second := buildSemanticPlan(view, business, &cubeMaterial{}, map[string]bool{"obj-am": true})
	id1, err := SemanticPlanID(first)
	require.NoError(t, err)
	id2, err := SemanticPlanID(second)
	require.NoError(t, err)
	require.Equal(t, id1, id2)
	require.Len(t, id1, 16)

	// modelVersionId 变 → planId 变(版本是语义的一部分)。
	otherVersion := planTestView()
	otherVersion.versionID = "ver-2"
	id3, err := SemanticPlanID(buildSemanticPlan(otherVersion, business, &cubeMaterial{}, nil))
	require.NoError(t, err)
	require.NotEqual(t, id1, id3)

	// canonical 里没有运行时字段:raw plan 的顶层键固定为语义集合。
	raw, err := json.Marshal(first)
	require.NoError(t, err)
	var keys map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(raw, &keys))
	for _, key := range []string{"kind", "objectId", "measures", "objectWhere", "modelVersionId"} {
		require.Contains(t, keys, key)
	}
	require.NotContains(t, keys, "artifactId")
	require.NotContains(t, keys, "createdAt")
}

// B1/B2 行语义:同 planId 重复查询 → 一行,last_seen 刷新;重发布(artifact 变)
// → planId 不变,行的 artifact_id 刷新。
func TestQueryPlanUpsertB1B2(t *testing.T) {
	_, r := newTestEngine(t)
	ctx := context.Background()
	view := planTestView()
	business := CubeBusinessQuery{Kind: "aggregate", ObjectID: "obj-am", MetricIDs: []string{"m-inv"}}
	plan := buildSemanticPlan(view, business, &cubeMaterial{}, nil)
	planID, err := SemanticPlanID(plan)
	require.NoError(t, err)
	raw, err := json.Marshal(plan)
	require.NoError(t, err)

	now := time.Now().UTC()
	require.NoError(t, r.UpsertQueryPlan(ctx, QueryPlan{TenantID: 91, PlanID: planID,
		CreatedAt: now, LastSeenAt: now, ArtifactID: "artifact-1", Plan: types.JSON(raw)}))
	first, err := r.GetQueryPlan(ctx, 91, planID)
	require.NoError(t, err)
	require.Equal(t, "artifact-1", first.ArtifactID)

	later := now.Add(2 * time.Hour)
	require.NoError(t, r.UpsertQueryPlan(ctx, QueryPlan{TenantID: 91, PlanID: planID,
		CreatedAt: now, LastSeenAt: later, ArtifactID: "artifact-2", Plan: types.JSON(raw)}))
	rows := []QueryPlan{}
	require.NoError(t, r.DB().Where("tenant_id = ?", 91).Find(&rows).Error)
	require.Len(t, rows, 1, "同 planId 重复查询不得产生新行(B1)")
	require.Equal(t, "artifact-2", rows[0].ArtifactID, "重发布后 artifact_id 刷新(B2)")
	require.True(t, rows[0].LastSeenAt.After(rows[0].CreatedAt), "last_seen 必须前进")

	// 不同 planId 是不同行。
	other := plan
	other.Kind = "detail"
	otherID, err := SemanticPlanID(other)
	require.NoError(t, err)
	require.NoError(t, r.UpsertQueryPlan(ctx, QueryPlan{TenantID: 91, PlanID: otherID,
		CreatedAt: now, LastSeenAt: now, ArtifactID: "artifact-1", Plan: types.JSON(raw)}))
	require.NoError(t, r.DB().Where("tenant_id = ?", 91).Find(&rows).Error)
	require.Len(t, rows, 2)
}

// B3(§5.2):改度量 scope → Diff.Changed 必含该 scope;改 where → scope 条目
// 指向对象;新增对象 → Added;P0 门禁范围 = 变更对象集。
func TestPublishDiffClassifiesScopeChange(t *testing.T) {
	_, r := newTestEngine(t)
	ctx := context.Background()
	base := planTestView().state

	// 首次发布:无上一版 → Added-only,changed=nil(门禁评估全部)。
	changed, diff, err := publishSemanticDiff(ctx, r, 91, base)
	require.NoError(t, err)
	require.Nil(t, changed)
	require.NotNil(t, diff)
	require.Len(t, diff.Added, 1)
	require.Empty(t, diff.Changed)
	v1 := &Version{ID: newID(), TenantID: 91, Version: "v1.0.0", Snapshot: types.JSON(mustMarshal(base))}
	require.NoError(t, r.CreateVersion(ctx, v1))
	// 与 v1 相同 → 空变更集(非 nil),diff 三段皆空。
	changed, diff, err = publishSemanticDiff(ctx, r, 91, base)
	require.NoError(t, err)
	require.Empty(t, changed)
	require.Empty(t, diff.Added)
	require.Empty(t, diff.Changed)

	// 第二版:工作区改度量 filters(合法值变更),latest 仍是 v1 → Changed 含
	// scope 条目(度量粒度);diff 后才落 v2,模拟「工作区领先于已发布」。
	next := planTestView().state
	spec := next.Cube.Spec.Objects[0]
	spec.Metrics[0].Filters = []cubemodel.ScopeFilterSpec{{AttributeID: "a-mt", Operator: "equals", Values: []string{"posted", "in_invoice"}}}
	next.Cube.Spec.Objects[0] = spec
	changed, diff, err = publishSemanticDiff(ctx, r, 91, next)
	require.NoError(t, err)
	require.Equal(t, map[string]bool{"obj-am": true}, changed, "门禁范围=变更对象")
	require.Len(t, diff.Changed, 1)
	require.Equal(t, "scope", diff.Changed[0].Kind)
	require.Equal(t, "m-inv", diff.Changed[0].ID)
	require.Contains(t, string(diff.Changed[0].Before), "posted")
	require.Contains(t, string(diff.Changed[0].After), "in_invoice")
	require.NoError(t, r.CreateVersion(ctx, &Version{ID: newID(), TenantID: 91, Version: "v1.0.1", Snapshot: types.JSON(mustMarshal(next))}))

	// 第三版:工作区在 v2 基础上只改对象 where → scope 条目指向对象本身。
	third := planTestView().state
	spec3 := third.Cube.Spec.Objects[0]
	spec3.Metrics[0].Filters = next.Cube.Spec.Objects[0].Metrics[0].Filters // 保持 v2 的指标口径
	spec3.Where = []cubemodel.ScopeFilterSpec{{AttributeID: "a-mt", Operator: "equals", Values: []string{"entry"}}}
	third.Cube.Spec.Objects[0] = spec3
	_, diff, err = publishSemanticDiff(ctx, r, 91, third)
	require.NoError(t, err)
	require.Len(t, diff.Changed, 1)
	require.Equal(t, "scope", diff.Changed[0].Kind)
	require.Equal(t, "obj-am", diff.Changed[0].ID)
}

// 端到端一发:发布向导的 result.Diff 随发布返回——改度量 scope → Changed 含
// scope 条目(B3);无 Cube 能力的发布 diff 为 nil(§5.2:diff 只描述语义变更)。
func TestPublishResultCarriesDiff(t *testing.T) {
	e, r := newTestEngine(t)
	ctx := context.Background()
	o, a := deliveryObject(t, e)
	// 无 Cube 映射的发布:Diff 为 nil(没有语义变更可描述)。
	bare, err := e.Publish(ctx, 7, "tester", "bare")
	require.NoError(t, err)
	require.True(t, bare.Published)
	require.Nil(t, bare.Diff)

	// 建度量 + 映射(带指标过滤),发布 → Added 含该对象;改过滤值 → Changed 含 scope。
	conn := &Connection{ID: newID(), TenantID: 7, Name: "source", Kind: ConnKindDB,
		DBType: "mysql", Database: "business", Host: "never-connect.invalid", Port: 1, Status: ConnOK}
	conn.StructureSnapshot = types.JSON(mustMarshal([]SnapshotTable{{Schema: "business", Name: "records",
		Columns: []dbinspector.ColumnSchema{{Name: "id"}, {Name: "amount"}, {Name: "state"}}}}))
	require.NoError(t, r.CreateConnection(ctx, conn))
	amount := &Attribute{ID: newID(), TenantID: 7, ObjectID: o.ID, Name: "金额", Type: AttrDecimal, Bind: "source.records.amount"}
	require.NoError(t, r.CreateAttribute(ctx, amount))
	state := &Attribute{ID: newID(), TenantID: 7, ObjectID: o.ID, Name: "状态", Type: AttrString, Bind: "source.records.state"}
	require.NoError(t, r.CreateAttribute(ctx, state))
	metric, err := e.CreateMetric(ctx, 7, "tester", &Metric{ObjectID: o.ID, Name: "金额合计", Expr: "SUM(records.amount)"})
	require.NoError(t, err)
	def := CubeObjectMappingDefinition{
		PrimaryKeyAttributeIDs: []string{a.ID},
		Metrics: []CubeMetricMapping{{
			MetricID: metric.ID, Aggregation: "sum", AttributeID: amount.ID,
			Filters: []CubeScopeFilter{{AttributeID: state.ID, Operator: "equals", Values: []string{"v1"}}},
		}},
	}
	_, err = e.SaveCubeObjectMapping(ctx, 7, "tester", o.ID, def)
	require.NoError(t, err)
	first, err := e.Publish(ctx, 7, "tester", "v1")
	require.NoError(t, err)
	require.True(t, first.Published)
	require.NotNil(t, first.Diff)
	require.Len(t, first.Diff.Added, 1, "首次携带 Cube 能力 → 对象记 Added")

	def.Metrics[0].Filters[0].Values = []string{"v2"}
	_, err = e.SaveCubeObjectMapping(ctx, 7, "tester", o.ID, def)
	require.NoError(t, err)
	second, err := e.Publish(ctx, 7, "tester", "v2")
	require.NoError(t, err)
	require.True(t, second.Published)
	require.NotNil(t, second.Diff)
	require.Len(t, second.Diff.Changed, 1)
	require.Equal(t, "scope", second.Diff.Changed[0].Kind)
	require.Equal(t, metric.ID, second.Diff.Changed[0].ID)
	require.Contains(t, string(second.Diff.Changed[0].Before), "v1")
	require.Contains(t, string(second.Diff.Changed[0].After), "v2")
}

func mustMarshal(v any) []byte {
	raw, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return raw
}

// P2-1(验收方发现):planId 必须归一 filter/measures 顺序——AND 连接词顺序无关,
// [A=1,B=2] 与 [B=2,A=1] 是同一个计划,不是两个。
func TestSemanticPlanIDNormalizesOrder(t *testing.T) {
	view := planTestView()
	base := CubeBusinessQuery{Kind: "aggregate", ObjectID: "obj-am", MetricIDs: []string{"m-inv"},
		Filters: []CubeQueryFilter{
			{AttributeID: "a-mt", Operator: "equals", Values: []string{"out_invoice"}},
			{AttributeID: "a-am", Operator: "gt", Values: []string{"10"}},
		}}
	swapped := CubeBusinessQuery{Kind: "aggregate", ObjectID: "obj-am", MetricIDs: []string{"m-inv"},
		Filters: []CubeQueryFilter{
			{AttributeID: "a-am", Operator: "gt", Values: []string{"10"}},
			{AttributeID: "a-mt", Operator: "equals", Values: []string{"out_invoice"}},
		}}
	idA, err := SemanticPlanID(buildSemanticPlan(view, base, &cubeMaterial{}, nil))
	require.NoError(t, err)
	idB, err := SemanticPlanID(buildSemanticPlan(view, swapped, &cubeMaterial{}, nil))
	require.NoError(t, err)
	require.Equal(t, idA, idB, "等价请求必须归一到同一 planId")

	// 度量顺序同样归一。
	multi := CubeBusinessQuery{Kind: "aggregate", ObjectID: "obj-am", MetricIDs: []string{"m-inv", "m-x"}}
	multiSwapped := CubeBusinessQuery{Kind: "aggregate", ObjectID: "obj-am", MetricIDs: []string{"m-x", "m-inv"}}
	view2 := planTestView()
	spec := view2.state.Cube.Spec.Objects[0]
	spec.Metrics = append(spec.Metrics, cubemodel.MetricSpec{ID: "m-x", Type: "count"})
	view2.state.Cube.Spec.Objects[0] = spec
	idC, err := SemanticPlanID(buildSemanticPlan(view2, multi, &cubeMaterial{}, nil))
	require.NoError(t, err)
	idD, err := SemanticPlanID(buildSemanticPlan(view2, multiSwapped, &cubeMaterial{}, nil))
	require.NoError(t, err)
	require.Equal(t, idC, idD)

	// 归一只影响键:语义差异仍分叉(filter 值不同)。
	different := base
	different.Filters[1].Values = []string{"11"}
	idE, err := SemanticPlanID(buildSemanticPlan(view, different, &cubeMaterial{}, nil))
	require.NoError(t, err)
	require.NotEqual(t, idA, idE)
}

// 工程债①:行动运行保留——终态超期清理,非终态(pending/approved/executing)
// 无论多旧都不动,新的终态也不动。
func TestDeleteExpiredActionRuns(t *testing.T) {
	_, r := newTestEngine(t)
	ctx := context.Background()
	stale := time.Now().Add(-48 * time.Hour)
	fresh := time.Now()
	runs := []ActionRun{
		{ID: newID(), TenantID: 91, Status: RunSuccess, CreatedAt: stale, UpdatedAt: stale},
		{ID: newID(), TenantID: 91, Status: RunFailed, CreatedAt: stale, UpdatedAt: stale},
		{ID: newID(), TenantID: 91, Status: RunRejected, CreatedAt: stale, UpdatedAt: stale},
		{ID: newID(), TenantID: 91, Status: RunPending, CreatedAt: stale, UpdatedAt: stale},
		{ID: newID(), TenantID: 91, Status: RunExecuting, CreatedAt: stale, UpdatedAt: stale},
		{ID: newID(), TenantID: 91, Status: RunSuccess, CreatedAt: fresh, UpdatedAt: fresh},
	}
	for i := range runs {
		require.NoError(t, r.CreateRun(ctx, &runs[i]))
	}
	removed, err := r.DeleteExpiredActionRuns(ctx, time.Now().Add(-24*time.Hour))
	require.NoError(t, err)
	require.EqualValues(t, 3, removed, "只清三个终态超期运行")
	left := []ActionRun{}
	require.NoError(t, r.DB().Where("tenant_id = ?", 91).Order("created_at").Find(&left).Error)
	require.Len(t, left, 3)
	statuses := map[string]bool{}
	for _, run := range left {
		statuses[run.Status] = true
	}
	require.True(t, statuses[RunPending] && statuses[RunExecuting] && statuses[RunSuccess])
}

// T1 卫生 #3:聚合健康——sqlite 引擎下 postgres 可探、cube/engine 未配置记 disabled。
func TestHealthReport(t *testing.T) {
	e, _ := newTestEngine(t)
	// 环境无关:本机 shell 可能导出 ONTOLOGY_ENGINE_URL(指向真实容器),
	// 单测固定为未配置,只验证探针骨架。
	e.cfg.EngineURL = ""
	e.cube = nil
	report := e.HealthReport(context.Background())
	t.Logf("health dependencies: %+v", report.Dependencies)
	require.Equal(t, "ok", report.Status)
	byName := map[string]DependencyHealth{}
	for _, dep := range report.Dependencies {
		byName[dep.Name] = dep
	}
	require.Equal(t, "ok", byName["postgres"].Status)
	require.Equal(t, "disabled", byName["cube"].Status)
	require.Equal(t, "disabled", byName["engine"].Status)
}
