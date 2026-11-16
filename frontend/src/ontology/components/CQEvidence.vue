<template>
    <div class="cq-evidence">
        <span>{{ t('kg.c1.readiness') }}:
            <t-tag size="small" :theme="readiness === 'ready' ? 'primary' : 'warning'">{{ t('kg.c1.' + readiness) }}</t-tag>
        </span>
        <span>{{ t('kg.c1.evidence') }}:
            <t-tag size="small" :theme="state === 'passed' ? 'success' : 'warning'">{{ t('kg.c1.' + state) }}</t-tag>
            <small v-if="latest">{{ latest.modelVersion }} · {{ latest.createdAt }}</small>
        </span>
        <t-button v-if="canEdit" size="small" :disabled="verifying" @click="confirmVisible = true">{{ t('kg.c1.verify') }}</t-button>
        <span v-else class="dw-hint">{{ t('kg.c1.editorRequired') }}</span>
        <t-button size="small" variant="text" :disabled="loading" @click="openHistory">{{ t('kg.c1.history') }}</t-button>
        <t-dialog v-model:visible="confirmVisible" :header="t('kg.c1.verify')" :confirm-btn="{ content: t('kg.c1.confirmRead'), disabled: verifying, loading: verifying }" @confirm="verify">
            <p>{{ t('kg.c1.confirmPublished') }}</p>
            <p>{{ t('kg.c1.sampleHint') }}</p>
        </t-dialog>
        <t-drawer v-model:visible="historyVisible" :header="t('kg.c1.history')" :close-btn="true" size="620px">
            <p>{{ t('kg.c1.sampleHint') }}</p>
            <p v-if="loading" aria-live="polite">{{ t('kg.c1.loading') }}</p>
            <p v-else-if="failed" role="alert">{{ t('kg.c1.unavailable') }}</p>
            <template v-else>
                <article v-for="run in history" :key="run.id" class="cq-run">
                    <b>{{ t('kg.c1.' + evidenceState(run)) }}</b>
                    <p v-if="!run.applicable || run.status === 'stale'">{{ t('kg.c1.stale') }} · {{ safeCode(run.staleReason) }}</p>
                    <p>{{ t('kg.c1.recordedStatus') }}: {{ t('kg.c1.' + run.status) }}</p>
                    <p>{{ t('kg.c1.version') }}: {{ run.modelVersion }} · {{ run.modelVersionId }}</p>
                    <p>{{ run.createdAt }} · {{ t('kg.c1.requestedBy') }}: {{ run.requestedBy }} · {{ run.elapsedMs }} ms</p>
                    <p>{{ t('kg.c1.sampleRows', { n: run.sampleRows, limit: run.sampleLimit }) }}</p>
                    <p v-if="run.errorCode">{{ t('kg.c1.reason') }}: <code>{{ safeCode(run.errorCode) }}</code></p>
                    <ul>
                        <li v-for="(check, i) in run.checks" :key="i">{{ assertionLabel(check.kind) }} {{ check.attributeId || '' }} · {{ t(check.passed ? 'kg.c1.checkPassed' : 'kg.c1.checkFailed') }} · {{ safeCode(check.code) }}</li>
                    </ul>
                    <details><summary>{{ t('kg.c1.fingerprints') }}</summary><p>{{ run.id }}</p><p>{{ run.specHash }}</p><p>{{ run.dependencyHash }}</p></details>
                </article>
                <p v-if="!history.length">{{ t('kg.c1.not_run') }}</p>
                <div class="cq-pages">
                    <t-button size="small" :disabled="offset === 0 || loading" @click="loadHistory(offset - 20)">{{ t('kg.c1.previous') }}</t-button>
                    <span>{{ offset + 1 }}–{{ Math.min(offset + history.length, total) }} / {{ total }}</span>
                    <t-button size="small" :disabled="offset + 20 >= total || loading" @click="loadHistory(offset + 20)">{{ t('kg.c1.next') }}</t-button>
                </div>
            </template>
        </t-drawer>
    </div>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { MessagePlugin } from 'tdesign-vue-next'
