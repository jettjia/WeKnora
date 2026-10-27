<template>
  <div class="sbpp">
    <!-- 播放控制条:阶段 pills + 播放/倍速/气泡 -->
    <div class="sbpp__ctrl">
      <div class="sbpp__pills">
        <span class="sbpp__pills-label">{{ t('kg.sb.ppTimeline') }}</span>
        <button v-for="(st, i) in stages" :key="i" class="sbpp__pill"
          :class="{ 'is-active': i === cur, 'is-passed': i < cur }" @click="go(i)">
          <span class="sbpp__pill-dot" />
          <span>{{ st.pill }}</span>
        </button>
      </div>
      <div class="sbpp__ops">
        <button class="sbpp__op" :title="t('kg.sb.ppPrev')" :disabled="cur <= 0" @click="go(cur - 1)">
          <t-icon name="chevron-left" />
        </button>
        <button class="sbpp__play" @click="playing = !playing">
          <t-icon :name="playing ? 'pause-circle' : 'play-circle'" />
          <span>{{ playing ? t('kg.sb.ppPause') : t('kg.sb.ppPlay') }}</span>
        </button>
        <button class="sbpp__op" :title="t('kg.sb.ppNext')" :disabled="cur >= stages.length - 1" @click="go(cur + 1)">
          <t-icon name="chevron-right" />
        </button>
        <div class="sbpp__speed">
          <span>{{ t('kg.sb.ppSpeed') }}</span>
          <button @click="cycleSpeed">{{ speed.toFixed(1) }}x</button>
        </div>
        <button class="sbpp__badge-toggle" :class="{ 'is-on': showBadges }" @click="showBadges = !showBadges">
          {{ t('kg.sb.ppBadges') }}: {{ showBadges ? t('kg.sb.ppOn') : t('kg.sb.ppOff') }}
        </button>
        <button class="sbpp__replay" @click="$emit('replay')">
          <t-icon name="refresh" /> {{ t('kg.sb.ppReplay') }}
        </button>
      </div>
    </div>

    <!-- SVG 因果链画布 -->
    <div class="sbpp__stage">
      <div v-if="!stages.length" class="sbpp__empty">
        <t-icon name="route" />
        <p>{{ t('kg.sb.ppEmpty') }}</p>
      </div>
      <svg v-else class="sbpp__svg" :viewBox="`0 0 760 ${viewH}`" preserveAspectRatio="xMidYMin meet">
        <defs>
          <marker id="sbppArrowP" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
            <path d="M 0 1 L 9 5 L 0 9 z" fill="#a855f7" />
          </marker>
          <marker id="sbppArrowC" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
            <path d="M 0 1 L 9 5 L 0 9 z" fill="#38bdf8" />
          </marker>
          <marker id="sbppArrowR" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
            <path d="M 0 1 L 9 5 L 0 9 z" fill="#f43f5e" />
          </marker>
          <filter id="sbppGlowP" x="-40%" y="-40%" width="180%" height="180%">
            <feDropShadow dx="0" dy="0" stdDeviation="6" flood-color="#a855f7" flood-opacity="0.75" />
          </filter>
          <filter id="sbppGlowC" x="-40%" y="-40%" width="180%" height="180%">
            <feDropShadow dx="0" dy="0" stdDeviation="6" flood-color="#38bdf8" flood-opacity="0.75" />
          </filter>
          <filter id="sbppGlowR" x="-40%" y="-40%" width="180%" height="180%">
            <feDropShadow dx="0" dy="0" stdDeviation="6" flood-color="#f43f5e" flood-opacity="0.75" />
          </filter>
        </defs>

        <template v-for="(st, i) in stages" :key="i">
          <!-- 连线:上一阶段目标 → 本阶段源(因果级联) -->
          <line v-if="i > 0" :x1="xSrcPrev" :y1="yOf(i - 1) + 26" :x2="xSrc" :y2="yOf(i) - 30"
            :stroke="i <= cur ? edgeColor(st) : 'rgba(71,85,105,.5)'" :stroke-width="i === cur ? 2.4 : 1.4"
            stroke-dasharray="5 4" :marker-end="i <= cur ? `url(#${edgeMarker(st)})` : ''" class="sbpp__edge" />
          <!-- 当前边光子波 -->
          <circle v-if="i === cur && playing" r="4" :fill="waveColor(st)" :filter="`url(#${glowFilter(st)})`">
            <animate attributeName="cy" :from="yOf(i) - 26" :to="yOf(i) - 4" dur="1.1s" repeatCount="indefinite" />
            <animate attributeName="cx" :values="`${xSrcPrev};${(xSrcPrev + xSrc) / 2};${xSrc}`" dur="1.1s" repeatCount="indefinite" />
          </circle>
          <!-- 关系徽章 pill -->
          <g :transform="`translate(${xSrc - 46}, ${yOf(i) - 22})`">
            <rect x="0" y="0" width="92" height="20" rx="4" fill="#0c1020"
              :stroke="i <= cur ? edgeColor(st) : 'rgba(71,85,105,.6)'" :stroke-width="i === cur ? 1.8 : 1"
              :filter="i === cur ? `url(#${glowFilter(st)})` : 'none'" />
            <text x="46" y="14" text-anchor="middle" :fill="i <= cur ? '#fff' : '#94a3b8'" font-size="10" font-weight="bold" letter-spacing="0.5">
              {{ st.rel }}
            </text>
          </g>

          <!-- 源节点(行动◆/规则●/系统▲) -->
          <g class="sbpp__node" @click="inspect(i, 'source')">
            <circle v-if="i === cur" :cx="xSrc" :cy="yOf(i)" r="34" fill="none" :stroke="edgeColor(st)" stroke-width="2" opacity="0.8" class="sbpp__ripple" />
            <polygon v-if="st.srcKind === 'SimAction'" :points="`${xSrc},${yOf(i) - 22} ${xSrc + 20},${yOf(i)} ${xSrc},${yOf(i) + 22} ${xSrc - 20},${yOf(i)}`"
              :fill="i <= cur ? '#a855f7' : '#6b21a8'" :filter="i <= cur ? 'url(#sbppGlowP)' : 'none'" />
            <circle v-else :cx="xSrc" :cy="yOf(i)" r="18" :fill="i <= cur ? (st.srcKind === 'SimRule' ? '#f59e0b' : '#38bdf8') : '#475569'"
              :filter="i <= cur ? `url(#${glowFilter(st)})` : 'none'" />
            <text :x="xSrc" :y="yOf(i) + 42" text-anchor="middle" :fill="i <= cur ? '#e2d9ff' : '#7d93b8'" font-size="11">
              {{ st.srcLabel }}
            </text>
          </g>

          <!-- 目标节点(实体) -->
          <g class="sbpp__node" @click="inspect(i, 'target')">
            <circle v-if="i === cur" :cx="xTgt" :cy="yOf(i) + 108" r="36" fill="none" stroke="#38bdf8" stroke-width="2.5" opacity="0.9" class="sbpp__ripple" />
            <circle :cx="xTgt" :cy="yOf(i) + 108" r="22" :fill="i <= cur ? '#0ea5e9' : '#475569'" :filter="i <= cur ? 'url(#sbppGlowC)' : 'none'" />
            <text :x="xTgt" :y="yOf(i) + 112" text-anchor="middle" fill="#fff" font-size="10" font-weight="bold">
              {{ st.tgtShort }}
            </text>
            <text :x="xTgt" :y="yOf(i) + 150" text-anchor="middle" :fill="i <= cur ? '#bae6fd' : '#7d93b8'" font-size="11">
              {{ st.tgtLabel }}
            </text>
            <!-- 影响气泡 -->
            <g v-if="showBadges && i <= cur && st.impact" :transform="`translate(${xTgt + 32}, ${yOf(i) + 86})`">
              <rect x="0" y="0" :width="st.impactW" height="34" rx="4" fill="#082f49" stroke="#38bdf8" stroke-width="1.5" />
              <text x="8" y="14" fill="#7dd3fc" font-size="10" font-weight="bold">{{ st.impact }}</text>
              <text x="8" y="28" fill="#bae6fd" font-size="9" font-family="monospace">{{ st.impactSub }}</text>
            </g>
          </g>
        </template>
      </svg>

      <!-- 节点检查器 -->
      <div v-if="insp" class="sbpp__insp">
        <div class="sbpp__insp-h">
          <span class="sbpp__insp-dot" />
          <span class="sbpp__insp-name">{{ insp.title }}</span>
          <button class="sbpp__insp-x" @click="insp = null">✕</button>
        </div>
        <div class="sbpp__insp-b">
          <div class="sbpp__insp-kv"><span>{{ t('kg.sb.ppInspType') }}</span><span class="is-mono">{{ insp.type }}</span></div>
          <div class="sbpp__insp-kv"><span>{{ t('kg.sb.ppInspLayer') }}</span><span class="is-cyan">{{ insp.layer }}</span></div>
          <div v-for="kv in insp.props" :key="kv.k" class="sbpp__insp-kv"><span>{{ kv.k }}</span><span class="is-mono">{{ kv.v }}</span></div>
        </div>
        <div class="sbpp__insp-f">
          <button class="is-primary" @click="$emit('step'); insp = null">{{ t('kg.sb.ppAdvance') }}</button>
          <button @click="$emit('ask', insp.askText); insp = null">{{ t('kg.sb.ppAnalyze') }}</button>
        </div>
      </div>

      <!-- 图例 -->
      <div class="sbpp__legend">
        <div><span class="sbpp__lg-dot is-action" /> SimAction/{{ t('kg.sb.ppLgAction') }}</div>
        <div><span class="sbpp__lg-dot is-rule" /> SimRule/{{ t('kg.sb.ppLgRule') }}</div>
        <div><span class="sbpp__lg-dot is-ent" /> {{ t('kg.sb.ppLgEntity') }}</div>
        <div class="sbpp__lg-chain">{{ t('kg.sb.ppLgChain') }}</div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
