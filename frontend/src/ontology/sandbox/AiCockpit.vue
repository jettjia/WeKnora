<template>
  <div class="flex flex-col h-full bg-[var(--sbx-header)] min-w-0 overflow-hidden">
    <!-- 头部 -->
    <div class="p-2.5 border-b border-slate-800 flex items-center justify-between shrink-0">
      <span class="font-bold text-slate-100 text-xs tracking-wide">AI 推演指挥台</span>
      <button class="text-slate-400 hover:text-slate-100 p-1" title="收起控制台" @click="emit('collapse')">
        <ChevronRight class="w-3.5 h-3.5" />
      </button>
    </div>

    <!-- 快捷行动 -->
    <div class="p-2 grid grid-cols-2 gap-2 border-b border-slate-800/80 bg-slate-950/50 shrink-0">
      <button class="py-1 px-2 rounded bg-slate-900 hover:bg-slate-800 text-slate-300 border border-slate-800 text-[11px] font-medium transition disabled:opacity-40"
        :disabled="!worldId || archived" @click="quick('step5')">推进5个Tick</button>
      <button class="py-1 px-2 rounded bg-slate-900 hover:bg-slate-800 text-slate-300 border border-slate-800 text-[11px] font-medium transition"
        @click="quick('risk')">查看最高风险</button>
    </div>

    <!-- 页签 -->
    <div class="flex items-center border-b border-slate-800 text-[11px] px-2 pt-1 shrink-0">
      <button v-for="tb in tabDefs" :key="tb.key" @click="tab = tb.key"
        class="flex-1 py-1 text-center font-medium border-b-2 transition"
        :class="tab === tb.key ? 'border-blue-500 text-cyan-300' : 'border-transparent text-slate-400 hover:text-slate-200'">
        {{ tb.label }}
      </button>
    </div>

    <!-- 推演对话 -->
    <template v-if="tab === 'chat'">
      <div ref="chatBox" class="flex-1 overflow-y-auto p-3 space-y-3">
        <div v-if="!agentId" class="text-[11px] text-slate-500 leading-relaxed p-2 border border-dashed border-slate-800 rounded-lg">
          本域未绑定智能体:到「智能体」页为本业务域绑定一个助手后,这里会自动启用;下方快捷操作仍可直接驱动沙盘。
        </div>
        <div v-else class="border border-slate-800/70 bg-slate-900/40 rounded-lg p-2 text-[11px] text-slate-400 leading-relaxed">
          我是本域的推演指挥。可以问我世界态势、风险实体、行动建议,或解读最新传播链。
        </div>

        <div v-for="(m, i) in msgs" :key="i">
          <!-- 用户 -->
          <div v-if="m.role === 'user'" class="space-y-1">
            <div class="flex items-center justify-between text-[10px] text-slate-500 font-mono">
              <span class="text-purple-400 font-semibold">用户</span><span>{{ m.time }}</span>
            </div>
            <div class="p-2.5 rounded-lg bg-slate-900 border border-slate-800 text-slate-200 text-xs leading-relaxed whitespace-pre-wrap">{{ m.text }}</div>
          </div>
          <!-- 笔记 -->
          <div v-else-if="m.role === 'note'" class="text-center text-[10px] text-slate-500 py-0.5">{{ m.text }}</div>
          <!-- 助手 -->
          <div v-else class="space-y-1">
            <div class="flex items-center justify-between text-[10px] text-slate-500 font-mono">
              <span class="text-emerald-400 font-semibold">Agent</span>
              <div class="flex items-center gap-1.5"><span>{{ m.time }}</span></div>
            </div>
            <div class="p-2.5 rounded-lg bg-slate-900/90 border border-slate-800 text-slate-300 text-xs space-y-2">
              <div class="flex items-center gap-1.5 text-slate-400 text-[10px] pb-1 border-b border-slate-800">
                <span class="w-1.5 h-1.5 rounded-full bg-emerald-400 animate-ping" />
                <span class="text-emerald-400">推理过程</span>
              </div>
              <p class="text-[11px] leading-relaxed whitespace-pre-wrap">{{ m.text }}</p>
            </div>
          </div>
        </div>

        <div v-if="isStreaming" class="p-2 rounded-lg bg-slate-900/60 border border-slate-800 text-[11px] text-cyan-300/80">
          <span class="inline-flex items-center gap-1.5">
            <span class="w-1.5 h-1.5 rounded-full bg-cyan-400 animate-ping" />
            {{ toolHint ? `⚙ ${toolHint}` : '因果推演中…' }}
          </span>
          <p v-if="streamingText" class="mt-1.5 text-slate-300 whitespace-pre-wrap">{{ streamingText }}</p>
        </div>
        <div v-if="chatError" class="p-2 rounded-lg bg-rose-950/40 border border-rose-500/40 text-[11px] text-rose-300">⚠ {{ chatError }}</div>
      </div>

      <!-- 输入区 -->
      <div class="p-2.5 border-t border-slate-800 bg-[var(--sbx-aside)] space-y-2 shrink-0">
        <textarea v-model="draft" rows="2" placeholder="向推演指挥提问…(Enter 发送, Shift+Enter 换行)"
          class="w-full bg-slate-950 border border-slate-800 rounded-md p-2 text-slate-200 placeholder-slate-500 text-xs focus:outline-none focus:border-cyan-500/60 resize-none"
          @keydown="onKey" />
        <div class="flex items-center justify-between gap-2">
          <span v-if="agentName" class="text-[10px] text-slate-500 truncate min-w-0" :title="agentName">推演指挥 · {{ agentName }}</span>
          <span v-else class="text-[10px] text-slate-500">本域未绑定智能体</span>
          <div class="flex items-center gap-1.5 shrink-0">
            <button class="px-2 py-0.5 rounded hover:bg-slate-800 text-slate-400 text-xs transition disabled:opacity-40"
              :disabled="isStreaming || clearing" title="清空推演对话(连同服务端会话历史)" @click="clearChat">清空</button>
            <!-- 与业务建模助手输入栏同款交互:同一位置状态切换——回复中原位变「停止」,点一下即暂停;停止后按钮回到「发送」,草稿保留 -->
            <button v-if="isStreaming" title="停止生成"
              class="px-3 py-1 rounded bg-rose-600/90 hover:bg-rose-500 text-white font-medium text-xs transition"
              @click="stopChat">■ 停止</button>
            <button v-else title="发送 · Enter"
              class="px-3 py-1 rounded bg-blue-600 hover:bg-blue-500 disabled:opacity-40 text-white font-medium text-xs transition"
              :disabled="!agentId || !draft.trim()" @click="send">发送</button>
          </div>
        </div>
      </div>
    </template>

    <!-- 行动审计 -->
    <template v-else-if="tab === 'audit'">
      <div class="flex-1 overflow-y-auto p-2.5 space-y-2">
        <div v-if="!effects.length" class="text-[11px] text-slate-500 p-2 border border-dashed border-slate-800 rounded-lg">
          暂无模拟效果 —— 施加行动或推进世界后,这里按 Tick 记录 L1/L2 审计。
        </div>
        <div v-for="ef in effectsSorted" :key="ef.id" class="p-2.5 bg-slate-900/70 border border-slate-800 rounded-lg space-y-1">
          <div class="flex items-center justify-between">
            <span class="px-1.5 py-0.5 rounded text-[10px] font-bold"
              :class="ef.level === 'L1' ? 'bg-blue-950 text-blue-300 border border-blue-500/40' : 'bg-purple-950 text-purple-300 border border-purple-500/40'">
              {{ ef.level === 'L1' ? '行动效果' : '规则传播' }}
            </span>
            <span class="text-cyan-400 font-mono text-[10px]">T{{ ef.tick }}</span>
          </div>
          <div class="text-[11px] text-slate-200 leading-snug">{{ ef.detail?.desc || ef.detail?.error || ef.detail?.summary || '-' }}</div>
          <div v-if="ef.entityRefs?.object" class="text-[10px] text-slate-500 font-mono">
            {{ ef.entityRefs.object }} · {{ ef.entityRefs.entityKey || '-' }}
            <template v-if="ef.entityRefs.delta"> ({{ ef.entityRefs.delta }})</template>
          </div>
        </div>
      </div>
    </template>

    <!-- 推荐问答 -->
    <template v-else>
      <div class="flex-1 overflow-y-auto p-2.5 space-y-2">
        <div v-if="!cqs.length" class="text-[11px] text-slate-500 p-2 border border-dashed border-slate-800 rounded-lg">
          本域暂无能力问题(CQ) —— 到本体工作台「能力问题」页创建,或直接在对话里提问。
        </div>
        <button v-for="cq in cqs" :key="cq.id" @click="askCQ(cq)"
          class="w-full flex items-center justify-between gap-2 text-left border border-slate-800 rounded-lg p-2 text-[11px] text-slate-300 bg-slate-900/50 hover:border-cyan-500/50 hover:text-cyan-200 transition">
          <span class="leading-snug">{{ cq.question }}</span>
          <span class="shrink-0 px-1.5 py-0.5 rounded text-[9px] font-mono"
            :class="cq.status === 'ok' ? 'text-emerald-300 bg-emerald-950/60' : cq.status === 'part' ? 'text-amber-300 bg-amber-950/60' : 'text-slate-400 bg-slate-800'">
            {{ cq.status === 'ok' ? '已覆盖' : cq.status === 'part' ? '部分' : '未覆盖' }}
          </span>
        </button>
      </div>
    </template>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, onMounted, ref, watch } from 'vue'
