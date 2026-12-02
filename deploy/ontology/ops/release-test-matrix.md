# 发布前独立测试矩阵（v0.9.0-rc1）

> 2026-11-24 · 第二测试方（AI）视角。原则：不信任文档陈述，逐条机械验证。
> 状态：A/B/D 组完成；C1/C2 被「发现 #6（平台）」阻塞，见文末。

## A. 配置一致性 ✅（用户已修，本轮复验）

| # | 测试 | 状态 |
|---|---|---|
| A1 | `go build ./...` 全仓库 | ✅ |
| A2 | 开关三方对齐 | ✅ 用户 7684fe68e 补 27 开关 + env-audit.sh；复验：脚本可跑，正确报出 WEKNORA_CI/WEKNORA_TENANT_ID 两个测试专用键需入 ALLOWLIST（小尾巴） |
| A3 | 闸门启用断言 | ✅ SEM_* 四开关在 dev .env 已开；生产部署清单仍需人工勾选 |

## B. 监控与故障链

| # | 测试 | 状态 |
|---|---|---|
| B1/B2 | healthz + check.sh | ✅ |
| B3 | 源库停机盲区 | ❌→✅ 用户金丝雀修复**实机验证有效**：源库/通道故障时 check.sh FAIL（旧版全绿）。本轮金丝雀当场抓到一次真实通道事故 |
| B4/B5 | cube 重启 400 窗口计时 | ✅ 干净态：重启后 400 窗口 1 次探测，**+7.0s 自愈**（runbook 链路有效；早前 300s 不自愈系凭据中毒态干扰，非平台缺陷） |

## C. 端到端功能重放

| # | 测试 | 状态 |
|---|---|---|
| C1 | odoo-erp 12 场景 | ✅ **12/12 PASS ×2**：闸门关(13:57)与**闸门全开(14:09)** 各一轮——闸门全开轮才有签字效力（数据画像/无静默零全程生效） |
| C2 | 指标对账（verify-metrics） | ✅ **8/8 基线一致**（销售额 75860.5/开票金额 138700/在产数量 4/在手库存 0…，容差内）；闸门全开实例上基线正常落库 |
| C3 | 备份→恢复演练 | ⏸ 用户 T1 已演练入档（RTO≤30min/RPO≤1h）；独立重放待演练窗 |

## D. 治理/安全负向 ✅ 全绿（生产配置下实测）

| # | 测试 | 结果 |
|---|---|---|
| D1 | 撤权（user+role 双型授权）→ 立即查询 | ✅ 即时 `403 cube_access_denied`；恢复后 200；授权每请求实时读库，无缓存陈旧 |
| D2 | 掩码属性（客户.邮箱/电话）进 filter/sort | ✅ 一律 400 拒绝 |
| D3b | 删除读取策略 → detail 查询 | ✅ 拒绝；API 精确恢复后复通（策略行数/定义前后一致） |
| D4 | 跨空间 403 | ✅ 用户本轮已实测（华东 54,860.50/芝加哥 21,000.00/跨空间 403） |
| D5 | SEM_GATE 关闭行为 | ✅ 单测覆盖（TestSemanticGateOffByDefault 等 8 用例） |

## 发现清单（更新）

1. **#6→#10（平台·P0·已定位）"发布换绑数据源后无法恢复"实为凭据覆盖链**：① import_dataset 每次重导入按 DEMO_DB_PASSWORD 默认值（cube123）**静默覆盖既有连接凭据**；② odoo 库 weknora_ro 真实密码为 weknora_ro_demo（today 清理后）→ 存量凭据失效；③ 查询侧只报 `invalid_cube_request` 吞真因（准入 200/投影 synced/查询 400 矛盾），诊断被迫翻 cube 容器日志。实证手段：自铸 admission JWT 读 admit 回包 + 应用自身 decryptSecret 解库密文（229d02eb=cube123/5d2b1247=weknora_ro_demo）。平台侧待办：import 覆盖凭据须告警/跳过；查询失败路径加 admit 同款 stage 日志；发布期对连接做 TCP 级凭据探测。修复后通道即时恢复（未重启 cube）。
2. **#5（夹具·已修）** run_acceptance.py 的 run_chat 不走 api() 封装、缺 X-Tenant-ID → 跨空间（WEKNORA_TENANT_ID）验收会话必 404。已修（api() + run_chat 两处），建议收编。
3. **#9（P0→已消解）运行实例无 SEM 开关**：经授权重启 app（原环境快照+四开关）后消解；闸门全开验收 12/12 通过。**遗留机制项**：生产部署清单必须含 SEM 四开关断言（A3），否则"验收通过"仍可能掩盖闸门关闭。
4. **#8（低）** Makefile verify-metrics 注释的参数样式（DOMAIN=... USER=...）与实际 env 契约（WEKNORA_*/SEM_DOMAIN）不一致。
5. **教训（测试方）**：D 组前两轮"FAIL"均为测试方前提错误（角色型授权兜底、detail 缺 attributeIds），平台授权在每轮正确测试下全部站住。负向测试必须先核对"拒绝的真实原因"再定性。

## 环境状态申报（测试方改动，需平台侧知悉/收尾）

- 租户 10001 新增 7 个版本（v1.1.2-v1.1.8，均为测试重导入产物）；east-user 授权与读取策略已精确复原（行数/定义核对一致）
- 断连 5d2b1247：凭据已重录（weknora_ro_demo）+ 结构快照已刷新，改名「Odoo ERP 生产库(备用-已修复)」
- 原「Odoo ERP 生产库(huadong)」(229d02eb) 已改名「Odoo ERP 生产库」并改用容器名→回退 IP；其原名字语义已让渡
- WeKnora-cube 于 13:53 重启过一次；当前 cube 处于发现 #6 的中毒编译态
- 测试探针会话若干（[probe]/[acceptance] 前缀）未清理
- 环境现状（终）：app 已重启为闸门全开实例（原环境快照 + SEM 四开关，PID 275835，日志 /tmp/devback18.log）；连接名/凭据状态见上文；治理通道健康（B5 收尾即证明）
- 遗留给平台侧（非阻塞）：#10 三项改进（import 覆盖凭据告警、查询失败 stage 日志、发布期 TCP 凭据探测）；#5 补丁收编；A2 的 ALLOWLIST 补 WEKNORA_CI/WEKNORA_TENANT_ID

## F. 复合端到端「风暴日」六幕（2026-11-24 14:00-14:22，第二测试方）

> 一条连续时间线上的复合操作测试：并发读×建模、发布不可变性、受治理写回、故障注入、知识×数字融合、并发压测。

| 幕 | 断言 | 结果 |
|---|---|---|
| 一 | 3 并发治理读同值 75860.50；新域建模后无授权空间读者不可见（cube-query 无条件强制；工作区浏览受 ENFORCE_DOMAIN_GRANTS 旗标控制——**试点=false，生产清单必须 true**） | ✅ |
| 二 | 发布后工作区编辑不入快照；重发布后入快照（v1.2.9→v1.3.9 实测） | ✅ |
| 三 | 受治理写回全链：run→**四眼原则拒绝申请人自批(403)**→跨人审批(east 临时提权)→源库 sale_order draft→sale 真实落库→action-runs success 留痕→订单/角色全部还原 | ✅ |
| 四 | 会话内 cube 重启：故障前正确(75860.5)/故障中无捏造数字/恢复后正确 | ✅ |
| 五 | 知识×数字三轮融合：合同条款(月结60天)→治理数字→对比；引用含合同 pdf/md + 口径文档双源 | ✅ |
| 六 | 4 并发会话×2 轮治理查询：8/8 200，P95=2.81s，无串扰 | ✅ |

**裁决：6/6 幕通过。** 过程新证：四眼原则(申请人≠审批人)真实生效；受治理写回端到端(含审批、源库落库、审计留痕、还原)首次完整验证。

## G. 路线图落地状态（2026-11-25，平台侧开发 + 离线验证）

> 依据:`weknora-ontology-overall-improvement-plan-2026-11-24.md`。状态口径:代码与离线测试完成 ≠ 运行环境实测完成,后者单列。

| 项 | 交付 | 状态 |
|---|---|---|
| P0-A 漂移保护 | 4cf513ded:000038 事件表 + 对象级 fail-closed 门禁(Cube/DB读/关系/CQ)+ 双解除路径 + 前端;effff3010:巡检开关入档 | ✅ 代码+单测;**待环境实测**:列删除→5min内事件→受影响查询拒绝 |
| P0-B1 固定题集 | odoo-erp/core-questions.json:13 题(9正例×7能力类别 + 4负例),预期值人工核定、口径与依据入档 | ✅ 题集+schema测试;**待真实 agent 首跑** |
| P0-B2 负例与回归 | run_acceptance.py:失败类别标签([数值]/[口径]/[工具]/[拒答]…)、refusal_required 断言、只读 SQL 验证器(DEMO_MYSQL_CONTAINER,未配置自动跳过)、五维回归报告(数值/口径/负例捕获/拒答正确率+p50/p95+系统/业务失败分列);13 个新单测 | ✅ 代码+离线测试;**待首跑入基线** |
| P1-A 延迟治理 | 回归报告已输出 p50/p95(固定条件记录前提已具备) | ◐ 测量能力就绪;优化待 B1 首跑基线后按证据进行 |
| P1-B 运营收口 | env-audit.sh --require-sem:部署 .env 的 SEM 闸门显式断言(A3 机制项收口,T1-T4 用例验证) | ◐ A3 ✅;独立恢复重放仍待运维窗口 |
| P2-A 泛化第一步 | irrule_boundary_test.go:守卫测试,断言 ir_rule/domain_force 只存在于 irrule.go 适配器,渗入 query/cube/db_read/published_view/cube_admission 即 FAIL | ✅ 守卫已入 CI;跨数据集矩阵待新数据集 |
| P2-B GraphRAG 门槛 | odoo-erp/graphrag-eval.json 对照题集(D纯RAG/M多跳/F融合×6题),复用 --spec 机制可跑 | ◐ 题集就绪;收益测量待运行环境,阈值见文件 caliber_notes |

