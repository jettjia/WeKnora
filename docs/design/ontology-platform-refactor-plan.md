# Ontology 平台深层重构 · 工程计划 v4（评审修订版）

> 日期：2026-11-23　基线代码：`feat/ontology-sandbox-twin @ 8e72f9d02`（口径作用域=78b25232c 已合入）
> 版本链：01 号方案 → 评审稿 v2 → 计划 v3 → **本文件 v4（吸收外部评审：6 条必修 + 2 事故缺口 + 4 项 ⚑ 裁定）**，修订记录见 §13。
> 读者：评审 agent / 实施 agent。要求：**不信任本文件任何陈述，逐条按给定核对命令验证后再评。**

---

## 0. 给评审 agent 的协议

1. **事实核对（先做）**：§1 每条基线声明附「核对命令」，在仓库根执行。任何一条不符 → 记 `FACT-BLOCKER`。
2. **设计评审**：对 §4–§7 每个规格回答三问：可测吗（有机器可判验收）？可回滚吗（开关具体到 env 名）？最小吗（能否再删一半）？
3. **必须挑战的四个点（⚑，v4 更新）**：见 §9——这是 v4 吸收上一轮评审后**仍然**最可能被推翻的地方。
4. **输出格式**：逐节 verdict（通过/修改后通过/否决）+ 证据 + 修改建议；最终一行结论。
5. 事实分歧的处理先例（v3 评审轮）：评审 agent 报 `internal/dbinspector` 不存在——实际包路径为 `internal/ontology/dbinspector`（B9）；本文件据实更正并标注全路径。**双方结论都要给出可执行命令。**

---

## 1. 事实基线（全部可核对）

| # | 声明 | 核对命令 |
|---|---|---|
| B1 | 度量级口径已进模型：`MetricSpec.Filters`、`ObjectSpec.Where`，生成 CASE WHEN / cube 级子查询 | `grep -n "Where \[\]ScopeFilterSpec\|Filters \[\]ScopeFilterSpec" internal/cubemodel/types.go` |
| B2 | 操作符白名单 equals/notEquals/gt/gte/lt/lte；`MaxScopeFilters=8, MaxScopeValues=32` | `grep -n "MaxScopeFilters\|MaxScopeValues" internal/cubemodel/types.go` |
| B3 | 契约层 `Where/Metrics[].Filters` omitempty；掩码属性拒绝 | `grep -n "omitempty\|masked attribute" internal/ontology/cube_mapping.go` |
| B4 | 发布一票否决：422 + `Blockers []Blocker`；`Blocker{Section,Name,Reason,GoTo,ID}`；`PublishResult` 已有 `BindingWarnings` 字段可复用 | `sed -n '1498,1512p' internal/ontology/handler.go`；`sed -n '330,336p' internal/ontology/shacl.go`；`sed -n '1424,1432p' internal/ontology/service.go` |
| B5 | 现有门禁仅两类：必填未绑定 / 草稿关系路径 | `sed -n '1,8p' internal/ontology/shacl.go` |
| B6 | cube 查询 metadata 含 Executor/ArtifactID/Coverage/ReturnedRows/Truncated/ObservedAt，**且已含 `RowScope *CubeRowScopeInfo`**；无 planId、无 SQL | `sed -n '55,62p;290,311p' internal/ontology/cube_query.go` |
| B7 | kg_query 把 metadata 放进 payload/audit，无 SQL 文本；kg_query_sql 才带 `result.SQL` | `sed -n '236,246p' internal/agent/tools/kg_published.go` |
| B8 | 策略=每对象每用户一行；inherit 仅 many_to_one/one_to_one | `sed -n '27,50p' internal/ontology/cube_policy.go`；`grep -n "many_to_one" internal/ontology/cube_runtime.go` |
| B9 | 结构快照只有列名：`SnapshotTable{Schema,Name,Columns []dbinspector.ColumnSchema}`；**包全路径 `internal/ontology/dbinspector`**（v3 评审轮曾被误报为不存在） | `sed -n '33,37p' internal/ontology/cube_mapping_test.go`；`ls internal/ontology/dbinspector/` |
| B10 | 连接只读（weknora_ro 仅 SELECT + sale_order UPDATE(state)；平台侧仅构造 SELECT） | `grep -rn "GRANT SELECT" deploy/ontology/demo-datasets/odoo-erp/prepare_odoo.sh` |
| B11 | 迁移模式 fork + fork-sqlite 双胞胎；下一可用编号 **000033** | `ls migrations/fork/ \| tail -3` |
| B12 | 后台任务 asynq（`internal/router/task.go`） | `grep -n "asynq" internal/router/task.go \| head -3` |
| B13 | 环境开关模式 `envBool(...)` | `sed -n '28,37p' internal/ontology/cube_runtime.go` |
| B14 | IRI 已生成（`http://weknora.dev/kg#`），用于 SHACL Turtle 投影，不进 REST | `grep -n "weknora.dev/kg" internal/ontology/shacl.go` |
| B15 | 沙盘 KPI 点名校验 + op 别名归一 | `grep -n "normalizeKpiFilterOp" internal/ontology/sandbox.go` |
| B16 | direct_checks 仅 odoo-erp 数据集 | `grep -n "direct_checks" deploy/ontology/demo-datasets/run_acceptance.py` |
| B17 | 审计入口 `e.audit(...)`；发布被拦记 `AuditPublishBlocked` | `grep -n "AuditPublishBlocked" internal/ontology/versioning.go` |
| B18 | CQ 已有元素追踪降级实现 `TraceCQ` | `grep -n "func TraceCQ" internal/ontology/shacl.go` |
| B19 | Odoo 现场统计（引自《01-Ontology》，评审可复核）：`ir_model_fields` 8,590 / `ir_rule` 187（77 含 company）/ `ir_model_access` 821 | `docker exec odoo-erp-db psql -U odoo -d odoo -t -c "select count(*) from ir_rule"` 等 |

