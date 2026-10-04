<template>
    <!-- 图谱探索全屏抽屉(§5.4,v1.17 纯本域子图):当前域静态锚定,跨域一律不进画布 -->
    <t-drawer :visible="visible" size="100%" :close-btn="true" @update:visible="emit('update:visible', $event)" :header="t('kg.dw.graphInfo') + ' · ' + (domainName || '')" :footer="false">
        <div class="gx-body">
            <div class="gx-toolbar">
                <t-tag theme="primary" variant="light">{{ t('kg.dw.overview') }}: {{ domainName }}</t-tag>
                <!-- 对象筛选 chips(≤15 个对象时);大域改用搜索/路径选择 -->
                <template v-if="objects.length <= 15">
                    <t-check-tag v-for="o in objects" :key="o.id" :checked="filterIds.has(o.id)" size="small"
                        @change="toggleFilter(o.id)">{{ o.name }}</t-check-tag>
                </template>
                <t-tag v-else size="small" variant="light">{{ objects.length }} 个对象,请用搜索或路径选择定位</t-tag>
                <t-tag v-if="truncated > 0" size="small" theme="warning" variant="light">
                    画布仅渲染前 80 个(其余 {{ truncated }} 个请筛选)
                </t-tag>
                <t-input v-model="keyword" class="gx-search" :placeholder="t('kg.common.search')" clearable />
                <!-- 两点路径追踪(限本域) -->
                <t-select v-model="pathFrom" class="gx-pathsel" size="small" clearable :placeholder="t('kg.gx.from')">
                    <t-option v-for="n in nodes" :key="n.id" :value="n.id" :label="n.name" />
                </t-select>
                <span class="gx-arrow">→</span>
                <t-select v-model="pathTo" class="gx-pathsel" size="small" clearable :placeholder="t('kg.gx.to')">
                    <t-option v-for="n in nodes" :key="n.id" :value="n.id" :label="n.name" />
                </t-select>
                <t-button size="small" variant="outline" :disabled="!pathFrom || !pathTo || pathFrom === pathTo" @click="tracePath">
                    {{ t('kg.gx.trace') }}
                </t-button>
                <t-tag v-if="pathResult" size="small" :theme="pathResult.length ? 'success' : 'warning'" variant="light">
                    {{ pathResult.length ? pathResult.map((n) => n.name).join(' → ') : t('kg.gx.unreachable') }}
                </t-tag>
            </div>

            <svg class="gx-canvas" viewBox="0 0 800 480">
                <!-- 空域引导态(设计行为:新建/复制域尚未发布抽取时) -->
                <g v-if="!nodes.length">
                    <text x="400" y="210" text-anchor="middle" class="gx-empty-title">{{ t('kg.gx.emptyTitle') }}</text>
                    <text x="400" y="238" text-anchor="middle" class="gx-empty-sub">{{ t('kg.gx.emptySub') }}</text>
                    <text x="400" y="264" text-anchor="middle" class="gx-empty-sub">{{ t('kg.engine.note') }}</text>
                </g>
                <g v-for="e in edges" :key="e.id" :class="{ 'gx-edge--trace': traceIds.has(e.id) }">
                    <line :x1="e.x1" :y1="e.y1" :x2="e.x2" :y2="e.y2" class="gx-edge" />
                    <text v-if="traceIds.has(e.id)" :x="(e.x1 + e.x2) / 2" :y="(e.y1 + e.y2) / 2 - 4" text-anchor="middle" class="gx-edge__label">{{ e.name }}</text>
                </g>
                <g v-for="n in nodes" :key="n.id" :transform="`translate(${n.x},${n.y})`" class="gx-node"
                    :class="{ 'is-draft': n.status === 'draft', 'is-trace': traceNodeIds.has(n.id) }"
                    @click="selectNode(n)">
                    <circle r="22" class="gx-node__circle" />
                    <text y="4" text-anchor="middle" class="gx-node__label">{{ shortName(n.name) }}</text>
                    <text y="38" text-anchor="middle" class="gx-node__name">{{ n.name }}</text>
                    <text y="52" text-anchor="middle" class="gx-node__meta">{{ n.attrCount }}·{{ n.bindCount }}</text>
                </g>
            </svg>

            <!-- 实体详情两段式:知识属性 + 实时业务数据(下推 SQL) -->
            <div v-if="selected" class="gx-detail">
                <div class="gx-detail__head">
                    <b>{{ selected.name }}</b>
                    <t-tag size="small" variant="light" :theme="selected.status === 'published' ? 'success' : 'default'">
                        {{ selected.status === 'published' ? t('kg.common.published') : t('kg.common.draft') }}
                    </t-tag>
                    <span class="gx-detail__meta">{{ t('kg.gx.attrs') }} {{ selected.attrCount }} · {{ t('kg.gx.bound') }} {{ selected.bindCount }}</span>
                    <t-button variant="text" size="small" @click="selected = null">×</t-button>
                </div>
                <div class="gx-detail__cols">
                    <div class="gx-detail__col">
                        <p class="gx-detail__sub">{{ t('kg.gx.knowledge') }}</p>
                        <ul class="gx-attrs">
                            <li v-for="a in detailAttrs" :key="a.id">
                                <b>{{ a.name }}</b>
                                <t-tag size="small" variant="outline">{{ a.type }}</t-tag>
                                <t-tag v-if="a.required" size="small" theme="danger" variant="light">{{ t('kg.object.required') }}</t-tag>
                                <code v-if="a.bind" class="gx-bind">{{ a.bind }}</code>
                                <t-tag v-if="a.mask" size="small" theme="warning" variant="light">{{ a.mask === 'hash' ? t('kg.object.maskHash') : t('kg.object.maskMask') }}</t-tag>
                            </li>
                        </ul>
                        <p v-if="!detailAttrs.length" class="gv-empty">{{ t('kg.common.empty') }}</p>
                    </div>
                    <div class="gx-detail__col">
                        <div class="gx-detail__subrow">
                            <p class="gx-detail__sub">{{ t('kg.gov.liveSample') }}</p>
                            <t-button size="small" variant="outline" :loading="sampleLoading" @click="loadSample">{{ t('kg.gx.preview') }}</t-button>
                        </div>
                        <p v-if="sampleError" class="gx-sample-note">{{ sampleError }}</p>
                        <template v-else-if="sample">
                            <p class="gx-sample-note">{{ sample.source }}</p>
                            <pre class="gx-sql">{{ sample.sql }}</pre>
                            <t-table row-key="_row" size="small" max-height="180" :data="sampleRows" :columns="sampleCols" />
                        </template>
                        <p v-else class="gx-sample-note">{{ t('kg.gx.previewHint') }}</p>
                    </div>
                </div>
            </div>
        </div>
    </t-drawer>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import * as api from '../api'
