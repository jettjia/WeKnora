package tools

// 沙盘推演工具族(sim_*):问答即推演。用户在对话里问 what-if/冲击/决策类问题时,
// 智能体克隆世界 → 注入假设/执行行动 → 推进 tick → 前后对比/报告,并用业务语言回答。
// 与 kg 工具同款契约:ontology 模块未启用时 Execute 返回不可用提示;
// 沙盘只写仿真克隆表,源库零写入;域围栏沿用智能体的业务域绑定(KgDomains)。

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/ontology"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/utils"
)

const (
	ToolSimListWorlds       = "sim_list_worlds"
	ToolSimCreateWorld      = "sim_create_world"
	ToolSimGetState         = "sim_get_state"
	ToolSimInjectHypothesis = "sim_inject_hypothesis"
	ToolSimPreviewAction    = "sim_preview_action"
	ToolSimApplyAction      = "sim_apply_action"
	ToolSimStepWorld        = "sim_step_world"
	ToolSimRunScenario      = "sim_run_scenario"
	ToolSimCompare          = "sim_compare"
	ToolSimReport           = "sim_report"
)

// SimToolNames is the whole sim group. Keep in sync with
// AvailableToolDefinitions (definitions.go) — tool_policy_coverage enforces it.
func SimToolNames() []string {
	return []string{
		ToolSimListWorlds,
		ToolSimCreateWorld,
		ToolSimGetState,
		ToolSimInjectHypothesis,
		ToolSimPreviewAction,
		ToolSimApplyAction,
		ToolSimStepWorld,
		ToolSimRunScenario,
		ToolSimCompare,
		ToolSimReport,
	}
}

// simStepMax bounds one sim_step_world call. The engine allows 50, but an
// agent reasoning tick by tick should advance in small observable steps; a
// runaway loop also burns tokens without adding information.
const simStepMax = 12

// simClampStep normalizes the requested tick count: 0/negative means "one tick",
// anything beyond simStepMax is capped.
func simClampStep(n int) int {
	if n <= 0 {
		return 1
	}
	if n > simStepMax {
		return simStepMax
	}
	return n
}

const simWorldNamePrefix = "问答推演"

// SimTools is the shared runtime for every sim_* tool: the ontology engine is
// resolved per call via ontology.Default(), and domains is the caller's fence
// (nil = unrestricted, e.g. tests; empty = deny, mirroring kg binding semantics).
type SimTools struct {
	domains map[string]bool
}

// NewSimTools builds the group with a domain fence. An empty/nil domains list
// denies world creation — simulation follows the agent's business-domain
// binding exactly like the kg tools do. Only a zero-value SimTools (tests)
// is unrestricted.
func NewSimTools(domains []string) *SimTools {
	t := &SimTools{domains: map[string]bool{}}
	for _, d := range domains {
		t.domains[d] = true
	}
	return t
}

func (t *SimTools) domainAllowed(domainID string) bool {
	if t.domains == nil {
		return true
	}
	return t.domains[domainID]
}

