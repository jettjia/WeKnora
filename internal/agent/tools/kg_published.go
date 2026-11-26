package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/ontology"
	"github.com/Tencent/WeKnora/internal/types"
)

// KgPublishedTools is one run's immutable ontology view, shared by every kg_*
// tool. It retains no context or authorization decision: each Execute checks
// the current caller against current grants. A failed selection is also final.
type KgPublishedTools struct {
	engine    *ontology.Engine
	view      *ontology.PublishedReadView
	tenantID  uint64
	domains   []string
	selection types.AgentPublishedModel
}

// NewKgPublishedTools selects latest only for a NEW run (selection == nil).
// A resumed run supplies its durable selection, including no-version/failure.
// There is deliberately no workspace fallback and no version tool parameter.
func NewKgPublishedTools(ctx context.Context, tenantID uint64, domains []string, selection *types.AgentPublishedModel) *KgPublishedTools {
	t := &KgPublishedTools{engine: ontology.Default(), tenantID: tenantID, domains: append([]string(nil), domains...)}
	if selection != nil {
		t.selection = *selection
		if selection.State != types.AgentPublishedReady || selection.VersionID == "" {
			if selection.State == types.AgentPublishedReady || selection.State == "" {
				t.selection.State = types.AgentPublishedUnavailable
			}
			return t
		}
	}
	if len(domains) == 0 {
		t.selection.State = types.AgentPublishedUnbound
		return t
	}
	if t.engine == nil {
		t.selection.State = types.AgentPublishedUnavailable
		return t
	}
	view, err := t.engine.LoadPublishedReadView(ctx, tenantID, t.selection.VersionID)
	if err != nil || view == nil || view.VersionID() == "" {
		t.selection.State = types.AgentPublishedUnavailable
		if selection == nil && errors.Is(err, ontology.ErrNotFound) {
			t.selection.State = types.AgentPublishedNone
		}
		return t
	}
	// A named historical version must never be silently redirected to latest.
	if selection != nil && view.VersionID() != selection.VersionID {
		t.selection.State = types.AgentPublishedUnavailable
		return t
	}
	t.view = view
	t.selection = types.AgentPublishedModel{
		State: types.AgentPublishedReady, VersionID: view.VersionID(), VersionName: view.VersionName(),
	}
	return t
}

func (t *KgPublishedTools) Selection() types.AgentPublishedModel { return t.selection }
func (t *KgPublishedTools) Available() bool                      { return t != nil && t.view != nil }

// Tool returns only fixed-view implementations. Action submissions use the
// published contract executor; no tool can fall back to workspace definitions.
func (t *KgPublishedTools) Tool(name string) types.Tool {
	var base BaseTool
	switch name {
	case ToolKgSearch:
		base = kgSearchTool
	case ToolKgCatalog:
		base = kgCatalogTool
	case ToolKgQuery:
		base = kgQueryTool
	case ToolKgQuerySQL:
		base = kgQuerySQLTool
	case ToolKgTracePath:
		base = kgTracePathTool
	case ToolKgRelationFacts:
		base = kgRelationFactsTool
	case ToolKgGetSubgraph:
		base = kgGetSubgraphTool
	case ToolKgEnhanceRAG:
		base = kgEnhanceRAGTool
	case ToolKgListActions:
		base = kgListActionsTool
		base.description = "List business actions from this run's fixed published model, including each action's executable flag, executionBlockReason and approvalRequired. Only executable actions can be submitted with kg_run_action; follow executionBlockReason for blocked definitions, and republish when execution references are missing. No workspace fallback."
	case ToolKgRunAction:
		base = kgRunActionTool
		base.description = "Submit an executable action from kg_list_actions using this run's fixed published model and params matching its schema. The server rechecks current scope and authorization and freezes the execution contract. pending=true means submitted for approval, NOT executed: report the runId and approval hint. Never retry an uncertain outcome or fall back to a workspace action."
	default:
		return nil
	}
	return &kgPublishedTool{BaseTool: base, run: t}
}

type kgPublishedTool struct {
	BaseTool
	run *KgPublishedTools
	// 每次调用(Execute)的遥测状态:并发工具调用各自持有一个 kgPublishedTool
	// (Tool() 每次新建),状态放这里而不是共享的 run,否则并行调用互相关掉
	// 对方的遥测记录(进化#2 实测教训)。
	telemetryDone bool
}

