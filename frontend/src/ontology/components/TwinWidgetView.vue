<template>
  <div class="twv" :class="{ 'is-dark-3d': widget.type === 'scene' && view3d }">
    <template v-if="item?.error">
      <div class="twv__err">{{ item.error }}</div>
    </template>

    <!-- stat: KPI 大数 + 分档统计 -->
    <template v-else-if="widget.type === 'stat'">
      <div class="twv__stat">
        <div class="twv__stat-main">
          <span class="twv__stat-val">{{ statMain }}</span>
          <span class="twv__stat-unit">{{ widget.options?.unit || '' }}</span>
        </div>
        <div v-if="alarmCount > 0" class="twv__stat-alarm">
          <span class="twv__alarm-dot" /> {{ t('kg.tw.wAlarm') }} {{ alarmCount }}
        </div>
        <div v-if="statBreakdown.length" class="twv__stat-kpis">
          <div v-for="b in statBreakdown" :key="b.label" class="twv__stat-kpi">
            <div class="twv__stat-kpi-v">{{ b.value }}<small>{{ b.unit }}</small></div>
            <div class="twv__stat-kpi-l">{{ b.label }}</div>
          </div>
        </div>
      </div>
    </template>

    <!-- chart: echarts 折线/柱状 -->
    <template v-else-if="widget.type === 'chart'">
      <div ref="chartEl" class="twv__chart" />
    </template>

    <!-- alarm: 阈值告警行 -->
    <template v-else-if="widget.type === 'alarm'">
      <div class="twv__alarms">
        <div v-if="!alarmRows.length" class="twv__empty">{{ t('kg.common.empty') }}</div>
        <div v-for="(r, i) in alarmRows" :key="i" class="twv__alarm-row">
          <t-tag size="small" :theme="alarmTheme(r)" variant="light">{{ alarmLevel(r) }}</t-tag>
          <span class="twv__alarm-label">{{ rowLabel(r) }}</span>
          <span class="twv__alarm-val">{{ fmtRow(alarmAttrKey, r) }}</span>
        </div>
      </div>
    </template>

    <!-- table: 数据表格(掩码行) -->
    <template v-else-if="widget.type === 'table'">
      <t-table :data="item?.rows || []" size="small" max-height="100%" row-key="__i"
        :columns="tableCols" :ellipsis="true">
        <template #empty><span class="twv__empty">{{ t('kg.common.empty') }}</span></template>
      </t-table>
    </template>

    <!-- graph: 实例关系图(G6) -->
    <template v-else-if="widget.type === 'graph'">
      <div ref="graphEl" class="twv__graph" />
    </template>

    <!-- scene: 3D/2D -->
    <template v-else-if="widget.type === 'scene'">
      <div v-if="view3d" class="twv__scene3d">
        <TwinScene3D :rows="item?.rows || []" :label-attr="sceneLabelAttr" :status-attr="sceneStatusAttr"
          :warn-below="widget.options?.warnBelow" @select="(r: any) => emit('entitySelect', r)" />
      </div>
      <div v-else class="twv__scene2d">
        <button v-for="(r, i) in item?.rows || []" :key="i" class="twv__scene2d-card"
          :class="{ 'is-alert': isRowAlert(r) }" @click="emit('entitySelect', r)">
          <span class="twv__scene2d-name">{{ rowLabel(r) }}</span>
          <span v-if="sceneStatusAttr" class="twv__scene2d-status">{{ fmtRow(sceneStatusAttr, r) }}</span>
        </button>
      </div>
    </template>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import TwinScene3D from './TwinScene3D.vue'
import type { TwinDataItem, TwinWidget } from '../api'

const props = defineProps<{
  widget: TwinWidget
  item?: TwinDataItem
  view3d?: boolean
  refreshTick?: number
}>()
const emit = defineEmits<{ (e: 'entitySelect', row: Record<string, any>): void }>()
const { t } = useI18n()

