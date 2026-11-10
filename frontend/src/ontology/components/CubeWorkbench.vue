<template>
    <section class="cube-workbench">
        <p v-if="loading" class="dw-hint">{{ t('kg.common.refresh') }}…</p>
        <div v-if="loadError" role="alert"><p>{{ t('kg.cube.loadFailed') }}</p><t-button size="small" @click="load">{{ t('kg.common.refresh') }}</t-button></div>
        <details v-if="canEdit && mappingReady" open>
            <summary>{{ t('kg.cube.mapping') }}</summary>
            <p class="dw-hint">{{ t('kg.cube.mappingTip') }}</p>
            <t-form label-width="140px" :disabled="savingMapping">
                <t-form-item :label="t('kg.cube.primary')">
                    <t-select v-model="primary" multiple clearable :placeholder="t('kg.cube.primaryHint')"><t-option v-for="a in boundAttrs" :key="a.id" :value="a.id" :label="label(a)" /></t-select>
                </t-form-item>
                <div v-for="(m, i) in mapping.metrics" :key="i" class="cube-row">
                    <label>{{ t('kg.cube.metric') }}<t-select v-model="m.metricId"><t-option v-for="v in object.metrics" :key="v.id" :value="v.id" :label="label(v)" /></t-select></label>
                    <label>{{ t('kg.cube.aggregation') }}<t-select v-model="m.aggregation" @change="m.attributeId = ''"><t-option v-for="a in aggregates" :key="a" :value="a" :label="a" /></t-select></label>
                    <label v-if="m.aggregation !== 'count'">{{ t('kg.cube.column') }}<t-select v-model="m.attributeId"><t-option v-for="a in numericAttrs" :key="a.id" :value="a.id" :label="label(a)" /></t-select></label>
                    <t-button variant="text" theme="danger" :aria-label="t('kg.common.delete')" @click="mapping.metrics.splice(i, 1)">×</t-button>
                </div>
                <t-button size="small" variant="outline" :disabled="mapping.metrics.length >= 128" @click="mapping.metrics.push({ metricId: '', aggregation: 'count', attributeId: '' })">{{ t('kg.cube.addMetric') }}</t-button>
                <div v-for="(j, i) in mapping.joins" :key="i" class="cube-row">
                    <label>{{ t('kg.cube.join') }}<t-select v-model="j.relationId" @change="setJoinTarget(j)"><t-option v-for="r in outgoing" :key="r.id" :value="r.id" :label="label(r)" /></t-select></label>
                    <label>{{ t('kg.cube.column') }}<t-select v-model="j.fromAttributeId"><t-option v-for="a in boundAttrs" :key="a.id" :value="a.id" :label="label(a)" /></t-select></label>
                    <label>{{ t('kg.cube.targetColumn') }}<t-select v-model="j.toAttributeId"><t-option v-for="a in targetAttrs(j.toObjectId)" :key="a.id" :value="a.id" :label="label(a)" /></t-select></label>
                    <label>{{ t('kg.cube.relationship') }}<t-select v-model="j.relationship"><t-option v-for="r in relationships" :key="r" :value="r" :label="r" /></t-select></label>
                    <t-button variant="text" theme="danger" :aria-label="t('kg.common.delete')" @click="mapping.joins.splice(i, 1)">×</t-button>
                </div>
                <div class="cube-actions">
                    <t-button size="small" variant="outline" :disabled="!outgoing.length || mapping.joins.length >= 32" @click="mapping.joins.push({ relationId: '', toObjectId: '', fromAttributeId: '', toAttributeId: '', relationship: 'many_to_one' })">{{ t('kg.cube.addJoin') }}</t-button>
                    <t-button size="small" theme="primary" :loading="savingMapping" @click="saveMapping">{{ t('kg.common.save') }}</t-button>
                </div>
            </t-form>
        </details>

        <details v-if="isOwner">
            <summary>{{ t('kg.cube.policy') }}</summary>
            <p class="dw-hint">{{ t('kg.cube.policyTip') }}</p>
            <t-form label-width="140px" :disabled="savingPolicy">
                <t-form-item :label="t('kg.cube.subject')"><t-input v-model="subjectUserId" :maxlength="64" /></t-form-item>
                <t-form-item :label="t('kg.cube.attributes')"><t-select v-model="policy.attributeIds" multiple><t-option v-for="a in grantableAttrs" :key="a.id" :value="a.id" :label="a.mask ? `${label(a)} · ${t('kg.cube.maskedOutputOnly')}` : label(a)" /></t-select></t-form-item>
                <t-form-item :label="t('kg.cube.metrics')"><t-select v-model="policy.metricIds" multiple><t-option v-for="m in object.metrics" :key="m.id" :value="m.id" :label="label(m)" /></t-select></t-form-item>
                <t-form-item :label="t('kg.cube.allowAll')"><t-switch v-model="policy.allowAll" @change="policy.filters = []" /></t-form-item>
                <template v-if="!policy.allowAll">
                    <h4>{{ t('kg.cube.filters') }}</h4>
                    <div v-for="(f, i) in policy.filters" :key="i" class="cube-row">
                        <label>{{ t('kg.cube.column') }}<t-select v-model="f.attributeId"><t-option v-for="a in readableAttrs" :key="a.id" :value="a.id" :label="label(a)" /></t-select></label>
                        <label>{{ t('kg.cube.operator') }}<t-select v-model="f.operator"><t-option v-for="op in operators" :key="op" :value="op" :label="op" /></t-select></label>
                        <label>{{ t('kg.cube.values') }}<t-textarea :value="f.values.join('\n')" @change="f.values = String($event).split('\n')" /></label>
                        <t-button variant="text" theme="danger" :aria-label="t('kg.common.delete')" @click="policy.filters.splice(i, 1)">×</t-button>
                    </div>
                    <t-button size="small" variant="outline" :disabled="policy.filters.length >= 32" @click="policy.filters.push({ attributeId: '', operator: 'equals', values: [] })">{{ t('kg.cube.addFilter') }}</t-button>
                </template>
                <t-form-item :label="t('kg.cube.inheritScope')"><t-select :value="policy.inheritRelationIds || []" multiple clearable @change="inheritChanged"><t-option v-for="j in inheritableJoins" :key="j.relationId" :value="j.relationId" :label="j.label" /></t-select></t-form-item>
                <p class="dw-hint">{{ t('kg.cube.inheritScopeTip') }}</p>
                <div class="cube-actions">
                    <t-button size="small" theme="primary" :loading="savingPolicy" :disabled="revokingPolicy" @click="savePolicy">{{ t('kg.common.save') }}</t-button>
                    <t-button size="small" theme="danger" variant="outline" :disabled="!subjectUserId.trim() || savingPolicy" :loading="revokingPolicy" @click="requestRevoke">{{ t('kg.cube.revokePolicy') }}</t-button>
                </div>
                <p v-if="policyNotice" role="status" class="dw-hint">{{ policyNotice }}</p>
            </t-form>
            <t-dialog v-model:visible="revokeVisible" :header="t('kg.cube.revokePolicy')" :confirm-btn="{ content: t('kg.common.confirm'), theme: 'danger', loading: revokingPolicy }" @confirm="confirmRevoke" @cancel="revokeVisible = false">
                <p>{{ t('kg.cube.revokeConfirm', { user: revokeSubject }) }}</p>
            </t-dialog>
        </details>

        <section v-if="canEdit && compileEditor" class="cube-compile">
            <h4>{{ t('kg.cube.compileTitle') }}</h4>
            <p class="dw-hint">{{ t('kg.cube.compileTip') }}</p>
            <p v-if="compileError" role="alert">{{ t('kg.cube.compileUnavailable') }}</p>
            <p v-else-if="!compileBusy && !latestVersion" class="dw-hint">{{ t('kg.cube.noPublication') }}</p>
            <dl v-if="compileObservation" class="cube-metadata">
                <dt>{{ t('kg.common.status') }}</dt><dd>{{ compileStatusText }}</dd>
                <dt>{{ t('kg.cube.compileCode') }}</dt><dd>{{ compileCodeText }}</dd>
                <dt>{{ t('kg.cube.version') }}</dt><dd>{{ latestVersion?.version || '—' }}</dd>
                <dt>{{ t('kg.cube.artifact') }}</dt><dd>{{ shortCompileArtifact }}</dd>
                <dt>{{ t('kg.cube.storeMode') }}</dt><dd>{{ compileStoreText }}</dd>
                <dt>{{ t('kg.cube.observedAt') }}</dt><dd>{{ compileObservation.observedAt || '—' }}</dd>
            </dl>
            <div class="cube-actions">
                <t-button size="small" variant="outline" :loading="compileBusy" @click="loadCompileStatus(generation)">{{ t('kg.common.refresh') }}</t-button>
                <t-button size="small" theme="primary" :disabled="!latestVersion || compileBusy" :loading="verifyingCompile" @click="verifyCompile">{{ t('kg.cube.verifyCompile') }}</t-button>
            </div>
        </section>

        <h4>{{ t('kg.cube.query') }}</h4>
        <p class="dw-hint">{{ t('kg.cube.queryTip') }}</p>
        <t-form label-width="140px" :disabled="querying">
            <t-form-item :label="t('kg.cube.query')"><t-select v-model="kind"><t-option value="detail" :label="t('kg.cube.detail')" /><t-option value="aggregate" :label="t('kg.cube.aggregate')" /></t-select></t-form-item>
            <t-form-item :label="t('kg.cube.selectAttributes')"><t-select v-model="queryAttributes" multiple><t-option v-for="a in readableAttrs" :key="a.id" :value="a.id" :label="label(a)" /></t-select></t-form-item>
            <t-form-item v-if="kind === 'aggregate'" :label="t('kg.cube.selectMetrics')"><t-select v-model="queryMetrics" multiple><t-option v-for="m in object.metrics" :key="m.id" :value="m.id" :label="label(m)" /></t-select></t-form-item>
            <t-form-item :label="t('kg.cube.sort')"><t-select v-model="sortMember" clearable><t-option v-for="m in selectedMembers" :key="m.id" :value="m.id" :label="label(m)" /></t-select></t-form-item>
            <t-form-item :label="t('kg.cube.direction')"><t-select v-model="direction"><t-option value="asc" label="asc" /><t-option value="desc" label="desc" /></t-select></t-form-item>
            <t-form-item :label="t('kg.cube.limit')"><t-input-number v-model="limit" :min="1" :max="100" :decimal-places="0" /></t-form-item>
            <t-button theme="primary" size="small" :loading="querying" @click="runQuery">{{ t('kg.cube.run') }}</t-button>
        </t-form>
        <p v-if="error" role="alert" class="cube-error">{{ error }}</p>
        <template v-if="result">
            <p class="dw-hint">{{ t('kg.cube.resultTip') }}</p>
            <dl class="cube-metadata">
                <template v-for="(value, key) in metadata" :key="key"><dt>{{ t('kg.cube.' + key) }}</dt><dd>{{ value }}</dd></template>
            </dl>
            <t-table row-key="_cubeRow" size="small" :data="result.rows.map((row, i) => ({ ...row, _cubeRow: i }))" :columns="resultColumns" />
        </template>
    </section>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { MessagePlugin } from 'tdesign-vue-next'
