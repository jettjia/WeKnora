<template>
  <PublishNoteDialog v-model:visible="noteVisible" :loading="publishing" @confirm="publish" />
  <SettingsModalShell
    :visible="visible"
    :title="model?.name || t('semantic.model.add')"
    v-model="currentSection"
    :nav-groups="navGroups"
    :loading="loading"
    :z-index="1000"
    @close="shell.requestClose">
    <template #sidebar-header-extra>
      <span v-if="model" class="status-chip" :class="`is-${model.status || 'draft'}`">
        {{ statusLabel }}<template v-if="model.status === 'published' && model.version"> · v{{ model.version }}</template>
      </span>
    </template>

    <div class="content-wrapper">
      <!-- 基本信息 -->
      <div v-show="currentSection === 'basic'" class="section">
        <div class="section-header">
          <h2>{{ t('semantic.model.editor.basic') }}</h2>
          <p class="section-description">{{ t('semantic.agent.modelScopeDesc') }}</p>
        </div>
        <div class="settings-group">
          <div class="setting-row">
            <div class="setting-info">
              <label>{{ t('semantic.model.name') }}<span v-if="!isPublished" class="required">*</span></label>
              <p class="desc">{{ t('semantic.model.nameHint') }}</p>
            </div>
            <div class="setting-control">
              <t-input v-model="form.name" :status="modelNameError ? 'error' : undefined" :disabled="!canEdit || isPublished" @change="syncNameToDoc" />
              <div v-if="modelNameError" class="model-id-error">{{ modelNameError }}</div>
            </div>
          </div>
          <div class="setting-row">
            <div class="setting-info">
              <label>{{ t('semantic.model.titleField') }}</label>
            </div>
            <div class="setting-control">
              <t-input v-model="form.title" :disabled="!canEdit" />
            </div>
          </div>
          <div class="setting-row">
            <div class="setting-info">
              <label>{{ t('semantic.model.connection') }}<span class="required">*</span></label>
            </div>
            <div class="setting-control">
              <t-select v-model="form.connection_id" :disabled="!canEdit" @change="syncDataSource">
                <t-option v-for="c in connections" :key="c.id" :value="c.id" :label="`${c.title || c.name} (${c.type})`" />
              </t-select>
            </div>
          </div>
          <div class="setting-row setting-row-vertical">
            <div class="setting-info">
              <label>{{ t('semantic.model.description') }}</label>
              <p class="desc">{{ t('semantic.model.editor.basicDesc') }}</p>
            </div>
            <div class="setting-control setting-control-full">
              <t-textarea v-model="form.description" :autosize="{ minRows: 2, maxRows: 4 }" :disabled="!canEdit" />
            </div>
          </div>
        </div>
      </div>

      <!-- 维度 -->
      <div v-show="currentSection === 'dimensions'" class="section">
        <div class="section-header">
          <div class="section-header-row">
            <div>
              <h2>{{ t('semantic.model.editor.dimensions') }}</h2>
              <p class="section-description">{{ t('semantic.model.editor.dimensionsDesc') }}</p>
            </div>
            <t-button v-if="isCube" size="small" variant="outline" :loading="parsingDimensions" :disabled="!canEdit" @click="autoParseDimensions">
              {{ t('semantic.model.editor.autoParseFields') }}
            </t-button>
          </div>
          <p class="parse-hint">{{ t('semantic.model.editor.parseDimensionHint') }}</p>
          <p class="pk-hint">{{ t('semantic.model.editor.primaryKeyHint') }}</p>
          <t-alert v-if="isCube && dimensionRows.length && !hasPrimaryKey" theme="warning" class="section-warning pk-warning">
            {{ t('semantic.model.editor.noPrimaryKeyWarn') }}
          </t-alert>
          <p v-if="parseDimensionError" class="parse-error">{{ parseDimensionError }}</p>
        </div>
        <t-table row-key="_rowKey" :data="dimensionRows" :columns="memberColumns" size="small" max-height="420">
          <template #name="{ row }"><t-input v-model="row.name" size="small" :status="!isValidModelSlug(row.name) ? 'error' : undefined" :disabled="!canEdit" /></template>
          <template #sql="{ row }"><t-input v-model="row.sql" size="small" :disabled="!canEdit" /></template>
          <template #type="{ row }">
            <t-select v-model="row.type" size="small" :disabled="!canEdit">
              <t-option v-for="tp in dimensionTypes" :key="tp" :value="tp" :label="tp" />
            </t-select>
          </template>
          <template #title="{ row }"><t-input v-model="row.title" size="small" :disabled="!canEdit" /></template>
          <template #description="{ row }"><t-input v-model="row.description" size="small" :disabled="!canEdit" /></template>
          <template #primaryKey="{ row }"><t-checkbox v-model="row.primaryKey" :disabled="!canEdit" /></template>
          <template #op="{ row }">
            <t-button size="small" variant="text" theme="danger" :disabled="!canEdit" @click="removeMember('dimensions', row)">
              {{ t('semantic.model.editor.remove') }}
            </t-button>
          </template>
        </t-table>
        <t-button block variant="dashed" class="add-member-btn" :disabled="!canEdit" @click="addMember('dimensions')">
          <template #icon><t-icon name="add" /></template>
          {{ t('semantic.model.editor.addDimension') }}
        </t-button>
      </div>

      <!-- 指标 -->
      <div v-show="currentSection === 'measures'" class="section">
        <div class="section-header">
          <h2>{{ t('semantic.model.editor.measures') }}</h2>
          <p class="section-description">{{ t('semantic.model.editor.measuresDesc') }}</p>
          <t-alert v-if="isCube && !measureRows.length" theme="warning" class="section-warning">
            {{ t('semantic.model.editor.noMeasuresWarn') }}
          </t-alert>
        </div>
        <t-table row-key="_rowKey" :data="measureRows" :columns="memberColumns" size="small" max-height="420">
          <template #name="{ row }"><t-input v-model="row.name" size="small" :status="!isValidModelSlug(row.name) ? 'error' : undefined" :disabled="!canEdit" /></template>
          <template #sql="{ row }"><t-input v-model="row.sql" size="small" :disabled="!canEdit" /></template>
          <template #type="{ row }">
            <t-select v-model="row.type" size="small" :disabled="!canEdit">
              <t-option v-for="tp in measureTypes" :key="tp" :value="tp" :label="tp" />
            </t-select>
          </template>
          <template #title="{ row }"><t-input v-model="row.title" size="small" :disabled="!canEdit" /></template>
          <template #description="{ row }"><t-input v-model="row.description" size="small" :disabled="!canEdit" /></template>
          <template #primaryKey="{ row }"><span /></template>
          <template #op="{ row }">
            <t-button size="small" variant="text" theme="danger" :disabled="!canEdit" @click="removeMember('measures', row)">
              {{ t('semantic.model.editor.remove') }}
            </t-button>
          </template>
        </t-table>
        <t-button block variant="dashed" class="add-member-btn" :disabled="!canEdit" @click="addMember('measures')">
          <template #icon><t-icon name="add" /></template>
          {{ t('semantic.model.editor.addMeasure') }}
        </t-button>
      </div>

      <!-- 关联 -->
      <div v-show="currentSection === 'joins'" class="section">
        <div class="section-header">
          <h2>{{ t('semantic.model.editor.joins') }}</h2>
          <p class="section-description">{{ t('semantic.model.editor.joinsDesc') }}</p>
        </div>
        <t-table row-key="_rowKey" :data="joinRows" :columns="joinColumns" size="small" max-height="420">
          <template #name="{ row }"><t-input v-model="row.name" size="small" :status="!isValidModelSlug(row.name) ? 'error' : undefined" :disabled="!canEdit" /></template>
          <template #sql="{ row }"><t-input v-model="row.sql" size="small" :disabled="!canEdit" /></template>
          <template #relationship="{ row }">
            <t-select v-model="row.relationship" size="small" :disabled="!canEdit">
              <t-option v-for="r in relationships" :key="r" :value="r" :label="r" />
            </t-select>
          </template>
          <template #op="{ row }">
            <t-button size="small" variant="text" theme="danger" :disabled="!canEdit" @click="removeJoin(row)">
              {{ t('semantic.model.editor.remove') }}
            </t-button>
          </template>
        </t-table>
        <t-button block variant="dashed" class="add-member-btn" :disabled="!canEdit" @click="addJoin">
          <template #icon><t-icon name="add" /></template>
          {{ t('semantic.model.editor.addJoin') }}
        </t-button>
      </div>

      <!-- 数据权限 -->
      <div v-show="currentSection === 'groups'" class="section">
        <div class="section-header">
          <h2>{{ t('semantic.model.editor.groups') }}</h2>
          <p class="section-description">{{ t('semantic.model.editor.groupsDesc') }}</p>
        </div>
        <div class="settings-group">
          <div class="setting-row">
            <div class="setting-info">
              <label>{{ t('semantic.model.editor.groups') }}</label>
              <p class="desc">{{ t('semantic.model.editor.groupsHint') }}</p>
            </div>
            <div class="setting-control">
              <t-select v-model="form.allowed_groups" multiple filterable clearable :disabled="!canEdit">
                <t-option v-for="g in groups" :key="g.id" :value="g.name" :label="g.title || g.name" />
              </t-select>
            </div>
          </div>
          <!-- 字段级可见性: 勾选组后可为每组指定可见的成员子集 -->
          <div v-for="gname in form.allowed_groups" :key="gname" class="setting-row">
            <div class="setting-info">
              <label>{{ gname }}</label>
              <p class="desc">{{ t('semantic.model.editor.memberVisPh') }}</p>
            </div>
            <div class="setting-control">
              <t-select v-model="memberVis[gname]" multiple filterable clearable :disabled="!canEdit">
                <t-option v-for="m in allMemberNames" :key="m" :value="m" :label="m" />
              </t-select>
            </div>
          </div>
        </div>
      </div>

      <!-- YAML 源码 -->
      <div v-show="currentSection === 'yaml'" class="section">
        <div class="section-header">
          <h2>{{ t('semantic.model.editor.yamlMode') }}</h2>
          <p class="section-description">{{ t('semantic.model.editor.yamlDesc') }}</p>
        </div>
        <t-textarea v-model="yamlText" class="yaml-editor" :autosize="{ minRows: 16, maxRows: 26 }"
          :disabled="!canEdit" spellcheck="false" />
        <div class="section-actions">
          <t-button size="small" variant="outline" :disabled="!canEdit || !isCube" @click="applyYaml">
            {{ t('semantic.model.editor.applyYaml') }}
          </t-button>
        </div>
      </div>

      <!-- 数据预览 -->
      <div v-show="currentSection === 'preview'" class="section">
        <div class="section-header">
          <h2>{{ t('semantic.model.editor.preview') }}</h2>
          <p class="section-description">{{ t('semantic.model.editor.previewDesc') }}</p>
        </div>
        <div class="preview-toolbar">
          <t-select v-model="previewMeasures" multiple size="small" :placeholder="t('semantic.model.editor.measures')" :disabled="!isPublished" class="preview-select">
            <t-option v-for="m in cube?.measures || []" :key="m.name" :value="previewName(m.name)" :label="m.name" />
          </t-select>
          <t-select v-model="previewDimensions" multiple size="small" :placeholder="t('semantic.model.editor.dimensions')" :disabled="!isPublished" class="preview-select">
            <t-option v-for="d in cube?.dimensions || []" :key="d.name" :value="previewName(d.name)" :label="d.name" />
          </t-select>
          <t-button size="small" theme="primary" :loading="previewing" :disabled="!isPublished" @click="runPreview">
            {{ t('semantic.model.editor.previewRun') }}
          </t-button>
        </div>
        <div v-if="!isPublished" class="preview-hint">{{ t('semantic.model.editor.previewPublishFirst') }}</div>
        <div v-else-if="previewHint" class="preview-hint denied">{{ previewHint }}</div>
        <t-table v-if="previewRows.length" row-key="_idx" :data="previewRows" size="small" max-height="360" :columns="previewColumns" />
        <div v-else-if="previewRan" class="preview-hint">{{ t('semantic.model.editor.previewNoData') }}</div>
      </div>

      <div class="editor-error" v-if="saveError">{{ saveError }}</div>
    </div>

    <template #footer-note>
      <p class="settings-footer-note">
        <t-icon name="info-circle" class="settings-footer-note__icon" />
        <span>{{ t('semantic.model.publishHint') }}</span>
      </p>
    </template>
    <template #footer>
      <t-button variant="outline" @click="shell.requestClose">{{ t('semantic.group.cancel') }}</t-button>
      <t-button v-if="canEdit" variant="outline" :loading="saving" @click="save">{{ t('semantic.model.editor.save') }}</t-button>
      <t-button v-if="canManageThis" theme="primary" :loading="publishing" @click="noteVisible = true">{{ t('semantic.model.publish') }}</t-button>
    </template>
  </SettingsModalShell>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { MessagePlugin } from 'tdesign-vue-next'
