package ontology

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/cubemodel"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func gateTestSpec() cubemodel.ObjectSpec {
	spec := profileTestSpec()
	spec.Metrics = []cubemodel.MetricSpec{{
		ID: "m-inv", Type: "sum", AttributeID: "a-am",
		Filters: []cubemodel.ScopeFilterSpec{{AttributeID: "a-st", Operator: "equals", Values: []string{"posted"}}},
	}}
	return spec
}

func gateTestSnap(spec cubemodel.ObjectSpec) *elementState {
	return &elementState{Cube: &CubePublication{Spec: cubemodel.SourceSpec{
		TenantID: 91, Objects: []cubemodel.ObjectSpec{spec},
	}}}
}

func gateTestProfiles(t *testing.T, r *Repository, mutate func(*ColumnProfile)) {
	t.Helper()
	now := time.Now().UTC()
	mk := func(attrID string, hit int64, distinct int, truncated bool, top string) ColumnProfile {
		p := ColumnProfile{
			TenantID: 91, ObjectID: "obj-am", AttributeID: attrID, Status: "ok",
			ProfiledAt: now, SampleRows: 100, HitRows: hit,
			DistinctInSample: distinct, Truncated: truncated,
			TopValues: types.JSON(top), OthersCount: 0,
		}
		if mutate != nil {
			mutate(&p)
		}
		return p
	}
	profiles := []ColumnProfile{
		mk("a-mt", 37, 5, false, `[{"v":"out_invoice","c":37},{"v":"out_refund","c":21},{"v":"entry","c":20},{"v":"in_invoice","c":12},{"v":"in_refund","c":10}]`),
		mk("a-st", 37, 3, false, `[{"v":"posted","c":37},{"v":"draft","c":40},{"v":"cancel","c":23}]`),
	}
	require.NoError(t, r.UpsertColumnProfiles(context.Background(), 91, profiles))
}

func gateTestAttrs() []Attribute {
	return []Attribute{
		{ID: "a-mt", ObjectID: "obj-am", Name: "单据类型", Type: AttrString},
		{ID: "a-st", ObjectID: "obj-am", Name: "状态", Type: AttrString},
		{ID: "a-am", ObjectID: "obj-am", Name: "含税合计", Type: AttrDecimal},
	}
}

func TestSemanticGateBlocksInvalidScopeValue(t *testing.T) {
	e, r := newTestEngine(t)
	t.Setenv("ONTOLOGY_SEM_GATE", "true")
	gateTestProfiles(t, r, nil)
	spec := gateTestSpec()
	// G2b:where 值拼写错误 → 硬拦
	spec.Where = []cubemodel.ScopeFilterSpec{{AttributeID: "a-mt", Operator: "equals", Values: []string{"sela"}}}
	findings := e.computeSemanticFindings(context.Background(), 91, gateTestSnap(spec), nil)
	require.Len(t, findings.Blockers, 1)
	require.Contains(t, findings.Blockers[0].Reason, "sela")
}

func TestSemanticGateDegradesOnTruncatedProfile(t *testing.T) {
	e, r := newTestEngine(t)
	t.Setenv("ONTOLOGY_SEM_GATE", "true")
	// a-mt 截断:distinct 集合不完整,值域闸必须降级,不许拿不完整采样硬拦
	gateTestProfiles(t, r, func(p *ColumnProfile) {
		if p.AttributeID == "a-mt" {
			p.Truncated = true
		}
	})
	spec := gateTestSpec()
	spec.Where = []cubemodel.ScopeFilterSpec{{AttributeID: "a-mt", Operator: "equals", Values: []string{"sela"}}}
	findings := e.computeSemanticFindings(context.Background(), 91, gateTestSnap(spec), nil)
	require.Empty(t, findings.Blockers, "截断画像不得硬拦")
}

