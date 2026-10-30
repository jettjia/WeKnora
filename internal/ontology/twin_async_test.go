package ontology

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func newTwinEnginePair(t *testing.T) (*Engine, *Engine) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "ont.db")), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(ModuleModels()...))
	cfg := Config{Enabled: true, EngineURL: "http://127.0.0.1:1", Timeout: 0, AuditLimit: 50}
	first, err := NewEngine(cfg, db)
	require.NoError(t, err)
	second, err := NewEngine(cfg, db)
	require.NoError(t, err)
	return first, second
}

func TestTwinScheduleLeasePreventsDoubleRun(t *testing.T) {
	ctx := context.Background()
	first, second := newTwinEnginePair(t)
	const tenant = uint64(7)
	const user = "tester"
	dom, _ := seedTwinDomain(t, first, tenant, user)
	scene, err := first.CreateTwinScene(ctx, tenant, user, false, TwinSceneCreateInput{DomainID: dom.ID, Title: "租约场景"})
	require.NoError(t, err)
	schedule, err := first.CreateTwinSchedule(ctx, tenant, user, false, scene.ID, TwinScheduleInput{Cron: "*/15 * * * *"})
	require.NoError(t, err)
	require.NoError(t, first.repo.db.Model(&TwinSceneSchedule{}).
		Where("id = ?", schedule.ID).Update("next_run_at", time.Now().Add(-time.Minute)).Error)

	now := time.Now()
	claimOne, err := first.repo.ClaimDueTwinSchedules(ctx, now, time.Minute, 20)
	require.NoError(t, err)
	require.Len(t, claimOne.Rows, 1)
	require.Equal(t, schedule.ID, claimOne.Rows[0].ID)

	claimTwo, err := second.repo.ClaimDueTwinSchedules(ctx, now, time.Minute, 20)
	require.NoError(t, err)
	require.Empty(t, claimTwo.Rows, "the second instance must not claim a leased row")

	require.NoError(t, first.repo.ReleaseTwinSchedules(ctx, claimOne.Token))
	claimTwo, err = second.repo.ClaimDueTwinSchedules(ctx, now, time.Minute, 20)
	require.NoError(t, err)
	require.Len(t, claimTwo.Rows, 1, "an expired/released lease becomes claimable")
	require.NoError(t, second.repo.ReleaseTwinSchedules(ctx, claimTwo.Token))

	// A crashed worker's lease expires and is reclaimable.
	require.NoError(t, first.repo.db.Model(&TwinSceneSchedule{}).
		Where("id = ?", schedule.ID).
		Updates(map[string]any{"locked_by": "dead-worker", "locked_until": time.Now().Add(-time.Second)}).Error)
	claimThree, err := second.repo.ClaimDueTwinSchedules(ctx, now, time.Minute, 20)
	require.NoError(t, err)
	require.Len(t, claimThree.Rows, 1)
	require.NoError(t, second.repo.ReleaseTwinSchedules(ctx, claimThree.Token))
}

type fakeTwinExecutor struct {
	mu      sync.Mutex
	result  *types.TwinRunExecutionResult
	err     error
	started chan struct{}
	release chan struct{}
	lastReq types.TwinRunExecutionRequest
}

func (f *fakeTwinExecutor) Execute(_ context.Context, req types.TwinRunExecutionRequest) (*types.TwinRunExecutionResult, error) {
	f.mu.Lock()
	f.lastReq = req
	f.mu.Unlock()
	if f.started != nil {
		close(f.started)
	}
	if f.release != nil {
		<-f.release
	}
	if f.err != nil {
		return nil, f.err
	}
	return f.result, nil
}

func (f *fakeTwinExecutor) request() types.TwinRunExecutionRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.lastReq
}

