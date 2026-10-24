<template>
  <div ref="rootEl" class="twp">
    <!-- ① 顶栏 -->
    <div class="twp__top">
      <div class="twp__top-l">
        <t-button size="small" variant="text" @click="leftOpen = !leftOpen">
          <t-icon name="view-list" /> {{ t('kg.tw.boards') }}
        </t-button>
        <span class="twp__board-title">
          {{ board?.title || t('kg.tw.newBoard') }}
          <t-tag size="small" :theme="board?.status === 'published' ? 'success' : 'default'" variant="light">
            {{ board?.status === 'published' ? t('kg.tw.publishedBadge') : t('kg.tw.draftBadge') }}
          </t-tag>
        </span>
      </div>
      <div class="twp__pages">
        <button v-for="p in pages" :key="p.key" class="twp__page" :class="{ 'is-on': pageKey === p.key }" @click="pageKey = p.key">
          {{ p.title }}
        </button>
        <t-button v-if="editing" size="small" variant="text" @click="addPage"><t-icon name="add" /> {{ t('kg.tw.addPage') }}</t-button>
      </div>
      <div class="twp__top-r">
        <t-button v-if="editing" size="small" variant="outline" :loading="saving" @click="doSave(true)">
          {{ t('kg.tw.save') }}
        </t-button>
        <t-button size="small" variant="outline" @click="preview = !preview">
          {{ preview ? t('kg.common.edit') : t('kg.tw.preview') }}
        </t-button>
        <t-popconfirm v-if="editing && board?.status === 'published'" :content="t('kg.tw.revoke') + '?'" @confirm="doRevoke">
          <t-button size="small" variant="outline">{{ t('kg.tw.revoke') }}</t-button>
        </t-popconfirm>
        <t-button v-if="editing" size="small" theme="primary" :loading="publishing" @click="doPublish">
          {{ t('kg.tw.publish') }}
        </t-button>
        <t-tooltip :content="isFull ? t('kg.sb.fullExit') : t('kg.sb.full')">
          <t-button size="small" variant="outline" @click="toggleFull">
            <t-icon :name="isFull ? 'fullscreen-exit' : 'fullscreen'" />
          </t-button>
        </t-tooltip>
      </div>
    </div>

    <!-- ② 主体(无大屏时画布区显示引导) -->
    <div class="twp__body">
      <!-- 左栏:孪生管理 -->
      <div v-show="leftOpen" class="twp__left" :style="{ width: colLeft + 'px', flexBasis: colLeft + 'px' }">
        <div class="twp__left-h">
          <span>{{ t('kg.tw.boards') }}</span>
          <t-button size="small" variant="text" @click="leftOpen = false"><t-icon name="close" /></t-button>
        </div>
        <t-button block theme="primary" variant="dashed" @click="openNewBoard">{{ t('kg.tw.newBoard') }}</t-button>
        <t-input v-model="boardSearch" size="small" clearable :placeholder="t('kg.tw.searchPh')" class="twp__search">
          <template #prefix-icon><t-icon name="search" /></template>
        </t-input>
        <div class="twp__left-sect">{{ t('kg.tw.mine') }} ({{ filteredBoards.length }})</div>
        <div class="twp__boardlist">
          <button v-for="b in filteredBoards" :key="b.id" class="twp__board" :class="{ 'is-on': b.id === board?.id }" @click="openBoard(b.id)">
            <span class="twp__board-name">{{ b.title }}</span>
            <t-tag size="small" :theme="b.status === 'published' ? 'success' : 'default'" variant="light">
              {{ b.status === 'published' ? t('kg.tw.publishedBadge') : t('kg.tw.draftBadge') }}
            </t-tag>
          </button>
        </div>
        <div class="twp__left-sect">{{ t('kg.tw.templates') }}</div>
        <div v-for="tpl in templates" :key="tpl.id" class="twp__tpl">
          <div class="twp__tpl-title">{{ tpl.title }}</div>
          <div class="twp__tpl-desc">{{ tpl.description }} · {{ tpl.widgets }} 模块</div>
          <t-button size="small" variant="outline" block @click="applyTemplate(tpl.id, tpl.title)">{{ t('kg.tw.applyTpl') }}</t-button>
        </div>
      </div>
      <PanelSplitter v-if="leftOpen" :width="colLeft" :min="200" :max="420" side="l" @resize="(w: number) => setCol('left', w)" />

      <!-- 中央:组件画布 -->
      <div class="twp__center" :class="{ 'is-preview': !editing || preview }">
        <div class="twp__toolbar">
          <template v-if="editing && !preview">
            <t-dropdown trigger="click" @click="onPalettePick">
              <t-button size="small" theme="primary" variant="outline">
                <t-icon name="add" /> {{ t('kg.tw.addModule') }} <t-icon name="chevron-down" />
              </t-button>
              <t-dropdown-menu>
                <t-dropdown-item v-for="m in palette" :key="m.type" :value="m.type">
                  {{ m.label }} — <span class="twp__palette-desc">{{ m.desc }}</span>
                </t-dropdown-item>
              </t-dropdown-menu>
            </t-dropdown>
            <t-button v-if="curPage" size="small" variant="text" @click="renamePage">{{ t('kg.tw.pageTabs') }}: {{ curPage.title }}</t-button>
          </template>
          <div class="twp__toolbar-spacer" />
          <span v-if="editing && !preview" class="twp__hint">{{ t('kg.tw.dragHint') }}</span>
          <t-select v-model="refreshSec" size="small" style="width: 110px" :disabled="!editing" @change="restartTimer">
            <t-option :value="5" label="5s" /><t-option :value="10" label="10s" />
            <t-option :value="30" label="30s" /><t-option :value="60" label="60s" />
          </t-select>
        </div>

        <div class="twp__gridwrap" @pointerdown.self="clearSelection">
          <div class="twp__grid" :style="{ backgroundSize: `${100 / COLS}% ${ROW_H}px` }">
            <div v-for="w in curWidgets" :key="w.i" class="twp__widget" :class="{ 'is-sel': selId === w.i, 'is-static': w.static }"
              :style="widgetStyle(w)" @pointerdown.stop="selId = w.i">
              <div class="twp__widget-head">
                <span class="twp__widget-title">{{ w.title }}</span>
                <t-tag size="small" :theme="w.static ? 'default' : 'success'" variant="light">
                  {{ w.static ? t('kg.tw.staticData') : t('kg.tw.realTime') }}
                </t-tag>
                <span class="twp__widget-spacer" />
                <template v-if="editing && !preview">
                  <t-button size="small" variant="text" @click="openCfg(w)"><t-icon name="setting" /></t-button>
                  <t-button size="small" variant="text" @click="duplicateWidget(w)"><t-icon name="file-copy" /></t-button>
                  <t-button size="small" variant="text" theme="danger" @click="removeWidget(w)"><t-icon name="close" /></t-button>
                </template>
              </div>
              <div class="twp__widget-body">
                <TwinWidgetView :widget="w" :item="dataMap[w.i]" :view3d="scene3d[w.i] !== false" :refresh-tick="refreshTick"
                  @entity-select="(r: any) => onEntitySelect(w, r)" />
              </div>
              <div v-if="editing && !preview && selId === w.i" class="twp__resize"
                @pointerdown.stop.prevent="startResize($event, w)" />
              <div v-if="editing && !preview && selId === w.i" class="twp__dragbar" @pointerdown.stop.prevent="startDrag($event, w)" />
            </div>
            <div v-if="!board" class="twp__grid-empty">
              <div class="twp__empty-card">
                <div class="twp__empty-title">{{ t('kg.tw.newBoard') }}</div>
                <p class="twp__empty-sub">{{ t('kg.tw.dragHint') }}</p>
                <t-button theme="primary" @click="openNewBoard">{{ t('kg.tw.newBoard') }}</t-button>
              </div>
            </div>
            <div v-else-if="!curWidgets.length" class="twp__grid-empty">{{ t('kg.tw.emptyCanvas') }}</div>
          </div>
        </div>
      </div>

      <PanelSplitter v-if="!aiCollapsed" :width="colAi" :min="260" :max="500" side="r" @resize="(w: number) => setCol('ai', w)" />
      <!-- AI 助手 -->
      <TwinAIPanel ref="aiPanel" :domain-id="board?.domainId || ''" :domain-name="domainName"
        :collapsed="aiCollapsed" @toggle="toggleAi"
        :style="aiCollapsed ? { flex: '0 0 46px', width: '46px' } : { flex: `0 0 ${colAi}px`, width: colAi + 'px' }"
        @add-module="addModule" @undo="undo" @redo="redo" @can-undo-redo="(_p: any) => syncUndoFlags()" />

      <!-- 设备详情弹窗 -->
      <t-dialog v-model:visible="detailDlg" :header="t('kg.tw.detailTitle')" width="460px" :footer="false">
        <div v-if="detailRow">
          <div class="twp__detail-name">{{ detailLabel }}</div>
          <div v-for="(v, k) in detailRow" :key="k" class="twp__detail-kv">
            <span>{{ k }}</span><span>{{ String(v ?? '-') }}</span>
          </div>
          <t-button size="small" variant="outline" block style="margin-top: 10px" @click="detailDlg = false">
            {{ t('kg.tw.viewDetail') }}
          </t-button>
        </div>
      </t-dialog>
    </div>

    <!-- 新建/模板 -->
    <t-dialog v-model:visible="newDlg" :header="t('kg.tw.newBoard')" width="520px"
      :confirm-btn="{ content: t('kg.common.create'), loading: creating }" @confirm="doCreate">
      <t-form label-align="top">
        <t-form-item :label="t('kg.sb.domainPick')">
          <t-select v-model="newForm.domainId" :placeholder="t('kg.sb.domainPickPh')" @change="loadDomainObjects">
            <t-option v-for="d in domains" :key="d.id" :value="d.id" :label="d.name" />
          </t-select>
        </t-form-item>
        <t-form-item :label="t('kg.tw.boardTitle')">
          <t-input v-model="newForm.title" :placeholder="t('kg.tw.boardTitlePh')" />
        </t-form-item>
        <t-form-item :label="t('kg.tw.templates')">
          <div class="twp__tplpick">
            <button v-for="tpl in templates" :key="tpl.id" class="twp__tpl" :class="{ 'is-on': newForm.templateId === tpl.id }"
              @click="newForm.templateId = tpl.id">
              <div class="twp__tpl-title">{{ tpl.title }}</div>
              <div class="twp__tpl-desc">{{ tpl.description }}</div>
            </button>
            <button class="twp__tpl" :class="{ 'is-on': !newForm.templateId }" @click="newForm.templateId = ''">
              <div class="twp__tpl-title">{{ t('kg.tw.addModule') }}</div>
              <div class="twp__tpl-desc">{{ t('kg.tw.emptyCanvas') }}</div>
            </button>
          </div>
        </t-form-item>
      </t-form>
    </t-dialog>

    <!-- 组件配置 -->
    <t-drawer v-model:visible="cfgDlg" :header="t('kg.tw.cfgTitle')" size="440px" :footer="false">
      <t-form v-if="cfgWidget" label-align="top">
        <t-form-item :label="t('kg.tw.cfgWidgetTitle')"><t-input v-model="cfgWidget.title" /></t-form-item>
        <t-form-item :label="t('kg.tw.cfgObject')">
          <t-select v-model="cfgWidget.binding.object" :placeholder="t('kg.tw.objPickPh')" @change="onCfgObject">
            <t-option v-for="o in domainObjects" :key="o.id" :value="o.name" :label="o.name" />
          </t-select>
        </t-form-item>
        <t-form-item :label="t('kg.tw.cfgLimit')"><t-input-number v-model="cfgWidget.binding.limit" :min="5" :max="100" /></t-form-item>
        <t-form-item :label="t('kg.tw.cfgStatic')"><t-switch v-model="cfgWidget.static" /></t-form-item>

        <template v-if="cfgWidget.type === 'stat'">
          <t-form-item :label="t('kg.tw.cfgAttr')">
            <t-select v-model="cfgWidget.binding.attr" clearable :placeholder="t('kg.tw.attrPickPh')">
              <t-option v-for="a in objectAttrs" :key="a.name" :value="a.name" :label="`${a.name}(${a.type})`" />
            </t-select>
          </t-form-item>
          <t-form-item :label="t('kg.tw.cfgAgg')">
            <t-select v-model="cfgWidget.binding.agg">
              <t-option value="sum" label="sum" /><t-option value="count" label="count" /><t-option value="avg" label="avg" />
            </t-select>
          </t-form-item>
        </template>
        <template v-else-if="cfgWidget.type === 'chart'">
          <t-form-item :label="t('kg.tw.cfgAttr')">
            <t-select v-model="cfgWidget.binding.series" multiple clearable :placeholder="t('kg.tw.attrPickPh')">
              <t-option v-for="a in numericAttrs" :key="a.name" :value="a.name" :label="`${a.name}(${a.type})`" />
            </t-select>
          </t-form-item>
        </template>
        <template v-else-if="cfgWidget.type === 'alarm'">
          <t-form-item :label="t('kg.tw.cfgAlarmAttr')">
            <t-select v-model="cfgWidget.binding.alarmAttr" clearable>
              <t-option v-for="a in numericAttrs" :key="a.name" :value="a.name" :label="`${a.name}(${a.type})`" />
            </t-select>
          </t-form-item>
          <div class="twp__formrow">
            <t-form-item :label="t('kg.tw.cfgAlarmOp')">
              <t-select v-model="cfgWidget.binding.alarmOp">
                <t-option v-for="o in ['lt', 'lte', 'gt', 'gte', 'eq', 'ne']" :key="o" :value="o" :label="o" />
              </t-select>
            </t-form-item>
            <t-form-item :label="t('kg.tw.cfgAlarmValue')"><t-input v-model="cfgWidget.binding.alarmValue" /></t-form-item>
          </div>
        </template>
        <template v-else-if="cfgWidget.type === 'scene'">
          <t-form-item :label="t('kg.tw.cfgSceneAttr')">
            <t-select v-model="(cfgWidget.options as any).statusAttr" clearable>
              <t-option v-for="a in objectAttrs" :key="a.name" :value="a.name" :label="a.name" />
            </t-select>
          </t-form-item>
          <t-form-item :label="t('kg.tw.cfgSceneWarn')"><t-input-number v-model="(cfgWidget.options as any).warnBelow" :min="0" /></t-form-item>
          <t-form-item :label="t('kg.tw.view3D') + '/' + t('kg.tw.view2D')">
            <t-switch :value="cfgWidget ? scene3d[cfgWidget.i] !== false : true" @change="(v: any) => { if (cfgWidget) scene3d[cfgWidget.i] = !!v }" />
          </t-form-item>
        </template>
        <t-button block theme="primary" @click="applyCfg">{{ t('kg.common.save') }}</t-button>
      </t-form>
    </t-drawer>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { MessagePlugin } from 'tdesign-vue-next'
