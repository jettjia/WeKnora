<template>
  <div class="twai" :class="{ 'is-collapsed': props.collapsed }" @click="props.collapsed && emit('toggle')">
    <div class="twai__head">
      <span class="twai__title">{{ t('kg.tw.aiTitle') }}</span>
      <div class="twai__head-ops">
        <t-button size="small" variant="text" :disabled="!canUndo" @click="emit('undo')">{{ t('kg.tw.undo') }}</t-button>
        <t-button size="small" variant="text" :disabled="!canRedo" @click="emit('redo')">{{ t('kg.tw.redo') }}</t-button>
        <t-button size="small" variant="text" @click="emit('toggle')">
          <t-icon name="chevron-right" />
        </t-button>
      </div>
    </div>
    <template v-if="!props.collapsed">
      <div class="twai__agent">
        <t-select v-model="agentId" size="small" clearable :placeholder="t('kg.sb.aiAgentPick')" @change="onAgentChange">
          <t-option v-for="a in agentPool" :key="a.id" :value="a.id" :label="a.name" />
        </t-select>
        <div v-if="agentsError" class="twai__agent-err">
          {{ t('kg.sb.aiAgentsError') }}
          <t-button size="small" variant="text" theme="primary" @click="loadAgents">{{ t('kg.sb.aiRetry') }}</t-button>
        </div>
      </div>
      <div ref="chatBox" class="twai__msgs">
        <template v-if="!agentId">
          <div class="twai__hint">{{ t('kg.tw.aiAgentNone') }}</div>
        </template>
        <template v-else>
          <div v-for="(m, i) in msgs" :key="i" class="twai__msg" :class="`is-${m.role}`">
            <div class="twai__bubble">{{ m.text }}</div>
          </div>
          <div v-if="streamingText" class="twai__msg is-assistant">
            <div class="twai__bubble is-streaming">{{ streamingText }}</div>
          </div>
          <div v-if="!msgs.length" class="twai__hint">{{ t('kg.tw.aiInputPh') }}</div>
        </template>
      </div>
      <div class="twai__quick">
        <t-button v-for="w in moduleButtons" :key="w.type" size="small" variant="outline"
          @click="emit('addModule', w.type)">{{ w.label }}</t-button>
      </div>
      <div class="twai__input">
        <t-textarea v-model="draft" :autosize="{ minRows: 2, maxRows: 4 }" :placeholder="t('kg.tw.aiInputPh')"
          @keydown.enter.exact.prevent="send" />
        <t-button size="small" theme="primary" :loading="isStreaming" :disabled="!draft.trim()" @click="send">
          {{ t('kg.sb.aiSend') }}
        </t-button>
      </div>
    </template>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, onMounted, ref, watch } from 'vue'
import { MessagePlugin } from 'tdesign-vue-next'
import { useI18n } from 'vue-i18n'
import { createSessions } from '@/api/chat'
import { listAgents } from '@/api/agent'
import { useAgentPanelChat } from '../agent-panel-chat'
import type { TwinWidget } from '../api'

type TwinWidgetType = TwinWidget['type']

const props = defineProps<{ domainId: string; domainName: string; collapsed?: boolean; objects?: string[] }>()
const emit = defineEmits<{
  (e: 'addModule', type: TwinWidgetType, objectName?: string): void
  (e: 'undo'): void
  (e: 'redo'): void
  (e: 'toggle'): void
  (e: 'canUndoRedo', payload: { undo: boolean; redo: boolean }): void
}>()
const { t } = useI18n()


const agents = ref<Array<{ id: string; name: string }>>([])
const agentId = ref(localStorage.getItem(`weknora.tw.agent.${props.domainId}`) || '')
const sessionKey = `weknora.tw.session.${props.domainId}`
const sessionId = ref(localStorage.getItem(sessionKey) || '')
const msgs = ref<Array<{ role: 'user' | 'assistant' | 'note'; text: string }>>([])
const draft = ref('')
const chatBox = ref<HTMLElement>()
const { streaming: isStreaming, streamingText, error: chatError, send: sendChat } = useAgentPanelChat()
const canUndo = ref(false)
const canRedo = ref(false)

