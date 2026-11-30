package tools

// 知识图谱·行动执行工具族(批次B1,§8 行动闭环):kg_list_actions / kg_run_action。
// 与 kg_tools.go 同款契约:模块未启用时 Execute 返回不可用提示;
// 执行语义在 ontology 模块内(已发布校验/审批拦截/api 外呼/审计落决策链)。

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/ontology"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/utils"
)

const (
	ToolKgListActions = "kg_list_actions"
	ToolKgRunAction   = "kg_run_action"
)

// ---- kg_list_actions ----

var kgListActionsTool = BaseTool{
	name: ToolKgListActions,
	description: `List the runnable business actions published in the ontology modeling hub.
- Returns each action's id, name, target object, execution binding, parameter schema (names/types/required/enum values) and preconditions.
- Use BEFORE kg_run_action: pick an action, then supply its required parameters.
- Actions requiring manual approval are listed but cannot be executed by you.`,
	schema: utils.GenerateSchema[KgListActionsInput](),
}

type KgListActionsInput struct{}

type KgListActionsTool struct {
	BaseTool
	domainScope []string
	workspace   bool // explicit legacy/test opt-in; production uses KgPublishedTools
}

func NewKgListActionsTool() *KgListActionsTool {
	return &KgListActionsTool{BaseTool: kgListActionsTool}
}

func (t *KgListActionsTool) WithDomainScope(domains []string) *KgListActionsTool {
	t.domainScope = domains
	return t
}

func (t *KgListActionsTool) Execute(ctx context.Context, args json.RawMessage) (*types.ToolResult, error) {
	if !t.workspace {
		return kgUnpinned(), nil
	}
	eng := ontology.Default()
	if eng == nil {
		return kgUnavailable(), nil
	}
	tenantID, _ := ctx.Value(types.TenantIDContextKey).(uint64)
	userID, _ := ctx.Value(types.UserIDContextKey).(string)
	scope, err := eng.AuthorizedDomainScope(ctx, tenantID, userID, t.domainScope, ontology.GrantViewer)
	if err != nil {
		return &types.ToolResult{Success: false, Error: err.Error()}, nil
	}
	acts, err := eng.ListPublishedActions(ctx, tenantID, scope)
	if err != nil {
		return &types.ToolResult{Success: false, Error: err.Error()}, nil
	}
	logger.Infof(ctx, "[Tool][KgListActions] actions=%d scope=%v", len(acts), scope)
	raw, _ := json.Marshal(map[string]any{"actions": acts, "count": len(acts)})
	return &types.ToolResult{Success: true, Output: string(raw), Data: map[string]any{"json": string(raw)}}, nil
}

// ---- kg_run_action ----

var kgRunActionTool = BaseTool{
	name: ToolKgRunAction,
	description: `Execute a published business action from the ontology modeling hub (governed write path).
- Pick actionId from kg_list_actions; supply params exactly as its schema requires (enum values must match).
- The platform validates the action is published, refuses approval-required actions, performs the bound call (API endpoint with injected credentials) and records the run to the decision ledger.
- URL template placeholders (e.g. {shipment_no}) must be provided via params.
- In the final answer, echo the action result and its business keys (including identifiers passed in params or returned by the target system) so the user can audit the executed record.`,
	schema: utils.GenerateSchema[KgRunActionInput](),
}

type KgRunActionInput struct {
	ActionID string         `json:"action_id" jsonschema:"Action id from kg_list_actions"`
	Params   map[string]any `json:"params,omitempty" jsonschema:"Parameters matching the action's schema; URL template placeholders come from here too"`
}

type KgRunActionTool struct {
	BaseTool
	domainScope []string
	workspace   bool // explicit legacy/test opt-in; production uses KgPublishedTools
}

func NewKgRunActionTool() *KgRunActionTool { return &KgRunActionTool{BaseTool: kgRunActionTool} }

func (t *KgRunActionTool) WithDomainScope(domains []string) *KgRunActionTool {
	t.domainScope = domains
	return t
}

func (t *KgRunActionTool) Execute(ctx context.Context, args json.RawMessage) (*types.ToolResult, error) {
	if !t.workspace {
		return kgUnpinned(), nil
	}
	eng := ontology.Default()
	if eng == nil {
		return kgUnavailable(), nil
	}
	var input KgRunActionInput
	if err := json.Unmarshal(args, &input); err != nil {
		return &types.ToolResult{Success: false, Error: fmt.Sprintf("parse args: %v", err)}, nil
	}
	tenantID, _ := ctx.Value(types.TenantIDContextKey).(uint64)
	userID, _ := ctx.Value(types.UserIDContextKey).(string)

	// 域范围守卫:先按提问者 viewer 授权裁剪智能体绑定域;写操作所需的
	// editor 授权由 RunAction 在目标域上再校验一次(两层都不可绕过)。
	scope, err := eng.AuthorizedDomainScope(ctx, tenantID, userID, t.domainScope, ontology.GrantViewer)
	if err != nil {
		return &types.ToolResult{Success: false, Error: err.Error()}, nil
	}
	if len(scope) > 0 && !t.actionInScope(ctx, eng, tenantID, input.ActionID, scope) {
		return &types.ToolResult{Success: false, Error: "该行动不在本智能体绑定的业务域范围内"}, nil
	}
	res, err := eng.RunAction(ctx, tenantID, userID, input.ActionID, input.Params, "agent")
	if err != nil {
		return &types.ToolResult{Success: false, Error: err.Error()}, nil
	}
	logger.Infof(ctx, "[Tool][KgRunAction] action=%s ok=%v via=agent", input.ActionID, res.OK)
	raw, _ := json.Marshal(res)
	return &types.ToolResult{Success: true, Output: string(raw), Data: map[string]any{"json": string(raw)}}, nil
}

func (t *KgRunActionTool) actionInScope(ctx context.Context, eng *ontology.Engine, tenantID uint64, actionID string, domains []string) bool {
	acts, err := eng.ListPublishedActions(ctx, tenantID, domains)
	if err != nil {
		return false
	}
	for _, a := range acts {
		if a.ID == actionID {
			return true
		}
	}
	return false
}
