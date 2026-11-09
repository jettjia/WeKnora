# Twin Scene Design System

Use these tokens and rules unless the platform provides a tenant design system.
The goal is a calm, dense, industrial operations surface — not a marketing page.

## Tokens

```css
:root {
  --bg: #f7f8fa;
  --bg-elevated: #ffffff;
  --panel: #ffffff;
  --panel-2: #ffffff;
  --line: #e5e6eb;
  --line-strong: #d0d3d6;
  --text: #1f2329;
  --muted: #646a73;
  --faint: #8f959e;
  --accent: #07c05f;
  --accent-2: #049b38;
  --ok: #00a870;
  --warn: #ed7b2f;
  --alarm: #e34d59;
  --purple: #7c4dff;
  --radius: 14px;
  --gap: 16px;
  --pad: 24px;
}
```

Default to the light theme (`theme.designSystem = "industrial-light"`), which
matches WeKnora's default appearance. Use a dark design only when the user
explicitly asks for it. Do not mix random hues per card; semantic tones are
reserved for status.

## Typography

- Font stack: `system-ui, -apple-system, "Segoe UI", "Noto Sans SC", sans-serif`.
- Numbers: `ui-monospace, SFMono-Regular, Menlo, monospace`.
- Scale: 11, 12, 13, 14, 16, 20, 28, 36.
- Page title 20–24px semibold; panel title 13–14px semibold; labels 11–12px muted.
- Body line-height 1.5; KPI numbers line-height 1.1.
- Never use more than 3 font sizes in one panel.

## Layout

```text
┌─────────────────────────────────────────────────────────────┐
│ header: title · domain · data freshness · status            │
├─────────────────────────────────────────────────────────────┤
│ KPI row (4–6 cards)                                         │
├───────────────────────────────────────┬─────────────────────┤
│ primary board (8 cols)                │ rail (4 cols)       │
│ status board / topology / trend       │ alarms / relations  │
├───────────────────────────────────────┴─────────────────────┤
│ footer: data source · masking · generated time              │
└─────────────────────────────────────────────────────────────┘
```

- 12-column grid, `gap: 16px`, page padding `24px`.
- Header height 56–64px.
- KPI row height 96–120px.
- Primary panels min-height 260px.
- Responsive:
  - ≥1280px: 12 columns.
  - 768–1279px: KPI 2×2, main stack.
  - <768px: single column, hide non-essential rail content.

## Components

### KPI card

- Label (11px muted), value (28–36px mono), unit (12px), optional trend.
- Tone: default text; `ok` green, `warn` amber, `alarm` red.
- No gradients behind numbers; one subtle top border or left accent is enough.

### Status board

- Cards or compact rows per object.
- Left status bar or dot; object name; status label; 1–2 key attributes.
- Alarm rows get `--alarm` accent; warn `--warn`; normal `--ok`.
- Show count per status group; cap visible rows and show "+N more".

### Alarm list

- Severity dot, object name, message, time.
- Sort by severity then time.
- Each row has a subtle hover and `title` for full text.
- Empty state: "当前没有告警".

### Relation topology

- Inline SVG is enough; no graph library.
- Draw nodes as rounded rects/circles, edges as lines with labels.
- Color nodes by status; do not render more than 40 nodes without grouping.
- If the data has no relations, omit the panel or show an empty state.

### Trend / distribution

- Inline SVG bars/area; no external chart library.
- Axis labels muted; no gridline noise.
- Show the time window and data freshness.
- If there are fewer than 2 points, show "数据不足".

### Instance table

- Sticky header, compact rows, max 8–10 visible.
- Columns: label + 2–4 attributes.
- Truncate with ellipsis; no horizontal scroll on 1280px.
- Masked values are rendered as returned; never unmask.

## State design

- Loading: skeleton blocks, not fake numbers.
- Empty: icon + one sentence + next action (if meaningful).
- Error/degraded: amber/red banner with `DATA.error` and last known time.
- Stale: show "数据更新于 …" and a muted warning.
- No permission: do not render the panel; show a locked state only if the page
  already knows the user lacks access.

## Motion

- Use short CSS transitions (120–200ms) for hover and appearance.
- Avoid infinite animations except a small live dot.
- Respect `prefers-reduced-motion`.

## Accessibility

- Text contrast ≥ 4.5:1 on panels; large numbers ≥ 3:1.
- Do not use color alone for status; pair with text/icon.
- Focus states visible for interactive cards/buttons.
- Use `aria-label` on icon-only controls.
- Keyboard: all interactive elements reachable; no traps.

## Anti-patterns

- No external fonts, icon packs, CDNs or images.
- No fake data, fake trends, fake "live" counters.
- No 3D scene or heavy canvas unless the selected skill provides it.
- No more than 6 KPI cards; no more than 8 sections.
- No full-page gradients, neon glows or animated backgrounds.
- No charts without labels or units.