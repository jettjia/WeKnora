<template>
  <div class="sbai" :class="{ 'is-collapsed': props.collapsed }">
    <div class="sbai__head" :class="{ 'is-collapsible': props.collapsed }" @click="props.collapsed && emit('toggle')"
      :title="collapsed ? t('kg.sb.aiTitle') : ''">
      <t-button v-if="props.collapsed" size="small" variant="text" @click.stop="emit('toggle')">
        <t-icon name="chevron-left" />
      </t-button>
      <span class="sbai__title">{{ t('kg.sb.aiTitle') }}</span>
      <t-button v-if="!props.collapsed" size="small" variant="text" @click="emit('toggle')">
        <t-icon name="chevron-right" />
      </t-button>
    </div>
    <template v-if="!props.collapsed">
      <div class="sbai__agent">
        <t-select v-model="agentId" size="small" clearable :placeholder="t('kg.sb.aiAgentPick')" @change="onAgentChange">
          <t-option v-for="a in agentPool" :key="a.id" :value="a.id" :label="a.name" />
        </t-select>
        <div v-if="agentsError" class="sbai__agent-err">
          {{ t('kg.sb.aiAgentsError') }}
          <t-button size="small" variant="text" theme="primary" @click="loadAgents">{{ t('kg.sb.aiRetry') }}</t-button>
        </div>
      </div>
      <div class="sbai__tabs">
        <button v-for="tb in tabs" :key="tb.key" class="sbai__tab" :class="{ 'is-on': tab === tb.key }" @click="tab = tb.key">
          {{ tb.label }}
        </button>
      </div>

      <!-- 推演对话 -->
      <template v-if="tab === 'chat'">
        <div ref="chatBox" class="sbai__msgs">
          <template v-if="!agentId">
            <div class="sbai__hint">{{ t('kg.sb.aiAgentNone') }}</div>
          </template>
          <template v-else>
            <div class="sbai__msg is-note">
              <div class="sbai__bubble">{{ t('kg.sb.aiGreet') }}</div>
            </div>
            <div v-for="(m, i) in msgs" :key="i" class="sbai__msg" :class="`is-${m.role}`">
              <span v-if="m.role !== 'user'" class="sbai__ava is-agent">✦</span>
              <div class="sbai__col">
                <span class="sbai__who">{{ m.role === 'user' ? t('kg.tw.aiYou') : t('kg.sb.aiAgent') }}</span>
                <div class="sbai__bubble">{{ m.text }}</div>
              </div>
              <span v-if="m.role === 'user'" class="sbai__ava is-user">◉</span>
            </div>
            <div v-if="isStreaming" class="sbai__msg is-note">
              <div class="sbai__bubble">{{ toolHint ? `⚙ ${toolHint}` : '思考中…' }}</div>
            </div>
            <div v-if="chatError" class="sbai__msg is-note">
              <div class="sbai__bubble">⚠ {{ chatError }}</div>
            </div>
            <div v-if="isStreaming" class="sbai__msg is-note">
              <div class="sbai__bubble">{{ toolHint ? `⚙ ${toolHint}` : '思考中…' }}</div>
            </div>
            <div v-if="chatError" class="sbai__msg is-note">
              <div class="sbai__bubble">⚠ {{ chatError }}</div>
            </div>
            <div v-if="streamingText" class="sbai__msg is-assistant">
              <div class="sbai__bubble is-streaming">{{ streamingText }}</div>
            </div>
          </template>
        </div>
        <div class="sbai__quick">
          <t-button size="small" variant="outline" :disabled="!worldId" @click="quick('step5')">{{ t('kg.sb.aiQuick1') }}</t-button>
          <t-button size="small" variant="outline" :disabled="!worldId" @click="quick('risk')">{{ t('kg.sb.aiQuick2') }}</t-button>
          <t-button size="small" variant="outline" :disabled="!worldId" @click="quick('explain')">{{ t('kg.sb.aiQuick3') }}</t-button>
        </div>
        <div class="sbai__input">
          <t-textarea v-model="draft" :autosize="{ minRows: 2, maxRows: 4 }" :placeholder="t('kg.sb.aiInputPh')"
            @keydown.enter.exact.prevent="send" />
          <t-button size="small" theme="primary" :loading="isStreaming" :disabled="!agentId || !draft.trim()" @click="send">
            {{ t('kg.sb.aiSend') }}
          </t-button>
        </div>
      </template>

      <!-- 行动审计 -->
      <template v-else-if="tab === 'audit'">
        <div class="sbai__list">
          <div v-if="!effects.length" class="sbai__hint">{{ t('kg.sb.aiAuditEmpty') }}</div>
          <div v-for="ef in effects" :key="ef.id" class="sbai__effect">
            <div class="sbai__effect-head">
              <t-tag size="small" :theme="ef.level === 'L1' ? 'primary' : 'warning'" variant="light">
                {{ ef.level === 'L1' ? t('kg.sb.effectL1') : t('kg.sb.effectL2') }}
              </t-tag>
              <span class="sbai__effect-tick">T{{ ef.tick }}</span>
            </div>
            <div class="sbai__effect-desc">{{ ef.detail?.desc || ef.detail?.error || '-' }}</div>
            <div v-if="ef.entityRefs?.object" class="sbai__effect-ref">
              {{ ef.entityRefs.object }} · {{ ef.entityRefs.entityKey }}
              <template v-if="ef.entityRefs.delta"> ({{ ef.entityRefs.delta }})</template>
            </div>
          </div>
        </div>
      </template>

      <!-- 推荐问答 -->
      <template v-else>
        <div class="sbai__list">
          <div v-if="!cqs.length" class="sbai__hint">{{ t('kg.sb.aiAskEmpty') }}</div>
          <button v-for="cq in cqs" :key="cq.id" class="sbai__cq" @click="askCQ(cq)">
            <span>{{ cq.question }}</span>
            <t-tag size="small" :theme="cq.status === 'ok' ? 'success' : cq.status === 'part' ? 'warning' : 'default'" variant="light">
              {{ cq.status === 'ok' ? t('kg.cq.ok') : cq.status === 'part' ? t('kg.cq.part') : t('kg.cq.no') }}
            </t-tag>
          </button>
        </div>
      </template>
    </template>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, onMounted, ref, watch } from 'vue'
