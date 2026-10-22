package tools

// 知识图谱·语义问数工具族(§5.5/§8):kg_search / kg_query_sql / kg_trace_path。
// 本文件是知识图谱模块在 agent 工具包内的唯一落点(new file,不改上游定义文件);
// 工具经 internal/ontology.Default() 访问模块,模块未启用时 Execute 返回不可用提示。
// 安全契约:SQL 由平台按已发布物理绑定合成,模型永远不提供自由 SQL。

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/ontology"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/utils"
)

// Tool names (kg 前缀,独立于上游定义常量).
const (
	ToolKgSearch    = "kg_search"
	ToolKgQuerySQL  = "kg_query_sql"
	ToolKgTracePath = "kg_trace_path"
)

func kgUnavailable() *types.ToolResult {
	return &types.ToolResult{
		Success: false,
		Error:   "知识图谱模块未启用(ONTOLOGY_ENABLE=false 或引擎/服务未注册),本工具不可用",
	}
}

// ---- kg_search ----

var kgSearchTool = BaseTool{
	name: ToolKgSearch,
	description: `Search the knowledge-graph ontology (published business objects, attributes and relations).
- Use before kg_query_sql / kg_trace_path to discover what the ontology can answer.
- Returns matching objects (with their domain), bound attributes and relations.`,
	schema: utils.GenerateSchema[KgSearchInput](),
}

type KgSearchInput struct {
	Query string `json:"query" jsonschema:"Keyword to search in object/attribute/relation names"`
}

type KgSearchTool struct {
	BaseTool
	domainScope []string
}

func NewKgSearchTool() *KgSearchTool { return &KgSearchTool{BaseTool: kgSearchTool} }

// WithDomainScope narrows results to the agent's 知识图谱绑定域 (§8)。
func (t *KgSearchTool) WithDomainScope(domains []string) *KgSearchTool {
	t.domainScope = domains
	return t
}

func (t *KgSearchTool) Execute(ctx context.Context, args json.RawMessage) (*types.ToolResult, error) {
	eng := ontology.Default()
	if eng == nil {
		return kgUnavailable(), nil
	}
	var input KgSearchInput
	if err := json.Unmarshal(args, &input); err != nil {
		return &types.ToolResult{Success: false, Error: fmt.Sprintf("parse args: %v", err)}, nil
	}
	if len(input.Query) > 8192 {
		return &types.ToolResult{Success: false, Error: "查询文本过长,最大允许8192字符"}, nil
	}
	tenantID, _ := ctx.Value(types.TenantIDContextKey).(uint64)
	hits, err := eng.SearchPublishedScoped(ctx, tenantID, input.Query, t.domainScope)
	if err != nil {
		return &types.ToolResult{Success: false, Error: err.Error()}, nil
	}
	logger.Infof(ctx, "[Tool][KgSearch] query=%q hits=%d", input.Query, len(hits))
	raw, _ := json.Marshal(map[string]any{"hits": hits, "count": len(hits)})
	return &types.ToolResult{Success: true, Output: string(raw), Data: map[string]any{"json": string(raw)}}, nil
}

// ---- kg_query_sql ----

var kgQuerySQLTool = BaseTool{
	name: ToolKgQuerySQL,
	description: `Run a read-only, platform-synthesized SELECT against a published ontology object's bound source table.
- The object must be published AND have bound physical fields (see kg_search).
- Whitelist: only the object's bound columns can be selected or filtered; LIMIT is capped at 50.
- Data is pushed down to the source database in real time (read-only); no data is copied into the platform.
- Filters keys accept the bound column name or the attribute name.`,
	schema: utils.GenerateSchema[KgQuerySQLInput](),
}

type KgQuerySQLInput struct {
	Object  string            `json:"object" jsonschema:"Published object (concept) name, e.g. 订单"`
	Filters map[string]string `json:"filters,omitempty" jsonschema:"Optional equality filters over bound columns"`
	Limit   int               `json:"limit,omitempty" jsonschema:"Row cap 1-50, default 50"`
}

