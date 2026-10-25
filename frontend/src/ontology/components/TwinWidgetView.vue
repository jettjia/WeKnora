<template>
  <div class="twv" :class="{ 'is-dark-3d': widget.type === 'scene' && view3d }">
    <template v-if="item?.error">
      <div class="twv__err">{{ item.error }}</div>
    </template>

    <!-- stat: 四联 KPI(总量+分档着色) + 刷新历史走势 -->
    <template v-else-if="widget.type === 'stat'">
      <div class="twv__stat">
        <div class="twv__stat-kpis">
          <div class="twv__stat-kpi is-total">
            <div class="twv__stat-kpi-v">{{ statAnimated }}<small>{{ t('kg.tw.unitTai') }}</small></div>
            <div class="twv__stat-kpi-l">{{ t('kg.tw.totalDevices') }}</div>
          </div>
          <div v-for="b in statBreakdown" :key="b.label" class="twv__stat-kpi" :class="kpiTone(b.label)">
            <div class="twv__stat-kpi-v">{{ b.value }}<small>{{ t('kg.tw.unitTai') }}</small></div>
            <div class="twv__stat-kpi-l">{{ b.label }}</div>
          </div>
        </div>
        <svg v-if="statHist.length >= 2" class="twv__stat-spark" :viewBox="`0 0 ${Math.max(statHist.length - 1, 2) * 10} 40`" preserveAspectRatio="none">
          <polyline :points="sparkPoints(0)" fill="none" stroke="#38bdf8" stroke-width="1.6" />
          <polyline :points="sparkPoints(1)" fill="none" stroke="#f59e0b" stroke-width="1.4" stroke-dasharray="3 2" />
        </svg>
        <div v-if="statHist.length >= 2" class="twv__stat-legend">
          <span><i style="background:#38bdf8" />{{ t('kg.tw.stNormal') }}</span>
          <span><i style="background:#f59e0b" />{{ t('kg.tw.stWarning') }}/{{ t('kg.tw.stAlert') }}</span>
        </div>
      </div>
    </template>

    <!-- chart: echarts 柱状/折线(目标虚线) + 汇总叠层(累计/达成率) -->
    <template v-else-if="widget.type === 'chart'">
      <div class="twv__chartwrap">
        <div ref="chartEl" class="twv__chart" />
        <div v-if="chartSummary" class="twv__chartsum">
          <div class="twv__chartsum-item">
            <span class="twv__chartsum-l">{{ chartSummary.totalLabel }}</span>
            <span class="twv__chartsum-v">{{ chartSummary.total }}</span>
          </div>
          <div v-if="chartSummary.rate !== null" class="twv__chartsum-item">
            <span class="twv__chartsum-l">{{ chartSummary.rateLabel }}</span>
            <span class="twv__chartsum-v is-rate" :class="{ 'is-bad': chartSummary.rate < 100 }">{{ chartSummary.rate }}%</span>
          </div>
        </div>
      </div>
    </template>

    <!-- ring: OEE 环形占比 -->
    <template v-else-if="widget.type === 'ring'">
      <div class="twv__ring">
        <div ref="ringEl" class="twv__ring-chart" />
        <div class="twv__ring-legend">
          <div v-for="r in ringRates" :key="r.name" class="twv__ring-rate">
            <span class="twv__ring-dot" :style="{ background: r.color, boxShadow: `0 0 6px ${r.color}` }" />
            <span class="twv__ring-name">{{ r.name }}</span>
            <span class="twv__ring-val">{{ r.value }}%</span>
          </div>
        </div>
      </div>
    </template>

    <!-- alarm: 阈值告警行 + 共 N 条 -->
    <template v-else-if="widget.type === 'alarm'">
      <div class="twv__alarms">
        <div v-if="alarmRows.length" class="twv__alarm-head">
          <span>{{ t('kg.tw.levelCol') }}</span><span class="twv__alarm-msgcol">{{ t('kg.tw.msgCol') }}</span><span>{{ t('kg.tw.timeCol') }}</span>
        </div>
        <div v-if="!alarmRows.length" class="twv__empty">{{ t('kg.tw.noAlarm') }}</div>
        <div v-for="(r, i) in alarmRows" :key="i" class="twv__alarm-row" :class="`is-${alarmTone(r)}`"
          @click="emit('entitySelect', r)">
          <span class="twv__alarm-sev">{{ alarmLevel(r) }}</span>
          <span class="twv__alarm-label">{{ alarmMsg(r) }}</span>
          <span class="twv__alarm-time">{{ alarmTime(r) || '—' }}</span>
        </div>
      </div>
      <div v-if="alarmRows.length" class="twv__alarms-foot">{{ t('kg.tw.totalN', { n: item?.alerts ?? alarmRows.length }) }}</div>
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
          :warn-below="widget.options?.warnBelow" :view-mode="viewMode"
          @select="(r: any) => emit('entitySelect', r)" @analyze="(r: any) => emit('entityAnalyze', r)" />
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
  viewMode?: '3d' | '2d'
  refreshTick?: number
}>()
const emit = defineEmits<{
  (e: 'entitySelect', row: Record<string, any>): void
  (e: 'entityAnalyze', row: Record<string, any>): void
}>()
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
function numRow(k: string, r: Record<string, any>): number {
  const v = Number(fmtRow(k, r))
  return Number.isNaN(v) ? 0 : v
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
const statUnit = computed(() => {
  const agg = props.widget.binding.agg
  return agg === 'count' ? t('kg.tw.unitTai') : ''
})
const alarmCount = computed(() => props.item?.alerts ?? 0)
// 刷新历史(前端滚动窗口):total + 异常(告警/故障)两线
const statHist = ref<Array<{ total: number; bad: number }>>([])
watch(() => [props.item, props.refreshTick], ([it]) => {
  if (!it || props.widget.type !== 'stat') return
  const total = typeof (it as any).value === 'number' ? (it as any).value : Number((it as any).value) || 0
  let bad = 0
  for (const [label, v] of Object.entries((it as any).breakdown || {})) {
    if (/告警|故障|报警|异常/.test(label)) bad += Number(v) || 0
  }
  statHist.value.push({ total, bad })
  if (statHist.value.length > 30) statHist.value.shift()
}, { immediate: true })
function sparkPoints(which: 0 | 1): string {
  const vals = statHist.value.map((h2) => (which === 0 ? h2.total : h2.bad))
  const max = Math.max(1, ...vals)
  return vals.map((v, i) => `${i * 10},${(38 - (v / max) * 34).toFixed(1)}`).join(' ')
}
const statBreakdown = computed(() => {
  const bd = props.item?.breakdown
  if (!bd || !Object.keys(bd).length) return []
  const order = ['运行中', '告警', '故障', '维保中', '离线']
  return Object.entries(bd)
    .map(([label, value]) => ({ label, value: Number(value) || 0 }))
    .sort((a, b) => {
      const ia = order.findIndex((o) => a.label.includes(o))
      const ib = order.findIndex((o) => b.label.includes(o))
      return (ia === -1 ? 99 : ia) - (ib === -1 ? 99 : ib)
    })
})
// 分档配色:运行/正常=绿,告警/预警=琥珀,故障/停机/离线=红/灰,其余=蓝
function kpiTone(label: string): string {
  if (/故障|急停|error|fail/i.test(label)) return 'is-danger'
  if (/告警|预警|超|warn/i.test(label)) return 'is-warn'
  if (/离线|停机|维保|检修|offline/i.test(label)) return 'is-muted'
  if (/运行|正常|在线|run|normal|ok/i.test(label)) return 'is-good'
  return 'is-info'
}

// ---- alarm ----
const alarmAttrKey = computed(() => keyOf(props.widget.binding.alarmAttr || props.widget.binding.attr || ''))
const alarmRows = computed(() => props.item?.rows || [])
function alarmLevel(r: Record<string, any>): string {
  const v = numRow(alarmAttrKey.value, r)
  const warn = Number(props.widget.binding.alarmValue ?? 0) || 1
  if (v >= warn * 1.15) return t('kg.gov.sevHigh')
  if (v >= warn) return t('kg.gov.sevMid')
  return t('kg.gov.sevLow')
}
function alarmTone(r: Record<string, any>): string {
  const lv = alarmLevel(r)
  return lv === t('kg.gov.sevHigh') ? 'high' : lv === t('kg.gov.sevMid') ? 'mid' : 'low'
}
function alarmMsg(r: Record<string, any>): string {
  let label = ''
  const la = keyOf(props.widget.options?.labelAttr as string)
  if (la && r[la]) label = String(r[la])
  if (!label) {
    for (const k of Object.keys(r)) {
      if (/名称|编号|name|code|id/i.test(k) && typeof r[k] === 'string' && r[k] && !/^\d+$/.test(r[k])) { label = r[k]; break }
    }
  }
  if (!label) label = rowLabel(r)
  const attr = props.widget.binding.alarmAttr || props.widget.binding.attr || ''
  const v = fmtRow(alarmAttrKey.value, r)
  return attr ? `${label} ${attr} ${v}` : label
}
function alarmTime(r: Record<string, any>): string {
  for (const k of Object.keys(r)) {
    if (/购入|维保|创建|更新|date/i.test(k)) continue
    if (/时间|timestamp|time/i.test(k)) {
      const v = String(r[k] ?? '')
      const m = v.match(/(\d{2}:\d{2}(:\d{2})?)/)
      if (m) return m[1]
      return v.slice(5, 16).replace('T', ' ')
    }
  }
  return ''
}

// ---- ring(OEE) ----
const RING_COLORS = ['#38bdf8', '#22d3ee', '#a78bfa']
function avgOf(attr: string): number {
  const kk = keyOf(attr)
  const rows = props.item?.rows || []
  if (!kk || !rows.length) return 0
  let sum = 0
  let n = 0
  for (const r of rows) {
    const v = Number(r[kk])
    if (!Number.isNaN(v)) { sum += v; n++ }
  }
  return n ? Math.round((sum / n) * 10) / 10 : 0
}
const ringMain = computed(() => {
  const v = props.item?.value
  if (typeof v === 'number') return Math.round(v * 10) / 10
  if (props.widget.binding.attr) return avgOf(props.widget.binding.attr)
  return 0
})
const ringRates = computed(() => {
  const s = props.widget.binding.series || []
  return s.map((a, i) => ({ name: a, value: avgOf(a), color: RING_COLORS[i % 3] }))
})

// ---- table 列 ----
const tableCols = computed(() => {
  const cols = props.item?.columns || []
  return cols.slice(0, 6).map((c: any) => ({
    colKey: c.name ?? c,
    title: c.name ?? c,
    cell: (_: any, { row }: any) => {
      const v = row[c.name ?? c]
      if (v === null || v === undefined) return '-'
      // ISO 日期时间截到日(表格窄列)
      const str = String(v)
      return /^\d{4}-\d{2}-\d{2}T/.test(str) ? str.slice(0, 10) : str
    },
  }))
})

// ---- echarts(chart) ----
const chartEl = ref<HTMLElement>()
let chart: any = null
let echartsMod: any = null
let roChart: ResizeObserver | null = null

function chartPalette() {
  return {
    text: '#7d93b8',
    stroke: 'rgba(72, 140, 255, .25)',
  }
}
function chartSeriesAttrs(): string[] {
  const b = props.widget.binding
  if (b.series?.length) return b.series
  const cols = (props.item?.columns || []) as any[]
  const names = cols.map((c) => c.name ?? c)
  return names.filter((n: string) => n !== keyOf(b.alarmAttr)).slice(0, 3)
}

// 汇总叠层:首序列累计 + (有目标序列时)达成率 —— 对齐官方「今日产量 12,458 · 83.6%」
const chartSummary = computed(() => {
  const rows = props.item?.rows || []
  if (!rows.length) return null
  const attrs = chartSeriesAttrs()
  if (!attrs.length) return null
  const sumOf = (a: string) => rows.reduce((m, r) => m + (Number(r[a]) || 0), 0)
  const total = sumOf(attrs[0])
  const tgtAttr = attrs.find((a) => /目标|target|plan/i.test(a))
  let rate: number | null = null
  if (tgtAttr && tgtAttr !== attrs[0]) {
    const tgt = sumOf(tgtAttr)
    rate = tgt > 0 ? Math.round((total / tgt) * 1000) / 10 : null
  }
  return {
    totalLabel: t('kg.tw.sumTotal'), total: total.toLocaleString(),
    rateLabel: t('kg.tw.sumRate'), rate,
  }
})

async function renderChart() {
  if (props.widget.type !== 'chart' || !chartEl.value) return
  if (!echartsMod) echartsMod = await import('echarts')
  if (!chart) chart = echartsMod.init(chartEl.value)
  const rows = props.item?.rows || []
  const p = chartPalette()
  const attrs = chartSeriesAttrs()
  const labelKey = keyOf((props.widget.options?.labelAttr as string) || '') || attrs[0] || ''
  const xAxis = rows.map((r, i) => String(labelKey ? (r[labelKey] ?? i + 1) : i + 1))
  const isBar = (props.widget.options?.chartType as string) === 'bar'
  // 目标类序列(名称含 目标/target)→ 虚线参考线,不作面积
  const isTarget = (a: string) => /目标|target|plan/i.test(a)
  const series: any[] = attrs.map((a, i) => {
    const color = isTarget(a) ? '#f59e0b' : ['#38bdf8', '#34d399', '#a78bfa'][i % 3]
    if (isTarget(a) && !isBar) {
      return {
        name: a, type: 'line', smooth: false, symbol: 'none',
        data: rows.map((r) => Number(r[a]) || 0),
        lineStyle: { type: 'dashed', width: 1.6, color },
        itemStyle: { color },
      }
    }
    if (isTarget(a) && isBar) {
      return {
        name: a, type: 'line', smooth: false, symbol: 'none',
        data: rows.map((r) => Number(r[a]) || 0),
        lineStyle: { type: 'dashed', width: 1.6, color: '#fbbf24' },
        itemStyle: { color: '#fbbf24' },
      }
    }
    return {
      name: a,
      type: isBar ? 'bar' : 'line',
      smooth: true,
      data: rows.map((r) => Number(r[a]) || 0),
      itemStyle: { color, borderRadius: isBar ? [3, 3, 0, 0] : 0 },
      lineStyle: { width: 2, shadowBlur: 10, shadowColor: color },
      ...(isBar ? {
        barMaxWidth: 14,
        // 渐变柱
      } : { areaStyle: { color: {
        type: 'linear', x: 0, y: 0, x2: 0, y2: 1,
        colorStops: [{ offset: 0, color: color + '55' }, { offset: 1, color: color + '05' }],
      } } }),
    }
  })
  if (isBar) {
    // 柱状渐变(echarts 5: 用 zr color 或 gradient 对象)
    for (let i = 0; i < series.length; i++) {
      const a = attrs[i]
      if (isTarget(a)) continue
      const c = ['#38bdf8', '#34d399', '#a78bfa'][i % 3]
      series[i].itemStyle = {
        borderRadius: [3, 3, 0, 0],
        color: { type: 'linear', x: 0, y: 0, x2: 0, y2: 1,
          colorStops: [{ offset: 0, color: c }, { offset: 1, color: c + '22' }] },
      }
    }
  }
  chart.setOption({
    backgroundColor: 'transparent',
    grid: { left: 44, right: 14, top: 26, bottom: 40 },
    tooltip: { trigger: 'axis',
      backgroundColor: 'rgba(10, 20, 40, .92)', borderColor: 'rgba(72,140,255,.4)',
      textStyle: { color: '#dce8fb', fontSize: 11 } },
    legend: attrs.length > 1 ? { bottom: 2, textStyle: { color: p.text, fontSize: 10 }, itemWidth: 12, itemHeight: 8, icon: 'roundRect' } : undefined,
    xAxis: { type: 'category', data: xAxis, boundaryGap: isBar,
      axisLabel: { color: p.text, fontSize: 9, interval: Math.max(0, Math.floor(xAxis.length / 8)) },
      axisLine: { lineStyle: { color: p.stroke } } },
    yAxis: { type: 'value', axisLabel: { color: p.text, fontSize: 9 }, splitLine: { lineStyle: { color: p.stroke, opacity: 0.4 } } },
    series,
  }, true)
}

roChart = new ResizeObserver(() => { chart?.resize() })
onMounted(() => { if (chartEl.value) roChart!.observe(chartEl.value) })
watch(() => [props.item, props.refreshTick], () => renderChart(), { deep: false })
onBeforeUnmount(() => { roChart?.disconnect(); chart?.dispose?.(); chart = null })

// ---- echarts(ring) ----
const ringEl = ref<HTMLElement>()
let ringChart: any = null
let roRing: ResizeObserver | null = null
async function renderRing() {
  if (props.widget.type !== 'ring' || !ringEl.value) return
  if (!echartsMod) echartsMod = await import('echarts')
  if (!ringChart) ringChart = echartsMod.init(ringEl.value)
  const rates = ringRates.value
  const main = ringMain.value
  ringChart.setOption({
    backgroundColor: 'transparent',
    tooltip: { backgroundColor: 'rgba(10, 20, 40, .92)', borderColor: 'rgba(72,140,255,.4)', textStyle: { color: '#dce8fb', fontSize: 11 } },
    title: {
      text: `${main}%`, subtext: props.widget.binding.attr || 'OEE', left: 'center', top: '38%',
      textStyle: { color: '#eaf6ff', fontSize: 22, fontWeight: 700 },
      subtextStyle: { color: '#7d93b8', fontSize: 10 },
    },
    series: [{
      type: 'pie', radius: ['62%', '82%'], center: ['50%', '50%'],
      label: { show: false }, silent: true,
      data: rates.map((r) => ({ value: r.value, name: r.name, itemStyle: { color: r.color } })),
      itemStyle: { borderColor: 'rgba(10, 20, 40, .9)', borderWidth: 2 },
    }],
  }, true)
}
roRing = new ResizeObserver(() => { ringChart?.resize() })
onMounted(() => { if (ringEl.value) roRing!.observe(ringEl.value) })
watch(() => [props.item, props.refreshTick], () => renderRing(), { deep: false })
onBeforeUnmount(() => { roRing?.disconnect(); ringChart?.dispose?.(); ringChart = null })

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
  const deg: Record<string, number> = {}
  for (const e of g.edges || []) {
    deg[String(e.from ?? e.source)] = (deg[String(e.from ?? e.source)] || 0) + 1
    deg[String(e.to ?? e.target)] = (deg[String(e.to ?? e.target)] || 0) + 1
  }
  const maxDeg = Math.max(1, ...Object.values(deg))
  g6 = new g6Lib.Graph({
    container: graphEl.value,
    autoFit: 'view',
    animation: false,
    layout: { type: 'force', linkDistance: 78, nodeStrength: 260, preventOverlap: true },
    behaviors: ['zoom-canvas', 'drag-canvas', 'drag-element'],
    node: { style: {
      size: (d: any) => 14 + 12 * ((deg[String(d.id)] || 0) / maxDeg),
      fill: (d: any) => ((deg[String(d.id)] || 0) / maxDeg > 0.66 ? 'rgba(56, 189, 248, .34)' : 'rgba(56, 189, 248, .16)'),
      stroke: '#38bdf8', lineWidth: 1.2,
      labelText: (d: any) => d.data?.label || d.id, labelPlacement: 'bottom', labelFontSize: 10, labelFill: '#9fc3f2',
    } },
    edge: { style: { stroke: p.stroke, endArrow: true,
      labelText: (d: any) => d.data?.label || '', labelFontSize: 9, labelFill: '#7d93b8',
      labelBackground: { fill: 'rgba(10, 20, 40, .85)', stroke: 'rgba(72,140,255,.25)', lineWidth: 1, padding: [1, 3] } } },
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

const sceneStatusAttr = computed(() => (props.widget.options?.statusAttr as string) || props.widget.binding.alarmAttr || '')
const sceneLabelAttr = computed(() => (props.widget.options?.labelAttr as string) || '')

onMounted(renderChart)
onMounted(renderRing)
onMounted(renderGraph)
</script>

<style lang="less" scoped>
// 组件内容暗色大屏风(宿主 .twp 已强制暗色)
.twv {
  width: 100%; height: 100%; overflow: hidden; display: flex; flex-direction: column;
  &__err, &__empty { display: flex; align-items: center; justify-content: center; height: 100%;
    color: #55688a; font-size: 12px; padding: 8px; text-align: center; }
  &__stat { padding: 8px 14px; display: flex; flex-direction: column; gap: 6px; height: 100%; justify-content: center; }
  &__stat-main { display: flex; align-items: baseline; gap: 8px; }
  &__stat-val {
    font-size: 34px; font-weight: 800; line-height: 1; font-variant-numeric: tabular-nums;
    color: #e8f3ff; text-shadow: 0 0 18px rgba(56, 189, 248, .55);
    background: linear-gradient(180deg, #eaf6ff 20%, #38bdf8 90%);
    -webkit-background-clip: text; background-clip: text; -webkit-text-fill-color: transparent;
  }
  &__stat-unit { color: #7d93b8; font-size: 12px; }
  &__stat-alarm { font-size: 12px; color: #f87171; display: flex; align-items: center; gap: 6px;
    animation: twv-pulse 1.2s infinite; }
  &__alarm-dot { width: 8px; height: 8px; border-radius: 50%; background: #ef4444; box-shadow: 0 0 8px #ef4444; }
  &__stat-kpis { display: grid; grid-template-columns: repeat(auto-fill, minmax(72px, 1fr)); gap: 6px; }
  &__stat-spark { width: 100%; height: 44px; margin-top: 8px; filter: drop-shadow(0 0 4px rgba(56, 189, 248, .35)); }
  &__stat-legend { display: flex; gap: 12px; font-size: 10px; color: #7d93b8; margin-top: 2px;
    span { display: inline-flex; align-items: center; gap: 4px; }
    i { width: 10px; height: 3px; border-radius: 2px; display: inline-block; } }
  &__stat-kpi {
    border: 1px solid rgba(72, 140, 255, .22); border-radius: 7px; padding: 5px 8px;
    background: rgba(17, 32, 58, .55); text-align: left;
    &.is-good { border-color: rgba(16, 185, 129, .4); .twv__stat-kpi-v { color: #34d399; } }
    &.is-warn { border-color: rgba(245, 158, 11, .45); .twv__stat-kpi-v { color: #fbbf24; } }
    &.is-danger { border-color: rgba(239, 68, 68, .45); .twv__stat-kpi-v { color: #f87171; } }
    &.is-muted { border-color: rgba(100, 116, 139, .4); .twv__stat-kpi-v { color: #94a3b8; } }
    &.is-info { border-color: rgba(56, 189, 248, .4); .twv__stat-kpi-v { color: #38bdf8; } }
    &.is-total { border-color: rgba(120, 170, 255, .5); background: rgba(24, 44, 82, .7);
      .twv__stat-kpi-v { color: #eaf6ff; text-shadow: 0 0 12px rgba(56, 189, 248, .5); } }
  }
  &__stat-kpi-v { font-size: 18px; font-weight: 700; color: #dce8fb; font-variant-numeric: tabular-nums;
    small { font-size: 10px; margin-left: 2px; color: #7d93b8; } }
  &__stat-kpi-l { font-size: 10px; color: #7d93b8; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  &__chartwrap { position: relative; flex: 1; min-height: 0; display: flex; }
  &__chart { flex: 1; min-height: 0; }
  &__chartsum { position: absolute; right: 12px; top: 2px; z-index: 3; display: flex; gap: 14px; }
  &__chartsum-item { text-align: right; }
  &__chartsum-l { display: block; font-size: 10px; color: #7d93b8; }
  &__chartsum-v { display: block; font-size: 17px; font-weight: 800; color: #eaf6ff; font-variant-numeric: tabular-nums;
    text-shadow: 0 0 10px rgba(56, 189, 248, .45); }
  &__chartsum-v.is-rate { color: #34d399; }
  &__chartsum-v.is-rate.is-bad { color: #fbbf24; }

  // ring
  &__ring { flex: 1; display: flex; align-items: center; min-height: 0; }
  &__ring-chart { flex: 1 1 55%; height: 100%; min-width: 0; }
  &__ring-legend { flex: 1 1 45%; display: flex; flex-direction: column; gap: 8px; padding: 0 10px 0 0; }
  &__ring-rate { display: flex; align-items: center; gap: 7px; font-size: 11px; }
  &__ring-dot { width: 8px; height: 8px; border-radius: 50%; flex: 0 0 auto; }
  &__ring-name { flex: 1; color: #9fb4d8; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  &__ring-val { color: #eaf6ff; font-weight: 700; font-variant-numeric: tabular-nums; }

  // alarm
  &__alarms { flex: 1; min-height: 0; overflow-y: auto; padding: 4px 8px 2px; display: flex; flex-direction: column; gap: 4px; }
  &__alarm-head { display: flex; gap: 8px; font-size: 10px; color: #55688a; padding: 2px 8px 4px; border-bottom: 1px solid rgba(72, 140, 255, .2);
    span:first-child { flex: 0 0 34px; } span:last-child { flex: 0 0 auto; } }
  &__alarm-msgcol { flex: 1 !important; }
  &__alarms-foot { flex: 0 0 auto; text-align: right; font-size: 10px; color: #55688a; padding: 2px 10px 6px; border-top: 1px dashed rgba(72, 140, 255, .18); }
  &__alarm-row {
    display: flex; align-items: center; gap: 8px; font-size: 11px; padding: 6px 8px; color: #dce8fb;
    border-radius: 6px; background: rgba(17, 32, 58, .65); border-left: 2px solid rgba(56, 160, 255, .5);
    cursor: pointer; animation: twv-in .4s ease both;
    &:hover { background: rgba(24, 44, 82, .8); }
    &.is-high { border-left-color: #ef4444; .twv__alarm-sev { background: rgba(239, 68, 68, .2); color: #f87171; } }
    &.is-mid { border-left-color: #f59e0b; .twv__alarm-sev { background: rgba(245, 158, 11, .18); color: #fbbf24; } }
    &.is-low { border-left-color: #fadb14; .twv__alarm-sev { background: rgba(250, 219, 20, .14); color: #fce544; } }
  }
  &__alarm-sev { flex: 0 0 auto; font-size: 10px; font-weight: 700; padding: 1px 7px; border-radius: 3px;
    background: rgba(125, 147, 184, .18); color: #9fb4d8; }
  &__alarm-label { flex: 1; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  &__alarm-time { color: #55688a; font-size: 10px; flex: 0 0 auto; font-variant-numeric: tabular-nums; }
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
  :deep(.t-table__content) { background: transparent; }
  :deep(.t-table th) { background: rgba(17, 32, 58, .85) !important; color: #7d93b8 !important;
    border-bottom: 1px solid rgba(72, 140, 255, .25) !important; }
  :deep(.t-table td) { background: transparent !important; border-bottom: 1px solid rgba(72, 140, 255, .12) !important; color: #dce8fb; }
  :deep(.t-table__row:hover > td) { background: rgba(56, 160, 255, .08) !important; }
  :deep(.t-table__stripe .t-table__row--stripe > td) { background: rgba(17, 32, 58, .4) !important; }
  :deep(.t-table__empty) { background: rgba(13, 24, 44, .6) !important; color: #55688a; }
  :deep(.t-table__empty-body) { background: transparent !important; }
}
@keyframes twv-pulse { 0%, 100% { opacity: 1; } 50% { opacity: .4; } }
@keyframes twv-in { from { opacity: 0; transform: translateX(-8px); } to { opacity: 1; transform: none; } }
</style>
