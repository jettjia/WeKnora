package service

// TwinAgentRunner executes one AI twin generation turn without a browser.
//
// It deliberately lives in the application layer: the ontology module owns the
// scene lifecycle, while this runner owns WeKnora's session, message, agent and
// artifact machinery. The ontology module only sees types.TwinRunExecutor.
//
// Flow:
//  1. reconstruct the owner's execution context (user, membership, tenant);
//  2. resolve the custom agent and validate the requested skills;
//  3. create a hidden `twin` session and user/assistant messages;
//  4. call SessionService.AgentQA with kg_domains + skill_names;
//  5. drain /workspace/output through ArtifactCollector and persist the
//     assistant message (including message_artifacts positions);
//  6. return the first HTML artifact's bytes for server-side adoption.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/Tencent/WeKnora/internal/agent/skills"
	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// TwinAgentRunner dependencies are the same services the HTTP QA handler uses.
type TwinAgentRunner struct {
	db       *gorm.DB
	sessions interfaces.SessionService
	messages interfaces.MessageService
	agents   interfaces.CustomAgentService
	users    interfaces.UserService
	members  interfaces.TenantMemberService
	tenants  interfaces.TenantService
	artifact *ArtifactCollector
	files    interfaces.FileService
	now      func() time.Time
}

func NewTwinAgentRunner(
	db *gorm.DB,
	sessions interfaces.SessionService,
	messages interfaces.MessageService,
	agents interfaces.CustomAgentService,
	users interfaces.UserService,
	members interfaces.TenantMemberService,
	tenants interfaces.TenantService,
	artifact *ArtifactCollector,
	files interfaces.FileService,
) *TwinAgentRunner {
	return &TwinAgentRunner{
		db: db, sessions: sessions, messages: messages, agents: agents,
		users: users, members: members, tenants: tenants,
		artifact: artifact, files: files, now: time.Now,
	}
}

