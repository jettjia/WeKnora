# internal/ontology — 知识图谱 · 本体建模模块

依据《WeKnora知识图谱模块设计方案》v1.17（docs/weknora/plan/）实现的自包含模块。
架构三分（§2.1）：前端只跟 WeKnora 后端（本模块 = BFF）说话；本模块管认证/租户/权限/
审计/编排；semantica 引擎（独立容器，docker-compose.ontology.yml）负责 SHACL/健康/
追溯等图谱计算。**权威数据永远在 WeKnora PG**（ontology_* 表，fork 迁移序列）；
引擎无状态，发布 = TTL 投影，引擎可随时重建。

本扩展面向**单企业私有化部署**。`tenant_id` 延续宿主框架的作用域约定，
不代表本轮建设多租户 SaaS。业务域用于企业内部建模、使用与权限边界。

## GraphRAG 社区层 spike（2026-11-19，L 批）

KG 社区发现 + 社区摘要喂回检索（GraphRAG 的模式，不是 Microsoft graphrag 库）。
零新镜像：gonum（BSD-3）Louvain 在 BFF 进程内运行，semantica 引擎不动。

- **构建时机只允许写上下文**：发布后 best-effort（`Publish` 末尾，抽取式同步、
  LLM 升级后台）与 `POST /domains/:id/communities/rebuild`（contributor）。
  发布读路径零写入纪律由 `TestPublishedReadsDoNotWriteWorkspace` 守卫；
  检索/读端点只做 SELECT 水合（`ensureCommunityState`）。
- **发布快照不可变 ⇒ 按版本全量重建**：`(tenant_id, version_id)` delete+insert
  幂等，社区 ID 只在单次构建内稳定（c000…按 规模降序→最小成员 ID 排序）；
  回滚/重发布天然正确，旧版本行保留可审计。fork/fork-sqlite **000031**。
- **按域聚类**：社区行携带 `domain_id`，检索按域授权裁剪；不做跨域社区。
- **摘要两级**：内置抽取式（确定性模板，零 LLM 成本，`model=extractive`）+
  可选 LLM 升级（`SetCommunitySummarizer` 注入 seam，生产接线在 M1 LLM 通道；
  任一失败保留抽取式文本，不重试风暴——升级只发生在构建时刻）。
- **预算/门槛**：单域对象 >5000 拒绝构建（demo 规模的划分是噪声，先拒绝）；
  每域社区 ≤200；每域无关系边/空域跳过并记日志。固定随机源 + 确定性节点
  插入序，同图同划分（测试强制 5 次）。
- **检索**：`kg_search` 结果并入 `Kind=社区` 命中（含语义降级路径），
  `countsByKind` 带 `社区` 计数；词面命中 ≥1 个查询词即候选，
  按命中数→规模→社区 ID 确定性排序；topK 截断内与对象命中竞争席位。
- **当前限制**：Louvain 单层划分（分层社区是后续项）；摘要不含实例行级数据；
  效果验收（对照题集 vs 基线）需要真实 LLM 端点，spike 只验证管道与确定性；
  图规模门槛未在真实大图上校准。
- 测试：`go test ./internal/ontology -run 'TestCommunity'`（划分/确定性/跳过/
  预算/幂等/检索/授权裁剪/跨引擎水合/LLM 升级与失败路径/发布钩子/降级）。

## 提问遥测回流（进化#2，000039）

`ontology_question_log` 逐行记录本体工具调用的语义事实，用于月度把真实使用方式回流为本体资产。写入是 best-effort：遥测失败只记日志，绝不影响治理查询路径。

- **记录内容**：用户原问 `question`、模型翻译后的 `search_term`、工具名、调用意图、命中对象、模型版本、会话、拒绝码、返回行数与耗时。`question` 与 `search_term` 分开保存，用于判断用户说法、工具入参和对象命中之间是否发生语义漂移。
- **保留策略**：默认 `ONTOLOGY_QUESTION_LOG_TTL_HOURS=4320`（180 天），保留 worker 启动时清理过期行。因日志包含用户原话，保留期是隐私义务，不是单纯存储清理。
- **权限与隔离**：harvest 端点只允许 admin，聚合强制按当前租户过滤；viewer/contributor 不能读取其他用户原话。
- **月度回收**：`GET /ontology/question-log/harvest?days=30` 返回最近窗口的总调用、Top 原问、Top 搜索词、Top 命中对象、Top 拒绝码，以及服务端规则导出的改进建议。建议每月审查一次，把高频原问转成 CQ 草稿，补对象/属性别名或词表；反复空结果的问题先检查工具提示与搜索词；确认超出能力边界的问题，应显式登记“当前不支持/需补充哪类数据”的说明。
  - **建议类别**：`semantic_mismatch`（原问与搜索词可能不一致）、`missing_search_term`（搜索工具缺搜索词）、`coverage_gap`（未绑定到已声明对象）、`refusal`（带机器码的拒绝）、`empty_result`（成功但零行）。建议仅来自最近样本，不是持久化待办，也不会自动修改本体。
  - **处理入口**：问数回收页提供中文建议标签、推荐操作说明和“处理”弹窗；可按建议类型跳转对象、词表或治理审计，并可选择业务域后直接登记能力问题（CQ 草稿）。