import { listCQValidationRuns, verifyCQ, type CapabilityReadiness, type CQ, type CQValidationRun } from '../api'
import { evidenceState } from '../cqVerification'
const props = defineProps<{ cq: CQ; canEdit: boolean; readiness?: CapabilityReadiness; refreshKey?: number }>()
const emit = defineEmits<{ (e: 'verified'): void }>()
const { t } = useI18n()
const latest = ref<CQValidationRun>()
const unavailable = ref(false)
const state = computed(() => unavailable.value ? 'unconfirmed' : evidenceState(latest.value))
const readiness = computed(() => props.readiness || (props.cq.verificationSpec ? 'unconfirmed' : 'not_configured'))
const confirmingCQ = ref('')
const confirmVisible = ref(false)
const historyVisible = ref(false)
const verifying = ref(false)
const loading = ref(false)
const failed = ref(false)
const history = ref<CQValidationRun[]>([])
const total = ref(0)
const offset = ref(0)
let sequence = 0
let historySequence = 0
// Render only documented metadata; never stringify a response or a caught source error.
function safeCode(value?: string) { return value && /^[a-zA-Z0-9_.:-]{1,80}$/.test(value) ? value : '—' }
function assertionLabel(kind: string) {
    return t('kg.c1.' + (['non_empty', 'column_present', 'sample_min_rows'].includes(kind) ? kind : 'unknownCheck'))
}
async function loadLatest() {
    const seq = ++sequence
    latest.value = undefined
    unavailable.value = false
    try {
        const result = await listCQValidationRuns(props.cq.id, 1, 0)
        if (seq === sequence) latest.value = result.items?.[0]
    } catch { if (seq === sequence) unavailable.value = true }
}
async function loadHistory(nextOffset = 0) {
    const id = props.cq.id
    const seq = ++historySequence
    ++sequence // An older latest-summary request must not overwrite a newer history response.
    loading.value = true
    failed.value = false
    history.value = []
    try {
        const result = await listCQValidationRuns(id, 20, nextOffset)
        if (id !== props.cq.id || seq !== historySequence) return
        unavailable.value = false
        history.value = result.items || []
        total.value = result.total
        offset.value = nextOffset
        if (!nextOffset) latest.value = result.items?.[0]
    } catch { if (id === props.cq.id && seq === historySequence) failed.value = true }
    finally { if (id === props.cq.id && seq === historySequence) loading.value = false }
}
function openHistory() { historyVisible.value = true; loadHistory() }
async function verify() {
    if (!props.canEdit || verifying.value || !confirmVisible.value || confirmingCQ.value !== props.cq.id) return
    const id = props.cq.id
    verifying.value = true
    try {
        const result = await verifyCQ(id)
        if (id !== props.cq.id) return
        ++sequence
        ++historySequence
        loading.value = false
        latest.value = result
        unavailable.value = false
        confirmVisible.value = false
        emit('verified')
        if (historyVisible.value) await loadHistory()
    } catch {
        // Do not surface raw source responses, SQL, parameters or Axios errors.
        confirmVisible.value = false
        MessagePlugin.error(t('kg.c1.verifyUnavailable'))
    } finally { verifying.value = false }
}
watch(confirmVisible, visible => { confirmingCQ.value = visible ? props.cq.id : '' }, { flush: 'sync' })
watch(() => [props.cq, props.refreshKey], () => { ++historySequence; loading.value = false; confirmVisible.value = false; historyVisible.value = false; history.value = []; loadLatest() }, { immediate: true })
</script>

<style scoped>
.cq-evidence { display: flex; flex-wrap: wrap; gap: 8px; align-items: center; width: 100%; padding: 8px 0; }
.cq-evidence small { margin-left: 6px; }
.cq-run { border-bottom: 1px solid var(--td-component-border); padding: 12px 0; overflow-wrap: anywhere; }
.cq-pages { display: flex; gap: 12px; align-items: center; margin-top: 16px; }
</style>
