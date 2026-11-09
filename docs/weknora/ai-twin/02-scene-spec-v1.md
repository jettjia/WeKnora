# Scene Spec v1 协议

> 状态：v1.0 已落地  
> 代码：`internal/ontology/twinspec/spec.go`  
> Schema：`internal/ontology/twinspec/scene-spec.schema.json`  
> 前端类型：`frontend/src/ontology/twin/spec.ts`

---

## 1. 为什么以 Scene Spec 为源

AI 生成一张 HTML 大屏，企业无法做版本 diff、数据权限、评审和回滚。Scene Spec 解决的是“场景是什么”，HTML 只解决“这一版怎么画”。

- **可治理**：Spec 可读、可 diff、可评审。
- **可复现**：Spec + Renderer 版本 + Skill 版本 = 可重渲染。
- **数据安全**：Spec 只写绑定，不写数据；渲染时按查看者取数。
- **可扩展**：新增区块/组件靠 Renderer/Skill，不改产品代码。
- **成本可控**：LLM 只生成小体积 Spec，不生成大段 HTML；数据刷新不调用模型。

## 2. 设计原则

1. **无业务数据**：Spec 只允许布局、绑定、过滤条件、格式化、阈值和文案；禁止嵌入数据集。
2. **语义绑定**：对象、属性、关系、指标使用本体中的机器名，不使用 SQL。
3. **受控交互**：交互只允许命令枚举，不能写任意脚本。
4. **默认最小权限**：`permissions.view.mode` 默认 `domain_grant`；所有权限服务端二次校验。
5. **显式版本**：`schemaVersion`、`renderer.version`、Skill 版本必须可追溯。
6. **安全默认**：`custom-html` 是实验能力，生产默认关闭；任何情况下都在沙箱 iframe 中渲染。

## 3. 顶层结构

```json
{
  "schemaVersion": "1.0",
  "scene": { "id": "...", "name": "...", "domainId": "..." },
  "layout": { "type": "grid", "columns": 12 },
  "sections": [],
  "interactions": [],
  "dataPolicies": {},
  "permissions": {},
  "renderer": { "name": "twin-renderer", "version": "1.0.0" },
  "skills": [],
  "theme": {},
  "metadata": {}
}
```

| 字段 | 必填 | 说明 |
|---|---|---|
| `schemaVersion` | 是 | 当前仅 `1.0` |
| `scene` | 是 | 场景身份：id、name、domainId |
| `layout` | 是 | 12 列网格布局 |
| `sections` | 是 | 1–24 个区块 |
| `interactions` | 否 | 最多 50 条受控交互 |
| `dataPolicies` | 是 | 刷新、行数、掩码、过期 |
| `permissions` | 是 | 查看模式与允许交互 |
| `renderer` | 是 | 渲染器名称/版本 |
| `skills` | 否 | 生成时使用的 WeKnora Skill 及版本 |
| `theme` | 否 | 设计系统/品牌；缺省为 `industrial-light`（与 WeKnora 默认浅色主题一致），可显式选 `industrial-dark` |
| `metadata` | 否 | 生成来源、作者、模板版本 |

## 4. 区块类型

| 类型 | 用途 | 必需绑定 | 关键 props |
|---|---|---|---|
| `kpi-grid` | KPI 指标卡 | 至少 1 个 `metric` | `columns`、`showTrend` |
| `status-board` | 对象状态板 | 1 个 `object_set`，必须有 `labelAttr` + `statusAttr` | `groupByStatus`、`showCount` |
| `relation-topology` | 关系拓扑 | 1 个 `graph`，必须有 `rootObject` + `relations` | `layout`、`colorBy` |
| `alarm-list` | 告警列表 | 1 个 `object_set`，必须有 `labelAttr` + `statusAttr` | `sort`、`showSource` |
| `instance-table` | 实例明细表 | 1 个 `object_set`，建议 `labelAttr` | `columns`、`pageSize` |
| `trend-chart` | 指标趋势 | 1 个 `metric_series` + `window` | `chart` |
| `distribution-chart` | 分布图 | 1 个 `object_set` + `groupBy` | `chart`、`stacked` |
| `text-note` | 说明/备注 | 无 | `text`（必填） |
| `custom-html` | 实验自定义片段 | 无 | 仅 `html`，生产默认禁止 |

