package tools

// maxFunctionNameLength is the maximum length for a tool/function name
// imposed by the OpenAI API.
const maxFunctionNameLength = 64

// Tool names constants
const (
	// Capability-scoped MCP discovery and invocation; not tenant-selectable builtins.
	ToolDiscoverMCPTools = "discover_mcp_tools"
	ToolCallMCPTool      = "call_mcp_tool"
	ToolThinking         = "thinking"
	ToolTodoWrite        = "todo_write"
	// ToolAskUser asks the user a question through a card and waits for the
	// answer; the run may suspend until it arrives.
	ToolAskUser = "ask_user"
	// ToolRequestSecureForm shows a secure credential card for the sandbox
	// browser; the agent gets a handle, never the values.
	ToolRequestSecureForm = "request_secure_form"
	// ToolBrowserFillSecret fills the values behind such a handle.
	ToolBrowserFillSecret = "browser_fill_secret"
	// Knowledge retrieval surface. search_knowledge covers semantic, keyword
	// and hybrid retrieval over chunk-indexed knowledge bases; read_document
	// reads a document's metadata and chunks (by page, by chunk handle, or by
	// an in-document text search); list_documents browses one knowledge base.
	ToolSearchKnowledge     = "search_knowledge"
	ToolReadDocument        = "read_document"
	ToolListDocuments       = "list_documents"
	ToolQueryKnowledgeGraph = "query_knowledge_graph"
	ToolSearchConversations = "search_conversations"
	ToolSearchMemory        = "search_memory"
	ToolDatabaseQuery       = "database_query"
	ToolDataAnalysis        = "data_analysis"
	ToolDataSchema          = "data_schema"
	ToolWebSearch           = "web_search"
	ToolWebFetch            = "web_fetch"
	// Unified reading: workspace access follows sandbox file capability;
	// skill resources follow SkillsEnabled and do not require a sandbox.
	// attachment:// is added whenever the session has stored attachments,
	// because a file the user just sent is not something an allowlist should
	// be able to hide from the agent.
	ToolReadFile = "read_file"
	// Sandbox filesystem tools (only available when the sandbox backend
	// supports per-session files — Cube, E2B, Docker). list/read inspect
	// the session workspace; write creates text files so generated
	// scripts do not have to travel through a shell_exec heredoc; edit
	// patches an existing file without regenerating it.
	//
	// Deliberately absent from AvailableToolDefinitions and
	// DefaultAllowedTools, like search_memory and web_search: the sandbox
	// switch already decides whether a run has a workspace at all, and
	// registerSandboxFileTools registers these from that capability rather
	// than from the allowlist. A checkbox would have been a lie — clearing
	// it changed nothing.
	ToolListSandboxFiles = "list_sandbox_files"
	ToolWriteSandboxFile = "write_sandbox_file"
	ToolEditSandboxFile  = "edit_sandbox_file"
	// ToolWriteSkillFile / ToolEditSkillFile write the skill tree under
	// /opt/weknora/tenant/skills rather than /workspace, and exist only for
	// the built-in skill installer. They are scoped to the one skill being
	// installed; see internal/agent/tools/skill_file.go.
	//
	// Deliberately absent from AvailableToolDefinitions: these write the
	// shared snapshot image, so they are granted by install mode alone and
	// must not become selectable on a tenant-editable agent config.
	ToolWriteSkillFile = "write_skill_file"
	ToolEditSkillFile  = "edit_skill_file"
	// ToolShellExec lets the LLM execute ad-hoc shell commands inside the
	// current session's sandbox (dependency installs, environment probing).
	// Registered only when the resolved backend advertises the session shell
	// capability (Cube, E2B, Docker). The command never runs on the WeKnora host.
	//
	// Also absent from AvailableToolDefinitions: registerSandboxShellIfAllowed
	// keys it on SkillsEnabled (or install mode), so the shell follows the
	// skills switch and not a per-agent tool checkbox.
	ToolShellExec = "shell_exec"
	// ToolShellExecAsync submits a shell command as background work (plan 4).
	// Like shell_exec it is registered per run, not in AvailableToolDefinitions.
	ToolShellExecAsync = "shell_exec_async"
	// ToolWorkWait / ToolWorkCancel wait on and stop background work. They are
	// registered per run, only when the run can submit background work, so
	// they are absent from AvailableToolDefinitions like shell_exec.
	ToolWorkWait   = "work_wait"
	ToolWorkCancel = "work_cancel"
	// Wiki-related tools (only available when wiki KBs are in scope)
	ToolWikiReadPage    = "wiki_read_page"
	ToolWikiWritePage   = "wiki_write_page"
	ToolWikiReplaceText = "wiki_replace_text"
	ToolWikiRenamePage  = "wiki_rename_page"
	ToolWikiDeletePage  = "wiki_delete_page"
	ToolWikiSearch      = "wiki_search"
	ToolWikiFlagIssue   = "wiki_flag_issue"
	ToolWikiReadIssue   = "wiki_read_issue"
	ToolWikiUpdateIssue = "wiki_update_issue"
)