import { useI18n } from 'vue-i18n'
import TwinWidgetView from '../components/TwinWidgetView.vue'
import TwinAIPanel from '../components/TwinAIPanel.vue'
import PanelSplitter from '../components/PanelSplitter.vue'
import {
  createTwinFromTemplate, getObject, getTwinBoard, listDomains, listObjects, listTwinBoards, listTwinTemplates,
  publishTwinBoard, deleteTwinBoard, revokeTwinBoard, saveTwinBoard, twinBoardData,
  type TwinBoard, type TwinDataItem, type TwinPageCfg, type TwinWidget, type TwinWidgetBinding,
} from '../api'

const { t } = useI18n()
const COLS = 12
const ROW_H = 72

// ---- 布局:分栏宽度(持久化)+全屏 ----
const rootEl = ref<HTMLElement>()
const COL_KEY = 'weknora.tw.cols'
const savedCols = (() => { try { return JSON.parse(localStorage.getItem(COL_KEY) || '{}') } catch { return {} } })()
const aiCollapsed = ref(savedCols.aiOff === true || (typeof window !== 'undefined' && window.innerWidth < 1500))
const aiCollapsedByUser = ref(savedCols.aiOff === true)
const colLeft = ref(Math.max(savedCols.left || 280, 200))
const colAi = ref(Math.max(savedCols.ai || 330, 260))
const leftOpen = ref(savedCols.leftOff !== true)
function availFor(k: 'left' | 'ai'): number {
  const total = rootEl.value?.clientWidth || 1280
  const canvasMin = 340
  const splitters = 10
  const others = k === 'left' ? colAi.value : colLeft.value
  return Math.max(220, total - canvasMin - splitters - others)
}
function yieldSpace(k: 'left' | 'ai', deficit: number) {
  const others: Array<{ name: 'left' | 'ai'; ref: { value: number }; min: number }> =
    k === 'left' ? [{ name: 'ai', ref: colAi, min: 260 }] : [{ name: 'left', ref: colLeft, min: 200 }]
  for (const o of others) {
    if (deficit <= 0) break
    const canGive = o.ref.value - o.min
    if (canGive > 0) {
      const give = Math.min(canGive, deficit)
      o.ref.value -= give
      deficit -= give
    }
  }
}
function setCol(k: 'left' | 'ai', w: number) {
  w = Math.round(w)
  const want = w - availFor(k)
  if (want > 0) yieldSpace(k, want)
  w = Math.min(w, availFor(k))
  if (k === 'left') colLeft.value = w
  if (k === 'ai') colAi.value = w
  localStorage.setItem(COL_KEY, JSON.stringify({ left: colLeft.value, ai: colAi.value, leftOff: !leftOpen.value }))
}
function toggleAi() { setAiCollapsed(!aiCollapsed.value) }
function setAiCollapsed(v: boolean) {
  aiCollapsed.value = v
  aiCollapsedByUser.value = v
  localStorage.setItem(COL_KEY, JSON.stringify({ left: colLeft.value, ai: colAi.value, leftOff: !leftOpen.value, aiOff: v }))
}
function fitCols() {
  const body = rootEl.value?.querySelector('.twp__body') as HTMLElement | null
  if (!body || body.clientWidth < 500) return
  // 纯算术判定(Vue 异步渲染下量 scrollWidth 是陈旧值)
  const avail = body.clientWidth
  const SPL = 10
  const canvasMin = 340
  const fixedW = () => (aiCollapsed.value ? colLeft.value + 46 : colLeft.value + colAi.value) + SPL + canvasMin
  let guard = 40
  while (fixedW() > avail && guard-- > 0) {
    if (aiCollapsed.value) {
      if (colLeft.value > 200) colLeft.value -= 20
      else break
    } else if (colAi.value > 260) colAi.value -= 20
    else if (colLeft.value > 200) colLeft.value -= 20
    else { aiCollapsed.value = true; break }
  }
  if (fixedW() > avail && !aiCollapsed.value) {
    aiCollapsed.value = true
    return
  }
  if (aiCollapsed.value && !aiCollapsedByUser.value && fixedW() + 300 <= avail) {
    aiCollapsed.value = false
  }
  localStorage.setItem(COL_KEY, JSON.stringify({ left: colLeft.value, ai: colAi.value, leftOff: !leftOpen.value }))
}
let resizeTimer: number | null = null
function onWinResize() {
  if (resizeTimer) clearTimeout(resizeTimer)
  resizeTimer = window.setTimeout(fitCols, 200)
}
if (typeof window !== 'undefined') window.addEventListener('resize', onWinResize)
onBeforeUnmount(() => { if (resizeTimer) clearTimeout(resizeTimer); window.removeEventListener('resize', onWinResize) })
const isFull = ref(false)
async function toggleFull() {
  try {
    if (!document.fullscreenElement) { await rootEl.value?.requestFullscreen() } else { await document.exitFullscreen() }
  } catch { /* 静默 */ }
}
function onFullChange() { isFull.value = !!document.fullscreenElement }
if (typeof document !== 'undefined') document.addEventListener('fullscreenchange', onFullChange)
onBeforeUnmount(() => document.removeEventListener('fullscreenchange', onFullChange))