func (t *kgPublishedTool) result(payload any, note, problem string) (*types.ToolResult, error) {
	body := map[string]any{}
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			return nil, err
		}
		if err := json.Unmarshal(raw, &body); err != nil {
			return nil, err
		}
	}
	body["modelVersionId"] = t.run.selection.VersionID
	body["modelVersion"] = t.run.selection.VersionName
	body["modelSource"] = "published"
	if note != "" {
		body["note"] = note
	}
	if problem != "" {
		body["note"] = problem
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	return &types.ToolResult{Success: problem == "", Error: problem, Output: string(raw), Data: map[string]any{"json": string(raw)}}, nil
}

func (t *kgPublishedTool) fail(err error) (*types.ToolResult, error) {
	return t.failWith(context.Background(), err)
}

func (t *kgPublishedTool) runEngine() *ontology.Engine {
	if t == nil || t.run == nil {
		return nil
	}
	return t.run.engine
}

func (t *kgPublishedTool) failWith(ctx context.Context, err error) (*types.ToolResult, error) {
	// 拒绝遥测(进化#2):refusal 语料是本体的"错误训练集",比成功记录更值钱。
	// 状态在 per-call 的 t 上,与成功出口互斥且不影响并行调用。
	if eng := t.runEngine(); eng != nil && !t.telemetryDone {
		t.telemetryDone = true
		code := ""
		if qp, ok := ontology.ProblemOf(err); ok {
			code = qp.Code
		}
		userID, sessionID, userQuery := telemetryIdentity(ctx)
		eng.RecordQuestionLog(ctx, t.run.tenantID, userID, sessionID, t.run.view.VersionID(),
			ontology.QuestionLogEntry{Tool: t.Name(), Question: userQuery, OK: false, ErrorCode: code})
	}
	// A typed QueryProblem carries its class, machine code, remedy list and
	// terminal flag so the model can act on the failure instead of guessing:
	// reshape the request per remedy, or stop and explain the boundary when
	// terminal=true. Untyped errors keep the legacy single-string behaviour.
	if qp, ok := ontology.ProblemOf(err); ok {
		payload := map[string]any{
			"error_class": qp.Class,
			"code":        qp.Code,
			"message":     qp.Message,
		}
		if len(qp.Remedy) > 0 {
			payload["remedy"] = qp.Remedy
		}
		if qp.Terminal {
			payload["terminal"] = true
		}
		if qp.Field != "" {
			payload["field"] = qp.Field
		}
		return t.result(payload, "", qp.Message)
	}
	return t.result(nil, "", err.Error())
}

const kgPublishedActionNote = "固定发布版本缺少完整行动执行引用，暂不可执行；请重新发布，不会调用当前工作区行动"