// TestSemanticGateBlocksEmptyWhereHit(R7 修订):G2a 改为发布期实时探测。
// 两个值都真实存在(值域闸放行),但 AND 交集为空 → 硬拦;判定对象是候选
// where 本身,与旧画像 hit_rows 无关(后者曾漏放 R7、又反向卡死正确映射)。
func TestSemanticGateBlocksEmptyWhereLive(t *testing.T) {
	e, r := newTestEngine(t)
	t.Setenv("ONTOLOGY_SEM_GATE", "true")
	gateTestProfiles(t, r, nil)

	// 源库:只有 out_invoice/posted 行 —— out_invoice∩draft 为空交集。
	src, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "probe.db")), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, src.Exec("CREATE TABLE account_move (move_type TEXT, state TEXT, amount REAL)").Error)
	for i := 0; i < 8; i++ {
		require.NoError(t, src.Exec("INSERT INTO account_move VALUES ('out_invoice','posted',100)").Error)
	}
	require.NoError(t, src.Exec("INSERT INTO account_move VALUES ('entry','draft',5)").Error)
	e.dbReadOpen = func(context.Context, *Connection) (*gorm.DB, func(), error) {
		return src, func() {}, nil
	}
	require.NoError(t, r.CreateConnection(context.Background(), &Connection{
		ID: newID(), TenantID: 91, Name: "probeconn", Kind: ConnKindDB, DBType: "postgres", Status: ConnOK,
	}))

	// R7 场景:where = [单据类型=out_invoice, 状态=draft] —— 值各自合法,交集恒空。
	spec := gateTestSpec()
	spec.Where = []cubemodel.ScopeFilterSpec{
		{AttributeID: "a-mt", Operator: "equals", Values: []string{"out_invoice"}},
		{AttributeID: "a-st", Operator: "equals", Values: []string{"draft"}},
	}
	boundSnap := gateTestSnap(spec)
	attrs := gateTestAttrs()
	for i := range attrs {
		attrs[i].Bind = "probeconn.demo.account_move." + strings.ToLower(attrs[i].ID)
	}
	boundSnap.Attributes = attrs
	blockers := e.probeChangedWhereDomains(context.Background(), 91, boundSnap, nil)
	// R8 起行域与指标口径分别探:该规格下行域与指标口径双双恒空 → 两条 blocker。
	require.Len(t, blockers, 2)
	require.Contains(t, blockers[0].Reason, "行域恒空（实时探测）")
	require.Contains(t, blockers[1].Reason, "候选口径交集为 0 行")

	// 正确 where(有行) → 不拦。
	okSpec := gateTestSpec()
	okSnap := gateTestSnap(okSpec)
	okSnap.Attributes = attrs
	require.Empty(t, e.probeChangedWhereDomains(context.Background(), 91, okSnap, nil))

	// 变更集外不探测(scope 限定)。
	require.Empty(t, e.probeChangedWhereDomains(context.Background(), 91, boundSnap, map[string]bool{"obj-other": true}))
}

func TestSemanticGateForcedAcknowledgement(t *testing.T) {
	e, r := newTestEngine(t)
	t.Setenv("ONTOLOGY_SEM_GATE", "true")
	gateTestProfiles(t, r, nil)
	// 加一个未被任何 scope 引用的低基数 string 列 → G3a 警告
	spec := gateTestSpec()
	spec.Attributes = append(spec.Attributes, cubemodel.AttributeSpec{ID: "a-ch", Column: "channel", Type: "string"})
	attrs := append(gateTestAttrs(), Attribute{ID: "a-ch", ObjectID: "obj-am", Name: "渠道", Type: AttrString})
	snap := gateTestSnap(spec)
	snap.Attributes = attrs
	require.NoError(t, r.UpsertColumnProfiles(context.Background(), 91, []ColumnProfile{{
		TenantID: 91, ObjectID: "obj-am", AttributeID: "a-ch", Status: "ok",
		ProfiledAt: time.Now().UTC(), SampleRows: 100, HitRows: 100,
		DistinctInSample: 2, TopValues: types.JSON(`[{"v":"online","c":60},{"v":"offline","c":40}]`),
	}}))

	findings := e.computeSemanticFindings(context.Background(), 91, snap, nil)
	require.Empty(t, findings.Blockers)
	require.NotEmpty(t, findings.Warnings)

	// 未确认 → 422 blocker;确认 → 放行 + BindingWarnings 留痕
	result := &PublishResult{}
	applyAcknowledgedWarnings(result, findings, nil)
	require.Len(t, result.Blockers, 1)
	require.Equal(t, "warnings", result.Blockers[0].Section)
	require.Contains(t, result.Blockers[0].Reason, "acknowledgedWarnings")

	result2 := &PublishResult{}
	acks := make([]string, 0, len(findings.Warnings))
	for _, w := range findings.Warnings {
		acks = append(acks, w.Fingerprint)
	}
	applyAcknowledgedWarnings(result2, findings, acks)
	require.Empty(t, result2.Blockers)
	require.Len(t, result2.BindingWarnings, len(findings.Warnings))
	require.Contains(t, result2.BindingWarnings[0], findings.Warnings[0].Fingerprint)
}

