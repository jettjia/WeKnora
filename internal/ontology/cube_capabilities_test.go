package ontology

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/Tencent/WeKnora/internal/semantic/cubeclient"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

type cubeCapabilityNoNetwork struct{ calls int }

func (f *cubeCapabilityNoNetwork) GovernedLoad(context.Context, cubeclient.GovernedQuery) (*cubeclient.GovernedLoadResponse, error) {
	f.calls++
	return nil, ErrInvalid
}

func cubeCapabilityFixture(t *testing.T) (*Engine, *Repository, *PublishedReadView, *Object, []Attribute, *cubeCapabilityNoNetwork) {
	t.Helper()
	ctx := context.Background()
	e, r, o, attrs, conn := cubeMappingFixture(t)
	require.NoError(t, r.db.Model(&Domain{}).Where("id = ?", o.DomainID).Update("status", StatusActive).Error)
	conn.Status = ConnOK
	require.NoError(t, r.db.Save(conn).Error)
	o.Status = ObjectPublished
	require.NoError(t, r.SaveObject(ctx, o))
	metric := &Metric{ID: newID(), TenantID: 7, ObjectID: o.ID, Name: "Amount", Expr: "never execute me"}
	require.NoError(t, r.CreateMetric(ctx, metric))
	definition := cubeDefinition(attrs)
	definition.Metrics = []CubeMetricMapping{{MetricID: metric.ID, Aggregation: "sum", AttributeID: attrs[1].ID}}
	_, err := e.SaveCubeObjectMapping(ctx, 7, "owner", o.ID, definition)
	require.NoError(t, err)
	st, err := r.snapshotTenant(ctx, 7)
	require.NoError(t, err)
	raw, err := json.Marshal(st)
	require.NoError(t, err)
	hash, err := snapshotContentHash(raw)
	require.NoError(t, err)
	version := &Version{ID: newID(), TenantID: 7, Version: "cube-static", Kind: VersionRelease, Snapshot: raw, ContentHash: hash}
	require.NoError(t, r.CreateVersion(ctx, version))
	view, err := e.LoadPublishedReadView(ctx, 7, version.ID)
	require.NoError(t, err)
	policyRaw, err := json.Marshal(CubePolicyDefinition{Format: 1, AttributeIDs: []string{attrs[0].ID, attrs[1].ID}, MetricIDs: []string{metric.ID}, AllowAll: true, Filters: []CubeRowFilter{}})
	require.NoError(t, err)
	require.NoError(t, r.db.Create(&CubeReadPolicy{TenantID: 7, ObjectID: o.ID, UserID: "owner", Definition: policyRaw}).Error)
	fake := &cubeCapabilityNoNetwork{}
	e.cube = &cubeRuntime{config: CubeConfig{Enabled: true, URL: "http://127.0.0.1:1", Secret: "test-only", AdmissionKey: "test-only"}, loader: fake}
	return e, r, view, o, attrs, fake
}

func TestCubeCapabilityMetadataOnlyReadinessAndDependency(t *testing.T) {
	ctx := context.Background()
	e, r, view, o, attrs, fake := cubeCapabilityFixture(t)
	dep, item, err := e.capabilityObjectDependencies(ctx, 7, "owner", view, o)
	require.NoError(t, err)
	require.Equal(t, "ready", item.Readiness)
	require.Equal(t, "cube_object_plan_ready", item.Code)
	require.Contains(t, item.Detail, "未确认外部编译")
	require.Zero(t, fake.calls)
	policy := CubePolicyDefinition{Format: 1, AttributeIDs: []string{attrs[0].ID, attrs[1].ID}, MetricIDs: []string{view.state.Metrics[0].ID}, Filters: []CubeRowFilter{{AttributeID: attrs[0].ID, Operator: "equals", Values: []string{"tenant-row-scope-secret"}}}}
	raw, err := json.Marshal(policy)
	require.NoError(t, err)
	require.NoError(t, r.db.Model(&CubeReadPolicy{}).Where("tenant_id = ? AND object_id = ?", 7, o.ID).Update("definition", types.JSON(raw)).Error)
	changed, next, err := e.capabilityObjectDependencies(ctx, 7, "owner", view, o)
	require.NoError(t, err)
	require.Equal(t, "ready", next.Readiness)
	require.NotEqual(t, dep, changed)
	require.NotContains(t, next.Detail, "tenant-row-scope-secret")
	require.NoError(t, r.db.Model(&Attribute{}).Where("id = ?", attrs[1].ID).Update("mask", MaskHash).Error)
	// A masked non-key member stays readable as a backend-masked detail
	// column, but the live mask still changes the dependency fingerprint.
	masked, next, err := e.capabilityObjectDependencies(ctx, 7, "owner", view, o)
	require.NoError(t, err)
	require.Equal(t, "ready", next.Readiness)
	require.NotEqual(t, changed, masked)
	require.Zero(t, fake.calls)
}

