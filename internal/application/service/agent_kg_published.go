package service

import (
	"context"
	"encoding/json"

	"github.com/Tencent/WeKnora/internal/agent"
	"github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/types"
)

// restoreAgentPublishedSelection is deliberately in the common AgentQA path:
// HTTP recovery, IM, automation and delegated recovery cannot select their own
// version. A resume reads only the original durable request, never latest.
func restoreAgentPublishedSelection(req *types.QARequest) {
	req.KgPublished = nil
	if req.Resume == nil {
		return
	}
	req.KgPublished = &types.AgentPublishedModel{State: types.AgentPublishedLegacy}
	req.KgDomains = nil
	snap, err := agent.DecodeRunSnapshot(req.Resume.Snapshot)
	if err != nil {
		req.KgPublished.State = types.AgentPublishedUnavailable
		return
	}
	if len(snap.Request) == 0 {
		return
	}
	var saved types.ResumableAgentRequest
	if err := json.Unmarshal(snap.Request, &saved); err != nil {
		req.KgPublished.State = types.AgentPublishedUnavailable
		return
	}
	if saved.KgPublished != nil {
		selection := *saved.KgPublished
		req.KgPublished = &selection
		req.KgDomains = append([]string(nil), saved.KgDomains...)
	}
}

// bindAgentPublishedTools is also used by direct CreateAgentEngine callers.
// No transport can bypass this registry gate. The result owns the loaded view;
// config holds only the serializable server selection for suspension.
func bindAgentPublishedTools(ctx context.Context, config *types.AgentConfig) *tools.KgPublishedTools {
	tenantID, _ := ctx.Value(types.TenantIDContextKey).(uint64)
	kg := tools.NewKgPublishedTools(ctx, tenantID, config.KgDomains, config.KgPublished)
	selection := kg.Selection()
	config.KgPublished = &selection
	return kg
}

// Keep capability notes separate from SystemPrompt: setting an otherwise-empty
// template would replace the agent's default prompt rather than supplement it.
func agentPublishedRunNote(selection *types.AgentPublishedModel) string {
	if selection != nil && selection.State != types.AgentPublishedReady && selection.State != types.AgentPublishedUnbound {
		note := "本轮固定发布模型不可用，知识图谱 kg_* 能力已禁用；普通问答、文档检索和知识库图谱能力不受影响。不得读取工作区或重新选择 latest 作为替代。"
		switch selection.State {
		case types.AgentPublishedNone:
			note = "本轮开始时没有已发布模型版本，kg_* 能力在本轮及挂起恢复中保持禁用；发布后请开始新一轮问答。不得读取当前工作区作为替代。普通问答和文档检索仍可使用。"
		case types.AgentPublishedLegacy:
			note = "这是没有固定发布版本标识的旧运行恢复，kg_* 能力已明确禁用；不得选择 latest 或读取工作区。请开始新一轮以使用已发布模型，普通问答和文档检索仍可使用。"
		}
		return "Runtime capability note: " + note
	}
	return ""
}
