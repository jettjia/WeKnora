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
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { ArrowRight } from 'lucide-vue-next'
import {
  archived, domainName, doStep, entities, effects,
  instFilter, posture, postureLabel, rules, actions, selectedSubTab, stepping, tick, deadlineEvent,
} from '../useSandbox'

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