func TestSemanticGateWarnsHitRate(t *testing.T) {
	e, r := newTestEngine(t)
	t.Setenv("ONTOLOGY_SEM_GATE", "true")
	gateTestProfiles(t, r, nil)
	findings := e.computeSemanticFindings(context.Background(), 91, gateTestSnap(gateTestSpec()), nil)
	require.Empty(t, findings.Blockers)
	require.Len(t, findings.Warnings, 1)
	require.Contains(t, findings.Warnings[0].Text, "37%")
	require.Contains(t, findings.Warnings[0].Text, "out_refund")
}

func TestSemanticGateOffByDefault(t *testing.T) {
	e, r := newTestEngine(t)
	gateTestProfiles(t, r, nil)
	spec := gateTestSpec()
	spec.Where = []cubemodel.ScopeFilterSpec{{AttributeID: "a-mt", Operator: "equals", Values: []string{"sela"}}}
	findings := e.computeSemanticFindings(context.Background(), 91, gateTestSnap(spec), nil)
	require.Empty(t, findings.Blockers)
	require.Empty(t, findings.Warnings)
	// 指纹稳定性:同一事实重复计算指纹一致(v4 ⚑1)
	w1 := semanticWarningFingerprint("g3a", "o", "a", "1/1/1/x")
	w2 := semanticWarningFingerprint("g3a", "o", "a", "1/1/1/x")
	require.True(t, strings.HasPrefix(w1, "") && w1 == w2)
}

// P0-B2:findings 只算本次变更范围——变更集外的对象即使有同样的事实也不产警告,
// 「改明鸿域被 24 条无关警告挡住」不再发生。
func TestSemanticGateScopedToChangedObjects(t *testing.T) {
	e, r := newTestEngine(t)
	t.Setenv("ONTOLOGY_SEM_GATE", "true")
	gateTestProfiles(t, r, nil)
	// 两个对象规格相同(都会触发 G3a),但只有 obj-am 在变更集里。
	changed := gateTestSpec()
	other := gateTestSpec()
	other.ID = "obj-other"
	other.Name = "另一对象"
	snap := &elementState{Cube: &CubePublication{Spec: cubemodel.SourceSpec{
		TenantID: 91, Objects: []cubemodel.ObjectSpec{changed, other},
	}}}
	findings := e.computeSemanticFindings(context.Background(), 91, snap, map[string]bool{"obj-am": true})
	require.NotEmpty(t, findings.Warnings)
	for _, w := range findings.Warnings {
		require.Contains(t, w.Text, "「发票」")
		require.NotContains(t, w.Text, "另一对象")
	}
	// scope=nil(首次发布)评估全部:两个对象的警告都出现。
	findingsAll := e.computeSemanticFindings(context.Background(), 91, snap, nil)
	require.NotEmpty(t, findingsAll.Warnings)
	require.True(t, len(findingsAll.Warnings) > len(findings.Warnings))
}

