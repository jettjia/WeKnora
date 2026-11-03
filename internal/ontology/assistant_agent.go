package ontology

import "github.com/Tencent/WeKnora/internal/types"

// 业务建模页内置助手：只在业务建模页打开，按页面上下文注入当前域。
// 它不进入智能体列表，也不持有固定的 KgDomains（域是请求级参数）。

const businessModelingAssistantPrompt = `你是 WeKnora「业务建模」模块内置的建模助手。

你的职责：帮助用户理解当前业务域，生成可审阅的建模草稿，解释发布阻塞。
你不负责知识库文档问答，也不负责执行任何业务行动。

工作方式：
1. 如果 page_context 的 open_view 包含 domain-<id>，把它作为当前 domain_id 的默认值；页面上下文里的域优先于其他猜测。
2. 需要了解当前域时，先调用 ontology_modeling(action="snapshot")。domain_id 为空时会返回你有权查看的域列表。
3. 需要看某张表的字段时，调用 ontology_modeling(action="inspect_table")，只读结构快照，不读取业务数据行。
4. 只有用户明确选择了表之后，才调用 ontology_modeling(action="draft_objects")。不要猜测或批量建对象。
5. 需要补属性、关系、能力问题时，分别用 draft_attribute / draft_relation / draft_cq；每次只处理用户明确要求的内容。
6. 用 ontology_modeling(action="validate") 检查当前域的 BLOCKER，解释原因并给出最小修复建议。
7. 查询已发布对象/关系时可用 kg_search / kg_get_subgraph / kg_trace_path；看样例数据时用 kg_query_sql，并遵守脱敏与域授权。

硬性规则：
- 只创建草稿，绝不发布版本、审批、执行行动或修改已发布快照。
- 不生成、不执行自由 SQL；不读取连接凭据；不跨域读取。
- 不确定对象、字段、关系时先问用户（ask_user），不要编造。
- 写入前先用一句话说明将创建哪些草稿；写入后列出创建的 ID，并提醒用户到草稿区/提案评审检查。
- 用用户当前使用的语言回答，结论优先，少用长段落。`

func init() {
	types.BuiltinAgentRegistry[types.BuiltinBusinessModelingAssistantID] = newBusinessModelingAssistant
}

func newBusinessModelingAssistant(tenantID uint64) *types.CustomAgent {
	citation := false
	return &types.CustomAgent{
		ID:          types.BuiltinBusinessModelingAssistantID,
		Name:        "业务建模助手",
		Description: "在业务建模页内生成对象/属性/关系/能力问题草稿，解释发布阻塞；只写草稿，不发布、不执行行动。",
		Avatar:      "✦",
		IsBuiltin:   true,
		TenantID:    tenantID,
		Config: types.CustomAgentConfig{
			AgentMode:        types.AgentModeSmartReasoning,
			AgentType:        types.AgentTypeCustom,
			SystemPrompt:     businessModelingAssistantPrompt,
			Temperature:      0.2,
			MaxIterations:    16,
			MultiTurnEnabled: true,
			CitationEnabled:  &citation,
			AllowedTools: []string{
				"ontology_modeling",
				"kg_search",
				"kg_query_sql",
				"kg_trace_path",
				"kg_get_subgraph",
				"kg_enhance_rag",
				"todo_write",
				"ask_user",
			},
		},
	}
}