import yaml from 'js-yaml'
import PublishNoteDialog from './PublishNoteDialog.vue'
import SettingsModalShell from '@/components/SettingsModalShell.vue'
import { useModalShell } from '@/composables/useModalShell'
import {
  getModel,
  updateModel,
  publishModel,
  previewModel,
  listColumns,
  type ConnectionInfo,
  type DataGroup,
  type SemanticModel
} from './api'
import { columnsToDimensions, parseSourceTable } from './draftFields'
import { isReservedModelSlug, isValidModelSlug } from './modelSlug'

interface MemberRow {
  _rowKey: number
  name: string
  sql: string
  type: string
  title: string
  description: string
  primaryKey: boolean
}
interface JoinRow {
  _rowKey: number
  name: string
  sql: string
  relationship: string
}

const props = defineProps<{
  visible: boolean
  model: SemanticModel | null
  connections: ConnectionInfo[]
  groups: DataGroup[]
  canEdit: boolean
  canPublish: boolean
  currentUserId: string
}>()
const emit = defineEmits<{
  (e: 'update:visible', v: boolean): void
  (e: 'saved', m: SemanticModel): void
  (e: 'published'): void
}>()

const { t } = useI18n()

const visible = computed({
  get: () => props.visible,
  set: v => emit('update:visible', v)
})