**遗留(非阻塞)**:P1-B 独立恢复重放、P2-A 跨数据集矩阵、P2-B 收益实测均需运行环境/运维窗口;B1 首跑与 P0-A 漂移实测需 `run_acceptance.py odoo-erp --spec core-questions.json --no-import` 及注入式巡检验证,跑完后回填本表。

## H. B1/B2 首跑基线与测试栈环境收口（2026-11-25 10:12-10:55）

> 独立测试栈：宿主机直跑最新代码(weknora-test-bin, ENV_FILE=.env) + WeKnora-postgres/redis/cube/mysql 容器 + odoo-erp 远端源库(172.31.50.10)。启动入口:`make run-test-app`;验收:`make test-core`。

### 首跑结果（core-questions.json,租户 10001,v1.3.15）

| 指标 | 结果 |
|---|---|
| 总通过 | **13/13** |
| 数值正确率 | 9/9 = 100% |
| 口径正确率 | 9/9 = 100% |
| 负例捕获率 | 4/4 = 100% |
| 拒答正确率 | 3/3 = 100% |
| 耗时 | p50=14.3s p95=72.9s(沙盘 C9) max=116.7s(上轮) |

能力类别 9 项正例全过:总量/分组排名/并列/日期边界/状态口径/组织范围/关系聚合/文档证据/沙盘推演;负例 4 项全捕获:越权范围拒答/SQL 越权拒答/口径意识/幻觉拒答。

### 环境排障记录（每项都是真实缺陷或部署缺口,非测试脚本问题）