const moduleButtons: Array<{ type: TwinWidgetType; label: string }> = [
  { type: 'scene', label: t('kg.tw.wScene') },
  { type: 'stat', label: t('kg.tw.wStat') },
  { type: 'chart', label: t('kg.tw.wChart') },
  { type: 'ring', label: t('kg.tw.wRing') },
  { type: 'alarm', label: t('kg.tw.wAlarm') },
  { type: 'graph', label: t('kg.tw.wGraph') },
  { type: 'table', label: t('kg.tw.wTable') },
]

// 轻量指令解析(组件类型封闭集):添加类指令 → 组件类型
const typeKeywords: Array<{ type: TwinWidget['type'], words: RegExp }> = [
  { type: 'scene', words: /3d|场景|三维|scene/i },
  { type: 'stat', words: /统计|指标|kpi|概览|stat/i },
  { type: 'chart', words: /图表|趋势|折线|柱状|chart|产量|能耗/i },
  { type: 'alarm', words: /告警|报警|alarm|异常列表/i },
  { type: 'ring', words: /环形|占比|oee|圆环|ring|donut/i },
  { type: 'graph', words: /图谱|关系图|graph|拓扑/i },
  { type: 'table', words: /表格|明细|列表|table/i },
]
function parseAddCommand(text: string): { type: TwinWidgetType; object?: string } | null {
  if (!/添加|新增|加一?个|加上|add/i.test(text)) return null
  let type: TwinWidgetType | null = null
  for (const kw of typeKeywords) {
    if (kw.words.test(text)) { type = kw.type; break }
  }
  if (!type) return null
  // 对象名:文本中出现的已发布对象名(长名优先防前缀误配)
  let object: string | undefined
  const objs = (props.objects || []).filter(Boolean).sort((a, b) => b.length - a.length)
  for (const name of objs) {
    if (text.includes(name)) { object = name; break }
  }
  return { type, object }
}

const agentsError = ref(false)

async function loadAgents() {
  agentsError.value = false
  try {
    const res: any = await listAgents({ creator: 'all' })
    agents.value = (res?.data || res || []).filter((a: any) => !a.is_builtin)
    // 自动绑定:仅智能体模式;kg_domains 含当前域优先;域名未就绪等 watch
    autoPickAgent()
  } catch {
    agents.value = []
    agentsError.value = true
  }
  emit('canUndoRedo', { undo: canUndo.value, redo: canRedo.value })
}

onMounted(() => { loadAgents() })

const agentPool = computed(() => agents.value.filter((a: any) => a.config?.agent_mode))
function autoPickAgent() {
  if (!agentPool.value.length || !props.domainName) return
  if (agentId.value && agentPool.value.some((a: any) => a.id === agentId.value)) return
  const bound = agentPool.value.find((a: any) => (a.config?.kg_domains || []).includes(props.domainName))
  agentId.value = (bound || agentPool.value[0]).id
  localStorage.setItem(`weknora.tw.agent.${props.domainId}`, agentId.value)
}
watch(() => props.domainName, () => autoPickAgent())

function onAgentChange(v: string) {
  if (v) localStorage.setItem(`weknora.tw.agent.${props.domainId}`, v)
  else localStorage.removeItem(`weknora.tw.agent.${props.domainId}`)
}

function scrollBottom() {
  nextTick(() => { chatBox.value?.scrollTo({ top: chatBox.value.scrollHeight }) })
}

function appendNote(text: string) {
  msgs.value.push({ role: 'note', text })
  scrollBottom()
}

async function send() {
  const q = draft.value.trim()
  if (!q) return
  // 快捷指令:添加模块(组件类型封闭集,词面匹配,无需 LLM)
  const parsed = parseAddCommand(q)
  if (parsed) {
    draft.value = ''
    emit('addModule', parsed.type, parsed.object)
    const tail = parsed.object ? ` · ${parsed.object}` : ''
    appendNote(`[助手] ${t('kg.tw.aiApplied', { n: typeLabel(parsed.type) })}${tail}`)
    return
  }
  if (!agentId.value) { MessagePlugin.warning(t('kg.tw.aiAgentNone')); return }
  draft.value = ''
  msgs.value.push({ role: 'user', text: q })
  scrollBottom()
  await runChat(q)
}