func (t *kgPublishedTool) Execute(ctx context.Context, args json.RawMessage) (*types.ToolResult, error) {
	if !t.run.Available() {
		return t.result(nil, "", "本轮没有可用的固定发布版本，知识图谱能力已禁用；不会读取工作区或重新选择最新版本")
	}
	tenantID, _ := ctx.Value(types.TenantIDContextKey).(uint64)
	userID, _ := ctx.Value(types.UserIDContextKey).(string)
	if tenantID != t.run.tenantID {
		return t.result(nil, "", "当前执行上下文与固定发布版本不匹配")
	}
	t.telemetryDone = false // per-call 状态,见 kgPublishedTool 注释
	eng, view := t.run.engine, t.run.view
	scope, err := eng.PublishedDomainScope(ctx, tenantID, userID, view, t.run.domains)
	if err != nil {
		return t.failWith(ctx, err)
	}
	var payload any
	var note string
	audit := map[string]any{}
	start := time.Now()
	switch t.Name() {
	case ToolKgSearch:
		var input KgSearchInput
		if err := json.Unmarshal(args, &input); err != nil {
			return t.fail(fmt.Errorf("parse args: %w", err))
		}
		if len(input.Query) > 8192 {
			return t.result(nil, "", "查询文本过长,最大允许8192字符")
		}
		mode := strings.ToLower(strings.TrimSpace(input.Mode))
		if mode == "" {
			mode = "keyword"
		}
		if mode != "keyword" && mode != "vector" {
			return t.result(nil, "", fmt.Sprintf("mode 仅支持 keyword|vector,收到 %q", input.Mode))
		}
		topK := input.TopK
		if topK == 0 {
			topK = input.TopKAlt
		}
		var hits []ontology.SearchHit
		var counts map[string]int
		hits, counts, note, err = eng.SearchPublishedViewDetailed(ctx, tenantID, view, input.Query, mode, topK, scope)
		if mode == "vector" && note != "" {
			mode = "keyword"
		}
		payload = map[string]any{"hits": hits, "count": len(hits), "mode": mode, "countsByKind": counts}
		audit["summary"], audit["rows"] = "query="+input.Query, len(hits)
	case ToolKgCatalog:
		var input KgCatalogInput
		if err := json.Unmarshal(args, &input); err != nil {
			return t.fail(fmt.Errorf("parse args: %w", err))
		}
		catalog, err := eng.CatalogPublishedViewDetailed(ctx, tenantID, userID, view, t.run.domains, input.DomainID, input.ObjectID, input.Limit, input.Offset, input.IncludeRelations)
		if err != nil {
			return t.failWith(ctx, err)
		}
		payload = catalog
		audit["summary"] = "catalog"
	case ToolKgQuery:
		var input ontology.CubeBusinessQuery
		// Fail closed on arbitrary Cube JSON, SQL, version overrides and unknown
		// nested fields rather than silently ignoring unsupported instructions.
		decoder := json.NewDecoder(bytes.NewReader(args))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&input); err != nil {
			return t.fail(fmt.Errorf("parse args: %w", err))
		}
		if err := decoder.Decode(new(any)); err != io.EOF {
			return t.fail(fmt.Errorf("parse args: expected one business query object"))
		}
		var result *ontology.QueryResult
		result, err = eng.QueryCubePublishedView(ctx, tenantID, userID, view, input, scope)
		payload = result
		if result != nil {
			audit["summary"], audit["object"], audit["rows"] = "kind="+input.Kind, input.ObjectID, len(result.Rows)
			audit["source"], audit["metadata"] = result.Source, result.Metadata
			// P0-G5 无静默零:聚合未命中时工具文本必须显式说话,0 不能冒充业务事实。
			if result.Metadata != nil && result.Metadata.Aggregation != nil && !result.Metadata.Aggregation.Matched {
				warning := "⚠ 聚合未命中任何业务行（原因:" + result.Metadata.Aggregation.Reason +
					"）。返回的 0 不是业务事实,请检查过滤条件或向用户说明口径,不要直接把 0 当作答案。"
				if payloadMap, ok := payload.(map[string]any); ok {
					payloadMap["aggregationWarning"] = warning
				}
				audit["aggregation"] = result.Metadata.Aggregation
				audit["aggregationWarning"] = warning
			}
		}
	case ToolKgQuerySQL:
		var input KgQuerySQLInput
		if err := json.Unmarshal(args, &input); err != nil {
			return t.fail(fmt.Errorf("parse args: %w", err))
		}
		var result *ontology.QueryResult
		if input.Count {
			result, err = eng.CountPublishedView(ctx, tenantID, userID, view, input.Object, input.Filters, scope)
		} else {
			result, err = eng.QueryPublishedView(ctx, tenantID, userID, view, input.Object, input.Filters, input.Limit, scope)
		}
		payload = result
		if result != nil {
			audit["summary"], audit["object"], audit["rows"] = "对象="+input.Object, input.Object, len(result.Rows)
			audit["sql"], audit["source"] = result.SQL, result.Source
			if input.Count {
				audit["summary"], audit["count"] = "计数 对象="+input.Object, true
			}
		}
	case ToolKgRelationFacts:
		var input KgRelationFactsInput
		if err := json.Unmarshal(args, &input); err != nil {
			return t.fail(fmt.Errorf("parse args: %w", err))
		}
		var result *ontology.QueryResult
		result, err = eng.QueryRelationFacts(ctx, tenantID, userID, view, ontology.RelationFactQuery{
			RelationID: input.RelationID, Filters: input.Filters, Limit: input.Limit,
		}, scope)
		payload = result
		if result != nil {
			audit["summary"], audit["relation"], audit["rows"] = "关系事实="+input.RelationID, input.RelationID, len(result.Rows)
		}
	case ToolKgTracePath:
		var input KgTracePathInput
		if err := json.Unmarshal(args, &input); err != nil {
			return t.fail(fmt.Errorf("parse args: %w", err))
		}
		var paths [][]string
		paths, err = eng.TracePublishedView(ctx, tenantID, view, input.FromObject, input.ToObject, scope)
		payload = map[string]any{"paths": paths, "count": len(paths)}
		audit["summary"], audit["rows"] = input.FromObject+" → "+input.ToObject, len(paths)
	case ToolKgGetSubgraph:
		var input KgGetSubgraphInput
		if err := json.Unmarshal(args, &input); err != nil {
			return t.fail(fmt.Errorf("parse args: %w", err))
		}
		if input.Depth <= 0 {
			input.Depth = 2
		}
		if input.Depth > 5 {
			input.Depth = 5
		}
		var graph *ontology.Subgraph
		graph, err = eng.SubgraphPublishedView(ctx, tenantID, view, input.CenterObject, input.Depth, scope)
		payload = graph
		if graph != nil {
			audit["summary"], audit["nodes"], audit["edges"] = "center="+input.CenterObject, len(graph.Nodes), len(graph.Edges)
		}
	case ToolKgEnhanceRAG:
		var input KgEnhanceRAGInput
		if err := json.Unmarshal(args, &input); err != nil {
			return t.fail(fmt.Errorf("parse args: %w", err))
		}
		if len(input.Question) > 8192 {
			return t.result(nil, "", "问题文本过长,最大允许8192字符")
		}
		var enhancement *ontology.RAGEnhancement
		enhancement, note, err = eng.EnhancePublishedView(ctx, tenantID, view, input.Question, scope)
		payload = enhancement
		if enhancement != nil {
			audit["summary"], audit["objects"] = "question="+input.Question[:min(100, len(input.Question))], len(enhancement.MentionedObjects)
		}
	case ToolKgListActions:
		var actions []ontology.PublishedActionSummary
		actions, err = eng.ActionsPublishedView(ctx, tenantID, view, scope)
		payload = map[string]any{"actions": actions, "count": len(actions)}
		audit["summary"], audit["rows"] = "发布行动定义及可执行性", len(actions)
	case ToolKgRunAction:
		var input KgRunActionInput
		if err := json.Unmarshal(args, &input); err != nil {
			return t.fail(fmt.Errorf("parse args: %w", err))
		}
		if strings.TrimSpace(input.ActionID) == "" {
			return t.result(nil, "", "action_id 不能为空，请先使用 kg_list_actions 选择行动")
		}
		// Resolve only against the fixed view after checking current grants.
		// Old snapshots without execution references remain read-only, even if
		// the workspace now contains a runnable action with the same ID.
		actions, err := eng.ActionsPublishedView(ctx, tenantID, view, scope)
		if err != nil {
			return t.failWith(ctx, err)
		}
		var selected *ontology.PublishedActionSummary
		for i := range actions {
			if actions[i].ID == input.ActionID {
				selected = &actions[i]
				break
			}
		}
		if selected == nil {
			return t.result(map[string]any{"executable": false}, "", "该行动不在本轮固定发布版本及当前授权业务域范围内")
		}
		if !selected.Executable {
			reason := selected.ExecutionBlockReason
			if reason == "" {
				reason = kgPublishedActionNote
			}
			return t.result(map[string]any{"executable": false, "executionBlockReason": reason}, "", reason)
		}
		res, err := eng.RunPublishedAction(ctx, tenantID, userID, view, input.ActionID, input.Params, scope)
		if err != nil {
			return t.failWith(ctx, err)
		}
		if res == nil {
			return t.result(nil, "", "行动提交未返回结果，请核对执行记录；不要自动重试")
		}
		// Submission and attempts are audited by the service with run/contract
		// identity. Do not duplicate them as a kg.query audit.
		problem := ""
		if !res.OK && !res.Pending {
			problem = res.Detail
			if problem == "" {
				problem = "行动执行未成功，请核对执行记录"
			}
		}
		return t.result(res, "", problem)
	}
	if err != nil {
		return t.failWith(ctx, err)
	}
	audit["modelVersionId"], audit["modelVersion"], audit["modelSource"] = view.VersionID(), view.VersionName(), "published"
	audit["duration_ms"], audit["note"] = time.Since(start).Milliseconds(), note
	eng.RecordKGQuery(ctx, tenantID, userID, t.Name(), audit)
	t.recordTelemetry(ctx, eng, tenantID, userID, view.VersionID(), audit, time.Since(start).Milliseconds())
	return t.result(payload, note, "")
}