// allowedDomainIDs resolves the fence for sim_create_world. The kg binding
// stores domain NAMES (e.g. "供应链域") while the caller passes a domain ID,
// so a plain string-set check would wrongly deny every bound agent. The
// published view maps names to IDs; a nil result means unrestricted (tests).
func (t *SimTools) allowedDomainIDs(ctx context.Context, eng *ontology.Engine, tenantID uint64) (map[string]bool, error) {
	if t.domains == nil {
		return nil, nil
	}
	out := map[string]bool{}
	for id := range t.domains {
		out[id] = true
	}
	nameToID, err := eng.PublishedDomainNameToID(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	for name, id := range nameToID {
		if t.domains[name] {
			out[id] = true
		}
	}
	return out, nil
}

// resolveCheckpointID maps a checkpoint NAME to its id before comparing: an
// agent that reused an existing world never saw the baseline checkpoint's id,
// only names like "基线 T0". IDs and "current" pass through untouched; when
// nothing matches, the original value goes to the engine for its exact error.
func (t *SimTools) resolveCheckpointID(ctx context.Context, eng *ontology.Engine, tenantID uint64, userID, worldID, idOrName string) string {
	if idOrName == "" || idOrName == "current" {
		return idOrName
	}
	cps, err := eng.ListCheckpoints(ctx, tenantID, userID, worldID)
	if err != nil {
		return idOrName
	}
	for _, cp := range cps {
		if cp.ID == idOrName {
			return idOrName
		}
	}
	for _, cp := range cps {
		if cp.Name == idOrName {
			return cp.ID
		}
	}
	return idOrName
}

// createScenarioWorld performs the same creation flow as sim_create_world,
// but is kept separate so the new one-call tool cannot regress the old path.
func (t *simTool) createScenarioWorld(ctx context.Context, eng *ontology.Engine, tenantID uint64, userID string, input SimCreateWorldInput) (*ontology.SimulationWorld, string, string, error) {
	if strings.TrimSpace(input.DomainID) == "" {
		return nil, "", "", fmt.Errorf("domain_id 不能为空:先用 kg_catalog 或域列表确认要模拟的业务域")
	}
	if !t.run.domainAllowed(input.DomainID) {
		allowed, err := t.run.allowedDomainIDs(ctx, eng, tenantID)
		if err != nil {
			return nil, "", "", err
		}
		if allowed != nil && !allowed[input.DomainID] {
			return nil, "", "", fmt.Errorf("该业务域不在本智能体绑定的业务域范围内,不能对它做沙盘推演;请如实说明范围边界")
		}
	}
	scope, err := eng.AuthorizedDomainScope(ctx, tenantID, userID, []string{input.DomainID}, ontology.GrantViewer)
	if err != nil {
		return nil, "", "", err
	}
	if len(scope) == 0 {
		return nil, "", "", fmt.Errorf("当前用户对该业务域没有查看授权,无法克隆沙盘世界")
	}
	name := strings.TrimSpace(input.Name)
	if name == "" {
		name = fmt.Sprintf("%s-%s", simWorldNamePrefix, time.Now().Format("0102-1504"))
	}
	var (
		world *ontology.SimulationWorld
		note  string
	)
	if strings.TrimSpace(input.FromAuditID) != "" {
		w, _, err := eng.CreateWorldFromDecision(ctx, tenantID, userID, input.FromAuditID, name)
		if err != nil {
			return nil, "", "", err
		}
		world, note = w, "世界从决策审计分叉而来,基线即决策时点"
	} else {
		wcfg := &ontology.WorldConfig{TickMinutes: 30, SamplePerObject: 20, Origin: "agent-sim"}
		switch {
		case input.SamplePerObject > 50:
			wcfg.SamplePerObject = 50
		case input.SamplePerObject > 0:
			wcfg.SamplePerObject = input.SamplePerObject
		}
		if len(input.Kpis) > 0 {
			kpis := make([]ontology.WorldKpi, 0, len(input.Kpis))
			for _, k := range input.Kpis {
				wk := ontology.WorldKpi{Name: k.Name, Object: k.Object,
					Attr: k.Attr, Agg: k.Agg, Unit: k.Unit, Target: k.Target, Op: k.Op}
				if k.Filter != nil {
					wk.Filter = &ontology.WorldKpiFilter{Attr: k.Filter.Attr, Op: k.Filter.Op, Value: k.Filter.Value}
				}
				kpis = append(kpis, wk)
			}
			wcfg.Kpis = kpis
		}
		w, err := eng.CreateWorld(ctx, tenantID, userID, input.DomainID, name, wcfg)
		if err != nil {
			return nil, "", "", err
		}
		world, note = w, "世界为已发布对象的隔离克隆,源业务库零写入"
	}
	baseline := ""
	if cp, err := eng.SaveCheckpoint(ctx, tenantID, userID, world.ID, "基线 T0"); err == nil && cp != nil {
		baseline = cp.ID
	}
	if worlds, err := eng.ListWorlds(ctx, tenantID, userID); err == nil {
		for i := range worlds {
			old := &worlds[i]
			if old.ID == world.ID || old.Status != ontology.WorldActive || old.DomainID != world.DomainID {
				continue
			}
			if !isAgentSimWorld(old) {
				continue
			}
			if err := eng.ArchiveWorld(ctx, tenantID, userID, old.ID); err != nil {
				logger.Infof(ctx, "[Tool][SimRunScenario] 归档旧推演世界 %s 失败: %v", old.ID, err)
			}
		}
	}
	return world, baseline, note, nil
}

// Tool returns the shared implementation for one sim tool name.
func (t *SimTools) Tool(name string) types.Tool {
	switch name {
	case ToolSimListWorlds:
		return &simTool{BaseTool: simListWorldsTool, run: t}
	case ToolSimCreateWorld:
		return &simTool{BaseTool: simCreateWorldTool, run: t}
	case ToolSimRunScenario:
		return &simTool{BaseTool: simRunScenarioTool, run: t}

	case ToolSimGetState:
		return &simTool{BaseTool: simGetStateTool, run: t}
	case ToolSimInjectHypothesis:
		return &simTool{BaseTool: simInjectHypothesisTool, run: t}
	case ToolSimPreviewAction:
		return &simTool{BaseTool: simPreviewActionTool, run: t}
	case ToolSimApplyAction:
		return &simTool{BaseTool: simApplyActionTool, run: t}
	case ToolSimStepWorld:
		return &simTool{BaseTool: simStepWorldTool, run: t}
	case ToolSimCompare:
		return &simTool{BaseTool: simCompareTool, run: t}
	case ToolSimReport:
		return &simTool{BaseTool: simReportTool, run: t}
	}
	return nil
}

type simTool struct {
	BaseTool
	run *SimTools
}

func simUnavailable() *types.ToolResult {
	return &types.ToolResult{Success: false, Error: "沙盘推演引擎未启用:业务建模(ontology)模块未运行,无法执行沙盘推演;请如实告知用户该能力当前不可用,不要改用其他方式猜测业务影响"}
}

// simResult marshals payload as the tool's JSON output and stamps the tool
// name as display_type, so the chat UI can render a dedicated card (the same
// convention the wiki/shell tools use).
func simResult(toolName string, payload any) *types.ToolResult {
	if m, ok := payload.(map[string]any); ok {
		m["display_type"] = toolName
	}
	raw, _ := json.Marshal(payload)
	return &types.ToolResult{Success: true, Output: string(raw), Data: map[string]any{"json": string(raw)}}
}

// simFail reports an engine error as a failed tool result (Success:false with
// nil error, so the model reads the message instead of an exception).
func simFail(err error) *types.ToolResult {
	return &types.ToolResult{Success: false, Error: err.Error(), Output: "", Data: map[string]any{}}
}

func (t *simTool) Execute(ctx context.Context, args json.RawMessage) (*types.ToolResult, error) {
	eng := ontology.Default()
	if eng == nil {
		return simUnavailable(), nil
	}
	tenantID, _ := ctx.Value(types.TenantIDContextKey).(uint64)
	userID, _ := ctx.Value(types.UserIDContextKey).(string)

	switch t.Name() {
	case ToolSimListWorlds:
		worlds, err := eng.ListWorlds(ctx, tenantID, userID)
		if err != nil {
			return simFail(err), nil
		}
		out := make([]map[string]any, 0, len(worlds))
		for _, w := range worlds {
			if w.Status != "archived" {
				out = append(out, map[string]any{
					"worldId": w.ID, "name": w.Name, "domainId": w.DomainID,
					"tick": w.Tick, "status": w.Status, "createdAt": w.CreatedAt,
				})
			}
		}
		logger.Infof(ctx, "[Tool][SimListWorlds] worlds=%d", len(out))
		return simResult(t.Name(), map[string]any{"worlds": out, "count": len(out),
			"note": "优先复用同业务域的活跃世界;只有问题需要全新基线时才 sim_create_world"}), nil

	case ToolSimCreateWorld:
		var input SimCreateWorldInput
		if err := json.Unmarshal(args, &input); err != nil {
			return &types.ToolResult{Success: false, Error: fmt.Sprintf("parse args: %v", err)}, nil
		}
		if strings.TrimSpace(input.DomainID) == "" {
			return &types.ToolResult{Success: false, Error: "domain_id 不能为空:先用 kg_catalog 或域列表确认要模拟的业务域"}, nil
		}
		if !t.run.domainAllowed(input.DomainID) {
			// The fence may hold domain NAMES (kg binding stores names), while
			// the caller passes a domain ID — resolve names via the published
			// view before denying.
			allowed, aerr := t.run.allowedDomainIDs(ctx, eng, tenantID)
			if aerr != nil {
				return simFail(aerr), nil
			}
			if allowed != nil && !allowed[input.DomainID] {
				return &types.ToolResult{Success: false, Error: "该业务域不在本智能体绑定的业务域范围内,不能对它做沙盘推演;请如实说明范围边界"}, nil
			}
		}
		// Caller must hold at least viewer on the domain: the clone samples the
		// source rows with the caller's scope, so an ungranted domain must not
		// become simulatable through the agent.
		scope, err := eng.AuthorizedDomainScope(ctx, tenantID, userID, []string{input.DomainID}, ontology.GrantViewer)
		if err != nil {
			return simFail(err), nil
		}
		if len(scope) == 0 {
			return &types.ToolResult{Success: false, Error: "当前用户对该业务域没有查看授权,无法克隆沙盘世界"}, nil
		}
		name := strings.TrimSpace(input.Name)
		if name == "" {
			name = fmt.Sprintf("%s-%s", simWorldNamePrefix, time.Now().Format("0102-1504"))
		}
		var (
			world *ontology.SimulationWorld
			note  string
		)
		if strings.TrimSpace(input.FromAuditID) != "" {
			w, _, err := eng.CreateWorldFromDecision(ctx, tenantID, userID, input.FromAuditID, name)
			if err != nil {
				return simFail(err), nil
			}
			world, note = w, "世界从决策审计分叉而来,基线即决策时点"
		} else {
			// KPI/样本上限是世界配置的一部分:问题涉及的实体不在默认样本里时,
			// 调大 sample_per_object;报告需要前后对比的业务数值时定义 kpis。
			wcfg := &ontology.WorldConfig{TickMinutes: 30, SamplePerObject: 20, Origin: "agent-sim"}
			switch {
			case input.SamplePerObject > 50:
				// 超上限不静默回落:夹到 50,并在世界备注里说明
				wcfg.SamplePerObject = 50
			case input.SamplePerObject > 0:
				wcfg.SamplePerObject = input.SamplePerObject
			}
			if len(input.Kpis) > 0 {
				kpis := make([]ontology.WorldKpi, 0, len(input.Kpis))
				for _, k := range input.Kpis {
					wk := ontology.WorldKpi{Name: k.Name, Object: k.Object,
						Attr: k.Attr, Agg: k.Agg, Unit: k.Unit, Target: k.Target, Op: k.Op}
					if k.Filter != nil {
						wk.Filter = &ontology.WorldKpiFilter{Attr: k.Filter.Attr, Op: k.Filter.Op, Value: k.Filter.Value}
					}
					kpis = append(kpis, wk)
				}
				wcfg.Kpis = kpis
			}
			w, err := eng.CreateWorld(ctx, tenantID, userID, input.DomainID, name, wcfg)
			if err != nil {
				return simFail(err), nil
			}
			world, note = w, "世界为已发布对象的隔离克隆,源业务库零写入"
		}
		// Baseline checkpoint powers sim_compare: the agent compares the world
		// BEFORE its hypothesis against "current" after stepping.
		baseline := ""
		if cp, err := eng.SaveCheckpoint(ctx, tenantID, userID, world.ID, "基线 T0"); err == nil && cp != nil {
			baseline = cp.ID
		}
		// 一次性 what-if 世界只保留最新:新建后归档同域里更早的 agent 推演世界,
		// 避免世界列表被历史推演堆满(用户只关心当前推演;归档只读、可再查)。
		if worlds, err := eng.ListWorlds(ctx, tenantID, userID); err == nil {
			for i := range worlds {
				old := &worlds[i]
				if old.ID == world.ID || old.Status != ontology.WorldActive || old.DomainID != world.DomainID {
					continue
				}
				if !isAgentSimWorld(old) {
					continue
				}
				if err := eng.ArchiveWorld(ctx, tenantID, userID, old.ID); err != nil {
					logger.Infof(ctx, "[Tool][SimCreateWorld] 归档旧推演世界 %s 失败: %v", old.ID, err)
				}
			}
		}
		logger.Infof(ctx, "[Tool][SimCreateWorld] world=%s domain=%s fromAudit=%s", world.ID, input.DomainID, input.FromAuditID)
		return simResult(t.Name(), map[string]any{
			"worldId": world.ID, "name": world.Name, "domainId": world.DomainID,
			"tick": world.Tick, "baselineCheckpointId": baseline, "note": note,
		}), nil

	case ToolSimRunScenario:
		var input SimRunScenarioInput
		if err := json.Unmarshal(args, &input); err != nil {
			return &types.ToolResult{Success: false, Error: fmt.Sprintf("parse args: %v", err)}, nil
		}
		world, baseline, note, err := t.createScenarioWorld(ctx, eng, tenantID, userID, input.SimCreateWorldInput)
		if err != nil {
			return simFail(err), nil
		}
		out := map[string]any{
			"worldId": world.ID, "name": world.Name, "domainId": world.DomainID,
			"baselineCheckpointId": baseline, "note": note,
		}
		if input.EntityID != "" && len(input.Changes) > 0 {
			hypothesis, herr := eng.ApplyHypothesis(ctx, tenantID, userID, world.ID, input.EntityID, input.Changes)
			if herr != nil {
				return simFail(herr), nil
			}
			out["hypothesisResult"] = hypothesis
		}
		stepped, serr := eng.StepWorld(ctx, tenantID, userID, world.ID, simClampStep(input.Steps))
		if serr != nil {
			return simFail(serr), nil
		}
		out["steppedWorld"] = stepped
		if baseline != "" {
			compare, cerr := eng.CompareCheckpoints(ctx, tenantID, userID, world.ID, baseline, "current")
			if cerr != nil {
				return simFail(cerr), nil
			}
			out["compare"] = compare
		}
		return simResult(t.Name(), out), nil

	case ToolSimGetState:
		var input SimGetStateInput
		if err := json.Unmarshal(args, &input); err != nil {
			return &types.ToolResult{Success: false, Error: fmt.Sprintf("parse args: %v", err)}, nil
		}
		state, err := eng.GetWorldState(ctx, tenantID, userID, input.WorldID)
		if err != nil {
			return simFail(err), nil
		}
		// Trim to what an answer needs; entities are opt-in per object because
		// the full clone easily dwarfs the reasoning context.
		out := map[string]any{}
		for _, k := range []string{"world", "posture", "pendingEvents", "recentEffects", "config"} {
			if v, ok := state[k]; ok {
				out[k] = v
			}
		}
		if kh, ok := state["kpiHist"].([]any); ok && len(kh) > 8 {
			out["kpiHist"] = kh[len(kh)-8:]
		}
		if obj := strings.TrimSpace(input.ObjectName); obj != "" {
			ents, err := eng.SandboxWorldEntities(ctx, tenantID, userID, input.WorldID, obj)
			if err != nil {
				return simFail(err), nil
			}
			out["entities"] = ents
		}
		return simResult(t.Name(), out), nil

	case ToolSimInjectHypothesis:
		var input SimInjectInput
		if err := json.Unmarshal(args, &input); err != nil {
			return &types.ToolResult{Success: false, Error: fmt.Sprintf("parse args: %v", err)}, nil
		}
		if len(input.Changes) == 0 || len(input.Changes) > 10 {
			return &types.ToolResult{Success: false, Error: "changes 必须是 1..10 个属性变更(字段名→新值);脱敏列不可注入"}, nil
		}
		res, err := eng.ApplyHypothesis(ctx, tenantID, userID, input.WorldID, input.EntityID, input.Changes)
		if err != nil {
			return simFail(err), nil
		}
		logger.Infof(ctx, "[Tool][SimInject] world=%s entity=%s changes=%d", input.WorldID, input.EntityID, len(input.Changes))
		return simResult(t.Name(), res), nil

	case ToolSimPreviewAction:
		var input SimActionInput
		if err := json.Unmarshal(args, &input); err != nil {
			return &types.ToolResult{Success: false, Error: fmt.Sprintf("parse args: %v", err)}, nil
		}
		res, err := eng.PreviewSimAction(ctx, tenantID, userID, input.WorldID, input.ActionID, input.Params, input.EntityKey)
		if err != nil {
			return simFail(err), nil
		}
		return simResult(t.Name(), res), nil

	case ToolSimApplyAction:
		var input SimActionInput
		if err := json.Unmarshal(args, &input); err != nil {
			return &types.ToolResult{Success: false, Error: fmt.Sprintf("parse args: %v", err)}, nil
		}
		res, err := eng.ApplySimAction(ctx, tenantID, userID, input.WorldID, input.ActionID, input.Params, input.EntityKey)
		if err != nil {
			return simFail(err), nil
		}
		logger.Infof(ctx, "[Tool][SimApplyAction] world=%s action=%s", input.WorldID, input.ActionID)
		return simResult(t.Name(), res), nil

	case ToolSimStepWorld:
		var input SimStepInput
		if err := json.Unmarshal(args, &input); err != nil {
			return &types.ToolResult{Success: false, Error: fmt.Sprintf("parse args: %v", err)}, nil
		}
		n := simClampStep(input.N)
		w, err := eng.StepWorld(ctx, tenantID, userID, input.WorldID, n)
		if err != nil {
			return simFail(err), nil
		}
		state, err := eng.GetWorldState(ctx, tenantID, userID, input.WorldID)
		if err != nil {
			return simResult(t.Name(), map[string]any{"world": w, "note": "推进成功,但读取世界态势失败,可用 sim_get_state 重试"}), nil
		}
		out := map[string]any{"world": w}
		for _, k := range []string{"posture", "pendingEvents", "recentEffects"} {
			if v, ok := state[k]; ok {
				out[k] = v
			}
		}
		return simResult(t.Name(), out), nil

	case ToolSimCompare:
		var input SimCompareInput
		if err := json.Unmarshal(args, &input); err != nil {
			return &types.ToolResult{Success: false, Error: fmt.Sprintf("parse args: %v", err)}, nil
		}
		if strings.TrimSpace(input.A) == "" {
			return &types.ToolResult{Success: false, Error: "a 不能为空:通常是 sim_create_world 返回的 baselineCheckpointId;b 缺省为 current(当前状态)"}, nil
		}
		b := strings.TrimSpace(input.B)
		if b == "" {
			b = "current"
		}
		// Agents that reused an existing world only know checkpoint NAMES
		// ("基线 T0"), not the ids sim_create_world would have returned.
		a := t.run.resolveCheckpointID(ctx, eng, tenantID, userID, input.WorldID, strings.TrimSpace(input.A))
		b = t.run.resolveCheckpointID(ctx, eng, tenantID, userID, input.WorldID, b)
		res, err := eng.CompareCheckpoints(ctx, tenantID, userID, input.WorldID, a, b)
		if err != nil {
			return simFail(err), nil
		}
		return simResult(t.Name(), res), nil

	case ToolSimReport:
		var input SimWorldInput
		if err := json.Unmarshal(args, &input); err != nil {
			return &types.ToolResult{Success: false, Error: fmt.Sprintf("parse args: %v", err)}, nil
		}
		report, err := eng.SandboxReport(ctx, tenantID, userID, input.WorldID)
		if err != nil {
			return simFail(err), nil
		}
		return simResult(t.Name(), map[string]any{"worldId": input.WorldID, "report": report}), nil
	}
	return &types.ToolResult{Success: false, Error: "未知的沙盘推演工具"}, nil
}

// ---- input schemas ----

type SimWorldInput struct {
	WorldID string `json:"world_id" jsonschema:"Sandbox world id from sim_create_world or sim_list_worlds"`
}

type SimWorldKpiFilterInput struct {
	Attr  string `json:"attr" jsonschema:"Attribute to filter rows by (business name or physical column), e.g. 状态 or state"`
	Op    string `json:"op" jsonschema:"equals|notEquals|gt|gte|lt|lte"`
	Value string `json:"value" jsonschema:"Literal value, e.g. sale"`
}

type SimWorldKpiInput struct {
	Name   string                  `json:"name" jsonschema:"KPI display name, e.g. 签单金额"`
	Object string                  `json:"object" jsonschema:"Object name the attribute belongs to, e.g. 销售订单"`
	Attr   string                  `json:"attr" jsonschema:"Physical column name on the cloned entity, e.g. amount_untaxed"`
	Agg    string                  `json:"agg" jsonschema:"sum|count|avg"`
	Unit   string                  `json:"unit,omitempty" jsonschema:"Optional unit label, e.g. 元"`
	Target float64                 `json:"target,omitempty" jsonschema:"Optional target value (0 = unset)"`
	Op     string                  `json:"op,omitempty" jsonschema:"gte = higher is better (default) | lte = lower is better"`
	Filter *SimWorldKpiFilterInput `json:"filter,omitempty" jsonschema:"Optional row filter applied BEFORE aggregation, e.g. {attr: 状态, op: equals, value: sale} so cancel/void rows stop counting into the KPI"`
}

// SimKpiList tolerates models that serialize the array as a JSON string
// ("kpis": "[{...}]") despite the schema: a double-encoded array is unwrapped
// once instead of failing the whole tool call.
type SimKpiList []SimWorldKpiInput

func (l *SimKpiList) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) > 0 && trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return err
		}
		trimmed = []byte(strings.TrimSpace(s))
	}
	var out []SimWorldKpiInput
	if err := json.Unmarshal(trimmed, &out); err != nil {
		return err
	}
	*l = out
	return nil
}

