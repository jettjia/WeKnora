<template>
    <!-- 对象工作台(域工作台「对象」页签的内联下钻,§5.3.0b renderObjWork:
         对象头 panel + 四内页签 chip(模型/关系/行动/约束·问题)) -->
    <div v-if="detail" class="ow">
        <div class="dw-panel">
            <div class="dw-panel__hd ow-hd">
                <div class="dw-panel__title ow-title">
                    <span class="ow-name">{{ detail.name }}</span>
                    <t-tag size="small" :theme="detail.status === 'published' ? 'success' : 'warning'" variant="light">
                        {{ detail.status === 'published' ? t('kg.common.published') : t('kg.common.draft') }}
                    </t-tag>
                    <t-tag size="small" variant="outline">{{ t('kg.object.parent') }}:{{ parentName || '—' }}</t-tag>
                    <t-tag size="small" variant="outline">{{ t('kg.dw.domain') }}:{{ domainName || '—' }}</t-tag>
                </div>
                <span v-if="detail.alias" class="ow-alias">{{ detail.alias }}</span>
                <span v-if="canEdit" class="ow-ops">
                    <t-button size="small" variant="outline" @click="$emit('edit')">{{ t('kg.object.editBtn') }}</t-button>
                    <t-popconfirm :content="t('kg.common.delete') + '?'" @confirm="removeSelf">
                        <t-button size="small" variant="outline" theme="danger">{{ t('kg.common.delete') }}</t-button>
                    </t-popconfirm>
                </span>
                <span v-else class="ow-alias">{{ t('kg.common.readonlyTip') }}</span>
            </div>
            <div class="dw-panel__bd">
                <div class="dw-kvrow"><span class="k">{{ t('kg.object.bizDesc') }}</span><span class="v">{{ detail.description || '—' }}</span></div>
                <div class="dw-kvrow">
                    <span class="k">{{ t('kg.object.naming') }}</span>
                    <span class="v"><code class="ow-iri">kg:{{ detail.name }} · PascalCase · {{ t('kg.object.iriNote') }}</code></span>
                </div>
            </div>
        </div>

        <div class="dw-panel" style="padding: 0">
            <div class="ow-tabs">
                <button v-for="ct in innerTabs" :key="ct.key" class="ow-tab" :class="{ on: tab === ct.key }" @click="tab = ct.key">{{ ct.label }}</button>
            </div>
            <div class="ow-tabbody">
                <!-- 模型(属性) -->
                <template v-if="tab === 'model'">
                    <div class="ow-tiprow">
                        <span class="dw-hint">{{ t('kg.object.modelTip') }}</span>
                        <t-button size="small" theme="primary" :disabled="!canEdit" @click="openAttr()">＋ {{ t('kg.object.attr') }}</t-button>
                    </div>
                    <t-table row-key="id" size="small" :data="detail.attributes" :columns="attrCols">
                        <template #name="{ row }"><b>{{ row.name }}</b></template>
                        <template #req="{ row }">
                            <t-tag v-if="row.required" size="small" theme="danger" variant="light">{{ t('kg.object.reqYes') }}</t-tag>
                            <span v-else class="ow-muted">{{ t('kg.object.reqNo') }}</span>
                        </template>
                        <template #bind="{ row }">
                            <code class="ow-bindcode" :title="t('kg.picker.doctrine')" @click="openBind(row)">
                                <template v-if="row.bind">{{ row.bind }}</template>
                                <span v-else class="ow-unbound">⚠ {{ t('kg.object.unbound') }}</span>
                            </code>
                        </template>
                        <template #mask="{ row }">
                            <span class="ow-masklink" :title="t('kg.object.maskCycle')" @click="canEdit && cycleMask(row)">
                                {{ maskLabel(row.mask) }}
                            </span>
                        </template>
                        <template #op="{ row }">
                            <t-button variant="text" size="small" :disabled="!canEdit" @click="openAttr(row)">{{ t('kg.common.edit') }}</t-button>
                            <t-popconfirm :content="t('kg.common.delete') + '?'" @confirm="removeAttr(row)">
                                <t-button variant="text" theme="danger" size="small" :disabled="!canEdit">{{ t('kg.common.delete') }}</t-button>
                            </t-popconfirm>
                        </template>
                    </t-table>

                    <h4 class="dw-sectitle">{{ t('kg.object.metrics') }} <span class="dw-pill">{{ detail.metrics.length }}</span></h4>
                    <div v-for="m in detail.metrics" :key="m.id" class="dw-rowitem">
                        <t-tag size="small" theme="success" variant="light">{{ t('kg.object.metricTag') }}</t-tag>
                        <span class="dw-rowitem__t"><b>{{ m.name }}</b> = <code>{{ m.expr }}</code></span>
                        <span class="ow-muted">{{ m.window }}</span>
                        <t-button variant="text" theme="danger" size="small" :disabled="!canEdit" @click="removeMetric(m)">×</t-button>
                    </div>
                    <p v-if="!detail.metrics.length" class="dw-hint">{{ t('kg.object.noMetrics') }}</p>
                </template>

                <!-- 关系(出·入) -->
                <template v-else-if="tab === 'rel'">
                    <div class="ow-tiprow">
                        <span class="dw-hint">{{ t('kg.object.relTip') }}</span>
                        <t-button size="small" theme="primary" :disabled="!canEdit" @click="$emit('createRelation', detail.id)">
                            ＋ {{ t('kg.rel.create') }}（{{ t('kg.object.subject') }}={{ detail.name }}）
                        </t-button>
                    </div>
                    <h4 class="dw-sectitle">{{ t('kg.object.outEdges', { n: detail.name }) }} <span class="dw-pill">{{ outRels.length }}</span></h4>
                    <div v-for="r in outRels" :key="r.id" class="dw-rowitem">
                        <t-tag size="small" theme="primary" variant="light">{{ r.name }}</t-tag>
                        <span class="dw-rowitem__t ow-flow">{{ objName(r.fromObjectId) }} → {{ objName(r.toObjectId) }} <span class="ow-muted">{{ r.cardinality }}</span></span>
                        <span class="ow-muted">{{ r.viaType }}<template v-if="r.viaNote"> · {{ r.viaNote }}</template></span>
                        <t-tag size="small" :theme="r.status === 'published' ? 'success' : 'warning'" variant="light">
                            {{ r.status === 'published' ? t('kg.common.published') : t('kg.common.draft') }}
                        </t-tag>
                        <t-button variant="text" size="small" :disabled="!canEdit" @click="$emit('editRelation', r)">{{ t('kg.common.edit') }}</t-button>
                        <t-popconfirm :content="t('kg.common.delete') + '?'" @confirm="$emit('deleteRelation', r)">
                            <t-button variant="text" theme="danger" size="small" :disabled="!canEdit">{{ t('kg.common.delete') }}</t-button>
                        </t-popconfirm>
                    </div>
                    <p v-if="!outRels.length" class="dw-hint">{{ t('kg.object.noOut') }}</p>
                    <h4 class="dw-sectitle">{{ t('kg.object.inEdges', { n: detail.name }) }} <span class="dw-pill">{{ inRels.length }}</span></h4>
                    <div v-for="r in inRels" :key="'i' + r.id" class="dw-rowitem">
                        <t-tag size="small" theme="primary" variant="light">{{ r.name }}</t-tag>
                        <span class="dw-rowitem__t ow-flow">{{ objName(r.fromObjectId) }} → {{ objName(r.toObjectId) }} <span class="ow-muted">{{ r.cardinality }}</span></span>
                        <span class="ow-muted">{{ r.viaType }}<template v-if="r.viaNote"> · {{ r.viaNote }}</template></span>
                        <t-tag size="small" :theme="r.status === 'published' ? 'success' : 'warning'" variant="light">
                            {{ r.status === 'published' ? t('kg.common.published') : t('kg.common.draft') }}
                        </t-tag>
                        <t-button variant="text" size="small" :disabled="!canEdit" @click="$emit('editRelation', r)">{{ t('kg.common.edit') }}</t-button>
                    </div>
                    <p v-if="!inRels.length" class="dw-hint">{{ t('kg.object.noIn') }}</p>
                </template>

                <!-- 行动 -->
                <template v-else-if="tab === 'act'">
                    <div class="ow-tiprow">
                        <span class="dw-hint">{{ t('kg.object.actTip') }}</span>
                        <t-button size="small" theme="primary" :disabled="!canEdit" @click="$emit('createAction', detail.id)">
                            ＋ {{ t('kg.action.create') }}（{{ t('kg.object.target') }}={{ detail.name }}）
                        </t-button>
                    </div>
                    <t-table row-key="id" size="small" :data="actions" :columns="actCols">
                        <template #name="{ row }">
                            <b>{{ row.name }}</b>
                            <t-tag v-if="row.approvalRequired" size="small" variant="outline" style="margin-left: 6px">{{ t('kg.action.approval') }}</t-tag>
                        </template>
                        <template #risk="{ row }">
                            <t-tag size="small" variant="light" :theme="row.risk === 'high' ? 'danger' : row.risk === 'mid' ? 'warning' : 'default'">{{ riskLabel(row.risk) }}</t-tag>
                        </template>
                        <template #binding="{ row }">
                            <t-tag size="small" variant="light" :theme="row.binding === 'mcp' ? 'primary' : row.binding === 'api' ? 'warning' : 'default'">{{ bindingLabel(row.binding) }}</t-tag>
                        </template>
                        <template #contract="{ row }">
                            <span class="ow-contract">{{ contractText(row) }}</span>
                        </template>
                        <template #op="{ row }">
                            <t-button variant="text" size="small" @click="openRunHistory(row)">{{ t('kg.gov.runHistory') }}</t-button>
                            <t-button variant="text" size="small" :disabled="!canEdit" @click="$emit('editAction', row)">{{ t('kg.common.edit') }}</t-button>
                            <t-popconfirm :content="t('kg.common.delete') + '?'" @confirm="removeAction(row)">
                                <t-button variant="text" theme="danger" size="small" :disabled="!canEdit">{{ t('kg.common.delete') }}</t-button>
                            </t-popconfirm>
                        </template>
                    </t-table>
                    <p v-if="!actions.length" class="dw-hint">{{ t('kg.object.noActs', { n: detail.name }) }}</p>
                    <!-- 行动执行历史抽屉 -->
                    <t-drawer v-model:visible="runDrawer" :header="t('kg.gov.runHistory') + ' · ' + (runTarget?.name || '')" size="480px" :footer="false">
                        <t-table row-key="id" size="small" :data="runRows" :columns="runCols" :loading="runLoading">
                            <template #status="{ row }">
                                <t-tag size="small" variant="light" :theme="row.status === 'success' ? 'success' : row.status === 'failed' ? 'danger' : row.status === 'pending' ? 'warning' : 'default'">{{ runStatusLabel(row.status) }}</t-tag>
                            </template>
                            <template #result="{ row }">
                                <span class="ow-run-result">{{ runResultText(row) }}</span>
                            </template>
                        </t-table>
                        <p v-if="!runRows.length && !runLoading" class="dw-hint">{{ t('kg.gov.runEmpty') }}</p>
                    </t-drawer>
                </template>

                <!-- 约束·问题 -->
                <template v-else>
                    <h4 class="dw-sectitle">{{ t('kg.object.shapesHit') }} <span class="dw-pill">{{ shapes.length }}</span></h4>
                    <div v-for="s in shapes" :key="s.id" class="dw-rowitem">
                        <svg viewBox="0 0 16 16" width="14" height="14" fill="none" stroke="currentColor" stroke-width="1.3" style="flex-shrink: 0; color: var(--td-text-color-secondary)">
                            <path d="M8 2 3.5 3.7v3.6c0 3 2 5.6 4.5 6.4 2.5-.8 4.5-3.4 4.5-6.4V3.7L8 2Z" />
                        </svg>
                        <span class="dw-rowitem__t"><code class="ow-iri">{{ s.constraints.map((c) => c.type + ':' + shortVal(c.value)).join(' · ') }}</code></span>
                        <t-tag size="small" variant="light" theme="success">0 {{ t('kg.shape.vio') }}</t-tag>
                    </div>
                    <p v-if="!shapes.length" class="dw-hint">{{ t('kg.object.noShapes') }}</p>
                    <div class="ow-gotorow">
                        <t-button size="small" variant="text" @click="$emit('gotoTab', 'shapes')">{{ t('kg.object.gotoShapes') }} →</t-button>
                    </div>
                    <h4 class="dw-sectitle">{{ t('kg.object.cqsHit') }} <span class="dw-pill">{{ relatedCQs.length }}</span></h4>
                    <div v-for="c in relatedCQs" :key="c.id" class="dw-rowitem" style="align-items: flex-start">
                        <t-tag size="small" :theme="cqTheme(c.status)" variant="light">{{ cqLabel(c.status) }}</t-tag>
                        <div class="ow-cqmain">
                            <div>{{ c.question }}</div>
                            <div v-if="c.trace?.length" class="ow-trace">
                                <t-tag v-for="(h, i) in c.trace" :key="i" size="small" variant="outline">{{ h.kind }}:{{ h.name }}</t-tag>
                            </div>
                        </div>
                    </div>
                    <p v-if="!relatedCQs.length" class="dw-hint">{{ t('kg.object.noCqs') }}</p>
                    <div class="ow-gotorow">
                        <t-button size="small" variant="text" @click="$emit('gotoTab', 'cqs')">{{ t('kg.object.gotoCqs') }} →</t-button>
                    </div>
                </template>
            </div>
        </div>

        <!-- 属性编辑 -->
        <t-dialog v-model:visible="attrVisible" :header="attrForm.id ? t('kg.common.edit') : t('kg.object.attr')" width="520px"
            @confirm="saveAttr">
            <t-form label-width="88px">
                <t-form-item :label="t('kg.object.attr')"><t-input v-model="attrForm.name" /></t-form-item>
                <t-form-item :label="t('kg.object.attrType')">
                    <t-select v-model="attrForm.type">
                        <t-option v-for="x in ['string', 'decimal', 'integer', 'date', 'boolean', 'enum']" :key="x" :value="x" :label="x" />
                    </t-select>
                </t-form-item>
                <t-form-item :label="t('kg.object.required')"><t-switch v-model="attrForm.required" /></t-form-item>
                <t-form-item :label="t('kg.object.bind')">
                    <div class="ow-bind">
                        <t-input v-model="attrForm.bind" readonly />
                        <t-button :disabled="!canEdit" @click="pickerVisible = true">{{ t('kg.object.bindBtn') }}</t-button>
                    </div>
                </t-form-item>
                <t-form-item v-if="attrForm.type === 'enum'" :label="t('kg.dw.vocab')">
                    <t-select v-model="attrForm.vocabId" clearable>
                        <t-option v-for="v in vocabularies" :key="v.vocabulary.id" :value="v.vocabulary.id" :label="v.vocabulary.name" />
                    </t-select>
                </t-form-item>
                <t-form-item :label="t('kg.object.note')"><t-input v-model="attrForm.note" /></t-form-item>
            </t-form>
        </t-dialog>

        <!-- 口径卡编辑 -->
        <t-dialog v-model:visible="metricVisible" :header="t('kg.object.metrics')" width="480px" @confirm="saveMetric">
            <t-form label-width="88px">
                <t-form-item :label="t('kg.object.metricName')"><t-input v-model="metricForm.name" /></t-form-item>
                <t-form-item :label="t('kg.object.expr')"><t-input v-model="metricForm.expr" /></t-form-item>
                <t-form-item :label="t('kg.object.window')"><t-input v-model="metricForm.window" /></t-form-item>
            </t-form>
        </t-dialog>

        <FieldPicker v-model:visible="pickerVisible" :initial-bind="attrForm.bind" @bind="onBind" />
    </div>