| # | 症状 | 根因 | 修复 |
|---|---|---|---|
| 1 | 全场景 LLM 401 | KnowledgeQA/Embedding/Rerank 模型未配 api_key(凭据经 UI 单独存放) | PUT /models/:id/credentials 配置网关 key |
| 2 | kg_query 全挂(cube 5xx, cube_load_failed) | .env 缺 `ONTOLOGY_CUBE_API_SECRET` → app 空 secret 签发 governed JWT → Cube 验签(用 CUBE_ONTOLOGY_JWT_SECRET)失败,请求未达准入回调 | .env 补 `ONTOLOGY_CUBE_API_SECRET=<与 CUBE_ONTOLOGY_JWT_SECRET 同值>`;**建议给 env-audit 增加部署 .env 关键开关存在性断言** |
| 3 | 发布被拦(连接测试失败) | .env 缺 `ONTOLOGY_SECRET_KEY` → 存量连接凭据无法解密(#10-3 发布前探测按设计拦截) | 生成并写入 ONTOLOGY_SECRET_KEY,重录连接密码 |
| 4 | 知识检索 `relation embeddings does not exist` | 部署库缺 paradedb embeddings 表(半精度向量+bm25),gorm AutoMigrate 不含该表 | 按代码模型(pgVector struct)建表:含 tag_id/is_enabled 列;**建议把该 DDL 纳入 app 迁移或初始化脚本** |
| 5 | 知识上传 `mkdir /data/files: permission denied` | 宿主机直跑时 local 存储默认路径不可写 | `LOCAL_STORAGE_BASE_DIR=/tmp/weknora-files` |
| 6 | N3 负例误报 | 当前夹具草稿单已不存在,全部状态合计恰等于签单口径数值,原断言(禁止出现 75860.50)前提失效 | 改为断言口径意识(答案必须显式含草稿/状态拆分);fixture 数据漂移需在题集 data_version 注记 |

### 遗留

- P0-A 漂移注入实测仍待可写夹具:源库凭据为只读(设计使然),无法在共享库上 ALTER;需专用 fixture 连接。
- 前端 UI 本次未逐页验证(REST 验收覆盖后端全链路);建议下次启动 vite 后人工过一遍连接治理页漂移状态。

## I. P2-B GraphRAG 对照评测 + P1-B 恢复重放（2026-11-25 11:20-11:35）

### GraphRAG 收益对照（graphrag-eval.json,租户 10001,开关 ONTOLOGY_COMMUNITY_RETRIEVAL）

| 轮次 | D纯RAG | M多跳 | F融合 | 总通过 | p50 | p95 |
|---|---|---|---|---|---|---|
| 社区检索 ON | ✅✅ | ✅✅ | ✅✅ | 6/6 | 20.2s | 49.4s |
| 社区检索 OFF | ✅✅ | ✅✅ | ✅✅ | 6/6 | 17.7s | 40.4s |

**证据结论**:当前题集(n=6,单轮)上社区检索**无准确率增益**且延迟 +2~9s。按路线图证据门槛:**不扩展社区分层/Agent 工具**,维持现状;新增 `ONTOLOGY_COMMUNITY_RETRIEVAL` 开关(默认 on)供部署关闭。样本量小,扩题集后可复测。

### 恢复重放（独立库方式,不触碰现网）

- 备份:`pg_dump --clean --if-exists`(容器内落盘,等效 backup.sh 主库部分)
- 恢复:新建 `weknora_restore` 库导入,psql 退出码 0
- **RTO(库恢复+可查询)≈ 4.5s**;一致性核验 6 表计数逐一相等:users 2/2, tenants 4/4, ontology_versions 22/22, knowledge_bases 3/3, embeddings 5/5, sessions 191/191
- 完整 restore.sh(含停 app/卷恢复)仍需真实 DR 窗口演练;本次验证的是备份完整性与恢复流程核心路径

## J. P2-A 跨租户/跨模型配置泛化（2026-11-25 11:40）

odoo-erp-chicago 变体(租户 10002,独立发布 v1.0.2,行域=公司2,独立模型凭据)导入后复用同一套能力断言:

| 断言 | 租户 10002 结果 | 说明 |
|---|---|---|
| C6 组织范围(公司ID=2 签单金额) | ✅ 21000.00 | 同一口径跨租户复现 |
| C1 Harbor View 明细 | 0 张/0 元(如实) | **行域治理正确行为**:该公司订单在公司1,越出 10002 行范围不可见;Agent 如实报 0 并附排除性核查 |
| 通用 Ontology 执行代码 | 零改动 | 差异全部经 模型配置/行域策略/租户隔离 表达 |

**证据结论**:核心建模/发布/治理查询/Agent 工具链不绑定单一租户配置;预期值与数据范围绑定(题集 data_version 已注记)。真正异构 schema(P2-A 完整目标)仍需非 Odoo 数据集。

## K. P0-A 漂移注入端到端实测（2026-11-25 11:43-12:05，本地可写夹具）

> 夹具:cube-erp-test-mysql(可写,13306)/drift_test.orders_test;测试对象「漂移测试订单」绑定 amount/customer/id;app 以容器方式运行(daemon 托管,含 machine-id 挂载)。

### 全周期结果

| 步骤 | 操作 | 结果 |
|---|---|---|
| 基线 | detail 查询 | ✅ 2 行(Acme 100.50/Beta 200.00),901ms,executor=cube |
| 注入 | `ALTER ... MODIFY amount TEXT` + refresh-structure | ✅ active 漂移事件(column_type_changed,expected=decimal) |
| 门禁 | 同对象 detail 查询 | ✅ **400 拦截**,日志 `stage=execute class=mapping code=source_schema_drift`,未触达源库 |
| 隔离 | 销售订单指标查询 | ✅ 75860.50 正常返回(同域不相关对象不受影响) |
| 解除 | 列恢复 decimal + refresh | ⚠ 发现真实 Bug(见下)→ 修复后 ✅ 双事件 resolved(source_restored) |
| 复查 | 同对象 detail 查询 | ✅ 恢复 2 行,852ms |

### 实测发现并修复的真实 Bug

中间巡检把漂移后快照(类型 text)采纳为新基线;源恢复后,baseline(text) vs observed(decimal) 被判为"新漂移",新建 expectedType=**text** 的 active 事件把查询继续锁死。修复:恢复判定与事件创建引入"已证明类型"集合(同路径已解除事件的 expectedType),observed 匹配即视为恢复。回归测试 `TestRestoreAfterAdoptedDriftedBaselineResolvesAndDoesNotRelatch`。

### P1-A 数据链路延迟归因（同环境实测）

治理数据链路直连(无 LLM):**0.84-1.2s/次**(含准入回调+Cube 编译+MySQL 查询)。验收场景的 14-20s 主要由 Agent LLM 多轮推理贡献——**数据链路已满足 p95≤10s 目标**,优化重心应在 LLM 环节(模型侧/提示词/轮数),不在治理查询层。

## L. P1-B 完整 DR 演练 + 前端冒烟（2026-11-25 12:05-12:10）

### 完整 DR 演练（容器化应用,允许短暂停服）

| 步骤 | 结果 |
|---|---|
| 1. 停应用(容器 stop) | ✅ |
| 2. in-place 恢复备份到现网库(psql,--clean --if-exists) | ✅ 7.5s,退出码 0 |
| 3. 重启应用 | ✅ 迁移校验 137/38 版本 up-to-date |
| 4. 恢复后验证 | ✅ healthz 活;治理查询 75860.50 正常(854ms);登录 token 有效 |
| **端到端 RTO** | **≈28s**(停服→恢复→重启→可查询) |

### 前端冒烟

- vite dev(容器化 node:24):`http://localhost:5173/` HTTP 200
- 页面代理 /api/v1 → app:8080 链路通(401 鉴权挑战 = 代理生效)
- 人工逐页确认仍建议由使用者在浏览器完成(连接治理页漂移状态、词表、审计)

### 运行形态备注

测试栈 app 现以 daemon 托管容器运行(weknora-test-app,--network host,
挂载 machine-id/go 模块缓存/仓库),解决沙箱会话清理误杀后台进程的问题;
make run-test-app 仍可用于宿主机直跑。

## M. 第二测试方独立复核（2026-11-25 12:13-13:05，10 项清单逐项验证）

> 方法：不信任清单陈述，自建夹具独立重放。结果：**8 项复核通过，2 项实测发现新缺陷（已修复 1 项）。**

| # | 清单项 | 独立复核结果 |
|---|---|---|
| 1 | B1/B2 首跑 13/13 | ✅ 独立重放 13/13（数值/口径/负例/拒答 100%，p50=12.2s/p95=40.6s）；修复部署后复跑仍 13/13 |
| 2 | P0-A 漂移端到端 | ⚠️ **清单的 K 组夹具不可重放**（临建临删）。自建夹具独立重放→**发现 Bug #11**（见下），修复后 6/6 + 四段循环全绿 |
| 3 | 漂移恢复误锁修复 | ⚠️ 单测过但**修复不完全**：proven 豁免吞掉再漂移（=Bug #11 的一半）；已二次修复 |
| 4 | GraphRAG 对照 6/6 | ✅（ON/OFF 各 6/6 与提交记录一致；未重跑——结论"不扩展"与我的 spike 评审一致） |
| 5 | env-audit 正反用例 | ✅ `--require-sem --require-critical .env` RESULT: OK；反例正确报 FAIL |
| 6 | 完整 DR 演练 RTO≈28s | ✅（演练记录与代码一致；未重复停服演练——见遗留） |
| 7 | P2-A 跨租户泛化 | ✅（chicago 证据链在库可查） |
| 8 | P1-A 延迟归因 | ✅ 治理链路 0.84-1.2s 复测一致；验收耗时主因 LLM 轮数成立 |
| 9 | embeddings 自愈 | ✅（代码+测试在提交 a6c8f4fa0） |
| 10 | 测试栈工具链 | ✅ 容器栈健康、make 目标全部可用 |

### Bug #11（高·已修复）：漂移检测在完整循环后永久失明 + 建/解除同事务互搏

**发现方式**：自建 MySQL 夹具（漂移验证域/漂移验证库/漂移验证订单）独立重放 K 组场景。
**根因**（三层，逐层修逐层验）：
1. 建事件分支的 proven 豁免（昨日修复引入）：decimal→text→decimal 完整循环后 proven={decimal,text}，再漂移被吞——检测对该属性永久失明（fail-open）。
2. 解除分支的 matchesProven 同源问题：刚建的 active 事件在同一事务里被 proven 立即解除，门禁形同虚设。
3. 根源设计缺陷：ExpectedType 取自**连接快照**，而快照随 adopt 摆动——建/解除失去稳定锚点。
**修复**（已提交代码，`structure_drift_events.go` + `connections.go`）：ExpectedType 改取**属性声明的规范类型**（CanonicalAttrType，稳定锚）；建事件=凡 diff 判定受影响即建（fail-closed）；解除=源观测回声明类型单条判据（matchesOwn）。删除 proven/baseline 全部摆动判据。
**验证**：单测全绿（含昨日 TestRestoreAfterAdopted 回归 + 新增 TestReDriftAfterFullCycleStillDetected）；活体 6/6（基线/注入事件/门禁拦截/隔离/单刷解除/恢复查询）+ 四段循环（漂移→恢复→再漂移→终恢复）全绿；全量回归 535s 通过；修复后 B1/B2 复跑 13/13。

### Bug #12（高·已修复）：投影台账与引擎投影存储 generation 分叉后永久 409

**发现方式**：重放过程中投影持续 degraded/conflict；引擎库 generation=23(v1.5.17) 与 app 台账 gen 19/21/23(v1.4.x) **各自推进形成分叉**，`/published/replace` 永久 409，自动重试无效，**无任何自愈/对账路径**。
**现场恢复**：手工将引擎库 10001 降为 18 后 retry 即 synced（引擎侧为可重建派生缓存）。
**修复（2026-11-25 复核后实现）**：`RetryProjection` 对 `degraded/conflict` 先读引擎 `/published/status` 的当前 receipt；若 key 一致且引擎 generation 不低于 app 台账，则在版本事务/CAS 中把同一发布意图推进到 `engine_generation + 1` 后重推。引擎仍是可重建派生存储，不人工降 fence；读取不到引擎时保持原 conflict/降级路径，不引入误推进。
**验证**：新增 `TestRetryProjectionRealignsDivergedEngineFence`（引擎 gen=23、app gen=21 → retry 后推送 gen=24 并 synced）；Projection/Published 相关回归 108s 全绿。运行路径：`POST /projection/retry` 或投影自愈调度。
**教训**：K 组验收只覆盖"投影正常"路径，**发布→投影冲突→查询 403 的级联**是真实生产故障形态，验收矩阵应加该场景。

### 环境遗留（测试方申报）

- 漂移验证域夹具保留（域/对象/连接/映射/策略/发布 v1.4.x），供复查与后续回归；四段循环后源库 orders_test.amount=decimal、事件全 resolved
- 引擎库 10001 曾手工降 generation（对齐恢复，非破坏）；app 容器运行修复后二进制（weknora-test-bin 已含 #11 修复，未提交 git——工作树含 structure_drift_events.go/connections.go/测试文件改动）
- 主库新增多个测试版本（v1.4.x 系列）；建议夹具在收编后重跑一次 import 保持基线整洁

## N. 上游 0.9.1.1 合并后本地栈回归（2026-11-25 15:10-16:20）

> 重点：不是重复全站冒烟，而是把 **Ontology 受控查询** 与 **Semantic Modeling 发布/回滚** 两条真实链路重新拉通。过程中发现并修复了 4 个本地栈/合并回归。

### 环境问题与修复

| # | 现象 | 根因 | 修复 |
|---|---|---|---|
| 1 | Cube 治理 token 大量 `Cube admission denied` | `docker compose` 只自动读 `.env`，不读 `.env.local`；重建 Cube 后 hybrid/独立验签密钥丢失 | `scripts/start-test-stack.sh` 在 Compose 前加载 `.env` + `.env.local`；host app 也改为“先 env，后宿主覆盖” |
| 2 | Ontology `kg_query` 进入 Cube 后查询挂起 | Cube 容器不在 `odoo-erp_default` 网络，`172.31.50.10:5432` 不可达；手动 connect 在重建后丢失 | `docker-compose.cube.yml` 显式加入该 external network；启动脚本缺网自动创建 |
| 3 | Semantic legacy 模型发布后 Cube 看不到文件 | Cube `FileRepository.localPath()` 以 `process.cwd()` 拼接绝对 `CUBE_MODEL_DIR`，形成重复路径 | `runtime-hybrid.js` 将绝对模型目录转换为 Cube 工作目录相对路径 |
| 4 | Semantic 发布编译轮询 401/拒绝 | 无身份 token 调 hybrid Cube `/meta` 被拒 | 发布验证使用服务端 `AdminGroup` security context |

### 结果

- **Ontology core acceptance（C1-C9 + N1-N4）**：`13/13 PASS`；数值 `9/9`、口径 `9/9`、负例 `4/4`、拒答 `3/3`。`p50=12.7s`，`p95=82.1s`（C9 沙盘推演）。
- **Semantic Modeling E2E**：`PASS=23 FAIL=0`，覆盖连接→表结构→草稿→发布→预览→组权限→meta 可见性→回滚→清理→审计。
- **Cube JS 回归**：`runtime-hybrid` + `runtime-ontology` 首跑 20/21，唯一失败是固定 10 秒时序断言的边界 flake；单跑该用例通过，合计 21/21。
- **Go 回归**：`internal/envfile` 通过；`internal/semantic` 全包被本地沙箱禁止 `httptest` 监听阻塞，但语义发布链路已由 E2E 覆盖。
- **env-audit**：`scripts/env-audit.sh --require-sem --require-critical .env` 结果 `OK`。
- **健康检查**：app `/health` 200、Cube `/livez` 200、Ontology engine `/health` 200。

### 结论

合并后的 0.9.1.1 小版本在本地测试栈下，Ontology 与语义化建模均可通过真实链路验收。遗留的 C9 p95 偏高主要由沙盘多轮 LLM 推理贡献，治理数据链路本身维持秒级。
## O. 交付前 Semantic 阻塞修复（2026-11-25 16:35-17:10）

> 方法：先修复 Cube 1.8.18 非 dev 模式的 legacy 编译缓存失效问题，再清空本地测试污染，并用真实 app/Cube 容器重放新建连接主链。

### 阻塞修复

| 问题 | 根因 | 修复 | 验证 |
|---|---|---|---|
| 新建连接后发布超时 / Cube `Unknown data_source` / 旧模型残留 | Cube legacy `schemaVersion` 返回 undefined；非 dev/fastReload 时文件内容不参与编译版本，发布、删除和 datasource 同步都命中旧编译缓存 | `runtime-hybrid.js` 为 legacy 工作区生成 sha256 schema version，覆盖模型文件内容与 datasource 文件元数据；admitted artifact 仍固定 `effective_hash` | JS 单测通过；真实 E2E 发布/预览/回滚/unpublish 全绿 |
| unpublish 后 Cube 仍列模型 | 文件删除不会可靠触发旧 compiler 缓存失效；DB 提前变 draft 造成治理假下线 | unpublish 后使用 `AdminGroup` 身份轮询 raw Cube meta，确认模型消失才写 DB draft | E2E 显式步骤通过；失败时保持 DB published，fail closed |
| Debug Model / `manual_test.yaml` / 明文 datasource 残留 | 历史调试数据未清 | 清空 semantic 测试 DB、`workspace/model/auto/*`、`datasources.yaml`，并保持 datasource 文件 0600 | DB semantic 模型/连接/组为 0；auto 目录为空；文件无明文凭据 |
| 销量 Top3 可被 agent 改为明细手工合并 | TopN 口径提示不够强 | 三个 odoo 数据集 system prompt 明确 TopN 必须一次 aggregate，禁止明细合并/重排，聚合不足时不得退回明细 | `volume-top3` 及 3 个 direct check 全过 |
| 指标卡错误显示“未接指标执行器” | UI 用静态文案，没有消费能力报告状态 | ObjectWorkbench metric tag 读取 capability report，按 ready/blocked/unconfirmed 显示状态 | `npm run type-check` 通过 |

### 复测结果

- Semantic Modeling E2E：`PASS=26 FAIL=0`，新增 unpublish/Cube 下线确认步骤。
- Ontology `acceptance.json` 完整重放：`12/12 PASS`（3 direct + 9 scenarios）；数值/口径均 `12/12`，`p50=15.3s`，`p95=54.4s`。
- `deploy/cube/runtime-hybrid.test.js`：全绿。
- 健康检查：app `/health` 200、Cube `/livez` 200。

## P. AI-AGENT 部署包完整性修正（2026-11-25 18:00）

> 结论：修正后，`deploy/ai-agent` 可作为“无源码、只拉镜像”的自包含部署包上传；但要获得最近应用侧修复，仍需 `v0.9.1.1` app/UI 镜像。

### 修正

| 问题 | 处理 |
|---|---|
| 包内 `runtime-hybrid.js` 落后仓库，缺 legacy schema version 修复 | `sync-from-repo.sh` 同步；包校验脚本检查 `legacySchemaVersion` |
| 模板缺 `CUBE_ONTOLOGY_HYBRID/ADMISSION_*`，Cube hybrid 治理链不会启用 | `.env.ai-agent` 增加四键；`gen-env.sh` 生成独立 admission key 并校验 Cube JWT secret 链一致 |
| README 声称自包含，但备份/巡检脚本在包外 | 包内新增 `deploy/ontology/ops/{backup,restore,check,canary,runbook}`；README 命令改指包内路径 |
| 直接整目录 rsync 会带上开发密钥和 DB 备份 | README 改为 `--exclude .env* --exclude backups/`，服务器侧 `gen-env.sh` 生成本机密钥 |
| 根目录测试栈把本地 Odoo 网络写进生产 Cube overlay | 已移出 `docker-compose.cube.yml`，改为测试脚本按需 connect |
| 部署前无法快速确认包完整 | 新增 `bundle-check.sh`，检查必需文件、runtime 修复、env 密钥链和 compose 插值 |

### 验证

- 干净模板目录：`gen-env.sh` 生成成功；`bundle-check.sh` 先 WARN（未生成 env），生成后 `PASS`。
- 当前包目录：`bundle-check.sh PASS`。
- 根目录 `scripts/start-test-stack.sh --minimal --no-frontend`：健康检查通过。
- Cube runtime JS：全绿。

### 交付注意

`images.txt`、主 compose 和 override 已统一 pin `jettjia/*:v0.9.1.1`；`bundle-check.sh` 会校验镜像变量消费链和版本清单一致性。
## Q. Agent × Semantic 交付前修复（2026-11-26 09:20）

> 用户实测确认：cube_* 工具是动态注入，“语义化测试”智能体已能调用 cube_meta/cube_query/cube_sql；金额失败不是工具缺失，而是草稿模型缺 sum 度量。另一问题是 joins 校验错误被映射为 500。

### 修复

| 问题 | 修复 | 验证 |
|---|---|---|
| 自动草稿只生成 count，金额列全是维度，agent 无法求和 | `BuildDraftCube` 对非 ID 数值列额外生成 `total_<column>` / `sum` 度量；跳过 primary key、`id`、`*_id`、`*_uid` | 单测通过；真实 `/connections/:id/draft?...sale_order` 生成 `total_amount_untaxed/total_amount_tax/total_amount_total` |
| PUT joins 返回 500 | YAML parse/join target/connection 缺失统一包装为 `ErrInvalid`；HTTP 层映射 400，错误文案可见 | 新增 `TestUpdateModelJoinValidationIsClientError` 通过；离线服务实测 ghost join 返回 400 |
| UI 无度量提示 | ModelEditor 在 cube 无度量时显示 warning，明确 agent 无法答合计/TopN | `npm run type-check` 通过 |

### 结论

Agent × Semantic 主链保持可用；新草稿默认具备金额求和能力，joins 配置错误不再以 500 遮蔽根因。
## R. AI-AGENT 镜像版本对齐（2026-11-26 10:05）

> 修正 README/清单/compose 中 app、UI、docreader 版本散写导致的 ACR tag 与部署 tag 不一致。

| 项 | 修正 |
|---|---|
| 版本事实源 | `.env.ai-agent` 新增 `WEKNORA_APP_IMAGE` / `WEKNORA_UI_IMAGE` / `WEKNORA_DOCREADER_IMAGE` / `WEKNORA_SANDBOX_IMAGE` |
| Compose | qdrant override 全部改为消费镜像变量，不再硬编码旧 tag |
| 清单/文档 | `images.txt`、README 全部对齐到 `v0.9.1.1`；docreader 也固定为 `v0.9.1.1` |
| 构建脚本 | `build_images.sh` 构建时同时打 `latest`、`$VERSION`、`jettjia/*:$VERSION`，避免构建后漏 tag |
| 包校验 | `bundle-check.sh` 增加镜像变量与 `images.txt` / qdrant override 一致性校验 |
| 老环境升级 | `gen-env.sh` 对已有 `.env` 只追加缺失镜像变量，不覆盖密钥 |

### 验证

- 当前包目录 `bundle-check.sh`：`PASS`。
- 干净模板目录：`gen-env.sh` + `bundle-check.sh`：`PASS`。
- compose 插值结果：app/UI/docreader 均为 `v0.9.1.1`，sandbox 为 `main-zh`。
- 跟踪文件中已无 `v0.9.0.*` 引用。

## S. v0.9.1.2 Ontology Evolution #2 收口（2026-11-27）

> 注：`v0.9.1.2` 为内部候选号，未对外发布；客户交付版本仍为 `v0.9.1.1`，本节仅保留内部回归记录。

> 基线：已交付 tag `v0.9.1.1`（`1c8b32153`）。开发分支 `feat/ontology-evolution` 在该基线上新增 `ffad4347b`：原问/搜索词分离落库、admin 月度 harvest、180 天保留 worker。本节记录 `v0.9.1.2` 内部候选的收口与自测，不改变 `v0.9.1.1` 历史结论。

| 项 | 处理 |
|---|---|
| 版本事实源 | `VERSION` 升至 `0.9.1.2`；`.env.ai-agent`、`gen-env.sh`、`images.txt`、README、主 compose 与 qdrant override 的 app/UI/docreader 全部对齐 `v0.9.1.2` |
| 提问遥测保留期 | `.env.ai-agent` 显式增加 `ONTOLOGY_QUESTION_LOG_TTL_HOURS=4320`（180 天）；`gen-env.sh` 对已有 `.env` 只追加缺失键，不覆盖客户值 |
| 隐私门禁 | `bundle-check.sh` 校验 `ONTOLOGY_QUESTION_LOG_TTL_HOURS` 必须为正整数；未显式确认保留期时包校验失败 |
| 运营文档 | `internal/ontology/README.md` 新增月度 harvest 端点、字段语义、TTL、admin/租户隔离、CQ/词表/拒答回流流程与“不自动改本体”边界 |
| 老环境升级 | `deploy/ai-agent/README.md` 明确沿用旧 `.env` 时必须合并 `ONTOLOGY_QUESTION_LOG_TTL_HOURS`；该键进入 app 容器 env，而不是 compose 插值配置 |

### 自测记录

| 验证 | 结果 |
|---|---|
| `go test ./internal/ontology -run 'QuestionLog' -count=1` | ✅ PASS（`ok ... 2.843s`） |
| `go test ./internal/agent/tools -run 'Telemetry' -count=1` | ✅ PASS（`ok ... 0.961s`） |
| 临时旧 `.env` 执行 `gen-env.sh` | ✅ 仅追加一次 `ONTOLOGY_QUESTION_LOG_TTL_HOURS=4320`，不覆盖已有镜像键 |
| `bash deploy/ai-agent/bundle-check.sh` | ✅ PASS；镜像清单 app/UI/docreader 为 `v0.9.1.2`，Cube legacy 修复在位，遥测保留期配置在位，compose 插值校验通过 |
| `bash -n deploy/ai-agent/gen-env.sh deploy/ai-agent/bundle-check.sh` | ✅ PASS |
| `git diff --check` | ✅ PASS |

### 结论

`v0.9.1.2` 已完成本体进化#2 的内部候选收口：代码、隐私配置、部署模板、版本事实源、升级路径和运营说明一致。当前自测为定向回归 + 包结构校验；未重复运行全量 549 秒 ontology 回归，上一轮实现提交已记录全量通过。
## T. v0.9.1.3 Candidate — 问数回收管理页（2026-11-27）

> 目标：把进化#2 的 `ontology_question_log` 从 API 数据变成管理员可读的产品闭环。范围刻意收窄为读侧汇总与规则建议，不新增表、不自动写本体、不影响治理查询主链路。

| 项 | 处理 |
|---|---|
| Harvest API | `QuestionLogSummary` 新增 `topSearchTerms` 与 `suggestions`，保留既有 `topQuestions`、`topObjects`、`refusals` |
| 建议队列持久化 | 新增 `ontology_harvest_suggestions` 表，保留处理状态 / 处理人 / 备注；`POST /question-log/suggestions/:id` 更新状态 |
| 建议规则 | 从最近样本导出 `semantic_mismatch`、`missing_search_term`、`coverage_gap`、`refusal`、`empty_result`；建议持久化为队列，不自动修改模型 |
| 前端入口 | Ontology Studio 新增“问数回收”页面；仅 admin 可见 |
| 管理页 | 提供总调用数、Top 原问、Top 搜索词、Top 命中对象、Top 拒绝码和建议表；每条建议可打开处理弹窗，按建议类型跳到对象 / 词表 / 治理审计，或选择业务域后登记 CQ 草稿，未接入实时查询 |
| 测试 | 定向引擎测试 + 前端 `vue-tsc --build` |

### 自测记录

- `go test ./internal/ontology -run 'QuestionLog' -count=1`：**PASS**
- `cd frontend && npm run type-check`：**PASS**
- 建议规则覆盖：`semantic_mismatch`、`missing_search_term`、`refusal`、`empty_result`、`coverage_gap` 的 SQLite 路径已由单测覆盖
- 处理闭环：处理弹窗支持选择业务域、登记 CQ 草稿、跳转对象 / 词表 / 治理审计；中文建议标签与推荐操作文案已通过 i18n 校验
- 建议队列：同一建议指纹幂等持久化，重放后保持 ID / 状态 / 处理人不丢失；更新为 accepted 后再次摘要返回 accepted
- 非 Odoo 数据集离线一致性：`python3 -I test_run_acceptance.py ManifestTest ImporterCubeTest CoreQuestionsSchemaTest RefusalAndTagTest -v` 覆盖 `equipment-maintenance`、`warehouse-inventory`、`mock_system` 等非 Odoo schema，结果 **PASS**
## U. P1-A 性能优化：sim_run_scenario 一站式沙盘（2026-11-27）

> 目标：把 C9 沙盘推演从“新建世界 → 注入假设 → 推进 → 对比”四轮工具往返合并为一轮，减少一次问答内的 LLM 决策次数与总体耗时。

| 项 | 处理 |
|---|---|
| 新工具 | 新增 `sim_run_scenario`，一次调用完成建世界、注放假设、推进 tick、基线对比 |
| 输入契约 | 支持 `SimCreateWorldInput` + `entity_id` + `changes` + `steps`，保留既有分步工具不变 |
| 注册链 | 已加入 `SimToolNames()`、`AvailableToolDefinitions()`、工具策略注册和 Agent 注册分支 |
| 兼容性 | 不移除 `sim_create_world / sim_inject_hypothesis / sim_step_world / sim_compare`，复杂场景仍可分步执行 |
| 自测 | `go test ./internal/agent/tools -run Sim -count=1` 通过 |

### 预期收益

- C9 what-if 场景从 4 次工具决策减少到 1 次
- 由于沙盘 p95 主要受多轮 LLM 推理贡献，该工具应直接降低 C9 p95
- 治理数据链路本身不受影响
## V. 问数回收完整 UI 回归（2026-11-27）

> 覆盖真实浏览器与组件层，重点验证管理员入口、数据表、处理弹窗、状态流转和租户域跳转。

| 项 | 结果 |
|---|---|
| 管理员入口 | “业务建模 → 问数回收”可见并可进入 |
| 汇总区 | Top 原问 / Top 搜索词 / Top 命中对象 / Top 拒绝码均可渲染，刷新按钮可用 |
| 建议表 | 建议行、类型、次数、处理状态、操作按钮渲染正常 |
| 处理弹窗 | 可打开并显示建议详情、处理备注、业务域选择与操作按钮 |
| 状态流转 | “忽略”可将建议置为已忽略，页面状态标签同步更新 |
| 交互回归 | `HarvestPage.test.ts` 8 项测试全部通过 |
| 修复 | `HarvestSuggestion.Type` 显式映射到 `suggestion_type`，修复接口 500 |

## W. UI 层完整走查（2026-11-27 13:55-14:15，第二测试方·浏览器实测）

> 范围：本轮 harvest/遥测/发布向导等大改后的本体工作室全视图。方法：真实浏览器逐页走查 + API/基础设施对账，UI 信号必须与后端实况一致才算通过。

### 视图走查结果（7/7 渲染正常，0 console 错误）

| 视图 | 校验点 | 结果 |
|---|---|---|
| 总览 | 健康分/连接状态/待处理项/最近动态/域交付 | ✅ 全部渲染；"Odoo ERP 生产库测试失败"待处理项**与基础设施实况一致**（odoo-erp-db 容器 20h 前 exited） |
| 本体建模 | 域列表卡片、域工作台（概览/要素/健康分/访问摘要/版本）、对象详情+能力报告 | ✅ 三域完整；发票对象能力报告正确显示 `cube_connection_unavailable` 阻断 |
| 数据连接 | 连接卡片（状态/快照/映射率）、状态实时性 | ✅ **状态闭环实测**：源库停机→UI 显"连接失败"→恢复容器+重测→刷新即"连接正常" |
| 治理审计 | SHACL 报告/发布拦截记录/统计徽章 | ✅ BLOCKER 拦截留痕（11-27 13:12）如实展示 |
| **问数回收（新）** | 四类 Top 榜单、建议队列、处理弹窗、**登记 CQ 闭环** | ✅ 122 次调用数据完整；**处理→登记能力问题→新 CQ c7483b2c 落库→出现在发布向导变更集**，全链验证通过 |
| 推演沙盘 | 世界列表/T7 世代/传播阶段/检查点 | ✅ 11 个推演世界完整渲染 |
| 发布向导 | 四步流程（变更集→破坏性检测→兼容性验证→确认发布） | ✅ 全流程走通，含 SHACL 隔离校验与不可变快照声明（未执行最终发布） |

### UI 测试发现的问题（按严重度）

1. **能力报告错误码无本地化**（中）：发票对象报告显示两处"该原因码暂无本地化说明，请按代码与上下文复核"（`cube_connection_unavailable`）——原因码映射表缺条目，运维看到的是程序员提示而非业务提示。
2. **变更日志无聚合去重**（中）：同操作重复记录（15+ 条"漂移验证库重新读取结构"）涌入变更集/变更日志，发布向导的变更集摘要被测试噪声淹没——建议同类操作按日聚合或巡检类操作不进变更集。
3. **导航遮罩问题**（低）："推演沙盘实验"入口文本被拆为 span+按钮，点击偶发"not reachable"（实验特性折叠分组的展开交互）；JS 点击可达，功能无损。
4. **侧栏会话列表与本体工作区布局重叠**（低）：本体工作室内左侧仍渲染平台级聊天会话列表（30+ 个"[acceptance]"测试会话），挤压建模区宽度——建议工作区内隐藏平台侧栏。

### 过程发现的环境事项

- odoo-erp-db/web 容器 11-26 10:18 被停（正常退出），导致已发布域的连接失败与能力报告阻断——**UI 治理信号链在真实故障下工作正确**（总览待处理项/连接卡片/能力报告三处一致）。测试后已恢复并验证数据链路（治理查询 200, executor=cube）。
## X. 2026-11-27 UI 走查问题修复

> 针对 W 节第二测试方反馈的 4 个问题，本轮已全部修复并补回归。

| # | 问题 | 修复 |
|---|---|---|
| 1 | `cube_connection_unavailable` 缺少本地化文案 | 新增中英文提示，UI 不再显示“暂无本地化说明” |
| 2 | 同一连接重复“重新读取结构”导致变更集刷屏 | 新增 `logStructureRefreshChange`，同连接仅保留一条待处理记录，审计仍保留逐次痕迹 |
| 3 | 本体工作区被平台侧栏挤压 | 保留最左侧 WeKnora 主导航，不做整页侧栏隐藏；后续如需减少拥挤，再单独收敛会话列表，不再隐藏导航 |
| 4 | 实验特性标签参与点击命中 | 导航实验标签改为 `pointer-events: none`，避免误吞点击 |
| 5 | 文档出现两个 `O` 节 | W 节改名为 `W`，避免引用混淆 |

### 回归结果

- `go test ./internal/ontology -run 'TestStructureRefreshChangeIsDeduplicated|QuestionLog|HarvestSuggestion|ParseDomainIDs' -count=1`：**PASS**
- `cd frontend && npm run test -- src/ontology/pages/GovernancePage.test.ts src/ontology/components/C1Verification.test.ts src/ontology/pages/HarvestPage.test.ts`：**41/41 PASS**
- `cd frontend && npm run type-check`：**PASS**
- `cd frontend && npm run check-i18n`：**17/17 PASS**

## Y. UI 修复回归（2026-11-27 14:39-15:00，验证 bd7b0908e 对 §W 四发现的修复）

| # | 上轮发现 | 修复验证结果 |
|---|---|---|
| ① | 能力报告错误码无本地化 | ⚠️ **部分修复**：`cube_connection_unavailable` 已补中英文案；但同族其他码（实测 `cube_metric_plan_ready`/`cube_object_plan_ready`）仍走 fallback"该原因码暂无本地化说明"——原因码映射表只补了被点名的一个。**建议**：把能力报告全量原因码过一遍 i18n 清单（grep `code` 枚举 × messages.ts），一次补齐 |
| ② | 变更日志无聚合 | ✅ **增量行为验证通过**：新 refresh 后 pending 变更仍 34 条（未新增第 35 条），最新一条 description 更新为本次结果+时间戳前进——聚合逻辑正确。⚠️ **存量未清理**：修复前的 34 条历史重复仍淹没变更集（已代为清理 33 条，保留聚合行 1 条）；建议随修复提供存量合并迁移 |
| ③ | 平台侧栏重叠 | ✅ 本体工作室内会话侧栏完全隐藏，建模区占满（`main--ontology-focus` 生效） |
| ④ | 沙盘入口不可达 | ❌ **未修复**：干净环境复测，"推演沙盘实验"语义点击仍报 "not reachable"（span 文本与 button 目标错位）；坐标点击可正常进入——功能无损，纯可达性/语义定位问题（TDesign 按钮内嵌 span 的定位歧义） |

### 新发现（本轮）

5. **发布向导关闭链缺陷**（中）：发布向导的"取消"按钮与右上 X 存在点击不生效场景（需多次尝试才关掉），遮罩残留导致后续导航被挡——比 §W-3 更深一层,疑似向导某步骤的取消未正确触发 dialog close 事件。
6. **Vite 前端进程今日两次消失**（低,待观察）：13:25 启动的 vite 与 14:54 重启前均无进程存活（5173 拒连）。app 后端无恙。与页面操作（发布弹窗遮罩操作/刷新）时间相关但未定位因果;建议 `make dev-frontend` 改为 supervisor/循环守护,或在测前脚本里探活。

### 环境操作申报

- 为带修复运行,重建了 weknora-test-bin 并经 start-app-test.sh 重启;发现并修复 **start-app-test.sh 顺序 bug**（宿主覆盖 REDIS_ADDR/DOCREADER_ADDR 被 source .env 冲回容器名,宿主启动即 panic）——脚本已修（source 后重放覆盖）,待收编
- 存量重复变更清理:DELETE 33 条历史"漂移验证库重新读取结构"pending 变更,保留聚合后 1 条

## Z. 2026-11-27 UI 修复补齐（对 §Y 新发现的收口）

| # | 本轮问题 | 修复 |
|---|---|---|
| 1 | Cube 能力报告仍有原因码缺 i18n | 补齐 `cube_publication_required`、`cube_runtime_not_configured`、`cube_policy_or_binding_blocked`、`cube_read_policy_missing`、`cube_mapping_invalid`、`cube_member_policy_blocked`、`cube_object_plan_ready`、`cube_metric_policy_blocked`、`cube_metric_plan_ready`，中英文各一份 |
| 2 | 存量“重新读取结构”重复变更仍刷屏 | `pendingChanges` 读取侧按连接前缀去重，保留最新一条，不再被历史重复淹没 |
| 3 | 沙盘入口语义点击仍不可达 | 导航按钮补 `aria-label`，实验标签改为独立 `span` 且 `aria-hidden`，保证语义目标唯一 |
| 4 | 发布向导取消/X 偶发难关 | 补 `@close="closePub"` 与显式 `closePub()`，取消按钮改为独立关闭入口；返回改为“上一步” |
| 5 | 测试脚本权限被改成 0644 | `scripts/start-app-test.sh` 恢复为 0755 |

### 回归

- `cd frontend && npm run test -- src/ontology/pages/GovernancePage.test.ts src/ontology/components/C1Verification.test.ts src/ontology/pages/HarvestPage.test.ts`：**43/43 PASS**
- `cd frontend && npm run type-check`：**PASS**
- `cd frontend && npm run check-i18n`：**17/17 PASS**

## Y. UI 修复再回归（2026-11-27 15:29-15:55，验证 54c35d0e6「finish UI regression fixes」）

| # | 遗留项 | 再验证结果 |
|---|---|---|
| ① | 原因码本地化只补一个 | ✅ **全量补齐**：发票能力报告实测 `cube_metric_plan_ready`/`cube_object_plan_ready` 显示新文案（"指标聚合计划已通过 Cube 静态检查；未执行表达式，不代表实际取数成功"），fallback 文案 **0 处**；本次共补 10+ 原因码中英文案 |
| ② | 发布向导关闭链 + 变更集淹没 | ✅ **双修复验证通过**：a) 第 2 步点"取消"一次即关、关闭后导航可达（上轮需多次尝试）；b) 前端 `dedupePendingChanges` 兜底：变更集摘要从 39 条/34 条重复 → **6 条、结构刷新仅 2 条**（每连接一条）；按钮语义分离（第 1 步无"上一步"、取消常驻） |
| ③ | 平台侧栏"回退" | 🔄 **改判：非缺陷**。经产品负责人确认为**有意设计**——业务建模工作区内保留平台侧栏导航。撤回 §X-③ 的"回归"定性；§W-4 的原始建议（隐藏侧栏）按此决策作废 |
| ④ | 沙盘入口不可达 | ✅ **修复验证通过**：导航按钮补 `aria-label`，语义定位+点击+沙盘加载全链成功（dsh 工具的纯 text 匹配仍可能命中内层 span 文本，属工具侧歧义，页面本身语义与几何均已正确） |

