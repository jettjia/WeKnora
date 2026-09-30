<template>
    <div>
        <div class="gv-headrow">
            <h2>{{ t('kg.nav.governance') }}</h2>
        </div>
        <t-tabs v-model="tab">
            <!-- 校验报告 -->
            <t-tab-panel value="report" :label="t('kg.gov.report')">
                <div class="gv-toolbar">
                    <t-select v-model="reportDomain" style="width: 200px" clearable>
                        <t-option v-for="d in domains" :key="d.id" :value="d.id" :label="d.name" />
                    </t-select>
                    <t-button size="small" :disabled="!reportDomain" @click="validateSelected">{{ t('kg.gov.rerun') }}</t-button>
                </div>
                <div v-for="r in reports" :key="r.domainId" class="gv-report">
                    <b>{{ r.domainName }}</b>
                    <t-tag :theme="r.conforms ? 'success' : 'danger'" variant="light" size="small">
                        {{ r.conforms ? t('kg.shape.conforms') : t('kg.shape.notConforms') }}
                    </t-tag>
                    <span v-if="r.message" class="gv-reason">{{ r.message }}</span>
                </div>
                <p v-if="!reports.length" class="gv-empty">{{ t('kg.common.empty') }}</p>
            </t-tab-panel>

            <!-- 脱敏与权限:已设置清单 + 启发式候选(步骤④,一键应用三态) -->
            <t-tab-panel value="mask" :label="t('kg.gov.mask')">
                <div class="gv-subhead">
                    <b>{{ t('kg.gov.maskSet') }}</b>
                </div>
                <t-table row-key="id" size="small" :data="maskedAttrs" :columns="[
                    { colKey: 'name', title: () => t('kg.object.attr') },
                    { colKey: 'mask', title: () => t('kg.object.mask'), width: 100, cell: (_h: unknown, { row }: any) => maskLabel(row.mask) },
                    { colKey: 'bind', title: () => t('kg.object.bind') },
                ]" />
                <p v-if="!maskedAttrs.length" class="gv-empty">{{ t('kg.common.empty') }}</p>

                <div class="gv-subhead">
                    <b>{{ t('kg.gov.maskCands') }}</b>
                    <t-button size="small" variant="outline" :loading="maskLoading" @click="loadMaskCandidates">{{ t('kg.gov.rescan') }}</t-button>
                </div>
                <t-table row-key="attrId" size="small" :data="maskCandidates" :columns="maskCandCols">
                    <template #suggest="{ row }">
                        <t-tag size="small" variant="light" :theme="row.suggest === 'hash' ? 'danger' : 'warning'">
                            {{ row.suggest === 'hash' ? t('kg.object.maskHash') : t('kg.object.maskMask') }}
                        </t-tag>
                    </template>
                    <template #apply="{ row }">
                        <t-dropdown :options="[
                            { content: t('kg.object.maskMask'), value: 'mask' },
                            { content: t('kg.object.maskHash'), value: 'hash' },
                            { content: t('kg.object.maskNone'), value: '' },
                        ]" trigger="click" @click="(item: any) => applyMask(row, item.value)">
                            <t-button size="small" variant="outline">{{ t('kg.gov.applyMask') }}</t-button>
                        </t-dropdown>
                    </template>
                </t-table>
                <p v-if="!maskCandidates.length && !maskLoading" class="gv-empty">{{ t('kg.gov.noMaskCands') }}</p>
            </t-tab-panel>

            <!-- 对齐与合并:候选清单 + 合并执行 -->
            <t-tab-panel value="align">
                <template #label>
                    {{ t('kg.gov.align') }}
                    <t-badge v-if="alignments.length" :count="alignments.length" size="small" />
                </template>
                <t-button size="small" variant="outline" class="gv-rescan" :loading="alignLoading" @click="loadAlignments">{{ t('kg.gov.rescan') }}</t-button>
                <t-table row-key="mergeId" size="small" :data="alignments" :columns="alignCols">
                    <template #kind="{ row }">
                        <t-tag size="small" variant="light" :theme="row.kind === '重名' ? 'danger' : row.kind === '同源绑定' ? 'warning' : 'primary'">{{ row.kind }}</t-tag>
                    </template>
                    <template #merge="{ row }">
                        <t-popconfirm :content="t('kg.gov.mergeConfirm', { keep: row.keepName, merge: row.mergeName })" width="320"
                            @confirm="doMerge(row)">
                            <t-button size="small" theme="warning" variant="outline">{{ t('kg.gov.merge') }}</t-button>
                        </t-popconfirm>
                    </template>
                </t-table>
                <p v-if="!alignments.length && !alignLoading" class="gv-empty">{{ t('kg.gov.noAlign') }}</p>
            </t-tab-panel>

            <!-- 审计与决策 -->
            <t-tab-panel value="audit" :label="t('kg.gov.audit')">
                <t-table row-key="id" size="small" :data="audits" :columns="auditCols">
                    <template #detail="{ row }">
                        <t-button variant="text" size="small" @click="showAudit(row)">{{ t('kg.gov.detail') }}</t-button>
                    </template>
                </t-table>
            </t-tab-panel>

            <!-- 知识缺口:六类发现 + 直达 -->
            <t-tab-panel value="gap">
                <template #label>
                    {{ t('kg.gov.gap') }}
                    <t-badge v-if="gapCount" :count="gapCount" size="small" />
                </template>
                <t-button size="small" variant="outline" class="gv-rescan" :loading="gapLoading" @click="loadGaps">{{ t('kg.gov.rescan') }}</t-button>
                <div class="gv-gaplist">
                    <div v-for="(g, i) in gaps" :key="i" class="gv-gap" :class="`is-${g.severity}`">
                        <t-tag size="small" variant="light" :theme="g.severity === 'high' ? 'danger' : g.severity === 'mid' ? 'warning' : 'default'">
                            {{ g.severity === 'high' ? t('kg.gov.sevHigh') : g.severity === 'mid' ? t('kg.gov.sevMid') : t('kg.gov.sevLow') }}
                        </t-tag>
                        <div class="gv-gap__body">
                            <b>{{ g.kind }}</b>
                            <span class="gv-gap__title">{{ g.title }}</span>
                            <span class="gv-gap__sug">{{ g.suggestion }} · {{ g.domainName }}</span>
                        </div>
                        <t-button size="small" variant="text" @click="jumpTo(g)">{{ t('kg.gov.goto') }}</t-button>
                    </div>
                </div>
                <p v-if="!gaps.length && !gapLoading" class="gv-empty">{{ t('kg.gov.noGaps') }}</p>
            </t-tab-panel>
        </t-tabs>

        <t-dialog v-model:visible="auditVisible" :header="t('kg.gov.detail')" width="560px" :footer="false">
            <pre class="gv-json">{{ auditDetailText }}</pre>
        </t-dialog>
    </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { MessagePlugin } from 'tdesign-vue-next'
