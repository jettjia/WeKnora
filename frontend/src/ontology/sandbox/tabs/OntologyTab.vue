<template>
  <div class="flex-1 bg-[var(--sbx-canvas)] p-6 overflow-y-auto space-y-4">
    <div class="flex items-center justify-between border-b border-slate-800 pb-3">
      <div>
        <h3 class="text-sm font-bold text-slate-100 flex items-center gap-2">
          <span class="text-cyan-400">🔷</span>
          <span>本体类继承体系与关系模型 (Ontology Class Schema)</span>
        </h3>
        <p class="text-xs text-slate-400 mt-0.5">
          展示工业实体概念模型、行动 (Action)、事件 (SimEvent) 与状态演化契约 · {{ domainName }}
        </p>
      </div>
    </div>

    <div class="grid grid-cols-3 gap-4 items-start">
      <!-- 核心实体类 -->
      <div class="bg-slate-950/80 border border-slate-800 rounded-xl p-4 space-y-2.5">
        <div class="font-bold text-cyan-400 text-xs border-b border-slate-800 pb-1.5 flex items-center gap-1.5">
          <Database class="w-3.5 h-3.5" />
          <span>核心实体类 (World Entities)</span>
        </div>
        <div v-if="objLoading" class="text-[11px] text-slate-500 py-3">加载本体结构…</div>
        <div v-else class="space-y-2 text-xs">
          <div v-for="o in objectDetails" :key="o.id" class="p-2.5 rounded bg-slate-900 border border-slate-800 space-y-1">
            <div class="flex items-center justify-between">
              <span class="font-bold text-slate-100">{{ o.name }}</span>
              <span class="text-[9px] font-mono text-slate-500">{{ o.status === 'published' ? '已发布' : '草稿' }}</span>
            </div>
            <p class="text-[10px] text-slate-400 font-mono line-clamp-2">
              属性: {{ (o.attributes || []).map((a) => a.name).slice(0, 6).join(', ') || '—' }}
            </p>
          </div>
          <div v-if="!objectDetails.length" class="text-[11px] text-slate-500 p-2">该域暂无已发布对象</div>
        </div>
      </div>

      <!-- 行动与事件类 -->
      <div class="bg-slate-950/80 border border-slate-800 rounded-xl p-4 space-y-2.5">
        <div class="font-bold text-purple-400 text-xs border-b border-slate-800 pb-1.5 flex items-center gap-1.5">
          <Zap class="w-3.5 h-3.5" />
          <span>因果行动与事件类 (Action & Event)</span>
        </div>
        <div class="space-y-2 text-xs">
          <div v-for="a in actions" :key="a.id" class="p-2.5 rounded bg-slate-900 border border-slate-800 space-y-1">
            <div class="flex items-center justify-between">
              <span class="font-bold text-purple-300">行动 · {{ a.name }}</span>
              <span class="text-[9px] px-1 py-0.5 rounded" :class="a.risk === 'high' ? 'text-rose-300 bg-rose-950/60' : 'text-slate-400 bg-slate-800'">
                风险 {{ a.risk || '-' }}
              </span>
            </div>
            <p class="text-[10px] text-slate-400 font-mono">生成关系: PRODUCES ➔ SimEvent</p>
          </div>
          <div v-if="!actions.length" class="p-2.5 rounded bg-slate-900 border border-slate-800 space-y-1">
            <span class="font-bold text-purple-300">SimEvent (模拟事件 ●)</span>
            <p class="text-[10px] text-slate-400 font-mono">修改关系: MODIFIES ➔ WorldEntity</p>
          </div>
        </div>
      </div>

      <!-- 因果边语义 -->
      <div class="bg-slate-950/80 border border-slate-800 rounded-xl p-4 space-y-2.5">
        <div class="font-bold text-emerald-400 text-xs border-b border-slate-800 pb-1.5 flex items-center gap-1.5">
          <Sliders class="w-3.5 h-3.5" />
          <span>因果边语义定义 (Edge Relations)</span>
        </div>
        <div class="space-y-2 text-xs">
          <div v-for="r in relations" :key="r.id" class="p-2.5 rounded bg-slate-900 border border-slate-800 space-y-1">
            <span class="font-bold text-cyan-300 font-mono">{{ r.name }}</span>
            <p class="text-[10px] text-slate-400">{{ r.description || `${r.cardinality || ''} 关系` }}</p>
          </div>
          <div class="p-2.5 rounded bg-slate-900/60 border border-slate-800/60 space-y-1">
            <span class="font-bold text-amber-300 font-mono">MODIFIES / CAUSES</span>
            <p class="text-[10px] text-slate-400">引擎原始效果边:行动修改实体属性(L1) · 规则沿关系传导(L2)</p>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { Database, Sliders, Zap } from 'lucide-vue-next'
import { getObject, listObjects, listRelations, type ObjectDetail, type Relation } from '../../api'
import { actions, curWorld, domainName } from '../useSandbox'

const objectDetails = ref<ObjectDetail[]>([])
const relations = ref<Relation[]>([])
const objLoading = ref(false)

async function loadSchema() {
  const domId = curWorld.value?.domainId
  if (!domId) return
  objLoading.value = true
  try {
    const [objs, rels] = await Promise.all([
      listObjects(domId).catch(() => []),
      listRelations(domId).catch(() => []),
    ])
    relations.value = (rels || []).filter((r) => r.status !== 'draft').slice(0, 4)
    const published = (objs || []).filter((o) => o.status === 'published').slice(0, 4)
    objectDetails.value = (await Promise.all(published.map((o) => getObject(o.id).catch(() => null)))) as ObjectDetail[]
    objectDetails.value = objectDetails.value.filter(Boolean)
  } finally {
    objLoading.value = false
  }
}
watch(() => curWorld.value?.domainId, loadSchema, { immediate: true })
const publishedCount = computed(() => objectDetails.value.length)
void publishedCount
</script>