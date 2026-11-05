<template>
    <section class="cq-spec">
        <t-checkbox :checked="!!modelValue" @change="toggle">{{ t('kg.c1.configure') }}</t-checkbox>
        <p>{{ t('kg.c1.specHint') }}</p>
        <template v-if="modelValue">
            <label>{{ t('kg.c1.object') }}</label>
            <t-select :aria-label="t('kg.c1.object')" :value="modelValue.objectId" @change="selectObject(String($event))">
                <t-option v-for="o in objects" :key="o.id" :value="o.id" :label="o.name" />
            </t-select>
            <label>{{ t('kg.c1.limit') }}</label>
            <t-input-number :aria-label="t('kg.c1.limit')" :value="modelValue.limit" :min="1" :max="50" :decimal-places="0" @change="patch({ limit: Number($event) })" />
            <h4>{{ t('kg.c1.filters') }} ({{ modelValue.filters.length }}/8)</h4>
            <div v-for="(f, i) in modelValue.filters" :key="i" class="cq-spec-row">
                <t-select :value="f.attributeId" :placeholder="t('kg.c1.attribute')" @change="updateFilter(i, { attributeId: String($event), value: f.value })">
                    <t-option v-for="a in filterAttributes" :key="a.id" :value="a.id" :label="a.name" />
                </t-select>
                <span>=</span>
                <t-input :value="f.value" :maxlength="256" :placeholder="t('kg.c1.filterValue')" @change="updateFilter(i, { attributeId: f.attributeId, value: String($event) })" />
                <t-button variant="text" :aria-label="t('kg.common.delete')" @click="patch({ filters: modelValue.filters.filter((_, n) => n !== i) })">×</t-button>
            </div>
            <t-button size="small" :disabled="modelValue.filters.length >= 8 || !filterAttributes.length" @click="patch({ filters: [...modelValue.filters, { attributeId: '', value: '' }] })">{{ t('kg.c1.addFilter') }}</t-button>
            <h4>{{ t('kg.c1.assertions') }}</h4>
            <div v-for="(a, i) in modelValue.assertions" :key="i" class="cq-spec-row">
                <t-select :value="a.kind" @change="changeAssertion(i, String($event))">
                    <t-option v-for="kind in assertionKinds" :key="kind" :value="kind" :label="t('kg.c1.' + kind)" />
                </t-select>
                <t-select v-if="a.kind === 'column_present'" :value="a.attributeId" :placeholder="t('kg.c1.attribute')" @change="updateAssertion(i, { kind: a.kind, attributeId: String($event) })">
                    <t-option v-for="attr in boundAttributes" :key="attr.id" :value="attr.id" :label="attr.name" />
                </t-select>
                <t-input-number v-if="a.kind === 'sample_min_rows'" :value="a.minimum" :min="1" :max="modelValue.limit" :decimal-places="0" @change="updateAssertion(i, { kind: a.kind, minimum: Number($event) })" />
                <t-button variant="text" :disabled="modelValue.assertions.length <= 1" :aria-label="t('kg.common.delete')" @click="patch({ assertions: modelValue.assertions.filter((_, n) => n !== i) })">×</t-button>
            </div>
            <t-button size="small" :disabled="modelValue.assertions.length >= 16" @click="patch({ assertions: [...modelValue.assertions, { kind: 'non_empty' }] })">{{ t('kg.c1.addAssertion') }}</t-button>
            <p v-if="error" role="alert" class="cq-spec-error">{{ error }}</p>
        </template>
    </section>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { Attribute, CQVerificationSpec, OntObject } from '../api'
import { verificationSpecError } from '../cqVerification'
const props = defineProps<{ modelValue?: CQVerificationSpec | null; objects: OntObject[]; attributes: Attribute[] }>()
const emit = defineEmits<{ (e: 'update:modelValue', value: CQVerificationSpec | null): void }>()
const { t } = useI18n()
const assertionKinds = ['non_empty', 'column_present', 'sample_min_rows'] as const
const boundAttributes = computed(() => props.attributes.filter(a => a.objectId === props.modelValue?.objectId && !!a.bind))
const filterAttributes = computed(() => boundAttributes.value.filter(a => !a.mask))
const error = computed(() => {
    const code = verificationSpecError(props.modelValue, props.objects, props.attributes)
    return code ? t('kg.c1.' + code) : ''
})
function toggle(checked: boolean) {
    emit('update:modelValue', checked ? { format: 1, kind: 'object_query', objectId: '', filters: [], limit: 10, assertions: [{ kind: 'non_empty' }] } : null)
}
function patch(value: Partial<CQVerificationSpec>) {
    if (props.modelValue) emit('update:modelValue', { ...props.modelValue, ...value })
}
function selectObject(objectId: string) {
    // Attribute IDs cannot carry over to a different object.
    patch({ objectId, filters: [], assertions: [{ kind: 'non_empty' }] })
}
function updateFilter(index: number, filter: CQVerificationSpec['filters'][number]) {
    patch({ filters: props.modelValue!.filters.map((f, i) => i === index ? filter : f) })
}
function updateAssertion(index: number, assertion: CQVerificationSpec['assertions'][number]) {
    patch({ assertions: props.modelValue!.assertions.map((a, i) => i === index ? assertion : a) })
}
function changeAssertion(index: number, kind: string) {
    updateAssertion(index, kind === 'column_present' ? { kind, attributeId: '' } : kind === 'sample_min_rows' ? { kind, minimum: 1 } : { kind: 'non_empty' })
}
</script>

<style scoped>
.cq-spec { border-top: 1px solid var(--td-component-border); margin-top: 12px; padding-top: 12px; }
.cq-spec p { color: var(--td-text-color-secondary); font-size: 12px; }
.cq-spec label { display: block; margin: 8px 0; }
.cq-spec-row { display: flex; align-items: center; gap: 8px; margin-bottom: 8px; }
.cq-spec-row > .t-select__wrap { flex: 1; min-width: 0; }
.cq-spec-error { color: var(--td-error-color) !important; }
</style>
