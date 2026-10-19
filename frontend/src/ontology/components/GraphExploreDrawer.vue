<template>
    <!-- 图谱探索全屏抽屉(§5.4,v1.17 纯本域子图):当前域静态锚定,跨域一律不进画布 -->
    <t-drawer :visible="visible" size="100%" :close-btn="true" @update:visible="emit('update:visible', $event)" :header="t('kg.dw.graphInfo') + ' · ' + (domainName || '')" :footer="false">
        <div class="gx-body">
            <div class="gx-toolbar">
                <t-tag theme="primary" variant="light">{{ mode === 'sparql' ? t('kg.gx.sparqlScope') : t('kg.dw.overview') + ': ' + domainName }}</t-tag>
                <t-radio-group v-model="mode" variant="default-filled" size="small">
                    <t-radio-button value="model">{{ t('kg.inst.modeModel') }}</t-radio-button>
                    <t-radio-button value="inst">{{ t('kg.inst.modeInst') }}</t-radio-button>
                    <t-radio-button value="sparql">{{ t('kg.gx.sparqlTab') }}</t-radio-button>
                </t-radio-group>
                <template v-if="mode === 'sparql'">
                    <t-select v-model="sqTemplate" class="gx-pathsel" size="small" clearable :placeholder="t('kg.gx.sparqlTemplate')" @change="applyTemplate">
                        <t-option v-for="tp in sqTemplates" :key="tp.id" :value="tp.id" :label="tp.label" />
                    </t-select>
                    <t-button size="small" theme="primary" :loading="sqLoading" @click="runSparql">{{ t('kg.gx.sparqlRun') }}</t-button>
                    <t-tag size="small" variant="light">{{ t('kg.gx.sparqlHint') }}</t-tag>
                </template>
                <template v-if="mode === 'inst'">
                    <t-select v-model="instObjectId" class="gx-pathsel" clearable :placeholder="t('kg.inst.instPick')">
                        <t-option v-for="o in bindableObjects" :key="o.id" :value="o.id" :label="o.name" />
                    </t-select>
                    <t-button size="small" variant="outline" :loading="instGLoading" :disabled="!instObjectId" @click="loadInstGraph">
                        {{ t('kg.inst.instLoad') }}
                    </t-button>
                    <t-tag v-if="instG && instG.skipped.length" size="small" theme="warning" variant="light" :title="instG.skipped.join('；')">
                        {{ t('kg.inst.skipped') }} {{ instG.skipped.length }}
                    </t-tag>
                </template>
                <template v-else-if="mode === 'model'">
                <!-- 对象筛选 chips(≤15 个对象时);大域改用搜索/路径选择 -->
                <t-tag v-if="objects.length > 15" size="small" variant="light">{{ t('kg.gx.manyObjects', { n: objects.length }) }}</t-tag>
                <t-tag v-if="truncated > 0" size="small" theme="warning" variant="light">
                    {{ t('kg.gx.truncated', { n: truncated }) }}
                </t-tag>
                <t-tag v-if="groupedInfo" size="small" theme="primary" variant="light">
                    {{ t('kg.gx.groupedTag', { n: groupedInfo.groups }) }}
                </t-tag>
                <t-input v-model="keyword" class="gx-search" :placeholder="t('kg.common.search')" clearable />
                <!-- 布局切换:力导向(探索) / 层级(治理,按父子与方向分级) -->
                <t-radio-group v-if="mode === 'model'" v-model="layoutMode" variant="default-filled" size="small">
                    <t-radio-button value="force">{{ t('kg.gx.layoutForce') }}</t-radio-button>
                    <t-radio-button value="hier">{{ t('kg.gx.layoutHier') }}</t-radio-button>
                </t-radio-group>
                <!-- 两点路径追踪(限本域) -->
                <t-select v-if="mode === 'model'" v-model="pathFrom" class="gx-pathsel" size="small" clearable :placeholder="t('kg.gx.from')">
                    <t-option v-for="n in objects" :key="n.id" :value="n.id" :label="n.name" />
                </t-select>
                <span v-if="mode === 'model'" class="gx-arrow">→</span>
                <t-select v-if="mode === 'model'" v-model="pathTo" class="gx-pathsel" size="small" clearable :placeholder="t('kg.gx.to')">
                    <t-option v-for="n in objects" :key="n.id" :value="n.id" :label="n.name" />
                </t-select>
                <t-button v-if="mode === 'model'" size="small" variant="outline" :disabled="!pathFrom || !pathTo || pathFrom === pathTo" @click="tracePath">
                    {{ t('kg.gx.trace') }}
                </t-button>
                <t-tag v-if="mode === 'model' && pathResult" size="small" :theme="pathResult.length ? 'success' : 'warning'" variant="light">
                    {{ pathResult.length ? pathResult.map((n) => n.name).join(' → ') : t('kg.gx.unreachable') }}
                </t-tag>
                <t-button v-if="mode === 'model'" size="small" variant="text" @click="fitView">{{ t('kg.gx.fitView') }}</t-button>
                </template>
            </div>

            <!-- SPARQL 工作台(治理代理:只读白名单/LIMIT/缓存/审计在服务端) -->
            <div v-if="mode === 'sparql'" class="gx-sqpanel">
                <t-textarea v-model="sqQuery" class="gx-sparqledit" :autosize="{ minRows: 6, maxRows: 12 }"
                    :placeholder="t('kg.gx.sparqlEmpty')" />
                <p v-if="sqError" class="gx-sqerr">{{ sqError }}</p>
                <template v-if="sqRes">
                    <p class="gx-sqmeta">{{ t('kg.inst.totalN', { n: sqRes.total }) }}<template v-if="sqRes.truncated"> · {{ t('kg.gx.sparqlTruncated') }}</template><template v-if="sqRes.cached"> · {{ t('kg.gx.sparqlCached') }}</template> · {{ sqRes.elapsedMs }}ms · {{ sqRes.scope }}</p>
                    <t-table row-key="_row" size="small" max-height="420" :data="sqRows" :columns="sqCols" />
                </template>
                <p v-else-if="!sqError" class="gx-sqmeta">{{ t('kg.gx.sparqlEmpty') }}</p>
            </div>

            <!-- G6 画布(canvas 渲染,滚轮缩放/平移/节点拖拽;空域引导态用覆盖层) -->
            <div v-else class="gx-canvaswrap">
                <div ref="canvasHost" class="gx-canvas"></div>
                <div v-if="emptyVisible" class="gx-empty">
                    <template v-if="mode === 'model'">
                        <p class="gx-empty-title">{{ t('kg.gx.emptyTitle') }}</p>
                        <p class="gx-empty-sub">{{ t('kg.gx.emptySub') }}</p>
                        <p class="gx-empty-sub">{{ t('kg.engine.note') }}</p>
                    </template>
                    <template v-else>
                        <p class="gx-empty-title">{{ t('kg.inst.instEmpty') }}</p>
                        <p class="gx-empty-sub">{{ t('kg.inst.noBind') }}</p>
                    </template>
                </div>
            </div>

            <!-- 实体详情两段式:知识属性 + 实时业务数据(下推 SQL) -->
            <div v-if="mode === 'model' && selected" class="gx-detail">
                <div class="gx-detail__head">
                    <b>{{ selected.name }}</b>
                    <t-tag size="small" variant="light" :theme="selected.status === 'published' ? 'success' : 'default'">
                        {{ selected.status === 'published' ? t('kg.common.published') : t('kg.common.draft') }}
                    </t-tag>
                    <span class="gx-detail__meta">{{ t('kg.gx.attrs') }} {{ selected.attrCount }} · {{ t('kg.gx.bound') }} {{ selected.bindCount }}</span>
                    <t-button variant="text" size="small" @click="clearSelection">×</t-button>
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
            <div v-if="mode === 'inst' && selectedInst" class="gx-detail">
                <div class="gx-detail__head">
                    <b>{{ selectedInst.objectName }}:{{ selectedInst.label }}</b>
                    <t-tag v-if="selectedInst.center" size="small" theme="primary" variant="light">{{ t('kg.inst.center') }}</t-tag>
                    <t-button variant="text" size="small" @click="clearSelection">×</t-button>
                </div>
                <p class="gx-sample-note">{{ selectedInst.title }}</p>
                <h4 class="gx-reltitle">{{ t('kg.inst.related') }} <span class="gx-relpill">{{ instDetailEdges.length }}</span></h4>
                <div v-for="r in instDetailEdges" :key="r.edge.id" class="gx-relrow">
                    <t-tag size="small" theme="primary" variant="light">{{ r.edge.name }}</t-tag>
                    <span class="gx-relmain">{{ r.node.objectName }}:{{ r.node.label }}</span>
                    <span class="gx-sample-note">{{ r.edge.via }}</span>
                </div>
                <p v-if="!instDetailEdges.length" class="gx-sample-note">{{ t('kg.inst.noRelated') }}</p>
                <p class="gx-sample-note">{{ instG?.source }}</p>
            </div>
        </div>
    </t-drawer>
