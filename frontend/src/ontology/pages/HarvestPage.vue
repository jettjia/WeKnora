<template>
    <div class="harvest">
        <div class="harvest__head">
            <div>
                <h2>{{ t('kg.harvest.title') }}</h2>
                <p>{{ t('kg.harvest.subtitle') }}</p>
            </div>
            <div class="harvest__ops">
                <span>{{ t('kg.harvest.totalCalls') }}: {{ data?.totalCalls ?? 0 }}</span>
                <t-button size="small" variant="outline" :loading="loading" @click="load">{{ t('kg.harvest.refresh') }}</t-button>
            </div>
        </div>

        <div class="harvest__summary">
            <t-tag size="large" variant="light" theme="primary">{{ t('kg.harvest.questions') }}</t-tag>
            <t-tag size="large" variant="light" theme="success">{{ t('kg.harvest.searchTerms') }}</t-tag>
            <t-tag size="large" variant="light" theme="warning">{{ t('kg.harvest.objects') }}</t-tag>
            <t-tag size="large" variant="light" theme="danger">{{ t('kg.harvest.refusals') }}</t-tag>
        </div>

        <div class="harvest__grid">
            <div class="harvest__panel">
                <h4>{{ t('kg.harvest.questions') }}</h4>
                <t-table size="small" row-key="value" :data="data?.topQuestions || []" :columns="valueColumns" max-height="300" />
            </div>
            <div class="harvest__panel">
                <h4>{{ t('kg.harvest.searchTerms') }}</h4>
                <t-table size="small" row-key="value" :data="data?.topSearchTerms || []" :columns="valueColumns" max-height="300" />
            </div>
            <div class="harvest__panel">
                <h4>{{ t('kg.harvest.objects') }}</h4>
                <t-table size="small" row-key="value" :data="data?.topObjects || []" :columns="valueColumns" max-height="300" />
            </div>
            <div class="harvest__panel">
                <h4>{{ t('kg.harvest.refusals') }}</h4>
                <t-table size="small" row-key="value" :data="data?.refusals || []" :columns="valueColumns" max-height="300" />
            </div>
        </div>

        <div class="harvest__panel harvest__panel--wide">
            <h4>{{ t('kg.harvest.suggestions') }}</h4>
            <p class="harvest__hint">{{ t('kg.harvest.suggestionHint') }}</p>
            <t-table size="small" row-key="_key" :data="suggestionRows" :columns="suggestionColumns" max-height="360">
                <template #type="{ row }">
                    <t-tag size="small" variant="light" :theme="tagTheme(row.type)">
                        {{ typeLabel(row.type) }}
                    </t-tag>
                </template>
                <template #count="{ row }">
                    <b>{{ row.count }}</b>
                </template>
                <template #status="{ row }">
                    <t-tag size="small" variant="light" :theme="statusTheme(row.status || 'pending')">
                        {{ statusLabel(row.status || 'pending') }}
                    </t-tag>
                </template>
                <template #operation="{ row }">
                    <t-button variant="text" size="small" theme="primary" @click="openAction(row)">
                        {{ t('kg.harvest.handle') }}
                    </t-button>
                </template>
            </t-table>
        </div>

        <t-dialog v-model:visible="actionVisible" :header="t('kg.harvest.actionTitle')" width="640px" :footer="false">
            <div v-if="selectedSuggestion" class="harvest-action">
                <div class="harvest-action__meta">
                    <t-tag size="small" variant="light" :theme="tagTheme(selectedSuggestion.type)">
                        {{ typeLabel(selectedSuggestion.type) }}
                    </t-tag>
                    <span> {{ selectedSuggestion.count }} </span>
                </div>

                <div class="harvest-action__row">
                    <span>{{ t('kg.harvest.questions') }}</span>
                    <b>{{ selectedSuggestion.question || '—' }}</b>
                </div>
                <div class="harvest-action__row">
                    <span>{{ t('kg.harvest.searchTerms') }}</span>
                    <b>{{ selectedSuggestion.searchTerm || '—' }}</b>
                </div>
                <div v-if="selectedSuggestion.errorCode" class="harvest-action__row">
                    <span>{{ t('kg.harvest.refusals') }}</span>
                    <b>{{ selectedSuggestion.errorCode }}</b>
                </div>

                <div class="harvest-action__diagnosis">
                    <div class="harvest-action__diag-item">
                        <span>{{ t('kg.harvest.tableReason') }}</span>
                        <p>{{ selectedSuggestion.reason || t('kg.harvest.empty') }}</p>
                    </div>
                    <div class="harvest-action__diag-item">
                        <span>{{ t('kg.harvest.tableAction') }}</span>
                        <p>{{ selectedSuggestion.action || t('kg.harvest.empty') }}</p>
                    </div>
                    <div v-if="selectedSuggestion.objectId" class="harvest-action__diag-item">
                        <span>{{ t('kg.harvest.objects') }}</span>
                        <p>{{ selectedSuggestion.objectId }}</p>
                    </div>
                </div>

                <div class="harvest-action__tip">
                    {{ actionTip(selectedSuggestion.type) }}
                </div>

                <div class="harvest-action__domain">
                    <span>{{ t('kg.harvest.note') }}</span>
                    <t-input v-model="note" size="small" clearable :placeholder="t('kg.harvest.notePlaceholder')" />
                </div>
                <div class="harvest-action__domain">
                    <span>{{ t('kg.harvest.pickDomain') }}</span>
                    <t-select
                        v-model="selectedDomainId"
                        size="small"
                        clearable
                        :placeholder="t('kg.harvest.pickDomainPlaceholder')"
                        :options="domainOptions"
                    />
                </div>

                <div class="harvest-action__ops">
                    <t-button size="small" theme="primary" :disabled="!selectedDomainId" :loading="cqCreating" @click="registerCQ">
                        {{ t('kg.harvest.registerCQ') }}
                    </t-button>
                    <t-button size="small" variant="outline" :disabled="!selectedDomainId" @click="jumpToDomain('objects')">
                        {{ t('kg.harvest.goObjects') }}
                    </t-button>
                    <t-button size="small" variant="outline" :disabled="!selectedDomainId" @click="jumpToDomain('vocab')">
                        {{ t('kg.harvest.goVocabulary') }}
                    </t-button>
                    <t-button v-if="selectedSuggestion.type === 'refusal'" size="small" variant="outline" @click="goGovernance">
                        {{ t('kg.harvest.goGovernance') }}
                    </t-button>
                    <t-button size="small" variant="outline" @click="dismissSuggestion">
                        {{ t('kg.harvest.dismiss') }}
                    </t-button>
                    <t-button size="small" variant="text" @click="actionVisible = false">
                        {{ t('common.cancel') }}
                    </t-button>
                </div>
            </div>
        </t-dialog>
    </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { MessagePlugin } from 'tdesign-vue-next'
