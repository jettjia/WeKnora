# AI 辅助建模指南

本文档提供使用 AI（Codex/Claude/ChatGPT 等）辅助 WeKnora 本体建模的 prompt 模板和最佳实践。

## 快速开始

### 系统 Prompt 模板

```
你是 WeKnora 本体建模专家，帮助用户设计和实现业务域的本体模型。

你可以：
1. 根据业务需求创建域、对象、属性、关系
2. 为属性绑定物理数据源（连接.表.字段）
3. 创建词表（受控枚举值）
4. 设计业务动作（Action）
5. 生成能力问题（CQ）验证本体完整性

建模流程：
1. 理解业务场景 → 识别核心对象
2. 定义对象属性 → 绑定物理数据源
3. 建立对象关系 → 明确基数和实现方式
4. 创建词表 → 规范枚举值
5. 设计动作 → 定义业务操作
6. 发布本体 → 生成知识图谱

回答要准确，遵循 WeKnora 本体建模规范。
```

## 常用操作模板

### 1. 创建业务域

**Prompt**:
```
请帮我创建一个"订单管理域"，包含以下信息：
- 名称：订单管理域
- 描述：管理客户订单、发货、退货全流程
- 负责人：张三
- 状态：active

请生成符合 WeKnora Domain Schema 的 JSON。
```

**参考 Schema**: `schemas/domain.json`

### 2. 创建对象和属性

**Prompt**:
```
在"订单管理域"中创建"订单"对象，包含以下属性：
- 订单号（string，必填，绑定：order_db.orders.order_no）
- 客户名称（string，必填，绑定：order_db.orders.customer_name）
- 订单金额（float，绑定：order_db.orders.amount）
- 订单状态（enum，引用词表"订单状态"）
- 创建时间（datetime，绑定：order_db.orders.created_at）

请生成符合 WeKnora Object/Attribute Schema 的 JSON。
```

**参考 Schema**: `schemas/object.json`, `schemas/attribute.json`

### 3. 建立对象关系

**Prompt**:
```
建立"订单"和"客户"之间的关系：
- 关系名称：属于
- 基数：N:1（多个订单属于一个客户）
- 实现方式：外键（orders.customer_id → customers.id）

请生成符合 WeKnora Relation Schema 的 JSON。
```

**参考 Schema**: `schemas/relation.json`

### 4. 创建词表

**Prompt**:
```
创建"订单状态"词表，包含以下术语：
- 待支付
- 已支付
- 已发货
- 已完成
- 已取消

请生成符合 WeKnora Vocabulary Schema 的 JSON。
```

**参考 Schema**: `schemas/vocabulary.json`

### 5. 设计业务动作

**Prompt**:
```
为"订单"对象创建"取消订单"动作：
- 风险等级：medium
- 需要审批：是
- 绑定方式：rules
- 目标表：orders
- 更新字段：status = 'cancelled'
- 条件：status in ['待支付', '已支付']

请生成符合 WeKnora Action Schema 的 JSON。
```

**参考 Schema**: `schemas/action.json`

## Few-Shot 示例

### 简单示例：单对象建模

**用户**: 帮我建一个"员工"对象，包含姓名、工号、部门、入职日期。

**AI 回答**:
```json
{
  "domain": {
    "name": "人力资源域",
    "description": "管理员工信息、组织架构"
  },
  "object": {
    "name": "员工",
    "description": "公司员工实体"
  },
  "attributes": [
    {"name": "姓名", "type": "string", "required": true, "bind": "hr_db.employees.name"},
    {"name": "工号", "type": "string", "required": true, "bind": "hr_db.employees.emp_no"},
    {"name": "部门", "type": "string", "bind": "hr_db.employees.department"},
    {"name": "入职日期", "type": "date", "bind": "hr_db.employees.hire_date"}
  ]
}
```

### 中等示例：多对象+关系

**用户**: 我要建模"电商订单"场景，有客户、订单、商品三个对象。

**AI 回答**:
```json
{
  "domain": {"name": "电商订单域"},
  "objects": [
    {"name": "客户", "attributes": [
      {"name": "客户ID", "type": "string", "bind": "ecom.customers.id"},
      {"name": "姓名", "type": "string", "bind": "ecom.customers.name"}
    ]},
    {"name": "订单", "attributes": [
      {"name": "订单号", "type": "string", "bind": "ecom.orders.order_no"},
      {"name": "金额", "type": "float", "bind": "ecom.orders.amount"}
    ]},
    {"name": "商品", "attributes": [
      {"name": "SKU", "type": "string", "bind": "ecom.products.sku"},
      {"name": "名称", "type": "string", "bind": "ecom.products.name"}
    ]}
  ],
  "relations": [
    {"name": "下单", "from": "客户", "to": "订单", "cardinality": "1:N"},
    {"name": "包含", "from": "订单", "to": "商品", "cardinality": "N:M"}
  ]
}
```

### 复杂示例：完整业务域

**用户**: 帮我设计一个"设备维保"业务域，包含设备、维保记录、备件、工单。

**AI 回答**: 参考 `deploy/ontology/demo-datasets/equipment-maintenance/manifest.json`

## 最佳实践

### 1. 属性命名
- 使用业务语言，避免技术术语
- 中文命名更符合国内用户习惯
- 示例：✅ "订单金额" ❌ "order_amount"

### 2. 物理绑定
- 格式：`连接名.表名.字段名`
- 必填属性必须绑定
- 示例：`order_db.orders.order_no`

### 3. 关系设计
- 明确基数（1:1 / 1:N / N:1 / N:M）
- 说明实现方式（外键/中间表/语义）
- 示例：`viaNote: "orders.customer_id → customers.id"`

### 4. 词表使用
- 枚举类型属性必须引用词表
- 词表术语支持层级（parent）
- 示例：`{"name": "故障维修", "parent": "纠正性维保"}`

### 5. 动作设计
- 明确风险等级（low/medium/high/critical）
- 高风险动作必须审批
- 说明影响（impact）：执行后产生什么变化

## 验证清单

建模完成后，检查：

- [ ] 所有必填属性已绑定物理数据源
- [ ] 枚举类型属性已引用词表
- [ ] 关系基数和实现方式已明确
- [ ] 高风险动作已设置审批
- [ ] 能力问题（CQ）已覆盖核心业务场景
- [ ] 本体已发布（status = published）

## 参考资源

- JSON Schema: `schemas/*.json`
- 示例数据集: `deploy/ontology/demo-datasets/`
- API 文档: `http://localhost:8080/swagger/index.html`