func TestTwinAsyncRunAdoptsAndIsIdempotent(t *testing.T) {
	ctx := context.Background()
	eng, _ := newTestEngine(t)
	const tenant = uint64(7)
	const user = "tester"
	dom, _ := seedTwinDomain(t, eng, tenant, user)
	scene, err := eng.CreateTwinScene(ctx, tenant, user, false, TwinSceneCreateInput{DomainID: dom.ID, Title: "异步场景"})
	require.NoError(t, err)

	html := twinTestHTML(t, twinTestSpec(scene.ID, dom.ID))
	eng.twinArtifacts = &fakeTwinArtifacts{meta: &TwinArtifactMeta{
		FileName: "index.html", FileType: ".html", FileSize: int64(len(html)),
		ContentHash: TwinHTMLSHA256(html),
	}}
	executor := &fakeTwinExecutor{
		result: &types.TwinRunExecutionResult{
			SessionID: "sess-async", UserMessageID: "user-async", AssistantMessageID: "msg-async",
			AgentName: "孪生生成智能体", ModelID: "qwen-test",
			Artifacts: []types.TwinRunArtifact{{Index: 0, FileName: "index.html", HTML: html}},
		},
		started: make(chan struct{}),
		release: make(chan struct{}),
	}
	eng.SetTwinRunExecutor(executor)

	input := TwinAsyncRunInput{AgentID: "agent-1", Skills: []string{"ai-twin-scene"}, Prompt: "生成设备维保运行台", Mode: TwinModeSpec}
	run, err := eng.StartTwinRunAsync(ctx, tenant, user, false, scene.ID, input)
	require.NoError(t, err)
	require.Equal(t, TwinRunOriginWorker, run.Origin)

	<-executor.started
	again, err := eng.StartTwinRunAsync(ctx, tenant, user, false, scene.ID, input)
	require.NoError(t, err)
	require.Equal(t, run.ID, again.ID, "same user + scene + prompt must reuse the in-flight run")
	req := executor.request()
	require.Equal(t, scene.ID, req.SceneID)
	require.Equal(t, dom.ID, req.DomainID)
	require.Equal(t, user, req.UserID)
	require.Equal(t, []string{"ai-twin-scene"}, req.Skills)
	close(executor.release)

	require.Eventually(t, func() bool {
		stored, getErr := eng.repo.GetTwinRun(ctx, tenant, run.ID)
		return getErr == nil && stored.Status == TwinRunAdopted
	}, 5*time.Second, 30*time.Millisecond)
	version, err := eng.repo.GetTwinVersionByRun(ctx, tenant, run.ID)
	require.NoError(t, err)
	require.Equal(t, TwinVersionCandidate, version.Status)
	require.Equal(t, "sess-async", version.ArtifactSessionID)
	require.Equal(t, "msg-async", version.ArtifactMessageID)
	require.NotEmpty(t, string(version.Spec))
}

func TestTwinAsyncRunFailureAndMissingExecutor(t *testing.T) {
	ctx := context.Background()
	eng, _ := newTestEngine(t)
	const tenant = uint64(7)
	const user = "tester"
	dom, _ := seedTwinDomain(t, eng, tenant, user)
	scene, err := eng.CreateTwinScene(ctx, tenant, user, false, TwinSceneCreateInput{DomainID: dom.ID})
	require.NoError(t, err)

	eng.SetTwinRunExecutor(nil)
	_, err = eng.StartTwinRunAsync(ctx, tenant, user, false, scene.ID, TwinAsyncRunInput{
		AgentID: "agent-1", Prompt: "生成",
	})
	require.True(t, errors.Is(err, ErrTwinInvalid))

	eng.SetTwinRunExecutor(&fakeTwinExecutor{err: errors.New("sandbox unavailable")})
	run, err := eng.StartTwinRunAsync(ctx, tenant, user, false, scene.ID, TwinAsyncRunInput{
		AgentID: "agent-1", Prompt: "生成", Mode: TwinModeSpec,
	})
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		stored, getErr := eng.repo.GetTwinRun(ctx, tenant, run.ID)
		return getErr == nil && stored.Status == TwinRunFailed
	}, 5*time.Second, 30*time.Millisecond)
	stored, err := eng.repo.GetTwinRun(ctx, tenant, run.ID)
	require.NoError(t, err)
	require.Contains(t, stored.Error, "sandbox unavailable")
}