---

## 2. 事故档案（改动只许引用这里的事故类）

| ID | 事故 | 根因 | 对应闸 | 证据 |
|---|---|---|---|---|
| I1 | 开票金额 29,210.03（应 138,700.00）：绑定 `account_move` 整表混入退款/凭证 | 声明语义与表内容从未比对 | G3a→强制确认、G2a/b | `git show d14fe1b0f:deploy/ontology/demo-datasets/odoo-erp/manifest.json \| grep -A4 '"发票"'` |
| I2 | 销售额 83,070.50（应 75,860.50）：指标无口径 | 同 I1，指标级 | G3a、基线+异步校验 | `git show 78b25232c --stat` |
| I3 | 沙盘 KPI 静默 0（op 写错走 default） | 静默失败优先于响亮报错 | 无静默零（G5） | `git show d14fe1b0f:internal/ontology/sandbox.go \| grep -n "default:"` |
| I4 | 销量 46 vs 47：缺指标、9 步两跳 | 表达力缺口靠演示暴露 | CQ 覆盖检查（G6b，报告级） | `git show 7bedc95b8 --stat` |
| I5 | 沙盘「技术性通过」：静态兜底骗过验收 | 测试在数据集脚本里可被绕过；平台无内建推演断言 | G6c 沙盘场景断言 | `grep -n "73360.5" deploy/ontology/demo-datasets/odoo-erp/acceptance.json` |

**规则：每项改动必须挂到 I1–I5 或 §6 真实问题流；两者都挂不上的不进本期。**

---

## 3. 阶段依赖与总原则

```
P0 可证伪地基 ──► P1 计划与 diff ──► P2 治理投影 ──► P3 行业核心与自观测
 (画像/门禁/基线)   (planId/发布diff)   (ir_rule 投影)   (核心包/健康度)
```

- 门禁先于结构：P0 不依赖 P1；
- 不硬拦不可判定意图的事；**采样不完整时不硬拦**（v4 新增，见 4.2）；
- 画像/校验等重活**一律异步**（asynq），发布路径只消费（v4 新增）；
- 新增走环境开关 `ONTOLOGY_SEM_*`，默认值=保护旧行为；回滚后与基线 8e72f9d02 等价。

---

## 4. P0 · 可证伪地基（预估 2 周，v4 因异步化 +1.5 天）

### 4.1 数据画像快照（P0-G1）

**新表**（迁移 `000033_ontology_column_profiles` + fork-sqlite 双胞胎，B11）：

```sql
CREATE TABLE ontology_column_profiles (
  tenant_id BIGINT NOT NULL, object_id VARCHAR(36) NOT NULL, attribute_id VARCHAR(36) NOT NULL,
  connection_id VARCHAR(36) NOT NULL,
  schema_name VARCHAR(128), table_name VARCHAR(128), column_name VARCHAR(128),
  profiled_at TIMESTAMPTZ NOT NULL,
  status VARCHAR(16) NOT NULL,          -- ok | skipped | error
  skip_reason VARCHAR(32),              -- masked | long_text | unsupported_type | ...（v4：掩码列绝不进画像）
  sample_rows BIGINT NOT NULL, total_estimate BIGINT,
  hit_rows BIGINT NOT NULL,             -- 与 top_values 同一次扫描得出（v4：消除双子集不一致）
  distinct_in_sample INT NOT NULL, truncated BOOLEAN NOT NULL,
  top_values JSONB NOT NULL,            -- [{"v":…,"c":…}] ≤32 条，单值≤64 字符，长值入 others_count
  others_count BIGINT NOT NULL, error TEXT,
  PRIMARY KEY (tenant_id, object_id, attribute_id)
);
```

**单次扫描 SQL**（v4 修订：值域、命中率、截断标志出自**同一次 GROUP BY**，杜绝两条独立 LIMIT 取到不同子集；全参数化）：

```sql
SELECT "col" AS v, COUNT(*) AS c,
       SUM(CASE WHEN <where> THEN 1 ELSE 0 END) AS hc
FROM (SELECT "col" FROM "schema"."table" LIMIT :sample) s
GROUP BY "col" ORDER BY c DESC LIMIT 33;
-- sample_rows = Σc, hit_rows = Σhc, truncated = (返回行数 == 33)
```

**安全（v4 必修①）**：
- `attribute.Mask != ""` 的列**一律跳过**（`status='skipped', skip_reason='masked'`）——掩码列（如 客户.邮箱/电话）的取值绝不进入 `top_values`；被 scope/where 引用掩码列本就被 checkScope 拒绝（B3），画像层再兜一层；
- 长文本列（类型 text 且平均长度未知时先试探 `LEFT(col,64) IS NOT NULL AND LENGTH(col)>64` 抽样判断）跳过（`skip_reason='long_text'`）；
- 非掩码列的 `top_values` 单值仍截断至 64 字符。

