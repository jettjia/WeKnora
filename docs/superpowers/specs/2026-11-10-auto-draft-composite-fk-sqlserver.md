# 自动草稿：复合外键与 SQL Server 结构元数据

日期：2026-11-10
范围：`internal/ontology/auto_draft.go`、`instances.go`、`dbinspector/sqlserver.go`

## 背景

2026-11-06 自动草稿上线时留了两处缺口：

1. **复合外键只保留第一对列。** `autoDraftViaNote` 只写
   `source.col → ref.col`，其余列只落在 Description 里。实例图 `parseViaNote`
   也只认第一对，于是 `(customer_id, region)` 这类复合外键会被当成单列外键，
   连出错误的实体边 —— 比不连更糟。
2. **SQL Server 不读注释、完整类型和外键。** 同类元数据在 MySQL/PostgreSQL 上
   都有，SQL Server 的引导式建模只能拿到窄类型和主键。

## 复合外键

- 写入：`autoDraftViaNote` 输出全部列对，用逗号连接
  （`orders.customer_id → customers.id, orders.status → customers.status`），
  截断到 240 rune。单对仍是原来的经典形式，旧笔记继续可读。
- 解析：新增 `viaPairs`，逗号切分后逐段解析；**任一列对不可解析则整体失败**。
  `parseViaNote` 保留为"恰好一对"的兼容包装，供仍按单对语义使用的地方调用。
- 实例图：
  - `viaKeyExtras` 收集每一对在该侧未绑定的列（原来只收第一列）；
  - 每对必须一侧指向本对象绑定表、另一侧指向**同一个**对端表，否则该关系进
    `Skipped` 并说明原因；
  - 对端下推仍以第一列做 `IN` 收窄，但节点索引与连线判定改用**整键**
    （各列原值以 `\x00` 连接）。整键比较在内存中完成，不产生跨源 SQL。
- 结果：复合外键要么按完整键连出正确的边，要么跳过并给出可读原因。

## SQL Server 结构元数据

- 列：`INFORMATION_SCHEMA.COLUMNS` 左连 `sys.extended_properties`
  （`MS_Description`、`class = 1`）取注释；按
  `CHARACTER_MAXIMUM_LENGTH` / `NUMERIC_PRECISION` / `NUMERIC_SCALE` /
  `DATETIME_PRECISION` 重建完整类型：
  - `varchar/nvarchar/char/nchar/binary/varbinary(n)`，`-1` 渲染为 `(max)`；
  - `decimal/numeric(p,s)`；
  - `datetime2/time/datetimeoffset(n)`；
  - 其余按 `DATA_TYPE` 原样。
- 外键：`sys.foreign_keys` + `sys.foreign_key_columns` 按
  `constraint_column_id` 排序，按约束名聚合成一条关系——与 MySQL/PostgreSQL
  实现一致，复合外键保持成对顺序。
- 注释仍走 `cleanComment`（折叠空白、截断 512 rune）。

## 验证

- `internal/ontology`：`TestViaPairsCompositeForeignKey`（多对解析、部分可解析
  必须整体失败、单对兼容）、`TestViaKeyExtrasCollectsEveryCompositeColumn`、
  `TestAutoDraftPlanCompositeForeignKeyKeepsParseableViaNote`（更新为整键笔记）。
- `internal/ontology/dbinspector`：`TestSQLServerListColumnsCarriesCommentAndFullType`
  （`nvarchar(64)`、`nvarchar(max)`、`decimal(10,2)`、`datetime2(3)`、注释）、
  `TestSQLServerListForeignKeysGroupsCompositeConstraints`，均为 sqlmock。
- 回归：`go build ./...`、`go vet ./...`、`go test ./internal/ontology/
  ./internal/ontology/dbinspector/ ./internal/cubemodel/`。

## 边界

- SQL Server 只做了 sqlmock 级验证，没有真实实例验收（需要接受其 EULA，当前不做）。
- 复合外键的实例连线仍只在单连接内、内存匹配；不产生跨源 join。
- 笔记长度上限 240 rune，超过 8 列对或列名极长时会被截断，截断后解析失败 →
  该关系被跳过（fail-closed），不会退化为部分匹配。
- 仍不猜测未声明外键。