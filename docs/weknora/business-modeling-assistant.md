# 业务建模助手（内置 Copilot）

面向 `业务建模` 页的建模助手：读取当前域/连接结构，生成对象、属性、关系、能力问题草稿，解释发布阻塞。
只写草稿，不发布、不审批、不执行行动。

## 入口

- 业务建模页右侧悬浮 `✦ 业务建模助手`：打开右侧抽屉。
- 对象工作台 `✦ AI 建议`：带当前对象上下文打开。
- 抽屉快捷指令：检查发布阻塞 / 从表建对象 / 解释建模缺口。
- 页面上下文：`page=ontology`，`section=domain|domain_list`，
  `view` 带 `domain-<id>` 与当前页签/对象名。

## 后端

新增文件（不修改上游核心逻辑）：

- `internal/ontology/assistant.go`：上下文快照、结构快照、草稿创建、校验。
- `internal/ontology/assistant_agent.go`：隐藏的内置智能体
  `builtin-business-modeling-assistant`（不进入智能体列表，模型走工作区回退）。
- `internal/agent/tools/ontology_modeling.go`：唯一工具 `ontology_modeling`，
  action = `snapshot | inspect_table | auto_draft_preview | auto_draft_apply |
  draft_objects | draft_attribute | draft_relation | draft_cq | validate`。

## 自动草稿（2026-11-06）

`auto_draft_preview` / `auto_draft_apply` 把“从连接选对象”升级为确定性、可复核的两步流程：

- 预览：读取连接结构快照（表/列/完整类型/注释/声明外键），生成对象、属性、关系草稿计划；
  零写入，返回 `counts`、`issues`、`planHash`。助手必须先把数量和阻塞展示给用户。
- 应用：只有用户明确确认后才调用，必须携带最新 `planHash`；结构或域内草稿变化后返回
  409，要求重新预览。应用在一个事务内写草稿与变更日志（`origin=extract`），不发布。
- 外键列仍保留为属性，关系是增量语义；Cube join 和实例图都依赖属性绑定。
- 只使用声明外键，不按 `*_id` 猜测；目标表未选中时保留外键列并给出 warning。
- PII 只标记 `sensitive` 并提示，不自动设置脱敏；同名对象/属性冲突进入 issues。
- 前端 `DomainWorkbench.vue` 的“从连接选对象”同步改为“预览 → 应用”两步；
  预览后改变表选择会自动退回选表步。
- 旧 `draft_objects` 保留为直接建对象/属性的兼容路径，不生成关系。

上游仅有少量增量接入点：

- `internal/application/service/agent_service.go`：注册 `ontology_modeling` 工具。
- `internal/types/custom_agent.go`：新增内置 ID，允许无 `model_id` 的工作区回退。
- `internal/types/qa_request.go`：新增 `PageOntology` 页面标识。
- `internal/types/agent.go`：新增运行时开关 `PageContextAssistant`（只给本助手看页面上下文，
  不授予 operation catalog）。
- `internal/application/service/session_agent_qa.go`：为本助手打开上述开关。

## 前端

新增目录 `frontend/src/ontology/assistant/`：

- `state.ts`：抽屉可见性、当前域/页签/对象、行内 AI 预填问题。
- `OntologyAssistantDrawer.vue`：右侧抽屉，复用 `ChatView` 的嵌入式会话；
  `hostKgDomains` 固定当前域，`hostScope` 注入页面上下文。

上游仅两处增量：

- `frontend/src/views/chat/index.vue`：新增 `hostKgDomains` prop，并把
  `sendMessage` 暴露给嵌入宿主；`kg_domains` 会合并 @ 提及与宿主域。
- `OntologyStudio.vue` / `DomainsPage.vue` / `DomainWorkbench.vue` / `ObjectWorkbench.vue`：
  入口、上下文同步、对象行内按钮。

## 合并上游时的原则

1. 业务逻辑只放在新增文件；上游文件只保留可识别的增量块（搜索
   `business-modeling` / `ontology_modeling` / `PageOntology` / `hostKgDomains`）。
2. 上游若改了 `ChatView` 的 props 或发送逻辑，只需重放：
   `hostKgDomains` 合并、`defineExpose({ sendMessage })` 两处。
3. 不把 `kg_*` 写进内置 YAML，不静态绑定域；域由页面上下文按请求注入。
4. 不新增 `OperationsAgentID`；页面上下文通过 `PageContextAssistant` 单独开启，
   避免意外获得 `find_operations/run_operation`。

## 安全边界

- 写操作要求提问者在目标域的 `editor` 授权；只读要求 `viewer`。
- 所有写入只创建草稿（对象/属性/关系/CQ），不做发布/审批/行动执行。
- 结构读取只读连接结构快照，不读取业务数据行；连接凭据不返回。
- 审计动作：`assistant.draft_objects`、`assistant.draft_attribute`、
  `assistant.draft_relation`、`assistant.draft_cq`。
- 组授权仍不支持（沿用域授权现状）。