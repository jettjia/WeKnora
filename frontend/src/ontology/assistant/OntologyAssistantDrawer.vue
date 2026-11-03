<template>
    <Teleport to="body">
        <div v-if="ontologyAssistant.visible" class="oma-mask" @click="closeOntologyAssistant" />
        <aside v-show="ontologyAssistant.visible" class="oma-drawer" role="complementary" :aria-label="t('kg.assistant.title')">
            <header class="oma-head">
                <div class="oma-head__title">
                    <span class="oma-spark">✦</span>
                    <b>{{ t('kg.assistant.title') }}</b>
                </div>
                <div class="oma-head__actions">
                    <t-tooltip :content="t('kg.assistant.newChat')">
                        <button type="button" class="oma-iconbtn" :disabled="creating" @click="newChat">
                            <t-icon name="chat-add" size="16px" />
                        </button>
                    </t-tooltip>
                    <t-tooltip :content="t('common.close')">
                        <button type="button" class="oma-iconbtn" @click="closeOntologyAssistant">
                            <t-icon name="close" size="16px" />
                        </button>
                    </t-tooltip>
                </div>
            </header>

            <div class="oma-context">
                <span class="oma-context__chip" :class="{ 'is-global': !ontologyAssistant.domainId }">
                    {{ contextLabel }}
                </span>
                <span v-if="!ontologyAssistant.domainId" class="oma-context__hint">{{ t('kg.assistant.pickDomain') }}</span>
            </div>

            <div class="oma-quick">
                <button type="button" class="oma-quick__item" :disabled="creating || !ready" @click="quick('validate')">
                    {{ t('kg.assistant.quickValidate') }}
                </button>
                <button type="button" class="oma-quick__item" :disabled="creating || !ready" @click="quick('draft')">
                    {{ t('kg.assistant.quickDraft') }}
                </button>
                <button type="button" class="oma-quick__item" :disabled="creating || !ready" @click="quick('explain')">
                    {{ t('kg.assistant.quickExplain') }}
                </button>
            </div>

            <div class="oma-body">
                <ChatView v-if="sessionId" ref="chatRef" :key="sessionId" :session_id="sessionId"
                    :agent-id="AGENT_ID" embedded-mode :host-scope="hostScope" :host-kg-domains="hostDomains" />
                <div v-else class="oma-loading">
                    <t-loading size="small" />
                    <span>{{ error || t('kg.assistant.creating') }}</span>
                </div>
            </div>
        </aside>
    </Teleport>
</template>

<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import ChatView from '@/views/chat/index.vue'
import { createSessions } from '@/api/chat'
import { closeOntologyAssistant, ontologyAssistant } from './state'

const AGENT_ID = 'builtin-business-modeling-assistant'
const { t } = useI18n()

const sessionId = ref('')
const creating = ref(false)
const error = ref('')
let creatingPromise: Promise<void> | null = null
const ready = computed(() => !!sessionId.value)
const chatRef = ref<{ sendMessage: (text: string) => void } | null>(null)

const contextLabel = computed(() => {
    if (!ontologyAssistant.domainId) return t('kg.assistant.allDomains')
    return ontologyAssistant.domainName
        ? t('kg.assistant.currentDomain', { name: ontologyAssistant.domainName })
        : t('kg.assistant.currentDomain', { name: ontologyAssistant.domainId })
})

const hostDomains = computed(() => (ontologyAssistant.domainId ? [ontologyAssistant.domainId] : []))

function hostScope() {
    const section = ontologyAssistant.domainId ? 'domain' : 'domain_list'
    const view = [
        ontologyAssistant.domainId ? `domain-${ontologyAssistant.domainId}` : '',
        ontologyAssistant.tab,
        ontologyAssistant.objectName,
    ].filter(Boolean).join(' / ')
    return {
        knowledgeBaseIds: [] as string[],
        pageContext: {
            page: 'ontology',
            section,
            title: ontologyAssistant.domainName || t('kg.assistant.title'),
            view,
        },
    }
}

async function ensureSession() {
    if (sessionId.value) return
    if (creatingPromise) return creatingPromise
    creating.value = true
    error.value = ''
    creatingPromise = (async () => {
        try {
            const res: any = await createSessions({ kind: 'assistant', title: t('kg.assistant.title') })
            const id = res?.data?.id || res?.id || ''
            if (!id) throw new Error('missing session id')
            sessionId.value = id
        } catch (e: any) {
            error.value = String(e?.message || e)
        } finally {
            creating.value = false
            creatingPromise = null
        }
    })()
    return creatingPromise
}

async function newChat() {
    sessionId.value = ''
    await ensureSession()
}