import { MessagePlugin } from 'tdesign-vue-next'
import { useI18n } from 'vue-i18n'
import { createSessions } from '@/api/chat'
import { listAgents } from '@/api/agent'
import { listCQs } from '../api'
import { useAgentPanelChat } from '../agent-panel-chat'
import { listWorlds, stepWorld, type SimEffect } from '../api'

const props = defineProps<{ domainId: string; domainName: string; worldId: string; collapsed?: boolean }>()
const emit = defineEmits<{
  (e: 'toggle'): void
}>()
const { t } = useI18n()



const tab = ref<'chat' | 'audit' | 'ask'>('chat')
const tabs = [
  { key: 'chat' as const, label: t('kg.sb.aiChat') },
  { key: 'audit' as const, label: t('kg.sb.aiAudit') },
  { key: 'ask' as const, label: t('kg.sb.aiAsk') },
]

const agents = ref<Array<{ id: string; name: string }>>([])
const agentId = ref(localStorage.getItem(`weknora.sb.agent.${props.domainId}`) || '')
const sessionKey = `weknora.sb.session.${props.domainId}`
const sessionId = ref(localStorage.getItem(sessionKey) || '')
const msgs = ref<Array<{ role: 'user' | 'assistant' | 'note'; text: string }>>([])
const draft = ref('')
const chatBox = ref<HTMLElement>()
const { streaming: isStreaming, streamingText, error: chatError, send: sendChat } = useAgentPanelChat()
const toolHint = ref('')

const effects = ref<SimEffect[]>([])
const cqs = ref<Array<{ id: string; question: string; status: string }>>([])

const agentsError = ref(false)

async function loadAgents() {
  agentsError.value = false
  try {
    const res: any = await listAgents({ creator: 'all' })
    agents.value = (res?.data || res || []).filter((a: any) => !a.is_builtin)
    autoPickAgent()
  } catch {
    agents.value = []
    agentsError.value = true
  }
}

onMounted(() => { loadAgents(); loadCQs() })

watch(() => props.worldId, () => { tab.value === 'audit' && loadEffects() })
watch(tab, (v) => { if (v === 'audit') loadEffects(); if (v === 'ask') loadCQs() })

