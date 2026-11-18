<template>
  <div class="flex-1 flex flex-col min-h-0 bg-[var(--sbx-canvas)] overflow-hidden">
    <!-- 因果链工具栏 -->
    <div class="h-9 shrink-0 bg-[var(--sbx-header)] border-b border-slate-800/80 px-4 flex items-center justify-between gap-3 text-xs z-10 overflow-x-auto whitespace-nowrap">
      <div class="flex items-center gap-4 text-slate-300 shrink-0">
        <div class="font-semibold text-slate-100 flex items-center gap-1.5 shrink-0">
          <span>推演传播 (L2)</span>
          <span class="text-cyan-400 font-mono font-bold">Tick {{ tick }}</span>
        </div>
        <div class="text-slate-400 flex items-center gap-2 shrink-0 text-[11px]">
          <span>节点 <b class="text-slate-100 font-mono font-bold">{{ stages.length + 1 }}</b></span>
          <span class="text-slate-600">·</span>
          <span>边 <b class="text-slate-100 font-mono font-bold">{{ stages.length }}</b></span>
        </div>
      </div>
      <div class="flex items-center gap-2 shrink-0">
        <div class="relative">
          <Search class="w-3.5 h-3.5 text-slate-500 absolute left-2.5 top-2" />
          <input v-model="query" type="text" placeholder="搜索节点..."
            class="bg-[var(--sbx-input)] border border-slate-800 rounded-md pl-8 pr-3 py-1 text-xs text-slate-200 placeholder-slate-500 w-28 focus:outline-none focus:border-purple-500 transition" />
        </div>
        <div class="flex items-center gap-1 text-slate-400">
          <button class="p-1 hover:text-slate-100 bg-[var(--sbx-input)] border border-slate-800 rounded-md" title="缩小" @click="zoom = Math.max(0.7, zoom - 0.1)">-</button>
          <button class="px-2 py-1 hover:text-slate-100 bg-[var(--sbx-input)] border border-slate-800 rounded-md text-[11px]" @click="zoom = 1">适应</button>
          <button class="p-1 hover:text-slate-100 bg-[var(--sbx-input)] border border-slate-800 rounded-md" title="放大" @click="zoom = Math.min(1.6, zoom + 0.1)">+</button>
          <button class="px-2 py-1 hover:text-slate-100 bg-[var(--sbx-input)] border border-slate-800 rounded-md flex items-center gap-1 text-[11px]"
            title="刷新世界状态" @click="onRefresh">
            <RefreshCw class="w-3 h-3 text-cyan-400" />
          </button>
        </div>
      </div>
    </div>

    <!-- 播放 HUD:舞台 pills + 控制 -->
    <div class="px-4 py-2 shrink-0 bg-[var(--sbx-subheader)] border-b border-slate-900 flex items-center justify-between text-xs flex-wrap gap-2 z-10">
      <div class="flex items-center gap-1.5 overflow-x-auto whitespace-nowrap min-w-0">
        <span class="text-[11px] text-slate-400 font-mono mr-1 shrink-0">推演时序:</span>
        <template v-if="stages.length">
          <button v-for="s in stages" :key="s.i" @click="curStage = s.i"
            class="sbx-stage-pill"
            :class="{ 'is-active': curStage === s.i, 'is-done': curStage > s.i }">
            <span class="w-1.5 h-1.5 rounded-full bg-current" :class="{ 'animate-ping': curStage === s.i }" />
            <span>{{ s.i }}. {{ s.pill }}</span>
          </button>
        </template>
        <span v-else class="text-[11px] text-slate-500">尚无传播效果 —— 施加行动或推进世界后,这里播放因果级联</span>
      </div>
      <div class="flex items-center gap-2">
        <button class="p-1.5 rounded bg-slate-900 hover:bg-slate-800 text-slate-300 border border-slate-800" title="上一步传导"
          :disabled="!stages.length" @click="stepPrev">
          <SkipBack class="w-3.5 h-3.5" />
        </button>
        <button class="px-3 py-1 rounded bg-[var(--td-brand-color)] hover:bg-[var(--td-brand-color-hover)] text-white font-medium text-xs flex items-center gap-1.5 transition"
          :disabled="!stages.length" @click="playing = !playing">
          <Pause v-if="playing" class="w-3.5 h-3.5" /><Play v-else class="w-3.5 h-3.5" />
          {{ playing ? '暂停演进' : '动态演播' }}
        </button>
        <button class="p-1.5 rounded bg-slate-900 hover:bg-slate-800 text-slate-300 border border-slate-800" title="下一步传导"
          :disabled="!stages.length" @click="stepNext">
          <SkipForward class="w-3.5 h-3.5" />
        </button>
        <div class="flex items-center bg-slate-900 border border-slate-800 rounded px-2 py-0.5 text-[10px] text-slate-300 font-mono">
          <span class="text-slate-500 mr-1">倍速:</span>
          <button class="text-cyan-400 font-bold hover:underline" @click="cycleSpeed">{{ speed.toFixed(1) }}x</button>
        </div>
        <button class="px-2 py-1 rounded text-[11px] border transition"
          :class="badges ? 'bg-cyan-950 text-cyan-300 border-cyan-500/40' : 'bg-slate-900 text-slate-400 border-slate-800'"
          @click="badges = !badges">
          {{ badges ? '气泡信息: 开' : '气泡信息: 关' }}
        </button>
      </div>
    </div>

    <!-- 因果链画布 -->
    <div class="flex-1 relative bg-[var(--sbx-canvas)] sbx-canvas-grid overflow-hidden flex items-center justify-center p-6">
      <!-- 空态 -->
      <div v-if="!stages.length" class="text-center space-y-3">
        <div class="w-12 h-12 mx-auto rounded-xl bg-slate-900 border border-slate-800 flex items-center justify-center">
          <Activity class="w-5 h-5 text-slate-500" />
        </div>
        <p class="text-xs text-slate-400">尚无传播效果 —— 此世界还没有触发过任何行动或规则</p>
        <p class="text-[11px] text-slate-500 max-w-md leading-relaxed">
          自动推进不会凭空产生变化:推进只走时间,只有「应用场景」排期的行动或行动卡里手动排期的行动到期执行后,
          这里才会逐阶段播放因果级联。当前世界若无待执行事件,先回「场景/行动」施加冲击。
        </p>
        <div class="flex items-center justify-center gap-2">
          <button class="px-3 py-1 rounded bg-blue-600 hover:bg-blue-500 text-white text-xs font-medium transition" @click="doStep(1)">
            推进世界 Step +1
          </button>
        </div>
      </div>

      <div v-else class="w-full h-full flex items-center justify-center transition-transform duration-200" :style="{ transform: `scale(${zoom})` }">
        <svg class="w-full h-full max-w-5xl" :viewBox="`0 0 760 ${viewH}`" style="max-height: 100%">
          <defs>
            <marker id="sbArrowPurple" viewBox="0 0 10 10" refX="6" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
              <path d="M 0 1 L 9 5 L 0 9 z" fill="var(--app-accent-purple)" />
            </marker>
            <marker id="sbArrowCyan" viewBox="0 0 10 10" refX="6" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
              <path d="M 0 1 L 9 5 L 0 9 z" fill="var(--app-accent-blue)" />
            </marker>
            <marker id="sbArrowRose" viewBox="0 0 10 10" refX="6" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
              <path d="M 0 1 L 9 5 L 0 9 z" fill="var(--td-error-color)" />
            </marker>
            <marker id="sbArrowAmber" viewBox="0 0 10 10" refX="6" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
              <path d="M 0 1 L 9 5 L 0 9 z" fill="var(--td-warning-color)" />
            </marker>
            <filter id="sbGlowPurple" x="-40%" y="-40%" width="180%" height="180%">
              <feDropShadow dx="0" dy="0" stdDeviation="6" flood-color="var(--app-accent-purple)" flood-opacity="0.35" />
            </filter>
            <filter id="sbGlowCyan" x="-40%" y="-40%" width="180%" height="180%">
              <feDropShadow dx="0" dy="0" stdDeviation="7" flood-color="var(--app-accent-blue)" flood-opacity="0.35" />
            </filter>
            <filter id="sbGlowRose" x="-40%" y="-40%" width="180%" height="180%">
              <feDropShadow dx="0" dy="0" stdDeviation="7" flood-color="var(--td-error-color)" flood-opacity="0.35" />
            </filter>
            <filter id="sbGlowAmber" x="-40%" y="-40%" width="180%" height="180%">
              <feDropShadow dx="0" dy="0" stdDeviation="6" flood-color="var(--td-warning-color)" flood-opacity="0.35" />
            </filter>
          </defs>

          <!-- 边 + 光子波 -->
          <g v-for="(e, i) in edges" :key="e.key">
            <line :x1="e.x1" :y1="e.y1" :x2="e.x2" :y2="e.y2" :stroke="lit(i + 1) ? e.color : 'var(--sbx-edge)'"
              :stroke-width="lit(i + 1) ? 2.5 : 1.5" stroke-dasharray="5 4" :marker-end="`url(#${e.marker})`"
              :class="lit(i) ? 'animate-[dash_1s_linear_infinite]' : ''" />
            <circle v-if="lit(i + 1) && curStage === i + 1" :cx="e.x1" :cy="e.y1" r="4" :fill="e.photon" :filter="e.glow">
              <animate attributeName="cx" :from="e.x1" :to="e.x2" dur="1.2s" repeatCount="indefinite" />
              <animate attributeName="cy" :from="e.y1" :to="e.y2" dur="1.2s" repeatCount="indefinite" />
            </circle>
            <g :transform="`translate(${e.bx}, ${e.by})`">
              <rect x="0" y="0" :width="e.bw" height="20" rx="4" fill="var(--sbx-node)"
                :stroke="lit(i + 1) ? e.color : 'var(--sbx-edge-strong)'" stroke-width="1.2"
                :filter="lit(i + 1) ? e.glow : 'none'" />
              <text :x="e.bw / 2" y="14" text-anchor="middle" :fill="lit(i + 1) ? e.textColor : 'var(--sbx-muted)'"
                font-size="9" font-weight="bold" letter-spacing=".5">{{ e.label }}</text>
            </g>
          </g>

          <!-- 源节点(行动/规则) -->
          <g class="cursor-pointer" :opacity="nodeOpacity(srcNode.label)" @click="selected = srcNode">
            <template v-if="srcNode.kind === 'diamond'">
              <circle v-if="curStage === 0" :cx="srcNode.x" :cy="srcNode.y" r="34" fill="none" stroke="var(--app-accent-purple)" stroke-width="2" opacity=".8" class="animate-ping" style="transform-box: fill-box; transform-origin: center" />
              <polygon :points="diamond(srcNode.x, srcNode.y, 24)" fill="var(--app-accent-purple)" filter="url(#sbGlowPurple)" />
            </template>
            <template v-else>
              <rect :x="srcNode.x - 52" :y="srcNode.y - 15" width="104" height="30" rx="6" fill="var(--app-accent-purple)" filter="url(#sbGlowPurple)" />
              <text :x="srcNode.x" :y="srcNode.y + 4" text-anchor="middle" fill="#fff" font-size="10" font-weight="bold">规则节点</text>
            </template>
            <text :x="srcNode.x" :y="srcNode.y + 46" text-anchor="middle" fill="var(--sbx-source-label)" font-size="11.5" font-weight="600">
              {{ short(srcNode.label, 16) }}
            </text>
            <text :x="srcNode.x" :y="srcNode.y + 62" text-anchor="middle" fill="var(--sbx-source-meta)" font-size="9" font-family="monospace">
              {{ srcNode.sub }}
            </text>
          </g>

          <!-- 实体节点 -->
          <g v-for="n in entityNodes" :key="n.key" class="cursor-pointer" :opacity="nodeOpacity(n.label)" @click="selected = n">
            <circle v-if="curStage === n.stage.i" :cx="n.x" :cy="n.y" :r="n.r + 14" fill="none" :stroke="n.color" stroke-width="2.5" opacity=".9" class="animate-ping" style="transform-box: fill-box; transform-origin: center" />
            <circle :cx="n.x" :cy="n.y" :r="n.r" :fill="n.color" :filter="`url(#${n.glow})`"
              :class="'transition-transform duration-200 group-hover:scale-110'" />
            <circle :cx="n.x" :cy="n.y" :r="n.r" fill="none" :stroke="n.color" stroke-width="1" opacity=".5" :transform="`translate(0,0)`" />
            <text :x="n.x" :y="n.y + 4" text-anchor="middle" fill="#fff" font-size="11" font-weight="bold">{{ n.r > 20 ? short(n.label, 8) : '' }}</text>
            <text :x="n.x" :y="n.y + n.r + 18" text-anchor="middle" fill="var(--sbx-text)" font-size="11.5" font-weight="600">
              {{ short(n.label, 16) }}
            </text>
            <text :x="n.x" :y="n.y + n.r + 33" text-anchor="middle" fill="var(--sbx-faint)" font-size="9" font-family="monospace">
              {{ n.sub }}
            </text>
            <!-- 冲击气泡 -->
            <g v-if="badges && curStage >= n.stage.i" :transform="`translate(${n.x + n.r + 6}, ${n.y - 22})`">
              <rect x="0" y="0" :width="badgeW(n.stage)" height="30" rx="4" fill="var(--sbx-node-alt)" :stroke="n.color" stroke-width="1.2" />
              <text x="7" y="13" :fill="n.color" font-size="9.5" font-weight="bold">{{ short(n.stage.desc, 13) }}</text>
              <text x="7" y="25" fill="var(--sbx-text-2)" font-size="9" font-family="monospace">
                {{ n.stage.delta ? `Δ ${n.stage.delta}` : `T${n.stage.tick} · ${n.stage.rel}` }}
              </text>
            </g>
          </g>
        </svg>
      </div>

      <!-- 图例 -->
      <div v-if="stages.length" class="absolute left-6 bottom-6 bg-[var(--sbx-panel)] border border-slate-800 rounded-lg p-3 text-xs space-y-2 backdrop-blur-md shadow-2xl">
        <div class="flex items-center gap-2">
          <span class="w-3.5 h-3.5 rounded-sm bg-[var(--app-accent-purple)]" />
          <span class="text-slate-400">行动 / 规则层 (Actions & Rules)</span>
        </div>
        <div class="flex items-center gap-2">
          <span class="w-3.5 h-3.5 rounded-full bg-[var(--app-accent-blue)]" />
          <span class="text-slate-100 font-semibold">受波及世界实体</span>
        </div>
        <div class="flex items-center gap-2">
          <span class="w-3.5 h-3.5 rounded-full bg-[var(--td-warning-color)]" />
          <span class="text-slate-400">不可运算 · 已跳过</span>
        </div>
        <div class="flex items-center gap-2 text-[10px] text-slate-400 font-mono pt-1 border-t border-slate-800">
          <span>因果链: MODIFIES ➔ CAUSES (真实引擎效果)</span>
        </div>
      </div>

      <!-- 节点检查器 -->
      <div v-if="selected" class="absolute right-6 top-6 w-80 bg-slate-950/95 border border-purple-500/50 rounded-xl p-4 shadow-2xl backdrop-blur-md text-xs z-30">
        <div class="flex items-center justify-between pb-2 border-b border-slate-800">
          <div class="flex items-center gap-2 min-w-0">
            <span class="w-2 h-2 rounded-full bg-purple-400 shrink-0" />
            <span class="font-bold text-slate-100 text-sm truncate">{{ selected.label }}</span>
          </div>
          <button class="text-slate-400 hover:text-slate-100 text-base leading-none p-1" @click="selected = null">×</button>
        </div>
        <div class="py-2.5 space-y-1.5">
          <div v-for="row in inspectorRows" :key="row.k" class="flex justify-between gap-3">
            <span class="text-slate-500 shrink-0">{{ row.k }}:</span>
            <span class="text-slate-200 text-right truncate" :class="row.mono ? 'font-mono' : ''">{{ row.v }}</span>
          </div>
        </div>
        <div class="pt-2 border-t border-slate-800 grid grid-cols-2 gap-2">
          <button class="py-1.5 rounded bg-[var(--td-brand-color)] hover:bg-[var(--td-brand-color-hover)] text-white font-medium transition" @click="advanceNode">
            推进当前节点
          </button>
          <button class="py-1.5 rounded bg-slate-800 hover:bg-slate-700 text-cyan-300 border border-slate-700 font-medium transition" @click="injectAsk">
            注入指令分析
          </button>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { Activity, Pause, Play, RefreshCw, Search, SkipBack, SkipForward } from 'lucide-vue-next'