</template>

<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { MessagePlugin } from 'tdesign-vue-next'
import FieldPicker from './FieldPicker.vue'
import {
    createAttribute, createMetric, deleteAction, deleteAttribute, deleteMetric, deleteObject,
    getObject, listActions, listCQs, listShapes, listVocabularies, updateAttribute,
    type Action, type Attribute, type CQ, type Metric, type ObjectDetail,
    type Relation, type Shape, type VocabularyWithTerms,
} from '../api'
import * as api from '../api'

const props = defineProps<{ objectId: string; canEdit: boolean; objectNames: Record<string, string>; domainName: string; refreshKey: number }>()
const emit = defineEmits<{
    (e: 'reload'): void
    (e: 'edit'): void
    (e: 'deleted'): void
    (e: 'gotoTab', tab: string): void
    (e: 'createRelation', fromObjectId: string): void
    (e: 'editRelation', r: Relation): void
    (e: 'deleteRelation', r: Relation): void
    (e: 'createAction', targetObjectId: string): void
    (e: 'editAction', a: Action): void
}>()
const { t } = useI18n()

const tab = ref('model')
const detail = ref<ObjectDetail | null>(null)
const shapes = ref<Shape[]>([])
const cqs = ref<CQ[]>([])
const vocabularies = ref<VocabularyWithTerms[]>([])

