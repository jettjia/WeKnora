<template>
  <div class="models-tab">
    <div v-if="loadError" class="load-error" role="alert">
      <span>{{ t('semantic.model.loadFailed', { err: loadError }) }}</span>
      <t-button size="small" variant="outline" :loading="loading" @click="load">{{ t('common.refresh') }}</t-button>
    </div>
    <!-- 卡片网格: 对齐知识库/智能体列表的卡片语言 -->
    <div v-if="loading" class="card-grid">
      <div v-for="n in 6" :key="'skel-' + n" class="kb-style-card is-skeleton">
        <div class="card-header"><t-skeleton animation="gradient" :row-col="[{ width: '60%', height: '20px' }]" /></div>
        <div class="card-content"><t-skeleton animation="gradient" :row-col="[{ width: '100%', height: '14px' }, { width: '80%', height: '14px' }]" /></div>
        <div class="card-bottom"><t-skeleton animation="gradient" :row-col="[[{ width: '28px', height: '28px', type: 'rect' }, { width: '28px', height: '28px', type: 'rect' }]]" /></div>
      </div>
    </div>
    <div v-else-if="visibleModels.length" class="card-grid">
      <div v-for="m in visibleModels" :key="m.id" class="kb-style-card model-card" @click="openEditor(m)">
        <button type="button" class="kb-favorite-star" :class="{ 'is-favorited': isFavorited(m) }"
          @click.stop="toggleFavorite(m, $event)">
          <t-icon :name="isFavorited(m) ? 'star-filled' : 'star'" size="14px" />
        </button>
        <div class="card-header">
          <span class="card-title" :title="m.name">
            <span class="card-title-text">{{ m.title || m.name }}</span>
            <span class="card-slug">{{ m.name }}</span>
          </span>
          <t-popup overlay-class-name="card-more-popup" trigger="click" destroy-on-close placement="bottom-right">
            <div class="more-wrap" @click.stop>
              <img class="more-icon" src="@/assets/img/more.png" alt="" />
            </div>
            <template #content>
              <div class="popup-menu" @click.stop>
                <div class="popup-menu-item" @click.stop="openEditor(m)">
                  <t-icon class="menu-icon" name="edit" />
                  <span>{{ t('semantic.model.editor.basic') }}</span>
                </div>
                <div class="popup-menu-item" @click.stop="openVersions(m)">
                  <t-icon class="menu-icon" name="history" />
                  <span>{{ t('semantic.model.versions') }}</span>
                </div>
                <div class="popup-menu-item" @click.stop="openShare(m)">
                  <t-icon class="menu-icon" name="share" />
                  <span>{{ t('semantic.model.share') }}</span>
                </div>
                <template v-if="canManageModel(m)">
                  <div class="popup-menu-item" @click.stop="publish(m)">
                    <t-icon class="menu-icon" name="cloud-upload" />
                    <span>{{ t('semantic.model.publish') }}</span>
                  </div>
                  <div v-if="m.status === 'published'" class="popup-menu-item" @click.stop="unpublish(m)">
                    <t-icon class="menu-icon" name="cloud-download" />
                    <span>{{ t('semantic.model.unpublish') }}</span>
                  </div>
                  <div class="popup-menu-item delete" @click.stop="confirmDelete(m)">
                    <t-icon class="menu-icon" name="delete" />
                    <span>{{ t('semantic.model.delete') }}</span>
                  </div>
                </template>
              </div>
            </template>
          </t-popup>
        </div>

        <div class="card-content">
          <div class="card-description">
            {{ m.description || t('semantic.model.noDescription') }}
          </div>
          <div v-if="m.status === 'publish_failed' && m.last_error" class="card-error" :title="m.last_error">
            {{ m.last_error }}
          </div>
        </div>

        <div class="card-bottom">
          <div class="bottom-left">
            <t-tooltip :content="statusLabel(m.status)" placement="top">
              <div class="feature-badge" :class="m.status">
                <t-icon :name="m.status === 'published' ? 'check-circle' : m.status === 'publish_failed' ? 'error-circle' : 'edit-1'" size="14px" />
                <span class="badge-text">{{ statusLabel(m.status) }}</span>
              </div>
            </t-tooltip>
            <div class="feature-badge conn-badge">
              <t-icon name="server" size="14px" />
              <span class="badge-text">{{ connTitle(m.connection_id) }}</span>
            </div>
          </div>
          <div class="bottom-right">
            <span v-if="m.version" class="card-time">v{{ m.version }}</span>
            <span class="card-time">{{ shortTime(m.updated_at) }}</span>
          </div>
        </div>
      </div>
    </div>

    <!-- 空状态: 与知识库列表同款 EmptyState (搜索无结果给清空入口) -->
    <EmptyState v-else-if="hasKeyword" icon="search" :title="t('common.noResult')">
      <t-button variant="outline" @click="emit('clearSearch')">{{ t('common.clear') }}</t-button>
    </EmptyState>
    <EmptyState v-else :image="uploadImg" :title="emptyText">
      <t-button v-if="spaceSelection === 'all' && canEdit && connections.length" class="empty-state-btn" @click="openCreate">
        <template #icon><t-icon name="add" /></template>
        {{ t('semantic.model.add') }}
      </t-button>
    </EmptyState>

    <!-- 发布说明 -->
    <PublishNoteDialog v-model:visible="noteVisible" @confirm="doPublish" />

    <!-- 新建对话框: 从表生成 / 空白 -->
    <t-dialog v-model:visible="createVisible" :header="t('semantic.model.add')" width="560px" @confirm="create">
      <t-form label-width="110px" label-align="right">
        <t-form-item :label="t('semantic.model.connection')">
          <t-select v-model="createForm.connection_id" @change="onConnChange">
            <t-option v-for="c in connections" :key="c.id" :value="c.id" :label="`${c.title || c.name} (${c.type})`" />
          </t-select>
        </t-form-item>
        <t-form-item :label="t('semantic.model.fromTable')">
          <t-cascader
            v-model="createForm.tableRef"
            :options="tableOptions"
            check-strictly
            clearable
            :placeholder="t('semantic.model.chooseTable')"
            :disabled="!createForm.connection_id"
          />
        </t-form-item>
        <t-form-item :label="t('semantic.model.blank')">
          <t-switch v-model="createForm.blank" />
        </t-form-item>
        <t-form-item :label="t('semantic.model.titleField')">
          <t-input v-model="createForm.title" :placeholder="t('semantic.model.titleFieldPh')" />
        </t-form-item>
        <t-form-item :label="t('semantic.model.createName')">
          <div>
            <t-input v-model="createForm.name" :placeholder="t('semantic.model.createNamePh')" :status="createNameError ? 'error' : undefined" />
            <div class="create-hint-inline">{{ t('semantic.model.createNameHint') }}</div>
            <div v-if="createNameError" class="create-error">{{ createNameError }}</div>
          </div>
        </t-form-item>
      </t-form>
      <div class="create-hint">{{ t('semantic.model.publishHint') }}</div>
    </t-dialog>

    <!-- 版本历史 -->
    <t-drawer v-model:visible="versionsVisible" :header="t('semantic.model.versions')" size="480px" attach="body" :z-index="3000" :footer="false">
      <t-list v-if="versions.length">
        <t-list-item v-for="v in versions" :key="v.id">
          <div class="version-row">
            <div>
              <div class="version-title">v{{ v.version }}</div>
              <div class="version-note">{{ v.note || '-' }}</div>
              <div class="version-meta">{{ v.published_by }} · {{ v.published_at }}</div>
            </div>
            <t-button v-if="canManageModel(editing!)" size="small" variant="outline" @click="rollback(v)">
              {{ t('semantic.model.rollback') }}
            </t-button>
          </div>
        </t-list-item>
      </t-list>
      <t-empty v-else />
    </t-drawer>

    <ModelEditor
      v-model:visible="editorVisible"
      :model="editing"
      :connections="connections"
      :groups="groups"
      :can-edit="canEdit"
      :can-publish="canPublish"
      :current-user-id="currentUserId"
      @saved="onSaved"
      @published="reloadAfterPublish"
    />
      <ShareModelDialog ref="shareDialogRef" :orgs="shareOrgs" />