const rowKeySeq = ref(0)
const currentSection = ref('basic')
const parsingDimensions = ref(false)
const parseDimensionError = ref('')
const dimensionTypes = ['string', 'number', 'time', 'boolean']
const measureTypes = ['count', 'sum', 'avg', 'min', 'max', 'count_distinct', 'number']

const navGroups = computed(() => {
  const structure = [
    { key: 'dimensions', icon: 'layers', label: t('semantic.model.editor.dimensions') },
    { key: 'measures', icon: 'root-list', label: t('semantic.model.editor.measures') },
    { key: 'joins', icon: 'link', label: t('semantic.model.editor.joins') },
  ]
  const groups: { key: string; label: string; items: { key: string; icon: string; label: string }[] }[] = [
    {
      key: 'base',
      label: t('semantic.agentEditor.groupBase'),
      items: [
        { key: 'basic', icon: 'info-circle', label: t('semantic.model.editor.basic') },
        { key: 'groups', icon: 'usergroup', label: t('semantic.model.editor.groups') },
      ],
    },
  ]
  if (isCube.value) {
    groups.push({ key: 'structure', label: t('semantic.agentEditor.groupStructure'), items: structure })
  }
  groups.push({
    key: 'advanced',
    label: t('semantic.agentEditor.groupAdvanced'),
    items: [
      { key: 'yaml', icon: 'code', label: t('semantic.model.editor.yamlMode') },
      { key: 'preview', icon: 'play-circle', label: t('semantic.model.editor.preview') },
    ],
  })
  return groups
})
const model = ref<SemanticModel | null>(null)
const form = ref({
  name: '',
  title: '',
  description: '',
  connection_id: '',
  allowed_groups: [] as string[]
})
const yamlText = ref('')
const cube = ref<any>({ name: '', title: '', sql: '', data_source: '', measures: [], dimensions: [], joins: [] })
const saveError = ref('')
const saving = ref(false)
const publishing = ref(false)
const noteVisible = ref(false)
const loading = ref(false)
const memberVis = ref<Record<string, string[]>>({})
const previewMeasures = ref<string[]>([])
const previewDimensions = ref<string[]>([])
const previewRows = ref<Record<string, unknown>[]>([])
const previewColumns = ref<{ colKey: string; title: string }[]>([])
const previewing = ref(false)
const previewHint = ref('')
const previewRan = ref(false)

