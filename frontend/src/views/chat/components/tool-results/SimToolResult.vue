<template>
  <div class="sim-tool-result">
    <div class="sim-head">
      <span class="sim-title">{{ title }}</span>
      <a v-if="worldLink" class="sim-link" :href="worldLink" target="_blank" rel="noopener">在沙盘中查看 ↗</a>
    </div>

    <!-- 创建世界 -->
    <div v-if="isCreate" class="sim-body">
      <div class="sim-row"><span class="k">世界</span><span class="v">{{ data.name || data.worldId }}</span></div>
      <div class="sim-row"><span class="k">worldId</span><span class="v mono">{{ data.worldId }}</span></div>
      <div class="sim-row"><span class="k">基线检查点</span><span class="v mono">{{ data.baselineCheckpointId || '—' }}</span></div>
      <div v-if="data.note" class="sim-note">{{ data.note }}</div>
    </div>

    <!-- 世界列表 -->
    <div v-else-if="isList" class="sim-body">
      <div v-for="w in worlds" :key="w.worldId" class="sim-row">
        <span class="k">{{ w.name || w.worldId }}</span>
        <span class="v mono">T{{ w.tick }} · {{ w.domainId }}</span>
      </div>
      <div v-if="!worlds.length" class="sim-note">暂无活跃世界</div>
    </div>

    <!-- 推进/状态:态势 + 待执行 + 效果计数 -->
    <div v-else-if="isStep || isState" class="sim-body">
      <div class="sim-row"><span class="k">tick</span><span class="v mono">{{ worldTick }}</span></div>
      <div class="sim-row"><span class="k">态势</span><span class="v">{{ postureLabel }}</span></div>
      <div class="sim-row"><span class="k">待执行事件</span><span class="v mono">{{ pendingCount }}</span></div>
      <div class="sim-row"><span class="k">最近效果</span><span class="v mono">{{ effectsCount }}</span></div>
      <div v-if="topRisk" class="sim-note">{{ topRisk }}</div>
    </div>

    <!-- 注入/行动:效果摘要 -->
    <div v-else-if="isInject || isApply || isPreview" class="sim-body">
      <div class="sim-row"><span class="k">tick</span><span class="v mono">{{ data.tick ?? '—' }}</span></div>
      <div class="sim-row"><span class="k">效果</span><span class="v mono">{{ effectList.length }} 条 · 传导 {{ data.propagated ?? 0 }} 项</span></div>
      <div v-for="(o, i) in observations.slice(0, 4)" :key="i" class="sim-note">{{ o }}</div>
    </div>

    <!-- 对比 -->
    <div v-else-if="isCompare" class="sim-body">
      <div class="sim-row"><span class="k">差异项</span><span class="v mono">{{ diffCount }}</span></div>
      <div v-if="kpiDelta" class="sim-note">{{ kpiDelta }}</div>
    </div>

    <!-- 报告 -->
    <div v-else-if="isReport" class="sim-body">
      <pre class="sim-report">{{ reportText }}</pre>
    </div>

    <!-- 兜底:原始 JSON -->
    <pre v-else class="sim-report">{{ rawJson }}</pre>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'

const props = defineProps<{
  toolName: string
  data: Record<string, any>
  output?: string
}>()

const SIM_TITLES: Record<string, string> = {
  sim_list_worlds: '沙盘世界列表',
  sim_create_world: '已创建沙盘世界',
  sim_get_state: '沙盘世界态势',
  sim_inject_hypothesis: '已注入假设',
  sim_preview_action: '行动干跑预览',
  sim_apply_action: '已在沙盘应用行动',
  sim_step_world: '已推进沙盘世界',
  sim_compare: '沙盘前后对比',
  sim_report: '沙盘推演报告',
}

const tool = computed(() => props.toolName)
const title = computed(() => SIM_TITLES[tool.value] || tool.value)
const isCreate = computed(() => tool.value === 'sim_create_world')
const isList = computed(() => tool.value === 'sim_list_worlds')
const isStep = computed(() => tool.value === 'sim_step_world')
const isState = computed(() => tool.value === 'sim_get_state')
const isInject = computed(() => tool.value === 'sim_inject_hypothesis')
const isApply = computed(() => tool.value === 'sim_apply_action')
const isPreview = computed(() => tool.value === 'sim_preview_action')
const isCompare = computed(() => tool.value === 'sim_compare')
const isReport = computed(() => tool.value === 'sim_report')

const rawJson = computed(() => {
  try { return JSON.stringify(props.data, null, 2) } catch { return props.output || '' }
})

// sim_result payloads carry worldId at top level; step/get_state nest it under world.
const worldId = computed(() => props.data?.worldId || props.data?.world?.id || '')
const worldTick = computed(() => props.data?.world?.tick ?? props.data?.tick ?? '—')
const worlds = computed(() => (Array.isArray(props.data?.worlds) ? props.data.worlds : []) as any[])
const pendingCount = computed(() => (Array.isArray(props.data?.pendingEvents) ? props.data.pendingEvents.length : 0))
const effectsCount = computed(() => (Array.isArray(props.data?.recentEffects) ? props.data.recentEffects.length : 0))
const postureLabel = computed(() => {
  const s = props.data?.posture?.status
  if (s === 'alert') return '告警'
  if (s === 'watch') return '需关注'
  if (s) return '平稳'
  return '—'
})
const topRisk = computed(() => {
  const r = props.data?.posture?.risks?.[0]
  return r ? `${r.label || r.entityKey}：${r.reasons || ''}` : ''
})
const effectList = computed(() => (Array.isArray(props.data?.effects) ? props.data.effects : []))
const observations = computed(() => (Array.isArray(props.data?.observation) ? props.data.observation : []) as string[])
const diffCount = computed(() => (Array.isArray(props.data?.diffs) ? props.data.diffs.length : 0))
const kpiDelta = computed(() => {
  const k = props.data?.kpi
  if (!Array.isArray(k) || !k.length) return ''
  return k.map((x: any) => `${x.name}: ${x.from ?? '—'} → ${x.to ?? '—'}`).join('；')
})
const reportText = computed(() => {
  const r = props.data?.report
  if (typeof r === 'string') return r
  return props.output || ''
})
const worldLink = computed(() => {
  if (!worldId.value) return ''
  return `/platform/ontology?view=sandbox&worldId=${encodeURIComponent(String(worldId.value))}`
})
</script>

<style scoped>
.sim-tool-result { border: 1px solid rgba(56, 189, 248, .25); border-radius: 8px; padding: 8px 10px; background: rgba(8, 25, 40, .5); }
.sim-head { display: flex; align-items: center; justify-content: space-between; gap: 8px; margin-bottom: 4px; }
.sim-title { font-size: 12px; font-weight: 600; color: #7dd3fc; }
.sim-link { font-size: 11px; color: #38bdf8; text-decoration: none; white-space: nowrap; }
.sim-link:hover { text-decoration: underline; }
.sim-body { display: flex; flex-direction: column; gap: 2px; }
.sim-row { display: flex; gap: 8px; font-size: 11px; line-height: 1.6; }
.sim-row .k { color: #94a3b8; min-width: 64px; flex-shrink: 0; }
.sim-row .v { color: #e2e8f0; word-break: break-all; }
.mono { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; }
.sim-note { font-size: 11px; color: #94a3b8; line-height: 1.5; }
.sim-report { font-size: 11px; color: #cbd5e1; white-space: pre-wrap; word-break: break-word; max-height: 260px; overflow: auto; margin: 0; font-family: ui-monospace, SFMono-Regular, Menlo, monospace; }
</style>
