# Twin Data Contract

The platform injects a JSON object as `window.__TWIN_DATA__` before the scene
HTML runs. It is a **viewer-scoped, masked snapshot** resolved at render time.
The scene must not fetch anything else.

## Shape

```json
{
  "schemaVersion": "1.0",
  "sceneId": "scene-...",
  "sceneTitle": "设备维保运行台",
  "domainId": "domain-...",
  "domainName": "设备维保域",
  "generatedAt": "2026-10-29T10:00:00+08:00",
  "dataAsOf": "2026-10-29T10:00:00+08:00",
  "degraded": false,
  "error": "",
  "stats": {
    "entities": 16,
    "objects": 6,
    "relations": 8,
    "alarms": 2,
    "warns": 3,
    "health": 87
  },
  "kpis": [
    { "id": "entities", "label": "实体总数", "value": 16 },
    { "id": "alarms", "label": "告警", "value": 2, "tone": "alarm" },
    { "id": "health", "label": "健康分", "value": 87, "unit": "分", "tone": "warn" }
  ],
  "objects": [
    {
      "name": "设备",
      "alias": "工业设备",
      "count": 12,
      "alarmCount": 1,
      "warnCount": 2,
      "statusCounts": { "运行": 8, "待机": 2, "告警": 1, "离线": 1 },
      "tone": "warn",
      "columns": ["设备名称", "运行状态", "温度"],
      "rows": [
        { "设备名称": "A-01", "运行状态": "运行", "温度": "62" },
        { "设备名称": "A-02", "运行状态": "告警", "温度": "88" }
      ]
    }
  ],
  "relations": [
    { "name": "设备工单", "from": "设备", "to": "工单" }
  ],
  "statusBars": [
    { "status": "运行", "count": 8 },
    { "status": "待机", "count": 2 }
  ]
}
```

## Rules

1. **Viewer-scoped**: the same scene may inject different data for different
   viewers. Never cache it across users or write it to storage.
2. **Masked**: `rows` already apply field masking. Render values as-is; never
   attempt to unmask, join or infer hidden fields.
3. **Samples, not totals**: `rows` is a bounded sample (typically ≤12 per
   object). Use `count` / `stats` for totals, not `rows.length`.
4. **No fabrication**: if a field, object or KPI is absent, show an empty state.
   Do not invent values, statuses or trends.
5. **Degraded mode**: when `degraded` is true, show a visible banner using
   `error` and `dataAsOf`; keep the last known layout, do not pretend it is live.
6. **Freshness**: display `dataAsOf` in the header/footer. If the timestamp is
   old, show a stale indicator.
7. **Tone mapping**: `ok` → green, `warn` → amber, `alarm` → red, `idle`/empty
   → muted. Pair tone with text, never color alone.
8. **Safe rendering**: use `textContent`/DOM APIs. Do not put business values
   into `innerHTML` or inline event handler strings.
9. **No network**: do not fetch `/api/...` or any URL. The payload is the only
   data source.
10. **Stable keys**: use object `name` and row label/ID for keys, not array
    indices, when building interactive lists.


## Scene Spec section contract

The platform validates section/binding shapes before a version can be adopted.
The bundled `scripts/validate.py` enforces the same table locally.

| section | binding kind | required fields |
|---|---|---|
| `kpi-grid` | `metric` ×1+ | `ref: metric:<name>` |
| `status-board` | `object_set` ×1 | `object`, `labelAttr`, `statusAttr` |
| `relation-topology` | `graph` ×1 | `rootObject`, `relations`, `depth` 1-3 |
| `alarm-list` | `object_set` ×1 | `object`, `labelAttr`, `statusAttr` |
| `instance-table` | `object_set` ×1 | `object`, `labelAttr` |
| `trend-chart` | `metric_series` ×1 | `ref`, `window` such as `7d` |
| `distribution-chart` | `object_set` ×1 | `object`, **`groupBy`** |
| `text-note` | none | — |

`groupBy`/`statusAttr`/`object`/metrics must be real ontology names from the
domain inventory. A distribution chart without `groupBy`, a status board
without `statusAttr`, or a topology without relations is rejected by the
server even when the HTML itself renders.

## Suggested rendering

```js
const DATA = window.__TWIN_DATA__ || { schemaVersion: '1.0', degraded: true, error: '无数据' };
const objects = Array.isArray(DATA.objects) ? DATA.objects : [];
const kpis = Array.isArray(DATA.kpis) ? DATA.kpis : [];
const relations = Array.isArray(DATA.relations) ? DATA.relations : [];
const statusBars = Array.isArray(DATA.statusBars) ? DATA.statusBars : [];
```

- KPI cards: label + formatted value + optional unit.
- Status board: one card/row per object; show `statusCounts`.
- Alarms: rows with status containing `告警`, `故障`, `离线`, `异常`; otherwise
  use `alarmCount` and show a summary.
- Trend: only if the scene has time-series data; otherwise use `statusBars`.
- Footer: `DATA.domainName`, `DATA.dataAsOf`, `DATA.stats.health`.

## Empty / degraded examples

```html
<div class="empty">暂无可展示数据</div>
<div class="banner warn">数据暂不可用：{{DATA.error}} · 最后成功 {{DATA.dataAsOf}}</div>
```

Never replace an empty state with random demo data.