// ---- 状态 ----
const boards = ref<TwinBoard[]>([])
const board = ref<TwinBoard | null>(null)
const templates = ref<Array<{ id: string; title: string; description: string; widgets: number }>>([])
const domains = ref<Array<{ id: string; name: string }>>([])
const domainObjects = ref<Array<{ id: string; name: string }>>([])
const objectAttrs = ref<Array<{ name: string; type: string }>>([])
const numericAttrs = computed(() => objectAttrs.value.filter((a) => ['decimal', 'integer', 'number'].includes(a.type)))
const boardSearch = ref('')
const pageKey = ref('home')
const preview = ref(false)
const editing = computed(() => preview.value === false)
const saving = ref(false)
const publishing = ref(false)
const creating = ref(false)
const selId = ref('')
const aiPanel = ref<InstanceType<typeof TwinAIPanel>>()

const pages = computed<TwinPageCfg[]>(() => {
  const p = board.value?.pages
  if (Array.isArray(p)) return p
  if (p && typeof p === 'object') return (p as any).pages || []
  return []
})
const curPage = computed(() => pages.value.find((p) => p.key === pageKey.value) || pages.value[0])
const curWidgets = computed(() => curPage.value?.widgets || [])
const refreshSec = ref(10)
const refreshTick = ref(0)
const dataMap = ref<Record<string, TwinDataItem>>({})
const scene3d = ref<Record<string, boolean>>({})
const filteredBoards = computed(() => {
  const kw = boardSearch.value.trim().toLowerCase()
  if (!kw) return boards.value
  return boards.value.filter((b) => b.title.toLowerCase().includes(kw))
})
const domainName = computed(() => domains.value.find((d) => d.id === board.value?.domainId)?.name || '')

