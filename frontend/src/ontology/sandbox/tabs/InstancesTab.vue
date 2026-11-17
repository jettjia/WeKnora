<template>
  <div class="flex-1 bg-[var(--sbx-canvas)] p-6 overflow-y-auto space-y-4">
    <div class="flex items-center justify-between border-b border-slate-800 pb-3">
      <div>
        <h3 class="text-sm font-bold text-slate-100 flex items-center gap-2">
          <span>🔍 实例探索 · 实体遥测状态库</span>
          <span class="px-2 py-0.5 rounded text-[10px] bg-slate-800 text-slate-300 border border-slate-700">{{ filtered.length }} 实体</span>
        </h3>
        <p class="text-xs text-slate-400 mt-0.5">检索当前时间线中的所有世界实体实例及其最新遥测工况</p>
      </div>
      <div class="flex items-center gap-2">
        <div class="relative">
          <Search class="w-3.5 h-3.5 text-slate-500 absolute left-2.5 top-2" />
          <input v-model="kw" type="text" placeholder="搜索实体 / 标识..."
            class="bg-[var(--sbx-input)] border border-slate-800 rounded-md pl-8 pr-3 py-1 text-xs text-slate-200 placeholder-slate-500 w-48 focus:outline-none focus:border-cyan-500/60 transition" />
        </div>
        <select v-model="objFilter" class="bg-[var(--sbx-input)] border border-slate-800 rounded-md px-2 py-1 text-xs text-slate-300 focus:outline-none cursor-pointer">
          <option value="">全部类型</option>
          <option v-for="o in objectNames" :key="o" :value="o">{{ o }}</option>
        </select>
      </div>
    </div>

    <div class="bg-slate-950/80 border border-slate-800 rounded-xl overflow-hidden">
      <table class="w-full text-left text-xs">
        <thead class="bg-slate-900/90 text-slate-400 font-mono border-b border-slate-800">
          <tr>
            <th class="p-2.5 whitespace-nowrap">实体标识</th>
            <th class="p-2.5 whitespace-nowrap">实体名称</th>
            <th class="p-2.5 whitespace-nowrap">类型归属</th>
            <th class="p-2.5 whitespace-nowrap">当前状态</th>
            <th class="p-2.5 whitespace-nowrap">告警</th>
            <th class="p-2.5 text-right whitespace-nowrap">操作</th>
          </tr>
        </thead>
        <tbody class="divide-y divide-slate-800/80">
          <template v-for="row in pageRows" :key="row.id">
            <tr class="hover:bg-slate-900/50 transition cursor-pointer" @click="toggle(row.id)">
              <td class="p-2.5 font-mono text-cyan-400 font-bold whitespace-nowrap">{{ row.entityKey }}</td>
              <td class="p-2.5 font-medium text-slate-200 whitespace-nowrap max-w-[150px] truncate">{{ row.label }}</td>
              <td class="p-2.5 font-mono text-purple-300 whitespace-nowrap">{{ row.objectName }}</td>
              <td class="p-2.5 font-medium whitespace-nowrap max-w-[170px] truncate" :class="statusColor(row)">{{ statusText(row) }}</td>
              <td class="p-2.5 whitespace-nowrap">
                <span v-if="(row.violations || []).length" class="px-1.5 py-0.5 rounded bg-rose-950/70 border border-rose-500/40 text-rose-300 font-mono text-[10px]">
                  {{ row.violations.length }}
                </span>
                <span v-else class="text-slate-500">—</span>
              </td>
              <td class="p-2.5 text-right whitespace-nowrap">
                <button class="px-2 py-1 rounded bg-slate-800 hover:bg-slate-700 border border-slate-700 text-slate-300 text-[11px] transition whitespace-nowrap mr-1.5"
                  title="直接改克隆实体属性,模拟'如果这个值变了会怎样'(掩码列由服务端拒绝)" @click.stop="openHypothesis(row)">
                  注入假设
                </button>
                <button class="px-2.5 py-1 rounded bg-[var(--td-brand-color-light)] hover:bg-[var(--td-brand-color-light)] border border-[var(--td-brand-color)] text-[var(--td-brand-color)] text-[11px] transition shadow-sm whitespace-nowrap"
                  @click.stop="locate(row.entityKey, row.objectName)">
                  因果链定位
                </button>
              </td>
            </tr>
            <tr v-if="expanded === row.id" class="bg-slate-900/40">
              <td colspan="6" class="p-3">
                <div class="grid grid-cols-2 gap-4">
                  <div>
                    <div class="text-[10px] text-slate-500 font-mono mb-1.5">ATTRS(掩码态)</div>
                    <div class="grid grid-cols-2 gap-x-6 gap-y-1">
                      <div v-for="(v, k) in attrsPreview(row.attrs)" :key="k" class="flex justify-between text-[11px] border-b border-slate-800/60 py-0.5">
                        <span class="text-slate-500 font-mono truncate mr-2">{{ k }}</span>
                        <span class="text-slate-200 font-mono truncate">{{ v }}</span>
                      </div>
                    </div>
                  </div>
                  <div>
                    <div class="text-[10px] text-slate-500 font-mono mb-1.5">RULE VIOLATIONS</div>
                    <div v-if="(row.violations || []).length" class="space-y-1">
                      <div v-for="(v, i) in row.violations" :key="i" class="text-[11px] text-rose-300/90">
                        ⚠ {{ v.rule }} · {{ v.attr }} {{ v.op }} {{ v.thresh }} (当前 {{ v.value }}, T{{ v.tick }})
                      </div>
                    </div>
                    <div v-else class="text-[11px] text-slate-500">无规则违反 · 实体状态正常</div>
                  </div>
                </div>
              </td>
            </tr>
          </template>
          <tr v-if="!pageRows.length">
            <td colspan="6" class="p-8 text-center text-slate-500 text-xs">无匹配实体 —— 换关键词或构建世界后再试</td>
          </tr>
        </tbody>
      </table>
    </div>

    <div class="flex items-center justify-between text-[11px] text-slate-500">
      <span>共 {{ filtered.length }} 条 · 第 {{ page + 1 }}/{{ totalPages }} 页</span>
      <div class="flex items-center gap-2">
        <button class="px-2 py-1 rounded bg-slate-900 border border-slate-800 hover:bg-slate-800 disabled:opacity-40" :disabled="page === 0" @click="page--">上一页</button>
        <button class="px-2 py-1 rounded bg-slate-900 border border-slate-800 hover:bg-slate-800 disabled:opacity-40" :disabled="page >= totalPages - 1" @click="page++">下一页</button>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { Search } from 'lucide-vue-next'