function onAgentChange(v: string) {
  if (v) localStorage.setItem(`weknora.sb.agent.${props.domainId}`, v)
  else localStorage.removeItem(`weknora.sb.agent.${props.domainId}`)
}

async function loadEffects() {
  if (!props.worldId) { effects.value = []; return }
  try {
    const st: any = await import('../api').then((m) => m.getWorldState(props.worldId))
    effects.value = (st?.recentEffects || []) as SimEffect[]
  } catch { effects.value = [] }
}

async function loadCQs() {
  if (!props.domainId) return
  try {
    const res: any = await listCQs(props.domainId)
    cqs.value = res || []
  } catch { cqs.value = [] }
}

function scrollBottom() {
  nextTick(() => { chatBox.value?.scrollTo({ top: chatBox.value.scrollHeight }) })
}

function appendNote(text: string) {
  msgs.value.push({ role: 'note', text })
  scrollBottom()
}

// 自动绑定:仅选智能体模式(agent_mode)的智能体;优先 kg_domains 绑定当前域者。
// 域名未就绪(世界未加载)时不选,等 watch 触发。
const agentPool = computed(() => agents.value.filter((a: any) => a.config?.agent_mode))
function autoPickAgent() {
  if (!agentPool.value.length || !props.domainName) return
  const saved = agentId.value
  if (saved && agentPool.value.some((a: any) => a.id === saved)) return
  const bound = agentPool.value.find((a: any) => (a.config?.kg_domains || []).includes(props.domainName))
  agentId.value = (bound || agentPool.value[0]).id
  localStorage.setItem(`weknora.sb.agent.${props.domainId}`, agentId.value)
  appendNote(`[指挥] ${t('kg.sb.aiPicked')} ${(bound || agentPool.value[0]).name}`)
}
watch(() => props.domainName, () => autoPickAgent())

async function ensureSession() {
  if (sessionId.value) return sessionId.value
  const res: any = await createSessions({ title: `沙盘指挥-${props.domainName}` })
  sessionId.value = res?.data?.id || res?.id
  if (sessionId.value) localStorage.setItem(sessionKey, sessionId.value)
  return sessionId.value
}

async function send() {
  const q = draft.value.trim()
  if (!q || !agentId.value) return
  draft.value = ''
  msgs.value.push({ role: 'user', text: q })
  scrollBottom()
  await runChat(q)
}

async function askCQ(cq: { question: string }) {
  if (!agentId.value) return
  msgs.value.push({ role: 'user', text: cq.question })
  scrollBottom()
  await runChat(cq.question)
}

async function runChat(q: string) {
  const sid = await ensureSession()
  if (!sid) { MessagePlugin.error('session 创建失败'); return }
  toolHint.value = ''
  const answer = await sendChat(sid, q, agentId.value, [props.domainName], {
    onToolCall: (tool) => { toolHint.value = tool; scrollBottom() },
  })
  msgs.value.push({ role: 'assistant', text: answer || '(未收到回复)' })
  streamingText.value = ''
  toolHint.value = ''
  scrollBottom()
}

async function quick(kind: 'step5' | 'risk' | 'explain') {
  if (!props.worldId) return
  if (kind === 'step5') {
    const w: any = await stepWorld(props.worldId, 5)
    appendNote(`[指挥] ${t('kg.sb.aiQuick1')} → Tick ${w?.tick ?? '?'}`)
    return
  }
  const st: any = await import('../api').then((m) => m.getWorldState(props.worldId))
  const p = st?.posture
  if (kind === 'risk') {
    const top = p?.risks?.[0]
    appendNote(top
      ? `[指挥] ${t('kg.sb.riskTop')}: ${top.label}(${top.score.toFixed(2)}) — ${top.reasons?.join('; ')}`
      : `[指挥] ${t('kg.sb.riskEmpty')}`)
    return
  }
  appendNote(`[指挥] ${p?.summary || '-'}`)
}

defineExpose({ appendNote, loadEffects, ask: (text: string) => { draft.value = text; send() } })
</script>