import { curStage, doStep, propStages, refreshAll, tick, type PropStage } from '../useSandbox'

const emit = defineEmits<{ (e: 'ask', text: string): void }>()

const query = ref('')
const zoom = ref(1)
const playing = ref(false)
const speed = ref(1)
const badges = ref(true)

const stages = computed(() => propStages.value)
const viewH = computed(() => Math.max(480, 230 + stages.value.length * 88))
const lit = (i: number) => i <= curStage.value && curStage.value > 0

// 初始展示完整链
watch(() => stages.value.length, (n) => { if (curStage.value === 0 && n) curStage.value = n }, { immediate: true })

let timer: number | null = null
function restartTimer() {
  if (timer) { clearInterval(timer); timer = null }
  if (!playing.value || !stages.value.length) return
  timer = window.setInterval(() => {
    const n = stages.value.length
    curStage.value = curStage.value >= n ? 1 : curStage.value + 1
  }, 1800 / speed.value)
}
watch([playing, speed], restartTimer)
watch(() => stages.value.length, restartTimer)
onBeforeUnmount(() => { if (timer) clearInterval(timer) })

function stepPrev() { curStage.value = Math.max(1, curStage.value - 1); playing.value = false }
function stepNext() { curStage.value = Math.min(stages.value.length, curStage.value + 1); playing.value = false }
function cycleSpeed() {
  const idx = [0.5, 1, 2].indexOf(speed.value)
  speed.value = [0.5, 1, 2][(idx + 1) % 3]
}
async function onRefresh() { playing.value = false; await refreshAll(); curStage.value = stages.value.length }