const pickerVisible = ref(false)
const attrVisible = ref(false)
const metricVisible = ref(false)
const attrForm = reactive<Partial<Attribute>>({})
const metricForm = reactive<Partial<Metric>>({})

const objName = (id: string) => props.objectNames[id] || id
const parentName = computed(() => (detail.value?.parentId ? objName(detail.value.parentId) : ''))
const outRels = computed(() => (detail.value?.relations || []).filter((r) => r.fromObjectId === detail.value?.id))
const inRels = computed(() => (detail.value?.relations || []).filter((r) => r.toObjectId === detail.value?.id))
const relatedCQs = computed(() => cqs.value.filter((c) => JSON.stringify(c.trace).includes(detail.value?.name || '___')))
const actions = computed(() => actionsAll.value.filter((a) => a.targetObjectId === detail.value?.id))
const actionsAll = ref<Action[]>([])
const innerTabs = computed(() => [
    { key: 'model', label: `${t('kg.object.model')}（${t('kg.gx.attrs')} ${detail.value?.attributes.length ?? 0}）` },
    { key: 'rel', label: `${t('kg.dw.relations')} ${outRels.value.length + inRels.value.length}（${t('kg.object.outShort')}${outRels.value.length} · ${t('kg.object.inShort')}${inRels.value.length}）` },
    { key: 'act', label: `${t('kg.dw.actions')} ${actions.value.length}` },
    { key: 'gov', label: `${t('kg.object.govTab')} ${shapes.value.length + relatedCQs.value.length}` },
])
const attrCols = [
    { colKey: 'name', title: () => t('kg.object.attr'), width: 130, cell: 'name' },
    { colKey: 'type', title: () => t('kg.object.attrType'), width: 80 },
    { colKey: 'required', title: () => t('kg.object.required'), width: 76, cell: 'req' },
    { colKey: 'bind', title: () => t('kg.object.bind'), cell: 'bind' },
    { colKey: 'mask', title: () => t('kg.object.mask'), width: 86, cell: 'mask' },
    { colKey: 'note', title: () => t('kg.object.note') },
    { colKey: 'op', title: () => t('kg.common.actions'), width: 130, cell: 'op' },
]
const actCols = [
    { colKey: 'name', title: () => t('kg.action.create'), cell: 'name' },
    { colKey: 'binding', title: () => t('kg.action.binding'), width: 120, cell: 'binding' },
    { colKey: 'contract', title: () => t('kg.action.params') + ' / ' + t('kg.action.conds'), width: 170, cell: 'contract' },
    { colKey: 'targetObjectId', title: () => t('kg.action.target'), width: 110, cell: (_h: unknown, { row }: any) => objName(row.targetObjectId) },
    { colKey: 'risk', title: () => t('kg.action.risk'), width: 80, cell: 'risk' },
    { colKey: 'op', title: () => t('kg.common.actions'), width: 130, cell: 'op' },
]

