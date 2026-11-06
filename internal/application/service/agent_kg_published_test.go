package service

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/Tencent/WeKnora/internal/agent"
	"github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/ontology"
	"github.com/Tencent/WeKnora/internal/semantic"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

const servicePublishedTenant = uint64(725)

func servicePublishedFixture(t *testing.T) (*ontology.Engine, context.Context, *ontology.Object) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "published-service.db")), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(ontology.ModuleModels()...))
	eng, err := ontology.NewEngine(ontology.Config{Enabled: true}, db)
	require.NoError(t, err)
	ontology.SetDefault(eng)
	t.Cleanup(func() { ontology.SetDefault(nil) })
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, servicePublishedTenant)
	ctx = context.WithValue(ctx, types.UserIDContextKey, "admin")
	ctx = types.WithCaller(ctx, types.Caller{TenantID: servicePublishedTenant, UserID: "admin", Role: types.TenantRoleAdmin})
	domain, err := eng.CreateDomain(ctx, servicePublishedTenant, "admin", &ontology.Domain{Name: "业务域", Status: ontology.StatusActive})
	require.NoError(t, err)
	object, err := eng.CreateObject(ctx, servicePublishedTenant, "admin", &ontology.Object{DomainID: domain.ID, Name: "旧订单"})
	require.NoError(t, err)
	return eng, ctx, object
}

func servicePublish(t *testing.T, eng *ontology.Engine, ctx context.Context) {
	t.Helper()
	result, err := eng.Publish(ctx, servicePublishedTenant, "admin", "service fixed-view test")
	require.NoError(t, err)
	require.True(t, result.Published)
}

func serviceKGRegistry(t *testing.T, ctx context.Context, config *types.AgentConfig) *tools.ToolRegistry {
	t.Helper()
	registry := tools.NewToolRegistry()
	require.NoError(t, (&agentService{}).registerTools(ctx, registry, config, nil, nil, "published-session"))
	return registry
}

func serviceKGSearch(t *testing.T, registry *tools.ToolRegistry, ctx context.Context) map[string]any {
	t.Helper()
	tool, err := registry.GetTool(tools.ToolKgSearch)
	require.NoError(t, err)
	result, err := tool.Execute(ctx, json.RawMessage(`{"query":"订单"}`))
	require.NoError(t, err)
	require.True(t, result.Success, result.Error)
	var out map[string]any
	require.NoError(t, json.Unmarshal([]byte(result.Output), &out))
	return out
}

func serviceKGResume(t *testing.T, ctx context.Context, req *types.QARequest) *types.QARequest {
	t.Helper()
	raw, err := json.Marshal(resumableAgentRequest(ctx, req))
	require.NoError(t, err)
	snapshot, err := json.Marshal(agent.RunSnapshot{Version: agent.RunSnapshotVersion, Request: raw})
	require.NoError(t, err)
	restored := &types.QARequest{Resume: &types.AgentResume{Snapshot: snapshot}}
	restoreAgentPublishedSelection(restored)
	return restored
}

func TestAgentOntologyBoundRunExcludesIndependentCubeTools(t *testing.T) {
	// semantic.Register intentionally has no reset hook. Isolate module startup
	// in a subprocess so this regression cannot leak a singleton into other tests.
	const childKey = "WEKNORA_TEST_KG_CUBE_GATING_CHILD"
	if os.Getenv(childKey) != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestAgentOntologyBoundRunExcludesIndependentCubeTools$")
		cmd.Env = append(os.Environ(), childKey+"=1")
		output, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", output)
		return
	}
	eng, ctx, object := servicePublishedFixture(t)
	servicePublish(t, eng, ctx)
	t.Setenv("CUBE_ENABLE", "true")
	t.Setenv("CUBE_API_URL", "http://127.0.0.1:1")
	t.Setenv("CUBEJS_API_SECRET", "test-only")
	t.Setenv("CUBE_MODEL_DIR", filepath.Join(t.TempDir(), "model"))
	t.Setenv("CUBE_DATASOURCES_FILE", filepath.Join(t.TempDir(), "datasources.yaml"))
	noop := func(c *gin.Context) { c.Next() }
	require.NoError(t, semantic.Register(gin.New().Group("/api"), eng.Repo().DB(), noop, noop, noop))
	require.NotNil(t, semantic.Default())
	for _, mode := range []string{"all", "selected"} {
		for _, bound := range []bool{false, true} {
			for _, unavailable := range []bool{false, true} {
				cfg := &types.AgentConfig{SemanticModelMode: mode, SemanticModels: []string{"independent"},
					AllowedTools: []string{tools.ToolCubeMeta, tools.ToolCubeQuery, tools.ToolCubeSQL, tools.ToolKgQuery}}
				if bound {
					cfg.KgDomains = []string{object.DomainID}
				}
				if unavailable {
					cfg.KgPublished = &types.AgentPublishedModel{State: types.AgentPublishedUnavailable}
				}
				registry := serviceKGRegistry(t, ctx, cfg)
				for _, name := range []string{tools.ToolCubeMeta, tools.ToolCubeQuery, tools.ToolCubeSQL} {
					require.Equal(t, !bound, toolRegistered(registry, name), "mode=%s bound=%t unavailable=%t tool=%s", mode, bound, unavailable, name)
				}
				// Preserve the pre-existing independent semantic action mode.
				require.True(t, toolRegistered(registry, tools.ToolActionMeta))
				require.True(t, toolRegistered(registry, tools.ToolActionRun))
				for _, name := range tools.KgDomainToolNames() {
					require.Equal(t, bound && !unavailable, toolRegistered(registry, name), name)
				}
			}
		}
	}
}