**异步化（v4 必修③）**：
- 画像**不进发布同步路径**。触发：① 发布成功后对**本次 diff 涉及的绑定**入队 asynq 任务 `ontology:profile:refresh`；② 每日全量刷新任务（B12 模式）；
- 发布只**消费**：每个引用列要求存在 `status='ok'` 且 `profiled_at` 距今 ≤ `ONTOLOGY_SEM_PROFILE_MAX_AGE`（默认 72h）的新鲜画像；**无新鲜画像 → 相关闸全部降级为 warning**（不许拿陈旧/缺失画像硬拦）；
- 单任务预算：单次任务最多画像 `ONTOLOGY_SEM_PROFILE_BATCH`（默认 64）个属性，逐属性独立超时 `ONTOLOGY_SEM_PROFILE_TIMEOUT`（默认 10s），失败的属性记 `status='error'` 不影响其余。

**对应事故**：I1/I2。**开关**：`ONTOLOGY_SEM_PROFILE=off`。

### 4.2 发布门禁矩阵（P0-G2/G3）

新增 `computeSemanticBlockers(objects, mappings, profiles) []Blocker`（`internal/ontology/shacl.go`，与 `ComputeBlockers` 并列），接入 `versioning.go:Publish` 的 Blockers 收集处（B4）。

**硬拦前置条件（v4 必修②）**：仅当该列画像 `status='ok'` 且 `truncated=false` 且新鲜（≤MAX_AGE）时才允许硬拦；否则同类发现降级为 BindingWarnings。理由：`truncated=true` 时 distinct 集合不完整，罕见但真实的取值（如 `state='cancel'` 占 0.1%）会被误拦。

| 闸 | 条件 | 动作 | 内容 |
|---|---|---|---|
| G2a 行域恒空 | where 声明且发布期实时探测（`WhereProbeSQL` 有界 EXISTS）为 0 行（R7 修订：判定候选 where 本身，不依赖画像 hit_rows；源不可达降级不拦） | **硬拦** | `行域恒空（实时探测）：候选 where 与源数据交集为 0 行` |
| G2a-s 指标口径恒空 | 指标 filters 声明且发布期实时探测（`MetricScopeProbeSQL` = 行域∧指标过滤）为 0 行（R8 修订：每个带过滤的度量各探一次；纯指标过滤、无对象 where 也探；源不可达降级不拦） | **硬拦** | `候选口径交集为 0 行（实时探测）：指标「X」的行域∧指标过滤与源数据无交集` |
| G2c 画像覆盖 | **仅本次变更范围内**的评估对象无新鲜画像（从未画像 / 画像失败 / 过期或全列跳过）→ 具名警告（A14 已证明：仅删画像、规格不变 → 不触发）；豁免：`ontology_profile_runs` 该对象 `status=skipped`（非 DB 源等画像永不可用者） | 强制确认 | `对象「X」无新鲜数据画像（…），值域/行域/命中率闸对其降级` |
| G2b scope 值域 | scope/where 的 `values` 存在值 ∉ 画像 distinct 集合；`distinct_in_sample ≤ 32`（未截断时集合完整可信）；仅 string 列 | **硬拦**（同前置） | `值 'sela' 不在 状态 列实际取值 {draft,sale,cancel} 中` |
| G3a 口径未声明 | 对象含聚合度量，且存在被 join 引用的低基数 string 列（distinct≤32）未被任何 where/scope 引用 | **强制确认（v4，替代软提示）** | BindingWarnings 列出取值分布；**发布请求必须携带 `acknowledgedWarnings`** 才能通过（见下） |
| G3b 命中率披露 | 对象声明了 where：命中率与声明外 top 取值写入 BindingWarnings | **随 G3a 一并强制确认** | `行域命中率 37%；声明外取值 out_refund(21%)…` |

**强制确认机制（v4 ⚑1 裁定）**：
- `PublishRequest` 增加字段 `acknowledgedWarnings []string`，元素 = 警告指纹 `sha256(警告文本)[:16]`；
- 存在未确认的 G3a/G3b 警告 → 发布返回 422 + blocker（`section="warnings"`），Reason 列出待确认指纹原文；
- 确认者与指纹写入审计（`e.audit`，B17 模式）：`action="publish.warning.acknowledged"`；
- **可测、不误报、不可被无视**：不改变「不硬拦不可判定意图」原则——意图由**具名的人类确认**承担，机械事实由画像承担。

**对应事故**：I1/I2。**开关**：`ONTOLOGY_SEM_GATE=off`（关闭后 G3a/G3b 不产生警告、 acknowledgedWarnings 校验跳过）。

### 4.3 度量对账基线 + 发布后异步校验（P0-G4）

**否决「Cube 双跑对账」**（身份旁路 + 共因失效），改为**直连真值基线 + 真实身份异步校验**（v4 ⚑2 裁定补第二半）：