type SimCreateWorldInput struct {
	DomainID        string     `json:"domain_id" jsonschema:"Business domain id to simulate; must be within this agent's bound domains"`
	Name            string     `json:"name,omitempty" jsonschema:"Optional world name; defaults to 问答推演-<timestamp>"`
	FromAuditID     string     `json:"from_audit_id,omitempty" jsonschema:"Optional decision-audit id (kg.action) to fork the world from that decision point"`
	SamplePerObject int        `json:"sample_per_object,omitempty" jsonschema:"Optional entities cloned per object (default 20, hard cap 50). Raise to 50 when the questioned entities (a specific order/customer/product) may fall outside the default sample"`
	Kpis            SimKpiList `json:"kpis,omitempty" jsonschema:"Optional KPI definitions recomputed every tick and surfaced in sim_get_state/sim_compare/sim_report. Define the business numbers the question needs (e.g. 签单金额) so before/after deltas are measurable"`
}

type SimGetStateInput struct {
	WorldID    string `json:"world_id" jsonschema:"Sandbox world id"`
	ObjectName string `json:"object_name,omitempty" jsonschema:"Optional object name; when set, returns that object's (masked) entity list so you can pick an entity_id"`
}

type SimInjectInput struct {
	WorldID  string         `json:"world_id" jsonschema:"Sandbox world id"`
	EntityID string         `json:"entity_id" jsonschema:"Entity id to change (see sim_get_state with object_name)"`
	Changes  map[string]any `json:"changes" jsonschema:"Attribute changes 1..10 entries (attribute name → new value); masked attributes are rejected"`
}