区块字段：

- `id`：场景内唯一。
- `span`：1–布局列数；默认整行。
- `height`：1–24 个网格行；默认 2。
- `order`：排序。
- `props`：渲染器参数，≤32KB。
- `bindings`：语义绑定数组。
- `html`：仅 `custom-html` 使用，≤128KB。

## 5. 绑定类型

| kind | 必填 | 说明 |
|---|---|---|
| `metric` | `ref` | 单指标，`ref` 形如 `metric:device_total` |
| `metric_series` | `ref` + `window` | 时间序列，`window` 形如 `7d`、`24h` |
| `object_set` | `object` | 对象集合，可带 `filter`、`limit`、`attributes` |
| `object_detail` | `object` | 单对象详情 |
| `graph` | `rootObject` + `relations` | 关系子图，`depth` 1–3 |
| `relation_list` | `object` + `relations` | 关系清单 |

通用字段：

- `labelAttr`：显示名称属性。
- `statusAttr`：状态属性。
- `groupBy`：分组属性。
- `attributes`：表格/详情展示属性，最多 50。
- `filter`：结构化过滤，见下。
- `limit`：默认 `dataPolicies.maxRowsPerSection`。
- `format`：number/percent/currency/duration/date/text。
- `thresholds`：指标阈值到语义色（ok/warn/alarm/neutral）。

### 5.1 过滤器

```json
{ "field": "status", "op": "in", "values": ["告警", "离线"] }
```

- `op`：eq、neq、in、not_in、contains、gt、gte、lt、lte、between。
- `in/not_in` 必须有 `values`，最多 50 个标量。
- `between` 必须有 `min`/`max`。
- 没有表达式字段，服务端翻译为白名单参数化查询，永不接受自由 SQL。

## 6. 交互

```json
{
  "id": "open-device",
  "event": "select",
  "source": "status",
  "command": "open-object",
  "target": { "object": "Device", "idFrom": "selection" }
}
```

| command | 说明 | 额外要求 |
|---|---|---|
| `open-object` | 打开对象详情 | `target.object` |
| `filter` | 设置筛选 | `target`/`prompt` |
| `drilldown` | 下钻 | `target.section` |
| `ask-ai` | 带上下文问 AI | `prompt` |
| `switch-scene` | 切换场景 | `sceneId` |
| `refresh` | 刷新数据 | 无 |
| `open-sandbox` | 进入推演（L3） | 需功能开关 |
| `request-action` | 请求业务行动（L4） | `actionId` 必须在 `permissions.interactions.actions` 中 |

事件：`select`、`click`、`hover`、`load`。交互不允许携带任意脚本或 URL。

## 7. 数据策略

```json
{
  "refresh": { "mode": "interval", "intervalSeconds": 30 },
  "maxRowsPerSection": 500,
  "masking": { "policy": "field-level", "smallCellSuppression": 5 },
  "staleAfterSeconds": 120
}
```

校验：

- `intervalSeconds` 5–3600。
- `maxRowsPerSection` 1–5000。
- `staleAfterSeconds` 0–86400，且不小于刷新间隔。
- `smallCellSuppression` 0–100；聚合结果小于阈值不展示。

## 8. 权限声明

```json
{
  "view": { "mode": "domain_grant" },
  "interactions": { "drilldown": true, "askAi": true, "actions": [] }
}
```

- `domain_grant`：查看者必须拥有域授权（默认）。
- `scene_acl`：场景级 ACL。
- `public_link`：带过期和范围的分享链接；服务端仍按链接主体鉴权。
- `permissions` 只是声明，不是授权；服务端每次渲染/交互都要重新校验。