1. **发布期基线**：`ReconcileSQL(o, m)`（`internal/cubemodel/reconcile.go` 新增）生成 `SELECT <agg>(CASE WHEN <scope,cubeColumn=false> THEN "col" END) FROM (SELECT * FROM t WHERE <where>) s`（count 用 `COUNT(CASE … THEN 1 END)`），以只读连接执行；成功 → 存 `ontology_metric_baselines(tenant_id, metric_id, version_id, value, row_count, computed_at, error)`（并入 000033）；执行失败（列不存在/权限）→ 硬拦「绑定失效」；行数 > `ONTOLOGY_RECONCILE_MAX_ROWS`（默认 5M）→ `skipped`（不拦）。
2. **发布后异步校验（新增）**：发布成功入队 `ontology:baseline:verify`（asynq）：以**发布者真实身份**逐度量走 `POST /ontology/domains/:id/cube-query`（module.go:188，全治理链路、无旁路）查同一度量，与基线比对（容差 `max(0.5%, 0.01)`）；不一致 → 该版本 artifact 标记 `degraded`（写入 ProjectionStatus/semantic 事件表）+ 审计 `action="metric.baseline.mismatch"`；**不回滚发布**（degraded 是可见状态，由治理页展示）。
3. G6 的 semantic-tests 同样消费基线（下）。

**对应事故**：I1/I2 回归锁。**开关**：`ONTOLOGY_SEM_BASELINE=off`（基线与异步校验一并关）。

### 4.4 无静默零（P0-G5）

契约不变（v3 版）：`QueryResult.Metadata` 增加 `"aggregation":{"matched":bool,"reason":"no_rows|all_out_of_scope|zero_value"}`；`kg_published.go` ToolKgQuery 在 `matched=false` 时向工具文本追加 `⚠ 聚合未命中任何业务行（原因…）。0 不是业务事实…`；沙盘 KPI 全 0 且实体数>0 时 Posture.Summary 提示。**开关** `ONTOLOGY_SEM_NO_SILENT_ZERO=off`。

### 4.5 平台级 semantic-tests（P0-G6，v4 扩展关闭 I4/I5）

`internal/ontology/semantic_tests.go` + `go test -tags=semantic`（需 dev 栈）；CLI `make verify-metrics DATASET=…`：

- **G6a 指标对账**：每度量以真实用户经 cube-query vs 基线（4.3 容差）；
- **G6b CQ 覆盖（v4 新增，回应 I4）**：对每个已发布 CQ 运行 `TraceCQ`（shacl.go:377，B18）；trace 不到任何已发布元素 → 报告列出缺口与建议（建议新度量 = 报告级，自动建度量不在本期）；**报告级，不阻塞**；
- **G6c 沙盘场景断言（v4 新增，关闭 I5）**：平台级测试用例内声明推演期望（initial KPI、注入、期望 delta），由测试驱动引擎 API `CreateWorld → ApplyHypothesis/ApplySimAction → StepWorld → CompareCheckpoints`（确定性抽样注入沿用 sandbox 测试的 sandboxSampleFn 模式），**delta ≠ 期望即 FAIL**——不再依赖数据集脚本里的 `tool_text_contains`（后者降级为场景辅助）。注意语义：delta=0 不是天然失败，失败的是「结果 ≠ 用例声明的期望」；
- **G6d 拒绝用例**：无策略用户 403（复用现有 policy 测试模式）。

### 4.6 P0 验收（机器可判）

> **2026-11-23 外部验收修订（B1–B4，已实施）**：
> - **B1**：画像预算按**对象**计（旧按画像行计曾把 47 个映射对象饿到只剩 9 个且完全静默）；新增 `ontology_profile_runs` 对象级台账（status/reason 永不静默）；变更对象无新鲜画像 → **G2c 具名警告**（非 DB 源豁免）。
> - **B2**：语义 findings 只算**本次变更范围**（与上一发布版本逐对象规格 diff，首次发布=全部）；确认按 **(snapshotHash, fingerprint)** 持久化（`ontology_warning_acks`）——同快照重复发布不重复索要，事实轮换后确认自然失效。
> - **B4**：口径作用域聚合为 0/NULL 而物理表有行 → 基线标 **`zero_scope_suspect`**（交人复核，不静默 ok；对账数值仍可比）。
> - G3a/G3b 流程语义勘误：强制确认一律 **422 → 携 acknowledgedWarnings → 200**，不存在"直接 200 + 警告"路径。

| # | 操作 | 期望 |
|---|---|---|
| A1 | 发票 where values 改 `["sela"]`，PUT mapping + publish（画像新鲜且未截断时） | 422，G2b，Reason 含 `sela` |
| A2 | 同 A1 但该列画像 `truncated=true` | **降级，发布成功**（v4：不许拿不完整采样硬拦）；且 G2c 覆盖警告可见 |
| A3 | 把某对象 where 改恒空 | 422，G2a；对象无画像时降级放行，但 G2c 警告显式化（B1 前=静默放行，已修） |
| A4 | 删除发票对象 where 后 publish | 第一次 422（`section="warnings"`，G3a 未确认）；带 `acknowledgedWarnings=[指纹]` 重发 → 200，审计含确认者与指纹；**同快照再次发布不再索要（ack 持久化，B2）** |
| A5 | `go test -tags=semantic`：故意改错销售额 scope → 重跑 | G6a FAIL 且指名度量；恢复后全绿 |
| A6 | G6c：声明 `delta=-2500` 的推演用例，将注入改为无影响操作 → 重跑 | FAIL 且输出期望/实际 delta |
| A7 | kg_query 构造 0 行查询 | 工具文本含 `⚠ 聚合未命中` |
| A8 | 发布后异步校验：篡改基线值 → 触发 `ontology:baseline:verify` | artifact 变 `degraded` + 审计事件 |
| A9 | 全部 `ONTOLOGY_SEM_*=off` 重跑既有测试套件 | 与基线 8e72f9d02 行为一致 |