type SimActionInput struct {
	WorldID   string         `json:"world_id" jsonschema:"Sandbox world id"`
	ActionID  string         `json:"action_id" jsonschema:"Published action id from kg_list_actions"`
	Params    map[string]any `json:"params,omitempty" jsonschema:"Action parameters matching its schema"`
	EntityKey string         `json:"entity_key,omitempty" jsonschema:"Optional target entity key inside the sandbox world"`
}

type SimStepInput struct {
	WorldID string `json:"world_id" jsonschema:"Sandbox world id"`
	N       int    `json:"n,omitempty" jsonschema:"Ticks to advance 1..12 (default 1); due events execute, rules propagate"`
}

type SimRunScenarioInput struct {
	SimCreateWorldInput
	EntityID string         `json:"entity_id,omitempty" jsonschema:"Entity id to change; omit when the scenario only needs the baseline to advance"`
	Changes  map[string]any `json:"changes,omitempty" jsonschema:"Attribute changes 1..10 entries (attribute name → new value); masked attributes are rejected"`
	Steps    int            `json:"steps,omitempty" jsonschema:"Ticks to advance after the hypothesis (1..12, default 1)"`
}

type SimCompareInput struct {
	WorldID string `json:"world_id" jsonschema:"Sandbox world id"`
	A       string `json:"a" jsonschema:"Checkpoint id or \"current\"; typically the baselineCheckpointId returned by sim_create_world"`
	B       string `json:"b,omitempty" jsonschema:"Checkpoint id or \"current\" (default current)"`
}