// P0-B1/G2c:变更对象无新鲜画像 → 具名警告;非DB源(run=skipped)豁免;
// 画像恢复后警告自然消失。
func TestSemanticGateCoverageWarning(t *testing.T) {
	e, r := newTestEngine(t)
	t.Setenv("ONTOLOGY_SEM_GATE", "true")
	spec := gateTestSpec()
	snap := gateTestSnap(spec)

	// 从未画像(无 run、无画像) → 警告 fact=none
	findings := e.computeSemanticFindings(context.Background(), 91, snap, nil)
	require.Len(t, findings.Warnings, 1)
	require.Contains(t, findings.Warnings[0].Text, "从未画像")

	// run=error(如断网) → 警告 fact=error,指纹不同
	require.NoError(t, r.UpsertProfileRun(context.Background(), ProfileRun{
		TenantID: 91, ObjectID: "obj-am", Status: "error", Reason: "profile_failed",
		ProfiledAt: time.Now().UTC(), Error: "dial tcp refused",
	}))
	findingsErr := e.computeSemanticFindings(context.Background(), 91, snap, nil)
	require.Len(t, findingsErr.Warnings, 1)
	require.Contains(t, findingsErr.Warnings[0].Text, "画像执行失败")
	require.NotEqual(t, findings.Warnings[0].Fingerprint, findingsErr.Warnings[0].Fingerprint)

	// run=skipped(非DB源) → 豁免,不产警告
	require.NoError(t, r.UpsertProfileRun(context.Background(), ProfileRun{
		TenantID: 91, ObjectID: "obj-am", Status: "skipped", Reason: "non_db_source",
		ProfiledAt: time.Now().UTC(),
	}))
	findingsSkip := e.computeSemanticFindings(context.Background(), 91, snap, nil)
	require.Empty(t, findingsSkip.Warnings)
}

// P0-B2:确认按 (snapshotHash, fingerprint) 持久化——同快照不重复索要(A10),
// 非指纹格式的外来字符串不落库。
func TestWarningAckPersistence(t *testing.T) {
	_, r := newTestEngine(t)
	ctx := context.Background()
	require.NoError(t, r.RecordWarningAcks(ctx, 91, "hash-1", "user-a", []string{"0123456789abcdef", "not-a-fp", ""}))
	acked, err := r.ListWarningAcks(ctx, 91, "hash-1")
	require.NoError(t, err)
	require.Equal(t, []string{"0123456789abcdef"}, acked)
	// 其他快照的确认不串。
	ackedOther, err := r.ListWarningAcks(ctx, 91, "hash-2")
	require.NoError(t, err)
	require.Empty(t, ackedOther)
	// 重复记录幂等(upsert),不产生第二行。
	require.NoError(t, r.RecordWarningAcks(ctx, 91, "hash-1", "user-b", []string{"0123456789abcdef"}))
	ackedAgain, err := r.ListWarningAcks(ctx, 91, "hash-1")
	require.NoError(t, err)
	require.Len(t, ackedAgain, 1)
}

// A14 语义写死:G2c 只对「本次变更范围」内的对象生效——仅删画像而规格未变
// 的发布不触发(验收方 R5 实测 200 与此一致);规格变更 + 无画像才警告。
func TestSemanticGateCoverageScopedToChanges(t *testing.T) {
	e, _ := newTestEngine(t)
	t.Setenv("ONTOLOGY_SEM_GATE", "true")
	snap := gateTestSnap(gateTestSpec()) // 无画像、无 run
	// 对象在变更集内 → G2c 警告。
	require.NotEmpty(t, e.computeSemanticFindings(context.Background(), 91, snap, map[string]bool{"obj-am": true}).Warnings)
	// 对象不在变更集内 → 无任何 findings(用户实测:删画像后原样重发布 = 200)。
	require.Empty(t, e.computeSemanticFindings(context.Background(), 91, snap, map[string]bool{"obj-other": true}).Warnings)
}

// A15:重画像入口——未启用/调度未跑要报错,不能假装已排期;指定对象按个数排期。
func TestRequestProfileRefresh(t *testing.T) {
	e, _ := newTestEngine(t)
	t.Setenv("ONTOLOGY_SEM_PROFILE", "true")
	// 调度器未启动 → 明确报错。
	_, err := e.RequestProfileRefresh(context.Background(), 91, []string{"obj-am"})
	require.Error(t, err)
	// 启动调度器后可排期。
	e.StartSemanticProfileScheduler(context.Background())
	n, err := e.RequestProfileRefresh(context.Background(), 91, []string{"obj-a", "obj-b"})
	require.NoError(t, err)
	require.Equal(t, 2, n)
	// 未启用 → 报错。
	t.Setenv("ONTOLOGY_SEM_PROFILE", "false")
	_, err = e.RequestProfileRefresh(context.Background(), 91, nil)
	require.Error(t, err)
}