// ---- 撤销/重做(快照栈) ----
const undoStack = ref<string[]>([])
const redoStack = ref<string[]>([])
function snapshot() {
  if (!board.value) return
  undoStack.value.push(JSON.stringify(pages.value))
  if (undoStack.value.length > 50) undoStack.value.shift()
  redoStack.value = []
  syncUndoFlags()
}
function restore(json: string) {
  if (!board.value) return
  board.value.pages = JSON.parse(json)
  scheduleAutosave()
}
function undo() {
  if (undoStack.value.length < 2) return
  const cur = undoStack.value.pop()!
  redoStack.value.push(cur)
  restore(undoStack.value[undoStack.value.length - 1])
  syncUndoFlags()
}
function redo() {
  const next = redoStack.value.pop()
  if (!next) return
  undoStack.value.push(next)
  restore(next)
  syncUndoFlags()
}
function syncUndoFlags() {
  aiPanel.value?.setUndoRedo?.(undoStack.value.length > 1, redoStack.value.length > 0)
}

// ---- 加载 ----
async function loadAll(keepSelection = true) {
  boards.value = (await listTwinBoards()) || []
  if (!keepSelection || !board.value) {
    const first = boards.value[0]
    if (first) await openBoard(first.id)
  }
  if (!domains.value.length) domains.value = (await listDomains()) || []
}
async function openBoard(id: string) {
  preview.value = false
  try {
    board.value = await getTwinBoard(id)
    pageKey.value = pages.value[0]?.key || 'home'
    refreshSec.value = board.value.refreshSec || 10
    undoStack.value = [JSON.stringify(pages.value)]
    redoStack.value = []
    selId.value = ''
    await loadDomainObjects()
    restartTimer()
    await fetchData()
  } catch (e: any) {
    board.value = null
  }
}
async function loadDomainObjects() {
  const domId = board.value?.domainId
  if (!domId) return
  if (!domains.value.length) domains.value = (await listDomains()) || []
  const objs = await listObjects(domId)
  domainObjects.value = (objs || []).filter((o: any) => o.status === 'published').map((o: any) => ({ id: o.id, name: o.name }))
  if (domainObjects.value.length) {
    const first = (objs || []).find((o: any) => o.status === 'published')
    if (first) {
      const od = await getObject(first.id).catch(() => null)
      const attrs = (od as any)?.attributes || []
      objectAttrs.value = attrs.map((a: any) => ({ name: a.name, type: a.type }))
    }
  }
}

