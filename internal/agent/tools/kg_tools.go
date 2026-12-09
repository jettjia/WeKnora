package tools

// 知识图谱·语义问数工具族(§5.5/§8):kg_search / kg_query_sql / kg_trace_path。
// 本文件是知识图谱模块在 agent 工具包内的唯一落点(new file,不改上游定义文件);
// 工具经 internal/ontology.Default() 访问模块,模块未启用时 Execute 返回不可用提示。
// 安全契约:SQL 由平台按已发布物理绑定合成,模型永远不提供自由 SQL。

import (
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

// Tool names (kg 前缀,独立于上游定义常量).
const (
	ToolKgSearch    = "kg_search"
	ToolKgQuery     = "kg_query"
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
	description: `Search the fixed published ontology (business objects, attributes, metrics and relations).
- Use before kg_query / kg_query_sql / kg_trace_path to discover what the ontology can answer.
- For object existence, field-count and "what objects exist" questions, use kg_catalog directly. If this search returns count=0, call kg_catalog before concluding that a concept is absent.
- Keyword mode tokenizes multi-word queries and ranks name matches first, then whole-word aliases/vocabulary terms, then description coverage; it merges semantic recall.
- Object hits include their attributes, metrics and readVia (cube/db/api/kb/duckdb/file/mixed/none), so one search can provide IDs and the governed read channel.
- readVia=cube uses kg_query; db/api/kb/duckdb use kg_query_sql (api/kb/duckdb have no count); file has no governed row read; an empty readVia means the publication predates access metadata, so confirm with kg_query_sql instead of assuming.
- countsByKind reports matched elements before the topk page limit.
- mode="vector" ranks purely by semantic similarity for colloquial phrasing.
- For kg_query use object_id, attribute_id, metric_id, relation element_id and attributes[].id; never guess IDs or Cube members.`,
	schema: utils.GenerateSchema[KgSearchInput](),
}

type KgSearchInput struct {
	Query string `json:"query" jsonschema:"Keyword or natural-language phrase to search the published ontology; multi-word queries are tokenized and ranked by name, alias and description coverage"`
	Mode  string `json:"mode,omitempty" jsonschema:"keyword (default) or vector (pure semantic similarity ranking)"`
	TopK  int    `json:"topk,omitempty" jsonschema:"Max hits (1-50, default 8); top_k is accepted as an alias"`
	// TopKAlt accepts the common SQL-style spelling. When both are present the
	// non-zero topk wins; zero means "not supplied".
	TopKAlt int `json:"top_k,omitempty" jsonschema:"Alias of topk"`
}

type KgSearchTool struct {
	BaseTool
	domainScope []string
	workspace   bool // explicit legacy/test opt-in; production uses KgPublishedTools
}

func NewKgSearchTool() *KgSearchTool { return &KgSearchTool{BaseTool: kgSearchTool} }

// WithDomainScope narrows results to the agent's 知识图谱绑定域 (§8)。
func (t *KgSearchTool) WithDomainScope(domains []string) *KgSearchTool {
	t.domainScope = domains
	return t
}

func (t *KgSearchTool) Execute(ctx context.Context, args json.RawMessage) (*types.ToolResult, error) {
	if !t.workspace {
		return kgUnpinned(), nil
	}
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
	userID, _ := ctx.Value(types.UserIDContextKey).(string)
	// 提问者权限边界:智能体绑定域只是能力范围,先按用户域授权裁剪。
	scope, err := eng.AuthorizedDomainScope(ctx, tenantID, userID, t.domainScope, ontology.GrantViewer)
	if err != nil {
		return &types.ToolResult{Success: false, Error: err.Error()}, nil
	}
	mode := strings.ToLower(strings.TrimSpace(input.Mode))

	// 向量模式:纯语义相似度排序;嵌入模型未注入/索引不可用时回退关键词并附 note,
	// 让模型知道结果口径变了而不是静默换路。
	if mode == "vector" {
		hits, err := eng.SearchPublishedVector(ctx, tenantID, input.Query, input.TopK, scope)
		if err != nil {
			hits, kwErr := eng.SearchPublishedScoped(ctx, tenantID, input.Query, scope)
			if kwErr != nil {
				return &types.ToolResult{Success: false, Error: kwErr.Error()}, nil
			}
			logger.Infof(ctx, "[Tool][KgSearch] vector unavailable, fallback keyword: %v", err)
			raw, _ := json.Marshal(map[string]any{"hits": hits, "count": len(hits), "mode": "keyword",
				"note": "语义检索不可用(" + err.Error() + "),已回退关键词匹配"})
			return &types.ToolResult{Success: true, Output: string(raw), Data: map[string]any{"json": string(raw)}}, nil
		}
		logger.Infof(ctx, "[Tool][KgSearch] mode=vector query=%q hits=%d", input.Query, len(hits))
		raw, _ := json.Marshal(map[string]any{"hits": hits, "count": len(hits), "mode": "vector"})
		return &types.ToolResult{Success: true, Output: string(raw), Data: map[string]any{"json": string(raw)}}, nil
	}
	if mode != "" && mode != "keyword" {
		return &types.ToolResult{Success: false, Error: fmt.Sprintf("mode 仅支持 keyword|vector,收到 %q", input.Mode)}, nil
	}
	hits, err := eng.SearchPublishedScoped(ctx, tenantID, input.Query, scope)
	if err != nil {
		return &types.ToolResult{Success: false, Error: err.Error()}, nil
	}
	logger.Infof(ctx, "[Tool][KgSearch] query=%q hits=%d", input.Query, len(hits))
	raw, _ := json.Marshal(map[string]any{"hits": hits, "count": len(hits), "mode": "keyword"})
	return &types.ToolResult{Success: true, Output: string(raw), Data: map[string]any{"json": string(raw)}}, nil
}

// ---- kg_query ----

var kgQueryTool = BaseTool{
	name: ToolKgQuery,
	description: `Query structured business data through this run's fixed published ontology and current domain/read-policy scope.
- First use kg_search to discover publication-stable object, attribute, metric and relation IDs. Only objects with readVia=cube are queryable here, and only published Cube mappings and explicitly permitted members are queryable; discovery is not a grant. Objects with readVia=db/api/kb/duckdb use kg_query_sql; readVia=file has no governed row read.
- kind="detail" selects attributeIds; the server adds the object's published primary key to the output automatically, so omit it unless you want it in a specific column order. kind="aggregate" selects metricIds with optional groupByIds/timeDimension.
- Any question that groups, filters, or ranks by a column from another object must carry relationIds. Before calling, get the relation IDs with kg_catalog(domainId=…, includeRelations=true); omitting relationIds will return relation_path_required and will not be retried as a whole different query.
- Inputs are business IDs and typed filters/order, never SQL, physical names, Cube members or arbitrary Cube JSON. No workspace/latest fallback.
- Results are structured data, NOT document evidence. Respect returned publication provenance and metadata coverage/truncated/observedAt; a page is not a full-source count.
- Every result carries fields[] with id, name, object, kind, type, note (unit/semantics), enumValues, aggregation/window and granularity for each column. Use fields to label rows and report units; never quote a UUID as a column name. enumValues are the vocabulary labels, not a mapping from raw codes, so do not invent which label belongs to "0" or "1" unless the note states it.
- Prefer metrics and kind="aggregate" over paging rows and computing outside: an aggregate stays inside domain grants, row policy and masking, and it is one call instead of many.
- For a single filtered count, use the published count metric with the exact requested filters and quote the returned metric value unchanged. Once that query succeeds, answer directly; do not issue an unrequested grouping query. Repeated or grouped queries over the same population are corroboration, not additional records: never add their counts together. For example, a filtered count of 30 and a matching grouped count of 30 mean 30, not 60. If results disagree, disclose the discrepancy instead of inventing a reconciled number.
- When the user provides a machine-readable output pattern, emit that line exactly with raw substituted values. A field named by its unit (for example /小时/) receives only the number (48, not 48小时); explain units outside the pattern and do not change labels, separators, or field order within it.
- Do not write query results into the sandbox as a dataset and re-analyze them with a script. That moves governed rows outside the channel that enforces masking and audit, and the copied values do not follow later mask tightening. If the model you need (for example a priority ranking) cannot be expressed here, say which metric or mapping is missing instead of exporting the rows.
- Masked fields are NOT unreadable here. A field with mask:"mask" still returns masked values through this tool (for example 智****器). "Do not bypass the governed channel" never means "do not use kg_query or kg_query_sql": those two ARE the governed channel. Refusing to call them and reporting the field as unavailable is a wrong answer, not caution. Call them and return what they give you.
- When you refuse a request that has a correct governed form, immediately give that form and run it if the user's intent is clear; do not stop at "shall I do it another way?". Naming the right call (for example kind="aggregate" with the published metric and groupBy) is more useful than a question, and the user can still redirect you.
- Failures are structured, not opaque. A rejected call carries error_class, code, message and usually remedy[] (plus field when the member is visible to you): act on the remedy — masked_field_not_sortable means sort by an unmasked column, not_in_read_policy means pick usable=true members from kg_catalog, relation_path_required means put the published relation IDs into relationIds. When the payload has "terminal":true, do NOT retry with other spellings or other tools to obtain the same rows — tell the user the boundary (which object/policy is out of reach) instead of trial-and-error. An empty result alongside metadata.rowScope means the row-level policy may have filtered the rows, not that the data does not exist: report the visibleScope instead of re-asking with different words.
- For policy, definitions or context, separately use search_knowledge and read_document within their current knowledge-base scope when available. Cite only real document/chunk handles returned by those tools. No automatic evidence links are created; never invent citations or claim a structured row is document evidence.`,
	schema: json.RawMessage(`{
  "type":"object","additionalProperties":false,"required":["kind","objectId"],
  "properties":{
    "kind":{"type":"string","enum":["detail","aggregate"],"description":"detail requires attributeIds; aggregate requires metricIds and forbids attributeIds"},
    "objectId":{"type":"string","minLength":1,"description":"Stable published object_id from kg_search"},
    "attributeIds":{"type":"array","maxItems":32,"uniqueItems":true,"items":{"type":"string","minLength":1},"description":"Detail selection. The object's primary key is appended automatically; select it yourself only to control column order"},
    "metricIds":{"type":"array","maxItems":32,"uniqueItems":true,"items":{"type":"string","minLength":1},"description":"Aggregate selection of published metric_id values"},
    "groupByIds":{"type":"array","maxItems":32,"uniqueItems":true,"items":{"type":"string","minLength":1}},
    "relationIds":{"type":"array","maxItems":32,"uniqueItems":true,"items":{"type":"string","minLength":1},"description":"Published relation element_id values for an explicit join path"},
    "filters":{"type":"array","maxItems":32,"items":{"type":"object","additionalProperties":false,"required":["attributeId","operator"],"properties":{
      "attributeId":{"type":"string","minLength":1},
      "operator":{"type":"string","enum":["equals","in","notEquals","contains","gt","gte","lt","lte","set","notSet","inDateRange"],"description":"in is any-of and equivalent to equals with multiple values"},
      "values":{"type":"array","maxItems":100,"items":{"type":"string","maxLength":1024},"description":"set/notSet take no values; comparisons take one; inDateRange takes two dates"}
    }}},
    "order":{"type":"array","maxItems":32,"items":{"type":"object","additionalProperties":false,"required":["memberId","direction"],"properties":{
      "memberId":{"type":"string","minLength":1,"description":"Selected attribute or metric stable ID"},
      "direction":{"type":"string","enum":["asc","desc"]}
    }}},
    "timeDimension":{"type":"object","additionalProperties":false,"required":["attributeId"],"properties":{
      "attributeId":{"type":"string","minLength":1},
      "dateRange":{"type":"array","minItems":2,"maxItems":2,"items":{"type":"string"},"description":"Inclusive date/RFC3339 start and end"},
      "granularity":{"type":"string","enum":["second","minute","hour","day","week","month","quarter","year"],"description":"Required for aggregate timeDimension; omit for detail"}
    }},
    "limit":{"type":"integer","minimum":1,"maximum":100,"default":100},
    "offset":{"type":"integer","minimum":0,"maximum":10000,"default":0}
  }
}`),
}

// ---- kg_query_sql ----

var kgQuerySQLTool = BaseTool{
	name: ToolKgQuerySQL,
	description: `Run a read-only, platform-synthesized SELECT against a published ontology object's bound source table.
- The object must be published AND have bound physical fields (see kg_search).
- Whitelist: only the object's bound columns can be selected or filtered; LIMIT is capped at 50.
- Data is pushed down to the source database in real time (read-only); no data is copied into the platform.
- Filters keys accept the bound column name or the attribute name.
- Set count=true to get the exact row count ("row_count") for the object and its filters instead of a 50-row page. This is the only way to answer "how many are there": never infer a total from a capped page. A Cube-mapped object counts through its published count metric; an object without one reports why it cannot count instead of guessing.
- For a single filtered count, quote the returned row_count unchanged and answer directly. Repeated or grouped queries over the same population are corroboration, not additional records: never add their counts together. For example, two results of 30 mean 30, not 60. If results disagree, disclose the discrepancy instead of inventing a reconciled number.
- When the user provides a machine-readable output pattern, emit that line exactly with raw substituted values. A field named by its unit (for example /小时/) receives only the number (48, not 48小时); explain units outside the pattern and do not change labels, separators, or field order within it.
- NO ordering: rows come back in the source's natural/primary-key order, and there is no sort parameter. If the request needs "top N by X", "highest/lowest", or any ordering, use kg_query with order instead of this tool.
- Do not save these rows to a sandbox file and post-process them with a script. A copied page leaves the channel that enforces masking and audit, and it is still only 50 rows, so any conclusion drawn from it is unsound anyway. When the ranking or aggregation you need cannot be expressed here, report the missing metric/mapping or the connection limitation.
- Masked columns are readable here and return masked values (for example 智****器). The ban on scripts, exports and sandbox copying does not apply to this tool — this tool IS the governed channel.
- Channel follows readVia: db and duckdb support rows and count=true (DuckDB count supports equality filters but no aggregation or range filters); api and kb support governed rows but not count/aggregate (kb reads document metadata only — use knowledge_search/read_document for content); file has no governed row read and the tool says so. Report that limitation; do not look for another way to obtain the same rows.
- Legacy compatibility output uses physical column labels. A published Cube mapping runs through governed Cube execution with no raw SQL output; use kg_query for stable-ID detail/aggregate queries.`,
	schema: utils.GenerateSchema[KgQuerySQLInput](),
}

type KgQuerySQLInput struct {
	Object  string            `json:"object" jsonschema:"Published object (concept) name, e.g. 订单"`
	Filters map[string]string `json:"filters,omitempty" jsonschema:"Optional equality filters over bound columns"`
	Limit   int               `json:"limit,omitempty" jsonschema:"Row cap 1-50, default 50"`
	Count   bool              `json:"count,omitempty" jsonschema:"Return the exact row count instead of a row page; use for every 'how many' question"`
}

type KgQuerySQLTool struct {
	BaseTool
	domainScope []string
	workspace   bool // explicit legacy/test opt-in; production uses KgPublishedTools
}

func NewKgQuerySQLTool() *KgQuerySQLTool { return &KgQuerySQLTool{BaseTool: kgQuerySQLTool} }

// WithDomainScope limits object resolution to the agent's 绑定域 (§8)。
func (t *KgQuerySQLTool) WithDomainScope(domains []string) *KgQuerySQLTool {
	t.domainScope = domains
	return t
}

func (t *KgQuerySQLTool) Execute(ctx context.Context, args json.RawMessage) (*types.ToolResult, error) {
	if !t.workspace {
		return kgUnpinned(), nil
	}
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
	scope, err := eng.AuthorizedDomainScope(ctx, tenantID, userID, t.domainScope, ontology.GrantViewer)
	if err != nil {
		return &types.ToolResult{Success: false, Error: err.Error()}, nil
	}
	start := time.Now()
	var result *ontology.QueryResult
	if input.Count {
		result, err = eng.CountObjectQueryScoped(ctx, tenantID, userID, input.Object, input.Filters, scope)
	} else {
		result, err = eng.ExecuteObjectQueryScoped(ctx, tenantID, userID, input.Object, input.Filters, input.Limit, scope)
	}
	if err != nil {
		return &types.ToolResult{Success: false, Error: err.Error()}, nil
	}
	// 问数审计(近 7 日问数 + 决策链回放取材,§5.1/§5.6)
	detail := map[string]any{
		"summary":     "对象=" + input.Object,
		"rows":        len(result.Rows),
		"sql":         result.SQL,
		"object":      input.Object,
		"source":      result.Source,
		"duration_ms": time.Since(start).Milliseconds(),
	}
	if input.Count {
		detail["summary"] = "计数 对象=" + input.Object
		detail["count"] = true
	}
	eng.RecordKGQuery(ctx, tenantID, userID, "kg_query_sql", detail)
	raw, _ := json.Marshal(result)
	return &types.ToolResult{Success: true, Output: string(raw), Data: map[string]any{"json": string(raw)}}, nil
}

// ---- kg_trace_path ----

var kgTracePathTool = BaseTool{
	name: ToolKgTracePath,
	description: `Find the shortest relation path between two published ontology objects (BFS over published relations).
- Returns ordered steps: object → (relation) → object …
- Relations are followed in both directions: from_object and to_object are interchangeable. A relation stored as 订单客户: 订单 → 客户 also answers the query asked the other way round.
- Paths never cross unpublished elements. count=0 means no published relation connects them; say so instead of joining the objects by hand.
- This tool returns model navigation only, not instance facts. For a single-hop fk relation use kg_relation_facts; derived/api relations and multi-hop facts are not executable.`,
	schema: utils.GenerateSchema[KgTracePathInput](),
}

type KgTracePathInput struct {
	FromObject string `json:"from_object" jsonschema:"Start object name"`
	ToObject   string `json:"to_object" jsonschema:"Target object name"`
}

type KgTracePathTool struct {
	BaseTool
	domainScope []string
	workspace   bool // explicit legacy/test opt-in; production uses KgPublishedTools
}

func NewKgTracePathTool() *KgTracePathTool { return &KgTracePathTool{BaseTool: kgTracePathTool} }

// WithDomainScope narrows the BFS to the agent's 绑定域 (§8)。
func (t *KgTracePathTool) WithDomainScope(domains []string) *KgTracePathTool {
	t.domainScope = domains
	return t
}

func (t *KgTracePathTool) Execute(ctx context.Context, args json.RawMessage) (*types.ToolResult, error) {
	if !t.workspace {
		return kgUnpinned(), nil
	}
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
	scope, err := eng.AuthorizedDomainScope(ctx, tenantID, userID, t.domainScope, ontology.GrantViewer)
	if err != nil {
		return &types.ToolResult{Success: false, Error: err.Error()}, nil
	}
	paths, err := eng.TracePathScoped(ctx, tenantID, input.FromObject, input.ToObject, scope)
	eng.RecordKGQuery(ctx, tenantID, userID, "kg_trace_path", map[string]any{
		"summary": input.FromObject + " → " + input.ToObject, "rows": len(paths),
	})
	if err != nil {
		return &types.ToolResult{Success: false, Error: err.Error()}, nil
	}
	raw, _ := json.Marshal(map[string]any{"paths": paths, "count": len(paths)})
	return &types.ToolResult{Success: true, Output: string(raw), Data: map[string]any{"json": string(raw)}}, nil
}

// ---- kg_get_subgraph ----

var kgGetSubgraphTool = BaseTool{
	name: ToolKgGetSubgraph,
	description: `Get a subgraph centered on a specific published object, expanding N hops of related objects, attributes and relations.
- Use to understand the business context around an object.
- Returns nodes (objects with attributes) and edges (relations).
- Max depth: 5 hops, default: 2 hops.`,
	schema: utils.GenerateSchema[KgGetSubgraphInput](),
}

type KgGetSubgraphInput struct {
	CenterObject string `json:"center_object" jsonschema:"Center object name to expand from"`
	Depth        int    `json:"depth,omitempty" jsonschema:"Number of hops to expand (1-5, default 2)"`
}

type KgGetSubgraphTool struct {
	BaseTool
	domainScope []string
	workspace   bool // explicit legacy/test opt-in; production uses KgPublishedTools
}

func NewKgGetSubgraphTool() *KgGetSubgraphTool {
	return &KgGetSubgraphTool{BaseTool: kgGetSubgraphTool}
}

func (t *KgGetSubgraphTool) WithDomainScope(domains []string) *KgGetSubgraphTool {
	t.domainScope = domains
	return t
}

func (t *KgGetSubgraphTool) Execute(ctx context.Context, args json.RawMessage) (*types.ToolResult, error) {
	if !t.workspace {
		return kgUnpinned(), nil
	}
	eng := ontology.Default()
	if eng == nil {
		return kgUnavailable(), nil
	}
	var input KgGetSubgraphInput
	if err := json.Unmarshal(args, &input); err != nil {
		return &types.ToolResult{Success: false, Error: fmt.Sprintf("parse args: %v", err)}, nil
	}
	if input.Depth <= 0 {
		input.Depth = 2
	}
	if input.Depth > 5 {
		input.Depth = 5
	}
	tenantID, _ := ctx.Value(types.TenantIDContextKey).(uint64)
	userID, _ := ctx.Value(types.UserIDContextKey).(string)
	scope, err := eng.AuthorizedDomainScope(ctx, tenantID, userID, t.domainScope, ontology.GrantViewer)
	if err != nil {
		return &types.ToolResult{Success: false, Error: err.Error()}, nil
	}
	subgraph, err := eng.GetSubgraphScoped(ctx, tenantID, input.CenterObject, input.Depth, scope)
	if err != nil {
		return &types.ToolResult{Success: false, Error: err.Error()}, nil
	}
	eng.RecordKGQuery(ctx, tenantID, userID, "kg_get_subgraph", map[string]any{
		"summary": "center=" + input.CenterObject, "nodes": len(subgraph.Nodes), "edges": len(subgraph.Edges),
	})
	raw, _ := json.Marshal(subgraph)
	return &types.ToolResult{Success: true, Output: string(raw), Data: map[string]any{"json": string(raw)}}, nil
}

// ---- kg_enhance_rag ----

var kgEnhanceRAGTool = BaseTool{
	name: ToolKgEnhanceRAG,
	description: `Enhance RAG context by analyzing which ontology objects and attributes are relevant to the user's question.
- Use before querying knowledge base to understand what the ontology can answer.
- Returns mentioned objects, attributes, and query suggestions.
- Helps LLM understand the business context.`,
	schema: utils.GenerateSchema[KgEnhanceRAGInput](),
}

type KgEnhanceRAGInput struct {
	Question string `json:"question" jsonschema:"User's question to analyze"`
}

type KgEnhanceRAGTool struct {
	BaseTool
	domainScope []string
	workspace   bool // explicit legacy/test opt-in; production uses KgPublishedTools
}

func NewKgEnhanceRAGTool() *KgEnhanceRAGTool { return &KgEnhanceRAGTool{BaseTool: kgEnhanceRAGTool} }

func (t *KgEnhanceRAGTool) WithDomainScope(domains []string) *KgEnhanceRAGTool {
	t.domainScope = domains
	return t
}

func (t *KgEnhanceRAGTool) Execute(ctx context.Context, args json.RawMessage) (*types.ToolResult, error) {
	if !t.workspace {
		return kgUnpinned(), nil
	}
	eng := ontology.Default()
	if eng == nil {
		return kgUnavailable(), nil
	}
	var input KgEnhanceRAGInput
	if err := json.Unmarshal(args, &input); err != nil {
		return &types.ToolResult{Success: false, Error: fmt.Sprintf("parse args: %v", err)}, nil
	}
	if len(input.Question) > 8192 {
		return &types.ToolResult{Success: false, Error: "问题文本过长,最大允许8192字符"}, nil
	}
	tenantID, _ := ctx.Value(types.TenantIDContextKey).(uint64)
	userID, _ := ctx.Value(types.UserIDContextKey).(string)
	scope, err := eng.AuthorizedDomainScope(ctx, tenantID, userID, t.domainScope, ontology.GrantViewer)
	if err != nil {
		return &types.ToolResult{Success: false, Error: err.Error()}, nil
	}
	enhancement, err := eng.EnhanceRAGScoped(ctx, tenantID, input.Question, scope)
	if err != nil {
		return &types.ToolResult{Success: false, Error: err.Error()}, nil
	}
	eng.RecordKGQuery(ctx, tenantID, userID, "kg_enhance_rag", map[string]any{
		"summary": "question=" + input.Question[:min(100, len(input.Question))], "objects": len(enhancement.MentionedObjects),
	})
	raw, _ := json.Marshal(enhancement)
	return &types.ToolResult{Success: true, Output: string(raw), Data: map[string]any{"json": string(raw)}}, nil
}

const (
	ToolKgGetSubgraph = "kg_get_subgraph"
	ToolKgEnhanceRAG  = "kg_enhance_rag"
)

// KgDomainToolNames returns every ontology tool that follows the agent's
// business-domain binding. The set is a group switch, not a list of checkboxes:
// the runtime strips these names from allowed_tools and injects them only when
// at least one domain is bound. Keeping the definition here makes the runtime,
// the catalog and the editor agree on one list.
func KgDomainToolNames() []string {
	return []string{
		ToolKgCatalog,
		ToolKgSearch,
		ToolKgQuerySQL,
		ToolKgTracePath,
		ToolKgRelationFacts,
		ToolKgGetSubgraph,
		ToolKgEnhanceRAG,
		ToolKgListActions,
		ToolKgRunAction,
		ToolKgQuery,
	}
}

// KgDomainReadToolNames is the metadata-only subset: catalog, search, path and
// subgraph. It exists for agents whose job is to inspect the published model
// but not to read business rows or submit actions; the runtime still strips the
// full group first, so an allowlist can never reintroduce a write tool.
func KgDomainReadToolNames() []string {
	return []string{
		ToolKgCatalog,
		ToolKgSearch,
		ToolKgTracePath,
		ToolKgGetSubgraph,
		ToolKgEnhanceRAG,
	}
}

// KgDomainToolHint explains a missing ontology tool to the model. Without it,
// "tool not found: kg_query_sql" was paraphrased as a database outage, sending
// operators to inspect infrastructure that was never involved.
func KgDomainToolHint(name string) string {
	for _, candidate := range KgDomainToolNames() {
		if candidate == name {
			return "该工具仅在关联业务域已绑定且本轮已固定可用发布版本时启用；缺少绑定、无可用发布版本、业务建模未启用或旧运行无版本标识恢复时都会禁用。" +
				"请以本轮能力说明为准；可检查智能体的「关联业务域」和发布版本并发起新一轮。不得读取工作区或重选 latest，也不要将能力禁用误报为数据库连接失败"
		}
	}
	return ""
}