// Tool groups the agent editor sections its checkboxes by.
const (
	ToolGroupBase      = "base"
	ToolGroupRAG       = "rag"
	ToolGroupWikiRead  = "wiki_read"
	ToolGroupWikiEdit  = "wiki_edit"
	ToolGroupWikiIssue = "wiki_issue"
	ToolGroupData      = "data"
	ToolGroupSim       = "sim"
)

// AvailableTool describes a tool an agent's allowed_tools list may select.
// The agent editor renders its tool checkboxes from these definitions.
type AvailableTool struct {
	Name        string `json:"name"`
	Label       string `json:"label"`
	Description string `json:"description"`
	Group       string `json:"group"`
	// Danger marks tools that modify content, which the editor highlights.
	Danger bool `json:"danger,omitempty"`
}

// AvailableToolDefinitions returns the tools an agent's allowed_tools list
// may select, in the order the agent editor shows them. Keep this in sync
// with registered tools in this package.
func AvailableToolDefinitions() []AvailableTool {
	return []AvailableTool{
		{Name: ToolThinking, Label: "思考", Description: "动态和反思性的问题解决思考工具", Group: ToolGroupBase},
		{Name: ToolTodoWrite, Label: "制定计划", Description: "创建结构化的研究计划", Group: ToolGroupBase},
		{Name: ToolAskUser, Label: "向用户提问", Description: "需要用户补充信息或做选择时，弹出卡片等待回答", Group: ToolGroupBase},
		{
			Name:        ToolSearchConversations,
			Label:       "回顾历史对话",
			Description: "在用户自己的历史会话中查找之前聊过的内容",
			Group:       ToolGroupBase,
		},
		{Name: ToolSearchKnowledge, Label: "检索知识库", Description: "语义、关键词或混合检索知识库分块", Group: ToolGroupRAG},
		{Name: ToolReadDocument, Label: "阅读文档", Description: "读取文档元数据与分块内容，支持分页和文内查找", Group: ToolGroupRAG},
		{Name: ToolListDocuments, Label: "浏览文档列表", Description: "分页列出知识库中的文档", Group: ToolGroupRAG},
		{Name: ToolQueryKnowledgeGraph, Label: "查询知识图谱", Description: "从知识图谱中查询关系", Group: ToolGroupRAG},
		{Name: ToolDatabaseQuery, Label: "查询数据库", Description: "查询数据库中的信息", Group: ToolGroupRAG},
		{Name: ToolWikiSearch, Label: "搜索Wiki", Description: "在Wiki中搜索页面", Group: ToolGroupWikiRead},
		{Name: ToolWikiReadPage, Label: "读取Wiki页面", Description: "读取指定的Wiki页面内容", Group: ToolGroupWikiRead},
		{
			Name:        ToolWikiFlagIssue,
			Label:       "标记Wiki问题",
			Description: "标记页面中存在的事实错误或合并冲突问题",
			Group:       ToolGroupWikiRead,
		},
		{
			Name:        ToolWikiWritePage,
			Label:       "创建/覆盖Wiki",
			Description: "创建新页面或完全覆盖已有页面",
			Group:       ToolGroupWikiEdit,
			Danger:      true,
		},
		{
			Name:        ToolWikiReplaceText,
			Label:       "局部替换Wiki",
			Description: "替换Wiki页面中的特定文本",
			Group:       ToolGroupWikiEdit,
			Danger:      true,
		},
		{
			Name:        ToolWikiRenamePage,
			Label:       "重命名Wiki",
			Description: "重命名Wiki页面并自动更新关联链接",
			Group:       ToolGroupWikiEdit,
			Danger:      true,
		},
		{
			Name:        ToolWikiDeletePage,
			Label:       "删除Wiki",
			Description: "删除Wiki页面并自动清理关联死链",
			Group:       ToolGroupWikiEdit,
			Danger:      true,
		},
		{Name: ToolWikiReadIssue, Label: "查看Wiki问题", Description: "查看特定的Wiki页面问题详情", Group: ToolGroupWikiIssue},
		{Name: ToolWikiUpdateIssue, Label: "更新Wiki问题状态", Description: "更新特定的Wiki页面问题状态", Group: ToolGroupWikiIssue},
		{Name: ToolDataAnalysis, Label: "数据分析", Description: "理解数据文件并进行数据分析", Group: ToolGroupData},
		{Name: ToolDataSchema, Label: "查看数据元信息", Description: "获取表格文件的元信息", Group: ToolGroupData},
		// 知识图谱·本体建模(独立模块,ONTOLOGY_ENABLE 门控;能力跟随 kg_domains 域绑定注入,非勾选项)
		{Name: ToolKgCatalog, Label: "本体目录", Description: "按发布版本分页列出域、对象及属性/指标/关系目录;不含数据行、SQL或物理绑定", Group: ToolGroupData},
		{Name: ToolKgSearch, Label: "搜索本体", Description: "搜索知识图谱中已发布的业务对象、属性、关系及社区主题摘要(社区摘要适合概括性/跨对象的主题问题)", Group: ToolGroupData},
		{Name: ToolKgListActions, Label: "列出业务行动", Description: "列出业务建模中已发布的业务行动及其参数 Schema 与前置条件", Group: ToolGroupData},
		{Name: ToolKgRunAction, Label: "执行业务行动", Description: "执行已发布且无需审批的业务行动(受治理写路径,执行落决策链)", Group: ToolGroupData},
		{Name: ToolKgQuerySQL, Label: "本体问数", Description: "按已发布本体绑定下推只读查询(兼容物理列输出,白名单,不搬数据)", Group: ToolGroupData},
		{Name: ToolKgQuery, Label: "业务问数", Description: "按固定发布版本与稳定业务 ID 执行受治理的明细或聚合查询;结构化结果不是文档证据", Group: ToolGroupData},
		{Name: ToolKgTracePath, Label: "本体关系路径", Description: "查找两个业务对象之间的最短关系路径", Group: ToolGroupData},
		{Name: ToolKgRelationFacts, Label: "关系事实", Description: "沿单跳数据库外键读取已发布关系的目标实例;不支持多跳/派生/API关系", Group: ToolGroupData},
		{Name: ToolKgGetSubgraph, Label: "本体子图", Description: "以指定对象为中心展开N跳关联子图,获取业务上下文", Group: ToolGroupData},
		{Name: ToolKgEnhanceRAG, Label: "本体增强RAG", Description: "分析问题涉及的本体对象和属性,增强RAG上下文", Group: ToolGroupData},
		// 沙盘推演(sim_*):问答即推演。勾选式工具组;建世界时按智能体绑定的业务域做围栏。
		{Name: ToolSimListWorlds, Label: "沙盘世界列表", Description: "列出可复用的活跃沙盘世界(隔离克隆,源库零写入)", Group: ToolGroupSim},
		{Name: ToolSimCreateWorld, Label: "创建沙盘世界", Description: "为 what-if/冲击/决策类问题克隆隔离沙盘世界;自动保存基线检查点供前后对比", Group: ToolGroupSim},
		{Name: ToolSimGetState, Label: "沙盘世界态势", Description: "读取沙盘世界的态势/风险/待执行事件/最近效果/KPI;可按对象取实体清单", Group: ToolGroupSim},
		{Name: ToolSimInjectHypothesis, Label: "沙盘假设注入", Description: "向沙盘世界注入 what-if 假设(单实体 1..10 个属性变更;脱敏列拒绝)", Danger: true, Group: ToolGroupSim},
		{Name: ToolSimPreviewAction, Label: "沙盘行动预览", Description: "干跑已发布行动对沙盘世界的影响(零写入),含下游传导预估", Group: ToolGroupSim},
		{Name: ToolSimApplyAction, Label: "沙盘应用行动", Description: "在沙盘世界内应用已发布行动(仅克隆体生效,不外呼不落决策链)", Danger: true, Group: ToolGroupSim},
		{Name: ToolSimStepWorld, Label: "推进沙盘世界", Description: "推进沙盘世界 1..12 个 tick:到期事件执行、规则传导、态势/KPI 重算", Group: ToolGroupSim},
		{Name: ToolSimRunScenario, Label: "沙盘一站式推演", Description: "一次工具调用完成建世界→注入假设→推进→对比,显著减少沙盘 what-if 的多轮 LLM 往返", Group: ToolGroupSim},
		{Name: ToolSimCompare, Label: "沙盘前后对比", Description: "对比两个检查点/当前状态的实体差异、态势变化与 KPI 增减", Group: ToolGroupSim},
		{Name: ToolSimReport, Label: "沙盘推演报告", Description: "导出沙盘世界的完整推演报告(Markdown):态势、KPI、行动与规则传导", Group: ToolGroupSim},
	}
}