// ---- 通用行工具(行键=业务属性名;binding 键可能是物理列 → 前端同样双形态解析) ----
function keyOf(k?: string): string {
  if (!k) return ''
  const cols = props.item?.columns || []
  for (const c of cols) {
    if ((c as any).column === k) return (c as any).name ?? c
  }
  return k
}
function rowLabel(r: Record<string, any>): string {
  const la = keyOf(props.widget.options?.labelAttr as string)
  if (la && r[la]) return String(r[la])
  for (const k of Object.keys(r)) {
    const v = r[k]
    if (typeof v === 'string' && v && !/^[0-9.]+$/.test(v)) return v
  }
  return '-'
}
function fmtRow(k: string, r: Record<string, any>): string {
  const kk = keyOf(k)
  const v = kk ? r[kk] : undefined
  return v === undefined || v === null ? '-' : String(v)
}
function isRowAlert(r: Record<string, any>): boolean {
  const sa = keyOf(props.widget.options?.statusAttr as string)
  if (!sa) return false
  const v = r[sa]
  const num = Number(v)
  const warn = props.widget.options?.warnBelow
  if (!Number.isNaN(num) && warn !== undefined && warn !== null) return num < (warn as number)
  return /停机|故障|告警|异常|报警|alert|fail/i.test(String(v ?? ''))
}

// ---- stat ----
const statMain = computed(() => {
  const v = props.item?.value
  if (v === undefined || v === null) return '-'
  return typeof v === 'number' ? v.toLocaleString(undefined, { maximumFractionDigits: 2 }) : String(v)
})
// 数字滚动动画:目标值变化时从当前显示值平滑滚动
const statAnimated = ref('-')
let animRaf = 0
function animateStat(target: number) {
  const start = Number((statAnimated.value || '0').replace(/,/g, '')) || 0
  const t0 = performance.now()
  const dur = 700
  cancelAnimationFrame(animRaf)
  const step = (t: number) => {
    const k = Math.min(1, (t - t0) / dur)
    const eased = 1 - Math.pow(1 - k, 3)
    const v = start + (target - start) * eased
    statAnimated.value = v.toLocaleString(undefined, { maximumFractionDigits: 2 })
    if (k < 1) animRaf = requestAnimationFrame(step)
  }
  animRaf = requestAnimationFrame(step)
}
watch(() => props.item?.value, (v) => {
  if (typeof v === 'number') animateStat(v)
  else statAnimated.value = v === undefined || v === null ? '-' : String(v)
}, { immediate: true })
onBeforeUnmount(() => cancelAnimationFrame(animRaf))
const alarmCount = computed(() => props.item?.alerts ?? 0)
const statBreakdown = computed(() => {
  const bd = props.item?.breakdown
  if (!bd || !Object.keys(bd).length) return []
  return Object.entries(bd).map(([label, value]) => ({ label, value: String(value), unit: '' }))
})
const alarmAttrKey = computed(() => keyOf(props.widget.binding.alarmAttr || props.widget.binding.attr || ''))
const alarmRows = computed(() => props.item?.rows || [])
function alarmLevel(r: Record<string, any>): string {
  const v = Number(fmtRow(alarmAttrKey.value, r))
  const warn = Number(props.widget.binding.alarmValue ?? 0)
  if (Number.isNaN(v)) return t('kg.gov.sevMid')
  if (v < warn * 0.5) return t('kg.gov.sevHigh')
  if (v < warn) return t('kg.gov.sevMid')
  return t('kg.gov.sevLow')
}
function alarmTheme(r: Record<string, any>): string {
  const lv = alarmLevel(r)
  return lv === t('kg.gov.sevHigh') ? 'danger' : lv === t('kg.gov.sevMid') ? 'warning' : 'default'
}
const sceneStatusAttr = computed(() => (props.widget.options?.statusAttr as string) || props.widget.binding.alarmAttr || '')
const sceneLabelAttr = computed(() => (props.widget.options?.labelAttr as string) || '')

// ---- table 列 ----
const tableCols = computed(() => {
  const cols = props.item?.columns || []
  return cols.slice(0, 6).map((c: any) => ({
    colKey: c.name ?? c,
    title: c.name ?? c,
    cell: (_: any, { row }: any) => String(row[c.name ?? c] ?? '-'),
  }))
})

// ---- echarts ----
const chartEl = ref<HTMLElement>()
let chart: any = null
let echartsMod: any = null
let roChart: ResizeObserver | null = null

function chartPalette() {
  return {
    brand: '#38bdf8',
    teal: '#22d3ee',
    blue: '#a78bfa',
    text: '#7d93b8',
    stroke: 'rgba(72, 140, 255, .25)',
  }
}

function chartSeriesAttrs(): string[] {
  const b = props.widget.binding
  if (b.series?.length) return b.series
  const numeric = (props.item?.columns || []).filter((c: any) => c.type === 'decimal' || c.type === 'integer' || c.type === 'number')
  const names = numeric.map((c: any) => c.name ?? c)
  // 排除告警/状态属性,避免串图
  return names.filter((n: string) => n !== keyOf(b.alarmAttr)).slice(0, 3)
}