// ---- 数据刷新 ----
let timer: number | null = null
function restartTimer() {
  if (timer) clearInterval(timer)
  timer = window.setInterval(fetchData, refreshSec.value * 1000)
}
watch(refreshSec, restartTimer)
async function fetchData() {
  if (!board.value || !curPage.value?.widgets.length) return
  const reqs = curWidgets.value.filter((w) => !w.static).map((w) => ({ widgetId: w.i, binding: w.binding }))
  if (!reqs.length) return
  try {
    const items = await twinBoardData(board.value.id, reqs)
    const map: Record<string, TwinDataItem> = { ...dataMap.value }
    for (const it of items) map[it.widgetId] = it
    dataMap.value = map
    refreshTick.value++
  } catch { /* 静默:下一轮重试 */ }
}

// ---- 布局操作 ----
function widgetStyle(w: TwinWidget) {
  return {
    gridColumn: `${w.x + 1} / span ${w.w}`,
    gridRow: `${w.y + 1} / span ${w.h}`,
  }
}
function findWidget(id: string): TwinWidget | undefined {
  return curPage.value?.widgets.find((w) => w.i === id)
}
function newWidget(type: TwinWidget['type'], hint?: string): TwinWidget {
  const maxY = curWidgets.value.reduce((m, w) => Math.max(m, w.y + w.h), 0)
  const titles: Record<string, string> = {
    scene: t('kg.tw.wScene'), stat: t('kg.tw.wStat'), chart: t('kg.tw.wChart'),
    alarm: t('kg.tw.wAlarm'), graph: t('kg.tw.wGraph'), table: t('kg.tw.wTable'),
  }
  const firstObj = domainObjects.value[0]?.name || ''
  const binding: TwinWidgetBinding = { kind: type, object: firstObj, limit: type === 'graph' ? 12 : 100 }
  if (type === 'stat') { binding.agg = 'count' }
  if (type === 'alarm') { binding.alarmOp = 'lt'; binding.alarmValue = '100' }
  const sizes: Record<string, { w: number; h: number }> = {
    scene: { w: 12, h: 5 }, stat: { w: 6, h: 4 }, chart: { w: 6, h: 4 },
    alarm: { w: 6, h: 4 }, graph: { w: 6, h: 4 }, table: { w: 12, h: 4 },
  }
  return { i: `w-${Date.now()}-${Math.floor(Math.random() * 999)}`, type,
    title: hint ? `${titles[type]}` : titles[type], x: 0, y: maxY,
    w: sizes[type].w, h: sizes[type].h, binding, options: {}, static: false }
}
function addModule(type: TwinWidget['type'], hint?: string) {
  if (!board.value || !editing.value) return
  snapshot()
  curPage.value!.widgets.push(newWidget(type, hint))
  scheduleAutosave()
  fetchData()
}
function removeWidget(w: TwinWidget) {
  snapshot()
  const idx = curPage.value!.widgets.findIndex((x) => x.i === w.i)
  if (idx >= 0) curPage.value!.widgets.splice(idx, 1)
  scheduleAutosave()
}
function duplicateWidget(w: TwinWidget) {
  snapshot()
  const copy: TwinWidget = JSON.parse(JSON.stringify(w))
  copy.i = `w-${Date.now()}-${Math.floor(Math.random() * 999)}`
  copy.y = w.y + w.h
  curPage.value!.widgets.push(copy)
  scheduleAutosave()
}