// SwitchManagedTools returns the tools an allowed_tools entry does not
// register: other agent settings register or withhold them, such as the web search,
// memory, skills, sandbox and MCP settings, or the built-in skill installer.
// registerTools either strips them from the list and re-adds them from their
// switch, or skips them and leaves them to the code that owns them. The agent
// editor uses this list to explain such stored entries instead of offering
// them as checkboxes.
func SwitchManagedTools() []string {
	return []string{
		ToolWebSearch,
		ToolWebFetch,
		ToolSearchMemory,
		ToolShellExec,
		ToolShellExecAsync,
		ToolReadFile,
		ToolListSandboxFiles,
		ToolWriteSandboxFile,
		ToolEditSandboxFile,
		ToolWriteSkillFile,
		ToolEditSkillFile,
		ToolDiscoverMCPTools,
		ToolCallMCPTool,
		ToolRequestSecureForm,
		ToolBrowserFillSecret,
	}
}

// DefaultAllowedTools returns the default allowed tools list.
func DefaultAllowedTools() []string {
	return []string{
		ToolSearchKnowledge,
		ToolReadDocument,
		ToolListDocuments,
		// Looking up what this user asked before is only ever a read of their
		// own history, and it is what lets "上次你给我的那个配置" resolve at all
		// without stuffing every past conversation into the context window.
		ToolSearchConversations,
		// Asking the user only reaches someone on clients that render the
		// card; elsewhere the tool tells the model to ask in its reply.
		ToolAskUser,
		// ToolSearchMemory is deliberately absent here and from
		// AvailableToolDefinitions. Like web_search it is not chosen from this
		// list at all: registerTools injects it whenever the workspace, the
		// user and the agent all allow memory, and strips it whenever they do
		// not. Adding it here would let a stale allowlist decide something the
		// memory switches already decide.
		// Graph, SQL, data analysis and explicit planning are opt-in. Existing
		// agents keep their explicit allowlists; domain presets select extras.
	}
}