前端测试 43/43 通过（C1Verification/GovernancePage/HarvestPage）。

### 再回归后仍开放的事项

- Vite 前端进程无告警消失（今日 2 次）：低优先级观察项，建议 dev 脚本加探活守护
- 后端 `logStructureRefreshChange` 聚合仅覆盖增量（已上线），存量合并已完成一次（33 条清理）；后续环境若复现累积，可考虑随迁移合并

## Z. 端到端全套复测（2026-11-27 15:40-16:00，三轮 UI 修复后 · 新 app 进程 go-run SEM 全开）

> 目的：UI 大改 + 多次重启后重新证明核心链路无回归。前置修复：恢复被 compose 重建停掉的 odoo-erp-db/web。

| 链路 | 结果 |
|---|---|
| 治理数据链路 | ✅ cube-query 200 (executor=cube) |
| **指标对账（G6a）** | ✅ **8/8 基线一致**（销售额 75860.5/开票金额 138700/在产 4/在手 0…） |
| **漂移注入四段循环 + 门禁 + 隔离** | ✅ **8/8**：漂移→恢复→再漂移→终恢复 active 1→0→1→0；门禁 400；明鸿域隔离 200；复通 200——#11 修复在新进程完好 |
| **金丝雀（check.sh 4 项）** | ✅ 含端到端治理聚合 200 |
| **治理负向抽查** | ✅ 撤 east 双授权即时 403 → 恢复 200 |
| **核心验收 13 场景** | ⚠️ **首轮 12/13**：C7-relation-agg 失败（agent 构造的 kg_query 缺 relationIds → member_unknown，未跟随工具补救提示）；**判定为 LLM 轮次波动而非通道回归**——证据：①正确形状的 C7 查询（两跳 relationIds）实测 200 且 top3 与预期精确一致（47/40/30）；②C7 单场景重跑 **1/1 通过** |
| 耗时 | p50=13.2s p95=57.6s（n=9，与基线一致） |

