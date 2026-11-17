<template>
  <div class="flex-1 bg-[var(--sbx-canvas)] p-6 overflow-y-auto space-y-4">
    <div class="flex items-center justify-between border-b border-slate-800 pb-3">
      <div>
        <h3 class="text-sm font-bold text-slate-100 flex items-center gap-2">
          <span>🗺 世界概览 · 全局态势沙盘</span>
          <span class="px-2 py-0.5 rounded text-[10px] bg-cyan-950 text-cyan-400 border border-cyan-500/30">Tick {{ tick }}</span>
          <span v-if="archived" class="px-2 py-0.5 rounded text-[10px] bg-slate-800 text-slate-400 border border-slate-700">只读</span>
        </h3>
        <p class="text-xs text-slate-400 mt-0.5">
          {{ domainName || '本域' }} · 隔离克隆世界,样本全部变更留在沙盘,源库零写入
        </p>
      </div>
      <div class="flex items-center gap-2">
        <button class="px-3 py-1.5 rounded bg-blue-600 hover:bg-blue-500 disabled:opacity-40 text-white font-medium text-xs shadow-md transition"
          :disabled="archived || stepping" @click="doStep(1)">
          推进当前世界
        </button>
      </div>
    </div>

    <!-- KPI 卡片 -->
    <div class="grid grid-cols-4 gap-4">
      <div class="bg-slate-900/80 border border-slate-800 rounded-xl p-3.5 space-y-1">
        <span class="text-slate-400 text-xs">实体总数</span>
        <div class="text-2xl font-bold font-mono text-cyan-400">{{ entities.length }}</div>
        <span class="text-[10px] text-slate-500">涵盖 {{ objectGroups.length }} 类对象 · 抽样克隆</span>
      </div>
      <div class="bg-slate-900/80 border border-slate-800 rounded-xl p-3.5 space-y-1">
        <span class="text-slate-400 text-xs">因果传播边</span>
        <div class="text-2xl font-bold font-mono text-purple-400">{{ effects.length }}</div>
        <span class="text-[10px] text-slate-500">MODIFIES · CAUSES (真实引擎效果)</span>
      </div>
      <div class="bg-slate-900/80 border border-slate-800 rounded-xl p-3.5 space-y-1">
        <span class="text-slate-400 text-xs">当前健康等级</span>
        <div class="text-2xl font-bold font-mono"
          :class="healthGrade === 'A' ? 'text-emerald-400' : healthGrade === 'B' ? 'text-amber-400' : healthGrade === 'C' ? 'text-rose-400' : 'text-slate-400'">
          {{ healthGrade }}
        </div>
        <span class="text-[10px]" :class="posture?.status === 'alert' ? 'text-rose-400/80' : posture?.status === 'watch' ? 'text-amber-300/80' : 'text-emerald-400/80'">
          态势{{ postureLabel }} · 可控性 {{ (posture as any)?.controllability || '-' }}
        </span>
      </div>
      <div class="bg-slate-900/80 border border-slate-800 rounded-xl p-3.5 space-y-1">
        <span class="text-slate-400 text-xs">时机感知窗口</span>
        <div class="text-2xl font-bold font-mono text-amber-400">
          {{ deadlineEvent ? `T${tick}~T${deadlineEvent.tickDue}` : '暂无窗口' }}
        </div>
        <span class="text-[10px] text-amber-300/80">
          {{ deadlineEvent ? '关键干预窗口已标记' : '排期行动并标记截止窗口' }}
        </span>
      </div>
    </div>

    <!-- 全域拓扑 -->
    <div class="bg-slate-950/80 border border-slate-800 rounded-xl p-4">
      <div class="flex items-center justify-between mb-3 text-xs">
        <span class="font-semibold text-slate-200">全域实体分布与因果依赖 (World Topology)</span>
        <span class="text-slate-400 font-mono text-[11px]">点击实体直接跳转实例探索</span>
      </div>
      <div class="grid grid-cols-4 gap-4">
        <div v-for="g in topoColumns" :key="g.title" class="bg-slate-900/60 border border-slate-800 rounded-lg p-3 space-y-2">
          <div class="flex items-center gap-2 border-b border-slate-800 pb-1.5 font-bold text-slate-200">
            <span>{{ g.icon }}</span>
            <span>{{ g.title }}</span>
            <span class="ml-auto text-[10px] font-mono text-slate-500">{{ g.count }}</span>
          </div>
          <div class="space-y-1.5">
            <div v-for="item in g.items" :key="item.key" @click="g.onClick ? g.onClick(item) : jumpToInstance(item.label)"
              class="p-2 rounded bg-slate-950 border border-slate-800/80 hover:border-purple-500/60 text-slate-300 text-[11px] cursor-pointer transition flex items-center justify-between group">
              <span class="group-hover:text-cyan-300 truncate">{{ item.label }}</span>
              <ArrowRight class="w-3 h-3 text-slate-600 group-hover:text-purple-400 transition shrink-0" />
            </div>
            <div v-if="!g.items.length" class="p-2 text-[11px] text-slate-500">暂无数据</div>
          </div>
        </div>
      </div>
    </div>

    <!-- 推演对比:基线检查点 vs 当前(KPI 变化 + 态势 + 实体 diff) -->
    <div class="bg-slate-950/80 border border-slate-800 rounded-xl p-4">
      <div class="flex items-center justify-between mb-3 text-xs">
        <span class="font-semibold text-slate-200">推演对比 · 基线 vs 当前</span>
        <div class="flex items-center gap-2">
          <select v-model="diffBase" class="bg-[var(--sbx-input)] border border-slate-800 rounded px-2 py-1 text-[11px] text-slate-300 focus:outline-none cursor-pointer">
            <option value="" disabled>选择基线检查点</option>
            <option v-for="c in checkpoints" :key="c.id" :value="c.id">{{ c.name }} (T{{ c.tick }})</option>
          </select>
          <button class="px-3 py-1 rounded bg-slate-800 hover:bg-slate-700 border border-slate-700 text-slate-200 text-[11px] transition disabled:opacity-40"
            :disabled="!diffBase || diffLoading" @click="doDiffSummary">对比</button>
        </div>
      </div>
      <div v-if="!diffData" class="text-[11px] text-slate-500 py-2">
        先「保存检查点」做基线,推演后再回来对比:看假设/行动到底把世界改成了什么样。
      </div>
      <div v-else class="space-y-3">
        <div class="flex items-center gap-6 text-[11px] text-slate-500">
          <span>基线: {{ diffData.a?.name }} (T{{ diffData.a?.tick }})</span>
          <span>当前: {{ diffData.b?.name }} (T{{ diffData.b?.tick }})</span>
          <span>态势: {{ postureShort(diffData.a?.posture) }} → {{ postureShort(diffData.b?.posture) }}</span>
        </div>
        <div v-if="(diffData.kpi || []).length" class="grid grid-cols-2 gap-2">
          <div v-for="k in diffData.kpi" :key="k.name" class="bg-slate-900/60 border border-slate-800 rounded-lg p-2.5">
            <div class="flex items-center justify-between">
              <span class="text-[11px] text-slate-300">{{ k.name }}</span>
              <span class="font-mono text-[11px]" :class="(k.delta ?? 0) > 0 ? 'text-emerald-400' : (k.delta ?? 0) < 0 ? 'text-rose-400' : 'text-slate-500'">
                {{ k.delta === undefined || k.delta === null ? '—' : (k.delta > 0 ? '+' : '') + k.delta }}
              </span>
            </div>
            <div class="text-[10px] text-slate-500 font-mono mt-0.5">{{ k.from ?? '—' }} → {{ k.to ?? '—' }}<span v-if="(k.target ?? 0) > 0"> · 目标 {{ k.target }}</span></div>
          </div>
        </div>
        <div v-if="(diffData.diffs || []).length">
          <div class="text-[10px] text-slate-500 font-mono mb-1">实体变更({{ diffData.diffs.length }})</div>
          <div class="space-y-1 max-h-40 overflow-y-auto">
            <div v-for="(d, i) in diffData.diffs.slice(0, 8)" :key="i" class="text-[11px] text-slate-300 font-mono flex items-center gap-2">
              <span class="text-slate-500 truncate w-40">{{ d.entity }}</span>
              <span class="text-slate-400">{{ d.attr || d.kind }}</span>
              <span class="text-rose-300">{{ d.from ?? '' }}</span>
              <span class="text-slate-600">→</span>
              <span class="text-emerald-300">{{ d.to ?? '' }}</span>
            </div>
          </div>
        </div>
        <div v-else class="text-[11px] text-slate-500">实体状态与基线一致</div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { ArrowRight } from 'lucide-vue-next'