import { ChevronRight } from 'lucide-vue-next'
import { MessagePlugin } from 'tdesign-vue-next'
import { createSessions } from '@/api/chat'
import { listAgents } from '@/api/agent'
import { clearSession } from '@/components/sessionMutations'
import { listCQs } from '../api'
import { useAgentPanelChat } from '../agent-panel-chat'
import {
  adoptForkWorld, archived, doStep, domainName, effects, loadWorlds, refreshAll, simConclusion, tick, topRisks, worldId, worlds,
} from './useSandbox'

const props = defineProps<{ domainId: string }>()
const emit = defineEmits<{ (e: 'collapse'): void }>()

const tab = ref<'chat' | 'audit' | 'ask'>('chat')
const tabDefs = [
  { key: 'chat' as const, label: '推演对话' },
  { key: 'audit' as const, label: '行动审计' },
  { key: 'ask' as const, label: '推荐问答' },
]

const agents = ref<Array<{ id: string; name: string }>>([])
const sessionKey = `weknora.sb.session.${props.domainId}`
const sessionId = ref(localStorage.getItem(sessionKey) || '')
const msgs = ref<Array<{ role: 'user' | 'assistant' | 'note'; text: string; time: string }>>([])
const draft = ref('')
const chatBox = ref<HTMLElement>()
const { streaming: isStreaming, streamingText, error: chatError, stopped: chatStopped, send: sendChat, stop: stopChat } = useAgentPanelChat()
const toolHint = ref('')
const cqs = ref<Array<{ id: string; question: string; status: string }>>([])