// ---- 节点/边几何 ----
interface GeoNode {
  key: string; x: number; y: number; r: number; label: string; sub: string; color: string; glow: string
  kind: 'diamond' | 'rule' | 'entity'; stage: PropStage
}
const srcStage = computed<PropStage | null>(() => stages.value[0] || null)
const srcNode = computed<GeoNode>(() => {
  const s = srcStage.value
  return {
    key: 'src', x: 430, y: 66, r: 24,
    label: s?.srcLabel || '-', sub: s ? `T${s.tick} · ${s.level}` : '',
    color: 'var(--app-accent-purple)', glow: 'sbGlowPurple',
    kind: s?.level === 'L1' ? 'diamond' : 'rule', stage: s as PropStage,
  }
})
function colorOf(s: PropStage): { color: string; glow: string; marker: string; photon: string } {
  if (s.skipped) return { color: 'var(--td-warning-color)', glow: 'sbGlowAmber', marker: 'sbArrowAmber', photon: 'var(--td-warning-color)' }
  if (s.level === 'L1') return { color: 'var(--app-accent-purple)', glow: 'sbGlowPurple', marker: 'sbArrowPurple', photon: '#fff' }
  return { color: 'var(--app-accent-blue)', glow: 'sbGlowCyan', marker: 'sbArrowCyan', photon: 'var(--app-accent-blue)' }
}
const entityNodes = computed<GeoNode[]>(() => stages.value.map((s, i) => {
  const c = colorOf(s)
  return {
    key: `n${s.i}`, x: i % 2 === 0 ? 320 : 545, y: 168 + i * 88, r: 21,
    label: s.tgtLabel || s.objectName || '-', sub: `${s.objectName || '世界实体'} · T${s.tick}`,
    color: c.color, glow: c.glow, kind: 'entity', stage: s,
  }
}))
function nodeCenter(idx: number): { x: number; y: number } {
  if (idx < 0) return { x: srcNode.value.x, y: srcNode.value.y }
  const n = entityNodes.value[idx]
  return { x: n.x, y: n.y }
}
const edges = computed(() => stages.value.map((s, i) => {
  const from = nodeCenter(i - 1)
  const to = nodeCenter(i)
  const c = colorOf(s)
  const dx = to.x - from.x, dy = to.y - from.y
  const len = Math.hypot(dx, dy) || 1
  const pad = 26
  const x1 = from.x + (dx / len) * pad, y1 = from.y + (dy / len) * pad
  const x2 = to.x - (dx / len) * pad, y2 = to.y - (dy / len) * pad
  const bw = s.rel.length * 6.4 + 16
  return {
    key: `e${s.i}`, x1, y1, x2, y2,
    color: c.color, marker: c.marker, photon: c.photon, glow: `url(#${c.glow})`,
    label: s.rel, bw, bx: (x1 + x2) / 2 - bw / 2, by: (y1 + y2) / 2 - 10,
    textColor: s.skipped ? 'var(--sbx-stage-skipped)' : s.level === 'L1' ? 'var(--sbx-stage-l1)' : 'var(--sbx-stage-normal)',
  }
}))
function diamond(cx: number, cy: number, r: number) {
  return `${cx},${cy - r} ${cx + r},${cy} ${cx},${cy + r} ${cx - r},${cy}`
}
function badgeW(s: PropStage) { return Math.max(92, Math.min(140, s.desc.length * 6.4 + 16)) }
function nodeOpacity(label: string) {
  if (!query.value.trim()) return 1
  return label.toLowerCase().includes(query.value.trim().toLowerCase()) ? 1 : 0.18
}
function short(v: string, n: number) { return v.length > n ? `${v.slice(0, n)}…` : v }

// ---- 检查器 ----
const selected = ref<GeoNode | null>(null)
const inspectorRows = computed(() => {
  const s = selected.value?.stage
  if (!s) return []
  const rows = [
    { k: '本体类型', v: s.objectName || '世界实体', mono: false },
    { k: '层级归属', v: s.level === 'L1' ? '推演层 · 行动效果' : '推演层 · 规则传播', mono: false },
    { k: 'Tick', v: `T${s.tick}`, mono: true },
    { k: '关系语义', v: s.rel, mono: true },
    { k: '变更', v: s.delta || s.desc, mono: false },
    { k: '实体标识', v: s.entityKey || '-', mono: true },
  ]
  const afterKeys = Object.keys(s.after || {}).slice(0, 3)
  for (const k of afterKeys) rows.push({ k: `after.${k}`, v: String(s.after[k]), mono: true })
  return rows
})
async function advanceNode() { selected.value = null; await doStep(1) }
function injectAsk() {
  const s = selected.value
  if (!s) return
  const text = `针对实体「${s.label}」在 T${s.stage.tick} 的${s.stage.level === 'L1' ? '行动效果' : '规则传播'}展开推演分析:${s.stage.desc}`
  selected.value = null
  emit('ask', text)
}
</script>