#### 4.6.1 B1/B2 落地复测清单（2026-11-23 验收方提出，实现后执行）

| # | 操作 | 期望 |
|---|---|---|
| R1 | 发布后检查画像覆盖 | `ontology_profile_runs` 覆盖全部已映射对象；明鸿域 8 对象全有画像（G2c 警告消失） |
| R2 | 重跑 A1（不带 ack） | 422 且 Reason 含 `sela` |
| R3 | 重跑 A2/恒空（不带 ack） | 422 G2a |
| R4 | 同快照连续发布 | 不重复索要 ack（`ontology_warning_acks` 命中） |
| R5 | 断网模拟画像失败 | `ontology_profile_runs.status=error` + 发布时 G2c 警告（不再静默） |
| R6 | 口径作用域聚合为 0（如 where 值过滤空集）而表有行 | 基线 `status=zero_scope_suspect`，对账仍可比、不阻塞 |

#### 4.6.2 R7 复测修订（2026-11-23 验收方补充用例，已实施）

> **R7 击穿与卡死（验收方实测）**：`where=[单据类型=out_invoice, 状态=draft]` 两值各自
> 合法（G2b 放行）但交集为空 → 旧实现放行（G2a 拿上一版画像的 hit_rows 判定，判的不是
> 候选 where）；坏发布后画像按恒空 where 重算，恢复正确 where 反被「行域恒空」永久拦死
> （ack 救不了 blocker），只能改库。**修订**：G2a 改为发布期实时探测——对变更集内声明了
> 行域的对象，用候选 where 对源库做一次有界 EXISTS（`cubemodel.WhereProbeSQL`），0 行硬拦；
> 探测失败（源不可达）降级不拦。旧画像 hit_rows 不再参与行域判定。重画像入口
> `POST /ontology/profiles/refresh`（body `{"objectIds":[…]}` 缺省=全部映射对象，异步，
> 结果看 `ontology_profile_runs`）杜绝"只能改库"的运维陷阱。
> **G2c 触发条件写死**：已提进 §4.2 门禁表（A14 证明「仅缺画像、规格不变」不拦）。

| # | 操作 | 期望 |
|---|---|---|
| A12 | 合法值 + 空交集（where=[out_invoice, 状态=draft] 且源无此组合）→ publish | 422 G2a「行域恒空（实时探测）」，ack 无效（机械错不接受确认） |
| A13 | 被 A12 拦后恢复正确 where → publish | 200（无旧画像反判，不卡死） |
| A14 | 仅删画像、规格不变 → publish | 200 无 G2c（触发条件=变更范围内）；规格变更 + 删画像 → 422 G2c |
| A15 | `POST /ontology/profiles/refresh`（全量/指定对象） | 受理并异步重建，`ontology_profile_runs` 出现新记录；画像未启用时明确报错 |
| A16 | 指标级 filter 空交集（R8：开票金额.filters=in_refund 而 where=out_invoice，两值各自合法）→ publish | 422 G2a-s，理由含「候选口径交集为 0 行」；ack 无效。注：该类 422 是纯机械 blocker，**不含警告指纹**——「ack 无效」为构造性成立（端到端不存在 ack 路径），与设计一致 |
| A17 | 同一查询以不同 filter 顺序发起（[A,B] vs [B,A]） | metadata.planId 相同（P2-1 修订：canonical sort 归一，AND 顺序无关） |

### 4.7 P0 改动面

`internal/cubemodel/`：+`reconcile.go`；`internal/ontology/`：shacl.go（computeSemanticBlockers）、versioning.go（门禁+acknowledgedWarnings）、cube_query.go（metadata.aggregation）、column_profile.go、semantic_tests.go、迁移 000033、task 注册（asynq 三个任务：profile:refresh / baseline:verify / 后续 gc）；`internal/agent/tools/kg_published.go` 文本；Makefile。**不触碰**：cube_runtime.go 权限链、cube_mapping_publication.go 校验链、前端。

---

## 5. P1 · 计划与 diff（预估 2 周，v4 删除 Binding 后缩编）

### 5.1 计划 IR 与 planId（v4 必修④：canonical 哈希）

- **planId = `sha256(canonical(semanticPlan))[:16]`**，canonical 只含语义字段：`{kind, objectId, measures(含 scope), filters, groupBy, objectWhere, rowScope, modelVersionId}`；**排除** createdAt / artifactId / 任何运行时字段。同参数+同版本 → 同 planId（B2 重放验收由此才成立）；
- 存储行另含运行时列：`ontology_query_plans(plan_id PK, tenant_id, created_at, artifact_id, plan JSONB)`，TTL 30 天（asynq `ontology:plan:gc`）；同 planId 重复查询更新 last_seen 而非新行；
- rowScope 部分与现有 `CubeRowScopeInfo`（cube_query.go:60，B6——v3 评审轮补充的事实）字段对齐；
- 暴露：`metadata.PlanID`；`GET /api/v1/ontology/plans/:planId`（viewer，租户隔离）返回计划 + 三层解释（声明口径→物理 member→行域来源）。

### 5.2 发布 diff

