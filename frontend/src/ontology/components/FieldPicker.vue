<template>
    <t-dialog :visible="visible" :header="t('kg.picker.title')" width="520px" :close-on-overlay-click="false"
        :confirm-btn="{ content: t('kg.picker.confirm'), disabled: !canConfirm }" @confirm="confirm"
        @close="$emit('update:visible', false)">
        <div class="fp-body">
            <div class="fp-row">
                <label>{{ t('kg.picker.conn') }}</label>
                <t-select v-model="selConn" filterable :placeholder="t('kg.picker.conn')" @change="onConnChange">
                    <t-option v-for="c in conns" :key="c.id" :value="c.id" :label="c.name" />
                </t-select>
            </div>
            <div class="fp-row">
                <label>{{ t('kg.picker.table') }}</label>
                <t-select v-model="selTable" filterable :placeholder="t('kg.picker.table')" @change="selField = ''">
                    <t-option v-for="tb in tables" :key="tb" :value="tb" :label="tb" />
                </t-select>
            </div>
            <div class="fp-row">
                <label>{{ t('kg.picker.field') }}</label>
                <t-input v-model="filter" :placeholder="t('kg.picker.filter')" clearable class="fp-filter" />
                <t-select v-model="selField" filterable :placeholder="t('kg.picker.field')">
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
import { connectionsForPicker, type SnapshotTable } from '../api'

const props = defineProps<{ visible: boolean; initialBind?: string }>()
const emit = defineEmits<{ (e: 'update:visible', v: boolean): void; (e: 'bind', v: string): void }>()
const { t } = useI18n()

interface PickerConn {
    id: string
    name: string
    kind: string
    status: string
    structure: SnapshotTable[]
}

const conns = ref<PickerConn[]>([])
const selConn = ref('')
const selTable = ref('')
const selField = ref('')
const filter = ref('')

watch(() => props.visible, async (v) => {
    if (!v) return
    if (!conns.value.length) {
        try {
            conns.value = await connectionsForPicker()
        } catch {
            conns.value = []
        }
    }
    // 预填既有绑定 "连接.表.字段"
    if (props.initialBind) {
        const [cn, tb, fd] = props.initialBind.split('.')
        const hit = conns.value.find((c) => c.name === cn)
        if (hit) {
            selConn.value = hit.id
            selTable.value = tb || ''
            selField.value = fd || ''
        }
    } else {
        selConn.value = ''
        selTable.value = ''
        selField.value = ''
    }
})

const tables = computed(() => {
    const c = conns.value.find((x) => x.id === selConn.value)
    return c ? c.structure.map((t) => t.name) : []
})

const fields = computed(() => {
    const c = conns.value.find((x) => x.id === selConn.value)
    const tb = c?.structure.find((t) => t.name === selTable.value)
    const kw = filter.value.trim().toLowerCase()
    const cols = (tb?.columns || []).map((c2) => c2.name)
    return kw ? cols.filter((f) => f.toLowerCase().includes(kw)) : cols
})

const canConfirm = computed(() => selConn.value && selTable.value && selField.value)

function onConnChange() {
    selTable.value = ''
    selField.value = ''
}

function confirm() {
    const c = conns.value.find((x) => x.id === selConn.value)
    if (!c) return
    emit('bind', `${c.name}.${selTable.value}.${selField.value}`)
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