import * as api from '../api'
import { cubeBindable, cubeNumeric, cubeMappingError, cubePolicyError, cubeQueryError } from '../cubeControls'

const props = defineProps<{ object: api.ObjectDetail; canEdit: boolean }>()
const { t } = useI18n()
const label = (v: { name: string; id: string }) => `${v.name} · ${v.id}`
const aggregates = ['count', 'sum', 'avg', 'min', 'max']
const relationships = ['many_to_one', 'one_to_many', 'one_to_one']
const operators = ['equals', 'notEquals', 'gt', 'gte', 'lt', 'lte', 'inDateRange']
const boundAttrs = computed(() => props.object.attributes.filter(cubeBindable))
const numericAttrs = computed(() => boundAttrs.value.filter(cubeNumeric))
const readableAttrs = computed(() => props.object.attributes.filter(a => !a.mask))
// Masked attributes may be granted, but only as backend-masked detail output.
const grantableAttrs = computed(() => props.object.attributes.filter(cubeBindable))
const inheritableJoins = computed(() => mapping.value.joins
    .filter(j => j.relationship === 'many_to_one' || j.relationship === 'one_to_one')
    .map(j => ({ relationId: j.relationId, label: `${label({ name: props.object.relations.find(r => r.id === j.relationId)?.name || j.relationId, id: j.relationId })}` })))