`PublishResult` 增加 `Diff{Added,Removed,Changed []SemanticChange}`，`SemanticChange{Kind=object|attribute|metric|scope|policy, ID, Name, Before, After}`；scope/where 变更必须出现在 Changed；P0 门禁跑在 diff 后的新规格上。

### 5.3 P1 验收

| # | 操作 | 期望 |
|---|---|---|
| B1 | 同一 cube-query 发两次 | metadata.planId **相同**（v4：canonical 哈希保证）；plan 表一行 last_seen 更新 |
| B2 | 重发布（artifact 变）后同查询 | planId 不变（artifactId 不进哈希）；plan 行 artifact_id 刷新 |
| B3 | 改某度量 scope 后 publish | Diff.Changed 含该 scope；P0 门禁在新规格上运行 |
| C- | ~~Binding 双写~~ | **已删除**（v4 ⚑3 裁定），见 §8 |

---

## 6. P2 · 治理投影（预估 3 周；立项前置 dry_run）

### 6.1 ir_rule 文法（v4 必修⑥：补组与 global）

```
domain  := '[' term (',' term)* ']'
term    := '[' field ',' op ',' value ']'
field   := <ir_model_fields.name>（限当前模型或 company_id）
op      := '=' | '!=' | 'in' | 'not in'
value   := literal | user.company_ids | [(6,0,ids)]
```

**组合语义（Odoo ir_rule 实际行为，评审可对照源码 odoo-erp 镜像 models.py）**：
- `global=true` 的规则彼此 **AND**，作用于**所有主体**；
- 用户所属组（`rule_group_rel → res_groups`）的非全局规则彼此 **OR**；
- 有效行域 = **AND( 全局规则组, 用户组规则 OR )**；用户无适用组规则时仅全局生效；模型存在组规则而用户不在任何适用组 → 默认拒绝；
- `perm_read=false` 的规则**不进入读路径**（只约束写）；
- **组映射**：res_groups → 本体域成员/grant 的映射表由客户配置；无映射的组 → `needs_review`；
- dry_run 报告维度：`{total:187, translatable:N, needs_review:187-N, byModel:[…], **byGroup:[…]**, samples:[…]}`（B19 复核数字）。

**安全性红线（v4）**：派生行域**宁可过严不可过松**——只投影「AND 语义可完整表达」的规则；任何 OR/组歧义 → needs_review。逐组 dry_run 通过前，派生策略不生成。

### 6.1.1 P2 随行项（2026-11-23 验收方建议，随 P2 交付）

| # | 项 | 处理 |
|---|---|---|
| P2-1 | planId 不归一 filter 顺序 | **先修**（已实施）：SemanticPlanID 哈希前对 filters/measures/groupByIds/objectWhere/rowScope 做 canonical sort，验收 A17 |
| P2-2 | 发布 diff 缺「影响面」 | SemanticChange 增 consumers[]（引用该度量的 CQ/agent 工具/看板），随 §5.2 实现面一起补 |
| P3-1 | 回执/重放须存 (versionId, planId) | planId 只在版本内稳定是对的；凡持久化计划引用的场景（重放、diff、审计）一律带 modelVersionId 成组键 |
| P3-2 | plans TTL 与审计寿命不匹配 | 过期计划读取返回 **410 plan_expired** + tombstone（保留 planId+过期事实），不用 404 |

### 6.2 派生物信任模型（不变）

信任排序：DB 约束 > 画像取值 > 厂商元数据 > 手写标注；派生行 `origin={ir_rule,id,domain_raw}`、`trust=derived`、`status=draft|confirmed`；**draft 不进执行链**（B8 执行链零改动）；`effectivePolicy(subject, objectId)` 返回有效行域树 + 逐节点来源；端点 `GET /ontology/objects/:id/effective-policy?subject=`。

### 6.3 最小冲突检测（不变）

仅两类：策略∧对象 where 恒空集；scope/where 引用掩码属性（checkScope 已拒，补指名文案）。完整策略代数不做（真实角色 2 个）。

### 6.4 P2 验收

| # | 操作 | 期望 |
|---|---|---|
| C1 | dry_run 报告 | total=187（B19 复核）；每条归入 translatable/needs_review **含 byGroup**，组规则缺映射 → needs_review |
| C2 | 安全子集内 ir_rule → 确认 → G1 双用户查询 | sf=54860.50 / chi=21000.00 与源规则 SQL 一致 |
| C3 | global=true 规则投影 | 对两个演示用户同时生效（AND） |
| C4 | perm_read=false 规则 | 不影响读结果 |
| C5 | effectivePolicy | 解释 G1 两用户「为什么你看到这些行」 |

---

## 7. P3 · 行业核心层与自观测（预估 3 周 + 持续）

**核心层覆盖语义（v4 补，回应评审 P3 缺口）**：
- 客户包条目通过 **IRI 寻址 core 元素**（B14 的 `http://weknora.dev/kg#`）：`targets: <core IRI>` 的条目覆盖 core 同名绑定/策略/专有口径；冲突裁定 = **客户条目 > core**（唯一覆盖方向，不允许 core 反向引用客户）；
- 同一 IRI 在客户包内出现多条 → 发布报错（歧义即错误）；
- 版本：客户包 `requires: core@semver`，pin 生效；core 升级走 diff（P1 §5.2）+ 语义测试（P0-G6）后由客户确认；
- **验收修订**：「第二个客户 ≤1 天」必须含一条**覆盖生效用例**（客户覆盖 core 的某绑定/口径，发布后语义测试证明覆盖生效、未覆盖元素仍取 core）。