import type { DomainGraph, GraphNode } from '../api'

const props = defineProps<{ visible: boolean; domainId: string }>()
const emit = defineEmits<{ (e: 'update:visible', v: boolean): void }>()
const { t } = useI18n()

interface Positioned {
    id: string
    name: string
    status: string
    attrCount: number
    bindCount: number
    x: number
    y: number
}
interface GEdge {
    id: string
    name: string
    fromId: string
    toId: string
    x1: number
    y1: number
    x2: number
    y2: number
}

const domainName = ref('')
const keyword = ref('')
const selected = ref<GraphNode | null>(null)
const graph = ref<DomainGraph | null>(null)
const filterIds = ref<Set<string>>(new Set())
const detailAttrs = ref<api.Attribute[]>([])
const sample = ref<{ source: string; sql: string; columns: string[]; rows: Record<string, unknown>[]; limited: boolean } | null>(null)
const sampleLoading = ref(false)
const sampleError = ref('')
const pathFrom = ref('')
const pathTo = ref('')
const pathResult = ref<GraphNode[] | null>(null)
const truncated = ref(0)

function toggleFilter(id: string) {
    const next = new Set(filterIds.value)
    if (next.has(id)) next.delete(id)
    else next.add(id)
    filterIds.value = next
}

function shortName(name: string) {
    return name.slice(0, 4)
}