</div>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { MessagePlugin, DialogPlugin } from 'tdesign-vue-next'
import {
  listTables,
  generateDraft,
  listModels,
  createModel,
  deleteModel,
  publishModel,
  unpublishModel,
  listVersions,
  rollbackModel,
  type ConnectionInfo,
  type DataGroup,
  type ModelVersion,
  type SemanticModel,
  type TableRef, shareModel, unshareModel, listModelShares } from './api'
import { listMyOrganizations } from '@/api/organization'
import { isReservedModelSlug, isValidModelSlug } from './modelSlug'
import ShareModelDialog from './ShareModelDialog.vue'
import ModelEditor from './ModelEditor.vue'
import PublishNoteDialog from './PublishNoteDialog.vue'
import EmptyState from '@/components/EmptyState.vue'
import uploadImg from '@/assets/img/upload.svg'
import { listFavorites, addFavorite, removeFavorite } from '@/api/user-favorites'
import { useAuthStore } from '@/stores/auth'

const props = defineProps<{
  connections: ConnectionInfo[]
  groups: DataGroup[]
  spaceSelection: string
  search?: string
  canEdit: boolean
  canPublish: boolean
  currentUserId: string
  cubeReady: boolean
}>()
const emit = defineEmits<{ (e: 'changed'): void; (e: 'clearSearch'): void }>()