dbt manifest 导入（models→对象草稿、metrics→度量契约草稿、exposures→CQ 草稿，全 draft）；semantic_health 四指标与 CQ 回灌（v3 不变，前置 F4 核实）。

---

## 8. 明确不做（本期）

| 不做 | 理由 | 解锁条件 |
|---|---|---|
| Binding 表（含 1:1 双写） | 零读取行为变化却引入双真源（v3 ⚑3 评审裁定） | P2 需要 provenance 存储时**整体**做：读取切换 + 一致性测试，不做中间态 |
| N:1 多源绑定 / 跨源身份合并 | 无实体对齐会双算 | 身份方案（business key/匹配规则） |
| 策略完整代数 | 真实角色 2 个 | 使用流证明需求 |
| CQ 自动建度量 | I4 闭环先到「报告+建议」 | 报告证明建议可被人工采纳后再自动化 |

---

## 9. ⚑ v4 遗留挑战点（评审重点）

1. **强制确认（G3a）的指纹稳定性**——警告文本任何措辞变化都会使已确认指纹失效，客户升级后被再次拦一次。缓解：指纹 = sha256(结构化事实)（对象+列+取值集合），文案变化不换指纹。评审验证：改文案重发是否仍通过。
2. **异步校验的降级语义**——`ontology:baseline:verify` 失败（源库不可达）不能标 degraded（那是平台故障不是语义漂移）。区分：比对不一致=degraded；执行失败=重试+告警，不改状态。
3. **异步画像的窗口期**——新绑定发布后画像未跑完（≤MAX_AGE 无画像）→ 闸全降级 warning，窗口期约等于任务延迟。评审可挑战：是否接受「发布后 X 分钟内语义门禁是盲的」。
4. **ir_rule 组映射的客户配置成本**——res_groups→本体成员映射靠人工，映射错=越权/误拒。缓解：dry_run byGroup 报告 + 组名预填 + 派生默认 draft。评审可挑战：是否应在 P2 增加「映射校验用例」（每组一条探针查询）。

---

## 10. 待核实清单（0.5 天）

| # | 事项 | 验证命令 | 影响 |
|---|---|---|---|
| F1 | cube-query metadata `sql` 字段现状 | `grep -n "\"sql\"" internal/ontology/cube_query.go internal/agent/tools/kg_published.go` | P1 计划起点 |
| F2 | IRI 是否进 REST | `grep -rn "weknora.dev/kg" internal/ontology/handler*.go` | P1 diff id 形态 / P3 覆盖寻址 |
| F3 | OWL/TTL 导入入口 | `ls internal/ontology/ \| grep -i "import\|rdf"` | P3 导入复用面 |
| F4 | agent 工具日志表与保留期 | `grep -rn "agent_steps\|AgentStep" internal/im/service.go internal/agent/ \| head -5` | P3 使用流 |
| F5 | 187 条 ir_rule 可翻译率 + byGroup | P2 dry_run | P2 范围裁决 |

---

## 11. 与前版差异（v4 裁决表）

| 议题 | 01 方案 | v2 | v3 | **v4（最终）** |
|---|---|---|---|---|
| P0 | Binding 先行 | 门禁先行 | 门禁先行（同步画像） | 门禁先行 + **异步画像** + **强制确认** + **基线异步校验** |
| 画像安全 | — | — | 未处理掩码列 | **掩码列跳过（skip_reason=masked）**，单次扫描消除双子集不一致，截断时不硬拦 |
| planId | — | — | 含 createdAt（自相矛盾） | **canonical 语义哈希**，同参数同版本同 planId |
| Binding | N:1 先行 | 1:1 | 1:1 双写 | **整体删除**，待 P2 provenance 需求时整体做 |
| ir_rule | domain_force 平移 | — | 平移（漏组） | **组+global 组合语义**、perm_read 过滤、byGroup dry_run、宁严勿松红线 |
| 沙盘断言 | — | — | 场景脚本 tool_text_contains | **平台级 G6c 声明式 delta 断言** |
| 核心层 | 从零+导入 | — | 打包复用 | **IRI 寻址覆盖语义**（客户>core，歧义报错），验收含覆盖用例 |

## 12. 排期

| 阶段 | 周 | 出口 | 回滚 |
|---|---|---|---|
| P0 | 2 | §4.6 A1–A9 | `ONTOLOGY_SEM_{PROFILE,GATE,BASELINE,NO_SILENT_ZERO}=off` 逐个回退 |
| P1 | 2 | §5.3 B1–B3 | `ONTOLOGY_SEM_IR=off` 回现场拼计划 |
| P2 | 3（含 dry_run 立项） | §6.4 C1–C5 | dry_run 不落库；effectivePolicy 开关 |
| P3 | 3+持续 | 含覆盖生效用例的客户接入 ≤1 天 | core pin 旧版本 |

## 13. 修订记录（v3 → v4）