const allMemberNames = computed(() => {
  const names: string[] = []
  for (const d of dimensionRows.value) {
    if (d.name) names.push(d.name)
  }
  for (const m of measureRows.value) {
    if (m.name) names.push(m.name)
  }
  return names
})

const isCube = computed(() => model.value?.kind !== 'view')
const isPublished = computed(() => model.value?.status === 'published')
const canManageThis = computed(() => props.canPublish || model.value?.created_by === props.currentUserId)
const statusLabel = computed(() => {
  const s = model.value?.status
  if (s === 'published') return t('semantic.model.statusPublished')
  if (s === 'publish_failed') return t('semantic.model.statusFailed')
  return t('semantic.model.statusDraft')
})

const modelNameError = computed(() => {
  const name = (form.value.name || '').trim()
  if (!name || isPublished.value) return ''
  if (isReservedModelSlug(name)) return t('semantic.model.createNameReserved')
  if (!isValidModelSlug(name)) return t('semantic.model.createNameInvalid')
  return ''
})

const dimensionRows = ref<MemberRow[]>([])
const hasPrimaryKey = computed(() => dimensionRows.value.some(row => row.primaryKey))
const measureRows = ref<MemberRow[]>([])
const joinRows = ref<JoinRow[]>([])
const relationships = ['one_to_one', 'one_to_many', 'many_to_one', 'many_to_many']