import {
    createCQ,
    getQuestionLogHarvest,
    listDomains,
    updateHarvestSuggestion,
    type DomainView,
    type QuestionLogHarvest,
    type QuestionLogSuggestion,
} from '../api'

type SuggestionRow = QuestionLogSuggestion & { _key: string }

const emit = defineEmits<{
    (event: 'goto', payload: { view: string; domainId?: string; tab?: string }): void
}>()

const { t } = useI18n()
const data = ref<QuestionLogHarvest | null>(null)
const domains = ref<DomainView[]>([])
const loading = ref(false)
const actionVisible = ref(false)
const cqCreating = ref(false)
const selectedSuggestion = ref<SuggestionRow | null>(null)
const selectedDomainId = ref('')
const note = ref('')

const valueColumns = computed(() => [
    { colKey: 'value', title: () => t('kg.harvest.tableValue') },
    { colKey: 'count', title: () => t('kg.harvest.tableCount'), width: 90 },
])

const suggestionRows = computed<SuggestionRow[]>(() =>
    (data.value?.suggestions || []).map((s, i) => ({ ...s, _key: `${s.type}-${i}` })),
)

const suggestionColumns = computed(() => [
    { colKey: 'type', title: () => t('kg.harvest.suggestionType'), width: 150, cell: 'type' },
    { colKey: 'question', title: () => t('kg.harvest.questions') },
    { colKey: 'searchTerm', title: () => t('kg.harvest.searchTerms') },
    { colKey: 'count', title: () => t('kg.harvest.tableCount'), width: 90, cell: 'count' },
    { colKey: 'status', title: () => t('kg.harvest.status'), width: 100, cell: 'status' },
    { colKey: 'operation', title: () => t('kg.harvest.tableOperation'), width: 90, cell: 'operation' },
])