- **建议队列**：建议在 `ontology_harvest_suggestions` 中持久化，保留 `pending / in_progress / accepted / dismissed` 状态、处理人、处理时间和备注。同一租户同一建议按指纹幂等更新，避免重复建行。
- **边界**：harvest 不参与实时查询，不自动修改本体、词表或发布快照；所有资产变更仍走草稿、审核、发布和 CQ 验证闭环。

## 数据源结构漂移治理（000036–000038）

- 手动重读数据库结构时，结构快照与巡检记录在同一事务保存；历史保留差异摘要、操作者、时间和快照哈希。
- `GET /connections/:id/structure-checks` 返回最近 20 次记录，按租户和连接隔离；不会返回凭据或完整结构快照。
- 可配置 `ONTOLOGY_SCHEMA_DRIFT_INTERVAL_HOURS` 周期巡检数据库连接，默认 24 小时，设为 `0` 禁用。每连接超时 2 分钟，跳过停用连接；只检查结构元数据。
- 巡检失败记为 `failed/source_unavailable`，不冒充“无变化”；界面不显示底层驱动错误或凭据内容。
- `000038_structure_drift_events` 将受影响的稳定属性绑定记录为活动漂移事件；重复巡检幂等更新最近发现时间，失败巡检不会解除事件。
- 活动漂移会 fail-closed 阻断涉及受影响对象的 Cube 明细/聚合、受治理 DB 读取、关系事实和 CQ 验证；同域不相关对象仍可查询。查询问题码为 `source_schema_drift`，连接详情可查看活动与已解除事件。
- 源列恢复到原声明类型后可由成功巡检解除；或修正绑定并成功发布新版本后解除。旧发布视图在连接结构刷新后仍受原固定目标哈希保护。平台不自动改绑定或快照。
- 计划感知的部分放行尚未实现：现有 `SemanticPlan` 不是完整的预执行依赖清单，需补齐明细属性、关系、排序和时间维度依赖后另行评审。

## Cube governed reads（2026-11-05，迁移中）

数据库读执行新增显式 Cube 路径：Ontology 管业务定义、不可变发布、当前授权与证据；Cube 管数据库驱动与查询；Semantica 保留正式图/SHACL；文档仍走现有 RAG 工具。

- 管理员/编辑者在对象工作台保存 Cube 映射（主键可为复合、属性、受限指标、同源关系）；这是显式 opt-in，不自动改写现有绑定或旧版本。
- fork/fork-sqlite **000025** 新增 `ontology_cube_object_mappings` 和 `ontology_cube_read_policies`。新读取端兼容旧 format=2；新能力发布后旧二进制不能消费，必须先升级读取端。回滚恢复映射，但不恢复历史读取授权。
- 发布快照中的 `cubeCapability` 固定模型 SourceSpec 和内容摘要。`internal/cubemodel` 生成器版本 **2**，目标 Cube **1.8.18**；主键/成员/关系/指标只允许类型化白名单，不执行 `Metric.Expr`、模型 JS 或自由 SQL。
- 显式的每对象/每用户读取策略独立于域 viewer/editor：没有策略即拒绝。策略明确允许成员，以及 allowAll 或服务端保存的行范围；域管理员不会自动解密或放开成员。mask/hash 成员可授予，但只能作为明细输出列，由后端 `maskValue` 渲染；筛选、排序、分组、主键、关联键和指标输入仍 blocked，不做明文降级。
- 策略可显式开启**行范围继承**（`inheritRelationIds`，仅 many-to-one/one-to-one 已映射 join）：查询本对象时同时套用关联目标的行范围，目标记录不可见则本行不返回。默认关闭，旧策略指纹不变；发布后 join 类型变化会让该策略整体失效而不是放宽。
- `ONTOLOGY_CUBE_ENABLE=true`、`ONTOLOGY_CUBE_API_URL`、`ONTOLOGY_CUBE_API_SECRET`、独立 `CUBE_ONTOLOGY_ADMISSION_KEY` 配置后才启用。URL/secret 未单独设置时兼容使用 `CUBE_API_URL`/`CUBEJS_API_SECRET`。两种部署都受支持：**单容器**（Cube 侧 `CUBE_ONTOLOGY_HYBRID=true`）时 semantic 与 governed 令牌由同一进程按令牌形状分流、互不降级，此时可只配 `CUBE_API_URL`/`CUBEJS_API_SECRET`（两边共享同一密钥）；**双容器**（严格隔离）时各自端点独立。Cube 侧同时设置 `CUBE_ONTOLOGY_ADMISSION_URL` 和该独立密钥；见 `deploy/cube/README.md`。可选 `ONTOLOGY_CUBE_ARTIFACT_DIR` 用于编译核验时保存 canonical 产物，不保存凭据或实时策略。未配置目录时从不可变发布快照精确重建。
- Cube 请求携带服务端签发的两分钟 JWT（固定 issuer/audience），经独立服务准入端点核验精确版本、artifact、当前策略和连接版本。仅返回授权模型文件和确切数据源；缓存/编译/连接按这些边界分区，无同名/第一个数据源/latest 回退。
- POST `/objects/:id/cube-mapping` 不存在；建模使用 **PUT** `/objects/:id/cube-mapping`，读取使用 GET。PUT/DELETE `/objects/:id/cube-policies/:userId` 由实时 owner 校验，删除立即撤销，无法继续使用旧令牌。
- POST `/domains/:id/cube-query` 接受业务稳定 ID、detail/aggregate、受限条件、时间和排序。Agent 新工具 `kg_query` 使用本轮固定发布视图；`kg_query_sql` 保留旧接口，仅显式映射对象选择 Cube；Cube 对象不回退直接 SQL。治理模式关闭独立通用 Cube SQL 工具旁路。
- `kg_search` 使用 jieba 分词、名称/别名/描述排名桶与别名救援；对象命中携带指标并返回 `countsByKind`。新增 `kg_catalog` 分页列出域/对象/属性/指标/关系，固定发布版本、按当前域授权裁剪，不含 SQL/物理绑定/Cube 成员。
- POST `/versions/:id/cube-verify` **只检查编译元数据**；GET `/versions/:id/cube-status` 只读当前策略和审计，零源端探测。`compiled` 不是业务取数通过，也不是不可逆发布门禁。CQ 证据仍需单独显式验证。
- 结果含 artifact/model/coverage/returnedRows/truncated/observedAt；coverage 为 unknown/partial，不等于源表总数或实时数据时间。返回和审计不包含生成 SQL、上游错误或凭据。`search_knowledge`/`read_document` 继续依据原知识库授权输出真实证据，不自动扩大文档范围。