const outgoing = computed(() => props.object.relations.filter(r => r.fromObjectId === props.object.id))
const targets = ref<Record<string, api.ObjectDetail>>({})
const mapping = ref<api.CubeMappingDefinition>({ primaryKeyAttributeIds: [], metrics: [], joins: [] })
// A compound key lists every key column; Cube ANDs them for grain, row counting
// and ungrouped-query checks.
const primary = computed({
    get: () => mapping.value.primaryKeyAttributeIds,
    set: (ids: string[]) => { mapping.value.primaryKeyAttributeIds = Array.isArray(ids) ? ids : [] },
})
const targetAttrs = (id: string) => (targets.value[id]?.attributes || []).filter(cubeBindable)
function inheritChanged(value: unknown) {
    const ids = Array.isArray(value) ? value.map(String) : []
    policy.value.inheritRelationIds = ids.length ? ids : undefined
}
function setJoinTarget(j: api.CubeJoinMapping) {
    j.toObjectId = outgoing.value.find(r => r.id === j.relationId)?.toObjectId || ''
    j.toAttributeId = ''
}
const loading = ref(false), loadError = ref(false), mappingReady = ref(false), isOwner = ref(false)
const savingMapping = ref(false), savingPolicy = ref(false), querying = ref(false)
const error = ref(''), subjectUserId = ref('')
const revokeVisible = ref(false), revokingPolicy = ref(false), revokeSubject = ref(''), policyNotice = ref('')
const policy = ref<api.CubePolicyDefinition>({ format: 1, attributeIds: [], metricIds: [], allowAll: false, filters: [] })
const kind = ref<'detail' | 'aggregate'>('detail')
const queryAttributes = ref<string[]>([]), queryMetrics = ref<string[]>([]), sortMember = ref('')
const direction = ref<'asc' | 'desc'>('asc'), limit = ref(50)
const selectedMembers = computed(() => [...readableAttrs.value.filter(a => queryAttributes.value.includes(a.id)), ...(kind.value === 'aggregate' ? props.object.metrics.filter(m => queryMetrics.value.includes(m.id)) : [])])
watch(selectedMembers, members => { if (!members.some(m => m.id === sortMember.value)) sortMember.value = '' })
const result = ref<api.CubeQueryResult | null>(null)
const metadata = computed(() => result.value ? {
    coverage: result.value.metadata.coverage, returnedRows: result.value.metadata.returnedRows,
    truncated: String(result.value.metadata.truncated), version: result.value.metadata.modelVersionId,
    artifact: result.value.metadata.artifactId, observedAt: result.value.metadata.observedAt,
} : {})
const resultColumns = computed(() => (result.value?.columns || []).map(id => ({
    colKey: id, title: [...props.object.attributes, ...props.object.metrics].find(m => m.id === id)?.name || id,
    cell: (_h: unknown, context: { row: Record<string, unknown> }) => String(context.row[id] ?? '—'),
})))
const compileEditor = ref(false), compileBusy = ref(false), verifyingCompile = ref(false), compileError = ref(false)
const latestVersion = ref<api.Version | null>(null)
const compileObservation = ref<api.CubeCompileObservation | null>(null)
// Fetch the publication list only when an editor enters this workbench. Reuse
// that one request for object refreshes/retries; listVersions is latest-first.
let versionsRequest: Promise<api.Version[]> | undefined
const compileStatusText = computed(() => {
    const status = compileObservation.value?.status
    return t('kg.cube.compileStates.' + (status === 'static-ready' ? 'staticReady' : status === 'compiled' ? 'compiled' : 'error'))
})
const compileCodeText = computed(() => {
    const code = compileObservation.value?.code
    const known = ['not_observed', 'metadata_match', 'artifact_store_failed', 'metadata_unavailable', 'metadata_failed', 'metadata_mismatch']
    return t('kg.cube.compileCodes.' + (code && known.includes(code) ? code : 'unknown'))
})
const compileStoreText = computed(() => t('kg.cube.storeModes.' + (
    compileObservation.value?.storeMode === 'artifact_store' ? 'artifact_store' :
    compileObservation.value?.storeMode === 'publication_snapshot' ? 'publication_snapshot' : 'unknown')))