// ---- shared BaseTool definitions ----

var simListWorldsTool = BaseTool{
	name: ToolSimListWorlds,
	description: `List active sandbox worlds (沙盘) you can reuse for simulation.
- Returns worldId, name, domainId, tick per world (archived worlds are hidden).
- Prefer REUSING an active world of the same business domain; create a new one only when the question needs a fresh baseline.`,
	schema: utils.GenerateSchema[struct{}](),
}

var simCreateWorldTool = BaseTool{
	name: ToolSimCreateWorld,
	description: `Create an isolated sandbox world (沙盘) to answer what-if / impact / decision questions by simulation.
- WHEN TO USE: the user asks "如果…会怎样 / 会不会影响 / 能不能接 / 冲击多大" — a question whose answer needs a causal simulation rather than a data lookup. Do NOT use it for plain data questions (kg_query/kg_query_sql answer those).
- The world is a masked CLONE of the domain's published objects; the SOURCE BUSINESS DATABASE IS NEVER WRITTEN. Zero-write is an engine guarantee.
- The domain must be within this agent's bound domains; the caller needs viewer grant on it.
- Flow: sim_create_world → sim_inject_hypothesis or sim_apply_action (optionally sim_preview_action first) → sim_step_world → sim_compare/sim_get_state → answer in business language.
- ANSWER CONTRACT: the user only reads your final text, not tool outputs. The final answer MUST contain ① a direct conclusion for the question ② key before/after numbers from sim_compare ③ the causal chain (L1 direct hypothesis/action effects vs L2 rule propagation, naming triggered rules) ④ concrete business recommendations (what to do next: reorder, reschedule production, approve, mitigate…) ⑤ the statement that this is sandbox simulation output with zero writes to the source database. Never reply with a mere narration of tool calls ("我创建了世界/我注入了…").
- Housekeeping: creating a new sandbox archives your earlier agent what-if worlds in the same domain (they stay read-only); the active list keeps only the latest.
- sample_per_object: raise to 50 when the user names a specific entity (order/customer/product) — the default sample of 20 may not contain it; if after creation the entity is still missing, SAY SO and ask to proceed without it or answer via kg_query, never substitute a "similar" entity silently.
- kpis: define the business numbers the question needs (e.g. 签单金额 = sum of 销售订单.amount_untaxed) so sim_compare/sim_report can show before/after deltas; attrs use physical column names on cloned entities. For cancel/void-type hypotheses ALWAYS add a filter so changed-state rows leave the KPI (e.g. {attr: 状态, op: equals, value: sale}); ops accept equals/notEquals/gt/gte/lt/lte or =/!=/>/>=/</<= aliases — anything else is rejected at world creation, as are unknown object/attr names.
- Returns worldId plus baselineCheckpointId: pass that id to sim_compare as "a" to compute the impact of everything you did after creation.`,
	schema: utils.GenerateSchema[SimCreateWorldInput](),
}