import { MessagePlugin } from 'tdesign-vue-next'
import { curStage, entities, instFilter, openHypothesis, propStages, selectedSubTab } from '../useSandbox'
import type { SandboxEntity as Entity } from '../../api'

const kw = ref('')
const objFilter = ref('')
const page = ref(0)
const PAGE_SIZE = 12
const expanded = ref('')

watch(instFilter, (v) => {
  if (v) { kw.value = v; page.value = 0; expanded.value = '' }
}, { immediate: true })

const objectNames = computed(() => [...new Set(entities.value.map((e) => e.objectName))])
const filtered = computed(() => {
  const q = kw.value.trim().toLowerCase()
  return entities.value.filter((e) => {
    if (objFilter.value && e.objectName !== objFilter.value) return false
    if (!q) return true
    return `${e.label} ${e.entityKey} ${e.objectName}`.toLowerCase().includes(q)
  })
})
const totalPages = computed(() => Math.max(1, Math.ceil(filtered.value.length / PAGE_SIZE)))
const pageRows = computed(() => filtered.value.slice(page.value * PAGE_SIZE, (page.value + 1) * PAGE_SIZE))
watch(kw, () => { page.value = 0 })

function attrsPreview(attrs: Record<string, any>): Record<string, string> {
  const out: Record<string, string> = {}
  for (const [k, v] of Object.entries(attrs || {}).slice(0, 8)) out[k] = String(v)
  return out
}
function statusText(row: Entity) {
  if ((row.violations || []).length) return `⚠ ${row.violations[0].rule}`
  const nums = Object.entries(row.attrs || {}).filter(([, v]) => typeof v === 'number').slice(0, 2)
  if (nums.length) return nums.map(([k, v]) => `${k} ${v}`).join(' · ')
  return '正常'
}
function statusColor(row: Entity) {
  if ((row.violations || []).length) return 'text-rose-400'
  const t = String(row.attrs?.status || row.attrs?.状态 || '')
  if (/告警|故障|离线/.test(t)) return 'text-amber-400'
  return 'text-emerald-400'
}
function toggle(id: string) { expanded.value = expanded.value === id ? '' : id }
function locate(entityKey: string, objectName: string) {
  const idx = [...propStages.value].reverse().find((s) => s.entityKey === entityKey || (!s.entityKey && s.objectName === objectName))
  if (!idx) { MessagePlugin.info('该实体暂无传播效果 —— 先推进世界或施加行动'); return }
  curStage.value = idx.i
  selectedSubTab.value = 'propagation'
}
</script>