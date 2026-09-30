# internal/ontology — 知识图谱 · 本体建模模块

依据《WeKnora知识图谱模块设计方案》v1.17（docs/weknora/plan/）实现的自包含模块。
架构三分（§2.1）：前端只跟 WeKnora 后端（本模块 = BFF）说话；本模块管认证/租户/权限/
审计/编排；semantica 引擎（独立容器，docker-compose.ontology.yml）负责 SHACL/健康/
追溯等图谱计算。**权威数据永远在 WeKnora PG**（ontology_* 表，fork 迁移序列）；
引擎无状态，发布 = TTL 投影，引擎可随时重建。

## 文件结构（与 internal/semantic 同款扁平包）

| 文件 | 职责 |
|---|---|
| module.go | Config/LoadConfig（ONTOLOGY_* env）、Register(v1, db, viewer/contributor/admin)、Default()/Enabled()、newID |
| types.go | GORM 模型（ontology_* 14 表）、状态常量、审计动作常量 |
| repo.go | gorm 数据访问（全部租户隔离）、快照/回放、模块审计写入 |
| service.go | Engine 业务编排：域/对象/关系/行动/词表/约束/CQ/授权 CRUD、变更日志、发布门禁与流水线、回滚 |
| handler.go | gin REST 层（/api/v1/ontology/*，~45 路由） |
| engineclient.go | semantica HTTP 客户端（超时+降级：引擎离线不阻断建模） |
| connections.go | 数据连接（连接即链接：测试/结构快照/差异比对/引用保护，§0.4） |
| crypto.go | 连接凭据 AES-GCM（ONTOLOGY_SECRET_KEY 派生，不回显不进日志） |
| query.go | 语义问数供给侧：检索/关系路径 BFS/O2SQL 白名单下推（§5.5） |
| shacl.go | Go 侧降级实现：SHACL Turtle 投影、发布 BLOCKER 判定、CQ trace_to_elements 关键词匹配 |
| governance.go | 治理审计后端：脱敏候选启发式、对齐与合并、知识缺口、版本对比（快照 diff）、域包导入导出+TTL 解析、纯本域子图/两点路径、实体下推采样、提案评论、角色主体授权、KB 词频抽取 |
| ontology_test.go | 生命周期 e2e（建域→绑定→词表→约束→发布→回滚，引擎离线降级路径） |
| governance_test.go | 治理/合并/缺口/对比/导入导出/TTL/评论/图谱/角色授权/PII 启发式单测 |

## 上游冲突面（本模块对官方代码的全部改动）

| 文件 | 改动 | 性质 |
|---|---|---|
| internal/router/router.go | +1 import（gorm）、RouterParams +`DB *gorm.DB` 字段、+1 行 `RegisterOntologyRoutes` 调用 | 纯增量 |
| internal/router/routes_ontology.go | 新文件（模块在 router 包的唯一落点） | 新文件 |
| migrations/fork*/ | 新目录（fork 迁移序列；000001-000004 为 feat/jett-0.8.2 线保留，本模块 000005-000008） | 新文件 |
| internal/database/migration.go | 双序列迁移（与 feat/jett-0.8.2 的 3eb07996 同架构；fork 目录为空自动跳过） | 纯增量 |
| internal/database/migration_*_test.go | fork 水位断言 | 纯增量 |
| .env.example | C3 节（ONTOLOGY_* 变量文档） | 纯增量 |
| internal/application/service/agent_service.go | 工具注册 switch +3 case（kg_search/kg_query_sql/kg_trace_path） | 纯增量 |
| internal/agent/tools/kg_tools.go | 新文件（kg_* 三工具 + WithDomainScope 绑定域过滤） | 新文件 |
| internal/types/agent.go | AgentConfig +`KgDomains` 字段（json: kg_domains） | 纯增量 |
| internal/agent/tools/definitions.go | AvailableToolDefinitions +3 条目（智能体编辑器可选工具） | 纯增量 |
| internal/modelcontext/tool_policy.go | 工具输出句柄策略 +3 条目 | 纯增量 |
| Makefile | dev-engine / dev-engine-stop 目标 | 纯增量 |
| docker-compose.ontology.yml / deploy/ontology/engine/Dockerfile | 引擎容器（新文件） | 新文件 |
| frontend/src/ontology/ + 菜单/路由挂载 | 批次 3 落地；官方侧栏仅 +1 菜单项 +1 图标 case | 纯增量 |

## 引擎契约（批次 0 实测校准，semantica 0.7.0 容器）

| 能力 | 端点 | 降级行为 |
|---|---|---|
| 健康探测 | GET /api/info | 离线 → Status{Mode:"degraded"}，CRUD 不受影响 |
| 本体投影 | POST /api/ontology/load {content(TTL), format:"ttl", name} | 发布时 best-effort；失败仅日志 |
| SHACL 生成 | POST /api/ontology/shacl/generate {uri, quality_tier} | Go 侧 constraintsFromAttrs 兜底 |
| SHACL 校验 | POST /api/ontology/shacl/validate {uri, shacl_turtle, data_turtle} | Go 侧 ComputeBlockers 兜底 |
| 本体注册表 | GET /api/ontology/registry | 忽略 |
| 词表 | GET /api/vocabulary/schemes | 词表权威在 PG，投影随 TTL 输出 SKOS |
| 决策 | GET /api/decisions | 批次 8 行动执行后 record_decision 对接 |

引擎容器注意：`pip install semantica` 轻量核心**不含** server 依赖；缺
`python-multipart` 会让 explorer 路由组（/api/ontology/* 等）整体挂载失败
（容器日志报 "Failed to mount explorer routes"）。二者已在
deploy/ontology/engine/Dockerfile 显式安装。

## 迁移编号约定

`migrations/fork/` + `migrations/fork-sqlite/`，000005 = 本体核心 14 表、
000006 = 数据连接（批次 2）。000001-000004 留给 feat/jett-0.8.2 线
（semantic_modeling / semantic_actions / automation / semantic_model_share），
两线合并时无缝拼接。

## RBAC

读=viewer、草稿变更=contributor、发布/删除/授权/审计=admin（与 semantic 一致）。
域级授权矩阵（ontology_grants：用户组/用户 × owner/editor/viewer）叠加在平台
角色之上：业务用户按 grant 角色降权，未授权域在域列表锁定灰显（渐进披露落点，
§5.4.1）。用户组授权的组来源在批次 9 接入 WeKnora 用户组体系。