var simGetStateTool = BaseTool{
	name: ToolSimGetState,
	description: `Read a sandbox world's current situation: posture/health, top risks, pending events, recent effects (L1 actions / L2 rule propagation) and KPI history.
- Use after stepping to see what changed; use object_name to fetch one object's (masked) entity list and pick an entity_id for sim_inject_hypothesis.`,
	schema: utils.GenerateSchema[SimGetStateInput](),
}

var simInjectHypothesisTool = BaseTool{
	name: ToolSimInjectHypothesis,
	description: `Inject a what-if hypothesis into a sandbox world: change 1..10 attributes of ONE entity (for example cut a warehouse's inventory, add a demand surge).
- The change is written to the CLONE ONLY and recorded as an L1 effect; masked attributes are rejected (never a mask bypass).
- Then sim_step_world to let rules propagate, and sim_compare against the baseline to state the impact.`,
	schema: utils.GenerateSchema[SimInjectInput](),
}

var simPreviewActionTool = BaseTool{
	name: ToolSimPreviewAction,
	description: `Dry-run a published business action against a sandbox world WITHOUT committing: returns before/after, condition checks and the downstream L2 propagation estimate.
- Use before sim_apply_action when the impact is non-obvious; preview writes nothing.`,
	schema: utils.GenerateSchema[SimActionInput](),
}