// 因果传播播放器(参照官方推演沙盘):真数据驱动——阶段 pills 逐效果步进,播放/倍速/
// 光子波沿边流动/当前节点涟漪/影响气泡(delta+after)/节点检查器(推进/注入 AI 分析)。
// 每个效果 = 一个阶段:源(行动◆/规则●) —MODIFIES|CAUSES→ 目标实体,按 tick 升序级联。
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'

interface EffectLike {
  id: string
  tick: number
  level: string
  actionId?: string
  ruleId?: string
  entityRefs?: any
  detail?: any
  after?: any
  before?: any
}

const props = defineProps<{ effects: EffectLike[]; tick: number }>()
const emit = defineEmits<{ (e: 'step'): void; (e: 'replay'): void; (e: 'ask', text: string): void }>()
const { t } = useI18n()

const cur = ref(0)
const playing = ref(false)
const speed = ref(1)
const showBadges = ref(true)
const insp = ref<null | { title: string; type: string; layer: string; props: Array<{ k: string; v: string }>; askText: string }>(null)
let timer = 0

const stages = computed(() => {
  const list = [...(props.effects || [])].sort((a, b) => a.tick - b.tick || (a.level === 'L1' ? -1 : 1))
  return list.slice(-8).map((ef) => {
    const refs = ef.entityRefs || {}
    const det = ef.detail || {}
    const srcKind = ef.actionId ? 'SimAction' : ef.ruleId ? 'SimRule' : 'SimEvent'
    const srcLabel = String(det.action || det.rule || (srcKind === 'SimAction' ? t('kg.sb.ppAction') : srcKind === 'SimRule' ? t('kg.sb.ppRule') : t('kg.sb.ppSystem'))).slice(0, 14)
    const obj = String(refs.object || '')
    const ekey = String(refs.entityKey || '')
    const delta = String(refs.delta || '')
    const after = ef.after || {}
    const afterStr = Object.entries(after).map(([k, v]) => `${k}→${v}`).join(' ')
    const skipped = det.skipped === true
    return {
      pill: `T${ef.tick} ${ef.level === 'L1' ? t('kg.sb.ppL1') : t('kg.sb.ppL2')}`,
      rel: ef.level === 'L2' ? 'CAUSES' : 'MODIFIES',
      srcKind,
      srcLabel,
      tgtLabel: `${obj} · ${ekey.replace(obj + '#', '#')}`.slice(0, 22),
      tgtShort: obj.slice(0, 4),
      desc: String(det.desc || ''),
      impact: skipped ? `⚠ ${t('kg.sb.ppSkipped')}` : delta ? `⚡ ${delta}` : afterStr ? `⚡ ${t('kg.sb.ppChanged')}` : '',
      impactSub: afterStr ? `after: ${afterStr.slice(0, 26)}` : String(det.summary || '').slice(0, 30),
      impactW: Math.max(120, Math.min(190, (afterStr || delta || '').length * 7 + 40)),
      tick: ef.tick,
      level: ef.level,
      skipped,
    }
  })
})