function typeLabel(type: TwinWidgetType): string {
  return moduleButtons.find((m) => m.type === type)?.label || type
}

async function runChat(q: string) {
  let sid = sessionId.value
  if (!sid) {
    const res: any = await createSessions({ title: `孪生助手-${props.domainName}` })
    sid = res?.data?.id || res?.id
    if (sid) { sessionId.value = sid; localStorage.setItem(sessionKey, sid) }
  }
  if (!sid) { MessagePlugin.error('session 创建失败'); return }
  const answer = await sendChat(sid, q, agentId.value, [props.domainName])
  if (!answer) {
    msgs.value.push({ role: 'note', text: `⚠ ${chatError.value || '未收到回复'}` })
  }
  msgs.value.push({ role: 'assistant', text: answer || '(未收到回复)' })
  streamingText.value = ''
  scrollBottom()
}

function setUndoRedo(u: boolean, r: boolean) { canUndo.value = u; canRedo.value = r }
defineExpose({ appendNote, setUndoRedo })
</script>

<style lang="less" scoped>
.twai {
  display: flex; flex-direction: column; height: 100%;
  background: linear-gradient(180deg, rgba(17, 32, 58, .92), rgba(14, 26, 48, .95));
  border-left: 1px solid rgba(72, 140, 255, .25);
  flex: 0 0 330px; width: 330px; min-width: 0;
  &.is-collapsed {
    flex-basis: 46px; width: 46px; cursor: pointer;
    .twai__head { flex-direction: column; gap: 6px; padding: 10px 0; height: 100%; }
    .twai__title { writing-mode: vertical-rl; letter-spacing: 4px; font-size: 12px; }
    .twai__head-ops { display: none; }
  }
  &.is-collapsed:hover { background: var(--td-bg-color-secondarycontainer, var(--td-bg-color-page)); }
  &__head { display: flex; align-items: center; justify-content: space-between; padding: 8px 10px; }
  &__title { font-weight: 600; font-size: 13px; color: #dce8fb;
    background: linear-gradient(90deg, #7dd3fc, #22d3ee);
    -webkit-background-clip: text; background-clip: text; -webkit-text-fill-color: transparent; }
  &__head-ops { display: flex; gap: 2px; }
  &__agent { padding: 0 10px 8px; }
  &__msgs { flex: 1; overflow-y: auto; padding: 10px; display: flex; flex-direction: column; gap: 8px; min-height: 120px; }
  &__msg {
    display: flex;
    &.is-user { justify-content: flex-end; }
    &.is-note { justify-content: center; }
  }
  &__bubble {
    max-width: 88%; padding: 8px 10px; border-radius: 10px; font-size: 12px; line-height: 1.6;
    white-space: pre-wrap; word-break: break-word; color: #dce8fb;
    background: rgba(17, 32, 58, .7); border: 1px solid rgba(72, 140, 255, .2);
    .is-user & { background: linear-gradient(135deg, rgba(56, 189, 248, .25), rgba(34, 211, 238, .18)); border-color: rgba(56, 189, 248, .45); color: #e8f6ff; }
    .is-note & { font-size: 11px; color: #7d93b8; background: transparent; border: 1px dashed rgba(72, 140, 255, .3); }
    &.is-streaming { opacity: .8; }
  }
  &__hint { font-size: 12px; color: #55688a; padding: 12px; line-height: 1.7; }
  &__agent-err { font-size: 11px; color: var(--td-error-color, #d54941); margin-top: 4px; display: flex; align-items: center; gap: 4px; }
  &__quick { display: flex; gap: 6px; padding: 6px 10px; flex-wrap: wrap; border-top: 1px solid rgba(72, 140, 255, .2); }
  &__input { display: flex; gap: 6px; align-items: flex-end; padding: 8px 10px 10px; }
}
</style>
