package ontology

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/cubemodel"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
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
	findings := e.computeSemanticFindings(context.Background(), 91, gateTestSnap(spec))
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
	findings := e.computeSemanticFindings(context.Background(), 91, gateTestSnap(spec))
	require.Empty(t, findings.Blockers, "截断画像不得硬拦")
}

func TestSemanticGateBlocksEmptyWhereHit(t *testing.T) {
	e, r := newTestEngine(t)
	t.Setenv("ONTOLOGY_SEM_GATE", "true")
	gateTestProfiles(t, r, func(p *ColumnProfile) {
		p.HitRows = 0 // 行域恒空
	})
	findings := e.computeSemanticFindings(context.Background(), 91, gateTestSnap(gateTestSpec()))
	require.NotEmpty(t, findings.Blockers)
	require.Contains(t, findings.Blockers[0].Reason, "行域恒空")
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

	findings := e.computeSemanticFindings(context.Background(), 91, snap)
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
	findings := e.computeSemanticFindings(context.Background(), 91, gateTestSnap(gateTestSpec()))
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
	findings := e.computeSemanticFindings(context.Background(), 91, gateTestSnap(spec))
	require.Empty(t, findings.Blockers)
	require.Empty(t, findings.Warnings)
	// 指纹稳定性:同一事实重复计算指纹一致(v4 ⚑1)
	w1 := semanticWarningFingerprint("g3a", "o", "a", "1/1/1/x")
	w2 := semanticWarningFingerprint("g3a", "o", "a", "1/1/1/x")
	require.True(t, strings.HasPrefix(w1, "") && w1 == w2)
}