const viewH = computed(() => Math.max(420, stages.value.length * 170 + 60))
const xSrc = 300
const xSrcPrev = 300
const xTgt = 470
const yOf = (i: number) => 80 + i * 170

const edgeColor = (st: any) => (st.level === 'L2' ? '#38bdf8' : '#a855f7')
const edgeMarker = (st: any) => (st.level === 'L2' ? 'sbppArrowC' : 'sbppArrowP')
const glowFilter = (st: any) => (st.level === 'L2' ? 'sbppGlowC' : 'sbppGlowP')
const waveColor = (st: any) => (st.level === 'L2' ? '#7dd3fc' : '#f3e8ff')

function go(i: number) {
  cur.value = Math.max(0, Math.min(stages.value.length - 1, i))
}
function cycleSpeed() {
  speed.value = speed.value === 1 ? 2 : speed.value === 2 ? 0.5 : 1
}
function inspect(i: number, which: 'source' | 'target') {
  const st = stages.value[i]
  if (!st) return
  if (which === 'source') {
    insp.value = {
      title: st.srcLabel, type: st.srcKind, layer: t('kg.sb.ppLayerSim'),
      props: [
        { k: t('kg.sb.ppTickN'), v: `T${st.tick}` },
        { k: t('kg.sb.ppLevelN'), v: st.level },
        { k: t('kg.sb.ppDescN'), v: st.desc.slice(0, 30) || '-' },
      ],
      askText: `针对「${st.srcLabel}」在因果链中的演进展开推演分析`,
    }
  } else {
    insp.value = {
      title: st.tgtLabel, type: 'SimEntity', layer: t('kg.sb.ppLayerWorld'),
      props: [
        { k: t('kg.sb.ppTickN'), v: `T${st.tick}` },
        { k: t('kg.sb.ppLevelN'), v: st.level },
        { k: t('kg.sb.ppChangeN'), v: st.impact ? `${st.impact} ${st.impactSub}` : '-' },
      ],
      askText: `针对实体「${st.tgtLabel}」在因果链中的演进展开推演分析`,
    }
  }
}