当前限制：Cube 关联端点须为单列主键（复合主键可作为查询根，最多 8 列）；数据源生成器支持 MySQL/PostgreSQL/Oracle 12.2/19.3 及 MySQL 兼容协议别名；物理标识符允许 Unicode 字母/数字与 `_$`，但拒绝所有 SQL 引号与 Cube f-string 元字符；关系必须同源、明确键与基数且无歧义路径；无任意跨源 JOIN、事务写入、大导出。默认关闭预聚合/后台刷新；开启缓存/预聚合需要另外明确派生数据留存和隔离。现有独立 semantic 工作区模式未整体迁移到不可变产物。

验收入口：`go test ./internal/cubemodel ./internal/semantic/cubeclient ./internal/testutil/disposablecube`；`node --test deploy/cube/runtime.test.js deploy/cube/runtime-ontology.test.js`；真实验收 `go test -tags=disposable_db ./internal/testutil/disposablecube ./internal/ontology -run '^TestDisposableCube' -count=1 -v`。

**真实 MySQL+Cube 三道隔离门禁已通过（2026-11-05）**：使用本地核验的 `mysql:8.4.6` 与 `cubejs/cube:v1.8.18`（注意镜像 tag 的 `v` 前缀，npm 包版本为1.8.18），实测关联 fanout 不重复累计、orgA/orgB 行隔离及重复金额明细；精确 `cubeMaterialFor` 模型编译和执行通过；完整生产准入 HTTP → repositoryFactory → driverFactory → MySQL，以及 `QueryCubePublishedView` 明细通过。缓存预热后旧策略版本被拒绝，新的orgB策略返回900.99，撤销域授权仍拒绝。镜像ID/digest、入口及测试范围见 `deploy/cube/README.md`；每道门禁均创建并清理独立tmpfs资源，未部署现有服务。仍未验证真实ERP业务建模、Agent+LLM与文档引用、浏览器工作台或掩码等价表达；单进程内存缓存测试不是多副本缓存部署验收。

### 业务场景验收（2026-11-05）

正常建模/映射/策略 → `Publish` → 固定视图 → 真实Cube/MySQL的2026年10月客户销售Top5已通过，包含金额/订单数、同名客户、并列排序、时间边界、状态/软删除/组织排除及分页；新v2改变指标映射不影响已固定v1，缺关联对象策略/无授权/撤权均拒绝。另以脚本模型跑通实际Agent工具循环、SQLite FTS与真实chunk引用（此门禁Cube响应为合成，不是完整真实LLM端到端）。最终联合race通过。发现的结构化`KnowledgeRefs`未汇总缺口（BA-01）已于2026-11-10修复：Agent 完成/挂起时从成功的检索工具结果汇总去重来源并持久化。完整命令、答案与范围见 `docs/superpowers/specs/2026-11-05-ontology-business-acceptance.md`。

## 自动草稿（2026-11-06）

从连接结构快照确定性生成对象/属性/关系草稿，先预览后应用；不调用 LLM、不发布、不读业务数据行。

- 结构元数据升级：MySQL/PostgreSQL/Oracle 读取列完整类型、列注释、表注释与声明外键；ClickHouse 读取表/列注释；SQL Server 读取列注释（`MS_Description`）、完整类型与声明外键。注释折叠空白并截断到 512 rune。`SnapshotTable` 新增 `comment`/`foreign_keys`，旧快照缺少这些字段仍可用。
- `POST /domains/:id/auto-draft/preview`（viewer）返回计划：对象（表名→`pascal`）、属性（保留全部列，含外键列；类型映射到 `string/integer/decimal/date/boolean`）、关系（仅声明外键，`N:1`、`fk`、`ViaNote` 为 `table.column → table.column`）、blockers/warnings、`planHash`。预览零写入。
- `POST /domains/:id/auto-draft/apply`（editor）必须携带最新 `planHash`；结构或草稿变化后旧哈希返回 409，要求重新预览。应用在单个事务内写草稿与变更日志（`origin=extract`），不发布。
- 外键列同时保留为属性：Cube join 需要 `FromAttributeID`/`ToAttributeID`，实例图也依赖绑定；关系只是增量语义，不能替代属性。
- 外键目标未选中/缺失、关联表、PII 未脱敏、同名对象/属性冲突都会进入 issues；PII 只标记 `sensitive` 并提示，不自动设置 `Mask`。
- 旧 `POST /domains/:id/ai-draft` 保留为“选表直建”兼容路径，不做关系推断。
- 能力指纹只投影执行相关字段（表/列名、窄类型、主键、可空），注释/外键变化不会使已有 CQ 证据失效。
- 测试：`go test ./internal/ontology/dbinspector -run 'ListColumns|ListForeignKeys|Comment'`、`go test ./internal/ontology -run 'TestAutoDraft|TestSnapshotMetadata|TestCapabilityStructure'`；前端 `npx tsx --test src/ontology/components/C2TableSelection.test.ts`。