// 纯本域子图:节点=本域对象,边=本域关系;力导向布局(数据来自 /graph 端点)
const nodes = computed<Positioned[]>(() => {
    const ns = graph.value?.nodes || []
    const filtered = ns.filter((n) => {
        if (filterIds.value.size && !filterIds.value.has(n.id)) return false
        return !keyword.value || n.name.toLowerCase().includes(keyword.value.toLowerCase())
    })
    // 大域保护:画布最多渲染 80 个节点(已发布优先),超出提示用筛选/搜索缩小
    const MAX_NODES = 80
    const ranked = filtered.length > MAX_NODES
        ? [...filtered].sort((a, b) => (a.status === 'published' ? 0 : 1) - (b.status === 'published' ? 0 : 1)).slice(0, MAX_NODES)
        : filtered
    truncated.value = filtered.length - ranked.length
    // 力导向布局(确定性):斥力 + 边引力 + 向心力,大域比环形更可读
    const W = 800, H = 480
    const idx = new Map(ranked.map((n, i) => [n.id, i]))
    const pos = ranked.map((n, i) => {
        const angle = (2 * Math.PI * i) / Math.max(ranked.length, 1)
        return { x: W / 2 + 200 * Math.cos(angle), y: H / 2 + 140 * Math.sin(angle) }
    })
    const pairs: [number, number][] = []
    const ids = new Set(ranked.map((n) => n.id))
    for (const e of graph.value?.edges || []) {
        if (!ids.has(e.fromId) || !ids.has(e.toId)) continue
        const a = idx.get(e.fromId), b = idx.get(e.toId)
        if (a !== undefined && b !== undefined && a !== b) pairs.push([a, b])
    }
    const k = Math.sqrt((W * H) / Math.max(ranked.length, 1))
    for (let iter = 0; iter < 220; iter++) {
        const cool = 1 - iter / 240
        const fx = new Array(ranked.length).fill(0)
        const fy = new Array(ranked.length).fill(0)
        for (let i = 0; i < ranked.length; i++) {
            for (let j = i + 1; j < ranked.length; j++) {
                let dx = pos[i].x - pos[j].x, dy = pos[i].y - pos[j].y
                let d2 = dx * dx + dy * dy
                if (d2 < 1) { dx = (i % 7) - 3 || 1; dy = (j % 5) - 2 || 1; d2 = dx * dx + dy * dy }
                const d = Math.sqrt(d2)
                const f = (k * k) / d2
                fx[i] += (dx / d) * f; fy[i] += (dy / d) * f
                fx[j] -= (dx / d) * f; fy[j] -= (dy / d) * f
            }
        }
        for (const [a, b] of pairs) {
            const dx = pos[b].x - pos[a].x, dy = pos[b].y - pos[a].y
            const d = Math.sqrt(dx * dx + dy * dy) || 1
            const f = ((d * d) / k) * 0.02
            fx[a] += (dx / d) * f; fy[a] += (dy / d) * f
            fx[b] -= (dx / d) * f; fy[b] -= (dy / d) * f
        }
        for (let i = 0; i < ranked.length; i++) {
            fx[i] += (W / 2 - pos[i].x) * 0.012
            fy[i] += (H / 2 - pos[i].y) * 0.012
            const mag = Math.sqrt(fx[i] * fx[i] + fy[i] * fy[i])
            const disp = Math.min(mag, 26 * cool)
            if (mag > 0) {
                pos[i].x += (fx[i] / mag) * disp
                pos[i].y += (fy[i] / mag) * disp
            }
            pos[i].x = Math.min(W - 40, Math.max(40, pos[i].x))
            pos[i].y = Math.min(H - 40, Math.max(40, pos[i].y))
        }
    }
    return ranked.map((n, i) => ({ ...n, x: pos[i].x, y: pos[i].y }))
})
const edges = computed<GEdge[]>(() => {
    const pos = new Map(nodes.value.map((n) => [n.id, n]))
    return (graph.value?.edges || [])
        .filter((r) => pos.has(r.fromId) && pos.has(r.toId))
        .map((r) => ({
            id: r.id, name: r.name, fromId: r.fromId, toId: r.toId,
            x1: pos.get(r.fromId)!.x, y1: pos.get(r.fromId)!.y,
            x2: pos.get(r.toId)!.x, y2: pos.get(r.toId)!.y,
        }))
})
const objects = computed(() => graph.value?.nodes || [])

// 路径追踪高亮(BFS 在后端 /graph/path 完成,前端只标记命中的边)
const traceNodeIds = computed(() => new Set((pathResult.value || []).map((n) => n.id)))
const traceIds = computed(() => {
    const seq = pathResult.value || []
    const set = new Set<string>()
    for (let i = 0; i + 1 < seq.length; i++) {
        const e = edges.value.find((x) =>
            (x.fromId === seq[i].id && x.toId === seq[i + 1].id) ||
            (x.fromId === seq[i + 1].id && x.toId === seq[i].id))
        if (e) set.add(e.id)
    }
    return set
})

const sampleCols = computed(() =>
    (sample.value?.columns || []).map((c) => ({ colKey: c, title: c })),
)
const sampleRows = computed(() =>
    (sample.value?.rows || []).map((r, i) => ({ ...r, _row: i })),
)

async function selectNode(n: GraphNode) {
    selected.value = n
    sample.value = null
    sampleError.value = ''
    pathResult.value = null
    detailAttrs.value = []
    const detail = await api.getObject(n.id)
    detailAttrs.value = detail.attributes || []
}

