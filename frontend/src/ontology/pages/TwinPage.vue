<template>
  <div ref="rootEl" class="twp">
    <!-- ① 顶栏 -->
    <div class="twp__top">
      <div class="twp__top-l">
        <t-button v-if="editing" size="small" variant="text" @click="leftOpen = !leftOpen">
          <t-icon name="view-list" /> {{ t('kg.tw.boards') }}
        </t-button>
        <span class="twp__brand" v-if="!editing || preview">◈</span>
        <span class="twp__board-title">
          {{ board?.title || t('kg.tw.newBoard') }}
          <t-tag v-if="editing" size="small" :theme="board?.status === 'published' ? 'success' : 'default'" variant="light">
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
        <span class="twp__clock" v-if="!editing || preview">{{ clockText }}</span>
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
        :collapsed="aiCollapsed" :objects="domainObjects.map((d) => d.name)" @toggle="toggleAi"
        :style="aiCollapsed ? { flex: '0 0 46px', width: '46px' } : { flex: `0 0 ${colAi}px`, width: colAi + 'px' }"
        @add-module="addModule" @undo="undo" @redo="redo" @can-undo-redo="(_p: any) => syncUndoFlags()" />

      <!-- 设备详情弹窗 -->
      <t-dialog attach="body" v-model:visible="detailDlg" :header="t('kg.tw.detailTitle')" width="460px" :footer="false">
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
    <t-dialog attach="body" v-model:visible="newDlg" :header="t('kg.tw.newBoard')" width="520px"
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
    <t-drawer attach="body" v-model:visible="cfgDlg" :header="t('kg.tw.cfgTitle')" size="440px" :footer="false">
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
const leftOpen = ref(savedCols.leftOff === false) // 大屏优先:首次默认收起左栏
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

