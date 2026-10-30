package ontology

// 后端异步生成 Run:浏览器只负责创建任务和轮询状态;Agent 执行、产物采集与
// 版本采纳在服务进程内完成,关闭页面不会中断。
//
// 执行器通过接口注入(internal/application/service 的 TwinAgentRunner),
// ontology 模块不反向依赖 WeKnora 的会话/模型服务。

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
)

const (
	// twinAsyncRunTimeout bounds one backend generation turn.
	twinAsyncRunTimeout = 10 * time.Minute
)

// Shared with the application-layer executor.
type (
	TwinRunExecutionRequest = types.TwinRunExecutionRequest
	TwinRunArtifact         = types.TwinRunArtifact
	TwinRunExecutionResult  = types.TwinRunExecutionResult
	TwinRunExecutor         = types.TwinRunExecutor
)

type TwinAsyncRunInput struct {
	AgentID string   `json:"agentId" binding:"required"`
	Skills  []string `json:"skills"`
	Prompt  string   `json:"prompt" binding:"required"`
	Mode    string   `json:"mode"`
}

// StartTwinRunAsync records the run and executes it in the background.
func (e *Engine) StartTwinRunAsync(ctx context.Context, tenantID uint64, userID string, isAdmin bool, sceneID string, in TwinAsyncRunInput) (*TwinGenerationRun, error) {
	scene, err := e.repo.GetTwinScene(ctx, tenantID, sceneID)
	if err != nil {
		return nil, err
	}
	if !e.twinCanEditScene(ctx, tenantID, userID, isAdmin, scene) {
		return nil, twinForbidden("无权在该场景发起生成")
	}
	if e.twinRunExecutor == nil {
		return nil, twinInvalid("后台生成执行器未配置,请使用浏览器内生成或配置智能体执行环境")
	}
	if strings.TrimSpace(in.AgentID) == "" {
		return nil, twinInvalid("agentId 必填")
	}
	if strings.TrimSpace(in.Prompt) == "" {
		return nil, twinInvalid("生成意图不能为空")
	}
	if len([]rune(in.Prompt)) > 16000 {
		return nil, twinInvalid("生成提示词不能超过 16000 个字符")
	}
	if len(in.Skills) > 20 {
		return nil, twinInvalid("最多选择 20 个 Skill")
	}
	for _, name := range in.Skills {
		if strings.TrimSpace(name) == "" {
			return nil, twinInvalid("Skill 名称不能为空")
		}
	}
	mode, err := normalizeTwinMode(in.Mode)
	if err != nil {
		return nil, err
	}

	key := twinRunKey(tenantID, sceneID, "async:"+userID, in.AgentID, mode, in.Prompt, in.Skills)
	if existing, err := e.repo.FindTwinRunByKey(ctx, tenantID, key); err != nil {
		return nil, err
	} else if existing != nil {
		if existing.Status == TwinRunFailed || existing.Status == TwinRunCancelled {
			now := time.Now()
			if err := e.repo.UpdateTwinRun(ctx, tenantID, existing.ID, map[string]any{
				"status": TwinRunRunning, "error": "", "started_at": now, "finished_at": nil,
			}); err != nil {
				return nil, err
			}
			existing.Status = TwinRunRunning
			existing.Error = ""
			existing.StartedAt = now
			existing.FinishedAt = nil
			e.launchTwinRunAsync(ctx, existing, scene)
		}
		return existing, nil
	}

	now := time.Now()
	run := &TwinGenerationRun{
		ID: newID(), TenantID: tenantID, SceneID: sceneID, DomainID: scene.DomainID,
		AgentID: in.AgentID, Mode: mode, Prompt: in.Prompt,
		Skills: twinSkillsJSON(in.Skills), Status: TwinRunRunning,
		IdempotencyKey: key, ArtifactIndex: -1,
		Origin: TwinRunOriginWorker, CreatedIsAdmin: isAdmin,
		StartedAt: now, CreatedBy: userID, CreatedAt: now, UpdatedAt: now,
	}
	if err := e.repo.CreateTwinRun(ctx, run); err != nil {
		// A concurrent duplicate hit the unique idempotency index; return the
		// winner rather than failing the request.
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			if existing, findErr := e.repo.FindTwinRunByKey(ctx, tenantID, key); findErr == nil && existing != nil {
				return existing, nil
			}
		}
		return nil, err
	}
	e.audit(ctx, tenantID, userID, AuditTwinRunCreate, "twin_scene:"+scene.Title, map[string]any{
		"runId": run.ID, "sceneId": sceneID, "agentId": in.AgentID,
		"skills": in.Skills, "mode": mode, "origin": TwinRunOriginWorker,
	})
	e.launchTwinRunAsync(ctx, run, scene)
	return run, nil
}

// launchTwinRunAsync tracks this instance's cancel function so a local cancel
// can stop the agent promptly; the run row is still the cross-instance truth.
func (e *Engine) launchTwinRunAsync(ctx context.Context, run *TwinGenerationRun, scene *TwinScene) {
	runCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	key := twinRunCancelKey(run.TenantID, run.ID)
	e.twinRunsMu.Lock()
	if e.twinRunCancels == nil {
		e.twinRunCancels = map[string]context.CancelFunc{}
	}
	e.twinRunCancels[key] = cancel
	e.twinRunsMu.Unlock()
	go func() {
		defer func() {
			cancel()
			e.twinRunsMu.Lock()
			delete(e.twinRunCancels, key)
			e.twinRunsMu.Unlock()
		}()
		e.executeTwinRunAsync(runCtx, run, scene)
	}()
}