// ---- 推演跟随:agent 在对话里用 sim_* 工具克隆/复用/推进世界时,沙盘主视图自动跟过去 ----
// 否则推演发生在另一个世界,主视图还停在旧世界,用户"对话了却看不到推演传播动"。
// SSE tool_call 事件带 arguments,延迟 1.6s(工具完成)后按三条路径认领:
// ① 参数直指:工具参数带 world_id(读/写都指),按它精确接管;
// ② 新建:找对话开始后新出现的世界;
// ③ 复用兜底:注入/推进都会碰 updatedAt,找对话期间被更新的世界。
let preChatWorldIds = new Set<string>()
let chatStartTs = 0
let createSeen = false
let pendingWorldId = ''
let usedSimInChat = false
let followTimer: number | undefined
function scheduleFollow(tool: string, args?: Record<string, unknown>) {
  if (tool.startsWith('sim_')) createSeen = tool === 'sim_create_world' || createSeen
  const wid = String(args?.world_id || args?.worldId || '')
  if (wid) pendingWorldId = wid
  if (followTimer) window.clearTimeout(followTimer)
  followTimer = window.setTimeout(() => { void followSim() }, 1600)
}
async function adoptIfDifferent(w: { id: string; name: string }) {
  if (w.id === worldId.value) { await refreshAll(); return }
  await adoptForkWorld(w.id)
  MessagePlugin.success(`已跟随推演世界「${w.name}」,推演传播会随对话更新`)
}
async function followSim() {
  try {
    await loadWorlds()
    if (createSeen) {
      createSeen = false
      const fresh = worlds.value
        .filter((w) => !preChatWorldIds.has(w.id) && w.status === 'active')
        .sort((a, b) => String(b.createdAt || '').localeCompare(String(a.createdAt || '')))[0]
      if (fresh) { await adoptIfDifferent(fresh); return }
    }
    if (pendingWorldId) {
      const target = worlds.value.find((w) => w.id === pendingWorldId)
      pendingWorldId = ''
      if (target) { await adoptIfDifferent(target); return }
    }
    const touched = worlds.value
      .filter((w) => {
        const ts = Date.parse(String(w.updatedAt || ''))
        return w.status === 'active' && !Number.isNaN(ts) && ts >= chatStartTs - 5000
      })
      .sort((a, b) => Date.parse(String(b.updatedAt || '')) - Date.parse(String(a.updatedAt || '')))[0]
    if (touched) await adoptIfDifferent(touched)
    else if (worldId.value) await refreshAll()
  } catch { /* 跟随失败不影响对话本身 */ }
}

const agentPool = computed(() => agents.value.filter((a: any) => a.config?.agent_mode))
// 智能体随业务域自动解析(kg_domains 绑定),不再二次手选——推演世界下拉已隐含域选择
const boundAgent = computed(() => agentPool.value.find((a: any) => (a.config?.kg_domains || []).includes(domainName.value)))
const agentId = computed(() => boundAgent.value?.id || '')
const agentName = computed(() => boundAgent.value?.name || '')
const effectsSorted = computed(() => [...effects.value].sort((a, b) => b.tick - a.tick))