## C3 一次性数据库验收入口

普通 `go test` 不编译真实数据库验收；专用入口为：

```sh
go test ./internal/testutil/disposabledb ./internal/ontology/dbinspector -count=1
go test -tags=disposable_db ./internal/ontology -run '^TestDisposable' -count=1 -v -timeout=15m
# 只运行 PostgreSQL（不意味着 MySQL/ClickHouse 已验收）
go test -race -tags=disposable_db ./internal/ontology -run '^TestDisposablePostgresFork2324AndPublicationLocks$|^TestDisposableDBReadAcceptance$/postgres$' -count=1 -v -timeout=5m
```

runner 仅接受 `/var/run/docker.sock` 本地 Unix daemon，拒绝远端 `DOCKER_HOST` 与显式 `DOCKER_CONTEXT`；
每条 Docker 命令使用独立空 CLI 配置和固定 `--host`，不读取现有配置或 `.env`。
镜像固定为官方 `postgres:17.6`、`mysql:8.4.6`、`clickhouse/clickhouse-server:25.8.4.13`；仅检查准确镜像，缺少时拉取。
每次创建唯一标签的新容器、新专用 bridge、tmpfs 数据存储、`127.0.0.1` 随机端口，连接前检查准确 ID/标签/挂载/端口/网络。
Docker 28 的 internal bridge 不产生发布端口，因此宿主真实 adapter 使用专用普通 bridge；这不代表容器出网隔离。
不接受任意 DSN、布尔隔离声明、旧连接或默认数据库端口；只清理本次创建且再次核实 ID/标签的准确资源。
显式选中验收时，daemon/镜像/端点归属不可用为失败，不 skip、不切换旧数据库。

真实读取验证独立 SELECT-only reader，经生产 adapter 与 `QueryPublishedView`/`VerifyCQ`；
PostgreSQL 非默认 schema/同名哨兵、参数和保留字、50 行、证据持久化、撤权、取消与字节预算均使用合成数据。
PG 发布测试执行真实 `Publish`/`Rollback`（空模型租户），并验证 NOWAIT、普通读取、原子失败、取消释放、投影代次及提交前零引擎调用。
迁移测试只执行真实 fork5/6 前置 SQL 与 fork23/24 的 up/down/up、旧 CQ 保留、JSONB/default/index；
这组局部用例**不是完整应用升级链验收**。2026-11-05另增ParadeDB完整迁移入口并已实际通过upstream134/fork24及133/22→134/24恢复（含vector/pg_search）；见 `internal/testutil/disposabledb/README.md`。SQL Server EULA仍未接受。
2026-11-04 本机 PG 用例通过；MySQL/ClickHouse 所选用例因 Docker Hub 镜像拉取网络超时失败（未创建实例），仍属阻塞。
2026-11-05 仅对 MySQL/ClickHouse 各做一次有界 tagged-race 重试：`go test -race -tags=disposable_db ./internal/ontology -run '^TestDisposableDBReadAcceptance$/(mysql|clickhouse)$' -count=1 -v -timeout=10m`。两项仍在固定镜像获取阶段失败（`docker pull` exit status 1；runner 不回显 stderr，不能据此确认本次仍是 registry timeout），包结果 FAIL 17.320s，未创建容器/网络，清理 ID 无；实际数据库断言未执行，不算通过。日志 `/tmp/weknora-c3-mysql-clickhouse-20261105-D0UaZ3.log`；未再拉取、改 registry/网络/daemon/信任配置，未运行 PG、SQLServer 或普通全量回归。
ClickHouse adapter 使用 native `clickhouse://` 默认 **9000**，不再误用 HTTP 8123；已有显式端口不会自动覆盖，需明确改为 native listener。

## 版本交付保证（2026-11-04）

- 发布门禁、状态转换、版本快照和本次变更集更新在同一数据库事务内完成。
  PostgreSQL 对相关模型表使用短时 `SHARE ROW EXCLUSIVE ... NOWAIT` 锁，
  遇到冲突写入时快速失败并提示重试，不循环等待其他 CRUD 的表锁；普通读取不受阻。
  SQLite 使用自身写事务/冲突检测。事务内不调用外部引擎。
- 快照记录发布后的对象/关系/行动状态及显式属性集合。回滚在事务内恢复
  属性增删改（含绑定、脱敏等字段）；失败不会留下回滚版本或部分恢复。