// Retired tool identifiers are retained only for decoding existing histories
// and ignoring obsolete allowlist entries. They have no implementation or
// registration path and are never offered in model tool schemas.
const (
	LegacyToolExecuteSkillScript = "execute_skill_script"
	LegacyToolReadSkill          = "read_skill"
	LegacyToolReadSandboxFile    = "read_sandbox_file"
	// The pre-consolidation knowledge retrieval surface. knowledge_search and
	// grep_chunks were folded into search_knowledge (mode=semantic|keyword|
	// hybrid); list_knowledge_chunks, get_document_info and
	// wiki_read_source_doc were folded into read_document.
	LegacyToolKnowledgeSearch     = "knowledge_search"
	LegacyToolGrepChunks          = "grep_chunks"
	LegacyToolListKnowledgeChunks = "list_knowledge_chunks"
	LegacyToolGetDocumentInfo     = "get_document_info"
	LegacyToolWikiReadSourceDoc   = "wiki_read_source_doc"
)

// legacyToolSuccessors maps retired allowlist entries to the tool that now
// provides the capability. Stored agent configurations, presets and API
// callers keep working without a data migration: NormalizeAllowedTools maps
// them at registration time.
var legacyToolSuccessors = map[string]string{
	LegacyToolKnowledgeSearch:     ToolSearchKnowledge,
	LegacyToolGrepChunks:          ToolSearchKnowledge,
	LegacyToolListKnowledgeChunks: ToolReadDocument,
	LegacyToolGetDocumentInfo:     ToolReadDocument,
	LegacyToolWikiReadSourceDoc:   ToolReadDocument,
}