const domainOptions = computed(() =>
    domains.value.map((d) => ({ value: d.id, label: d.name })),
)

function typeLabel(type: string) {
    if (type === 'semantic_mismatch') return t('kg.harvest.types.semanticMismatch')
    if (type === 'missing_search_term') return t('kg.harvest.types.missingSearchTerm')
    if (type === 'coverage_gap') return t('kg.harvest.types.coverageGap')
    if (type === 'refusal') return t('kg.harvest.types.refusal')
    if (type === 'empty_result') return t('kg.harvest.types.emptyResult')
    return type
}

function actionTip(type: string) {
    if (type === 'semantic_mismatch') return t('kg.harvest.tips.semanticMismatch')
    if (type === 'missing_search_term') return t('kg.harvest.tips.missingSearchTerm')
    if (type === 'coverage_gap') return t('kg.harvest.tips.coverageGap')
    if (type === 'refusal') return t('kg.harvest.tips.refusal')
    if (type === 'empty_result') return t('kg.harvest.tips.emptyResult')
    return t('kg.harvest.tips.default')
}

function statusLabel(status: QuestionLogSuggestion['status']) {
    if (status === 'in_progress') return t('kg.harvest.statusLabels.inProgress')
    if (status === 'accepted') return t('kg.harvest.statusLabels.accepted')
    if (status === 'dismissed') return t('kg.harvest.statusLabels.dismissed')
    return t('kg.harvest.statusLabels.pending')
}

function statusTheme(status: QuestionLogSuggestion['status']) {
    if (status === 'accepted') return 'success'
    if (status === 'dismissed') return 'default'
    if (status === 'in_progress') return 'warning'
    return 'primary'
}

function tagTheme(type: string) {
    if (type === 'semantic_mismatch') return 'warning'
    if (type === 'refusal') return 'danger'
    if (type === 'coverage_gap' || type === 'empty_result') return 'primary'
    return 'default'
}

function openAction(row: SuggestionRow) {
    selectedSuggestion.value = row
    note.value = row.note || ''
    const preferredDomainID = row.domainIds?.[0] || domains.value[0]?.id || ''
    selectedDomainId.value = preferredDomainID
    actionVisible.value = true
}

function jumpToDomain(tab: string) {
    const suggestion = selectedSuggestion.value
    if (suggestion?.id) {
        void updateHarvestSuggestion(suggestion.id, { status: 'in_progress', note: note.value })
    }
    const domainID = selectedDomainId.value
    if (!domainID) return
    emit('goto', { view: 'domains', domainId: domainID, tab })
    actionVisible.value = false
}

async function dismissSuggestion() {
    const suggestion = selectedSuggestion.value
    if (!suggestion?.id) return
    try {
        await updateHarvestSuggestion(suggestion.id, { status: 'dismissed', note: note.value })
        MessagePlugin.success(t('kg.harvest.dismissed'))
        actionVisible.value = false
        await load()
    } catch (error) {
        MessagePlugin.error(`${t('kg.harvest.dismissFailed')}: ${error instanceof Error ? error.message : String(error)}`)
    }
}