func TestCubeCapabilityNoImplicitFallbackPolicyOrConfiguration(t *testing.T) {
	ctx := context.Background()
	e, r, view, o, _, fake := cubeCapabilityFixture(t)
	_, workspace, err := e.capabilityObjectDependencies(ctx, 7, "owner", nil, o)
	require.NoError(t, err)
	require.Equal(t, "cube_publication_required", workspace.Code)
	require.Equal(t, "blocked", workspace.Readiness)
	require.NoError(t, r.db.Where("tenant_id = ?", 7).Delete(&CubeReadPolicy{}).Error)
	_, item, err := e.capabilityObjectDependencies(ctx, 7, "owner", view, o)
	require.NoError(t, err)
	require.Equal(t, "blocked", item.Readiness)
	require.NotEqual(t, "object_read_ready", item.Code)
	e.cube = nil
	_, item, err = e.capabilityObjectDependencies(ctx, 7, "owner", view, o)
	require.NoError(t, err)
	require.Equal(t, "cube_runtime_not_configured", item.Code)
	require.Zero(t, fake.calls)
}

func TestCubeCapabilityReportCQInheritsGovernedMetadataPlan(t *testing.T) {
	ctx := context.Background()
	e, r, view, o, attrs, fake := cubeCapabilityFixture(t)
	// Build a new validated publication rather than mutate a pinned read view.
	stateRaw, err := json.Marshal(view.state)
	require.NoError(t, err)
	var state elementState
	require.NoError(t, json.Unmarshal(stateRaw, &state))
	state.Questions = []CompetencyQuestion{{ID: "cube-cq", TenantID: 7, DomainID: o.DomainID, Question: "Has rows?", VerificationSpec: testCQSpecRaw(t, o.ID, attrs[0].ID)}}
	require.NoError(t, r.CreateCQ(ctx, &state.Questions[0]))
	raw, err := json.Marshal(state)
	require.NoError(t, err)
	hash, err := snapshotContentHash(raw)
	require.NoError(t, err)
	version := &Version{ID: newID(), TenantID: 7, Version: "cube-cq", Kind: VersionRelease, Snapshot: raw, ContentHash: hash}
	require.NoError(t, r.CreateVersion(ctx, version))
	pinned, err := e.LoadPublishedReadView(ctx, 7, version.ID)
	require.NoError(t, err)
	report, err := e.domainCapabilitiesView(ctx, 7, "owner", o.DomainID, pinned)
	require.NoError(t, err)
	found := false
	for _, item := range report.Items {
		if item.Kind == "cq" {
			found = true
			require.Equal(t, "ready", item.Readiness)
			require.Equal(t, "cq_plan_ready", item.Code)
			require.Contains(t, item.Detail, "尚未执行")
		}
	}
	require.True(t, found)
	require.Zero(t, fake.calls)
	dep, _, err := e.capabilityObjectDependencies(ctx, 7, "owner", pinned, o)
	require.NoError(t, err)
	specHash, err := cqSpecHash(state.Questions[0].VerificationSpec)
	require.NoError(t, err)
	run := &CQValidationRun{TenantID: 7, CQID: "cube-cq", DomainID: o.DomainID, ObjectID: o.ID, ModelVersionID: version.ID, SpecHash: specHash, DependencyHash: dep, Status: "passed"}
	e.cqRunApplicability(ctx, run, "owner")
	require.True(t, run.Applicable)
	require.NoError(t, r.db.Where("tenant_id = ?", 7).Delete(&CubeReadPolicy{}).Error)
	e.cqRunApplicability(ctx, run, "owner")
	require.False(t, run.Applicable)
	require.Equal(t, "dependencies_changed", run.StaleReason)
	report, err = e.domainCapabilitiesView(ctx, 7, "owner", o.DomainID, pinned)
	require.NoError(t, err)
	for _, item := range report.Items {
		if item.Kind == "cq" {
			require.Equal(t, "blocked", item.Readiness)
		}
	}
	require.Zero(t, fake.calls)
}

func TestCubeCapabilityMetricExplicitTypedPlan(t *testing.T) {
	ctx := context.Background()
	e, r, view, o, attrs, fake := cubeCapabilityFixture(t)
	metric := view.state.Metrics[0]
	item, err := e.cubeCapabilityMetric(ctx, 7, "owner", view, metric, *o)
	require.NoError(t, err)
	require.Equal(t, "ready", item.Readiness)
	require.Equal(t, "cube_metric_plan_ready", item.Code)
	require.Contains(t, item.Detail, "未确认 Cube 编译")
	unmapped := metric
	unmapped.ID = "unmapped"
	item, err = e.cubeCapabilityMetric(ctx, 7, "owner", view, unmapped, *o)
	require.NoError(t, err)
	require.Equal(t, "unsupported", item.Readiness)
	require.Equal(t, "metric_executor_unbound", item.Code)
	require.NoError(t, r.db.Model(&Attribute{}).Where("id = ?", attrs[1].ID).Update("mask", MaskMask).Error)
	item, err = e.cubeCapabilityMetric(ctx, 7, "owner", view, metric, *o)
	require.NoError(t, err)
	require.Equal(t, "blocked", item.Readiness)
	require.Zero(t, fake.calls)
}