const memberColumns = computed(() => [
  { colKey: 'name', title: t('semantic.model.editor.memberName'), width: 120 },
  { colKey: 'type', title: t('semantic.model.editor.memberType'), width: 110 },
  { colKey: 'sql', title: t('semantic.model.editor.memberSql'), minWidth: 120 },
  { colKey: 'title', title: t('semantic.model.editor.memberTitle'), width: 120 },
  { colKey: 'description', title: t('semantic.model.editor.memberDesc'), minWidth: 120 },
  { colKey: 'primaryKey', title: t('semantic.model.editor.primaryKey'), width: 64 },
  { colKey: 'op', title: '', width: 56 }
])
const joinColumns = computed(() => [
  { colKey: 'name', title: t('semantic.model.editor.memberName'), width: 150 },
  { colKey: 'sql', title: t('semantic.model.editor.memberSql'), minWidth: 300 },
  { colKey: 'relationship', title: t('semantic.model.editor.relationship'), width: 150 },
  { colKey: 'op', title: '', width: 56 }
])

function nextKey() {
  return ++rowKeySeq.value
}

function rowsToMembers(rows: MemberRow[]) {
  return rows.map(r => ({
    name: r.name,
    ...(r.type ? { type: r.type } : {}),
    ...(r.sql ? { sql: r.sql } : {}),
    ...(r.title ? { title: r.title } : {}),
    ...(r.description ? { description: r.description } : {}),
    ...(r.primaryKey ? { primary_key: true } : {})
  }))
}

function membersToRows(members: any[] | undefined): MemberRow[] {
  return (members || []).map(m => ({
    _rowKey: nextKey(),
    name: m.name || '',
    sql: m.sql || '',
    type: m.type || '',
    title: m.title || '',
    description: m.description || '',
    primaryKey: !!m.primary_key
  }))
}

// doc (解析结果) <-> 表单行 双向同步
function applyDocToForm(doc: any) {
  const c = doc.cubes?.[0] || doc.views?.[0] || {}
  cube.value = c
  form.value.name = c.name || ''
  form.value.title = c.title || model.value?.title || ''
  if (c.data_source) {
    const conn = props.connections.find(x => x.name === c.data_source)
    if (conn) form.value.connection_id = conn.id
  }
  dimensionRows.value = membersToRows(c.dimensions)
  measureRows.value = membersToRows(c.measures)
  joinRows.value = (c.joins || []).map((j: any) => ({
    _rowKey: nextKey(),
    name: j.name || '',
    sql: j.sql || '',
    relationship: j.relationship || 'many_to_one'
  }))
}