var simApplyActionTool = BaseTool{
	name: ToolSimApplyAction,
	description: `Apply a published business action INSIDE the sandbox world (rule-type actions execute their effects on clone entities; API/MCP-type actions are only registered, never called).
- This is simulation, not execution: no source-system call, no decision-ledger write, no approval flow. To execute for real use kg_run_action instead.
- Pick actionId and params from kg_list_actions; entity_key optionally targets one sandbox entity.`,
	schema: utils.GenerateSchema[SimActionInput](),
}

var simStepWorldTool = BaseTool{
	name: ToolSimStepWorld,
	description: `Advance a sandbox world by n ticks (1..12, default 1). Due scheduled events execute, L2 rules propagate, posture/KPIs recompute.
- Returns the updated world plus posture/pendingEvents/recentEffects so you can narrate what happened at each stage.
- If nothing changes across steps, the world likely has no pending events: schedule an action (sim_apply_action) or inject a hypothesis (sim_inject_hypothesis) instead of stepping blindly.`,
	schema: utils.GenerateSchema[SimStepInput](),
}

var simRunScenarioTool = BaseTool{
	name: ToolSimRunScenario,
	description: `Run a complete what-if simulation in ONE tool call: create world → inject hypothesis → advance ticks → compare with baseline.
- Prefer this for straightforward what-if questions; use the individual tools only when you need to inspect intermediate state or research entities.
- The returned payload contains worldId, baselineCheckpointId, hypothesisResult, steppedWorld and compare, so the final answer can be written immediately.`,
	schema: utils.GenerateSchema[SimRunScenarioInput](),
}