const { t } = useI18n()
const authStore = useAuthStore()

const models = ref<SemanticModel[]>([])
const loading = ref(true)
const loadError = ref('')
const createVisible = ref(false)
const createForm = ref<{ connection_id: string; tableRef: string[]; blank: boolean; title: string; name: string }>({
  connection_id: '',
  tableRef: [],
  blank: false,
  title: '',
  name: ''
})
const createNameError = ref('')
const tableOptions = ref<{ label: string; value: string; children?: { label: string; value: string }[] }[]>([])
const generating = ref(false)
const editorVisible = ref(false)
const editing = ref<SemanticModel | null>(null)
const noteVisible = ref(false)
const publishTarget = ref<SemanticModel | null>(null)
const versionsVisible = ref(false)
const versions = ref<ModelVersion[]>([])

// ---- 收藏 (复用平台 user_resource_favorites, type=semantic_model) ----
const favoriteIds = ref<Set<string>>(new Set())

async function loadFavorites() {
  try {
    const resp = await listFavorites('semantic_model')
    favoriteIds.value = new Set((resp.data || []).map(f => f.resource_id))
  } catch {
    favoriteIds.value = new Set()
  }
}
loadFavorites()

function isFavorited(m: SemanticModel) {
  return favoriteIds.value.has(m.id)
}

async function toggleFavorite(m: SemanticModel, ev: Event) {
  ev.stopPropagation()
  try {
    if (isFavorited(m)) {
      await removeFavorite('semantic_model', m.id)
      favoriteIds.value.delete(m.id)
    } else {
      await addFavorite('semantic_model', m.id)
      favoriteIds.value.add(m.id)
    }
    favoriteIds.value = new Set(favoriteIds.value)
  } catch (e: any) {
    MessagePlugin.error(e?.message || t('semantic.operationFailed'))
  }
}

// 最近查看: 本地记录 (与知识库 recents 同思路, 轻量实现)
const RECENT_KEY = 'semantic_recent_models'
const recentIds = ref<string[]>([])
try {
  recentIds.value = JSON.parse(localStorage.getItem(RECENT_KEY) || '[]')
} catch { /* ignore */ }

function markRecent(m: SemanticModel) {
  recentIds.value = [m.id, ...recentIds.value.filter(id => id !== m.id)].slice(0, 10)
  localStorage.setItem(RECENT_KEY, JSON.stringify(recentIds.value))
}