func TestTwinRecoverStaleWorkerRuns(t *testing.T) {
	ctx := context.Background()
	eng, _ := newTestEngine(t)
	const tenant = uint64(7)
	old := &TwinGenerationRun{
		ID: "stale-run", TenantID: tenant, SceneID: "scene", AgentID: "agent",
		Mode: TwinModeSpec, Status: TwinRunRunning, Origin: TwinRunOriginWorker,
		StartedAt: time.Now().Add(-30 * time.Minute), CreatedBy: "tester",
		CreatedAt: time.Now().Add(-30 * time.Minute), UpdatedAt: time.Now().Add(-30 * time.Minute),
	}
	fresh := &TwinGenerationRun{
		ID: "fresh-run", TenantID: tenant, SceneID: "scene", AgentID: "agent",
		Mode: TwinModeSpec, Status: TwinRunRunning, Origin: TwinRunOriginWorker,
		StartedAt: time.Now(), CreatedBy: "tester", CreatedAt: time.Now(), UpdatedAt: time.Now(),
	}
	require.NoError(t, eng.repo.CreateTwinRun(ctx, old))
	require.NoError(t, eng.repo.CreateTwinRun(ctx, fresh))

	require.EqualValues(t, 1, eng.RecoverStaleTwinRuns(ctx))
	stale, err := eng.repo.GetTwinRun(ctx, tenant, old.ID)
	require.NoError(t, err)
	require.Equal(t, TwinRunFailed, stale.Status)
	require.Contains(t, stale.Error, "重启")
	stillRunning, err := eng.repo.GetTwinRun(ctx, tenant, fresh.ID)
	require.NoError(t, err)
	require.Equal(t, TwinRunRunning, stillRunning.Status)
}

func TestTwinAsyncRunHandler(t *testing.T) {
	ctx := context.Background()
	eng, _ := newTestEngine(t)
	const tenant = uint64(7)
	const user = "tester"
	dom, _ := seedTwinDomain(t, eng, tenant, user)
	scene, err := eng.CreateTwinScene(ctx, tenant, user, false, TwinSceneCreateInput{DomainID: dom.ID, Title: "异步接口场景"})
	require.NoError(t, err)
	html := twinTestHTML(t, twinTestSpec(scene.ID, dom.ID))
	eng.twinArtifacts = &fakeTwinArtifacts{meta: &TwinArtifactMeta{
		FileName: "index.html", FileType: ".html", FileSize: int64(len(html)),
		ContentHash: TwinHTMLSHA256(html),
	}}
	eng.SetTwinRunExecutor(&fakeTwinExecutor{result: &types.TwinRunExecutionResult{
		SessionID: "sess-handler", UserMessageID: "user-handler", AssistantMessageID: "msg-handler",
		Artifacts: []types.TwinRunArtifact{{Index: 0, FileName: "index.html", HTML: html}},
	}})
	router := twinRouterAs(t, eng, tenant, user)
	w, _ := doJSON(router, http.MethodPost, "/api/v1/ontology/twin/scenes/"+scene.ID+"/runs/async",
		map[string]any{"agentId": "agent-1", "prompt": "生成", "mode": "spec", "skills": []string{"ai-twin-scene"}})
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var run TwinGenerationRun
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &run))
	require.Equal(t, TwinRunOriginWorker, run.Origin)

	require.Eventually(t, func() bool {
		stored, getErr := eng.repo.GetTwinRun(ctx, tenant, run.ID)
		return getErr == nil && stored.Status == TwinRunAdopted
	}, 5*time.Second, 30*time.Millisecond)
	w, _ = doGET(router, "/api/v1/ontology/twin/runs/"+run.ID)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), `"version"`)

	w, _ = doGET(router, "/api/v1/ontology/twin/scenes/"+scene.ID+"/runs")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), `"origin":"worker"`)
}
