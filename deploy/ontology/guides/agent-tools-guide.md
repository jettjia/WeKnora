# 智能体工具族集成指南(kg_* 工具)

WeKnora 智能体的知识图谱工具族共 9 个,把"已发布的本体"暴露给 LLM:先语义找对象,再合成白名单 SQL 下推查数,或沿关系追踪路径/展开子图。本文说明各工具的输入输出、注入机制与编排模式,面向智能体配置者与二次开发者。

## 1. 工具一览

| 工具 | 用途 | 关键入参 | 返回 |
|---|---|---|---|
| `kg_catalog` | 分页读发布目录:域名 + 对象数 / 域内对象 / 单对象属性·指标·关系;`domainId + includeRelations=true` 一次取全域关系 | `domainId`、`objectId`、`includeRelations`、`limit`、`offset` | 目录元数据(不含数据行/SQL/物理绑定) |
| `kg_search` | 发现本体能力:搜已发布对象/属性/关系。默认关键词+语义召回合并;`mode="vector"` 纯语义相似度排序(口语化问法/同义词场景),`topk` 控制条数(1–50,默认 8) | `query`(≤8192 字符)、`mode`、`topk` | `hits[]`(对象+域+绑定字段+关系)、`count`、`mode`;嵌入模型不可用时自动回退关键词并附 `note` |
| `kg_query_sql` | 对单个已发布对象查数(平台合成 SQL,只读下推) | `object`、`filters{}`(等值过滤)、`limit`(1–50,默认 50)、`count`(布尔,取精确行数) | 合成 SQL + 行数据 + 来源(源库标识);`count=true` 时返回 `row_count` |
| `kg_trace_path` | 两对象间沿已发布关系找路径 | `from_object`、`to_object` | 路径列表(经停对象序列) |
| `kg_get_subgraph` | 以某对象为中心 BFS 展开 N 跳子图 | `center_object`、`depth`(1–5,默认 2) | 节点(对象+属性)+ 边(关系) |
| `kg_enhance_rag` | 分析问题涉及的本体对象/属性,产出检索前上下文 | `question` | 涉及对象、建议检索词 |
| `kg_list_actions` | 列出域内可执行的业务动作(含参数 schema/风险级) | 无 | 动作列表 |
| `kg_run_action` | 执行动作(写操作,按风险走审批) | `action_id`(来自 list_actions)、`params{}` | 执行结果或审批单号 |

## 2. 注入机制:能力跟随域绑定

kg 工具**不出现在智能体的工具勾选列表里**(与 web_search/search_memory 同款"能力跟随选择"语义):

- 智能体配置的 `kg_domains` 非空 → `kg_catalog/kg_search/kg_query/kg_query_sql/kg_trace_path/kg_get_subgraph/kg_enhance_rag/kg_list_actions/kg_run_action` 整组注入;
- `kg_mode: "all"` → 运行时按当前发布版本展开全部已发布域(新增的已发布域自动生效),再按提问者的域授权裁剪;
- `kg_domains` 为空且没有 `kg_mode` → 即使遗留 allowlist 勾过也无效(先无条件剥离),运行时会明确告诉模型本体能力未绑定,不得归因成权限/数据/图数据库故障。

```
智能体编辑器 → 知识图谱绑定节 → 全部业务域 / 指定业务域(仅已发布版本可勾)
```

默认工作区助手(`builtin-weknora-assistant`)使用 `kg_mode: "all"`:用户在右侧默认面板问"已发布业务域有哪些"时直接走 `kg_catalog`,不再需要先手动配置一个绑定域的智能体。每次读取仍按提问者本人的域 grant 裁剪。

会话级覆盖:单条消息可带 `kg_domains` 覆盖默认绑定(§8"对话即选择"),前端用 @域 提及实现,API 直调时在 `POST /agent-chat/:session_id` 请求体传 `kg_domains`。快速问答(RAG)没有工具循环;服务端每轮都注入一条"文档不是本体证据"的约束,当问题涉及已发布本体时,再把**按提问者权限裁剪后的目录元数据**(域名 + 已发布对象名,不含数据行)注入该轮系统提示,并明确声明本模式不能调用工具。@域 在该模式下同样收窄目录范围,不再被静默丢弃。

> 为什么需要这条约束:知识库文档描述业务,因此模型被问"供应链域有没有发票这个对象"时会直接从文档里编出一个对象及其属性。检索结果不是本体模型的证据,快速问答也没有工具可以核对,所以该轮必须拒绝回答本体结构,并指向绑定了业务域的智能体。

## 2.1 只读边界

`builtin-weknora-assistant` 只注册 `kg_catalog/kg_search/kg_trace_path/kg_get_subgraph/kg_enhance_rag`:它能确认"有哪些已发布对象",但不能读业务数据行(`kg_query_sql`/`kg_query`)或提交业务行动(`kg_list_actions`/`kg_run_action`)。运行时先无条件剥离整组 kg 工具,再按只读子集注入,因此智能体上遗留的 allowlist 也无法把写工具带回来。

## 3. 编排模式(实测有效的提问链)

以供应链域实测对话为例(会话记录见 `docs/weknora/测试记录-2026-10-23-供应链决策对话测试.md`):