async function renderChart() {
  if (props.widget.type !== 'chart' || !chartEl.value) return
  if (!echartsMod) echartsMod = await import('echarts')
  if (!chart) chart = echartsMod.init(chartEl.value)
  const rows = props.item?.rows || []
  const p = chartPalette()
  const attrs = chartSeriesAttrs()
  const labelKey = keyOf((props.widget.options?.labelAttr as string) || '') || attrs[0] || ''
  const xAxis = rows.map((r, i) => String(labelKey ? (r[labelKey] ?? i + 1) : i + 1))
  const lineColors = ['#38bdf8', '#22d3ee', '#a78bfa']
  const series = attrs.map((a, i) => {
    const c = lineColors[i % 3]
    const isBar = (props.widget.options?.chartType as string) === 'bar'
    return {
      name: a,
      type: isBar ? 'bar' : 'line',
      smooth: true,
      data: rows.map((r) => Number(r[a]) || 0),
      itemStyle: { color: c, shadowBlur: 8, shadowColor: c },
      lineStyle: { width: 2, shadowBlur: 10, shadowColor: c },
      ...(isBar ? {} : { areaStyle: { color: {
        type: 'linear', x: 0, y: 0, x2: 0, y2: 1,
        colorStops: [{ offset: 0, color: c + '55' }, { offset: 1, color: c + '05' }],
      } } }),
      barMaxWidth: 26,
    }
  })
  chart.setOption({
    backgroundColor: 'transparent',
    grid: { left: 42, right: 16, top: 30, bottom: 26 },
    tooltip: { trigger: 'axis' },
    legend: attrs.length > 1 ? { top: 0, textStyle: { color: p.text, fontSize: 10 }, itemWidth: 12, itemHeight: 8 } : undefined,
    xAxis: { type: 'category', data: xAxis, axisLabel: { color: p.text, fontSize: 10 }, axisLine: { lineStyle: { color: p.stroke } } },
    yAxis: { type: 'value', axisLabel: { color: p.text, fontSize: 10 }, splitLine: { lineStyle: { color: p.stroke, opacity: 0.4 } } },
    series,
  }, true)
}

roChart = new ResizeObserver(() => { chart?.resize() })
onMounted(() => { if (chartEl.value) roChart!.observe(chartEl.value) })
watch(() => [props.item, props.refreshTick], () => renderChart(), { deep: false })
onBeforeUnmount(() => { roChart?.disconnect(); chart?.dispose?.(); chart = null })

// ---- G6 实例图 ----
const graphEl = ref<HTMLElement>()
let g6: any = null
let g6Lib: any = null
let roGraph: ResizeObserver | null = null

async function renderGraph() {
  if (props.widget.type !== 'graph' || !graphEl.value) return
  const g = props.item?.graph
  if (!g?.nodes?.length) return
  if (!g6Lib) g6Lib = await import('@antv/g6')
  if (g6) { try { g6.destroy() } catch { /* noop */ } g6 = null }
  const p = chartPalette()
  g6 = new g6Lib.Graph({
    container: graphEl.value,
    autoFit: 'view',
    animation: false,
    layout: { type: 'force', linkDistance: 70, nodeStrength: 300, preventOverlap: true },
    behaviors: ['zoom-canvas', 'drag-canvas', 'drag-element'],
    node: { style: { size: 18, fill: p.brand, fillOpacity: 0.18, stroke: p.brand, lineWidth: 1.2,
      labelText: (d: any) => d.data?.label || d.id, labelPlacement: 'bottom', labelFontSize: 10, labelFill: p.text } },
    edge: { style: { stroke: p.stroke, endArrow: true, labelText: (d: any) => d.data?.label || '', labelFontSize: 9 } },
  })
  g6.setData({
    nodes: (g.nodes || []).map((n: any) => ({ id: String(n.id), data: { label: n.label || n.name || String(n.id) } })),
    edges: (g.edges || []).map((e: any) => ({ id: String(e.id), source: String(e.from ?? e.source), target: String(e.to ?? e.target), data: { label: e.label || e.name || '' } })),
  })
  g6.render()
}
roGraph = new ResizeObserver(() => { try { g6?.resize?.() } catch { /* noop */ } })
onMounted(() => { if (graphEl.value) roGraph!.observe(graphEl.value) })
watch(() => [props.item, props.refreshTick], () => renderGraph())
onBeforeUnmount(() => { roGraph?.disconnect(); try { g6?.destroy() } catch { /* noop */ } g6 = null })