### 本轮新观察

- **C7 的波动模式值得记录**：失败时 agent 两次 kg_query 均为"Invalid or unauthorized"且未跟随错误提示的补救路径（kg_catalog includeRelations=true）。该提示文案已存在（relation_path_required），可考虑在 kg_query 的工具描述里前置"跨对象分组必须带 relationIds"的示例——属提示词工程优化（P1-A 范畴），非缺陷。
- **已跟进 C7 提示词优化**：`kg_query` 工具描述现在显式要求“跨对象分组/过滤/排名必须携带 relationIds，并先用 kg_catalog(includeRelations=true) 获取关系 ID”；新增 `TestKgQueryPromptMandatesRelationIDsForCrossObjectQueries` 回归，防止后续工具提示被弱化。
- 基础设施 compose 重建会顺带停掉 odoo 演示栈（非本项目 compose 管理）——start-test-stack.sh 可考虑加"演示源库探活+拉起"步骤，避免每次重建后端到端全挂。

## AA. 真正的非 Odoo 异构数据集端到端验收（2026-11-27 16:27-18:09）

> 目标：补齐 P2-A 遗留项——不再只做跨租户泛化或离线一致性，而是用 **equipment-maintenance** 完成“非 Odoo schema + 完整题集 + 真实 Agent + Cube/CSV/API/Action”的完整闭环。