async function load() {
    if (!props.objectId) return
    detail.value = await getObject(props.objectId)
    const domainId = detail.value.domainId
    const [sh, cq, vb, acts] = await Promise.all([
        listShapes(domainId), listCQs(domainId), listVocabularies(domainId), listActions(domainId),
    ])
    shapes.value = (sh || []).filter((s: Shape) => s.targetObjectId === props.objectId)
    cqs.value = cq || []
    vocabularies.value = vb || []
    actionsAll.value = acts || []
}
watch(() => [props.objectId, props.refreshKey], () => load(), { immediate: true })

function maskLabel(m: string) {
    return m === 'mask' ? '🙈 ' + t('kg.object.maskMask') : m === 'hash' ? '🙈 ' + t('kg.object.maskHash') : t('kg.object.maskNone')
}

async function cycleMask(row: Attribute) {
    const order = ['', 'mask', 'hash']
    row.mask = order[(order.indexOf(row.mask || '') + 1) % 3] as Attribute['mask']
    await updateAttribute(row.id, row)
    emit('reload')
}

function openAttr(row?: Attribute) {
    Object.assign(attrForm, row || { objectId: props.objectId, type: 'string', required: false, bind: '', mask: '', vocabId: '', note: '' })
    attrVisible.value = true
}

function openBind(row: Attribute) {
    openAttr(row)
    pickerVisible.value = true
}

