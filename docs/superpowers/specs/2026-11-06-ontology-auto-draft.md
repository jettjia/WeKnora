# 本体自动草稿（确定性结构草稿）

日期：2026-11-06
范围：`internal/ontology`、`internal/agent/tools`、`frontend/src/ontology`
参考：auto-ontology 的 catalog/semantic 编译、业务建模助手

## 背景

检索/目录（`kg_search`/`kg_catalog`）完成后，建模仍停在“人工勾选表 → 对象 + 全 string 属性”：

- `AiDraft` 拒绝空选表（2026-10 用户决定移除无预览的自动归纳）；
- 不生成关系、不做类型映射、不校验域授权；
- 结构快照只有列名/窄类型/主键/可空，没有注释与外键。

auto-ontology 的 catalog/semantic 编译提供了可借鉴的确定性做法：表名归一、列注释复用、
外键→关系、fail-closed 完整性检查。本方案只吸收确定性部分，不引入 LLM 富化。

## 关键决策

1. **预览→应用，planHash 门禁**
   - 预览零写入；应用必须携带预览返回的 `planHash`。
   - 结构或域内草稿变化后哈希失效，返回 409，必须重新预览。
2. **只落草稿**
   - 对象/关系 `status=draft`；不发布、不审批、不执行行动；变更日志 `origin=extract`。
3. **外键列保留为属性**
   - 与 auto-ontology 不同：我们的 Cube join 需要 `FromAttributeID`/`ToAttributeID`，
     实例图也依赖属性绑定；关系是增量语义，不能替代属性。
4. **只使用声明外键**
   - 不按 `*_id` 猜测关系；目标表未选中/缺失保留外键列并给 warning。
5. **不自动脱敏**
   - `matchPII` 命中只标 `sensitive` + warning；`Mask` 由人工确认。
6. **首版不调用 LLM**
   - 业务命名/描述/CQ/指标由建模助手在对话中补充；自动草稿保持可复现、可测试。

## 结构元数据

- `ColumnSchema` 新增 `ColumnType`（完整类型）与 `Comment`；保留 `DataType` 窄类型。
- `ForeignKeySchema` + 可选接口 `ForeignKeyAdapter`；MySQL/PostgreSQL/SQL Server 实现（2026-11-10 补 SQL Server），ClickHouse 空。
- `SnapshotTable` 新增 `Comment`/`ForeignKeys`。
- 注释折叠空白并截断 512 rune；只读元数据，不采样、不读数据行。
- `diffStructure` 仍只比较原有字段，注释/外键变化不触发 `NeedsFix`。
- 能力指纹投影执行相关字段后哈希，避免注释/外键变化使已存 CQ 证据失效。

## 规划规则

- 选表：空 = 快照全部；上限 200；显式选表要求裸表名唯一。
- 对象：`pascal(table)`；别名=表名；描述=表注释，否则“来自连接 X 的表 schema.table（结构草稿）”。
- 属性：保留全部列；`Name=列名`、`Note=列注释/枚举值`、`Required=!Nullable`、
  `Bind=connection.table.column`；类型映射：
  `tinyint(1)/bit(1)/bool → boolean`，`int/serial/year → integer`，
  `decimal/numeric/float/double/real/money → decimal`，`date/datetime/timestamp/time → date`，
  `enum/set → string`（值写进 Note），其余 `string`。
- 关系：声明外键、两端都选中；`N:1`、`fk`、
  `ViaNote=table.column → table.column`（`parseViaNote` 只认箭头，不带 schema，复合键取第一对，
  完整映射写 Description）；单外键用目标对象名，多外键用列名去 `_id` 后 camelCase。
- 既有对象按 `Bind` 合并，只补缺失属性；同名不同 bind → blocker，不覆盖。
- 关联表（≥2 外键且主键列都被覆盖）→ warning，仍按对象 + 多条 N:1 关系生成。

## API

- `POST /domains/:id/auto-draft/preview`（viewer）
  body `{connectionId, tables?}` → `AutoDraftPlan`（objects/relations/issues/counts/planHash）。