// Execute implements types.TwinRunExecutor.
func (r *TwinAgentRunner) Execute(ctx context.Context, req types.TwinRunExecutionRequest) (*types.TwinRunExecutionResult, error) {
	if r == nil || r.sessions == nil || r.messages == nil || r.agents == nil {
		return nil, errors.New("AI 数字孪生后台执行器未完整配置")
	}
	ctx, err := r.ownerContext(ctx, req.TenantID, req.UserID)
	if err != nil {
		return nil, err
	}
	agent, err := r.runnableAgent(ctx, req.AgentID, req.TenantID)
	if err != nil {
		return nil, err
	}
	if err := validateTwinRunSkills(agent, req.Skills); err != nil {
		return nil, err
	}
	if r.artifact == nil || r.files == nil {
		return nil, errors.New("AI 数字孪生后台执行需要沙箱产物采集能力,请先配置沙箱存储")
	}

	now := r.now()
	title := strings.TrimSpace(req.SceneTitle)
	if title == "" {
		title = "AI 数字孪生生成"
	}
	session, err := r.sessions.CreateSession(ctx, &types.Session{
		ID: uuid.NewString(), TenantID: req.TenantID, UserID: req.UserID,
		Kind: types.SessionKindTwin, Title: clipRunes(title+" · 后台生成", 200),
		CreatedAt: now, UpdatedAt: now,
		LastRequestState: &types.SessionLastRequestState{AgentID: req.AgentID, AgentEnabled: true},
	})
	if err != nil {
		return nil, fmt.Errorf("创建生成会话失败: %w", err)
	}

	userMsg, err := r.messages.CreateMessage(ctx, &types.Message{
		SessionID: session.ID, RequestID: req.RunID, Role: "user",
		Content: req.Prompt, IsCompleted: true, CreatedAt: now, Channel: types.ChannelWeb,
	})
	if err != nil {
		return nil, fmt.Errorf("记录生成请求失败: %w", err)
	}
	answer, err := r.messages.CreateMessage(ctx, &types.Message{
		SessionID: session.ID, RequestID: req.RunID, Role: "assistant",
		AgentID: agent.ID, AgentTenantID: agent.TenantID, ModelID: agent.Config.ModelID,
		CreatedAt: now, Channel: types.ChannelWeb,
	})
	if err != nil {
		return nil, fmt.Errorf("创建生成回复失败: %w", err)
	}

	qaReq := &types.QARequest{
		Session: session, Query: req.Prompt,
		AssistantMessageID: answer.ID, UserMessageID: userMsg.ID,
		CustomAgent: agent, SkillNames: req.Skills,
		KgDomains: []string{req.DomainID},
		// Nobody can answer an approval/question in a background run. The
		// agent must produce the artifact in one turn.
		Mode: types.RunModeUnattended,
		RunNote: "This is an unattended AI twin scene generation run. Do not ask the user " +
			"questions. Write the final scene HTML to /workspace/output and finish.",
		WebSearchEnabled: agent.Config.WebSearchEnabled,
	}

	bus := event.NewEventBus()
	var (
		mu          sync.Mutex
		finalAnswer string
		totalMs     int64
		modelID     string
		usage       *types.TokenUsage
		runErr      error
		completed   bool
		suspended   bool
	)
	bus.On(event.EventAgentComplete, func(_ context.Context, evt event.Event) error {
		data, ok := evt.Data.(event.AgentCompleteData)
		if !ok {
			return nil
		}
		mu.Lock()
		defer mu.Unlock()
		completed = true
		finalAnswer = data.FinalAnswer
		totalMs = data.TotalDurationMs
		if data.ModelID != "" {
			modelID = data.ModelID
		}
		if u, ok := data.Usage.(*types.TokenUsage); ok && u != nil {
			usage = u
		}
		if data.Suspended != nil {
			suspended = true
		}
		return nil
	})
	bus.On(event.EventError, func(_ context.Context, evt event.Event) error {
		if data, ok := evt.Data.(event.ErrorData); ok {
			mu.Lock()
			runErr = errors.New(data.Error)
			mu.Unlock()
		}
		return nil
	})

	qaErr := func() (err error) {
		defer func() {
			if p := recover(); p != nil {
				err = fmt.Errorf("agent executor panicked: %v", p)
			}
		}()
		return r.sessions.AgentQA(ctx, qaReq, bus)
	}()

	mu.Lock()
	if qaErr == nil {
		qaErr = runErr
	}
	if qaErr == nil && suspended {
		qaErr = errors.New("后台生成被智能体中断(需要人工回答),请改用浏览器内生成")
	}
	if qaErr == nil && !completed {
		qaErr = errors.New("智能体未返回完成事件")
	}
	mu.Unlock()
	if qaErr != nil {
		return nil, qaErr
	}

	// Drain the sandbox output before the turn's lease is released. Any
	// failure here is terminal for this run: the scene lifecycle requires a
	// real persisted artifact, never model-provided HTML.
	collectDir, skip := r.artifact.CollectTarget(ctx, session.ID)
	if skip {
		return nil, errors.New("当前沙箱不支持产物目录采集,无法采纳生成结果")
	}
	if collectDir == "" {
		collectDir = skills.ArtifactOutputDir()
	}
	artifacts, collectErr := r.artifact.CollectWithNotify(ctx, session.ID, answer.ID, req.TenantID, collectDir, nil)
	if collectErr != nil {
		return nil, fmt.Errorf("采集生成产物失败: %w", collectErr)
	}

	if strings.TrimSpace(finalAnswer) == "" {
		if stored, getErr := r.messages.GetMessage(ctx, session.ID, answer.ID); getErr == nil && stored != nil {
			finalAnswer = stored.Content
		}
	}
	answer.Content = finalAnswer
	answer.AgentDurationMs = totalMs
	if usage != nil {
		answer.Usage = usage
	}
	answer.Artifacts = append(answer.Artifacts, artifacts...)
	answer.IsCompleted = true
	answer.UpdatedAt = r.now()
	if err := r.messages.UpdateMessage(ctx, answer); err != nil {
		return nil, fmt.Errorf("保存生成回复失败: %w", err)
	}
	if len(answer.Artifacts) == 0 {
		return nil, errors.New("智能体完成但没有在 /workspace/output 生成文件")
	}

	result := &types.TwinRunExecutionResult{
		SessionID: session.ID, UserMessageID: userMsg.ID, AssistantMessageID: answer.ID,
		AgentName: agent.Name, ModelID: firstNonEmptyString(modelID, agent.Config.ModelID),
		Answer: finalAnswer,
	}
	if usage != nil {
		if data, marshalErr := json.Marshal(usage); marshalErr == nil {
			result.Usage = types.JSON(data)
		}
	}
	for i, art := range answer.Artifacts {
		ext := strings.ToLower(strings.TrimSpace(art.FileType))
		if ext == "" {
			if j := strings.LastIndex(art.FileName, "."); j >= 0 {
				ext = strings.ToLower(art.FileName[j:])
			}
		}
		if ext != ".html" && ext != ".htm" {
			continue
		}
		html, readErr := r.readArtifact(ctx, art)
		if readErr != nil {
			logger.Warnf(ctx, "[twin] read artifact %s failed: %v", art.FileName, readErr)
			continue
		}
		result.Artifacts = append(result.Artifacts, types.TwinRunArtifact{
			Index: i, FileName: art.FileName, HTML: html,
		})
	}
	if len(result.Artifacts) == 0 {
		return nil, errors.New("生成目录中没有可采纳的 HTML 文件")
	}
	return result, nil
}