import * as api from '../api'
import type { AlignmentCandidate, AuditEntry, DomainView, Gap, MaskCandidate } from '../api'

const emit = defineEmits<{ (e: 'jump', payload: { domainId: string; tab: string }): void }>()

const { t } = useI18n()
const tab = ref('report')
const domains = ref<DomainView[]>([])
const reportDomain = ref('')
const reports = ref<{ domainId: string; domainName: string; conforms: boolean; message?: string }[]>([])
const audits = ref<AuditEntry[]>([])
const auditVisible = ref(false)
const auditDetailText = ref('')

const alignments = ref<AlignmentCandidate[]>([])
const alignLoading = ref(false)
const gaps = ref<Gap[]>([])
const gapLoading = ref(false)
const maskCandidates = ref<MaskCandidate[]>([])
const maskLoading = ref(false)

const maskedAttrs = computed(() => masked.value)
const masked = ref<{ id: string; name: string; mask: string; bind: string }[]>([])
const gapCount = computed(() => gaps.value.filter((g) => g.severity !== 'low').length)

const auditCols = [
    { colKey: 'createdAt', title: () => t('kg.gov.time'), width: 170, cell: (_h: unknown, { row }: any) => new Date(row.createdAt).toLocaleString() },
    { colKey: 'action', title: () => t('kg.gov.action'), width: 170 },
    { colKey: 'target', title: () => t('kg.gov.target') },
    { colKey: 'userId', title: () => t('kg.gov.user'), width: 120 },
    { colKey: 'detail', title: '', width: 90, cell: 'detail' },
]

const alignCols = [
    { colKey: 'domainName', title: () => t('kg.nav.domains'), width: 110 },
    { colKey: 'kind', title: () => t('kg.gov.alignKind'), width: 96, cell: 'kind' },
    { colKey: 'keepName', title: () => t('kg.gov.alignKeep'), width: 130 },
    { colKey: 'mergeName', title: () => t('kg.gov.alignMerge'), width: 130 },
    { colKey: 'reason', title: () => t('kg.gov.alignReason') },
    { colKey: 'merge', title: '', width: 110, cell: 'merge' },
]

const maskCandCols = [
    { colKey: 'objectName', title: () => t('kg.dw.objects'), width: 120 },
    { colKey: 'attrName', title: () => t('kg.object.attr'), width: 140 },
    { colKey: 'bind', title: () => t('kg.object.bind') },
    { colKey: 'reason', title: () => t('kg.gov.alignReason'), width: 180 },
    { colKey: 'suggest', title: () => t('kg.gov.suggest'), width: 90, cell: 'suggest' },
    { colKey: 'apply', title: '', width: 120, cell: 'apply' },
]