async function registerCQ() {
    const domainID = selectedDomainId.value
    const suggestion = selectedSuggestion.value
    if (!domainID || !suggestion?.question) return

    cqCreating.value = true
    try {
        if (suggestion.id) await updateHarvestSuggestion(suggestion.id, { status: 'accepted', note: note.value })
        await createCQ({
            domainId: domainID,
            question: suggestion.question,
            priority: 'P2',
            category: 'value',
            note: `来自问数回收建议：${suggestion.type}`,
        })
        MessagePlugin.success(t('kg.harvest.registeredCQ'))
        emit('goto', { view: 'domains', domainId: domainID, tab: 'cqs' })
        actionVisible.value = false
    } catch (error) {
        MessagePlugin.error(`${t('kg.harvest.registerFailed')}: ${error instanceof Error ? error.message : String(error)}`)
    } finally {
        cqCreating.value = false
    }
}

async function load() {
    loading.value = true
    try {
        data.value = await getQuestionLogHarvest()
    } finally {
        loading.value = false
    }
}

onMounted(async () => {
    await Promise.all([load(), loadDomains()])
})

function goGovernance() {
    const suggestion = selectedSuggestion.value
    if (suggestion?.id) {
        void updateHarvestSuggestion(suggestion.id, { status: 'in_progress', note: note.value })
    }
    emit('goto', { view: 'governance' })
    actionVisible.value = false
}

async function loadDomains() {
    try {
        domains.value = await listDomains()
    } catch {
        domains.value = []
    }
}
</script>

<style lang="less" scoped>
.harvest {
    display: flex;
    flex-direction: column;
    gap: 16px;
}

.harvest__head {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 20px;

    h2 {
        margin: 0;
        font-size: 20px;
    }

    p {
        margin: 4px 0 0;
        color: var(--td-text-color-secondary);
    }
}

.harvest__ops {
    display: flex;
    align-items: center;
    gap: 12px;
}

.harvest__summary {
    display: flex;
    gap: 12px;
    justify-content: flex-start;
}

.harvest__grid {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 12px;
}

.harvest__panel {
    padding: 12px 16px;
    border-radius: 12px;
    border: 1px solid var(--td-component-border);
    background: var(--td-bg-color-container);

    h4 {
        margin: 0 0 8px;
        font-size: 15px;
    }
}

.harvest__panel--wide {
    grid-column: 1 / -1;
}

.harvest__hint {
    margin: 0 0 10px;
    color: var(--td-text-color-secondary);
    font-size: 12px;
}

.harvest-action {
    display: flex;
    flex-direction: column;
    gap: 10px;

    &__meta {
        display: flex;
        align-items: center;
        gap: 8px;
    }

    &__row {
        display: flex;
        gap: 10px;
        font-size: 13px;

        span {
            min-width: 70px;
            color: var(--td-text-color-secondary);
        }
    }

    &__diagnosis {
        display: grid;
        grid-template-columns: repeat(2, minmax(0, 1fr));
        gap: 8px;
        padding: 8px 10px;
        border-radius: 8px;
        background: var(--td-bg-color-secondarycontainer);
    }

    &__diag-item {
        display: flex;
        flex-direction: column;
        gap: 2px;
        min-width: 0;

        span {
            color: var(--td-text-color-secondary);
            font-size: 12px;
        }

        p {
            margin: 0;
            font-size: 13px;
            line-height: 1.5;
            overflow-wrap: anywhere;
        }
    }

    &__tip {
        padding: 8px 10px;
        border-radius: 8px;
        background: var(--td-bg-color-secondarycontainer);
        font-size: 13px;
    }

    &__domain {
        display: flex;
        align-items: center;
        gap: 10px;

        span {
            min-width: 70px;
            color: var(--td-text-color-secondary);
        }
    }

    &__ops {
        display: flex;
        justify-content: flex-end;
        gap: 8px;
    }
}
</style>