| 评审条目 | 处置 |
|---|---|
| ①画像泄露掩码/PII | **采纳**：掩码列跳过 + 长文本跳过 + 64 字符截断（4.1 安全节） |
| ②硬拦建立在采样上 | **采纳**：单次扫描出 top_values+hit_rows；硬拦前置「新鲜且 truncated=false」，否则降级（4.2 + 验收 A2） |
| ③画像卡同步发布 | **采纳**：画像全异步（asynq 两任务），发布只消费新鲜画像，MAX_AGE 缺失降级（4.1 异步化） |
| ④planId 含 createdAt | **采纳**：canonical 语义哈希，排除运行时字段（5.1 + 验收 B1/B2 重写） |
| ⑤Binding 双写 | **采纳删除**：移入 §8，解锁条件=P2 provenance 需求（P1 缩编至 2 周） |
| ⑥ir_rule 漏组/global | **采纳**：组合语义 + perm_read 过滤 + byGroup dry_run + 宁严勿松红线（6.1 + 验收 C3/C4） |
| 事故缺口 I5 | **采纳**：平台级 G6c 声明式 delta 断言（4.5 + 验收 A6） |
| 事故缺口 I4 | **采纳（报告级）**：G6b CQ 覆盖检查；自动建度量入 §8 解锁条件 |
| ⚑1 G3a 软提示不够 | **采纳替代方案**：强制确认 acknowledgedWarnings + 审计（4.2 + 验收 A4） |
| ⚑2 基线残余风险 | **采纳**：发布后异步校验 → degraded（4.3.2 + 验收 A8） |
| ⚑3 双写 | 同 ⑤ |
| ⚑4 排序 | 维持：三闸拦 I1/I2/I3，Binding 一条不拦（评审同意） |
| 事实分歧 B6 | **评审 agent 正确**：metadata 已含 RowScope（cube_query.go:60），v4 基线与计划 schema 已对齐 |
| 事实分歧 B9 | **v3 命令正确**，评审 agent 查错路径：包在 `internal/ontology/dbinspector`；v4 已标全路径（B9） |

---

## 14. 试点冻结与验收单（2026-11-23 拍板:停止改,开始生产）

**分档判定**（验收方,以证据为准）:T0 内部演示/受控 POC ✅ 已足够;T1 单客户试点(只读、
单域、有值守)补 3 件卫生工作后可启动;T2 对外交付/过安全评审的差距是**交付工程**
(组授权、容量/并发验证、RTO/RPO 演练、runbook),不加产品分,没有就签不了合同。
SSO **不是交付硬门槛**(2026-11-23 修正):本地账号+角色+审计对试点与中小客户够用;
中大型客户安全政策强制 IdP 时再排,且优先钉钉/企微扫码或 LDAP(比完整 SSO 联合登录
便宜一个量级),按合同条款出现时逐单决策。

**已完成的 T1 卫生包**:
| # | 项 | 落点 |
|---|---|---|
| 1 | 出站 TLS 默认校验(安全默认倒正,自签源显式 opt-out) | `insecureTLS` + `ONTOLOGY_ALLOW_INSECURE_TLS` |
| 2 | 备份/恢复脚本 + 实弹演练(恢复到一次性库:50 对象/81 版本/338 画像完整) | `deploy/ontology/ops/{backup,restore}.sh` |
| 3 | 聚合健康端点(public healthz)+ 可 cron 检查脚本 | `/api/v1/ontology/healthz` + `ops/check.sh` |
| 债 | 行动运行保留(终态超期清,非终态不动) + 投影自愈测试窗 5s→20s | `StartRetentionWorker` + 测试 |

**冻结规则**:功能冻结(P2-③ 派生/effectivePolicy、P3 core/dbt/semantic_health 一律挂起,
等试点反馈;N:1 多源、策略代数、OWL 推理维持 §8 不做);只修试点暴露的 bug。

**试点验收单**(写死,4 周后对账):
- 20 道真实业务问题 ≥ 18 对(答案以客户源库为准,不接受"模型说得通"),其中**计数类问题
  (多少张/多少单)必须由 count 指标回答**——明细行数 ≠ 单据数,禁止数明细充当计数
  (2026-11-23 E2E 实测教训:订单数曾答 34=明细行,真值 29=state=sale 订单数,根因是
  语义层缺 count 指标,补「订单数」+ 白名单 + 提示词计数规则后修复);
- 5 个治理场景全过,**遵循 WeKnora 空间设计(2026-11-24 裁定,交付边界=空间)**:
  行域按受众隔离(每受众一个空间,行域固化在对象 where——华东 54,860.50 /
  芝加哥 21,000.00 实测一致)、掩码在模型、越权=平台 403(空间成员之外)、
  禁止自批、空口径 422;模块内域级授权层保留代码但交付默认不启用
  (`ONTOLOGY_ENFORCE_DOMAIN_GRANTS=false` 即纯空间语义);
- P95 查询延迟 ≤ 60s(含治理链路);平台侧实测下限:10 万订单/40 万行、8 并发
  直连受治理查询 P95 8.3s、零错误(2026-11-24 容量/并发实测,见 runbook §7.2);
- 运行卫生:每日备份成功、check.sh 告警为零误报、恢复演练一次通过;
- 期间只记录不排新功能;通过 = "生产可用"成立,不通过 = 用失败清单决定下一步。

**取证口径注**:行动运行表(`ontology_action_runs`)按保留策略滚动清理终态记录(默认 30 天),
**不是审计载体**——审计事实以 `ontology_audit_logs` 为准;验收"运行卫生"一项的取证以审计表
与每日备份为准,不依赖行动运行表的历史。