- `POST /domains/:id/auto-draft/apply`（editor）
  body `{connectionId, tables?, planHash}` → 应用后的计划；过期哈希 409。
- 旧 `POST /domains/:id/ai-draft` 保留，只做选表直建，不推断关系。

## 助手工具

`ontology_modeling` 新增：

- `auto_draft_preview`：返回压缩计划（counts、issues、对象/关系摘要、planHash）。
- `auto_draft_apply`：必须携带 `plan_hash`；只有用户明确确认后才调用。
- `inspect_table` 补表/列注释与外键摘要。

## 前端

`DomainWorkbench.vue` 的“从连接选对象”改为两步：

- 选表 → “预览草稿”（零写入）；
- 预览显示新增对象/属性/关系、已存在、blockers/warnings、关系列表；
- “应用草稿”携带 planHash；409 提示重新预览；改表选择自动退回选表步。

## 测试

- 规划器：类型映射、外键列保留、复合/多外键、目标未选、关联表、无列、同名冲突、
  既有对象按 bind 合并、PII warning、planHash 稳定、200 表上限。
- 应用：viewer 可预览/不可应用、stranger 被拒、预览零写入、事务写入草稿、
  change origin=extract、审计、二次预览幂等、旧哈希 409。
- 元数据：JSON round-trip、diff 不受注释影响、能力指纹稳定。
- dbinspector：sqlmock 验证 MySQL/PG 的注释、完整类型、复合外键聚合。
- 前端：预览不写、apply 携带 hash、改选择重置、409 回到预览、模板可编译。

## 验证记录（2026-11-06）

- 规划器/应用/元数据/能力指纹：`go test ./internal/ontology -run 'TestAutoDraft|TestSnapshotMetadata|TestCapabilityStructure'` 通过；`-race` 通过；完整 `go test ./internal/ontology/...` 通过（491s）。
- 真实数据库闭环：`go test -tags disposable_db ./internal/ontology -run '^TestDisposableAutoDraftMetadata$'` 通过（PostgreSQL 17.6 + MySQL 8.4.6）。每库均执行真实 `RefreshStructure` → `PreviewAutoDraft` → `ApplyAutoDraft`，得到 2 对象/5 属性/1 关系；容器与网络按精确归属清理。
- dbinspector：MySQL/PostgreSQL 的注释、完整类型、复合外键 sqlmock 测试通过。
- 助手工具：`go test ./internal/agent/tools -run 'TestOntologyModeling'` 通过（预览零写入、apply 写入、旧 hash 拒绝）。
- 前端：`npm test` 2451 通过 / 1 跳过；`npx tsx --test src/ontology/components/C2TableSelection.test.ts` 26/26；`npm run type-check` 通过；`npm run test:ontology-browser` 5/5（真实对话框预览→应用、stale 不产生请求、409 重新预览）。
- 已知未验证：ClickHouse 注释读取未做 disposable 端到端（当前 fixture 的 admin 连接在 ClickHouse 建表阶段报 `Unknown setting 'database'`，发生在读取之前）。SQL Server 注释/外键读取已实现，由 sqlmock 覆盖查询与聚合，未做真实 SQL Server 实例验收（需接受其 EULA，当前不做）。

## 已知边界

- 不做 LLM 业务命名/描述/CQ/指标。
- 不自动设置 Mask，不自动发布，不修改已有草稿。
- 不猜未声明外键；复合外键的 ViaNote 用逗号串起全部列对，实例连线要求整键匹配（任一列对不可解析时整条关系跳过，不会退化成单列匹配）。
- 注释/外键进入结构快照，会随现有连接 API 对查看者可见；已截断且不含数据行。
- SQL Server 读取列注释（`MS_Description`）、完整类型与声明外键（2026-11-10）；ClickHouse 无外键。
- apply 依赖 planHash + 事务内重复检查；并发写入仍有极小窗口，未做行级锁。