function buildDoc(): any {
  const c: any = { ...cube.value }
  c.name = form.value.name
  c.title = form.value.title
  if (form.value.description) c.description = form.value.description
  else delete c.description
  const conn = props.connections.find(x => x.id === form.value.connection_id)
  if (conn) c.data_source = conn.name
  c.dimensions = rowsToMembers(dimensionRows.value)
  c.measures = rowsToMembers(measureRows.value)
  c.joins = joinRows.value.map(j => ({ name: j.name, sql: j.sql, relationship: j.relationship }))
  return { cubes: [c] }
}

function docToYaml(doc: any): string {
  return yaml.dump(doc, { lineWidth: 200, noRefs: true })
}

function currentYaml(): string {
  if (currentSection.value === 'yaml' || !isCube.value) return yamlText.value
  return docToYaml(buildDoc())
}

// 关闭时若有未保存修改先确认（与智能体/知识库编辑器一致）
const shell = useModalShell({
  visible: () => props.visible,
  close: () => emit('update:visible', false),
  loading: () => loading.value,
  snapshot: () => ({
    title: form.value.title,
    description: form.value.description,
    connection_id: form.value.connection_id,
    allowed_groups: form.value.allowed_groups,
    member_visibility: memberVis.value,
    draft: currentYaml()
  })
})

watch(
  () => props.visible,
  async v => {
    if (!v || !props.model) return
    saveError.value = ''
    previewRows.value = []
    previewRan.value = false
    previewHint.value = ''
    previewMeasures.value = []
    previewDimensions.value = []
    parseDimensionError.value = ''
    currentSection.value = 'basic'
    loading.value = true
    try {
      model.value = await getModel(props.model.id)
      form.value = {
        name: model.value.name,
        title: model.value.title,
        description: model.value.description || '',
        connection_id: model.value.connection_id,
        allowed_groups: [...(model.value.allowed_groups || [])]
      }
      yamlText.value = model.value.draft_yaml || ''
      try {
        const doc = yaml.load(yamlText.value) as any
        applyDocToForm(doc)
      } catch {
        // 无效 YAML 保持原样，由 YAML 分区报错
      }
    } finally {
      loading.value = false
      shell.markClean()
    }
  }
)

function syncNameToDoc() {
  if (cube.value) cube.value.name = form.value.name
}

function syncDataSource() {
  const conn = props.connections.find(x => x.id === form.value.connection_id)
  if (conn && cube.value) cube.value.data_source = conn.name
}

function addMember(key: 'dimensions' | 'measures') {
  const row: MemberRow = { _rowKey: nextKey(), name: '', sql: '', type: key === 'dimensions' ? 'string' : 'count', title: '', description: '', primaryKey: false }
  ;(key === 'dimensions' ? dimensionRows : measureRows).value.push(row)
}
function removeMember(key: 'dimensions' | 'measures', row: MemberRow) {
  ;(key === 'dimensions' ? dimensionRows : measureRows).value = (
    key === 'dimensions' ? dimensionRows : measureRows
  ).value.filter(r => r._rowKey !== row._rowKey)
}
async function autoParseDimensions() {
  parseDimensionError.value = ''
  const source = parseSourceTable(cube.value?.sql || '')
  if (!form.value.connection_id || !source) {
    parseDimensionError.value = t('semantic.model.editor.parseSourceMissing')
    MessagePlugin.warning(parseDimensionError.value)
    return
  }
  parsingDimensions.value = true
  try {
    const response = await listColumns(form.value.connection_id, source.schema, source.table)
    const dimensions = columnsToDimensions(response.columns || [])
    if (!dimensions.length) {
      parseDimensionError.value = t('semantic.model.editor.parseFieldsEmpty')
      MessagePlugin.warning(parseDimensionError.value)
      return
    }
    dimensionRows.value = dimensions.map(item => ({ _rowKey: nextKey(), ...item }))
    MessagePlugin.success(t('semantic.model.editor.parseFieldsSuccess', { n: dimensions.length }))
  } catch (e: any) {
    const detail = e?.message || t('semantic.operationFailed')
    parseDimensionError.value = t('semantic.model.editor.parseFieldsFailed', { err: detail })
    MessagePlugin.error(parseDimensionError.value)
  } finally {
    parsingDimensions.value = false
  }
}