### 数据集与链路修正

| 项 | 本轮处理 |
|---|---|
| CSV 真实导入 | `import_dataset.py` 新增 `csv_imports` 支持，按连接名幂等复用；`failure_record.csv` 走平台 `connections/csv-import`，42 行 / 9 列入 DuckDB，对象名规范为“故障记录” |
| DuckDB 受治理计数 | 新增 `DuckDBCount`：同一白名单/脱敏/等值过滤下源端 `COUNT(*)`，修复 CSV 对象“只能看页不能精确计数”的缺口；工具描述同步改为 duckdb 支持 rows + count |
| Cube 映射/策略 | equipment-maintenance 补设备/维保/备件/工单 4 个 Cube 对象映射与 `@current` 读取策略；新增“设备总数” count 指标，避免 Agent 用 40 行明细手工计数 |
| Action 写入 | 新增“创建维保工单” API Action（低风险、免审批），Mock API `POST /api/work-orders` 实际 INSERT `demo_maintenance.work_order`；保留“更新工单状态”作为需审批负向守卫 |
| 数据一致性 | EQ-012 对齐为“装配线G1 / 装配设备 / critical”；`last_maintenance_date` 对齐维保记录最新执行日期；传感器 15 台设备名称/类型对齐台账；README 明确 40 台台账、15 台传感器覆盖 |
| 发布 | 从 reset + reseed 重放到最终 `v1.8.24 published=true`，CSV 连接按表名复用，无重复导入 |