func (r *TwinAgentRunner) readArtifact(ctx context.Context, art types.MessageArtifact) (string, error) {
	if strings.TrimSpace(art.URL) == "" {
		return "", errors.New("artifact has no storage URL")
	}
	rc, err := r.files.GetFile(ctx, art.URL)
	if err != nil {
		return "", err
	}
	defer rc.Close()
	// The ontology artifact validator caps HTML at 3 MiB; read one byte past
	// the cap so an oversized file is rejected there rather than truncated
	// into something that still hashes/looks valid.
	data, err := io.ReadAll(io.LimitReader(rc, (3<<20)+1))
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// ownerContext is ctx acting as the run's creator. The background worker has
// no HTTP request, so every value the service layer reads from context is
// rebuilt here from authoritative rows.
func (r *TwinAgentRunner) ownerContext(ctx context.Context, tenantID uint64, userID string) (context.Context, error) {
	user, err := r.users.GetUserByID(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("加载生成用户失败: %w", err)
	}
	if user == nil || !user.IsActive {
		return nil, errors.New("生成用户的账号已停用")
	}
	membership, err := r.members.GetMembership(ctx, userID, tenantID)
	if err != nil {
		return nil, fmt.Errorf("加载空间成员关系失败: %w", err)
	}
	if membership == nil || membership.Status != types.TenantMemberStatusActive {
		return nil, errors.New("生成用户已不在该空间")
	}
	tenant, err := r.tenants.GetTenantByID(ctx, tenantID)
	if err != nil || tenant == nil {
		return nil, errors.New("生成空间不可用")
	}
	ctx = context.WithValue(ctx, types.TenantIDContextKey, tenantID)
	ctx = context.WithValue(ctx, types.UserIDContextKey, userID)
	ctx = context.WithValue(ctx, types.TenantRoleContextKey, membership.Role)
	ctx = context.WithValue(ctx, types.TenantInfoContextKey, tenant)
	ctx = context.WithValue(ctx, types.UserContextKey, user)
	ctx = types.WithCaller(ctx, types.Caller{TenantID: tenantID, UserID: userID, Role: membership.Role})
	ctx = types.WithPrincipal(ctx, types.Principal{Type: types.PrincipalWebUser, ID: userID})
	return ctx, nil
}

// runnableAgent mirrors the automation runner's availability checks: the
// agent must exist in the workspace, use smart reasoning, and expose a sandbox
// for skill execution.
func (r *TwinAgentRunner) runnableAgent(ctx context.Context, id string, tenantID uint64) (*types.CustomAgent, error) {
	if id == types.BuiltinWikiFixerID || id == types.BuiltinSkillInstallerID {
		return nil, errors.New("该内置智能体不能用于孪生生成")
	}
	agent, err := r.agents.GetAgentByID(ctx, id)
	if err != nil || agent == nil {
		return nil, fmt.Errorf("智能体 %s 在当前空间不可用", id)
	}
	if !types.GrantsOperationCatalog(agent) && agent.TenantID != tenantID {
		return nil, fmt.Errorf("智能体 %s 在当前空间不可用", id)
	}
	if !agent.IsAgentMode() {
		return nil, fmt.Errorf("智能体 %s 未开启智能推理,无法执行孪生生成", id)
	}
	if strings.TrimSpace(agent.Config.SandboxConfigID) == "" {
		return nil, errors.New("智能体未配置沙箱,无法执行 Skill 并产出 HTML")
	}
	return agent, nil
}

// validateTwinRunSkills enforces the agent's skill picker. Per-request
// skill_names is a pin, not an allowlist in the core, so the background runner
// must reject a scene that asks for a skill the agent did not enable.
func validateTwinRunSkills(agent *types.CustomAgent, requested []string) error {
	mode := agent.Config.SkillsSelectionMode
	if len(requested) == 0 {
		if mode == "none" || mode == "" {
			return errors.New("智能体未开启 Skills,无法执行孪生生成")
		}
		return nil
	}
	switch mode {
	case "all":
		return nil
	case "selected":
		allowed := make(map[string]struct{}, len(agent.Config.SelectedSkills))
		for _, name := range agent.Config.SelectedSkills {
			allowed[name] = struct{}{}
		}
		for _, name := range requested {
			if _, ok := allowed[name]; !ok {
				return fmt.Errorf("Skill %s 未在该智能体中启用", name)
			}
		}
		return nil
	default:
		return errors.New("智能体未开启 Skills,无法执行孪生生成")
	}
}