// recordTelemetry feeds the question-log harvest (进化#2): every governed
// call leaves a raw row of "how users ask / what they hit / why refused".
// Failure-path telemetry is emitted inside failWith(); this is the success path.
func (t *kgPublishedTool) recordTelemetry(ctx context.Context, eng *ontology.Engine, tenantID uint64, userID, versionID string, audit map[string]any, durationMs int64) {
	if eng == nil || t.telemetryDone {
		return
	}
	t.telemetryDone = true
	userID, sessionID, userQuery := telemetryIdentity(ctx)
	entry := ontology.QuestionLogEntry{
		Tool:       t.Name(),
		Question:   userQuery, // 用户原问(模型改写前的提问),回收语料的真源
		OK:         true,
		Rows:       auditInt(audit, "rows"),
		DurationMs: durationMs,
	}
	// 工具入参里的搜索词(kg_search/kg_enhance_rag)作为补充上下文:
	// 它反映模型怎么把原问翻译给本体,与原问对照本身就是回收素材。
	if q, ok := audit["summary"].(string); ok {
		if rest, found := strings.CutPrefix(q, "question="); found {
			entry.SearchTerm = rest
		} else if rest, found := strings.CutPrefix(q, "query="); found {
			entry.SearchTerm = rest
		}
	}
	entry.ObjectID = auditString(audit, "object")
	if entry.ObjectID == "" {
		entry.ObjectID = auditString(audit, "relation")
	}
	eng.RecordQuestionLog(ctx, tenantID, userID, sessionID, versionID, entry)
}