function addJoin() {
  joinRows.value.push({ _rowKey: nextKey(), name: '', sql: '', relationship: 'many_to_one' })
}
function removeJoin(row: JoinRow) {
  joinRows.value = joinRows.value.filter(r => r._rowKey !== row._rowKey)
}

function applyYaml() {
  try {
    const doc = yaml.load(yamlText.value) as any
    applyDocToForm(doc)
    if (doc?.cubes?.[0]?.name) form.value.name = doc.cubes[0].name
    saveError.value = ''
  } catch (e: any) {
    saveError.value = t('semantic.model.editor.yamlInvalid', { err: e?.message || '' })
  }
}

async function save(): Promise<SemanticModel | null> {
  saving.value = true
  saveError.value = ''
  try {
    if (modelNameError.value) {
      currentSection.value = 'basic'
      saveError.value = modelNameError.value
      return null
    }
    const invalidMember = [...dimensionRows.value, ...measureRows.value].find(row => !isValidModelSlug(row.name))
    if (invalidMember) {
      currentSection.value = dimensionRows.value.includes(invalidMember) ? 'dimensions' : 'measures'
      saveError.value = t('semantic.model.editor.memberNameInvalid', { name: invalidMember.name || '—' })
      return null
    }
    const invalidJoin = joinRows.value.find(row => !isValidModelSlug(row.name))
    if (invalidJoin) {
      currentSection.value = 'joins'
      saveError.value = t('semantic.model.editor.joinNameInvalid', { name: invalidJoin.name || '—' })
      return null
    }
    const updated = await updateModel(model.value!.id, {
      title: form.value.title,
      description: form.value.description,
      connection_id: form.value.connection_id,
      kind: model.value!.kind,
      draft_yaml: currentYaml(),
      allowed_groups: form.value.allowed_groups,
      member_visibility: JSON.stringify(memberVis.value),
      expected_version: model.value?.version || 0
    })
    model.value = updated
    emit('saved', updated)
    shell.markClean()
    MessagePlugin.success(t('semantic.model.editor.saved'))
    return updated
  } catch (e: any) {
    saveError.value = t('semantic.model.editor.saveFailed', { err: e?.message || t('semantic.operationFailed') })
    return null
  } finally {
    saving.value = false
  }
}

async function publish(note: string) {
  publishing.value = true
  noteVisible.value = false
  try {
    const saved = await save()
    if (!saved) return
    const resp = await publishModel(saved.id, note)
    MessagePlugin.success(t('semantic.model.publishOk', { n: resp.version }))
    model.value = { ...model.value!, status: 'published', version: resp.version }
    emit('published')
  } catch (e: any) {
    const message = t('semantic.model.publishFail', { err: e?.message || t('semantic.operationFailed') })
    saveError.value = message
    MessagePlugin.error(message)
    emit('published')
  } finally {
    publishing.value = false
  }
}

function previewName(member: string) {
  return `${model.value?.name}.${member}`
}

async function runPreview() {
  previewing.value = true
  previewHint.value = ''
  try {
    const resp = await previewModel(model.value!.id, {
      measures: previewMeasures.value,
      dimensions: previewDimensions.value,
      limit: 100
    })
    previewRows.value = (resp.data || []).map((r, i) => ({ _idx: i, ...r }))
    const keys = Object.keys(previewRows.value[0] || {}).filter(k => k !== '_idx')
    previewColumns.value = keys.map(k => ({ colKey: k, title: k }))
    previewRan.value = true
    if (resp.hint) previewHint.value = resp.hint
  } catch (e: any) {
    previewHint.value = t('semantic.model.editor.previewFailed', { err: e?.message || t('semantic.operationFailed') })
    previewRan.value = true
  } finally {
    previewing.value = false
  }
}
</script>

<style scoped>
/* 内容区: 与 AgentEditorModal / KnowledgeBaseEditorModal 一致 —— 无卡片边框,
   只用分组标题 + 细分隔线, 避免"面板里再套一层卡片"的盒子感。 */