// 侧栏视图过滤 (all | favorites | recents | mine) + 页头搜索框 (全视图生效)
const visibleModels = computed(() => {
  let base: SemanticModel[]
  if (props.spaceSelection === 'favorites') {
    base = models.value.filter(m => favoriteIds.value.has(m.id))
  } else if (props.spaceSelection === 'mine') {
    const uid = authStore.currentUserId
    base = models.value.filter(m => m.created_by === uid)
  } else if (props.spaceSelection === 'recents') {
    const order = new Map(recentIds.value.map((id, i) => [id, i]))
    base = models.value
      .filter(m => order.has(m.id))
      .sort((a, b) => (order.get(a.id) || 0) - (order.get(b.id) || 0))
  } else {
    base = models.value
  }
  const kw = (props.search || '').trim().toLowerCase()
  if (!kw) return base
  return base.filter(m => `${m.title || ''} ${m.name} ${m.description || ''}`.toLowerCase().includes(kw))
})
const hasKeyword = computed(() => !!(props.search || '').trim())

const emptyText = computed(() => {
  if (props.spaceSelection === 'favorites') return t('semantic.model.emptyFavorites')
  if (props.spaceSelection === 'recents') return t('semantic.model.emptyRecents')
  return t('semantic.model.empty')
})

const count = computed(() => models.value.length)
const currentUserId = computed(() => props.currentUserId)

function canManageModel(m: SemanticModel) {
  return m.created_by === currentUserId.value || props.canPublish
}
const favoritesCount = computed(() => models.value.filter(m => favoriteIds.value.has(m.id)).length)
const mineCount = computed(() => models.value.filter(m => m.created_by === authStore.currentUserId).length)
defineExpose({ openCreate, count, favoritesCount, mineCount, models })

function statusLabel(s: string) {
  if (s === 'published') return t('semantic.model.statusPublished')
  if (s === 'publish_failed') return t('semantic.model.statusFailed')
  return t('semantic.model.statusDraft')
}
function connTitle(id: string) {
  const c = props.connections.find(x => x.id === id)
  return c ? c.title || c.name : '-'
}
function shortTime(ts: string) {
  return ts ? ts.slice(5, 16) : ''
}

async function load() {
  loading.value = true
  loadError.value = ''
  try {
    const resp = await listModels()
    models.value = resp.models || []
  } catch (e: any) {
    loadError.value = e?.message || t('semantic.operationFailed')
  } finally {
    loading.value = false
  }
}
load()

watch(
  () => props.connections,
  () => load(),
  { deep: true }
)

function openCreate() {
  createForm.value = { connection_id: props.connections[0]?.id || '', tableRef: [], blank: false, title: '', name: '' }
  createNameError.value = ''
  createVisible.value = true
  if (createForm.value.connection_id) onConnChange(createForm.value.connection_id)
}

async function onConnChange(connId: string) {
  if (!connId) return
  generating.value = true
  try {
    const resp = await listTables(connId)
    const bySchema: Record<string, TableRef[]> = {}
    for (const tb of resp.tables || []) {
      ;(bySchema[tb.schema] ||= []).push(tb)
    }
    tableOptions.value = Object.entries(bySchema).map(([schema, tables]) => ({
      label: schema,
      value: schema,
      children: tables.map(tb => ({ label: tb.name, value: tb.name }))
    }))
  } catch (e: any) {
    MessagePlugin.error(e?.message || t('semantic.operationFailed'))
  } finally {
    generating.value = false
  }
}

