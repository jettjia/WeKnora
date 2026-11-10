# Cube 行范围继承与脱敏成员输出

日期：2026-11-10
范围：`internal/ontology/cube_policy.go`、`cube_runtime.go`、`cube_query.go`、`cube_capabilities.go`、`frontend/src/ontology`

## 背景

2026-11-05 的验收记录了两个缺口：

1. **按对象的读取策略不会跨关联组合。** 订单策略限定 `订单组织=orgA`，客户策略限定
   `客户组织=orgA`，但一张组织是 orgA、客户属于 orgB 的订单仍会被返回：订单策略
   只看订单自己的列，客户侧策略在该查询里没有可约束的成员。当时只能在演示数据集里
   冗余一个 `customer_org` 列绕过去 —— 这要求业务模型为治理改写，不能推广。
2. **带掩码标记的成员在 Cube 路径整体不可用。** 行为本身安全（fail-closed，不会
   输出明文），但业务上一列只要标了脱敏就完全查不了，包括它作为明细展示列。

## 决策

两项都由管理员在策略里显式选择，不改变既有策略的语义或指纹：

- **行范围继承默认关闭**：`inheritRelationIds` 为空/缺省时行为与之前完全一致。
- **掩码成员只能作明细输出列**：值由后端 `maskValue` 渲染；筛选、排序、分组、
  主键、关联键、指标输入仍一律拒绝。

## 行范围继承

策略新增 `inheritRelationIds`（`omitempty`，最多 8 个，去重、排序）：

- 保存时校验该 relation 是本对象已保存 Cube 映射中的 join，且关系是
  `many_to_one` / `one_to_one`。一对多会放大源行，一律拒绝。
- `cubeMaterialFor` 用**已发布产物**重新校验一次：重新发布把关系改成一对多后，
  旧策略会整体判为不可用，不会悄悄放宽。
- 查询规划从根对象出发**传递闭包**收集继承关系（订单 → 客户 → 区域），
  然后：
  - 把继承的 relation 加入 join 集合（目标策略必须存在，否则整条查询失败）；
  - 对目标端关联键追加 `set` 筛选。Cube 的 RLS 按查询涉及的每个 cube 施加行级
    策略，`set` 让目标 cube 进入查询；目标行不可见时内连接丢弃该源行。
  - 目标 cube 仅用于行范围，不进入输出列、不进入排序兜底字段。
- 因为继承边都是多对一/一对一，内连接只会删行不会复制行，聚合指标口径不变。
- 继承关系与调用方显式请求的 `relationIds` 去重合并；目标键必须在当前策略里
  授权且未掩码，否则查询失败（fail-closed，不回退到无范围查询）。

## 掩码成员输出

- 授予（`attributeIds`）允许包含掩码成员，但 `cubeMaterialFor` 把它们作为
  "仅输出"维度放进 `includes`：Cube 能看到该成员，但不放进任何指标。
- 查询规划新增 `maskedOutput`：只接受 `detail` 的 `attributeIds`；
  排序、分组、筛选、主键、关联键、指标输入一律走原有 `attribute`（拒绝掩码）。
- 返回行按 `maskValue`（mask / hash）在**后端**渲染每个单元格，Cube 从不负责掩码
  或按明文值过滤。数值单元格也按字符串脱敏，不会透出原数值。
- 能力检查（`capabilityObjectDependencies`）相应放宽：掩码非主键成员不再让对象
  判为 blocked，但掩码变化仍会改变依赖指纹。

## 前端

- 策略编辑器：授予属性下拉包含掩码成员并标注"仅明细输出，服务端脱敏"；
  新增"行范围继承"多选，只列当前映射里可继承的 join；关闭继承时不写该字段。
- `cubePolicyError` 区分"可授予"与"可用作范围/排序"：掩码字段可授予，
  不能作行筛选或查询成员；继承 id 必须是可继承 join。
- 文案 zhCN/enUS 同步，其余语言继承默认。

## 验证

- 单测：继承策略编解码（旧策略 JSON 形状与指纹不变）、join 类型判定、
  保存校验、发布后失效、传递闭包、目标策略缺失/键未授权/键被掩码三种 fail-closed、
  继承后不返回目标列、聚合也被约束、掩码明细输出（字符串与数值）。
- 真实 Cube 1.8.18 + MySQL 8.4.6（`-tags disposable_db`）：
  - `TestDisposableCubeInheritedRowScope`：订单 15（订单组织 orgA、客户 B01 属于
    orgB）在开启继承后从 8 行降到 7 行被剔除；返回列仍只有调用方选择的列。
  - `TestDisposableCubeMaskedDetailOutput`：掩码金额以 `maskValue` 返回；
    按掩码列排序、筛选、分组仍返回 `ErrInvalid`。
  - 两个 fixture 的容器/网络均按精确归属创建并清理。
- 回归：`go test ./internal/ontology/`（含全部 Cube 单测）、`go build ./...`、
  `go vet ./...`；前端 `npm run type-check`、`npm test`（2692 通过 / 1 跳过）、
  `npx tsx --test src/ontology/components/CubeWorkbench.test.ts`（16/16）。

## 星界与取舍

- 继承只覆盖 Cube 映射里声明过的 join；未映射的关联不推断。
- 继承是内连接语义：目标行不存在（外键悬空）时源行也被隐藏。这与"关联对象不可见"
  一致，但会把悬空外键的订单一起藏起来；需要显式保留时应改用本对象上的可空范围
  而不是继承。
- 掩码值不支持下游筛选/排序，因此不能做"按掩码列分组再计数"这类分析。
- 掩码成员仍会以掩码形式进入 `includes`，因此该列的基数信息（不同取值个数）
  对 Cube 可见；这不是数据泄露，但统计信息可被用于估算。