import {
  archived, checkpoints, diffBase, diffData, diffLoading, doDiffSummary, doStep, domainName, entities, effects,
  instFilter, posture, postureLabel, rules, actions, selectedSubTab, stepping, tick, deadlineEvent,
} from '../useSandbox'

function postureShort(p: any): string {
  if (!p) return '—'
  return p.status === 'alert' ? '告警' : p.status === 'watch' ? '需关注' : '平稳'
}

const healthGrade = computed(() => ((posture.value as any)?.health || '-') as string)
interface TopoItem { key: string; label: string }
const objectGroups = computed(() => {
  const map = new Map<string, Array<{ key: string; label: string }>>()
  for (const e of entities.value) {
    const g = map.get(e.objectName) || []
    g.push({ key: e.id, label: e.label || e.entityKey })
    map.set(e.objectName, g)
  }
  return [...map.entries()].map(([name, items]) => ({ name, items }))
})
const icons = ['🏭', '📦', '🛢️', '📡', '⚙️', '🗂️']
const topoColumns = computed(() => {
  const cols: Array<{ title: string; icon: string; count: number | string; items: TopoItem[]; onClick?: (i: TopoItem) => void }> = []
  objectGroups.value.slice(0, 3).forEach((g, i) => {
    cols.push({
      title: g.name, icon: icons[i % icons.length], count: g.items.length,
      items: g.items.slice(0, 5).map((it) => ({ key: it.key, label: it.label })),
    })
  })
  cols.push({
    title: '规则与行动', icon: '⚡',
    count: `${rules.value.filter((r) => r.enabled).length}/${rules.value.length}`,
    items: [
      ...rules.value.slice(0, 3).map((r) => ({ key: `r-${r.id}`, label: `规则 · ${r.name}` })),
      ...actions.value.slice(0, Math.max(0, 4 - rules.value.length)).map((a) => ({ key: `a-${a.id}`, label: `行动 · ${a.name}` })),
    ],
  })
  return cols
})
function jumpToInstance(label: string) {
  instFilter.value = label
  selectedSubTab.value = 'instances'
}
</script>