async function loadSample() {
    if (!selected.value) return
    sampleLoading.value = true
    sampleError.value = ''
    try {
        sample.value = await api.objectLiveSample(selected.value.id, 10)
    } catch (e: any) {
        sampleError.value = e?.message || String(e)
        sample.value = null
    } finally {
        sampleLoading.value = false
    }
}

async function tracePath() {
    pathResult.value = null
    const res = await api.traceDomainPath(props.domainId, pathFrom.value, pathTo.value)
    pathResult.value = res.path || []
}

watch(() => [props.visible, props.domainId], async ([v]) => {
    if (!v) return
    selected.value = null
    filterIds.value = new Set()
    keyword.value = ''
    pathFrom.value = ''
    pathTo.value = ''
    pathResult.value = null
    sample.value = null
    truncated.value = 0
    const domains = (await api.listDomains()) || []
    domainName.value = domains.find((d) => d.id === props.domainId)?.name || ''
    graph.value = await api.domainGraph(props.domainId)
})
</script>

<style lang="less" scoped>
.gx-body {
    height: 100%;
    display: flex;
    flex-direction: column;
    gap: 10px;
}

.gx-toolbar {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
}

.gx-search {
    width: 200px;
}

.gx-pathsel {
    width: 130px;
}

.gx-arrow {
    color: var(--td-text-color-secondary);
}

.gx-canvas {
    flex: 1;
    min-height: 300px;
    border: 1px solid var(--td-component-stroke);
    border-radius: 10px;
    background:
        radial-gradient(circle, var(--td-component-stroke) 1px, transparent 1px) 0 0 / 24px 24px;
}

.gx-node {
    cursor: pointer;

    &__circle {
        fill: color-mix(in srgb, var(--app-accent-purple) 16%, transparent);
        stroke: var(--app-accent-purple);
        stroke-width: 1.4;
    }

    &.is-draft .gx-node__circle {
        stroke-dasharray: 4 3;
        opacity: 0.75;
    }

    &.is-trace .gx-node__circle {
        fill: color-mix(in srgb, var(--td-success-color) 22%, transparent);
        stroke: var(--td-success-color);
    }

    &__label {
        font-size: 11px;
        fill: var(--app-accent-purple);
    }

    &__name {
        font-size: 11px;
        fill: var(--td-text-color-secondary);
    }

    &__meta {
        font-size: 9px;
        fill: var(--td-text-color-disabled);
    }

    &:hover .gx-node__circle {
        fill: color-mix(in srgb, var(--td-brand-color) 20%, transparent);
        stroke: var(--td-brand-color);
    }
}

.gx-edge {
    stroke: var(--td-component-stroke);
    stroke-width: 1.4;

    &--trace .gx-edge {
        stroke: var(--td-success-color);
        stroke-width: 2;
    }

    &__label {
        font-size: 10px;
        fill: var(--td-success-color);
    }
}

.gx-empty-title {
    fill: var(--td-text-color-secondary);
    font-size: 15px;
}

.gx-empty-sub {
    fill: var(--td-text-color-disabled);
    font-size: 12px;
}

.gx-detail {
    border-top: 1px solid var(--td-component-stroke);
    padding-top: 10px;

    &__head {
        display: flex;
        align-items: center;
        gap: 8px;
    }

    &__meta {
        color: var(--td-text-color-secondary);
        font-size: 12px;
        flex: 1;
    }

    &__cols {
        display: grid;
        grid-template-columns: 1fr 1fr;
        gap: 16px;
        margin-top: 8px;
    }

    &__sub {
        font-size: 13px;
        font-weight: 600;
        margin: 0 0 6px;
    }

    &__subrow {
        display: flex;
        align-items: center;
        justify-content: space-between;
    }
}

.gx-attrs {
    list-style: none;
    margin: 0;
    padding: 0;
    display: flex;
    flex-direction: column;
    gap: 6px;
    font-size: 12px;
    max-height: 220px;
    overflow: auto;
}

.gx-bind {
    font-size: 11px;
    color: var(--td-text-color-secondary);
    background: var(--td-bg-color-secondarycontainer);
    border-radius: 4px;
    padding: 1px 5px;
}

.gx-sample-note {
    font-size: 12px;
    color: var(--td-text-color-secondary);
    margin: 4px 0;
}

.gx-sql {
    font-size: 11px;
    background: var(--td-bg-color-secondarycontainer);
    border-radius: 6px;
    padding: 6px 8px;
    white-space: pre-wrap;
    margin: 6px 0;
}
</style>