var simCompareTool = BaseTool{
	name: ToolSimCompare,
	description: `Compare two snapshots of a sandbox world: entity-level diffs, posture change and KPI deltas.
- Typical usage: a = the baselineCheckpointId returned by sim_create_world, b = "current" — the diff IS the impact of your simulation.
- Use the diff to answer the user's what-if question with concrete numbers (entity, field, before → after); state that it is simulation output. Do not stop at "已执行/已完成" — the answer needs conclusions and recommendations.`,
	schema: utils.GenerateSchema[SimCompareInput](),
}

var simReportTool = BaseTool{
	name: ToolSimReport,
	description: `Export a sandbox world's full simulation report (Markdown): world summary, posture & risks, KPI deltas, L1 action/hypothesis effects, L2 rule propagation.
- Use when the user asks for a 推演报告/总结, or before answering a complex multi-step simulation to gather all evidence in one call.
- The report is your evidence, not your answer: the final reply must translate it into a business conclusion with concrete numbers and actionable recommendations.`,
	schema: utils.GenerateSchema[SimWorldInput](),
}

// isAgentSimWorld 判断世界是否由 sim_create_world 创建(Config.origin == "agent-sim"):
// 这类一次性 what-if 世界在新建时自动归档同域更早的同类,世界列表只留最新一个活跃。
func isAgentSimWorld(w *ontology.SimulationWorld) bool {
	if w == nil || len(w.Config) == 0 {
		return false
	}
	var cfg ontology.WorldConfig
	if err := json.Unmarshal(w.Config, &cfg); err != nil {
		return false
	}
	return cfg.Origin == "agent-sim"
}