<style lang="less" scoped>
.sbai {
  display: flex;
  flex-direction: column;
  height: 100%;
  background: var(--td-bg-color-container);
  border-left: 1px solid var(--td-component-stroke);
  flex: 0 0 350px;
  min-width: 0;
  overflow: hidden;
  &.is-collapsed {
    flex-basis: 46px; width: 46px; cursor: pointer;
    .sbai__head { flex-direction: column; gap: 6px; padding: 10px 0; align-items: center; height: 100%; }
    .sbai__title { writing-mode: vertical-rl; letter-spacing: 4px; font-size: 12px; }
  }
  &.is-collapsed:hover { background: var(--td-bg-color-secondarycontainer, var(--td-bg-color-page)); }

  &__head { display: flex; align-items: center; justify-content: space-between; padding: 8px 10px; }
  &__title { font-weight: 600; font-size: 13px; }
  &__agent { padding: 0 10px 8px; }
  &__tabs { display: flex; gap: 4px; padding: 0 10px 8px; border-bottom: 1px solid var(--td-component-stroke); }
  &__tab {
    border: none; background: transparent; cursor: pointer; font-size: 12px; padding: 4px 10px;
    border-radius: 12px; color: var(--td-text-color-secondary);
    &.is-on { background: var(--td-brand-color-light, rgba(124, 77, 255, .12)); color: var(--td-brand-color); font-weight: 600; }
  }
  &__msgs { flex: 1; overflow-y: auto; padding: 10px; display: flex; flex-direction: column; gap: 8px; }
  &__msg {
    display: flex; align-items: flex-start; gap: 7px;
    &.is-user { justify-content: flex-end; }
    &.is-note { justify-content: center; }
  }
  &__col { display: flex; flex-direction: column; gap: 3px; max-width: 86%; }
  &__who { font-size: 10px; color: #55688a; }
  &__ava {
    flex: 0 0 26px; width: 26px; height: 26px; border-radius: 50%; display: inline-flex;
    align-items: center; justify-content: center; font-size: 13px; font-weight: 700;
    &.is-agent { background: linear-gradient(135deg, rgba(124, 77, 255, .28), rgba(56, 160, 255, .2));
      border: 1px solid rgba(124, 129, 255, .55); color: #c4b5fd; box-shadow: 0 0 10px rgba(124, 77, 255, .25); }
    &.is-user { background: linear-gradient(135deg, rgba(56, 189, 248, .25), rgba(34, 211, 238, .18));
      border: 1px solid rgba(56, 189, 248, .5); color: #7de6f4; }
  }
  &__bubble {
    max-width: 88%; padding: 8px 10px; border-radius: 10px; font-size: 12px; line-height: 1.6;
    white-space: pre-wrap; word-break: break-word;
    background: var(--td-bg-color-secondarycontainer, var(--td-bg-color-page));
    .is-user & { background: var(--app-accent-purple, #7c4dff); color: #fff; }
    .is-note & { font-size: 11px; color: var(--td-text-color-secondary); background: transparent; border: 1px dashed var(--td-component-stroke); }
    &.is-streaming { opacity: .75; }
  }
  &__hint { font-size: 12px; color: var(--td-text-color-placeholder); padding: 12px; line-height: 1.7; }
  &__agent-err { font-size: 11px; color: var(--td-error-color, #d54941); margin-top: 4px; display: flex; align-items: center; gap: 4px; }
  &__quick { display: flex; gap: 6px; padding: 6px 10px; flex-wrap: wrap; border-top: 1px solid var(--td-component-stroke); }
  &__input { display: flex; gap: 6px; align-items: flex-end; padding: 8px 10px 10px; }
  &__list { flex: 1; overflow-y: auto; padding: 10px; display: flex; flex-direction: column; gap: 8px; }
  &__effect {
    border: 1px solid var(--td-component-stroke); border-radius: 8px; padding: 8px; font-size: 12px;
  }
  &__effect-head { display: flex; align-items: center; gap: 6px; margin-bottom: 4px; }
  &__effect-tick { color: var(--td-text-color-secondary); font-size: 11px; }
  &__effect-desc { line-height: 1.5; }
  &__effect-ref { color: var(--td-text-color-secondary); font-size: 11px; margin-top: 4px; }
  &__cq {
    display: flex; align-items: center; justify-content: space-between; gap: 8px; text-align: left;
    border: 1px solid var(--td-component-stroke); border-radius: 8px; padding: 8px; cursor: pointer;
    background: transparent; font-size: 12px; color: var(--td-text-color-primary);
    &:hover { border-color: var(--td-brand-color); }
  }
}
</style>
