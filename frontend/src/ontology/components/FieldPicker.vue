<template>
    <t-dialog :visible="visible" :header="t('kg.picker.title')" width="520px" :close-on-overlay-click="false"
        :confirm-btn="{ content: t('kg.picker.confirm'), disabled: !canConfirm }" @confirm="confirm"
        @close="$emit('update:visible', false)">
        <div class="fp-body">
            <div class="fp-row">
                <label>{{ t('kg.picker.conn') }}</label>
                <t-select :aria-label="t('kg.picker.conn')" v-model="selConn" filterable :placeholder="t('kg.picker.conn')" @change="onConnChange">
                    <t-option v-for="c in conns" :key="c.id" :value="c.id" :label="c.name" />
                </t-select>
            </div>
            <div class="fp-row">
                <label>{{ t('kg.picker.table') }}</label>
                <t-select :aria-label="t('kg.picker.table')" v-model="selTable" filterable :placeholder="t('kg.picker.table')" @change="selField = ''">
                    <t-option v-for="tb in tables" :key="tb.key" :value="tb.key" :disabled="tb.disabled"
                        :label="tb.label + (tb.reason ? ' — ' + t('kg.c1.reasons.' + tb.reason) : '')" />
                </t-select>
            </div>
            <div class="fp-row">
                <label>{{ t('kg.picker.field') }}</label>
                <t-input v-model="filter" :placeholder="t('kg.picker.filter')" clearable class="fp-filter" />
                <t-select :aria-label="t('kg.picker.field')" v-model="selField" filterable :placeholder="t('kg.picker.field')">
                    <t-option v-for="f in fields" :key="f" :value="f" :label="f" />
                </t-select>
            </div>
            <p class="fp-note">{{ t('kg.picker.doctrine') }}</p>
        </div>
    </t-dialog>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { connectionsForPicker, type PickerConnection } from '../api'
import { safeColumnNames, safeTableCandidate, tableCandidates } from '../tableCandidates'

const props = defineProps<{ visible: boolean; initialBind?: string }>()
const emit = defineEmits<{ (e: 'update:visible', v: boolean): void; (e: 'bind', v: string): void }>()
const { t } = useI18n()

const conns = ref<PickerConnection[]>([])
const loading = ref(false)
let request = 0
const selConn = ref('')
const selTable = ref('')
const selField = ref('')
const filter = ref('')

watch(() => props.visible, async (v) => {
    const seq = ++request
    selConn.value = ''
    selTable.value = ''
    selField.value = ''
    filter.value = ''
    if (!v) return
    loading.value = true
    try {
        const result = await connectionsForPicker()
        if (seq !== request || !props.visible) return
        conns.value = result
        // Prefill only a uniquely resolved three-part binding. The saved mapping
        // is never changed by opening, cancelling, or rejecting the picker.
        const parts = (props.initialBind || '').split('.')
        if (parts.length !== 3) return
        const [cn, tb, fd] = parts
        const matches = conns.value.filter(c => c.name === cn)
        if (matches.length !== 1) return
        const hit = matches[0]
        selConn.value = hit.id
        const candidate = safeTableCandidate(hit, tb)
        if (!candidate) return
        selTable.value = candidate.key
        if (safeColumnNames(hit, candidate.table).includes(fd)) selField.value = fd
    } catch {
        if (seq === request) conns.value = []
    } finally {
        if (seq === request) loading.value = false
    }
}, { immediate: true })

const connection = computed(() => conns.value.find(x => x.id === selConn.value))
const tables = computed(() => tableCandidates(connection.value))
const selectedTable = computed(() => tables.value.find(candidate => candidate.key === selTable.value && !candidate.disabled))
const columns = computed(() => safeColumnNames(connection.value, selectedTable.value?.table))
const fields = computed(() => {
    const kw = filter.value.trim().toLowerCase()
    return kw ? columns.value.filter(f => f.toLowerCase().includes(kw)) : columns.value
})

const canConfirm = computed(() => !loading.value && !!connection.value &&
    conns.value.filter(c => c.name === connection.value?.name).length === 1 &&
    !!selectedTable.value && columns.value.includes(selField.value))

function onConnChange() {
    selTable.value = ''
    selField.value = ''
}

function confirm() {
    const c = connection.value
    const table = selectedTable.value
    if (!canConfirm.value || !c || !table) return
    emit('bind', `${c.name}.${table.name}.${selField.value}`)
    emit('update:visible', false)
}
</script>

<style lang="less" scoped>
.fp-row {
    display: flex;
    align-items: center;
    gap: 8px;
    margin-bottom: 12px;

    label {
        width: 88px;
        flex-shrink: 0;
        color: var(--td-text-color-secondary);
        font-size: 13px;
    }

    .t-select {
        flex: 1;
    }
}

.fp-filter {
    width: 150px;
    flex-shrink: 0;
}

.fp-note {
    color: var(--td-text-color-secondary);
    font-size: var(--app-text-xs, 11px);
    margin: 4px 0 0;
}
</style>