func TestAgentPublishedRegistryAndPersistResume(t *testing.T) {
	eng, ctx, object := servicePublishedFixture(t)
	servicePublish(t, eng, ctx)
	var versionReads atomic.Int32
	require.NoError(t, eng.Repo().DB().Callback().Query().After("gorm:query").Register("test:count_version_reads", func(tx *gorm.DB) {
		if tx.Statement.Table == "ontology_versions" {
			versionReads.Add(1)
		}
	}))
	config := &types.AgentConfig{AllowedTools: []string{}, KgDomains: []string{object.DomainID}}
	registry := serviceKGRegistry(t, ctx, config)
	// Latest metadata + one immutable snapshot load, not one load per tool.
	require.EqualValues(t, 2, versionReads.Load())
	for _, name := range tools.KgDomainToolNames() {
		require.Contains(t, registry.ListTools(), name)
	}
	v1 := *config.KgPublished
	first := serviceKGSearch(t, registry, ctx)
	require.EqualValues(t, 2, versionReads.Load(), "tool execution must not reload latest")
	require.Equal(t, v1.VersionID, first["modelVersionId"])

	object.Name = "新订单"
	require.NoError(t, eng.Repo().SaveObject(ctx, object))
	servicePublish(t, eng, ctx)
	again := serviceKGSearch(t, registry, ctx)
	require.Equal(t, first, again, "same registry must keep the original view")

	restored := serviceKGResume(t, ctx, &types.QARequest{KgPublished: config.KgPublished, KgDomains: config.KgDomains})
	require.Equal(t, v1, *restored.KgPublished)
	require.Equal(t, config.KgDomains, restored.KgDomains)
	resumeConfig := &types.AgentConfig{AllowedTools: []string{}, KgDomains: restored.KgDomains, KgPublished: restored.KgPublished}
	versionReads.Store(0)
	resumeRegistry := serviceKGRegistry(t, ctx, resumeConfig)
	require.EqualValues(t, 1, versionReads.Load(), "resume loads only its named version, never latest metadata")
	require.Equal(t, first, serviceKGSearch(t, resumeRegistry, ctx))
	require.EqualValues(t, 1, versionReads.Load())

	fresh := &types.AgentConfig{AllowedTools: []string{}, KgDomains: []string{object.DomainID}}
	freshRegistry := serviceKGRegistry(t, ctx, fresh)
	require.NotEqual(t, v1.VersionID, fresh.KgPublished.VersionID)
	require.NotEqual(t, first, serviceKGSearch(t, freshRegistry, ctx))

	// If the original version disappears, recovery disables KG, not latest.
	require.NoError(t, eng.Repo().DB().Delete(&ontology.Version{}, "id = ?", v1.VersionID).Error)
	missing := &types.AgentConfig{AllowedTools: tools.KgDomainToolNames(), KgDomains: restored.KgDomains, KgPublished: restored.KgPublished}
	missingRegistry := serviceKGRegistry(t, ctx, missing)
	require.Equal(t, types.AgentPublishedUnavailable, missing.KgPublished.State)
	require.Equal(t, v1.VersionID, missing.KgPublished.VersionID)
	for _, name := range tools.KgDomainToolNames() {
		require.NotContains(t, missingRegistry.ListTools(), name)
	}
}

func TestAgentPublishedResumeFreezesNoVersionAndUnavailable(t *testing.T) {
	for _, state := range []string{types.AgentPublishedNone, types.AgentPublishedUnavailable, types.AgentPublishedLegacy, types.AgentPublishedUnbound} {
		t.Run(state, func(t *testing.T) {
			eng, ctx, object := servicePublishedFixture(t)
			config := &types.AgentConfig{AllowedTools: []string{}, KgDomains: []string{object.DomainID}}
			if state != types.AgentPublishedNone {
				config.KgPublished = &types.AgentPublishedModel{State: state}
			}
			registry := serviceKGRegistry(t, ctx, config)
			require.Equal(t, state, config.KgPublished.State)
			require.NotContains(t, registry.ListTools(), tools.ToolKgSearch)
			restored := serviceKGResume(t, ctx, &types.QARequest{KgDomains: config.KgDomains, KgPublished: config.KgPublished})
			servicePublish(t, eng, ctx)
			resumedConfig := &types.AgentConfig{AllowedTools: []string{}, KgDomains: restored.KgDomains, KgPublished: restored.KgPublished}
			resumedRegistry := serviceKGRegistry(t, ctx, resumedConfig)
			require.Equal(t, state, resumedConfig.KgPublished.State)
			require.NotContains(t, resumedRegistry.ListTools(), tools.ToolKgSearch)
		})
	}
}

