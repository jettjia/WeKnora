<template>
  <t-config-provider :global-config="enConfig"><main>
    <h1>C3 isolated ontology fixture</h1>
    <p v-if="error" role="alert">{{ error }}</p>
    <template v-if="cq">
      <nav>
        <t-button @click="view = 'verification'">Verification components</t-button>
        <t-button @click="view = 'domain'">Domain workbench</t-button>
        <t-button @click="reload">Reload saved configuration</t-button>
      </nav>
      <template v-if="view === 'verification'">
        <CQSpecEditor v-model="spec" :objects="objects" :attributes="attributes" />
        <t-button :disabled="!canEdit" @click="save">Save verification configuration</t-button>
        <t-button :disabled="!canEdit" @click="publish">Publish fixture model</t-button>
        <p role="status">{{ status }}</p>
        <CQEvidence :cq="cq" :can-edit="canEdit" :refresh-key="refresh" />
        <CapabilityPanel :domain-id="ids.domainId" :refresh-key="refresh" />
        <t-button @click="picker = true">Choose binding</t-button>
        <output aria-label="Saved binding">{{ binding }}</output>
        <FieldPicker v-model:visible="picker" :initial-bind="binding" @bind="saveBinding" />
      </template>
      <DomainWorkbench v-else :domain-id="ids.domainId" :my-role="canEdit ? 'owner' : 'viewer'" engine-mode="engine" />
    </template>
  </main></t-config-provider>
</template>
<script setup lang="ts">
import { onMounted, ref } from 'vue'
import enConfig from 'tdesign-vue-next/es/locale/en_US'
import CQEvidence from '../../src/ontology/components/CQEvidence.vue'
import CQSpecEditor from '../../src/ontology/components/CQSpecEditor.vue'
import CapabilityPanel from '../../src/ontology/components/CapabilityPanel.vue'
import FieldPicker from '../../src/ontology/components/FieldPicker.vue'
import DomainWorkbench from '../../src/ontology/components/DomainWorkbench.vue'
import * as api from '../../src/ontology/api'
const ids = ref({ domainId: '', objectId: '', attributeId: '', cqId: '' })
const canEdit = new URLSearchParams(location.search).get('identity') !== 'viewer'
const view = ref('verification')
const cq = ref<api.CQ>()
const spec = ref<api.CQVerificationSpec | null>(null)
const objects = ref<api.OntObject[]>([])
const attributes = ref<api.Attribute[]>([])
const refresh = ref(0), picker = ref(false), binding = ref(''), error = ref(''), status = ref('')
async function reload() {
  try {
    ids.value = await fetch('/__c3/state').then(r => r.json())
    objects.value = await api.listObjects(ids.value.domainId)
    const detail = await api.getObject(ids.value.objectId)
    attributes.value = detail.attributes
    binding.value = detail.attributes.find(a => a.id === ids.value.attributeId)?.bind || ''
    cq.value = (await api.listCQs(ids.value.domainId)).find(c => c.id === ids.value.cqId)
    spec.value = cq.value?.verificationSpec ? JSON.parse(JSON.stringify(cq.value.verificationSpec)) : null
    refresh.value++
  } catch { error.value = 'Fixture load failed' }
}
async function save() {
  await api.updateCQ(ids.value.cqId, { ...cq.value, verificationSpec: spec.value })
  await reload(); status.value = 'Configuration saved'
}
async function publish() {
  const result = await api.publishVersion('C3 browser publication')
  status.value = result.published ? `Published ${result.version}` : 'Publication blocked'
  refresh.value++
}
async function saveBinding(value: string) {
  await api.updateAttribute(ids.value.attributeId, { ...attributes.value.find(a => a.id === ids.value.attributeId), bind: value })
  await reload()
}
onMounted(reload)
</script>
<style>body { margin: 24px; font-family: sans-serif; } main { max-width: 1200px; } nav { display:flex; gap:12px; margin-bottom:20px; } output { margin-left:16px; }</style>