// 拖拽移动(pointer 事件,12 列网格吸附)
function startDrag(ev: PointerEvent, w: TwinWidget) {
  const startX = ev.clientX
  const startY = ev.clientY
  const origX = w.x
  const origY = w.y
  const grid = document.querySelector('.twp__grid') as HTMLElement | null
  if (!grid) return
  const colW = grid.clientWidth / COLS
  const onMove = (e: PointerEvent) => {
    const dx = Math.round((e.clientX - startX) / colW)
    const dy = Math.round((e.clientY - startY) / ROW_H)
    w.x = Math.max(0, Math.min(COLS - w.w, origX + dx))
    w.y = Math.max(0, origY + dy)
  }
  const onUp = () => {
    window.removeEventListener('pointermove', onMove)
    window.removeEventListener('pointerup', onUp)
    snapshot()
    scheduleAutosave()
  }
  window.addEventListener('pointermove', onMove)
  window.addEventListener('pointerup', onUp)
}
function startResize(ev: PointerEvent, w: TwinWidget) {
  const startX = ev.clientX
  const startY = ev.clientY
  const origW = w.w
  const origH = w.h
  const grid = document.querySelector('.twp__grid') as HTMLElement | null
  if (!grid) return
  const colW = grid.clientWidth / COLS
  const onMove = (e: PointerEvent) => {
    w.w = Math.max(2, Math.min(COLS - w.x, origW + Math.round((e.clientX - startX) / colW)))
    w.h = Math.max(2, origH + Math.round((e.clientY - startY) / ROW_H))
  }
  const onUp = () => {
    window.removeEventListener('pointermove', onMove)
    window.removeEventListener('pointerup', onUp)
    snapshot()
    scheduleAutosave()
  }
  window.addEventListener('pointermove', onMove)
  window.addEventListener('pointerup', onUp)
}
function clearSelection() { selId.value = '' }

// ---- 组件配置 ----
const cfgDlg = ref(false)
const cfgWidget = ref<TwinWidget | null>(null)
function openCfg(w: TwinWidget) {
  const copy: TwinWidget = JSON.parse(JSON.stringify(w))
  if (!copy.options) copy.options = {}
  cfgWidget.value = copy
  cfgDlg.value = true
}
function onCfgObject() {
  if (!cfgWidget.value) return
  cfgWidget.value.binding.attr = ''
  cfgWidget.value.binding.series = []
  cfgWidget.value.binding.alarmAttr = ''
}
async function applyCfg() {
  if (!cfgWidget.value) return
  snapshot()
  const idx = curPage.value!.widgets.findIndex((x) => x.i === cfgWidget.value!.i)
  if (idx >= 0) curPage.value!.widgets.splice(idx, 1, JSON.parse(JSON.stringify(cfgWidget.value)))
  cfgDlg.value = false
  scheduleAutosave()
  await fetchData()
}
function onEntitySelect(w: TwinWidget, row: Record<string, any>) {
  detailRow.value = row
  detailLabel.value = rowLabelOf(row)
  detailDlg.value = true
}
function rowLabelOf(row: Record<string, any>): string {
  for (const k of Object.keys(row)) {
    const v = row[k]
    if (typeof v === 'string' && v && !/^[0-9.]+$/.test(v)) return v
  }
  return t('kg.tw.detailTitle')
}
const detailDlg = ref(false)
const detailRow = ref<Record<string, any> | null>(null)
const detailLabel = ref('')

