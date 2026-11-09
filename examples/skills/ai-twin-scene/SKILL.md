---
name: ai-twin-scene
description: Build a self-contained AI digital twin scene (HTML + embedded Scene Spec) for a WeKnora ontology business domain. Use when the user asks for a 数字孪生/运行大屏/监控场景/运营驾驶舱, or when a twin generation run provides a sceneId, domainId and intent. The skill supplies the design system, data contract, starter template and validator; the agent composes the scene from real ontology objects, attributes, relations and metrics.
---

# AI Twin Scene

Use this skill to produce exactly one artifact: `/workspace/output/index.html`.

The artifact is a self-contained HTML5 document that renders a business domain
from `window.__TWIN_DATA__`. It must also embed a Scene Spec so the platform can
validate, version and review it.

## When to use

- A Twin Studio run provides `sceneId`, `domainId`, a scene title and a user intent.
- The user asks for a digital twin dashboard / 运行大屏 / 监控场景 / 运营驾驶舱.
- Other selected skills provide components (read their `SKILL.md` first and compose them).

## Non-negotiable output contract

1. Write **one** file: `/workspace/output/index.html`.
2. It must be a complete document with `<html>` and `<body>`.
3. It must embed:
   ```html
   <script type="application/json" id="twin-spec">{ ...Scene Spec... }</script>
   ```
4. `scene.id` must equal the provided `sceneId`; `scene.domainId` must equal `domainId`.
5. Data comes **only** from `window.__TWIN_DATA__`. Do not hard-code business
   values, entity names or counts. If data is missing, render an empty state.
6. Inline all CSS/JS. Images must be `data:` URIs. No CDN, external fonts,
   external scripts, `http://`, `https://`, or protocol-relative URLs.
7. No `fetch`, `XMLHttpRequest`, `WebSocket`, `EventSource`, `sendBeacon`,
   forms, iframes, `object`/`embed`, top navigation, `window.open`, storage or
   cookies.
8. Run the bundled validator before finishing, passing the ids from the run:
   ```bash
   python "$WEKNORA_SKILL_DIR/scripts/validate.py" /workspace/output/index.html \
     --scene-id "<sceneId>" --domain-id "<domainId>"
   ```
   Fix every error it reports. A green result is required but the platform runs a
   stricter server-side validator; do not finish with validator errors.
9. Report the artifact path, the ontology objects/metrics used, and any data
   limitations (empty data, missing coordinates, stale data).

## Workflow

### 1. Inspect the ontology

Use the provided `kg_*` tools. At minimum:

- `kg_search` / `kg_get_subgraph` to confirm the domain's published object types,
  attributes, relations and metrics.
- `kg_query_sql` for counts and status distributions when useful.
- Never invent an object, attribute, relation or metric. If something is
  missing, design around it or show an empty state.

Build a short inventory before writing HTML:

```text
Objects: Device(count, statusAttr), WorkOrder(...)
Relations: Device -> WorkOrder (hasWorkOrder)
Metrics: metric:device_total, metric:open_alarm
Status values: 运行 / 待机 / 告警 / 离线
```

### 2. Choose sections

Start from `assets/base.html`, then adapt. A good scene usually has:

- KPI row: 3–6 metrics (`kpi-grid`).
- Primary state board: objects colored by status (`status-board`).
- Alarm / exception list (`alarm-list`).
- Topology or relation summary (`relation-topology`).
- Trend or distribution (`trend-chart` / `distribution-chart`).
- Optional instance table (`instance-table`).

Keep the page readable at 1920×1080. Do not cram more than 8 sections.

### 3. Write the Scene Spec

Read `references/data-contract.md` and `references/design-system.md`.

Minimal spec skeleton (replace every `<...>`):