```
用户: 接 5000 台智能温控器的订单,哪些物料存在缺口?

kg_search("订单")            → 发现 销售订单(别名:订单/签约订单)
kg_query_sql("销售订单")     → 合同 HT-2026-1001 / 5000 台 / 交期 11-30
kg_query_sql("产品BOM")      → P-001 → M-003 外壳 ×1
kg_query_sql("库存")         → 可用 4000
kg_query_sql("物料需求计划") → 净需求 1000(缺口类型:自制)
→ 回答:缺口清单 + 措施(自制→生产计划;引用《供应链决策规范》)
```

系统提示词建议(要点):
1. 指明查询顺序:先用 `kg_search` 确认对象名,**再** `kg_query_sql`(对象必须已发布且有绑定字段);
2. 问"有多少条"时必须用 `kg_query_sql(count=true)`:50 行上限的分页返回不是全量计数,不得用页大小推断总数;
3. 列某个域的全部关系时用 `kg_catalog(domainId, includeRelations=true)` 一次取回,不要逐对象翻页;
4. 口语化问法/同义词关键词搜不到时,改用 `kg_search` 的 `mode="vector"`(语义相似度排序);
5. 要求"数字全部来自查询结果,不得编造";
6. 写操作必须先 `kg_list_actions` 确认动作与参数 schema,再 `kg_run_action`,并如实转述审批单号。

## 4. 安全语义(平台层保证,智能体无需处理)

- **白名单 SQL**:LLM 只提供 `object + filters(等值)`,SQL 由平台按绑定字段合成,标识符经 `quoteIdent` 清洗;
- **受治理计数**:`count=true` 与明细查询共用同一套目标校验、列白名单、脱敏与连接复查;有 Cube 映射的对象走发布版的 count 指标,没有映射的对象才合成 `COUNT(*)`。读不到的行,其行数也不返回;
- **域裁剪**:`WithDomainScope` 把对象解析限定在绑定域,跨域对象不可见;
- **审计**:每次调用写 `ontology_audit_logs`(sql/rows/source/user_id/duration),计数调用额外记录 `count=true`;
- **审批门禁**:`kg_run_action` 中高风险动作进入 action-runs 队列,未批准不执行——模型会收到"待审批"回执而非数据;
- **行数上限**:50 行/次,防止全表拖取;
- **沙箱不出旁路**:`shell_exec`/`shell_exec_async` 拒绝 `mysql/psql/mysqldump/redis-cli/mongosh/sqlcmd/clickhouse-client` 等网络数据库客户端(含经 `sudo`、`sh -c` 的调用),业务数据只能走受治理的 kg 工具;`sqlite3` 等纯本地文件工具不受影响。
- **导出守卫**:`/domains/:id/export`、`/domains/:id/export-ontology`、`/domains/:id/ttl`、`/domains/:id/skill`、`/domains/:id/objects|relations|actions|cqs|vocabularies|grants|stats`、`/objects/:id` 都在路由的租户级 `viewer` 之外再校验**该域的 grant**。路由中间件只证明租户角色,不证明这个用户能看到这个域;导出体里含属性物理绑定(`a.Bind`),所以必须在返回正文前拦住。
- **发布级读守卫**:`/versions/:id/snapshot` 与 `/versions/:id/compare/:other` 覆盖整个租户的发布版本。判据是「调用者在该版本的域集合里至少有一个 grant」——版本是租户级的,没有单一域可校验;零 grant 账号不得下载全量模型。`ONTOLOGY_ENFORCE_DOMAIN_GRANTS=false` 时守卫失效,保持既有部署行为。

## 5. 二次开发:新增一个 kg 工具

1. `internal/ontology/query.go`:实现 `Engine` 方法(与引擎/库交互);
2. `internal/agent/tools/kg_tools.go`:定义 `KgXxxInput`(jsonschema tag 即参数说明)+ `Execute`(拿 `ontology.Default()`,nil 时返回 `kgUnavailable()`);
3. `internal/application/service/agent_service.go`:switch 里加 case,注入时 `WithDomainScope(config.KgDomains)`;
4. 前端证据卡片:`frontend/src/views/chat/components/tool-results/KgToolResult.vue` 加一个分支。

约束清单:入参长度上限、租户/用户从 ctx 取(不信模型参数)、错误一律 `Success:false + Error 文本`(不抛异常中断对话流)。

### 错误文案必须可操作

模型拿到不可操作的错误只会重试同一个调用。第 7 轮实测里,35 步的维保决策有 5 步是在重试三条没有主语的错误。因此每条能力错误都必须回答四件事:

1. **哪个对象/属性**——`对象「故障记录」…`、`属性「设备编号」…`,不能是 `对象「」` 或纯英文片段;
2. **缺什么能力**——表达式的发布绑定无效、没有 Cube 映射、连接类型不支持行读取;
3. **底层原因**——`column_missing` / `table_missing` / `table_namespace_mismatch` / `HTTP 500` / `连接被拒绝`,不要笼统写「请求失败」;
4. **怎么修**——重新校验绑定、补 Cube 映射、改绑数据库连接,并指出受支持的替代工具。

同时要**明确禁止绕路**(翻页、导出到沙箱、写 Python 脚本),否则模型会把受治理数据搬出脱敏与审计通道。API 传输错误按 DNS / 拒绝 / 超时 / TLS / 状态码分类,但绝不回显 URL、凭据或响应体。