- 历史快照缺少属性集合（包括旧 `omitempty` 丢失空集合的情况）时拒绝回滚，
  不把未知当空集合。旧版本查看和对比仍可用；损坏 JSON 明确报错。
- 行动认证明文/密文不进入新快照，历史列表/详情/下载均净化，但不改写历史库。
  回滚仅在调用目标/认证类型一致时保留当前密钥，目标发生变化则要求先明确配置；
  当前仍为旧式明文认证时拒绝回滚，要求先重新保存密封配置，不能静默清空。
  不使用历史密钥覆盖当前密钥。行动最近执行时间也不随模型回滚。
- 新版本 `contentHash` 采用 `snap2_` 前缀、规范化 JSON 的 SHA-256 前 96 位摘要，
  不受键顺序、空白、数字尺度或指数写法影响，不经 float64 丢失整数精度。
  这是内容标识，不是签名。历史 `snap_` 摘要保留，净化后的历史视图不保证字节摘要相等。
- 发布和回滚编号仅查询最新版本元数据，不因无关旧快照结构损坏而阻断当前工作。
  单个异常快照的查看/下载仍明确报错；版本列表当前也会报告异常记录，而非隐藏损坏。
- 引擎投影在提交后执行；发布及回滚即时响应的 `projected` 和审计明示成功/降级。
  回滚的 `projected` 不是持久化历史字段。引擎离线不撤销已提交的数据库版本。
- `kg_get_subgraph` 只展开中心业务域内已发布节点；节点和边的两端必须有效，
  不返回其他域/草稿/缺失端点的属性或悬空边；按层批量查询，DB 错误明确返回。

## 发布只读消费（第二阶段第一批）

- 新快照 `format=2` 包含域定义、对象、属性、关系、指标、词表/术语、约束、CQ 和净化后的行动定义。
  `snap2_` 是摘要格式，**不是**快照完整性的标识；仅有 `snap2_` 的旧有限快照仍需重新发布。
- 绑定解析为稳定连接 ID 和目标摘要；无法解析时保存明确不可执行原因，并通过发布响应
  `bindingWarnings` 报告。不能因为后来出现同名连接就自动获得执行能力。
- 新格式回滚恢复其定义集合；域的当前状态/授权不回滚，已删除域不能借回滚复活。
  新增于快照之后的域壳保留为工作区，但其中模型要素随全局回滚清除。
  约束违例统计和 CQ 评估结果重置，避免把已变化模型的旧成绩当成有效结果。
- 正式 Agent 五个只读工具使用共享 `PublishedReadView`；版本固定于本轮，恢复仍用原版本。
  无可用版本/旧格式只关闭对应能力，绝不自动发布或读取草稿补齐。
- 源业务数据、授权、连接可用性与凭据实时读取；连接目标变化拒绝，凭据轮换可继续使用。
  业务对象/属性工作区编辑删除不改变快照定义；当前更严格脱敏叠加，mask 与 hash 冲突取 mask。
  慢查询返回前再次精确复核目标域、稳定连接和脱敏规则；等待期间撤权、删除域、停用/改目标
  或规则收紧时丢弃结果并报错，不再次外呼；凭据轮换与脱敏放宽不会放宽本轮已有保护。
- 语义召回仅从本轮快照惰性构建，不使用工作区索引；预算为 2048 要素、2 MiB 文本、
  4096 维、批次 16、5 秒。并行构建只进行一次；失败回退同版关键词并说明，先限域再 top-k。
- 建模助手和工作台预览仍读取工作区。固定版行动的逐项执行能力见下节：
  缺少完整行动引用的旧快照保持只读，有可信契约且支持的行动可以提交审批或执行。

**范围边界：** 正式本体投影已迁移到独立发布区（见B3），不再查询旧共享联合图。
工作台实例预览、沙盘和孪生未全部迁移到发布视图；历史共享图不自动清理，不能把旧联合图当正式本体。
历史有限快照仍按旧回滚契约处理，不能用于新正式消费；本批没有清库或部署。

### 升级与使用说明

1. 升级不会自动将历史版本补齐或发布草稿。管理员检查工作区后手动发布，生成 `format=2`。
2. 检查响应 `bindingWarnings`：有警告的定义仍可解释，但相关问数会明确失败；修正绑定后重新发布。
3. 新问答选择最新版本；进行中的问答及挂起恢复保持原版本。旧挂起请求没有版本标记时，
   Ontology 能力保持不可用，请发起新问答，不自动切换模型。
4. 要立即撤下能力，使用撤销授权、删除域或停用连接；单纯修改工作区不是运行控制。
5. 新发布模型的 `actionCapability=1` 与行动目标引用决定能否执行；旧 `format=2` 没有该标记仍可问答，
   行动需检查并重新发布。不要把能力不支持误报为用户权限问题。

回归入口：`go test ./internal/ontology ./internal/agent/tools -count=1`，服务层定向测试使用
`TestAgentPublished*` 及既有恢复/工具注册用例。验证环境为临时 SQLite、本地 HTTP fake、fake embedder。
上述普通回归不验证真实服务；实际 PostgreSQL 锁与发布事务的 C3 验收入口和边界见本文开头。真实模型供应商、浏览器端或私有部署语义引擎不属于这组 Go 单测证据。

## 冻结行动契约（第二阶段第二批）