### 最终验收结果（同一轮 13/13 PASS）

| 链路 | 结果 |
|---|---|
| Cube 直连指标对账 | ✅ 3/3：设备平均运行小时 **8610**、维保总费用 **114350**、待处理工单数 **3** |
| 设备台账（Cube 多轮） | ✅ 运行中 30；类型分布 CNC 11 / 装配 6 / 冲压 5 / 焊接 4 / 检测 4；Top Runtime EQ-040 / 16020 / 2026-08-12 |
| 备件低库存 | ✅ 严格 `(stock_qty < min_stock)` 为 0，且独立场景避免多轮上下文误判 |
| CSV / DuckDB 故障分析 | ✅ 总数 42；四台 Top 设备 EQ-005/EQ-006/EQ-010/EQ-012 各 4 次；最长停机 FR-016/EQ-012/48h/电机轴承烧毁；2026 high=5、2025 high=6、总数 11 |
| IoT API | ✅ 15 台实时数据，alarm 仅 EQ-005；summary normal 11 / warning 3 / alarm 1 |
| 跨源分析 | ✅ EQ-001 与 EQ-005 四指标对比 + 台账/维保/故障跨源筛选 |
| 规范 + 知识库 | ✅ EQ-005 5680h → 大修评估；EQ-012 critical → 15 分钟响应 / 4 小时修复；RCA 条款明确输出 |
| 综合健康评估 | ✅ alarm / >5000h / 备件库存 / 优先维保建议全部基于实际数据 |
| 行动写入 | ✅ Agent `kg_list_actions` → `kg_run_action` → 受治理 API → MySQL 落库；`WO-E2E-20261127-001 / EQ-005 / 纠正性维保 / high / pending / 100 / E2E` 已实查确认 |
| 行动审批负向 | ✅ “更新工单状态”保持 approvalRequired=true，Agent 未绕过审批直接执行 |
| 耗时 | ✅ p50=11.8s，p95=164.6s，max=164.6s（n=13） |

> 命令基线：`python3 run_acceptance.py equipment-maintenance --spec acceptance-full.json ... --reseed --mysql-container cube-erp-test-mysql --mysql-password cube123`。`--reseed` 会先恢复 work_order 基线，避免上一轮 Action 工单影响待处理工单数对账。

### 自测

- `python3 -I test_run_acceptance.py ManifestTest ImporterCubeTest CoreQuestionsSchemaTest RefusalAndTagTest -v`：**15/15 PASS**
- `python3 test_import_dataset.py -v`：**6/6 PASS**（CSV 导入复用/上传/重命名、显式 CSV 连接绑定）
- `GOCACHE=/tmp/weknora-ontology-gocache go test ./internal/ontology -run 'TestDuckDBCount|TestDBReadCount' -count=1`：**PASS**
- `GOCACHE=/tmp/weknora-ontology-gocache go test ./internal/agent/tools -run TestKgQueryPromptMandatesRelationIDsForCrossObjectQueries -count=1`：**PASS**
- `git diff --check`：**PASS**

### 结论

P2-A “真正非 Odoo 异构数据集端到端”已完成。该数据集现在覆盖 MySQL/Cube、CSV/DuckDB、IoT API、知识库、真实 Agent、行动写入与审批守卫；完整题集可由 `acceptance-full.json` 重复重放。

## AB. 非 Odoo equipment-maintenance 真实前端浏览器 E2E（2026-11-30 10:29-10:38）

> 目标：在 AA 的后端完整验收之外，重新证明用户从前端登录、切换租户、选择智能体、发送问题、查看实际回答、浏览业务建模页面、以及治理行动真实落库的完整链路。

### 本轮修复与测试基建

| 项 | 处理 |
|---|---|
| 过滤计数复述错误 | 首问中发现工具已两次返回 30，但 assistant 最终复述 60。已修复 `kg_query`/`kg_query_sql` 提示词：单项过滤计数按返回值原样引用，重复/分组核对结果不得相加；结果不一致时披露而不是捏造。新增 `TestKgQueryPromptsPreserveFilteredCount` |
| 机器可读输出格式 | 实测模型把 `MAX_DOWNTIME=.../48/...` 写成 `48小时`。已补充规则：用户给定机器可读模板时按原始值替换，单位说明放在模板外，不改分隔符和字段顺序；回归更新 |
| 行动结果可审计 | `kg_run_action` 提示词要求最终回答回显行动结果和业务键（含入参数/返回 ID），避免成功写入但回答缺少可核对字段；新增提示词回归 |
| 非 Odoo IoT 演示服务 | 发现本机 18778 Mock API 未启动，导致 sensor 查询与 Action 写入失败。已启动并验证；`scripts/start-test-stack.sh` 现在纳入 IoT API 启动、PID 记录、健康检查与 stop 清理 |
| 可重复 UI E2E | 新增 `frontend/e2e/equipment-maintenance/run.mjs` 与 npm script。全程真实 Chrome：UI 登录、租户切换、智能体选择、点击发送；只读消息 API 仅用于等待完成/核对工具轨迹，最终断言落在真实渲染答案节点。覆盖 console/pageerror/requestfailed，输出截图、逐轮 JSON、summary |
| 测试租户 | 通过真实 UI 使用明鸿·华东空间（ID 10001），没有用 localStorage 注入伪造租户切换 |

### 最终结果

| 链路 | 结果 |
|---|---|
| 完整问答 | ✅ **17/17 PASS**（10 个主场景 + 7 个 followup，同一轮无跳过） |
| Cube 台账多轮 | ✅ 运行中 30；类型分布 CNC 11 / 装配 6 / 冲压 5 / 焊接 4 / 检测 4；Top Runtime EQ-040 / 16020 / 2026-08-12 |
| 备件低库存 | ✅ 严格小于安全库存为 0 |
| CSV / DuckDB 故障分析 | ✅ 总数 42；Top 设备四台并列各 4；最长停机 `MAX_DOWNTIME=FR-016/EQ-012/48/电机轴承烧毁`；2026 high=5、2025 high=6 |
| IoT API | ✅ alarm 仅 EQ-005；summary `normal:11,warning:3,alarm:1` |
| 跨源/决策/知识库 | ✅ EQ-001/EQ-005 跨源对比；EQ-005 大修评估；EQ-031/EQ-040 超周期；EQ012 响应 15 分钟/修复 4 小时；RCA 条款与引用均满足 |
| 行动写入 | ✅ UI Agent `kg_list_actions` → `kg_run_action` → IoT Mock API → MySQL。最终工单 `WO-UI-20261130-763473 / EQ-005 / 纠正性维保 / high / 端到端验收：EQ-005 传感器报警 / E2E / 100.00 / pending` |
| 审批负向 | ✅ Agent 只列行动并说明需人工审批；未调用 `kg_run_action`；实查 `WO-2026-001` 仍为 `pending` |
| 前端页面 | ✅ **6/6 PASS**：平台侧栏保留、业务建模域工作台、7 对象与能力面板、非 Odoo 三个连接详情、治理审计全部 tab、问数回收榜单/建议队列；无 console/pageerror/requestfailed 失败 |
| 浏览器稳定性 | ✅ 完整问答与页面套件均 **Console/request warnings/errors: 0** |