function domainHint() {
    if (!ontologyAssistant.domainId) {
        return `当前没有打开具体业务域。请先调用 ontology_modeling(action="snapshot") 列出我有权查看的业务域，等我选择；不要写入任何东西。`
    }
    const name = ontologyAssistant.domainName || ontologyAssistant.domainId
    return `当前业务域：${name}（ID: ${ontologyAssistant.domainId}）。`
}

async function quick(kind: 'validate' | 'draft' | 'explain') {
    if (!ready.value) return
    const prompts: Record<'validate' | 'draft' | 'explain', string> = {
        validate: `${domainHint()}请只读检查这个业务域的发布阻塞（BLOCKER），按严重度列出原因和最小修复建议；不要修改任何东西。`,
        draft: `${domainHint()}先列出这个域可用的数据连接和表结构；等我选择表后，再生成对象/属性草稿。现在不要写入。`,
        explain: `${domainHint()}请检查当前域的建模缺口（对象无属性、孤立对象、缺少关系/能力问题、发布阻塞），给出优先处理清单；不要修改。`,
    }
    await nextTick()
    chatRef.value?.sendMessage(prompts[kind])
}

watch(() => ontologyAssistant.visible, (visible) => {
    if (visible) void ensureSession()
}, { immediate: true })

async function sendPending() {
    if (!ontologyAssistant.visible || !ontologyAssistant.pendingPrompt) return
    const text = ontologyAssistant.pendingPrompt
    ontologyAssistant.pendingPrompt = ''
    await ensureSession()
    if (!sessionId.value) return
    await nextTick()
    chatRef.value?.sendMessage(text)
}
watch([() => ontologyAssistant.visible, () => ontologyAssistant.pendingPrompt], () => {
    if (ontologyAssistant.visible && ontologyAssistant.pendingPrompt) void sendPending()
})
</script>

<style scoped>
.oma-mask {
    position: fixed;
    inset: 0;
    z-index: 1490;
    background: rgb(0 0 0 / 0.18);
}
.oma-drawer {
    position: fixed;
    top: 0;
    right: 0;
    bottom: 0;
    z-index: 1500;
    width: min(460px, 96vw);
    display: flex;
    flex-direction: column;
    background: var(--td-bg-color-container);
    border-left: 1px solid var(--td-component-stroke);
    box-shadow: var(--td-shadow-3);
}
.oma-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    height: 48px;
    padding: 0 12px 0 16px;
    border-bottom: 1px solid var(--td-component-stroke);
}
.oma-head__title {
    display: flex;
    align-items: center;
    gap: 8px;
    font-size: var(--app-text-md, 14px);
}
.oma-spark { color: var(--td-brand-color); }
.oma-head__actions { display: flex; gap: 4px; }
.oma-iconbtn {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    width: 28px;
    height: 28px;
    border: 0;
    border-radius: 6px;
    background: transparent;
    color: var(--td-text-color-secondary);
    cursor: pointer;
}
.oma-iconbtn:hover { background: var(--td-bg-color-container-hover); color: var(--td-text-color-primary); }
.oma-iconbtn:disabled { opacity: .45; cursor: default; }
.oma-context {
    display: flex;
    align-items: center;
    gap: 8px;
    min-height: 34px;
    padding: 6px 16px;
    border-bottom: 1px solid var(--td-component-stroke);
}
.oma-context__chip {
    max-width: 100%;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    padding: 3px 8px;
    border-radius: 999px;
    font-size: 12px;
    color: var(--td-brand-color);
    background: var(--td-brand-color-light);
}
.oma-context__chip.is-global { color: var(--td-text-color-secondary); background: var(--td-bg-color-container-hover); }
.oma-context__hint { font-size: 12px; color: var(--td-text-color-placeholder); }
.oma-quick {
    display: flex;
    gap: 6px;
    padding: 10px 16px;
    border-bottom: 1px solid var(--td-component-stroke);
    overflow-x: auto;
}
.oma-quick__item {
    flex: 0 0 auto;
    padding: 5px 10px;
    border: 1px solid var(--td-component-stroke);
    border-radius: 999px;
    background: var(--td-bg-color-container);
    color: var(--td-text-color-secondary);
    font-size: 12px;
    cursor: pointer;
}
.oma-quick__item:hover { color: var(--td-brand-color); border-color: var(--td-brand-color); }
.oma-quick__item:disabled { opacity: .5; cursor: default; }
.oma-body { flex: 1; min-height: 0; display: flex; overflow: hidden; }
.oma-body :deep(.chat) { width: 100%; height: 100%; }
.oma-loading {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 24px 16px;
    color: var(--td-text-color-secondary);
    font-size: 13px;
}
</style>