type KgQuerySQLTool struct {
	BaseTool
	domainScope []string
}

func NewKgQuerySQLTool() *KgQuerySQLTool { return &KgQuerySQLTool{BaseTool: kgQuerySQLTool} }

// WithDomainScope limits object resolution to the agent's 绑定域 (§8)。
func (t *KgQuerySQLTool) WithDomainScope(domains []string) *KgQuerySQLTool {
	t.domainScope = domains
	return t
}

func (t *KgQuerySQLTool) Execute(ctx context.Context, args json.RawMessage) (*types.ToolResult, error) {
	eng := ontology.Default()
	if eng == nil {
		return kgUnavailable(), nil
	}
	var input KgQuerySQLInput
	if err := json.Unmarshal(args, &input); err != nil {
		return &types.ToolResult{Success: false, Error: fmt.Sprintf("parse args: %v", err)}, nil
	}
	tenantID, _ := ctx.Value(types.TenantIDContextKey).(uint64)
	userID, _ := ctx.Value(types.UserIDContextKey).(string)
	start := time.Now()
	result, err := eng.ExecuteObjectQueryScoped(ctx, tenantID, input.Object, input.Filters, input.Limit, t.domainScope)
	if err != nil {
		return &types.ToolResult{Success: false, Error: err.Error()}, nil
	}
	// 问数审计(近 7 日问数 + 决策链回放取材,§5.1/§5.6)
	eng.RecordKGQuery(ctx, tenantID, userID, "kg_query_sql", map[string]any{
		"summary":     "对象=" + input.Object,
		"rows":        len(result.Rows),
		"sql":         result.SQL,
		"object":      input.Object,
		"source":      result.Source,
		"duration_ms": time.Since(start).Milliseconds(),
	})
	raw, _ := json.Marshal(result)
	return &types.ToolResult{Success: true, Output: string(raw), Data: map[string]any{"json": string(raw)}}, nil
}

// ---- kg_trace_path ----

var kgTracePathTool = BaseTool{
	name: ToolKgTracePath,
	description: `Find the shortest relation path between two published ontology objects (BFS over published relations).
- Returns ordered steps: object → (relation) → object …
- Paths never cross unpublished elements.`,
	schema: utils.GenerateSchema[KgTracePathInput](),
}

type KgTracePathInput struct {
	FromObject string `json:"from_object" jsonschema:"Start object name"`
	ToObject   string `json:"to_object" jsonschema:"Target object name"`
}

type KgTracePathTool struct {
	BaseTool
	domainScope []string
}

func NewKgTracePathTool() *KgTracePathTool { return &KgTracePathTool{BaseTool: kgTracePathTool} }

// WithDomainScope narrows the BFS to the agent's 绑定域 (§8)。
func (t *KgTracePathTool) WithDomainScope(domains []string) *KgTracePathTool {
	t.domainScope = domains
	return t
}

func (t *KgTracePathTool) Execute(ctx context.Context, args json.RawMessage) (*types.ToolResult, error) {
	eng := ontology.Default()
	if eng == nil {
		return kgUnavailable(), nil
	}
	var input KgTracePathInput
	if err := json.Unmarshal(args, &input); err != nil {
		return &types.ToolResult{Success: false, Error: fmt.Sprintf("parse args: %v", err)}, nil
	}
	tenantID, _ := ctx.Value(types.TenantIDContextKey).(uint64)
	userID, _ := ctx.Value(types.UserIDContextKey).(string)
	paths, err := eng.TracePathScoped(ctx, tenantID, input.FromObject, input.ToObject, t.domainScope)
	eng.RecordKGQuery(ctx, tenantID, userID, "kg_trace_path", map[string]any{
		"summary": input.FromObject + " → " + input.ToObject, "rows": len(paths),
	})
	if err != nil {
		return &types.ToolResult{Success: false, Error: err.Error()}, nil
	}
	raw, _ := json.Marshal(map[string]any{"paths": paths, "count": len(paths)})
	return &types.ToolResult{Success: true, Output: string(raw), Data: map[string]any{"json": string(raw)}}, nil
}