async function create() {
  if (!createForm.value.connection_id) {
    MessagePlugin.warning(t('semantic.model.chooseConn'))
    return
  }
  const wanted = createForm.value.name.trim()
  createNameError.value = ''
  if (wanted && isReservedModelSlug(wanted)) {
    createNameError.value = t('semantic.model.createNameReserved')
    MessagePlugin.warning(createNameError.value)
    return
  }
  if (wanted && !isValidModelSlug(wanted)) {
    createNameError.value = t('semantic.model.createNameInvalid')
    MessagePlugin.warning(createNameError.value)
    return
  }
  if (wanted && models.value.some(model => model.name === wanted)) {
    createNameError.value = t('semantic.model.createNameDuplicate', { name: wanted })
    MessagePlugin.warning(createNameError.value)
    return
  }
  generating.value = true
  try {
    let draftYaml = ''
    if (!createForm.value.blank && createForm.value.tableRef.length >= 1) {
      const [schema, table] =
        createForm.value.tableRef.length === 2
          ? [createForm.value.tableRef[0], createForm.value.tableRef[1]]
          : ['', createForm.value.tableRef[0]]
      const resp = await generateDraft(createForm.value.connection_id, schema, table)
      draftYaml = resp.yaml
    } else {
      draftYaml = `cubes:
  - name: ${createModelName()}
    title: ''
    sql: SELECT * FROM schema.table
    data_source: ${props.connections.find(c => c.id === createForm.value.connection_id)?.name || ''}
    measures:
      - name: count
        type: count
    dimensions: []
`
    }
    // 用户在对话框填了名字(或改名)时覆盖 YAML 里的 name——暴露原本埋在
    // YAML 里不可见的发布名;生成草稿路径同样允许覆盖。
    if (wanted) draftYaml = replaceCubeName(draftYaml, wanted)
    const created = await createModel({
      connection_id: createForm.value.connection_id,
      kind: 'cube',
      title: createForm.value.title.trim(),
      draft_yaml: draftYaml,
      allowed_groups: []
    })
    models.value.push(created)
    createVisible.value = false
    editing.value = created
    editorVisible.value = true
  } catch (e: any) {
    const detail = e?.message || t('semantic.operationFailed')
    MessagePlugin.error(t('semantic.model.createFailed', { err: detail }))
  } finally {
    generating.value = false
  }
}

// 空白创建的默认名:不再硬编码 new_cube(第二次创建必撞唯一索引),
// 按连接 slug 生成并自动避让已有模型名。
function createModelName() {
  const conn = props.connections.find(c => c.id === createForm.value.connection_id)
  const base = (conn?.name || 'model').replace(/[^a-z0-9_]/g, '_').replace(/^([0-9_])/, 'm$1')
  const taken = new Set(models.value.map(m => m.name))
  if (!taken.has(base)) return base
  let n = 2
  while (taken.has(`${base}_${n}`)) n++
  return `${base}_${n}`
}

// 把 YAML 首个 cube 的 name 行替换为指定名(轻量文本替换;保存时后端还会校验)。
function replaceCubeName(yaml: string, name: string) {
  return yaml.replace(/^(cubes:\s*\n\s*-\s*name:\s*)[^\n]*/m, `$1${name}`)
}

function openEditor(m: SemanticModel) {
  markRecent(m)
  editing.value = m
  editorVisible.value = true
}

function openVersions(m: SemanticModel) {
  editing.value = m
  listVersions(m.id).then(resp => {
    versions.value = resp.versions || []
    versionsVisible.value = true
  })
}

function publish(m: SemanticModel) {
  publishTarget.value = m
  noteVisible.value = true
}

async function doPublish(note: string) {
  if (!publishTarget.value) return
  noteVisible.value = false
  try {
    const resp = await publishModel(publishTarget.value.id, note)
    MessagePlugin.success(t('semantic.model.publishOk', { n: resp.version }))
    await load()
  } catch (e: any) {
    MessagePlugin.error(t('semantic.model.publishFail', { err: e?.message || t('semantic.operationFailed') }))
    await load()
  }
}

async function unpublish(m: SemanticModel) {
  try {
    await unpublishModel(m.id)
    await load()
  } catch (e: any) {
    MessagePlugin.error(e?.message || t('semantic.operationFailed'))
  }
}

const shareDialogRef = ref<InstanceType<typeof ShareModelDialog> | null>(null)
const shareOrgs = ref<{ id: string; name: string }[]>([])

async function openShare(m: SemanticModel) {
  if (!shareOrgs.value.length) {
    try {
      const resp = await listMyOrganizations()
      shareOrgs.value = (resp?.data?.organizations || []).map((o: any) => ({ id: o.id, name: o.name }))
    } catch {
      shareOrgs.value = []
    }
  }
  shareDialogRef.value?.open(m)
}