## 9. 渲染器与 Skill

- `renderer.name/version` 必须存在且兼容。
- `skills[]` 记录生成时使用的 WeKnora Skill 名称/版本/角色；渲染器不执行它们。
- Skill 升级不自动改变已发布场景；再生成时使用新版本，必须重新评审。
- 自定义组件必须由 Renderer 注册，不能在 Spec 中内联任意脚本。

## 10. 校验规则

### 10.1 结构校验

- JSON 解析拒绝未知字段。
- 大小 ≤256KB；`custom-html` ≤128KB；`props` ≤32KB。
- ID 格式、唯一性；区块数/绑定数/交互数/Skill 数上限。
- 区块类型与绑定类型匹配；必需绑定/属性齐全。
- 指标/窗口/版本/颜色格式。
- 过滤器/阈值枚举与范围。
- 品牌 Logo 仅允许内联 png/jpeg/webp data URI。

### 10.2 语义校验

`twinspec.ValidateSemantic` 检查：

- 对象存在且已发布（`HasObject`）。
- 属性存在（`HasAttribute`）。
- 关系存在（`HasRelation`）。
- 指标存在（`HasMetric`）。
- 调用方必须先校验用户对域的读取权限。

### 10.3 安全校验

- `custom-html` 禁止脚本、外链、iframe/object/embed/form、内联事件、网络 API、存储 API。
- 渲染器仍必须使用独立域 + CSP + `sandbox="allow-scripts"`，校验器不是沙箱替代品。

## 11. 版本与兼容

- `schemaVersion` 变更 = 不兼容变更，需要迁移器。
- Renderer 升级必须通过黄金场景回归；旧 Spec 必须可重渲染。
- 发布版本冻结 Spec、Renderer、Skill 版本；回滚只切指针。
- 本体 schema 变更时，渲染前做绑定兼容检查；缺失绑定显示降级态并告警。

## 12. 反模式

- 在 Spec 里放业务数据数组。
- 用 `ref` 或 `props` 传 SQL/表达式。
- 把 HTML 当版本源，Spec 只是附件。
- 自由生成的 HTML 直接发布。
- 只记录选择的 Skill，不记录实际调用的 Skill。
- 页面里的数字来自生成时快照，而不是查看者实时数据。

## 13. 最小示例

```json
{
  "schemaVersion": "1.0",
  "scene": {
    "id": "scene-device-ops",
    "name": "设备维保运行台",
    "domainId": "domain-equipment"
  },
  "layout": { "type": "grid", "columns": 12 },
  "sections": [
    {
      "id": "kpi",
      "type": "kpi-grid",
      "span": 12,
      "height": 2,
      "bindings": [
        { "id": "total", "kind": "metric", "ref": "metric:device_total" },
        { "id": "alarms", "kind": "metric", "ref": "metric:open_alarm" }
      ]
    },
    {
      "id": "status",
      "type": "status-board",
      "span": 8,
      "height": 4,
      "bindings": [
        {
          "id": "devices",
          "kind": "object_set",
          "object": "Device",
          "labelAttr": "name",
          "statusAttr": "status",
          "limit": 200
        }
      ]
    },
    {
      "id": "trend",
      "type": "trend-chart",
      "span": 4,
      "height": 4,
      "bindings": [
        {
          "id": "alarm-trend",
          "kind": "metric_series",
          "ref": "metric:alarm_count",
          "window": "7d",
          "granularity": "day"
        }
      ]
    }
  ],
  "dataPolicies": {
    "refresh": { "mode": "interval", "intervalSeconds": 30 },
    "maxRowsPerSection": 500,
    "masking": { "policy": "field-level", "smallCellSuppression": 5 },
    "staleAfterSeconds": 120
  },
  "permissions": { "view": { "mode": "domain_grant" } },
  "renderer": { "name": "twin-renderer", "version": "1.0.0" },
  "theme": { "designSystem": "industrial-light" }
}
```