// ---- 大屏时钟 ----
const clockText = ref('')
let clockTimer: number | null = null
function tickClock() {
  const d = new Date()
  const p = (n: number) => String(n).padStart(2, '0')
  clockText.value = `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}`
}
clockText.value = new Date().toLocaleString()
clockTimer = window.setInterval(tickClock, 1000)
onBeforeUnmount(() => { if (clockTimer) clearInterval(clockTimer) })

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
function newWidget(type: TwinWidget['type'], objectName?: string): TwinWidget {
  const maxY = curWidgets.value.reduce((m, w) => Math.max(m, w.y + w.h), 0)
  const titles: Record<string, string> = {
    scene: t('kg.tw.wScene'), stat: t('kg.tw.wStat'), chart: t('kg.tw.wChart'),
    alarm: t('kg.tw.wAlarm'), graph: t('kg.tw.wGraph'), table: t('kg.tw.wTable'),
  }
  const firstObj = domainObjects.value[0]?.name || ''
  const obj = objectName && domainObjects.value.some((d) => d.name === objectName) ? objectName : firstObj
  const binding: TwinWidgetBinding = { kind: type, object: obj, limit: type === 'graph' ? 12 : 100 }
  if (type === 'stat') { binding.agg = 'count' }
  if (type === 'alarm') { binding.alarmOp = 'lt'; binding.alarmValue = '100' }
  const sizes: Record<string, { w: number; h: number }> = {
    scene: { w: 12, h: 5 }, stat: { w: 6, h: 4 }, chart: { w: 6, h: 4 },
    alarm: { w: 6, h: 4 }, graph: { w: 6, h: 4 }, table: { w: 12, h: 4 },
  }
  return { i: `w-${Date.now()}-${Math.floor(Math.random() * 999)}`, type,
    title: objectName ? `${titles[type]} · ${objectName}` : titles[type], x: 0, y: maxY,
    w: sizes[type].w, h: sizes[type].h, binding, options: {}, static: false }
}
function addModule(type: TwinWidget['type'], objectName?: string) {
  if (!board.value || !editing.value) return
  snapshot()
  curPage.value!.widgets.push(newWidget(type, objectName))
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
// ===== 孪生大屏:强制暗色科技主题(产品形态,不随应用主题) =====
@bg-deep: #0a1220;
@bg-panel: #122242;
@bg-panel2: #16284c;
@line: rgba(88, 156, 255, .38);
@glow: rgba(56, 160, 255, .45);
@cyan: #22d3ee;
@blue: #38bdf8;
@text: #dce8fb;
@text2: #7d93b8;

.twp {
  height: 100%; display: flex; flex-direction: column; overflow: hidden;
  background:
    radial-gradient(1200px 500px at 50% -10%, rgba(43, 108, 235, .16), transparent 60%),
    radial-gradient(900px 400px at 90% 110%, rgba(34, 211, 238, .08), transparent 60%),
    @bg-deep;
  color: @text;
  // 网格底纹
  &::before {
    content: ''; position: absolute; inset: 0; pointer-events: none; z-index: 0;
    background-image:
      linear-gradient(rgba(72, 140, 255, .05) 1px, transparent 1px),
      linear-gradient(90deg, rgba(72, 140, 255, .05) 1px, transparent 1px);
    background-size: 42px 42px;
    mask-image: linear-gradient(180deg, rgba(0,0,0,.9), rgba(0,0,0,.35) 40%, rgba(0,0,0,.15));
  }
  > * { position: relative; z-index: 1; }

  // —— TDesign 暗色覆写(仅本页) ——
  :deep(.t-button--variant-outline) {
    background: rgba(56, 160, 255, .08); border-color: rgba(72, 140, 255, .35); color: @text;
    &:hover { border-color: @blue; color: @blue; }
  }
  :deep(.t-button--variant-text) { color: @text2; &:hover { color: @blue; } }
  :deep(.t-button--theme-primary) { box-shadow: 0 0 12px rgba(56, 160, 255, .35); }
  :deep(.t-tag--theme-success.t-tag--variant-light) { background: rgba(16, 185, 129, .16); color: #34d399; }
  :deep(.t-tag--theme-default.t-tag--variant-light) { background: rgba(125, 147, 184, .16); color: @text2; }
  :deep(.t-tag--theme-danger.t-tag--variant-light) { background: rgba(239, 68, 68, .16); color: #f87171; }
  :deep(.t-tag--theme-warning.t-tag--variant-light) { background: rgba(245, 158, 11, .16); color: #fbbf24; }
  :deep(.t-input, .t-select, .t-textarea) { --td-bg-color-container: rgba(17, 32, 58, .8); }
  :deep(.t-input .t-input__wrap, .t-select .t-select__wrap, .t-textarea__inner) { background: rgba(17, 32, 58, .8); }
  :deep(.t-input__inner, .t-textarea__inner) { color: @text; }
  :deep(.t-input:hover, .t-select:hover) { border-color: rgba(72, 140, 255, .5); }

  &__top {
    display: flex; align-items: center; gap: 12px; padding: 10px 16px; flex-wrap: wrap;
    background: linear-gradient(180deg, rgba(17, 32, 58, .95), rgba(14, 26, 48, .88));
    border-bottom: 1px solid @line;
    box-shadow: 0 2px 18px rgba(10, 20, 45, .6);
  }
  &__top-l { display: flex; align-items: center; gap: 8px; }
  &__brand { color: @cyan; font-size: 18px; text-shadow: 0 0 14px rgba(34, 211, 238, .8); animation: twp-breathe 3s ease-in-out infinite; }
  &__board-title {
    font-weight: 700; font-size: 15px; display: inline-flex; align-items: center; gap: 8px; color: @text;
    background: linear-gradient(90deg, #e8f3ff, @blue);
    -webkit-background-clip: text;
  }
  &__clock { margin-left: auto; font-variant-numeric: tabular-nums; color: @cyan; font-size: 13px; letter-spacing: 1px; text-shadow: 0 0 10px rgba(34, 211, 238, .5); }
  &__pages { flex: 1; display: flex; align-items: center; gap: 4px; flex-wrap: wrap; }
  &__page {
    border: 1px solid transparent; background: transparent; cursor: pointer; font-size: 12px; padding: 5px 14px;
    border-radius: 3px; color: @text2; position: relative;
    &.is-on {
      color: @cyan; border-color: rgba(34, 211, 238, .45); background: rgba(34, 211, 238, .08);
      box-shadow: 0 0 12px rgba(34, 211, 238, .18), inset 0 0 8px rgba(34, 211, 238, .08);
      &::after { content: ''; position: absolute; left: 20%; right: 20%; bottom: -1px; height: 2px; background: @cyan; box-shadow: 0 0 8px @cyan; }
    }
  }
  &__top-r { display: flex; align-items: center; gap: 8px; }

  &__empty { flex: 1; display: flex; align-items: center; justify-content: center; }
  &__empty-card {
    text-align: center; padding: 48px 64px; border: 1px solid @line; border-radius: 12px;
    background: rgba(14, 26, 48, .7); box-shadow: 0 0 40px rgba(20, 60, 130, .25) inset;
  }
  &__empty-title { font-size: 16px; font-weight: 700; margin-bottom: 8px; color: @text; }
  &__empty-sub { color: @text2; font-size: 12px; margin-bottom: 16px; }
  &__empty-ops { display: flex; gap: 8px; justify-content: center; }

  &__body { flex: 1; display: flex; min-height: 0; }
  &__left {
    flex: 0 0 auto; overflow-y: auto; padding: 10px;
    border-right: 1px solid @line; background: rgba(14, 26, 48, .82);
    display: flex; flex-direction: column; gap: 8px;
  }
  &__left-h { display: flex; align-items: center; justify-content: space-between; font-weight: 600; font-size: 13px; color: @text; }
  &__left-sect { font-size: 11px; color: @text2; margin-top: 6px; letter-spacing: 1px; }
  &__search { margin: 4px 0; }
  &__boardlist { display: flex; flex-direction: column; gap: 4px; max-height: 240px; overflow-y: auto; }
  &__board {
    display: flex; align-items: center; justify-content: space-between; gap: 6px; text-align: left;
    border: 1px solid @line; border-radius: 6px; padding: 7px 10px; cursor: pointer;
    background: rgba(17, 32, 58, .55); color: @text;
    &:hover { border-color: rgba(56, 160, 255, .5); box-shadow: 0 0 10px rgba(56, 160, 255, .15); }
    &.is-on { border-color: @cyan; box-shadow: 0 0 12px rgba(34, 211, 238, .25); }
  }
  &__board-name { font-size: 12px; font-weight: 600; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  &__tpl { border: 1px solid @line; border-radius: 8px; padding: 8px; margin-bottom: 6px;
    width: 100%; background: rgba(17, 32, 58, .55); cursor: pointer; text-align: left; color: @text;
    &.is-on { border-color: @cyan; box-shadow: 0 0 12px rgba(34, 211, 238, .2); } }
  &__tpl-title { font-size: 12px; font-weight: 600; }
  &__tpl-desc { font-size: 11px; color: @text2; margin: 3px 0 6px; line-height: 1.5; }

  &__center { flex: 1 1 320px; min-width: 320px; display: flex; flex-direction: column; overflow: hidden;
    background: rgba(6, 12, 24, .6); }
  &__toolbar { display: flex; align-items: center; gap: 8px; padding: 8px 12px;
    background: rgba(14, 26, 48, .75); border-bottom: 1px solid @line; }
  &__toolbar-spacer { flex: 1; }
  &__hint { font-size: 11px; color: @text2; }
  &__palette-desc { opacity: .65; font-size: 11px; }

  &__gridwrap { flex: 1; overflow: auto; padding: 14px; }
  &__grid {
    position: relative; display: grid; grid-template-columns: repeat(12, 1fr);
    grid-auto-rows: 72px; // 组件 h 以 72px/行为单位,span 才有确定的几何意义
    gap: 12px;
    min-height: 100%; width: 100%;
  }
  &__grid-empty { grid-column: 1 / -1; display: flex; align-items: center; justify-content: center;
    min-height: 220px; color: @text2; font-size: 13px; }
  &__widget {
    position: relative; display: flex; flex-direction: column; overflow: hidden;
    background: linear-gradient(160deg, rgba(24, 44, 82, .96), rgba(15, 28, 54, .98));
    border: 1px solid @line; border-radius: 8px;
    box-shadow: 0 2px 14px rgba(4, 12, 30, .5), inset 0 1px 0 rgba(120, 180, 255, .08);
    cursor: grab;
    animation: twp-in .45s ease both;
    transition: box-shadow .25s, border-color .25s, transform .25s;
    // 科技角标
    &::before, &::after {
      content: ''; position: absolute; width: 14px; height: 14px; pointer-events: none; z-index: 2;
      border-color: @cyan; border-style: solid; opacity: 1;
      filter: drop-shadow(0 0 4px rgba(34, 211, 238, .7));
    }
    &::before { top: -1px; left: -1px; border-width: 2px 0 0 2px; border-top-left-radius: 8px; }
    &::after { bottom: -1px; right: -1px; border-width: 0 2px 2px 0; border-bottom-right-radius: 8px; }
    &:hover {
      border-color: rgba(96, 180, 255, .75);
      box-shadow: 0 6px 26px rgba(10, 30, 70, .6), 0 0 18px rgba(56, 160, 255, .28);
      transform: translateY(-2px);
    }
    &.is-sel { border-color: @cyan; box-shadow: 0 0 0 1px @cyan, 0 0 18px rgba(34, 211, 238, .3); }
    &.is-static { border-style: dashed; }
  }
  &__widget-head {
    display: flex; align-items: center; gap: 6px; padding: 7px 10px; cursor: move;
    border-bottom: 1px solid @line; user-select: none;
    background: linear-gradient(90deg, rgba(56, 160, 255, .1), transparent 70%);
  }
  &__widget-title {
    font-size: 12px; font-weight: 600; flex: 0 1 auto; color: @text;
    padding-left: 8px; position: relative;
    &::before { content: ''; position: absolute; left: 0; top: 2px; bottom: 2px; width: 3px;
      border-radius: 2px; background: linear-gradient(180deg, @cyan, @blue); box-shadow: 0 0 6px @glow; }
  }
  &__widget-spacer { flex: 1; }
  &__widget-body { flex: 1; min-height: 0; }
  &__dragbar { position: absolute; inset: 0 0 auto auto; width: 100%; height: 22px; cursor: move; z-index: 3; }
  &__resize {
    position: absolute; right: 2px; bottom: 2px; width: 14px; height: 14px; cursor: nwse-resize; z-index: 4;
    border-right: 2px solid @cyan; border-bottom: 2px solid @cyan; border-radius: 2px;
    filter: drop-shadow(0 0 4px rgba(34, 211, 238, .6));
  }
  &__formrow { display: flex; gap: 10px; & > * { flex: 1; } }
  &__detail-name { font-size: 14px; font-weight: 700; margin-bottom: 8px; color: @text; }
  &__detail-kv { display: flex; justify-content: space-between; font-size: 12px; padding: 5px 0;
    border-bottom: 1px dashed @line;
    span:first-child { color: @text2; } span:last-child { color: @text; } }
}
@keyframes twp-in { from { opacity: 0; transform: translateY(14px) scale(.98); } to { opacity: 1; transform: none; } }
@keyframes twp-breathe { 0%, 100% { opacity: .75; } 50% { opacity: 1; } }
</style>