watch(() => [props.effects, props.tick], () => {
  cur.value = 0
})
watch(playing, (v) => {
  window.clearInterval(timer)
  if (v && stages.value.length) {
    timer = window.setInterval(() => {
      if (cur.value >= stages.value.length - 1) cur.value = 0
      else cur.value++
    }, 1800 / speed.value)
  }
})
watch(speed, () => {
  if (playing.value) {
    window.clearInterval(timer)
    timer = window.setInterval(() => {
      if (cur.value >= stages.value.length - 1) cur.value = 0
      else cur.value++
    }, 1800 / speed.value)
  }
})
onBeforeUnmount(() => window.clearInterval(timer))
watch(stages, (s) => { if (cur.value >= s.length) cur.value = Math.max(0, s.length - 1) })
</script>

<style lang="less" scoped>
.sbpp { width: 100%; height: 100%; display: flex; flex-direction: column; min-height: 0; overflow: hidden;
  &__ctrl {
    flex: 0 0 auto; display: flex; align-items: center; justify-content: space-between; gap: 10px;
    padding: 7px 10px; border-bottom: 1px solid rgba(71, 85, 105, .5); background: rgba(6, 10, 21, .8);
    flex-wrap: wrap;
  }
  &__pills { display: flex; align-items: center; gap: 5px; overflow-x: auto; }
  &__pills-label { font-size: 11px; color: #7d93b8; font-family: monospace; flex: 0 0 auto; }
  &__pill {
    display: inline-flex; align-items: center; gap: 5px; font-size: 11px; font-weight: 600;
    padding: 3px 9px; border-radius: 6px; cursor: pointer; white-space: nowrap;
    border: 1px solid rgba(51, 65, 85, .9); background: #060a15; color: #64748b;
    &:hover { color: #cbd5e1; }
    &.is-active { background: rgba(88, 28, 135, .9); color: #e9d5ff; border-color: #c084fc;
      box-shadow: 0 0 12px rgba(168, 85, 247, .5); }
    &.is-passed { color: #67e8f9; border-color: rgba(34, 211, 238, .3); background: #0b1220; }
  }
  &__pill-dot { width: 6px; height: 6px; border-radius: 50%; background: #475569; }
  &__pill.is-active &__pill-dot { background: #e9d5ff; animation: sbpp-ping 1.1s infinite; }
  &__pill.is-passed &__pill-dot { background: #22d3ee; }
  &__ops { display: flex; align-items: center; gap: 7px; flex: 0 0 auto; }
  &__op {
    padding: 4px 7px; border-radius: 6px; border: 1px solid rgba(51, 65, 85, .9); background: #0b1220;
    color: #cbd5e1; cursor: pointer; &:hover:not(:disabled) { background: #16203a; color: #fff; }
    &:disabled { opacity: .4; cursor: default; }
  }
  &__play {
    display: inline-flex; align-items: center; gap: 5px; padding: 4px 12px; border-radius: 6px;
    border: none; background: #7c3aed; color: #fff; font-weight: 600; cursor: pointer; font-size: 12px;
    box-shadow: 0 0 12px rgba(124, 58, 237, .45);
    &:hover { background: #8b5cf6; }
  }
  &__speed {
    display: inline-flex; align-items: center; gap: 4px; font-size: 10px; color: #94a3b8;
    border: 1px solid rgba(51, 65, 85, .9); border-radius: 6px; padding: 3px 8px; background: #0b1220;
    button { border: none; background: transparent; color: #22d3ee; font-weight: 700; cursor: pointer; font-family: monospace; }
  }
  &__badge-toggle, &__replay {
    font-size: 11px; padding: 4px 9px; border-radius: 6px; cursor: pointer;
    border: 1px solid rgba(51, 65, 85, .9); background: #0b1220; color: #64748b;
    display: inline-flex; align-items: center; gap: 4px;
    &:hover { color: #cbd5e1; }
    &.is-on { color: #67e8f9; border-color: rgba(34, 211, 238, .4); background: rgba(8, 47, 73, .5); }
  }
  &__replay { color: #93c5fd; border-color: rgba(59, 130, 246, .4); }

  &__stage { flex: 1; min-height: 0; position: relative; overflow: auto; background: #070b14; }
  &__svg { width: 100%; min-height: 100%; }
  &__edge { animation: sbpp-dash 1s linear infinite; }
  &__node { cursor: pointer; }
  &__ripple { animation: sbpp-ripple 1.2s ease-out infinite; transform-origin: center; transform-box: fill-box; }

  &__empty {
    height: 100%; display: flex; flex-direction: column; align-items: center; justify-content: center; gap: 10px;
    color: #55688a; font-size: 12px;
    :deep(.t-icon) { font-size: 34px; opacity: .5; }
  }

  &__insp {
    position: absolute; right: 14px; top: 14px; width: 270px; z-index: 6;
    background: rgba(2, 6, 23, .96); border: 1px solid rgba(168, 85, 247, .5); border-radius: 10px;
    box-shadow: 0 12px 34px rgba(0, 0, 0, .6); backdrop-filter: blur(6px);
  }
  &__insp-h { display: flex; align-items: center; gap: 7px; padding: 9px 11px 7px; border-bottom: 1px solid rgba(71, 85, 105, .5); }
  &__insp-dot { width: 8px; height: 8px; border-radius: 50%; background: #c084fc; box-shadow: 0 0 8px #c084fc; }
  &__insp-name { flex: 1; font-weight: 700; font-size: 12px; color: #f1f5f9; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  &__insp-x { border: none; background: transparent; color: #64748b; cursor: pointer; &:hover { color: #f87171; } }
  &__insp-b { padding: 7px 11px; }
  &__insp-kv { display: flex; justify-content: space-between; gap: 10px; font-size: 11px; padding: 3px 0;
    span:first-child { color: #64748b; } span:last-child { color: #e2e8f0; text-align: right; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; max-width: 160px; }
    .is-mono { font-family: monospace; color: #c4b5fd; }
    .is-cyan { color: #67e8f9; } }
  &__insp-f { display: flex; gap: 8px; padding: 8px 11px 11px;
    button { flex: 1; padding: 5px 0; border-radius: 6px; font-size: 11px; cursor: pointer;
      border: 1px solid rgba(124, 58, 237, .6); background: rgba(124, 58, 237, .18); color: #d8b4fe;
      &:hover { background: rgba(124, 58, 237, .32); }
      &.is-primary { border-color: #7c3aed; background: #7c3aed; color: #fff;
        &:hover { background: #8b5cf6; } } } }

  &__legend {
    position: absolute; left: 14px; bottom: 14px; z-index: 5;
    background: rgba(10, 16, 32, .92); border: 1px solid rgba(51, 65, 85, .9); border-radius: 8px;
    padding: 9px 12px; font-size: 11px; color: #cbd5e1; display: flex; flex-direction: column; gap: 6px;
    backdrop-filter: blur(4px);
  }
  &__lg-dot { display: inline-block; width: 10px; height: 10px; border-radius: 50%; margin-right: 7px; vertical-align: -1px;
    &.is-action { background: #a855f7; box-shadow: 0 0 8px #a855f7; border-radius: 2px; transform: rotate(45deg); }
    &.is-rule { background: #f59e0b; box-shadow: 0 0 8px #f59e0b; }
    &.is-ent { background: #0ea5e9; box-shadow: 0 0 8px #0ea5e9; } }
  &__lg-chain { font-size: 10px; color: #7d93b8; font-family: monospace; border-top: 1px solid rgba(51, 65, 85, .9); padding-top: 5px; }
}
@keyframes sbpp-ping { 0% { opacity: 1; } 50% { opacity: .3; } 100% { opacity: 1; } }
@keyframes sbpp-ripple { 0% { opacity: .9; transform: scale(.6); } 100% { opacity: 0; transform: scale(1.5); } }
@keyframes sbpp-dash { to { stroke-dashoffset: -18; } }
</style>