- fork/fork-sqlite `000022` 为 ActionRun 追加契约、完整 SHA-256 摘要、模型来源、attempt及结果分类。
  迁移不补造历史契约。旧 pending/failed 单可查看/驳回，不能批准/重试，必须重新提交。
- Agent 从本轮发布视图生成契约；REST 从提交瞬间的已发布工作区行动生成，来源标为 `workspace`，
  不冒充历史模型版本。参数/schema/条件属性映射/目标/影响/风险一并冻结；当前凭据不进契约。
- 所有执行先落run，包含无需审批的即时执行。条件UPDATE领取 pending/failed→executing，
  比较契约摘要和尝试计数，结果按attempt ID写回。同一run只有一个执行者，保存失败不外呼。
- 独立解析发起人与审批人当前身份/成员状态及域角色；不以审批人context替发起人授权。
  当前域/行动下架、连接/MCP停用、执行目标或安全政策变化即时阻断；凭据轮换仍允许。
- 执行器只接收冻结定义和短生命周期实时材料；副作用前再次调用实时guard。
  API禁止自动重定向；MCP仅支持 `http-streamable`（可读取该传输的SSE响应，但不支持旧SSE transport）。
  MCP宿主auth_config、API oauth2/sig、API/MCP实例条件和历史自由对象schema本批均明确不可执行。
- rules冻结唯一schema、表、列与条件映射；SELECT/锁定/UPDATE使用同一个限定目标。
  冻结与当前列白名单取交集，事务内定位单行并验证全部条件；0行/多行拒绝，不跳过无法评估的条件。
  MySQL写入要求事务型InnoDB。真实PG/MySQL锁行为尚须隔离环境验收。
- `unknown` 表示请求可能发出但结果无法确认；`executing` 异常遗留单也不可重新领取。
  仅明确未发出或确认已回滚的可重试失败允许重跑。不同run的重复提交不声称由本CAS去重，
  不保证外部恰好一次。副作用后结果落库失败返回人工核对提示，不自动再执行。
- 审批详情/列表及 `/action-runs/:id/preview` 来自run契约，列表先按当前可访问域过滤再分页。
  `params`/`result` 为安全展示字段，执行原始字节隐藏；敏感schema/属性映射及疑似认证参数隐藏，
  未声明/复杂值保守隐藏，旧单原始参数与响应不直接回显。预览只显示冻结安全摘要，`dataSource=none`，
  本批未做实时业务行before→after预览，不冒充“已验证的源系统当前状态”。
- 外部响应正文不回显，审计只记录run/版本/契约/尝试/结果元数据。客户端不能提交可信契约或绕过服务端审批。

验证使用临时SQLite、HTTP/MCP fake及注入的SQLite源库。旧本机MySQL集成测试只有显式
`ONTOLOGY_TEST_MYSQL_ISOLATED=true` 才会探测/写入，默认跳过；不要在非一次性环境启用。
前端使用run预览及服务器 `canApprove/canRetry`，展示executing/unknown与阻断原因。
未执行真实业务动作、部署、提交或推送。

## 正式发布区与草稿隔离（B3）

- fork/fork-sqlite `000023` 新增投影意图表。发布/回滚在原事务内递增generation并指定快照；
  网络同步在提交后。回滚也用新generation，不比较SemVer判断新旧。
- 新引擎包装层提供 `published_projection_v1`，独立SQLite发布区持久化完整域RDF包；
  全包先解析再原子切换，旧代次拒绝，同代次同内容幂等、不同内容冲突。schema/SKOS/SHACL同时替换。
  原Semantica session的文档、记忆、决策与历史图不写入、不删除。
- Go逐项核对replace回执，再读取持久status复核。确认更新带generation/version/payload及sync attempt CAS，
  迟到旧代次或旧尝试不能覆盖较新确认；后续主动尝试仍可报告实际不可用。
- `projected=true`只表示本次发布的正式区已确认，非“旧共享联合图已清理”。旧引擎或未知约束返回
  unsupported/degraded，数据库发布保留；不回退旧 `/api/ontology/load` 合并加载。
- 启动及管理员重试只发送PG当前期望快照，不读取草稿补齐。状态/重试入口为
  `GET /projection/status`、`POST /projection/retry`（admin）。没有无限后台重试。
- RegenerateShapes只改工作区；ValidateDomain用独立临时图校验，不持久化。
  当前没有实例DataTTL时 `validationMode=model_only`，不能声称真实业务数据已通过SHACL。
  合并及采纳对齐不再直接改引擎，对齐说明也不自动转成等价公理。
- 正式RDF使用稳定ID IRI，域内同名/改名不碰撞。跨域引用只留边界标记，不导入对端定义。
  SHACL只支持已明确映射的minCount/maxCount、五种datatype和字符串in；未知约束/路径/字段让投影明确失败，
  不静默省略。业务指标、行动、CQ的执行权威仍是PG契约，不宣称RDF完整执行业务语义。
- SPARQL改用标准RDF、单域发布图及完整receipt；不再查legacy entity/prop联合图。
  AST拒绝SERVICE/GRAPH/FROM/UPDATE/extension function，限制16KiB查询、200行、3秒及2并发worker。
  超时终止并回收子进程。缓存包含版本/代次/hash/域，命中与返回仍复核权限/当前意图，嵌套结果深拷贝。
