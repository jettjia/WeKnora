<template>
    <!-- 对象工作台(域工作台「对象」页签的下钻详情,四 Tab,§5.3.0b) -->
    <t-dialog :visible="visible" width="860px" :footer="false" :close-on-overlay-click="false" @close="close">
        <template #header>
            <div class="ow-head">
                <span class="ow-name">{{ detail?.name }}</span>
                <t-tag v-if="detail" :theme="detail.status === 'published' ? 'success' : 'warning'" variant="light" size="small">
                    {{ detail.status === 'published' ? t('kg.common.published') : t('kg.common.draft') }}
                </t-tag>
                <t-tag v-if="!canEdit" theme="danger" variant="light" size="small">{{ t('kg.common.readonlyTip') }}</t-tag>
            </div>
        </template>

        <div v-if="detail" class="ow-body">
            <t-tabs v-model="tab">
                <!-- 模型(属性) -->
                <t-tab-panel value="model" :label="t('kg.object.model')">
                    <div class="ow-toolbar">
                        <t-button size="small" :disabled="!canEdit" @click="openAttr()">{{ t('kg.object.attr') }} +</t-button>
                    </div>
                    <t-table row-key="id" size="small" :data="detail.attributes" :columns="attrCols" :max-height="320">
                        <template #bind="{ row }">
                            <t-link theme="primary" hover="underline" @click="openBind(row)">{{ row.bind || '—' }}</t-link>
                        </template>
                        <template #mask="{ row }">
                            <t-button variant="text" size="small" :disabled="!canEdit" @click="cycleMask(row)">
                                {{ maskLabel(row.mask) }}
                            </t-button>
                        </template>
                        <template #op="{ row }">
                            <t-button variant="text" size="small" :disabled="!canEdit" @click="openAttr(row)">{{ t('kg.common.edit') }}</t-button>
                            <t-popconfirm :content="t('kg.common.delete') + '?'" @confirm="removeAttr(row)">
                                <t-button variant="text" theme="danger" size="small" :disabled="!canEdit">{{ t('kg.common.delete') }}</t-button>
                            </t-popconfirm>
                        </template>
                    </t-table>

                    <div class="ow-metrics">
                        <div class="ow-metrics-head">
                            <span>{{ t('kg.object.metrics') }}</span>
                            <t-button size="small" variant="text" :disabled="!canEdit" @click="openMetric">＋</t-button>
                        </div>
                        <div v-for="m in detail.metrics" :key="m.id" class="ow-metric">
                            <b>{{ m.name }}</b>
                            <code>{{ m.expr }}</code>
                            <span>{{ m.window }}</span>
                            <t-button variant="text" theme="danger" size="small" :disabled="!canEdit" @click="removeMetric(m)">×</t-button>
                        </div>
                        <p v-if="!detail.metrics.length" class="ow-empty">{{ t('kg.common.empty') }}</p>
                    </div>
                </t-tab-panel>

                <!-- 关系出入 -->
                <t-tab-panel value="rel" :label="t('kg.object.relOut')">
                    <h4 class="ow-sub">{{ t('kg.object.relOutLabel') }}</h4>
                    <t-table row-key="id" size="small" :data="outRels" :columns="relCols" :max-height="180">
                        <template #op="{ row }">
                            <t-button variant="text" size="small" :disabled="!canEdit" @click="$emit('editRelation', row)">{{ t('kg.common.edit') }}</t-button>
                        </template>
                    </t-table>
                    <h4 class="ow-sub">{{ t('kg.object.relInLabel') }}</h4>
                    <t-table row-key="id" size="small" :data="inRels" :columns="relCols" :max-height="180">
                        <template #op="{ row }">
                            <t-button variant="text" size="small" :disabled="!canEdit" @click="$emit('editRelation', row)">{{ t('kg.common.edit') }}</t-button>
                        </template>
                    </t-table>
                    <t-button class="ow-rel-add" size="small" :disabled="!canEdit" @click="$emit('createRelation', detail.id)">
                        ＋ {{ t('kg.rel.create') }}（{{ detail.name }}）
                    </t-button>
                </t-tab-panel>

                <!-- 行动 -->
                <t-tab-panel value="act" :label="t('kg.object.actTab')">
                    <t-button size="small" :disabled="!canEdit" @click="$emit('createAction', detail.id)">
                        ＋ {{ t('kg.action.create') }}（{{ detail.name }}）
                    </t-button>
                    <t-table row-key="id" size="small" class="ow-acts" :data="actions" :columns="actCols" :max-height="300">
                        <template #op="{ row }">
                            <t-button variant="text" size="small" :disabled="!canEdit" @click="$emit('editAction', row)">{{ t('kg.common.edit') }}</t-button>
                            <t-button variant="text" theme="danger" size="small" :disabled="!canEdit" @click="removeAction(row)">{{ t('kg.common.delete') }}</t-button>
                        </template>
                    </t-table>
                </t-tab-panel>

                <!-- 约束·问题 -->
                <t-tab-panel value="gov" :label="t('kg.object.gov')">
                    <h4 class="ow-sub">SHACL</h4>
                    <div v-for="s in shapes" :key="s.id" class="ow-shape">
                        <b>{{ t('kg.shape.n') }} {{ s.constraints.length }}</b>
                        <span v-for="c in s.constraints" :key="c.type + JSON.stringify(c.value)" class="ow-chip">{{ c.type }}: {{ shortVal(c.value) }}</span>
                    </div>
                    <p v-if="!shapes.length" class="ow-empty">{{ t('kg.common.empty') }}</p>
                    <h4 class="ow-sub">{{ t('kg.dw.cqs') }}</h4>
                    <div v-for="c in relatedCQs" :key="c.id" class="ow-cq">
                        <t-tag size="small" :theme="cqTheme(c.status)">{{ cqLabel(c.status) }}</t-tag>
                        <span>{{ c.question }}</span>
                    </div>
                    <p v-if="!relatedCQs.length" class="ow-empty">{{ t('kg.common.empty') }}</p>
                </t-tab-panel>
            </t-tabs>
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
    </t-dialog>