</template>

<script setup lang="ts">
/* eslint-disable @typescript-eslint/no-explicit-any */
// 渲染层:AntV G6 v5(canvas,动态 import 懒加载独立分包)。
// 治理语义不变:纯本域子图、筛选 chips、两点路径追踪、PROV-O 详情+下推采样、空域引导。
import { computed, nextTick, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { MessagePlugin } from 'tdesign-vue-next'
import * as api from '../api'
import type { DomainGraph, GraphNode } from '../api'

const props = defineProps<{ visible: boolean; domainId: string }>()
const emit = defineEmits<{ (e: 'update:visible', v: boolean): void }>()
const { t } = useI18n()

const domainName = ref('')
const keyword = ref('')
const selected = ref<GraphNode | null>(null)
const graph = ref<DomainGraph | null>(null)
const detailAttrs = ref<api.Attribute[]>([])
const sample = ref<{ source: string; sql: string; columns: string[]; rows: Record<string, unknown>[]; limited: boolean } | null>(null)
const sampleLoading = ref(false)
const sampleError = ref('')
const pathFrom = ref('')
const pathTo = ref('')
const pathResult = ref<GraphNode[] | null>(null)
const truncated = ref(0)
const layoutMode = ref<'force' | 'hier'>('force')
const expandedGroups = ref<Set<string>>(new Set())

function shortName(name: string) {
    return name.slice(0, 4)
}

// 实例标签截断:保留头尾(单号尾号是区分位,头部 4 字截断会让 SO-2026-001/002 同显 SO-2)
function instShort(label: string) {
    if (label.length <= 9) return label
    return label.slice(0, 4) + '…' + label.slice(-3)
}

const objects = computed(() => graph.value?.nodes || [])

// ---- 对象级视图:筛选 → 分组聚合(>60 折叠超节点,点击展开) → 发布优先截断(80) ----
interface ViewModelNode {
    id: string
    name: string
    isGroup: boolean
    group?: string
    count?: number
    raw?: GraphNode
}
interface ViewModelEdge {
    id: string
    name: string
    source: string
    target: string
}

const GROUP_THRESHOLD = 60
const MAX_NODES = 80

const modelView = computed(() => {
    const ns = graph.value?.nodes || []
    const filtered = ns.filter((n) => !keyword.value || n.name.toLowerCase().includes(keyword.value.toLowerCase()))
    let visible: ViewModelNode[] = []
    const vedges: ViewModelEdge[] = []
    let grouped = false
    if (filtered.length > GROUP_THRESHOLD) {
        // 层级聚合:按 SortGroup 折叠 ≥4 成员的组为超节点;已展开的组还原成员
        grouped = true
        const byGroup = new Map<string, GraphNode[]>()
        for (const n of filtered) {
            const g = n.sortGroup || t('kg.gx.ungrouped')
            if (!byGroup.has(g)) byGroup.set(g, [])
            byGroup.get(g)!.push(n)
        }
        for (const [g, members] of byGroup) {
            if (members.length >= 4 && !expandedGroups.value.has(g)) {
                visible.push({ id: `group::${g}`, name: `${g} ×${members.length}`, isGroup: true, group: g, count: members.length })
            } else {
                for (const m of members) visible.push({ id: m.id, name: m.name, isGroup: false, raw: m })
            }
        }
        const idOf = new Map<string, string>() // 成员对象ID → 所在节点ID(超节点或自身)
        for (const v of visible) {
            if (v.isGroup) {
                const members = byGroup.get(v.group!) || []
                for (const m of members) idOf.set(m.id, v.id)
            } else {
                idOf.set(v.raw!.id, v.id)
            }
        }
        const seen = new Set<string>()
        for (const r of graph.value?.edges || []) {
            const s = idOf.get(r.fromId), tg = idOf.get(r.toId)
            if (!s || !tg || s === tg) continue
            const key = `${s}|${r.name}|${tg}`
            if (seen.has(key)) continue // 折叠后平行边去重
            seen.add(key)
            vedges.push({ id: `ge::${key}`, name: r.name, source: s, target: tg })
        }
    } else {
        for (const m of filtered) visible.push({ id: m.id, name: m.name, isGroup: false, raw: m })
        const ids = new Set(visible.map((v) => v.id))
        for (const r of graph.value?.edges || []) {
            if (ids.has(r.fromId) && ids.has(r.toId)) {
                vedges.push({ id: r.id, name: r.name, source: r.fromId, target: r.toId })
            }
        }
    }
    // 终极保护:仍超 80 个节点时发布优先截断(提示用筛选/搜索缩小)
    let truncatedCount = 0
    if (visible.length > MAX_NODES) {
        const ranked = [...visible].sort((a, b) => (a.raw && a.raw.status === 'published' ? 0 : 1) - (b.raw && b.raw.status === 'published' ? 0 : 1))
        truncatedCount = visible.length - MAX_NODES
        const keep = new Set(ranked.slice(0, MAX_NODES).map((v) => v.id))
        visible = visible.filter((v) => keep.has(v.id) || v.isGroup)
        const ids = new Set(visible.filter((v) => !v.isGroup).map((v) => v.id))
        for (const v of visible.filter((x) => x.isGroup)) {
            // 被截断后空组超节点移除
            const members = membersOfGroup(v.group!)
            if (!members.some((m) => ids.has(m.id))) v.count = 0
        }
        visible = visible.filter((v) => !v.isGroup || (v.count || 0) > 0)
    }
    truncated.value = truncatedCount
    return { nodes: visible, edges: vedges, grouped }
})

function membersOfGroup(group: string): GraphNode[] {
    const ns = graph.value?.nodes || []
    return ns.filter((n) => (n.sortGroup || t('kg.gx.ungrouped')) === group)
}

const groupedInfo = computed(() => {
    if (!modelView.value.grouped) return null
    return { groups: modelView.value.nodes.filter((v) => v.isGroup).length }
})

// 路径追踪命中的节点/边 id(超节点聚合时,成员命中折算到所在超节点)
const traceNodeIds = computed(() => new Set((pathResult.value || []).map((n) => n.id)))
const traceEdgePairs = computed(() => {
    const seq = pathResult.value || []
    const pairs: [string, string][] = []
    for (let i = 0; i + 1 < seq.length; i++) pairs.push([seq[i].id, seq[i + 1].id])
    return pairs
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

function clearSelection() {
    selected.value = null
    selectedInst.value = null
    sample.value = null
    pathResult.value = null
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

// ---- 实例模式(实例级关系图) ----
const mode = ref<'model' | 'inst' | 'sparql'>('model')
const instObjectId = ref('')
const instG = ref<api.InstanceGraph | null>(null)
const instGLoading = ref(false)
const selectedInst = ref<api.InstanceNode | null>(null)

const bindableObjects = computed(() => (graph.value?.nodes || []).filter((n) => n.bindCount > 0))

async function loadInstGraph() {
    if (!instObjectId.value) return
    instGLoading.value = true
    selectedInst.value = null
    try {
        instG.value = await api.objectInstanceGraph(instObjectId.value, 12)
    } catch (e: any) {
        MessagePlugin.error(String(e?.message || e))
        instG.value = null
    } finally {
        instGLoading.value = false
    }
}

const instView = computed(() => {
    const ns = instG.value?.nodes || []
    const nodes = ns.map((n) => ({ id: n.id, name: n.label, objectName: n.objectName, center: n.center, raw: n }))
    const ids = new Set(nodes.map((n) => n.id))
    const edges = (instG.value?.edges || [])
        .filter((e) => ids.has(e.fromNode) && ids.has(e.toNode))
        .map((e) => ({ id: e.id, name: e.name, source: e.fromNode, target: e.toNode }))
    return { nodes, edges }
})

const instDetailEdges = computed(() => {
    if (!selectedInst.value || !instG.value) return []
    const nodeId = selectedInst.value.id
    const nodeById = new Map(instG.value.nodes.map((n) => [n.id, n]))
    return instG.value.edges
        .filter((e) => e.fromNode === nodeId || e.toNode === nodeId)
        .map((e) => {
            const otherId = e.fromNode === nodeId ? e.toNode : e.fromNode
            const node = nodeById.get(otherId)
            return node ? { edge: e, node } : null
        })
        .filter((x): x is { edge: api.InstanceEdge; node: api.InstanceNode } => x !== null)
})

// ---- SPARQL 工作台(查询治理在服务端,前端只做模板填充与表格渲染) ----
const sqTemplates = ref<api.SparqlTemplate[]>([])
const sqTemplate = ref('')
const sqQuery = ref('')
const sqLoading = ref(false)
const sqRes = ref<api.SparqlResult | null>(null)
const sqError = ref('')

const sqCols = computed(() => (sqRes.value?.columns || []).map((c) => ({ colKey: c, title: c })))
const sqRows = computed(() => (sqRes.value?.rows || []).map((r, i) => ({ ...r, _row: i })))

function applyTemplate(id: string) {
    const tp = sqTemplates.value.find((x) => x.id === id)
    if (tp) sqQuery.value = tp.query
}

async function runSparql() {
    if (!sqQuery.value.trim()) return
    sqLoading.value = true
    sqError.value = ''
    try {
        sqRes.value = await api.domainSparql(props.domainId, sqQuery.value)
    } catch (e: any) {
        sqError.value = e?.message || String(e)
        sqRes.value = null
    } finally {
        sqLoading.value = false
    }
}

watch(mode, (m) => {
    if (m === 'sparql' && !sqTemplates.value.length) {
        api.sparqlTemplates().then((ts) => { sqTemplates.value = ts }).catch(() => {})
    }
    if (m === 'sparql') {
        selected.value = null
        selectedInst.value = null
        pathResult.value = null
    }
    if (m === 'inst' && !instG.value && bindableObjects.value.length) {
        instObjectId.value = instObjectId.value || bindableObjects.value[0].id
    }
    if (m === 'model') selectedInst.value = null
})

// ---- G6 渲染层(动态 import,独立分包;主题色从 CSS 变量解析,自动适配暗色) ----
type G6Graph = import('@antv/g6').Graph
const canvasHost = ref<HTMLElement | null>(null)
let g6Lib: typeof import('@antv/g6') | null = null
let g6: G6Graph | null = null
let g6Sig = '' // 当前实例配置签名(mode+layout),不匹配则销毁重建
let hostRO: ResizeObserver | null = null // 详情面板开合会改变容器高度,autoResize 不可靠,手动同步尺寸

const emptyVisible = computed(() =>
    mode.value === 'model' ? !modelView.value.nodes.length : !instView.value.nodes.length)

function palette() {
    const css = getComputedStyle(document.documentElement)
    const pick = (name: string, fb: string) => css.getPropertyValue(name).trim() || fb
    const accent = pick('--app-accent-purple', '#8b5cf6')
    const brand = pick('--td-brand-color', '#0052d9')
    const success = pick('--td-success-color', '#2ba471')
    return {
        accent,
        brand,
        success,
        stroke: pick('--td-component-stroke', '#dcdcdc'),
        text2: pick('--td-text-color-secondary', '#5f6672'),
        bg: pick('--td-bg-color-container', '#ffffff'),
    }
}

function rgba(hex: string, a: number) {
    const m = hex.replace('#', '')
    const full = m.length === 3 ? m.split('').map((c) => c + c).join('') : m
    const n = parseInt(full.slice(0, 6), 16)
    if (Number.isNaN(n)) return hex
    return `rgba(${(n >> 16) & 255},${(n >> 8) & 255},${n & 255},${a})`
}

// ---- 布局固化与确定性预排 ----
// 力导向对无坐标节点用 Math.random 撒点(@antv/layout initNodePosition),每次进入形状都不同。
// 对策:① 无固化坐标时按分组黄金角环形确定性预排,同样数据每次收敛结果一致;
//      ② 力导向收敛终态坐标存 localStorage(animation:false 下布局在首绘前同步收敛,
//         渲染完即为终局坐标),下次进入直接按固化坐标渲染(完全不跑布局),拖拽摆位随之保留。
type PosMap = Record<string, { x: number; y: number }>

function posStoreKey() {
    return `weknora.gx.pos.${props.domainId}`
}

function loadSavedPos(): PosMap {
    try {
        return JSON.parse(localStorage.getItem(posStoreKey()) || '{}') || {}
    } catch {
        return {}
    }
}

function savePositions(map: PosMap) {
    try {
        localStorage.setItem(posStoreKey(), JSON.stringify(map))
    } catch { /* 存储不可用时放弃固化,不影响渲染 */ }
}

function collectPositions(ids: string[]): PosMap {
    const map: PosMap = {}
    if (!g6) return map
    for (const id of ids) {
        try {
            const p = g6.getElementPosition(id) as number[]
            if (typeof p?.[0] === 'number' && typeof p?.[1] === 'number') map[id] = { x: p[0], y: p[1] }
        } catch { /* 元素可能在差异渲染中已移除 */ }
    }
    return map
}

const GOLDEN = 2.399963 // 黄金角:确定性环形散布,相邻点不重合(d3 力对重合点会引入随机抖动)

function ringPos(i: number, cx: number, cy: number, r: number) {
    const a = i * GOLDEN
    return { x: cx + r * Math.cos(a), y: cy + r * Math.sin(a) }
}

function groupKeyOf(n: ViewModelNode) {
    return n.isGroup ? n.group! : n.raw?.sortGroup || ''
}

function seedModelPositions(nodes: ViewModelNode[]): PosMap {
    const byGroup = new Map<string, ViewModelNode[]>()
    for (const n of nodes) {
        const g = groupKeyOf(n)
        if (!byGroup.has(g)) byGroup.set(g, [])
        byGroup.get(g)!.push(n)
    }
    const groups = [...byGroup.keys()].sort((a, b) => a.localeCompare(b))
    const map: PosMap = {}
    const gR = 200 + groups.length * 12
    groups.forEach((g, gi) => {
        const gc = ringPos(gi, 0, 0, gR)
        const members = byGroup.get(g)!.sort((a, b) => a.id.localeCompare(b.id))
        members.forEach((m, mi) => {
            map[m.id] = m.isGroup ? gc : ringPos(mi, gc.x, gc.y, 70 + Math.min(members.length * 6, 60))
        })
    })
    return map
}

function seedInstPositions(list: { id: string; center?: boolean }[]): PosMap {
    const map: PosMap = {}
    let i = 0
    for (const n of list) {
        if (n.center) map[n.id] = { x: 0, y: 0 }
        else map[n.id] = ringPos(i++, 0, 0, 130 + Math.min(list.length * 4, 60))
    }
    return map
}

// 部分命中(新增对象/超节点展开):缺位节点按分组就近落位,已固化坐标不动、不重跑力导向;
// 落位时避让已放置节点(确定性外移),避免成员环伸进邻近超节点的势力范围造成挤叠
function fillMissingPos(saved: PosMap, nodes: ViewModelNode[]): PosMap {
    const out: PosMap = {}
    for (const n of nodes) {
        if (saved[n.id]) out[n.id] = saved[n.id]
    }
    const clearOf = (p: { x: number; y: number }) => {
        for (let t = 0; t < 24; t++) {
            let clash = false
            for (const id of Object.keys(out)) {
                if (Math.hypot(out[id].x - p.x, out[id].y - p.y) < 56) {
                    clash = true
                    break
                }
            }
            if (!clash) return p
            p = { x: p.x + 18, y: p.y + 26 }
        }
        return p
    }
    const missing = nodes.filter((n) => !out[n.id]).sort((a, b) => a.id.localeCompare(b.id))
    const missIdx = new Map<string, number>()
    for (const n of missing) {
        const g = groupKeyOf(n)
        const idx = missIdx.get(g) || 0
        missIdx.set(g, idx + 1)
        const superPos = saved[`group::${g}`]
        if (superPos) {
            out[n.id] = clearOf(ringPos(idx, superPos.x, superPos.y, 95))
            continue
        }
        const mates = nodes.filter((x) => x !== n && out[x.id] && groupKeyOf(x) === g)
        if (mates.length) {
            const cx = mates.reduce((s, m) => s + out[m.id].x, 0) / mates.length
            const cy = mates.reduce((s, m) => s + out[m.id].y, 0) / mates.length
            out[n.id] = clearOf(ringPos(idx, cx, cy, 70))
        } else {
            out[n.id] = clearOf(ringPos(idx, 0, 0, 160))
        }
    }
    return out
}

async function ensureGraph(layout: any, sigTail: string) {
    const sig = `${mode.value}|${mode.value === 'model' ? layoutMode.value : 'inst'}|${sigTail}`
    if (g6 && g6Sig === sig) return
    if (g6) {
        g6.destroy()
        g6 = null
    }
    if (!g6Lib) g6Lib = await import('@antv/g6')
    const host = canvasHost.value
    if (!host) return
    g6 = new g6Lib.Graph({
        container: host,
        autoFit: 'view',
        autoResize: true,
        padding: 24,
        animation: false,
        layout, // undefined = 完全不布局,节点按给定坐标渲染(固化路径)
        behaviors: ['zoom-canvas', 'drag-canvas', 'drag-element'],
        node: {
            state: {
                highlight: { lineWidth: 2.4 },
                dim: { fillOpacity: 0.18, strokeOpacity: 0.25, labelOpacity: 0.25, iconOpacity: 0.25 },
            },
        },
        edge: {
            state: {
                highlight: { lineWidth: 2.4 },
                dim: { strokeOpacity: 0.12, labelOpacity: 0.12 },
            },
        },
    })
    g6Sig = sig
    // 容器尺寸变化(详情面板开合/抽屉动画)时手动同步画布尺寸
    hostRO?.disconnect()
    hostRO = new ResizeObserver((entries) => {
        const box = entries[0]?.contentRect
        if (!box || !g6 || box.width < 10 || box.height < 10) return
        g6.setSize(Math.floor(box.width), Math.floor(box.height))
        g6.fitView()
    })
    hostRO.observe(host)
    // 主题色与元素外观走 data.style(每次重绘按当前主题解析),实例上只挂事件一次
    g6.on('node:click', (e: any) => {
        const id = e.target?.id as string
        const data = g6?.getNodeData(id)
        if (!data) return
        const raw = (data.data || {}) as { isGroup?: boolean; group?: string; raw?: GraphNode; inst?: api.InstanceNode }
        if (raw.isGroup) {
            const next = new Set(expandedGroups.value)
            next.add(raw.group!)
            expandedGroups.value = next
            return
        }
        if (mode.value === 'inst') {
            if (raw.inst) selectedInst.value = raw.inst
            applyEmphasis(id)
        } else if (raw.raw) {
            selectNode(raw.raw)
            applyEmphasis(id)
        }
    })
    g6.on('canvas:click', () => {
        clearSelection()
        clearEmphasis()
    })
    // 拖拽摆位立即固化(仅模型+力导向;合并写,不覆盖未在当前视图的节点坐标)
    g6.on('node:dragend', () => {
        if (mode.value !== 'model' || layoutMode.value !== 'force') return
        savePositions({ ...loadSavedPos(), ...collectPositions(modelView.value.nodes.map((n) => n.id)) })
    })
    ;(window as any).__gxGraph = g6
}

function setNodeStyle(n: ViewModelNode, c: ReturnType<typeof palette>) {
    if (mode.value === 'inst') return {}
    const raw = n.raw
    const draft = raw?.status === 'draft'
    if (n.isGroup) {
        return {
            size: 58, fill: rgba(c.accent, 0.1), stroke: c.accent, lineWidth: 1.6, lineDash: [6, 4],
            iconText: String(n.count || ''), iconFontSize: 13, iconFill: c.accent, iconFontWeight: 600,
            labelText: n.name, labelPlacement: 'bottom', labelFontSize: 11, labelFill: c.text2,
        }
    }
    return {
        size: 44, fill: rgba(c.accent, 0.16), stroke: c.accent, lineWidth: 1.4,
        lineDash: draft ? [4, 3] : undefined, strokeOpacity: draft ? 0.75 : 1,
        iconText: shortName(n.name), iconFontSize: 12, iconFill: c.accent, iconFontWeight: 600,
        labelText: n.name, labelPlacement: 'bottom', labelFontSize: 10, labelFill: c.text2,
    }
}

async function redraw() {
    if (!props.visible || mode.value === 'sparql') return
    await nextTick()
    const c = palette()
    if (mode.value === 'model') {
        const nodes = modelView.value.nodes
        const ids = nodes.map((n) => n.id)
        // 布局决策:无固化坐标→确定性预排+力导向;部分命中→就近补位;全命中→按固化坐标渲染(不跑布局)
        const saved = layoutMode.value === 'force' ? loadSavedPos() : ({} as PosMap)
        const hits = ids.filter((id) => saved[id]).length
        const simForce = layoutMode.value === 'force' && ids.length > 0 && hits === 0
        // 注意:G6 v5 移植版 force 的 nodeStrength 正值=斥力(与 d3 相反,负值会互相吸引塌缩成一点);
        // 间距参数随规模自适应,密集图不再压成一团
        const layout = layoutMode.value === 'hier'
            ? { type: 'antv-dagre' as const, rankdir: 'LR', nodesep: 26, ranksep: 80 }
            : simForce
                ? {
                      type: 'force' as const,
                      linkDistance: Math.min(90 + nodes.length * 3.5, 220),
                      nodeStrength: Math.min(600 + nodes.length * 22, 3000),
                      preventOverlap: true,
                      nodeSize: 56,
                  }
                : undefined
        await ensureGraph(layout, layoutMode.value === 'hier' ? 'dagre' : simForce ? 'sim' : 'fixed')
        if (!g6) return
        const positions: PosMap = layoutMode.value === 'hier'
            ? {}
            : simForce
                ? seedModelPositions(nodes)
                : hits === ids.length
                    ? saved
                    : fillMissingPos(saved, nodes)
        const data = {
            nodes: nodes.map((n) => ({
                id: n.id,
                data: { ...n },
                style: { ...setNodeStyle(n, c), ...(positions[n.id] || {}) },
            })),
            edges: modelView.value.edges.map((e) => ({
                id: e.id, source: e.source, target: e.target, data: { name: e.name },
                style: {
                    stroke: c.stroke, lineWidth: 1.3, endArrow: true, endArrowSize: 7,
                    labelText: e.name, labelFontSize: 9.5, labelFill: c.text2,
                    labelBackground: true, labelBackgroundFill: c.bg, labelBackgroundOpacity: 0.85, labelBackgroundRadius: 3,
                },
            })),
        }
        g6.setData(data as any)
        await g6.render()
        // 小图 autoFit 会放大 3 倍以上导致字号失衡,限制最大缩放
        const zoom = g6.getZoom()
        if (zoom > 1.2) await g6.zoomTo(1.2)
        // animation:false 下力导向在首绘前同步收敛,渲染完即为终局坐标,立即固化
        if (simForce) savePositions({ ...loadSavedPos(), ...collectPositions(ids) })
    } else {
        const instNodes = instView.value.nodes
        const layout = {
            type: 'force' as const,
            linkDistance: Math.min(80 + instNodes.length * 2, 140),
            nodeStrength: Math.min(500 + instNodes.length * 15, 1500),
            preventOverlap: true,
            nodeSize: 48,
        }
        await ensureGraph(layout, 'inst')
        if (!g6) return
        const positions = seedInstPositions(instNodes)
        const data = {
            nodes: instNodes.map((n) => ({
                id: n.id, data: { inst: n.raw },
                style: {
                    size: n.center ? 54 : 38,
                    fill: n.center ? rgba(c.accent, 0.2) : rgba(c.brand, 0.14),
                    stroke: n.center ? c.accent : c.brand,
                    lineWidth: n.center ? 1.8 : 1.3,
                    iconText: instShort(n.name), iconFontSize: 10, iconFill: c.text2,
                    labelText: n.objectName, labelPlacement: 'bottom', labelFontSize: 9.5, labelFill: c.text2,
                    ...(positions[n.id] || {}),
                },
            })),
            edges: instView.value.edges.map((e) => ({
                id: e.id, source: e.source, target: e.target, data: { name: e.name },
                style: {
                    stroke: rgba(c.brand, 0.45), lineWidth: 1.2,
                    labelText: e.name, labelFontSize: 9, labelFill: c.text2,
                    labelBackground: true, labelBackgroundFill: c.bg, labelBackgroundOpacity: 0.8, labelBackgroundRadius: 3,
                },
            })),
        }
        g6.setData(data as any)
        await g6.render()
        const zoom = g6.getZoom()
        if (zoom > 1.2) await g6.zoomTo(1.2)
    }
    applyEmphasis()
}

// 强调态:路径追踪(绿色)> 邻居高亮(选中节点的邻域保持,其余变暗)
function nodeGroupOf(id: string): string | null {
    const v = modelView.value.nodes.find((x) => x.id === id)
    return v?.group || null
}

async function applyEmphasis(clickedId?: string) {
    if (!g6) return
    const states: Record<string, string[]> = {}
    if (mode.value === 'model' && pathResult.value && pathResult.value.length) {
        const traced = new Set<string>()
        for (const n of pathResult.value) {
            traced.add(n.id)
            const g = nodeGroupOf(n.id)
            if (g) traced.add(`group::${g}`)
        }
        for (const v of modelView.value.nodes) {
            states[v.id] = traced.has(v.id) ? ['highlight'] : ['dim']
        }
        for (const e of modelView.value.edges) {
            const hit = traceEdgePairs.value.some(([a, b]) =>
                (e.source === a && e.target === b) || (e.source === b && e.target === a) ||
                (e.source === `group::${nodeGroupOf(a) || a}` && e.target === `group::${nodeGroupOf(b) || b}`))
            states[e.id] = hit ? ['highlight'] : ['dim']
        }
    } else if (clickedId) {
        const neighbor = new Set<string>([clickedId])
        const edges = mode.value === 'model' ? modelView.value.edges : instView.value.edges
        for (const e of edges) {
            if (e.source === clickedId || e.target === clickedId) {
                neighbor.add(e.source)
                neighbor.add(e.target)
            }
        }
        const nodes = mode.value === 'model' ? modelView.value.nodes : instView.value.nodes
        for (const v of nodes) states[v.id] = neighbor.has(v.id) ? ['highlight'] : ['dim']
        for (const e of edges) states[e.id] = neighbor.has(e.source) && neighbor.has(e.target) ? ['highlight'] : ['dim']
    }
    if (Object.keys(states).length) {
        try {
            await g6.setElementState(states)
        } catch { /* 元素在 setData 差异渲染中可能已移除,忽略 */ }
    }
}

function clearEmphasis() {
    if (!g6) return
    const states: Record<string, string[]> = {}
    const nodes = mode.value === 'model' ? modelView.value.nodes : instView.value.nodes
    const edges = mode.value === 'model' ? modelView.value.edges : instView.value.edges
    for (const v of nodes) states[v.id] = []
    for (const e of edges) states[e.id] = []
    g6.setElementState(states).catch(() => {})
}

function fitView() {
    g6?.fitView()
}

watch([mode, layoutMode, modelView, instView], () => {
    redraw()
})

watch(() => [props.visible, props.domainId], async ([v]) => {
    if (!v) {
        // 关抽屉前最后一次固化(合并写,不覆盖未在当前视图的节点坐标)
        if (g6 && mode.value === 'model' && layoutMode.value === 'force') {
            savePositions({ ...loadSavedPos(), ...collectPositions(modelView.value.nodes.map((n) => n.id)) })
        }
        g6?.destroy()
        g6 = null
        g6Sig = ''
        hostRO?.disconnect()
        hostRO = null
        return
    }
    selected.value = null
    keyword.value = ''
    pathFrom.value = ''
    pathTo.value = ''
    pathResult.value = null
    sample.value = null
    truncated.value = 0
    expandedGroups.value = new Set()
    const domains = (await api.listDomains()) || []
    domainName.value = domains.find((d) => d.id === props.domainId)?.name || ''
    mode.value = 'model'
    instG.value = null
    instObjectId.value = ''
    selectedInst.value = null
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

.gx-canvaswrap {
    position: relative;
    flex: 1;
    min-height: 260px;
    overflow: hidden;
}

.gx-canvas {
    width: 100%;
    height: 100%;
    border: 1px solid var(--td-component-stroke);
    border-radius: 10px;
    overflow: hidden;
}

.gx-empty {
    position: absolute;
    inset: 0;
    display: grid;
    place-content: center;
    text-align: center;
    pointer-events: none;

    .gx-empty-title {
        color: var(--td-text-color-secondary);
        font-size: 15px;
        margin: 0 0 6px;
    }

    .gx-empty-sub {
        color: var(--td-text-color-disabled);
        font-size: 12px;
        margin: 2px 0;
    }
}

.gx-detail {
    position: relative;
    z-index: 1;
    background: var(--td-bg-color-container);
    border: 1px solid var(--td-component-stroke);
    border-radius: 10px;
    padding: 10px 12px;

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

.gx-reltitle {
    font-size: 13px;
    font-weight: 600;
    margin: 8px 0 4px;
}

.gx-relpill {
    font-size: 11px;
    color: var(--td-text-color-secondary);
    margin-left: 4px;
}

.gx-relrow {
    display: flex;
    align-items: center;
    gap: 8px;
    font-size: 12px;
    margin: 4px 0;
    flex-wrap: wrap;
}

.gx-relmain {
    font-size: 12px;
}
</style>