function onBind(v: string) {
    attrForm.bind = v
}

async function saveAttr() {
    if (!attrForm.name) return
    if (attrForm.id) {
        await updateAttribute(attrForm.id, attrForm)
    } else {
        await createAttribute(attrForm)
    }
    attrVisible.value = false
    await load()
    emit('reload')
    MessagePlugin.success(t('kg.common.save'))
}

async function removeAttr(row: Attribute) {
    await deleteAttribute(row.id)
    await load()
    emit('reload')
}

function openMetric() {
    Object.assign(metricForm, { objectId: props.objectId, name: '', expr: '', window: '' })
    metricVisible.value = true
}

async function saveMetric() {
    await createMetric(metricForm)
    metricVisible.value = false
    await load()
}

async function removeMetric(m: Metric) {
    await deleteMetric(m.id)
    await load()
}

async function removeAction(a: Action) {
    await deleteAction(a.id)
    await load()
    emit('reload')
}

async function removeSelf() {
    await deleteObject(props.objectId)
    MessagePlugin.success(t('kg.common.delete'))
    emit('deleted')
    emit('reload')
}

// 行动执行历史(批次B:行动详情内嵌)
const runDrawer = ref(false)
const runTarget = ref<Action | null>(null)
const runRows = ref<api.ActionRun[]>([])
const runLoading = ref(false)
const runCols = [
    { colKey: 'status', title: () => t('kg.gov.runStatus'), width: 90, cell: 'status' },
    { colKey: 'requestedBy', title: () => t('kg.gov.runBy'), width: 110 },
    { colKey: 'createdAt', title: () => t('kg.gov.runTime'), width: 150, cell: (_h: unknown, { row }: any) => (row.createdAt || '').replace('T', ' ').slice(0, 16) },
    { colKey: 'result', title: () => t('kg.gov.runResult'), cell: 'result' },
]
async function openRunHistory(a: Action) {
    runTarget.value = a
    runDrawer.value = true
    runLoading.value = true
    try {
        runRows.value = await api.listActionRuns('', a.id)
    } finally {
        runLoading.value = false
    }
}
function runStatusLabel(s: string) {
    const map: Record<string, string> = { pending: t('kg.gov.runPending'), approved: t('kg.gov.runApproved'), rejected: t('kg.gov.runRejected'), success: t('kg.gov.runSuccess'), failed: t('kg.gov.runFailed') }
    return map[s] || s
}
function runResultText(run: api.ActionRun) {
    const r = run.result || {}
    const bits: string[] = []
    if (r.detail) bits.push(String(r.detail))
    if (r.httpStatus) bits.push(`HTTP ${r.httpStatus}`)
    return bits.join(' · ') || '—'
}

