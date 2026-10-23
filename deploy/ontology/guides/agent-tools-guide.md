# 智能体工具族集成指南(kg_* 工具)

WeKnora 智能体的知识图谱工具族共 7 个,把"已发布的本体"暴露给 LLM:先语义找对象,再合成白名单 SQL 下推查数,或沿关系追踪路径/展开子图。本文说明各工具的输入输出、注入机制与编排模式,面向智能体配置者与二次开发者。

## 1. 工具一览

| 工具 | 用途 | 关键入参 | 返回 |
|---|---|---|---|
| `kg_search` | 发现本体能力:搜已发布对象/属性/关系。默认关键词+语义召回合并;`mode="vector"` 纯语义相似度排序(口语化问法/同义词场景),`topk` 控制条数(1–50,默认 8) | `query`(≤8192 字符)、`mode`、`topk` | `hits[]`(对象+域+绑定字段+关系)、`count`、`mode`;嵌入模型不可用时自动回退关键词并附 `note` |
| `kg_query_sql` | 对单个已发布对象查数(平台合成 SQL,只读下推) | `object`、`filters{}`(等值过滤)、`limit`(1–50,默认 50) | 合成 SQL + 行数据 + 来源(源库标识) |
| `kg_trace_path` | 两对象间沿已发布关系找路径 | `from_object`、`to_object` | 路径列表(经停对象序列) |
| `kg_get_subgraph` | 以某对象为中心 BFS 展开 N 跳子图 | `center_object`、`depth`(1–5,默认 2) | 节点(对象+属性)+ 边(关系) |
| `kg_enhance_rag` | 分析问题涉及的本体对象/属性,产出检索前上下文 | `question` | 涉及对象、建议检索词 |
| `kg_list_actions` | 列出域内可执行的业务动作(含参数 schema/风险级) | 无 | 动作列表 |
| `kg_run_action` | 执行动作(写操作,按风险走审批) | `action_id`(来自 list_actions)、`params{}` | 执行结果或审批单号 |

## 2. 注入机制:能力跟随域绑定

kg 工具**不出现在智能体的工具勾选列表里**(与 web_search/search_memory 同款"能力跟随选择"语义):

- 智能体配置的 `kg_domains` 非空 → `kg_search/kg_query_sql/kg_trace_path/kg_list_actions/kg_run_action` 五件套整组注入;
- `kg_domains` 为空 → 即使遗留 allowlist 勾过也无效(先无条件剥离)。

```
智能体编辑器 → 知识图谱绑定节 → 勾选域(仅已发布版本可勾)
```

会话级覆盖:单条消息可带 `kg_domains` 覆盖默认绑定(§8"对话即选择"),前端用 @域 提及实现,API 直调时在 `POST /agent-chat/:session_id` 请求体传 `kg_domains`。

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
2. 口语化问法/同义词关键词搜不到时,改用 `kg_search` 的 `mode="vector"`(语义相似度排序);
3. 要求"数字全部来自查询结果,不得编造";
4. 写操作必须先 `kg_list_actions` 确认动作与参数 schema,再 `kg_run_action`,并如实转述审批单号。

## 4. 安全语义(平台层保证,智能体无需处理)

- **白名单 SQL**:LLM 只提供 `object + filters(等值)`,SQL 由平台按绑定字段合成,标识符经 `quoteIdent` 清洗;
- **域裁剪**:`WithDomainScope` 把对象解析限定在绑定域,跨域对象不可见;
- **审计**:每次调用写 `ontology_audit_logs`(sql/rows/source/user_id/duration);
- **审批门禁**:`kg_run_action` 中高风险动作进入 action-runs 队列,未批准不执行——模型会收到"待审批"回执而非数据;
- **行数上限**:50 行/次,防止全表拖取。

## 5. 二次开发:新增一个 kg 工具

1. `internal/ontology/query.go`:实现 `Engine` 方法(与引擎/库交互);
2. `internal/agent/tools/kg_tools.go`:定义 `KgXxxInput`(jsonschema tag 即参数说明)+ `Execute`(拿 `ontology.Default()`,nil 时返回 `kgUnavailable()`);
3. `internal/application/service/agent_service.go`:switch 里加 case,注入时 `WithDomainScope(config.KgDomains)`;
4. 前端证据卡片:`frontend/src/views/chat/components/tool-results/KgToolResult.vue` 加一个分支。

约束清单:入参长度上限、租户/用户从 ctx 取(不信模型参数)、错误一律 `Success:false + Error 文本`(不抛异常中断对话流)。