// R8:指标级 filter 纳入实时探测——每个值都合法(G2b 放行)但 where∧filters
// 交集为空 → 硬拦;合法组合不拦;无对象 where 的纯指标过滤也探。
func TestSemanticGateBlocksEmptyMetricScope(t *testing.T) {
	e, r := newTestEngine(t)
	t.Setenv("ONTOLOGY_SEM_GATE", "true")
	gateTestProfiles(t, r, nil)

	src, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "r8.db")), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, src.Exec("CREATE TABLE account_move (move_type TEXT, state TEXT, amount REAL)").Error)
	for i := 0; i < 8; i++ {
		require.NoError(t, src.Exec("INSERT INTO account_move VALUES ('out_invoice','posted',100)").Error)
	}
	require.NoError(t, src.Exec("INSERT INTO account_move VALUES ('in_refund','posted',50)").Error)
	e.dbReadOpen = func(context.Context, *Connection) (*gorm.DB, func(), error) {
		return src, func() {}, nil
	}
	require.NoError(t, r.CreateConnection(context.Background(), &Connection{
		ID: newID(), TenantID: 91, Name: "probeconn", Kind: ConnKindDB, DBType: "postgres", Status: ConnOK,
	}))

	mkSnap := func(where []cubemodel.ScopeFilterSpec, filters []cubemodel.ScopeFilterSpec) *elementState {
		spec := gateTestSpec()
		spec.Where = where
		spec.Metrics = []cubemodel.MetricSpec{{
			ID: "m-inv", Type: "sum", AttributeID: "a-am", Filters: filters,
		}}
		snap := gateTestSnap(spec)
		attrs := gateTestAttrs()
		for i := range attrs {
			attrs[i].Bind = "probeconn.demo.account_move." + strings.ToLower(attrs[i].ID)
		}
		snap.Attributes = attrs
		snap.Metrics = []Metric{{ID: "m-inv", Name: "开票金额"}}
		return snap
	}

	// A16:where=out_invoice,指标 filter=in_refund —— 两值各自合法,交集恒空。
	bad := mkSnap(
		[]cubemodel.ScopeFilterSpec{{AttributeID: "a-mt", Operator: "equals", Values: []string{"out_invoice"}}},
		[]cubemodel.ScopeFilterSpec{{AttributeID: "a-mt", Operator: "equals", Values: []string{"in_refund"}}},
	)
	blockers := e.probeChangedWhereDomains(context.Background(), 91, bad, nil)
	require.Len(t, blockers, 1)
	require.Contains(t, blockers[0].Reason, "候选口径交集为 0 行")
	require.Contains(t, blockers[0].Reason, "开票金额")

	// 合法组合(posted∩out_invoice 有行) → 不拦。
	ok := mkSnap(
		[]cubemodel.ScopeFilterSpec{{AttributeID: "a-mt", Operator: "equals", Values: []string{"out_invoice"}}},
		[]cubemodel.ScopeFilterSpec{{AttributeID: "a-st", Operator: "equals", Values: []string{"posted"}}},
	)
	require.Empty(t, e.probeChangedWhereDomains(context.Background(), 91, ok, nil))

	// 无对象 where 的纯指标过滤,恒空照样拦。
	filterOnly := mkSnap(nil,
		[]cubemodel.ScopeFilterSpec{{AttributeID: "a-mt", Operator: "equals", Values: []string{"no_such"}}})
	// no_such 不在值域,G2b 会拦;探针层也判空——这里只验证探针语义。
	blockersOnly := e.probeChangedWhereDomains(context.Background(), 91, filterOnly, nil)
	require.NotEmpty(t, blockersOnly)
	require.Contains(t, blockersOnly[0].Reason, "候选口径交集为 0 行")
}