const shortCompileArtifact = computed(() => {
    const id = compileObservation.value?.artifactId || ''
    return /^[a-zA-Z0-9_-]{1,160}$/.test(id) ? (id.length > 16 ? id.slice(0, 12) + '…' : id) : '—'
})
let generation = 0
let evidenceRevision = 0
onBeforeUnmount(() => { generation++ })
async function loadCompileStatus(ticket: number) {
    if (!props.canEdit || !compileEditor.value || compileBusy.value || ticket !== generation) return
    const revision = evidenceRevision
    compileBusy.value = true; compileError.value = false; compileObservation.value = null
    try {
        versionsRequest ||= api.listVersions()
        const versions = await versionsRequest
        if (ticket !== generation) return
        latestVersion.value = versions[0] || null
        if (!latestVersion.value) return
        const observation = await api.getCubePublicationStatus(latestVersion.value.id)
        if (ticket === generation && revision === evidenceRevision) compileObservation.value = observation
    } catch { if (ticket === generation) compileError.value = true }
    finally { if (ticket === generation) compileBusy.value = false }
}
async function verifyCompile() {
    if (!props.canEdit || !compileEditor.value || !latestVersion.value || compileBusy.value) return
    const ticket = generation, revision = evidenceRevision
    compileBusy.value = true; verifyingCompile.value = true; compileError.value = false; compileObservation.value = null
    try {
        const observation = await api.verifyCubePublication(latestVersion.value.id)
        if (ticket === generation && revision === evidenceRevision) compileObservation.value = observation
    } catch { if (ticket === generation) compileError.value = true }
    finally { if (ticket === generation) { compileBusy.value = false; verifyingCompile.value = false } }
}
async function load() {
    const ticket = ++generation
    loading.value = true; loadError.value = false; mappingReady.value = false; isOwner.value = false
    error.value = ''; result.value = null; targets.value = {}
    mapping.value = { primaryKeyAttributeIds: [], metrics: [], joins: [] }
    subjectUserId.value = ''; policy.value = { format: 1, attributeIds: [], metricIds: [], allowAll: false, filters: [] }
    queryAttributes.value = []; queryMetrics.value = []; sortMember.value = ''
    savingMapping.value = false; savingPolicy.value = false; querying.value = false
    revokeVisible.value = false; revokingPolicy.value = false; revokeSubject.value = ''; policyNotice.value = ''
    compileEditor.value = false; compileObservation.value = null; latestVersion.value = null
    compileBusy.value = false; verifyingCompile.value = false; compileError.value = false
    try {
        const role = await api.domainRole(props.object.domainId)
        if (ticket !== generation) return
        isOwner.value = props.canEdit && ['owner', 'admin'].includes(role.role)
        if (props.canEdit && role.canEdit) {
            compileEditor.value = true
            void loadCompileStatus(ticket)
            const loaded = await api.getCubeObjectMapping(props.object.id)
            if (ticket !== generation) return
            const targetIDs = [...new Set(outgoing.value.map(r => r.toObjectId))]
            const details = await Promise.all(targetIDs.map(id => api.getObject(id)))
            if (ticket !== generation) return
            targets.value = Object.fromEntries(details.map(d => [d.id, d]))
            mapping.value = loaded.definition || { primaryKeyAttributeIds: [], metrics: [], joins: [] }
            mappingReady.value = true
        }
    } catch {
        if (ticket === generation) loadError.value = true
    } finally { if (ticket === generation) loading.value = false }
}
watch(() => [props.object, props.canEdit], load, { immediate: true })
function invalid(code: string) { error.value = code ? t('kg.cube.' + code) : ''; return !!code }
async function saveMapping() {
    if (!props.canEdit || !mappingReady.value || loading.value || savingMapping.value) return
    if (invalid(cubeMappingError(mapping.value, props.object, targets.value))) return
    const ticket = generation
    savingMapping.value = true
    try {
        const saved = await api.saveCubeObjectMapping(props.object.id, mapping.value)
        if (ticket === generation && saved.definition) { mapping.value = saved.definition; MessagePlugin.success(t('kg.cube.saved')) }
    } catch { if (ticket === generation) error.value = t('kg.cube.failed') }
    finally { if (ticket === generation) savingMapping.value = false }
}
function requestRevoke() {
    if (!isOwner.value || !props.canEdit || savingPolicy.value || revokingPolicy.value) return
    const subject = subjectUserId.value
    if (!subject.trim() || subject !== subject.trim() || subject.length > 64) { invalid('subjectRequired'); return }
    revokeSubject.value = subject
    revokeVisible.value = true
}
async function confirmRevoke() {
    if (!isOwner.value || !props.canEdit || !revokeVisible.value || savingPolicy.value || revokingPolicy.value) return
    const subject = revokeSubject.value
    if (!subject.trim() || subject !== subject.trim() || subject.length > 64 || subject !== subjectUserId.value) {
        revokeVisible.value = false; invalid('subjectRequired'); return
    }
    const ticket = generation
    revokingPolicy.value = true; error.value = ''; policyNotice.value = ''
    try {
        const response = await api.revokeCubeReadPolicy(props.object.id, subject)
        if (ticket !== generation) return
        if (response.revoked !== true) throw new Error('revocation_unavailable')
        revokeVisible.value = false
        policy.value = { format: 1, attributeIds: [], metricIds: [], allowAll: false, filters: [] }
        evidenceRevision++
        result.value = null; compileObservation.value = null
        policyNotice.value = t('kg.cube.revokedNotice', { user: subject })
        // Old compile observations are principal/policy scoped. Read static
        // status again, never execute compilation or a business query here.
        if (!compileBusy.value) await loadCompileStatus(ticket)
    } catch { if (ticket === generation) error.value = t('kg.cube.failed') }
    finally { if (ticket === generation) revokingPolicy.value = false }
}
async function savePolicy() {
    if (!isOwner.value || !props.canEdit || savingPolicy.value || revokingPolicy.value) return
    const definition = { ...policy.value }
    if (!definition.inheritRelationIds?.length) delete definition.inheritRelationIds
    if (invalid(cubePolicyError(subjectUserId.value, definition, props.object.attributes, props.object.metrics, mapping.value.joins))) return
    const ticket = generation
    savingPolicy.value = true
    try {
        await api.saveCubeReadPolicy(props.object.id, subjectUserId.value, definition)
        if (ticket === generation) MessagePlugin.success(t('kg.cube.saved'))
    } catch { if (ticket === generation) error.value = t('kg.cube.failed') }
    finally { if (ticket === generation) savingPolicy.value = false }
}
async function runQuery() {
    if (querying.value || loading.value) return
    const query: api.CubeBusinessQuery = {
        kind: kind.value, objectId: props.object.id, limit: limit.value,
        ...(kind.value === 'detail' ? { attributeIds: [...queryAttributes.value] } : { groupByIds: [...queryAttributes.value], metricIds: [...queryMetrics.value] }),
        order: sortMember.value ? [{ memberId: sortMember.value, direction: direction.value }] : [],
    }
    if (invalid(cubeQueryError(query, props.object.attributes, props.object.metrics))) return
    const ticket = generation, revision = evidenceRevision
    querying.value = true; result.value = null
    try {
        const loaded = await api.queryCubeDomain(props.object.domainId, query)
        if (ticket === generation && revision === evidenceRevision) result.value = loaded
    } catch { if (ticket === generation) error.value = t('kg.cube.failed') }
    finally { if (ticket === generation) querying.value = false }
}
</script>

<style scoped>
.cube-workbench details { margin-bottom: 20px; border-bottom: 1px solid var(--td-component-border); padding-bottom: 16px; }
.cube-workbench summary { cursor: pointer; font-weight: 600; }
.cube-row { display: flex; flex-wrap: wrap; align-items: flex-end; gap: 12px; margin: 12px 0; }
.cube-row label { flex: 1 1 180px; min-width: 0; font-size: 12px; color: var(--td-text-color-secondary); }
.cube-actions { display: flex; gap: 12px; margin-top: 12px; }
.cube-metadata { display: grid; grid-template-columns: minmax(100px, auto) 1fr; gap: 6px 16px; font-size: 12px; }
.cube-metadata dd { margin: 0; overflow-wrap: anywhere; }
.cube-error { color: var(--td-error-color); }
</style>