```json
{
  "schemaVersion": "1.0",
  "scene": {
    "id": "<sceneId>",
    "name": "<sceneTitle>",
    "domainId": "<domainId>",
    "domainName": "<domainName>"
  },
  "layout": { "type": "grid", "columns": 12 },
  "sections": [
    {
      "id": "kpi",
      "type": "kpi-grid",
      "span": 12,
      "height": 2,
      "bindings": [
        { "id": "m1", "kind": "metric", "ref": "metric:<realMetricName>" }
      ]
    },
    {
      "id": "status",
      "type": "status-board",
      "span": 8,
      "height": 4,
      "bindings": [
        {
          "id": "objects",
          "kind": "object_set",
          "object": "<realObjectName>",
          "labelAttr": "<realLabelAttribute>",
          "statusAttr": "<realStatusAttribute>",
          "limit": 200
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

Rules:

- Allowed section types: `kpi-grid`, `status-board`, `relation-topology`,
  `alarm-list`, `instance-table`, `trend-chart`, `distribution-chart`,
  `text-note`, `custom-html` (avoid `custom-html` in production).
- Allowed binding kinds: `metric`, `metric_series`, `object_set`,
  `object_detail`, `graph`, `relation_list`.
- Metrics use `metric:<name>`; object/attribute/relation names are the ontology
  machine names, not display labels.
- Section binding contract (the bundled validator enforces it):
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
- `distribution-chart` **must** carry `groupBy` with a real attribute name, e.g.
  ```json
  {"id":"spare-dist","type":"distribution-chart","span":6,"height":3,
   "bindings":[{"id":"spare","kind":"object_set","object":"备件",
                "groupBy":"备件类别","limit":200}]}
  ```
- `relation-topology` must carry `rootObject` and at least one relation. Do not
  emit a topology section when the domain has no relations.
- Every `object_set` used by `status-board`, `alarm-list` or `instance-table`
  must set `labelAttr` to a **human-readable** attribute (name/code/title).
  Never use a date, number, status or priority as the row label.
- `alarm-list` must set `statusAttr` (the same status attribute as the status
  board). Without it the renderer cannot classify any row and will show an
  empty alarm list even when `stats.alarms > 0`. If the object has no row-level
  status attribute, use a `text-note` that reports `stats.alarms` instead of an
  `alarm-list`.
- **Do not rewrite the data-binding layer.** Start from `assets/base.html` and
  keep its `spec` parsing, `objMeta` construction and `labelAttr`/`statusAttr`
  resolution. New section markup must read `objMeta[o.name]`; do not hard-code
  field names such as `row["上次维保日期"]` or `row["工时"]` in the renderer.
- `permissions.view.mode` must be `domain_grant` unless the platform says otherwise.
- `renderer` must be `{"name":"twin-renderer","version":"1.0.0"}` for controlled scenes.

### 4. Compose the HTML

Use `assets/base.html` as the starting point. Keep its CSS tokens and layout
grid. Replace the sample content with real section markup.

Data rendering rules:

- Read `window.__TWIN_DATA__` once into `const DATA`.
- Render KPIs from `DATA.kpis` (id/label/value/unit/tone).
- Render object cards from `DATA.objects` (name/count/statusCounts/tone/rows).
- Render relation chips from `DATA.relations`.
- Render distribution bars from `DATA.statusBars`.
- If `DATA.degraded` is true or `DATA.objects` is empty, show a clear empty
  state with `DATA.error` if present; do not invent data.
- Format numbers with `Intl.NumberFormat('zh-CN')`; format timestamps with
  `toLocaleString('zh-CN')`.
- Use `textContent`/DOM APIs, not `innerHTML` with business values.

Visual rules:

- Dark industrial theme; cyan accent; green/amber/red for ok/warn/alarm.
- 12-column grid, 24px page padding, 16px gaps, 12–24px panel radius.
- Header: scene title, domain, data freshness, status chip.
- KPI row: 4–6 cards, big numbers, small labels, optional trend.
- Main: one primary board (60–70% width) + one rail (30–40%).
- Every panel has a title, optional subtitle, and a clear empty state.
- No text overflow; truncate labels with ellipsis and a `title` attribute.

### 5. Validate

```bash
python "$WEKNORA_SKILL_DIR/scripts/validate.py" /workspace/output/index.html \
  --scene-id "<sceneId>" --domain-id "<domainId>"
```

The validator checks the file contract, the embedded spec, the section/binding
contract, external links and network APIs. Fix errors, then re-run until it
prints `"ok": true`.

### 6. Report

Finish with:

```text
Artifact: /workspace/output/index.html
Scene Spec: embedded (schemaVersion 1.0)
Objects: <list>
Metrics: <list>
Data notes: <empty/missing/stale>
```

## If something is missing

- No published objects: write a complete HTML empty state and explain why.
- No metrics: use counts/status distributions from `kg_query_sql` only if the
  domain exposes them; otherwise use `text-note` and explain.
- No relation names: omit `relation-topology`; do not invent relations.
- Validation fails repeatedly: simplify the scene instead of disabling checks.

## References

- `references/design-system.md` — tokens, layout, components, accessibility.
- `references/data-contract.md` — `window.__TWIN_DATA__` shape and rules.
- `assets/base.html` — starter template.
- `scripts/validate.py` — artifact validator.