// telemetryIdentity pulls the per-run identity trio for telemetry rows:
// user ID (auth context), session ID and raw user query (ToolExecContext,
// injected by the agent act loop). Absent contexts yield empty strings —
// telemetry is best-effort and never gates execution.
func telemetryIdentity(ctx context.Context) (userID, sessionID, userQuery string) {
	userID, _ = ctx.Value(types.UserIDContextKey).(string)
	if meta, ok := ToolExecFromContext(ctx); ok && meta != nil {
		sessionID = meta.SessionID
		userQuery = meta.UserQuery
	}
	return userID, sessionID, userQuery
}

func auditInt(audit map[string]any, key string) int {
	switch v := audit[key].(type) {
	case int:
		return v
	case int64:
		return int(v)
	}
	return 0
}

func auditString(audit map[string]any, key string) string {
	v, _ := audit[key].(string)
	return v
}

// Legacy workspace implementations are opt-in for their focused tests only.
// Default construction must not provide a back door around the fixed registry.
func kgUnpinned() *types.ToolResult {
	return &types.ToolResult{Success: false, Error: "知识图谱工具未绑定本轮发布版本，拒绝读取或执行当前工作区；请使用固定发布视图注册"}
}

func (t *KgSearchTool) WithWorkspace() *KgSearchTool           { t.workspace = true; return t }
func (t *KgQuerySQLTool) WithWorkspace() *KgQuerySQLTool       { t.workspace = true; return t }
func (t *KgTracePathTool) WithWorkspace() *KgTracePathTool     { t.workspace = true; return t }
func (t *KgGetSubgraphTool) WithWorkspace() *KgGetSubgraphTool { t.workspace = true; return t }
func (t *KgEnhanceRAGTool) WithWorkspace() *KgEnhanceRAGTool   { t.workspace = true; return t }
func (t *KgListActionsTool) WithWorkspace() *KgListActionsTool { t.workspace = true; return t }
func (t *KgRunActionTool) WithWorkspace() *KgRunActionTool     { t.workspace = true; return t }