- Python发布区是可重建派生数据，但volume是持久generation fence，不能随意删除或复用到另一PG权威库。
  普通进程重启不丢已提交包；丢卷/恢复PG备份导致序号冲突必须人工核对，禁止自动reset。

部署代码见 `deploy/ontology/engine/published_engine`。镜像在原Semantica app前追加新路由并沿用鉴权，
compose挂 `ontology-published-data` 派生卷，单worker，不新增公开端口。本批没有启动实际部署。
Go→Python真实HTTP测试已覆盖Unicode摘要、发布、工作区隔离、重命名、回滚和删除；测试使用独立本机服务，
B3当时未验实际wheel；C3已在全新Python3.11/3.12环境验实际0.7.0 wheel/app及生产入口，见C3节；Docker镜像构建及现有部署升级仍未验收。

## 能力分层与 CQ 只读验证（C1）

- 概念覆盖、静态执行准备、实际验证证据独立展示。旧CQ `Status/Trace` 和 `cqAnswerRate`
  仍是关键词覆盖估计，不是执行成功率；指标口径和概念关系不等于已接事实执行器。
- `GET /domains/:id/capabilities?source=workspace|published&versionId=...` 只读本地元数据，
  不取业务行、不探测源、不解密凭据、不试运行行动；缺结构为unconfirmed，主键身份独立判断。
  关系事实与未绑定指标执行器明确unsupported。建模助手只取得静态报告，无CQ执行工具。
  C1当时对未固定schema的DB读取保守阻断；C2以显式目标契约替代，见下节。
  没有契约的旧DB发布版仍不能借当前结构自动获得执行能力。
- CQ `verificationSpec` 为format1/object_query：同域objectId，最多8个属性ID等值过滤，
  字符串标量最多256字符，limit1–50；断言仅non_empty、column_present、sample_min_rows。
  不支持自由SQL、自然语言自动执行、聚合总量、全记录或时间窗结论。敏感/脱敏属性不得过滤，
  敏感列断言也保守拒绝；凭据型/不安全值、未知字段和非法引用保存时拒绝。
- fork/fork-sqlite `000024` 添加规格和仅元数据验证表。规格随发布/回滚/域包/Schema传播，
  运行证据不进入快照或发布hash；旧CQ不自动配置、不自动验证。
- `POST /cqs/:id/verify` 要求当前域editor，固定最新完整发布版，绝不套用工作区新规格。
  复用QueryPublishedView稳定连接、实时授权与脱敏，只读源调用预算10秒，取消传递到API/OAuth/SQL。
  源handle禁止未带context的版本探测；API拒绝重定向、响应1MiB上限，源查询日志不写SQL/参数。
- 仅记录版本/规格/依赖摘要、时间、样本数量、断言和安全原因码，不记录业务行、SQL、过滤值或原始源错误。
  passed/assertion_failed/source_error分开；unsupported/blocked不是业务断言失败。
  API为有界前N项样本再过滤，列存在来自实际观察字段；任何样本结果都不是总体统计。
- 运行中换版、CQ修改、结构/目标/状态/有效敏感策略变化使结果stale；当前撤权则不返回结果。
  `GET /cqs/:id/validation-runs?limit=20&offset=0` 要求当前viewer，最多50条一页、offset上限10000。
  历史适用性动态比较发布版、规格/问题定义和依赖，凭据轮换不使证据过期。历史通过只是当次观察。
- 工作台显式点击并确认“发布模型/实时取数”，在途禁重复提交；没有定时、批量或助手自动验证。

本批仅使用临时SQLite、本机HTTP fake与隔离源fixture；不部署，不操作真实业务源，不提交或推送。

## DB 读取目标固定（C2）

- `PublishedBinding.dbReadTarget` format1记录明确schema/table和连接ID/endpoint/schema/table摘要；
  `dbReadError`为安全不可执行原因，不包含源错误、凭据或业务行。不改既有connectionTargetHash语义。
- 发布只使用本地结构快照：三段式绑定必须唯一解析裸表名且schema明确、列存在；
  PostgreSQL/SQLServer的database不当schema，不猜public/dbo。MySQL及MariaDB/TiDB/OceanBase/Doris、
  ClickHouse要求schema等于配置database。失败只禁用相关读取并给发布警告，不外呼或自动改映射。
- 旧format2定义仍可读、可回滚；缺目标的旧DB发布读取必须重新发布，绝不补当前结构。
  新字段未知、重复/大小写别名、显式null、版本/摘要非法拒绝；可选字段缺失仍省略，保留旧hash兼容。
- 共享工作区读取每请求解析一次；发布读取只用固定目标。SQL逐组件引用schema/table/列，
  WHERE参数绑定、排序确定，SQLServer使用TOP，其他受支持DB使用LIMIT，最多50行。
  标识符只接受既有ASCII字母/数字/_/$，拒绝而非删除字符修复。源账号仍应配置只读最小权限。
- opener返回后派发前、源返回后均按稳定连接ID复核endpoint/停用/精确schema-table及列证据；
  新增其他schema同名表不会重定向既有契约，固定目标缺失/重复证据/列缺失拒绝且不重试其他目标。
  既有授权/脱敏/context取消及静默源日志保护保留。凭据轮换和连接显示改名不改变固定目标。