onMounted(renderChart)
onMounted(renderGraph)
</script>

<style lang="less" scoped>
// 组件内容暗色大屏风(宿主 .twp 已强制暗色)
.twv {
  width: 100%; height: 100%; overflow: hidden; display: flex; flex-direction: column;
  &__err, &__empty { display: flex; align-items: center; justify-content: center; height: 100%;
    color: #55688a; font-size: 12px; padding: 8px; text-align: center; }
  &__stat { padding: 10px 16px; display: flex; flex-direction: column; gap: 8px; height: 100%; justify-content: center; }
  &__stat-main { display: flex; align-items: baseline; gap: 8px; }
  &__stat-val {
    font-size: 38px; font-weight: 800; line-height: 1; font-variant-numeric: tabular-nums;
    color: #e8f3ff; text-shadow: 0 0 18px rgba(56, 189, 248, .55);
    background: linear-gradient(180deg, #eaf6ff 20%, #38bdf8 90%);
    -webkit-background-clip: text; background-clip: text; -webkit-text-fill-color: transparent;
  }
  &__stat-unit { color: #7d93b8; font-size: 12px; }
  &__stat-alarm { font-size: 12px; color: #f87171; display: flex; align-items: center; gap: 6px;
    animation: twv-pulse 1.2s infinite; }
  &__alarm-dot { width: 8px; height: 8px; border-radius: 50%; background: #ef4444; box-shadow: 0 0 8px #ef4444; }
  &__stat-kpis { display: flex; gap: 20px; margin-top: 4px; flex-wrap: wrap; }
  &__stat-kpi-v { font-size: 20px; font-weight: 700; color: #dce8fb; font-variant-numeric: tabular-nums;
    small { font-size: 11px; margin-left: 2px; color: #7d93b8; } }
  &__stat-kpi-l { font-size: 11px; color: #7d93b8; }
  &__chart { flex: 1; min-height: 0; }
  &__alarms { flex: 1; overflow-y: auto; padding: 4px 8px; display: flex; flex-direction: column; gap: 4px; }
  &__alarm-row {
    display: flex; align-items: center; gap: 8px; font-size: 12px; padding: 5px 8px; color: #dce8fb;
    border-radius: 6px; background: rgba(17, 32, 58, .65); border-left: 2px solid rgba(56, 160, 255, .5);
    animation: twv-in .4s ease both;
  }
  &__alarm-label { flex: 1; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  &__alarm-val { color: #7d93b8; }
  &__graph { flex: 1; min-height: 0; }
  &__scene3d { width: 100%; height: 100%; }
  &__scene2d {
    width: 100%; height: 100%; display: grid; grid-template-columns: repeat(auto-fill, minmax(110px, 1fr));
    gap: 8px; padding: 10px; overflow-y: auto; align-content: start;
  }
  &__scene2d-card {
    border: 1px solid rgba(72, 140, 255, .3); border-radius: 8px; padding: 10px; cursor: pointer;
    background: rgba(17, 32, 58, .65); text-align: left; color: #dce8fb;
    display: flex; flex-direction: column; gap: 4px;
    transition: border-color .2s, box-shadow .2s;
    &.is-alert { border-color: rgba(239, 68, 68, .65); box-shadow: 0 0 12px rgba(239, 68, 68, .2), inset 0 0 8px rgba(239, 68, 68, .08); }
    &:hover { border-color: #38bdf8; box-shadow: 0 0 10px rgba(56, 189, 248, .25); }
  }
  &__scene2d-name { font-size: 12px; font-weight: 600; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  &__scene2d-status { font-size: 11px; color: #7d93b8; }

  // 表格暗色(t-table 透传)
  :deep(.t-table) { background: transparent; color: #dce8fb; }
  :deep(.t-table th) { background: rgba(17, 32, 58, .8) !important; color: #7d93b8 !important;
    border-bottom: 1px solid rgba(72, 140, 255, .25) !important; }
  :deep(.t-table td) { border-bottom: 1px solid rgba(72, 140, 255, .12) !important; color: #dce8fb; }
  :deep(.t-table__row:hover > td) { background: rgba(56, 160, 255, .08) !important; }
  :deep(.t-table__content) { background: transparent; }
}
@keyframes twv-pulse { 0%, 100% { opacity: 1; } 50% { opacity: .4; } }
@keyframes twv-in { from { opacity: 0; transform: translateX(-8px); } to { opacity: 1; transform: none; } }
</style>