func TestAgentPublishedLoadErrorFrozenUntilNextRun(t *testing.T) {
	eng, ctx, object := servicePublishedFixture(t)
	servicePublish(t, eng, ctx)
	// A transient DB failure is not evidence of an unpublished workspace and
	// must never enable workspace reads or let resume retry latest.
	require.NoError(t, eng.Repo().DB().Callback().Query().Before("gorm:query").Register("test:fail_version_load", func(tx *gorm.DB) {
		if tx.Statement.Table == "ontology_versions" {
			tx.AddError(errors.New("temporary version storage failure"))
		}
	}))
	config := &types.AgentConfig{AllowedTools: tools.KgDomainToolNames(), KgDomains: []string{object.DomainID}}
	registry := serviceKGRegistry(t, ctx, config)
	require.NotContains(t, registry.ListTools(), tools.ToolKgSearch)
	require.Equal(t, types.AgentPublishedUnavailable, config.KgPublished.State)
	restore := serviceKGResume(t, ctx, &types.QARequest{KgDomains: config.KgDomains, KgPublished: config.KgPublished})
	require.NoError(t, eng.Repo().DB().Callback().Query().Remove("test:fail_version_load"))
	resumeConfig := &types.AgentConfig{AllowedTools: []string{}, KgDomains: restore.KgDomains, KgPublished: restore.KgPublished}
	require.NotContains(t, serviceKGRegistry(t, ctx, resumeConfig).ListTools(), tools.ToolKgSearch)
	fresh := &types.AgentConfig{AllowedTools: []string{}, KgDomains: []string{object.DomainID}}
	require.Contains(t, serviceKGRegistry(t, ctx, fresh).ListTools(), tools.ToolKgSearch)
}

func TestAgentPublishedLegacyResumeAndClientMarkers(t *testing.T) {
	eng, ctx, object := servicePublishedFixture(t)
	servicePublish(t, eng, ctx)
	for _, tc := range []struct {
		name    string
		request json.RawMessage
		state   string
	}{
		{"legacy", json.RawMessage(`{"kg_domains":["业务域"]}`), types.AgentPublishedLegacy},
		{"absent", nil, types.AgentPublishedLegacy},
		{"invalid", json.RawMessage(`{"kg_published":"bad"}`), types.AgentPublishedUnavailable},
		{"empty-version", json.RawMessage(`{"kg_published":{"state":"published"}}`), types.AgentPublishedUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := json.Marshal(agent.RunSnapshot{Version: agent.RunSnapshotVersion, Request: tc.request})
			require.NoError(t, err)
			req := &types.QARequest{Resume: &types.AgentResume{Snapshot: raw}, KgPublished: &types.AgentPublishedModel{State: types.AgentPublishedReady, VersionID: "injected"}}
			restoreAgentPublishedSelection(req)
			config := &types.AgentConfig{AllowedTools: tools.KgDomainToolNames(), KgDomains: []string{object.DomainID}, KgPublished: req.KgPublished}
			registry := serviceKGRegistry(t, ctx, config)
			require.Equal(t, tc.state, config.KgPublished.State)
			require.NotContains(t, registry.ListTools(), tools.ToolKgSearch)
			require.Contains(t, agentPublishedRunNote(config.KgPublished), "禁用")
			require.Empty(t, config.SystemPrompt, "capability note must not replace the default prompt")
		})
	}
	var config types.AgentConfig
	require.NoError(t, json.Unmarshal([]byte(`{"kg_published":{"state":"published","version_id":"injected"},"KgPublished":{"State":"published"}}`), &config))
	require.Nil(t, config.KgPublished)
	var req types.QARequest
	require.NoError(t, json.Unmarshal([]byte(`{"kg_published":{"state":"published","version_id":"injected"},"KgPublished":{"State":"published"}}`), &req))
	require.Nil(t, req.KgPublished)
	req.KgPublished = &types.AgentPublishedModel{State: types.AgentPublishedReady, VersionID: "injected"}
	restoreAgentPublishedSelection(&req)
	require.Nil(t, req.KgPublished, "new AgentQA always selects server latest")
}

func TestAgentPublishedDisabledDoesNotBlockOrdinaryQAOrModeling(t *testing.T) {
	_, ctx, object := servicePublishedFixture(t)
	model := &fakeAgentChatModel{}
	config := &types.AgentConfig{AllowedTools: []string{tools.ToolOntologyModeling}, KgDomains: []string{object.DomainID}}
	engine, err := (&agentService{}).CreateAgentEngine(ctx, config, model, nil, nil, "new-im-session", "message")
	require.NoError(t, err)
	_, err = engine.Execute(ctx, "new-im-session", "message", "hello", nil)
	require.NoError(t, err)
	require.Equal(t, types.AgentPublishedNone, config.KgPublished.State)
	require.Contains(t, model.lastSystemPrompt, "没有已发布模型版本")
	require.Contains(t, model.lastToolNames, tools.ToolOntologyModeling)
	for _, name := range tools.KgDomainToolNames() {
		require.NotContains(t, model.lastToolNames, name)
	}
}
