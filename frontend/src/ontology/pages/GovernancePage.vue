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
                </div>
                <p v-if="!reports.length" class="gv-empty">{{ t('kg.common.empty') }}</p>
            </t-tab-panel>

            <!-- 脱敏与权限:属性级 mask 清单(出口统一执行) -->
            <t-tab-panel value="mask" :label="t('kg.gov.mask')">
                <t-table row-key="id" size="small" :data="maskedAttrs" :columns="[
                    { colKey: 'name', title: () => t('kg.object.attr') },
                    { colKey: 'mask', title: () => t('kg.object.mask'), width: 100, cell: (_h: unknown, { row }: any) => maskLabel(row.mask) },
                    { colKey: 'bind', title: () => t('kg.object.bind') },
                ]" />
                <p v-if="!maskedAttrs.length" class="gv-empty">{{ t('kg.common.empty') }}</p>
            </t-tab-panel>

            <!-- 对齐与合并 -->
            <t-tab-panel value="align" :label="t('kg.gov.align')">
                <p class="gv-empty">{{ t('kg.gov.comingSoon') }}</p>
            </t-tab-panel>

            <!-- 审计与决策 -->
            <t-tab-panel value="audit" :label="t('kg.gov.audit')">
                <t-table row-key="id" size="small" :data="audits" :columns="auditCols">
                    <template #detail="{ row }">
                        <t-button variant="text" size="small" @click="showAudit(row)">{{ t('kg.gov.detail') }}</t-button>
                    </template>
                </t-table>
            </t-tab-panel>

            <!-- 知识缺口 -->
            <t-tab-panel value="gap" :label="t('kg.gov.gap')">
                <p class="gv-empty">{{ t('kg.gov.comingSoon') }}</p>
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
import * as api from '../api'
import type { AuditEntry, DomainView } from '../api'

const { t } = useI18n()
const tab = ref('report')
const domains = ref<DomainView[]>([])
const reportDomain = ref('')
const reports = ref<{ domainId: string; domainName: string; conforms: boolean; message?: string }[]>([])
const audits = ref<AuditEntry[]>([])
const auditVisible = ref(false)
const auditDetailText = ref('')

const maskedAttrs = computed(() => {
    // 属性级脱敏清单:需要拉全量对象的属性;此处展示已加载域的汇总由后端聚合,
    // 先从各域校验附带拉取。为控制请求数,仅展示当前已拉取的域。
    return masked.value
})
const masked = ref<{ id: string; name: string; mask: string; bind: string }[]>([])

const auditCols = [
    { colKey: 'createdAt', title: () => t('kg.gov.time'), width: 170, cell: (_h: unknown, { row }: any) => new Date(row.createdAt).toLocaleString() },
    { colKey: 'action', title: () => t('kg.gov.action'), width: 170 },
    { colKey: 'target', title: () => t('kg.gov.target') },
    { colKey: 'userId', title: () => t('kg.gov.user'), width: 120 },
    { colKey: 'detail', title: '', width: 90, cell: 'detail' },
]

async function load() {
    domains.value = (await api.listDomains()) || []
    audits.value = (await api.listAudit()) || []
}

onMounted(load)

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

.gv-report {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 8px 0;
    border-bottom: 1px solid var(--td-component-stroke);
    font-size: 13px;
}

.gv-empty {
    color: var(--td-text-color-secondary);
    font-size: 13px;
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