function now() { return new Date().toTimeString().slice(0, 8) }
function scrollBottom() { nextTick(() => chatBox.value?.scrollTo({ top: chatBox.value.scrollHeight })) }

onMounted(async () => {
  try {
    const res: any = await listAgents({ creator: 'all' })
    agents.value = (res?.data || res || []).filter((a: any) => !a.is_builtin)
  } catch { agents.value = [] }
  loadCQs()
})
watch(tab, (v) => { if (v === 'ask') loadCQs() })

async function loadCQs() {
  if (!props.domainId) return
  try { cqs.value = (await listCQs(props.domainId)) || [] } catch { cqs.value = [] }
}

async function ensureSession() {
  if (sessionId.value) return sessionId.value
  const res: any = await createSessions({ title: `沙盘指挥-${domainName.value}` })
  sessionId.value = res?.data?.id || res?.id
  if (sessionId.value) localStorage.setItem(sessionKey, sessionId.value)
  return sessionId.value
}

async function send() {
  const q = draft.value.trim()
  if (!q || !agentId.value || isStreaming.value) return
  draft.value = ''
  msgs.value.push({ role: 'user', text: q, time: now() })
  scrollBottom()
  await runChat(q)
}
function onKey(e: KeyboardEvent) {
  if (e.key === 'Enter' && !e.shiftKey) { e.preventDefault(); void send() }
}
// 清空 = 面板消息 + 服务端会话历史一起清(下一问不带旧推演上下文),与主对话页
// 会话「清空」同款交互;推演进行中禁用(先 ■ 停止 再清)。
const clearing = ref(false)
async function clearChat() {
  if (clearing.value || isStreaming.value) return
  clearing.value = true
  try {
    if (sessionId.value) await clearSession(sessionId.value)
    draft.value = ''
    msgs.value = []
    chatError.value = ''
    streamingText.value = ''
    simConclusion.value = null
    MessagePlugin.success('推演对话已清空')
  } catch (e: any) {
    MessagePlugin.error(`清空失败:${e?.message || '会话历史清理未成功'}`)
  } finally {
    clearing.value = false
  }
}
async function runChat(q: string) {
  const sid = await ensureSession()
  if (!sid) { MessagePlugin.error('会话创建失败'); return }
  toolHint.value = ''
  preChatWorldIds = new Set(worlds.value.map((w) => w.id))
  chatStartTs = Date.now()
  const answer = await sendChat(sid, q, agentId.value, [domainName.value], {
    onToolCall: (tool: string, args?: Record<string, unknown>) => {
      toolHint.value = tool
      if (tool.startsWith('sim_')) {
        usedSimInChat = true
        appendNote(`⚙ ${tool}`) // 推演链在对话里可见,不再只有一闪而过的提示
        scheduleFollow(tool, args)
      }
      scrollBottom()
    },
  })
  msgs.value.push({ role: 'assistant', text: answer || (chatStopped.value ? '(已停止)' : '(未收到回复)'), time: now() })
  streamingText.value = ''
  toolHint.value = ''
  scrollBottom()
  if (usedSimInChat && answer) {
    // 结论挂到跟随落地后的世界;2.1s 等推演跟随(1.6s)先完成,避免挂到旧世界
    const ans = answer
    const wid0 = worldId.value
    window.setTimeout(() => {
      const wid = worldId.value || wid0
      if (wid) simConclusion.value = { worldId: wid, text: ans, at: now() }
    }, 2100)
  }
  usedSimInChat = false
  if (worldId.value) void refreshAll() // 收尾:把最后一次推进的效果落到传播页
}
async function askCQ(cq: { question: string }) {
  if (!agentId.value) { MessagePlugin.info('请先在下方选择智能体'); return }
  tab.value = 'chat'
  msgs.value.push({ role: 'user', text: cq.question, time: now() })
  scrollBottom()
  await runChat(cq.question)
}
function appendNote(text: string) { msgs.value.push({ role: 'note', text, time: now() }); scrollBottom() }

async function quick(kind: 'step5' | 'risk') {
  if (kind === 'step5') {
    if (!worldId.value || archived.value) return
    await doStep(5)
    appendNote(`[指挥] 推进 5 个 Tick → T${tick.value}`)
    return
  }
  const top = topRisks.value[0]
  appendNote(top ? `[指挥] 最高风险:${top.label} (${Number(top.score).toFixed(2)}) — ${(top.reasons || []).join('; ')}` : '[指挥] 当前无风险实体')
}

defineExpose({ ask: (text: string) => { draft.value = text; void send() }, appendNote })
</script>