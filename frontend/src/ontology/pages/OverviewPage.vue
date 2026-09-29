<template>
    <div>
        <div class="ov-headrow">
            <div>
                <h2>{{ t('kg.nav.overview') }}</h2>
                <p class="ov-sub">{{ t('kg.engine.note') }}</p>
            </div>
        </div>
        <div class="ov-grid">
            <div class="ov-card" @click="$emit('goto', 'domains')">
                <b>{{ data?.objects ?? 0 }}</b>
                <span>{{ t('kg.dw.objects') }} / {{ t('kg.dw.relations') }} {{ data?.relations ?? 0 }}</span>
            </div>
            <div class="ov-card" @click="$emit('goto', 'connections')">
                <b>{{ data?.connections ?? 0 }}</b>
                <span>{{ t('kg.nav.connections') }} · {{ t('kg.engine.note') }}</span>
            </div>
            <div class="ov-card">
                <b>{{ data?.cqAnswerRate ?? 0 }}%</b>
                <span>{{ t('kg.dw.cqs') }}</span>
            </div>
            <div class="ov-card">
                <b>{{ data?.pendingChanges ?? 0 }}</b>
                <span>{{ t('kg.dw.draftChanges') }}</span>
            </div>
        </div>
        <div class="ov-panel">
            <h4>{{ t('kg.engine.label') }}</h4>
            <div class="ov-kv">
                <t-tag :theme="engineOnline ? 'success' : 'warning'" variant="light" size="small">
                    {{ engineOnline ? t('kg.engine.online') : t('kg.engine.offline') }}
                </t-tag>
                <code v-if="data?.engine?.version">{{ data.engine.version }}</code>
                <span>{{ data?.engine?.storage || t('kg.engine.storage') }}</span>
            </div>
        </div>
    </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { getOverview, type Overview } from '../api'

defineProps<{ engineInfo: unknown }>()
defineEmits<{ (e: 'goto', v: string): void }>()
const { t } = useI18n()
const data = ref<Overview | null>(null)
const engineOnline = computed(() => !!data.value?.engine?.reachable)

onMounted(async () => {
    try {
        data.value = await getOverview()
    } catch {
        data.value = null
    }
})
</script>

<style lang="less" scoped>
.ov-headrow h2 {
    margin: 0;
    font-size: var(--app-text-2xl, 20px);
    font-weight: 600;
}

.ov-sub {
    color: var(--td-text-color-secondary);
    font-size: 13px;
    margin: 4px 0 0;
}

.ov-grid {
    display: grid;
    grid-template-columns: repeat(4, 1fr);
    gap: 12px;
    margin: 16px 0;
}

.ov-card {
    background: var(--td-bg-color-container);
    border: 1px solid var(--td-component-stroke);
    border-radius: 8px;
    padding: 16px;
    cursor: pointer;
    display: flex;
    flex-direction: column;
    gap: 6px;

    &:hover {
        border-color: color-mix(in srgb, var(--td-brand-color) 40%, var(--td-component-stroke));
    }

    b {
        font-size: var(--app-text-3xl, 28px);
    }

    span {
        color: var(--td-text-color-secondary);
        font-size: 12px;
    }
}

.ov-panel {
    border: 1px solid var(--td-component-stroke);
    border-radius: 8px;
    padding: 14px;

    h4 {
        margin: 0 0 8px;
        font-size: 13px;
    }
}

.ov-kv {
    display: flex;
    align-items: center;
    gap: 10px;
    font-size: 13px;
    color: var(--td-text-color-secondary);

    code {
        background: var(--td-bg-color-secondarycontainer, #f3f3f3);
        padding: 1px 6px;
        border-radius: 4px;
    }
}
</style>
