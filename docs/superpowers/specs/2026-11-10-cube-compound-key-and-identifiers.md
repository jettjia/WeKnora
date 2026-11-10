# Cube 复合主键与物理标识符

日期：2026-11-10
范围：`internal/cubemodel`、`internal/ontology/cube_mapping.go`、`db_read_target.go`、`frontend/src/ontology`

## 背景

两处限制挡住真实 ERP 接入：

1. **只允许单列主键**。明细分页、行计数和未分组查询都以主键为准；真实明细表
   （订单行、发票行、多租户组合键）普遍是复合主键，之前只能在模型里造一个代理键
   或放弃该表。
2. **只允许 ASCII 物理标识符**。中文表名/列名（`订单`、`订单号`）无法绑定，
   直接报"标识符不安全"。

## 复合主键

- `cubemodel`：`PrimaryKeyIDs` 允许 1..`MaxPrimaryKeyAttributes`（8）个，去重、
  必须是本对象属性。生成器为**每个**键列输出 `primary_key: true`。
- 这是 Cube 自身的复合键表达方式：Cube 把多个 `primary_key` 维度用 AND 组合，
  用于行计数、未分组去重和子查询连接。因此 `COUNT(*)` 与 `SUM` 仍按真实行计，
  不会按第一列重复或折叠。
- 关联端点仍必须是单列主键：生成的 join SQL 是单列比较，无法表达复合键对。
  复合主键对象可以作查询根、可以有自己的指标，只是不能被 join 指向（错误信息
  明确写"single-column primary key"，而不是笼统的"不支持复合主键"）。
- 前端：主键下拉改为多选，校验允许 1..8 个且不重复；`one_to_many`/`one_to_one`
  的源端仍要求恰好一列。

## 物理标识符

- 新公共函数 `cubemodel.ValidPhysicalIdentifierChars`：允许 Unicode 字母、数字、
  `_`、`$`；拒绝所有 SQL 引号（`"` `` ` `` `[` `]` `'`）、Cube f-string 元字符
  `{` `}`、语句分隔与注释符（`;` `--` `/*`）、空白、控制字符和 bidi/格式控制符。
  因为生成物始终加引号，允许数字开头。
- 长度上限：MySQL 64 字节，PostgreSQL 63 字节（避免数据库静默截断）。
- Cube 路径（`cubemodel.validIdentifier`）与直连取数路径
  （`ontology.dbReadIdentifier`）统一调用这一条规则，避免同一个业务模型在两个
  执行器上得到不同结论。
- 标识符一律**原样加引号**，不做任何清洗或改写。

## 验证

- `cubemodel` 单测：复合键为每个键列打 `primary_key`、清单 grain 保留全部列；
  复合键作 join 端点被拒且错误信息指明单列规则；超 8 列被拒；Unicode 表名/列名
  被精确保留；`${...}`、`{{x}}`、`a{b}`、反引号、引号、方括号、控制符、bidi
  覆盖符、超长标识符全部拒绝。
- `ontology` 单测：映射校验接受复合主键、拒绝重复键与超限；`dbReadSQL` 对
  Unicode 标识符生成 `SELECT "订单号" FROM "销售"."订单" LIMIT 1`，对危险字符
  拒绝。
- 真实 Cube 1.8.18 + MySQL 8.4.6（`-tags disposable_db`）：
  - `TestDisposableCubeCompoundPrimaryKey`：`(doc_id, line_no)` 复合键，明细
    3 行各唯一，聚合 `SUM=35.35`、`COUNT=3` 正确。
  - `TestDisposableCubeUnicodeIdentifiers`：`订单(订单号, 客户编号, 金额)`，
    明细 3 行、按客户筛选的 `SUM=300.75` 正确。
  - 两个 fixture 的容器与网络均按精确归属创建并清理。
- 回归：`go test ./internal/cubemodel ./internal/ontology`、`go build ./...`；
  前端 `npm run type-check`、`npm test`（2692 通过 / 1 跳过）、
  `CubeWorkbench.test.ts` 16/16。

## 边界

- 复合键上限 8 列；更宽的键需要在物理层加代理键。
- 复合键对象不能被声明为 join 端点（Cube join SQL 是单列比较），也不能作为
  `many_to_one` 的目标。
- 标识符不做 NFC/NFD 归一：数据库中不同的规范化形式是不同标识符，绑定必须与
  快照一致。
- SQL Server 的方括号引用已从允许集中排除；该方言目前本来也不参与 Cube 生成。