// ---- 页面/新建/模板 ----
const newDlg = ref(false)
const newForm = ref({ domainId: '', title: '', templateId: 'smart-factory' })
const palette = computed(() => [
  { type: 'scene' as const, label: t('kg.tw.wScene'), desc: t('kg.tw.wSceneDesc') },
  { type: 'stat' as const, label: t('kg.tw.wStat'), desc: t('kg.tw.wStatDesc') },
  { type: 'chart' as const, label: t('kg.tw.wChart'), desc: t('kg.tw.wChartDesc') },
  { type: 'alarm' as const, label: t('kg.tw.wAlarm'), desc: t('kg.tw.wAlarmDesc') },
  { type: 'graph' as const, label: t('kg.tw.wGraph'), desc: t('kg.tw.wGraphDesc') },
  { type: 'table' as const, label: t('kg.tw.wTable'), desc: t('kg.tw.wTableDesc') },
])
function onPalettePick(v: unknown) { if (v) addModule(v as TwinWidget['type']) }
function openNewBoard() {
  newDlg.value = true
  if (!domains.value.length) domains.value = []
  import('../api').then(async (api) => {
    domains.value = (await api.listDomains()) || []
    if (!newForm.value.domainId && domains.value.length) newForm.value.domainId = domains.value[0].id
  })
  if (!templates.value.length) listTwinTemplates().then((t2) => (templates.value = t2 || []))
}
async function doCreate() {
  if (!newForm.value.domainId) return
  creating.value = true
  try {
    let b: TwinBoard
    if (newForm.value.templateId) {
      b = await createTwinFromTemplate({ templateId: newForm.value.templateId, domainId: newForm.value.domainId, title: newForm.value.title || t('kg.tw.newBoard') })
    } else {
      b = await saveTwinBoard({ domainId: newForm.value.domainId, title: newForm.value.title || t('kg.tw.newBoard'),
        pages: [{ key: 'home', title: '首页', widgets: [] }], refreshSec: 10 })
    }
    MessagePlugin.success(t('kg.tw.created'))
    newDlg.value = false
    await loadAll(false)
    await openBoard(b.id)
  } catch (e: any) {
    MessagePlugin.error(e?.message || String(e))
  } finally { creating.value = false }
}
async function applyTemplate(templateId: string, title: string) {
  if (!newForm.value.domainId) {
    openNewBoard()
    newForm.value.templateId = templateId
    return
  }
  const b = await createTwinFromTemplate({ templateId, domainId: board.value?.domainId || newForm.value.domainId, title })
  await loadAll(false)
  await openBoard(b.id)
}
function addPage() {
  if (!board.value || !editing.value) return
  snapshot()
  const key = `page-${Date.now()}`
  pages.value.push({ key, title: `页面 ${pages.value.length + 1}`, widgets: [] })
  pageKey.value = key
  scheduleAutosave()
}
function renamePage() {
  if (!curPage.value) return
  const name = window.prompt(t('kg.tw.pageTitle'), curPage.value.title)
  if (name !== null && name.trim()) {
    snapshot()
    curPage.value.title = name.trim()
    scheduleAutosave()
  }
}

// ---- 保存/发布 ----
let autosaveTimer: number | null = null
function scheduleAutosave() {
  if (autosaveTimer) clearTimeout(autosaveTimer)
  autosaveTimer = window.setTimeout(() => doSave(false), 2000)
}
async function doSave(explicit: boolean) {
  if (!board.value || board.value.status === 'published') return
  saving.value = true
  try {
    board.value = await saveTwinBoard({
      id: board.value.id, domainId: board.value.domainId, title: board.value.title,
      description: board.value.description, pages: pages.value, refreshSec: refreshSec.value,
    })
    if (explicit) MessagePlugin.success(t('kg.tw.saved'))
    else MessagePlugin.success(t('kg.tw.autoSaved'))
  } catch (e: any) {
    MessagePlugin.error(e?.message || String(e))
  } finally { saving.value = false }
}
async function doPublish() {
  if (!board.value) return
  publishing.value = true
  try {
    await doSave(false)
    board.value = await publishTwinBoard(board.value.id)
    MessagePlugin.success(t('kg.tw.publishedBadge'))
  } catch (e: any) {
    MessagePlugin.error(e?.message || String(e))
  } finally { publishing.value = false }
}
async function doRevoke() {
  if (!board.value) return
  await revokeTwinBoard(board.value.id)
  board.value = await getTwinBoard(board.value.id)
}
async function doDelete(b: TwinBoard) {
  await deleteTwinBoard(b.id)
  if (board.value?.id === b.id) board.value = null
  await loadAll(false)
}

// ---- 挂载 ----
onMounted(async () => {
  templates.value = (await listTwinTemplates()) || []
  domains.value = (await listDomains()) || []
  await loadAll()
  await nextTick()
  window.setTimeout(() => fitCols(), 1200)
  restartTimer()
})
onBeforeUnmount(() => { if (timer) clearInterval(timer) })
</script>