- 能力报告使用同一helper，CQ仍复用QueryPublishedView；静态ready不是源验证成功。
  结构依赖变化使旧CQ证据待复核，即使固定目标本身仍可读取。
- FieldPicker和对象表导入展示schema/table并阻止跨schema同名/重复证据误选，继续三段式绑定；
  不引入四段式或持久schema选择器，不自动重写用户现有绑定。picker只增加安全dbType元数据。

本批不改变B2行动执行/配置，不全面迁移独立实例浏览/实例图及live-sample其他SQL路径；
API/KB/DuckDB不受新DB目标契约门禁影响。SQLmock与SQLite附加命名空间只验证生成/边界，
不冒充真实PostgreSQL/MySQL/SQLServer/ClickHouse驱动联调。本批无新增关系表迁移、无部署或提交。

**测试边界事件：** C2首次完整回归暴露旧mask_guard测试无隔离门禁，已成功连接本机MySQL并尝试删建
`ontology_mask_test`、建表/插入及退出清理；SQL错误被旧测试忽略，不能确认每条成功，也不能声称全程零真实库操作。
现已完全改为本地sqlmock，新增字面MySQL DSN隔离门禁静态检查；未进一步探测/恢复测试库。
详情与最终重跑结果见 `todo/weknora/2026-11-04-ontology-delivery.md` C2节。

## 实际装配与预算保护（C3）

- `ONTOLOGY_ENGINE_API_KEY`经Config注入普通/隔离引擎请求的X-API-Key，JSON不展示该字段；
  客户端拒绝所有重定向并安全化HTTP/transport/decoder错误，不回显响应正文、凭据或模型。
  overlay将同一Key注入Semantica，默认`ONTOLOGY_ENGINE_ALLOW_ANONYMOUS=false`；
  升级需配置Key，或在明确隔离演示时显式开启匿名，不再默认放行。未配置且匿名禁用时保护路由拒绝访问。
- DB读取单值编码预算256KiB、累计2MiB、最多50行防御上限；原始二进制值先检查再复制为string，
  未知driver自定义类型不执行格式化方法，超限返回nil而非部分成功，CQ只记录安全source_error。
  预算不保证源扫描成本或driver内部预取内存有界，源账号仍应最小权限。
- `tests/test_real_wheel.py`及`real_wheel_acceptance.py`在全新环境安装实际Semantica0.7.0 wheel，
  验证真实upstream lifespan/session/routes/auth/info，原session哨兵未被替换、生产入口三次启动保持fence。
  Python3.11/3.12最终各55tests通过，Go实际wheel协议生命周期也通过；不是fake upstream，也不是Docker镜像验收。
  初期3.11查询响应字段异常原因未证实，增加响应诊断后单项和全量通过，不能报告为已定位修复。
- 真实PG、其他数据库阻塞与浏览器实测范围/结果见交付台账C3节。专用浏览器fixture仅测试构建可用，
  不增加生产身份旁路或测试控制路由；不验证生产SSO/JWT。禁止把子组件渲染当父工作台验收。

## 文件结构（与 internal/semantic 同款扁平包）

| 文件 | 职责 |
|---|---|
| module.go | Config/LoadConfig（ONTOLOGY_* env）、Register(v1, db, viewer/contributor/admin)、Default()/Enabled()、newID |
| types.go | GORM 模型（ontology_* 14 表）、状态常量、审计动作常量 |
| repo.go | gorm 数据访问（继承宿主作用域）、版本读取净化、模块审计写入 |
| service.go | Engine 业务编排：域/对象/关系/行动/词表/约束/CQ/授权 CRUD、变更日志、引擎投影 |
| versioning.go / version_hash.go | 发布/回滚事务、快照/属性回放、历史兼容、行动凭据保护与规范化摘要 |
| published_snapshot.go | format=2 定义集合、稳定连接绑定、不可执行绑定警告及定义回滚 |
| published_view.go / published_search.go | 本轮不可变发布视图、实时授权/连接/脱敏、同版关键词/语义搜索 |
| projection_types.go / published_projection.go | 持久投影意图、generation/attempt栅栏、回执确认与重试/启动恢复 |
| published_rdf.go / sparql.go | 纯发布快照RDF、受限单域查询及版本缓存 |
| action_contract.go / action_contract_types.go | 行动定义与参数冻结、目标/风险摘要、独立live身份与凭据守卫 |
| action_run_lifecycle.go / action_run_view.go | run原子状态领取、结果分类、域过滤列表、脱敏详情及按单预览 |
| action_contract_exec.go | 冻结API/MCP/rules执行器，最终guard、明确副作用边界与单行事务 |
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
| 本体投影 | POST /api/ontology/load {content(TTL), format:"ttl", name} | 提交后 best-effort；响应/审计 `projected=false` 并记录日志 |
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
两线合并时无缝拼接。语义模型的 `semantic_actions` 已由 000026 删除——
行动执行归本模块，语义模型只保留读侧。

## RBAC

读=viewer、草稿变更=contributor、发布/删除/授权/审计=admin（与 semantic 一致）。
域级授权矩阵（ontology_grants：用户组/用户 × owner/editor/viewer）叠加在平台
角色之上：业务用户按 grant 角色降权，未授权域在域列表锁定灰显（渐进披露落点，
§5.4.1）。用户组授权的组来源在批次 9 接入 WeKnora 用户组体系。
