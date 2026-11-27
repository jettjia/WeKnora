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
            <t-table size="small" row-key="_key" :data="suggestionRows" :columns="suggestionColumns" max-height="360">
                <template #type="{ row }">
                    <t-tag size="small" variant="light" :theme="tagTheme(row.type)">{{ row.type }}</t-tag>
                </template>
                <template #count="{ row }">
                    <b>{{ row.count }}</b>
                </template>
            </t-table>
        </div>
    </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { getQuestionLogHarvest, type QuestionLogHarvest } from '../api'

const { t } = useI18n()
const data = ref<QuestionLogHarvest | null>(null)
const loading = ref(false)

const valueColumns = computed(() => [
    { colKey: 'value', title: () => t('kg.harvest.tableValue') },
    { colKey: 'count', title: () => t('kg.harvest.tableCount'), width: 90 },
])

const suggestionRows = computed(() => (data.value?.suggestions || []).map((s, i) => ({ ...s, _key: `${s.type}-${i}` })))

const suggestionColumns = computed(() => [
    { colKey: 'type', title: 'Type', width: 140, cell: 'type' },
    { colKey: 'question', title: () => t('kg.harvest.questions') },
    { colKey: 'searchTerm', title: () => t('kg.harvest.searchTerms') },
    { colKey: 'count', title: () => t('kg.harvest.tableCount'), width: 90, cell: 'count' },
    { colKey: 'reason', title: () => t('kg.harvest.tableReason') },
    { colKey: 'action', title: () => t('kg.harvest.tableAction') },
])

function tagTheme(type: string) {
    if (type === 'semantic_mismatch') return 'warning'
    if (type === 'refusal') return 'danger'
    if (type === 'coverage_gap' || type === 'empty_result') return 'primary'
    return 'default'
}

async function load() {
    loading.value = true
    try {
        data.value = await getQuestionLogHarvest()
    } finally {
        loading.value = false
    }
}

onMounted(load)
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
</style>