function riskLabel(r: string) {
    return r === 'high' ? '高' : r === 'mid' ? '中' : '低'
}
function bindingLabel(b?: string) {
    if (b === 'api') return t('kg.action.bindingAPI')
    if (b === 'mcp') return t('kg.action.bindingMCP')
    return t('kg.action.bindingRules')
}
// 契约摘要:N 参数 · 前置条件逐条「属性 操作符 值」
function contractText(a: api.Action) {
    const params = Array.isArray(a.paramsSchema) ? (a.paramsSchema as unknown[]).length : 0
    const conds = (a.conditions || []).map((c) => {
        const op = c.op === 'eq' ? '=' : c.op === 'ne' ? '≠' : c.op === 'gt' ? '>' : c.op === 'lt' ? '<' : '非空'
        return c.op === 'notEmpty' ? `${c.propertyName} ${op}` : `${c.propertyName} ${op} ${c.value}`
    })
    const parts = [`${t('kg.action.paramN', { n: params })}`]
    if (conds.length) parts.push(conds.join('；'))
    return parts.join(' · ')
}
function cqLabel(s: string) {
    return s === 'ok' ? t('kg.cq.ok') : s === 'part' ? t('kg.cq.part') : t('kg.cq.no')
}
function cqTheme(s: string) {
    return s === 'ok' ? 'success' : s === 'part' ? 'warning' : 'danger'
}
function shortVal(v: unknown) {
    const s = JSON.stringify(v)
    return s.length > 40 ? s.slice(0, 40) + '…' : s
}