function confirmDelete(m: SemanticModel) {
  const dialog = DialogPlugin.confirm({
    header: t('semantic.model.delete'),
    body: t('semantic.model.deleteConfirm'),
    confirmBtn: { content: t('semantic.model.delete'), theme: 'danger' },
    onConfirm: async () => {
      try {
        await deleteModel(m.id)
        models.value = models.value.filter(x => x.id !== m.id)
        emit('changed')
      } catch (e: any) {
        MessagePlugin.error(e?.message || t('semantic.operationFailed'))
      }
      dialog.destroy()
    },
    onClose: () => dialog.destroy()
  })
}

async function rollback(v: ModelVersion) {
  if (!editing.value) return
  try {
    await rollbackModel(editing.value.id, v.id)
    MessagePlugin.success(t('semantic.model.publishOk', { n: v.version }))
    versionsVisible.value = false
    await load()
  } catch (e: any) {
    MessagePlugin.error(e?.message || t('semantic.operationFailed'))
  }
}

function onSaved(updated: SemanticModel) {
  models.value = models.value.map(m => (m.id === updated.id ? updated : m))
}

async function reloadAfterPublish() {
  await load()
  emit('changed')
}
</script>

<style scoped lang="less">
@import (reference) '@/components/css/resource-card.less';
.load-error {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 12px;
  padding: 10px 12px;
  border: 1px solid var(--td-error-color-2);
  border-radius: 8px;
  color: var(--td-error-color);
  background: var(--td-error-color-1);
  font-size: var(--app-text-sm);
}

.create-hint {
  font-size: 12px;
  color: var(--td-text-color-placeholder);
}
.card-error {
  margin-top: 8px;
  padding: 6px 8px;
  border-radius: 6px;
  color: var(--td-error-color);
  background: var(--td-error-color-1);
  font-size: var(--app-text-sm);
  line-height: 1.45;
  display: -webkit-box;
  -webkit-line-clamp: 3;
  -webkit-box-orient: vertical;
  overflow: hidden;
}
.create-error {
  margin-top: 4px;
  color: var(--td-error-color);
  font-size: var(--app-text-sm);
}

.create-hint-inline {
  margin-top: 4px;
  font-size: 12px;
  color: var(--td-text-color-placeholder);
}
.version-row {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 8px;
}
.version-title {
  font-weight: 600;
}
.version-note,
.version-meta {
  font-size: 12px;
  color: var(--td-text-color-secondary);
}

/* ---- 卡片网格与卡片样式: 复用知识库列表的卡片语言 ---- */
.card-grid {
  .resource-card-grid();
}
.kb-style-card {
  .resource-card();
  .kb-favorite-star {
    .resource-favorite-button();
  }
}
.card-slug {
  flex-shrink: 0;
  font-size: var(--app-text-xs);
  color: var(--td-text-color-placeholder);
  font-family: 'SFMono-Regular', Consolas, Menlo, monospace;
}
.bottom-left {
  display: flex;
  align-items: center;
  gap: 6px;
  flex: 1;
  min-width: 0;
  overflow: hidden;
}
.bottom-right {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-shrink: 0;
}
.card-time {
  font-size: var(--app-text-sm);
  color: var(--td-text-color-placeholder);
}
.feature-badge {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 3px;
  height: 22px;
  border-radius: var(--app-radius-sm);
  padding: 0 6px;
  cursor: default;
  transition: background var(--app-motion-base) ease;
  font-size: var(--app-text-xs);
  font-weight: 500;
}
.feature-badge.published {
  background: color-mix(in srgb, var(--td-brand-color) 8%, transparent);
  color: var(--td-brand-color-active);
}
.feature-badge.draft {
  background: var(--td-bg-color-secondarycontainer);
  color: var(--td-text-color-secondary);
}
.feature-badge.publish_failed {
  background: color-mix(in srgb, var(--td-error-color) 8%, transparent);
  color: var(--td-error-color);
}
.feature-badge.conn-badge {
  background: var(--td-bg-color-secondarycontainer);
  color: var(--td-text-color-secondary);
}

.empty-state-btn {
  width: fit-content;
}

</style>