</template>

<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { MessagePlugin } from 'tdesign-vue-next'
import FieldPicker from './FieldPicker.vue'
import {
    createAttribute, createMetric, deleteAction, deleteAttribute, deleteMetric,
    getObject, listActions, listCQs, listShapes, listVocabularies, updateAttribute,
    type Action, type Attribute, type CQ, type Metric, type ObjectDetail,
    type Relation, type Shape, type VocabularyWithTerms,
} from '../api'

const props = defineProps<{ visible: boolean; objectId: string; canEdit: boolean; objectNames: Record<string, string> }>()
const emit = defineEmits<{
    (e: 'update:visible', v: boolean): void
    (e: 'reload'): void
    (e: 'createRelation', fromObjectId: string): void
    (e: 'editRelation', r: Relation): void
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

const outRels = computed(() => (detail.value?.relations || []).filter((r) => r.fromObjectId === detail.value?.id))
const inRels = computed(() => (detail.value?.relations || []).filter((r) => r.toObjectId === detail.value?.id))
const relatedCQs = computed(() => cqs.value.filter((c) => JSON.stringify(c.trace).includes(detail.value?.name || '___')))
const actions = computed(() => actionsAll.value.filter((a) => a.targetObjectId === detail.value?.id))
const actionsAll = ref<Action[]>([])
const actCols = [
    { colKey: 'name', title: () => t('kg.common.name') },
    { colKey: 'risk', title: () => t('kg.action.risk'), width: 80 },
    { colKey: 'op', title: () => t('kg.common.actions'), width: 140 },
]
const attrCols = [
    { colKey: 'name', title: () => t('kg.object.attr'), width: 120 },
    { colKey: 'type', title: () => t('kg.object.attrType'), width: 80 },
    { colKey: 'required', title: () => t('kg.object.required'), width: 70, cell: (_h: unknown, { row }: any) => (row.required ? '✓' : '') },
    { colKey: 'bind', title: () => t('kg.object.bind'), cell: 'bind' },
    { colKey: 'mask', title: () => t('kg.object.mask'), width: 80, cell: 'mask' },
    { colKey: 'op', title: () => t('kg.common.actions'), width: 130, cell: 'op' },
]
const relCols = [
    { colKey: 'name', title: () => t('kg.common.name'), width: 110 },
    { colKey: 'cardinality', title: () => t('kg.rel.card'), width: 70 },
    { colKey: 'viaType', title: () => t('kg.rel.via'), width: 90 },
    { colKey: 'op', title: () => t('kg.common.actions'), width: 80, cell: 'op' },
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

watch(() => [props.visible, props.objectId], ([v]) => { if (v) load() })

function close() {
    emit('update:visible', false)
}

function maskLabel(m: string) {
    return m === 'mask' ? t('kg.object.maskMask') : m === 'hash' ? t('kg.object.maskHash') : t('kg.object.maskNone')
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
.ow-head {
    display: flex;
    align-items: center;
    gap: 8px;
}

.ow-name {
    font-size: var(--app-text-lg, 18px);
    font-weight: 600;
}

.ow-toolbar {
    margin-bottom: 8px;
}

.ow-sub {
    margin: 14px 0 6px;
    font-size: 13px;
    color: var(--td-text-color-secondary);
    font-weight: 500;
}

.ow-empty {
    color: var(--td-text-color-secondary);
    font-size: 12px;
}

.ow-metrics {
    margin-top: 16px;

    &-head {
        display: flex;
        align-items: center;
        justify-content: space-between;
        font-weight: 600;
        font-size: 13px;
    }
}

.ow-metric {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 4px 0;
    font-size: 13px;

    code {
        background: var(--td-bg-color-secondarycontainer, #f3f3f3);
        padding: 1px 6px;
        border-radius: 4px;
    }
}

.ow-rel-add {
    margin-top: 8px;
}

.ow-shape {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
    align-items: center;
    margin-bottom: 8px;
    font-size: 12px;
}

.ow-chip {
    background: color-mix(in srgb, var(--app-accent-purple) 10%, transparent);
    color: var(--app-accent-purple);
    border-radius: 4px;
    padding: 2px 8px;
}

.ow-cq {
    display: flex;
    align-items: center;
    gap: 8px;
    margin-bottom: 6px;
    font-size: 13px;
}

.ow-bind {
    display: flex;
    gap: 8px;
    width: 100%;
}
</style>