// SuccessorToolName returns the current tool that replaces a retired
// allowlist entry, or name itself when it is not retired.
func SuccessorToolName(name string) string {
	if successor, ok := legacyToolSuccessors[name]; ok {
		return successor
	}
	return name
}

// IsLegacyRetrievalTool reports whether name is a retired knowledge retrieval
// tool that NormalizeAllowedTools rewrites to its successor.
func IsLegacyRetrievalTool(name string) bool {
	_, ok := legacyToolSuccessors[name]
	return ok
}

// NormalizeAllowedTools rewrites retired tool names in an allowlist to their
// successors and drops duplicates while preserving first-seen order.
func NormalizeAllowedTools(allowed []string) []string {
	if len(allowed) == 0 {
		return allowed
	}
	seen := make(map[string]struct{}, len(allowed))
	out := make([]string, 0, len(allowed))
	for _, name := range allowed {
		name = SuccessorToolName(name)
		if name == "" {
			continue
		}
		if _, ok := seen[name]; ok {
			continue
		}
		seen[name] = struct{}{}
		out = append(out, name)
	}
	return out
}

// RetiredToolReplacement tells the model how to replace a removed tool.
// Empty when name was never a WeKnora tool.
func RetiredToolReplacement(name string) string {
	switch name {
	case LegacyToolExecuteSkillScript:
		return "execute_skill_script is no longer available; use shell_exec(skill_name=..., command=...) to run skill scripts"
	case LegacyToolReadSkill:
		return `read_skill is no longer available; use read_file(path="skill://<name>/<file_path or SKILL.md>")`
	case LegacyToolReadSandboxFile:
		return "read_sandbox_file is no longer available; use read_file(path=...)"
	case LegacyToolKnowledgeSearch:
		return "knowledge_search is no longer available; use search_knowledge(query=..., mode=\"semantic\"|\"hybrid\")"
	case LegacyToolGrepChunks:
		return "grep_chunks is no longer available; use search_knowledge(query=..., mode=\"keyword\") for exact " +
			"terms, or read_document(id=doc://N, query=...) to search inside one document"
	case LegacyToolListKnowledgeChunks:
		return "list_knowledge_chunks is no longer available; use " +
			"read_document(id=doc://N or chunk://N, offset=..., limit=...)"
	case LegacyToolGetDocumentInfo:
		return "get_document_info is no longer available; read_document(id=doc://N) " +
			"returns the document metadata " +
			"with its first page"
	case LegacyToolWikiReadSourceDoc:
		return "wiki_read_source_doc is no longer available; use " +
			"read_document(id=doc://N, query=... or offset=...)"
	default:
		return ""
	}
}