defineExpose({ reload: load })
</script>

<style lang="less" scoped>
.ow {
    margin-top: 12px;
}

.ow-title {
    flex-wrap: wrap;
    row-gap: 4px;
}

.ow-name {
    font-size: 17px;
    font-weight: 600;
}

.ow-hd {
    display: flex;
    align-items: center;
    gap: 10px;
}

.ow-ops {
    margin-left: auto;
    display: flex;
    gap: 6px;
    flex-shrink: 0;
}

.ow-alias {
    font-size: 12px;
    color: var(--td-text-color-secondary);
    font-weight: 400;
    flex-shrink: 0;
}

.ow-iri {
    font-size: 12px;
    background: var(--td-bg-color-secondarycontainer, transparent);
    padding: 1px 6px;
    border-radius: 4px;
}

/* 内页签 chip(原型 wb-tab) */
.ow-tabs {
    display: flex;
    gap: 4px;
    padding: 6px 10px;
    border-bottom: 1px solid var(--td-component-stroke);
    flex-wrap: wrap;
}

.ow-tab {
    height: 28px;
    padding: 0 12px;
    border: none;
    background: transparent;
    border-radius: 14px;
    font-size: 13px;
    color: var(--td-text-color-secondary);
    cursor: pointer;

    &:hover {
        color: var(--td-brand-color);
    }

    &.on {
        background: var(--td-brand-color);
        color: #fff;
        font-weight: 500;
    }
}

.ow-tabbody {
    padding: 12px 14px;
}

.ow-tiprow {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 10px;
    flex-wrap: wrap;
    margin-bottom: 8px;
}

.ow-muted {
    color: var(--td-text-color-secondary);
    font-size: 12px;
}

.ow-unbound {
    color: var(--td-warning-color);
    font-size: 12px;
}

.ow-bindcode {
    font-size: 12px;
    cursor: pointer;
    text-decoration: underline dotted;
}

.ow-masklink {
    cursor: pointer;
    font-size: 12px;

    &:hover {
        color: var(--td-brand-color);
    }
}

.ow-flow {
    font-size: 13px;
}

.ow-gotorow {
    display: flex;
    justify-content: flex-end;
    margin-top: 4px;
}

.ow-cqmain {
    flex: 1;

    > div:first-child {
        font-size: 13px;
    }
}

.ow-trace {
    display: flex;
    gap: 4px;
    flex-wrap: wrap;
    margin-top: 4px;
}

.ow-bind {
    display: flex;
    gap: 8px;
    width: 100%;
}

.ow-contract {
    font-size: 12px;
    color: var(--td-text-color-secondary, #666);
}
.ow-run-result {
    font-size: 12px;
    color: var(--td-text-color-secondary, #666);
}
</style>