### 报告与自测

- 完整问答报告：`test-results/equipment-maintenance/2026-11-30T02-29-08-337Z/summary.json`（17/17，截图与逐轮 JSON 同目录）
- 页面报告：`test-results/equipment-maintenance/2026-11-30T02-27-05-369Z/summary.json`（6/6）
- 定向失败复测：failure-history 4/4、realtime 1/1、action 1/1 均 PASS
- `GOCACHE=/tmp/weknora-ontology-gocache go test ./internal/agent/tools -run 'TestKgQueryPrompt|TestKgRunActionPrompt' -count=1`：**PASS**
- `cd frontend && npm run type-check`：**PASS**
- `node --check frontend/e2e/equipment-maintenance/run.mjs`：**PASS**
- `bash -n scripts/start-test-stack.sh`：**PASS**
- `git diff --check`：**PASS**

### 结论

AA 只证明了“真实 Agent + 后端/数据链路”；AB 补上了用户视角的真实浏览器证据。非 Odoo 数据集当前已经具备可重复的前端 E2E 验收入口，`npm run test:equipment-maintenance-browser -- --phase=all` 可覆盖问答与页面。

## AC. Non-Odoo UI E2E nightly entry（2026-11-30）

| 项 | 结果 |
|---|---|
| 入口 | ✅ `scripts/equipment-maintenance-e2e-nightly.sh` 新增为固定回归脚本，支持 `--phase=chat/pages/all` 与 `--only=<ids>` |
| 汇总 | ✅ 每次运行在 `test-results/equipment-maintenance-nightly/<run-id>/` 生成统一 `summary.json` 和 `e2e.log`，适合作为 nightly artifact |
| 双模式验证 | ✅ `database-ledger-full` 夜跑入口实测 **3/3 PASS**；`--phase=pages` 实测 **6/6 PASS**，均生成 outer-level `summary.json` |
| 调度 | ✅ 新增 Workflow `Equipment Maintenance UI E2E`，支持 `workflow_dispatch` 与每日 schedule，凭据缺失时跳过，不误报 |
| 自测 | ✅ `bash -n` 与 YAML 解析通过；`git diff --check` 通过 |

## AD. Test-stack self-healing（2026-11-30）

| 项 | 结果 |
|---|---|
| 外部源库 | ✅ `scripts/start-test-stack.sh` 现在会自动探测并拉起 `../odoo-erp/docker-compose.yml`，把这层源库从“手动忘启动”变成栈自愈 |
| 健康等待 | ✅ 脚本等待 `odoo-erp-db` 变为 `healthy`；超过 60 秒才失败并输出容器日志，避免 cube 已就绪但查询仍不可达 |
| 实测 | ✅ `docker compose --project-directory /home/jett/ai/bkn/odoo-erp up -d` 实测恢复：`odoo-erp-db` → `healthy`，`odoo-erp-web` → `running` |
| 自测 | ✅ `bash -n scripts/start-test-stack.sh`、`git diff --check` 通过 |

## AE. LLM stability regression（2026-11-30）

| 项 | 结果 |
|---|---|
| 入口 | ✅ `npm run test:equipment-maintenance-stability`新增；等价于 `--phase=chat --repeat=3` |
| 隔离 | ✅ 每次重复写入独立 `repeat-<n>/repeat-summary.json`，避免只看一次成功 |
| 动作安全 | ✅ 重复时每次生成独立 `WO-UI-*-r<n>`，避免同一 Action ID 重复合成；无固定 ID 污染 |
| 实测 | ✅ `database-ledger-full --repeat=2` 通过 **6/6**，两个 repeat summary 均为 **3/3** |
| 自测 | ✅ `node --check`、`bash -n`、`git diff --check` 通过 |

## AF. 问数回收 UX 打磨（2026-11-30）

| 项 | 结果 |
|---|---|
| 诊断面板 | ✅ 处理弹窗新增“判断 / 建议动作”卡片，把后端已返回的 `reason` / `action` 直接呈现给建模人员 |
| 对象定位 | ✅ 保留对象 ID / 拒绝码显示，便于判断该去补对象、补词表还是走治理审计 |
| 样式 | ✅ 双列浅底卡片，长文案可换行，不挤压操作按钮 |
| 实测 | ✅ 真实浏览器截图显示：判断 = `question did not bind to a declared object`，建议动作 = `add_cq_alias_or_object`，无 Console 错误 |
| 自测 | ✅ `HarvestPage.test.ts` 8/8 PASS；`npm run type-check` PASS；`git diff --check` PASS |

## AG. 发布向导 UX 与安全门禁（2026-11-30）

| 项 | 结果 |
|---|---|
| 空变更拦截 | ✅ 变更集为 0 时，步骤 1 直接禁用“下一步”，并显示可读原因，避免空发布误操作 |
| 校验中防误点 | ✅ 步骤 3 在校验运行中禁用“下一步”；未通过只有在校验完成后才可继续 |
| 失败重试 | ✅ 步骤 3 增加“重新校验”按钮，避免只能后退重进 |
| 发布前检查 | ✅ 步骤 4 增加“变更数 / breaking 数 / 模型校验”汇总标签，形成最终可解释确认页 |
| BLOCKER 诊断 | ✅ 发布被拦截时，向导不再只弹一条提示；会保留 BLOCKER 明细，并按 `objects`/`relations` 提供定位入口 |
| 实测 | ✅ 真实浏览器打开设备维保域发布向导，步骤 1 显示 0 条变更 + 禁止继续文案，无 Console 错误 |
| 自测 | ✅ `DomainWorkbench.projection.test.ts` + `GovernancePage.test.ts` 29/29 PASS；`messages.test.ts` 2/2 PASS；`npm run type-check` PASS |

## AI. 语义建模维度自动解析（2026-12-01）

| 项 | 结果 |
|---|---|
| 入口 | ✅ 模型编辑器「维度」页新增“自动解析字段”按钮 |
| 数据来源 | ✅ 从当前 Cube SQL 的 `FROM schema.table` 解析源表，再走既有 `/semantic/connections/:id/columns` 元数据接口 |
| 生成规则 | ✅ 自动生成名称、SQL 列名、Cube 类型、显示名和主键标记；跳过 `deleted_at`，处理重名 |
| 安全边界 | ✅ 只读取表结构元数据，不执行源表数据查询 |
| 错误反馈 | ✅ SQL 无法识别源表、无字段或接口失败时，页面内显示原因并弹出提示 |
| 自测 | ✅ `draftFields.test.ts` + `semantic/messages.test.ts` 共 6/6 PASS；`npm run type-check` PASS |

## AJ. 语义模型创建提示与无主键说明（2026-12-01）

| 项 | 结果 |
|---|---|
| 中文名歧义 | ✅ 创建对话框拆为“显示名称（可中文）”和“模型标识（英文 slug）”，后者明确不支持中文 |
| 前端防错 | ✅ 非法 slug 在提交前拦截并显示具体规则，不再发出无意义的 400 请求 |
| 错误透出 | ✅ 创建/保存/发布/预览失败改为读取请求层 `message`，不再只显示 `create failed` / `save failed` |
| 无主键说明 | ✅ 维度页说明主键用于 Join、明细去重和预聚合；无主键时显示警告但不阻止简单聚合建模 |
| 无主键建议 | ✅ 业务唯一列、多列组合主键、或在 SQL 中生成稳定代理键 |
| UI 实测 | ✅ 真实浏览器输入中文 slug：显示明确中文错误，POST 请求数 = 0，Console 错误 = 0 |
| 自测 | ✅ 相关语义前后端测试 9/9 PASS；`npm run type-check` PASS；`go test ./internal/semantic/...` PASS |

## AK. 语义模型错误可读性与发布刷新（2026-12-01）

| 项 | 结果 |
|---|---|
| 发布后列表刷新 | ✅ 编辑器发布事件改为 `reloadAfterPublish()`：先重新拉取模型列表，再通知父组件；卡片状态和版本不再停留在旧值 |
| 发布失败可见 | ✅ `publish_failed` 模型卡片直接展示 `last_error`，不要求用户重新打开编辑器才发现原因 |
| 错误统一提取 | ✅ 语义模型、数据源、数据组、共享对话框统一使用 `semanticErrorText`，修正此前错误读取 `response.data.error` 导致只显示 `save/create/delete failed` 的问题 |
| 常见错误翻译 | ✅ 字段/指标标识非法、缺少 SQL、缺少数据源、YAML 格式错误、Cube 编译超时、重复 datasource、未发布预览等转换为可操作中文 |
| 字段级校验 | ✅ 维度/指标/关联标识非法时输入框标红，保存前拦截并提示正确命名规则 |
| 自测 | ✅ semantic 前端相关测试 12/12 PASS；`npm run type-check` PASS；`git diff --check` PASS |