<style lang="less" scoped>
.twp {
  height: 100%; display: flex; flex-direction: column; overflow: hidden; background: var(--td-bg-color-page);

  &__top {
    display: flex; align-items: center; gap: 12px; padding: 8px 14px; flex-wrap: wrap;
    background: var(--td-bg-color-container); border-bottom: 1px solid var(--td-component-stroke);
  }
  &__top-l { display: flex; align-items: center; gap: 8px; }
  &__board-title { font-weight: 700; font-size: 14px; display: inline-flex; align-items: center; gap: 8px; }
  &__pages { flex: 1; display: flex; align-items: center; gap: 4px; flex-wrap: wrap; }
  &__page {
    border: none; background: transparent; cursor: pointer; font-size: 12px; padding: 5px 12px;
    border-radius: 14px; color: var(--td-text-color-secondary);
    &.is-on { background: var(--app-accent-blue, #2f6bff); color: #fff; font-weight: 600; }
  }
  &__top-r { display: flex; align-items: center; gap: 8px; }

  &__empty { flex: 1; display: flex; align-items: center; justify-content: center; }
  &__empty-card { text-align: center; padding: 48px 64px; border: 1px dashed var(--td-component-stroke); border-radius: 12px; }
  &__empty-title { font-size: 16px; font-weight: 700; margin-bottom: 8px; }
  &__empty-sub { color: var(--td-text-color-secondary); font-size: 12px; margin-bottom: 16px; }
  &__empty-ops { display: flex; gap: 8px; justify-content: center; }

  &__body { flex: 1; display: flex; min-height: 0; }
  &__left {
    flex: 0 0 auto; overflow-y: auto; padding: 10px;
    border-right: 1px solid var(--td-component-stroke); background: var(--td-bg-color-container);
    display: flex; flex-direction: column; gap: 8px;
  }
  &__left-h { display: flex; align-items: center; justify-content: space-between; font-weight: 600; font-size: 13px; }
  &__left-sect { font-size: 11px; color: var(--td-text-color-secondary); margin-top: 6px; }
  &__search { margin: 4px 0; }
  &__boardlist { display: flex; flex-direction: column; gap: 4px; max-height: 240px; overflow-y: auto; }
  &__board {
    display: flex; align-items: center; justify-content: space-between; gap: 6px; text-align: left;
    border: 1px solid var(--td-component-stroke); border-radius: 8px; padding: 7px 10px; cursor: pointer;
    background: transparent;
    &.is-on { border-color: var(--app-accent-blue, #2f6bff); }
  }
  &__board-name { font-size: 12px; font-weight: 600; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  &__tpl { border: 1px solid var(--td-component-stroke); border-radius: 8px; padding: 8px; margin-bottom: 6px;
    width: 100%; background: transparent; cursor: pointer; text-align: left;
    &.is-on { border-color: var(--app-accent-blue, #2f6bff); } }
  &__tpl-title { font-size: 12px; font-weight: 600; }
  &__tpl-desc { font-size: 11px; color: var(--td-text-color-secondary); margin: 3px 0 6px; line-height: 1.5; }

  &__center { flex: 1 1 320px; min-width: 320px; display: flex; flex-direction: column; overflow: hidden;
    &.is-preview .twp__widget { cursor: default; } }
  &__toolbar { display: flex; align-items: center; gap: 8px; padding: 8px 12px;
    background: var(--td-bg-color-container); border-bottom: 1px solid var(--td-component-stroke); }
  &__toolbar-spacer { flex: 1; }
  &__hint { font-size: 11px; color: var(--td-text-color-placeholder); }
  &__palette-desc { opacity: .65; font-size: 11px; }

  &__gridwrap { flex: 1; overflow: auto; padding: 12px; }
  &__grid {
    position: relative; display: grid; grid-template-columns: repeat(12, 1fr); gap: 10px;
    min-height: 100%; width: 100%;
    background-image: linear-gradient(var(--td-component-stroke) 1px, transparent 1px),
      linear-gradient(90deg, var(--td-component-stroke) 1px, transparent 1px);
    opacity: 1; border-radius: 8px;
  }
  &__grid-empty { grid-column: 1 / -1; display: flex; align-items: center; justify-content: center;
    min-height: 220px; color: var(--td-text-color-placeholder); font-size: 13px; }
  &__widget {
    position: relative; display: flex; flex-direction: column; overflow: hidden;
    background: var(--td-bg-color-container); border: 1px solid var(--td-component-stroke);
    border-radius: 10px; box-shadow: 0 1px 4px rgba(0, 0, 0, .05);
    cursor: grab;
    &.is-sel { border-color: var(--app-accent-blue, #2f6bff); box-shadow: 0 0 0 2px rgba(47, 107, 255, .18); }
    &.is-static { border-style: dashed; }
  }
  &__widget-head {
    display: flex; align-items: center; gap: 6px; padding: 7px 10px; cursor: move;
    border-bottom: 1px solid var(--td-component-stroke); user-select: none;
  }
  &__widget-title { font-size: 12px; font-weight: 600; flex: 0 1 auto;
    overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  &__widget-spacer { flex: 1; }
  &__widget-body { flex: 1; min-height: 0; }
  &__dragbar { position: absolute; inset: 0 0 auto auto; width: 100%; height: 22px; cursor: move; z-index: 3; }
  &__resize {
    position: absolute; right: 2px; bottom: 2px; width: 14px; height: 14px; cursor: nwse-resize; z-index: 4;
    border-right: 2px solid var(--app-accent-blue, #2f6bff); border-bottom: 2px solid var(--app-accent-blue, #2f6bff);
    border-radius: 2px;
  }
  &__formrow { display: flex; gap: 10px; & > * { flex: 1; } }
  &__detail-name { font-size: 14px; font-weight: 700; margin-bottom: 8px; }
  &__detail-kv { display: flex; justify-content: space-between; font-size: 12px; padding: 5px 0;
    border-bottom: 1px dashed var(--td-component-stroke);
    span:first-child { color: var(--td-text-color-secondary); } }
}
</style>