func (e *Engine) cancelTwinRunExecution(tenantID uint64, runID string) {
	key := twinRunCancelKey(tenantID, runID)
	e.twinRunsMu.Lock()
	cancel := e.twinRunCancels[key]
	e.twinRunsMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func twinRunCancelKey(tenantID uint64, runID string) string {
	return fmt.Sprintf("%d:%s", tenantID, runID)
}

// ListTwinRuns returns recent generation runs for a scene so a user who
// closed the browser can see whether the backend run is running, failed or
// adopted (and open the produced version).
func (e *Engine) ListTwinRuns(ctx context.Context, tenantID uint64, userID string, isAdmin bool, sceneID string) ([]TwinRunView, error) {
	scene, err := e.repo.GetTwinScene(ctx, tenantID, sceneID)
	if err != nil {
		return nil, err
	}
	if !e.twinCanViewScene(ctx, tenantID, userID, isAdmin, scene) {
		return nil, twinForbidden("无权查看该场景的生成任务")
	}
	runs, err := e.repo.ListTwinRuns(ctx, tenantID, sceneID, 20)
	if err != nil {
		return nil, err
	}
	out := make([]TwinRunView, 0, len(runs))
	for i := range runs {
		view := TwinRunView{TwinGenerationRun: runs[i]}
		if runs[i].Status == TwinRunAdopted {
			if version, err := e.repo.GetTwinVersionByRun(ctx, tenantID, runs[i].ID); err == nil && version != nil {
				summary := twinVersionSummary(version)
				view.Version = &summary
			}
		}
		out = append(out, view)
	}
	return out, nil
}

// executeTwinRunAsync is separated from StartTwinRunAsync so tests can drive
// one execution synchronously.
func (e *Engine) executeTwinRunAsync(ctx context.Context, run *TwinGenerationRun, scene *TwinScene) {
	ctx, cancel := context.WithTimeout(ctx, twinAsyncRunTimeout)
	defer cancel()
	fail := func(msg string) {
		// A user may have cancelled the run while the agent was working. Do
		// not overwrite that terminal state with a worker failure.
		if current, getErr := e.repo.GetTwinRun(ctx, run.TenantID, run.ID); getErr == nil && current.Status != TwinRunRunning {
			return
		}
		// The worker owns the run; use the creator identity but bypass the
		// edit recheck so an offboarded owner cannot leave a run stuck.
		if _, err := e.FinishTwinRun(context.WithoutCancel(ctx), run.TenantID, run.CreatedBy, true, run.ID, TwinRunFailed, msg); err != nil {
			// Scene deletion is the important case: FinishTwinRun resolves
			// the scene first, so record the terminal state directly.
			_ = e.repo.UpdateTwinRun(context.WithoutCancel(ctx), run.TenantID, run.ID, map[string]any{
				"status": TwinRunFailed, "error": msg, "finished_at": time.Now(),
			})
		}
	}
	result, err := e.twinRunExecutor.Execute(ctx, TwinRunExecutionRequest{
		RunID: run.ID, TenantID: run.TenantID, UserID: run.CreatedBy,
		DomainID: scene.DomainID, SceneID: scene.ID, SceneTitle: scene.Title,
		AgentID: run.AgentID, Skills: twinSkillNames(run.Skills), Prompt: run.Prompt, Mode: run.Mode,
	})
	if err != nil {
		fail(err.Error())
		return
	}
	if result == nil || result.SessionID == "" || result.AssistantMessageID == "" {
		fail("后台执行未返回会话/消息坐标")
		return
	}
	artifact, ok := firstTwinHTMLArtifact(result.Artifacts)
	if !ok {
		fail("后台执行完成但没有可采纳的 HTML 产物")
		return
	}
	if err := e.repo.UpdateTwinRun(ctx, run.TenantID, run.ID, map[string]any{
		"session_id": result.SessionID, "message_id": result.AssistantMessageID,
		"artifact_index": artifact.Index,
	}); err != nil {
		fail("记录产物坐标失败: " + err.Error())
		return
	}
	if _, err := e.AdoptTwinArtifact(ctx, run.TenantID, run.CreatedBy, run.CreatedIsAdmin, run.ID, TwinAdoptInput{
		SessionID: result.SessionID, MessageID: result.AssistantMessageID,
		ArtifactIndex: artifact.Index, HTML: artifact.HTML,
		AgentName: result.AgentName, ModelID: result.ModelID, Usage: result.Usage,
	}); err != nil {
		fail("采纳后台产物失败: " + err.Error())
	}
}

// RecoverStaleTwinRuns fails worker runs abandoned by a process restart. It
// runs once at module startup; the executor timeout makes the cutoff safe even
// when several instances start at the same time.
func (e *Engine) RecoverStaleTwinRuns(ctx context.Context) int64 {
	cutoff := time.Now().Add(-(twinAsyncRunTimeout + 5*time.Minute))
	n, err := e.repo.FailStaleTwinWorkerRuns(ctx, cutoff, "后台执行进程重启前未完成,已被标记失败")
	if err != nil {
		return 0
	}
	return n
}

func firstTwinHTMLArtifact(artifacts []TwinRunArtifact) (TwinRunArtifact, bool) {
	for _, a := range artifacts {
		name := strings.ToLower(strings.TrimSpace(a.FileName))
		if (strings.HasSuffix(name, ".html") || strings.HasSuffix(name, ".htm")) && strings.TrimSpace(a.HTML) != "" {
			return a, true
		}
	}
	return TwinRunArtifact{}, false
}

func twinSkillNames(raw types.JSON) []string {
	if len(raw) == 0 {
		return nil
	}
	var names []string
	if err := json.Unmarshal([]byte(raw), &names); err != nil {
		return nil
	}
	return names
}