.content-wrapper {
  flex: 1;
  overflow-y: auto;
  min-height: 0;
  padding: 28px 40px 48px;
  box-sizing: border-box;
}

.section {
  width: 100%;
}

.section-header {
  margin-bottom: 20px;
}

.section-header h2 {
  margin: 0 0 6px;
  font-size: var(--app-text-3xl);
  font-weight: 600;
  color: var(--td-text-color-primary);
}

.section-header .section-description {
  margin: 0;
  font-size: var(--app-text-base);
  color: var(--td-text-color-secondary);
  line-height: 1.5;
}

.section-header-row {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 16px;
}

.parse-hint {
  margin: 8px 0 0;
  color: var(--td-text-color-secondary);
  font-size: var(--app-text-sm);
}

.parse-error {
  margin: 8px 0 0;
  color: var(--td-error-color);
  font-size: var(--app-text-sm);
}

.pk-hint {
  margin: 6px 0 0;
  color: var(--td-text-color-secondary);
  font-size: var(--app-text-sm);
}

.pk-warning {
  margin-top: 10px;
}

/* 新增按钮放在列表下方（与智能体编辑器的"添加"惯例一致），
   避免与右上角关闭按钮重叠。 */
.add-member-btn {
  margin-top: 12px;
}

.section-actions {
  display: flex;
  justify-content: flex-end;
  margin-top: 8px;
}

.settings-group {
  display: flex;
  flex-direction: column;
}

.setting-row {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 24px;
  padding: 16px 0;
  border-bottom: 1px solid var(--td-component-stroke);
  min-width: 0;
}

.setting-row:last-child {
  border-bottom: none;
}

.setting-row-vertical {
  flex-direction: column;
  gap: 12px;
}

.setting-info {
  flex: 0 0 42%;
  max-width: 42%;
  min-width: 0;
}

.setting-row-vertical .setting-info {
  max-width: 100%;
}

.setting-info label {
  display: block;
  margin-bottom: 4px;
  font-size: var(--app-text-lg);
  font-weight: 500;
  color: var(--td-text-color-primary);
}

.setting-info label .required {
  color: var(--td-error-color);
  margin-left: 2px;
}

.setting-info .desc {
  margin: 0;
  font-size: var(--app-text-md);
  color: var(--td-text-color-secondary);
  line-height: 1.5;
}

.setting-control {
  flex: 1 1 58%;
  min-width: 0;
  max-width: 58%;
  display: flex;
  justify-content: flex-end;
  align-items: flex-start;
}

.setting-control-full {
  width: 100%;
  min-width: 100%;
  max-width: 100%;
  justify-content: flex-start;
}

.setting-control :deep(.t-input),
.setting-control :deep(.t-select),
.setting-control :deep(.t-textarea),
.setting-control :deep(.t-select-input) {
  width: 100%;
  min-width: 0;
}

.status-chip {
  display: inline-block;
  margin-top: 6px;
  padding: 0 6px;
  border-radius: var(--app-radius-sm);
  font-size: var(--app-text-xs);
  line-height: 18px;
  color: var(--td-text-color-secondary);
  background: var(--td-bg-color-secondarycontainer);
}

.status-chip.is-published {
  color: var(--td-success-color);
  background: var(--td-success-color-light);
}

.status-chip.is-publish_failed {
  color: var(--td-error-color);
  background: var(--td-error-color-light);
}

.yaml-editor :deep(textarea) {
  font-family: var(--app-font-family-mono);
  font-size: 12px;
  line-height: 1.5;
}

.preview-toolbar {
  display: flex;
  gap: 8px;
  align-items: center;
  margin-bottom: 8px;
}

.preview-select {
  width: 240px;
}

.preview-hint {
  font-size: 12px;
  color: var(--td-text-color-placeholder);
  margin-bottom: 8px;
}

.preview-hint.denied {
  color: var(--td-error-color);
}

.model-id-error {
  margin-top: 6px;
  color: var(--td-error-color);
  font-size: 12px;
  line-height: 1.5;
}

.editor-error {
  margin-top: 8px;
  color: var(--td-error-color);
  font-size: 13px;
  white-space: pre-wrap;
}
</style>