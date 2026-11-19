<template>
    <section class="dw-panel capability-panel">
        <div class="dw-panel__hd">
            <div class="dw-panel__title">{{ t('kg.c1.capabilities') }}</div>
            <t-select v-model="source" size="small" style="width: 160px" :aria-label="t('kg.c1.source')">
                <t-option value="workspace" :label="t('kg.c1.workspace')" />
                <t-option value="published" :label="t('kg.c1.published')" />
            </t-select>
            <t-select v-if="source === 'published' && versions.length" v-model="versionId" size="small" clearable style="width: 180px" :placeholder="t('kg.c1.latestPublished')" :aria-label="t('kg.c1.version')">
                <t-option v-for="v in versions" :key="v.id" :value="v.id" :label="v.version" />
            </t-select>
            <t-button size="small" :disabled="loading" @click="load">{{ t('kg.common.refresh') }}</t-button>
        </div>
        <div class="dw-panel__bd">
            <p class="dw-hint">{{ t('kg.c1.staticHint') }}</p>
            <p class="dw-hint">{{ t('kg.c1.limitations') }}</p>
            <p v-if="source === 'workspace'" class="dw-hint capability-warning">{{ t('kg.c1.workspaceWarning') }}</p>
            <!-- 建模完整度五维 + 待办问题由父组件经此插槽并入（一个面板一个口径） -->
            <slot name="health" />
            <p v-if="loading" aria-live="polite">{{ t('kg.c1.loading') }}</p>
            <p v-else-if="failed" role="alert">{{ t('kg.c1.unavailable') }}</p>
            <template v-else-if="report">
                <p class="dw-hint">{{ t('kg.c1.source') }}: {{ t('kg.c1.' + report.source) }} · {{ report.modelVersion || '—' }} · {{ report.checkedAt }}</p>
                <div v-for="item in items" :key="item.kind + ':' + item.id" class="capability-item">
                    <b>{{ item.kind }} · {{ item.name }}</b>
                    <t-tag size="small" variant="outline">{{ t(item.defined ? 'kg.c1.defined' : 'kg.c1.undefined') }}</t-tag>
                    <t-tag size="small" :theme="readinessTheme(item.readiness)">{{ t('kg.c1.' + item.readiness) }}</t-tag>
                    <span v-if="item.identity">{{ t('kg.c1.identity') }}: {{ t(item.identity === 'confirmed' ? 'kg.c1.confirmed' : 'kg.c1.unconfirmed') }}</span>
                    <p>{{ reasonText(item.code) }} <code>{{ safeCode(item.code) }}</code></p>
                    <!-- 原因已本地化时不再重复通用提示(两句语义重叠,F 批次验收) -->
                    <p v-if="item.readiness === 'unconfirmed' && !hasLocalizedReason(item.code)" class="capability-unconfirmed-hint">{{ t('kg.c1.unconfirmedHint') }}</p>
                    <t-button v-if="item.readiness === 'unconfirmed' && item.connectionId" size="small" variant="outline"
                        :loading="probingId === item.kind + ':' + item.id" @click="probe(item)">{{ t('kg.c1.probe') }}</t-button>
                    <t-button v-if="item.objectId || ['object', 'cq', 'relation', 'action'].includes(item.kind)" size="small" variant="text" @click="$emit('locate', item)">{{ t('kg.c1.locate') }}</t-button>
                </div>
                <p v-if="!items.length">{{ t('kg.c1.noCapabilities') }}</p>
            </template>
        </div>
    </section>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { MessagePlugin } from 'tdesign-vue-next'
import { getCapabilities, probeCapabilities, type CapabilityItem, type CapabilityReport, type Version } from '../api'
const props = withDefaults(defineProps<{ domainId: string; objectId?: string; versions?: Version[]; refreshKey?: number }>(), { versions: () => [], refreshKey: 0 })
const emit = defineEmits<{ (e: 'locate', item: CapabilityItem): void; (e: 'loaded', report: CapabilityReport | null): void }>()
const { t, te } = useI18n()
function safeCode(code: string) { return /^[a-z0-9_]{1,80}$/.test(code) ? code : '—' }
function reasonText(code: string) {
    const key = 'kg.c1.reasons.' + safeCode(code)
    return te?.(key) ? t(key) : t('kg.c1.reasonUnknown')
}
function hasLocalizedReason(code: string) {
    return !!te?.('kg.c1.reasons.' + safeCode(code))
}
// 三档可视化:unconfirmed 必须与 blocked 区分——"未验证"不是"不可用"。
function readinessTheme(readiness: string) {
    switch (readiness) {
        case 'ready': return 'success'
        case 'unconfirmed': return 'warning'
        case 'blocked': return 'danger'
        default: return 'default'
    }
}
const probingId = ref('')
async function probe(item: CapabilityItem) {
    const key = item.kind + ':' + item.id
    probingId.value = key
    try {
        const { report: fresh, probed } = await probeCapabilities(
            props.domainId, source.value, source.value === 'published' ? versionId.value || undefined : undefined)
        report.value = fresh
        emit('loaded', fresh)
        MessagePlugin.success(t('kg.c1.probeDone', { n: probed }))
    } catch {
        MessagePlugin.error(t('kg.c1.probeFailed'))
    } finally {
        probingId.value = ''
    }
}
// Runtime questions must start from the published model: workspace drafts are
// intentionally blocked until publication and otherwise read as "everything is
// broken" while the live agent path is ready.
const source = ref<CapabilityReport['source']>('published')
const versionId = ref('')
const report = ref<CapabilityReport | null>(null)
const loading = ref(false)
const failed = ref(false)
const items = computed(() => (report.value?.items || []).filter(i => !props.objectId || i.id === props.objectId || i.objectId === props.objectId))
let request = 0
async function load() {
    const seq = ++request
    report.value = null
    emit('loaded', null)
    failed.value = false
    loading.value = true
    try {
        const result = await getCapabilities(props.domainId, source.value, source.value === 'published' ? versionId.value || undefined : undefined)
        if (seq === request) { report.value = result; emit('loaded', result) }
    } catch {
        if (seq === request) failed.value = true
    } finally {
        if (seq === request) loading.value = false
    }
}
watch(() => props.domainId, () => { versionId.value = ''; load() }, { immediate: true })
watch([source, versionId, () => props.refreshKey], load)
</script>

<style scoped>
.capability-panel { margin: 16px 0; }
.capability-warning { color: var(--td-warning-color); }
.capability-item { border-top: 1px solid var(--td-component-border); padding: 12px 0; display: flex; gap: 8px; flex-wrap: wrap; align-items: center; }
.capability-item p { width: 100%; margin: 0; }
.capability-unconfirmed-hint { color: var(--td-warning-color); }
</style>