async function load() {
    domains.value = (await api.listDomains()) || []
    audits.value = (await api.listAudit()) || []
    loadAlignments()
    loadGaps()
    loadMaskCandidates()
}

onMounted(load)

async function loadAlignments() {
    alignLoading.value = true
    try {
        alignments.value = (await api.listAlignments()).candidates || []
    } finally {
        alignLoading.value = false
    }
}

async function loadGaps() {
    gapLoading.value = true
    try {
        gaps.value = (await api.listGaps()).gaps || []
    } finally {
        gapLoading.value = false
    }
}

async function loadMaskCandidates() {
    maskLoading.value = true
    try {
        maskCandidates.value = (await api.listMaskCandidates()).candidates || []
    } finally {
        maskLoading.value = false
    }
}

async function doMerge(row: AlignmentCandidate) {
    await api.mergeObjects(row.keepId, row.mergeId)
    MessagePlugin.success(t('kg.gov.merged', { keep: row.keepName, merge: row.mergeName }))
    await loadAlignments()
}

async function applyMask(row: MaskCandidate, mask: string) {
    await api.setAttrMask(row.attrId, mask as '' | 'mask' | 'hash')
    MessagePlugin.success(t('kg.gov.maskApplied', { name: `${row.objectName}.${row.attrName}` }))
    await loadMaskCandidates()
}

// 缺口直达:切到域工作台对应页签(mask 类跳对象页签)
function jumpTo(g: Gap) {
    emit('jump', { domainId: g.domainId, tab: g.goTo === 'mask' ? 'mask' : g.goTo })
}

async function validateSelected() {
    if (!reportDomain.value) return
    const r = await api.validateDomain(reportDomain.value)
    const d = domains.value.find((x) => x.id === reportDomain.value)
    const existing = reports.value.findIndex((x) => x.domainId === reportDomain.value)
    const entry = { domainId: reportDomain.value, domainName: d?.name || reportDomain.value, conforms: r.conforms, message: r.message }
    if (existing >= 0) reports.value.splice(existing, 1, entry)
    else reports.value.push(entry)
    // 顺带拉取该域的脱敏清单
    const objs = (await api.listObjects(reportDomain.value)) || []
    const rows: { id: string; name: string; mask: string; bind: string }[] = []
    for (const o of objs) {
        const detail = await api.getObject(o.id)
        for (const a of detail.attributes || []) {
            if (a.mask) rows.push({ id: a.id, name: `${o.name}.${a.name}`, mask: a.mask, bind: a.bind })
        }
    }
    masked.value = rows
}

function maskLabel(m: string) {
    return m === 'mask' ? t('kg.object.maskMask') : m === 'hash' ? t('kg.object.maskHash') : t('kg.object.maskNone')
}

function showAudit(row: AuditEntry) {
    auditDetailText.value = JSON.stringify({ ...row, detail: row.detail }, null, 2)
    auditVisible.value = true
}
</script>

<style lang="less" scoped>
.gv-headrow h2 {
    margin: 0 0 12px;
    font-size: var(--app-text-2xl, 20px);
    font-weight: 600;
}

.gv-toolbar {
    display: flex;
    gap: 8px;
    margin-bottom: 12px;
}

.gv-subhead {
    display: flex;
    align-items: center;
    gap: 10px;
    margin: 14px 0 8px;
    font-size: 13px;
}

.gv-rescan {
    margin-bottom: 10px;
}

.gv-report {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 8px 0;
    border-bottom: 1px solid var(--td-component-stroke);
    font-size: 13px;
}

.gv-reason {
    color: var(--td-text-color-secondary);
    font-size: 12px;
}

.gv-empty {
    color: var(--td-text-color-secondary);
    font-size: 13px;
}

.gv-gaplist {
    display: flex;
    flex-direction: column;
    gap: 8px;
}

.gv-gap {
    display: flex;
    align-items: center;
    gap: 12px;
    padding: 10px 12px;
    border: 1px solid var(--td-component-stroke);
    border-radius: 8px;
    background: var(--td-bg-color-container);

    &.is-high {
        border-left: 3px solid var(--td-error-color);
    }

    &.is-mid {
        border-left: 3px solid var(--td-warning-color);
    }

    &.is-low {
        border-left: 3px solid var(--td-component-stroke);
    }

    &__body {
        flex: 1;
        display: flex;
        flex-direction: column;
        gap: 2px;
        font-size: 13px;

        b {
            font-size: 13px;
        }
    }

    &__title {
        color: var(--td-text-color-primary);
    }

    &__sug {
        color: var(--td-text-color-secondary);
        font-size: 12px;
    }
}

.gv-json {
    max-height: 420px;
    overflow: auto;
    font-size: 12px;
    background: var(--td-bg-color-secondarycontainer, #f6f6f6);
    padding: 12px;
    border-radius: 8px;
    white-space: pre-wrap;
}
</style>
