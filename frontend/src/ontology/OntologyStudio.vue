<template>
    <div class="kg-studio">
        <!-- 模块导航(内容区最左,官方侧栏零污染;可收起为图标 rail) -->
        <aside class="kg-nav" :class="{ 'kg-nav--rail': navCollapsed }">
            <div class="kg-nav__head" @click="navCollapsed = !navCollapsed" :title="navCollapsed ? t('kg.nav.domains') : ''">
                <span class="kg-nav__title" v-if="!navCollapsed">{{ t('menu.knowledgeGraph') }}</span>
                <svg class="kg-nav__chevron" viewBox="0 0 16 16" width="14" height="14" fill="none"
                    :style="{ transform: navCollapsed ? 'rotate(180deg)' : '' }">
                    <path d="M4 6l4 4 4-4" stroke="currentColor" stroke-width="1.4" stroke-linecap="round" />
                </svg>
            </div>
            <button v-for="item in navItems" :key="item.key" class="kg-nav__item" :data-badge="item.key === 'governance' ? pendingApprovals : undefined"
                :class="{ 'is-active': view === item.key }" @click="activeView = item.key">
                <span class="kg-nav__icon" v-html="item.icon"></span>
                <span class="kg-nav__label" v-if="!navCollapsed">{{ t(item.label) }}
                    <t-badge v-if="item.key === 'governance' && pendingApprovals > 0" :count="pendingApprovals" size="small" style="margin-left: 4px" />
                </span>
                <t-tooltip v-if="navCollapsed" :content="t(item.label)" placement="right">
                    <span class="kg-nav__rail-dot"></span>
                </t-tooltip>
            </button>
            <!-- 全局语义搜索(§5.5 语义召回):跨域找要素,点击直达 -->
            <div v-if="!navCollapsed" class="kg-sem">
                <t-input v-model="semQuery" size="small" clearable :placeholder="t('kg.inst.semSearch')" @change="onSemInput">
                    <template #prefixIcon><t-icon name="search" /></template>
                </t-input>
                <div v-if="semHits.length" class="kg-sem__list">
                    <button v-for="h in semHits" :key="h.type + h.id" class="kg-sem__item" @click="goSemHit(h)">
                        <t-tag size="small" variant="light" theme="primary">{{ semKind(h.type) }}</t-tag>
                        <span class="kg-sem__name">{{ h.name }}</span>
                        <span class="kg-sem__score">{{ h.score.toFixed(2) }}</span>
                    </button>
                </div>
                <p v-else-if="semTried" class="kg-sem__empty">{{ t('kg.inst.semEmpty') }}</p>
            </div>
            <div class="kg-nav__foot">
                <span class="kg-dot" :class="engineOnline ? 'is-ok' : 'is-bad'"></span>
                <span class="kg-nav__label" v-if="!navCollapsed">
                    {{ t('kg.engine.label') }} · {{ engineOnline ? t('kg.engine.online') : t('kg.engine.offline') }}
                </span>
            </div>
        </aside>

        <!-- 页面内容区 -->
        <section class="kg-content">
            <OverviewPage v-if="view === 'overview'" :engine-info="engineInfo" @goto="onOverviewGoto" />
            <DomainsPage v-else-if="view === 'domains'" :key="jumpKey" :initial-domain-id="jumpDomain"
                :initial-tab="jumpTab" />
            <ConnectionsPage v-else-if="view === 'connections'" @mapped="switchView('domains')" />
            <GovernancePage v-else-if="view === 'governance'" @jump="onGovernanceJump" />
            <SandboxPage v-else-if="view === 'sandbox'" />
            <TwinPage v-else-if="view === 'twin'" />
        </section>

        <button type="button" class="kg-assistant-launcher" @click="openOntologyAssistant()">
            <span class="kg-assistant-launcher__spark">✦</span>
            <span>{{ t('kg.assistant.open') }}</span>
        </button>
        <OntologyAssistantDrawer />
    </div>
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { getModuleInfo, listActionRuns, type ModuleInfo } from './api'
import OverviewPage from './pages/OverviewPage.vue'
import DomainsPage from './pages/DomainsPage.vue'
import ConnectionsPage from './pages/ConnectionsPage.vue'
import GovernancePage from './pages/GovernancePage.vue'
import SandboxPage from './sandbox/SandboxPage.vue'
import TwinPage from './pages/TwinPage.vue'
import OntologyAssistantDrawer from './assistant/OntologyAssistantDrawer.vue'
import { openOntologyAssistant } from './assistant/state'
import * as api from './api'

const { t } = useI18n()

// 待审批角标通知(批次B 审批闭环):60s 轮询待审批数,治理页签与导航同步可见
const pendingApprovals = ref(0)
let approvalsTimer: number | undefined
async function pollPendingApprovals() {
    try {
        const runs = await api.listActionRuns('pending')
        pendingApprovals.value = (runs || []).length
    } catch { /* 未登录/模块关闭时静默 */ }
}
onMounted(() => {
    void pollPendingApprovals()
    approvalsTimer = window.setInterval(pollPendingApprovals, 60_000)
    // 决策分叉:治理审计页创建沙盘分叉世界后,切入沙盘视图(世界接管由 SandboxPage 监听完成)
    window.addEventListener('weknora:sandbox-open', onSandboxOpen)
})
onUnmounted(() => {
    if (approvalsTimer) window.clearInterval(approvalsTimer)
    window.removeEventListener('weknora:sandbox-open', onSandboxOpen)
})
function onSandboxOpen(ev: Event) {
    const worldId = String((ev as CustomEvent).detail?.worldId || '')
    if (worldId && SANDBOX_TWIN_UI_ENABLED) activeView.value = 'sandbox'
}
type StudioView = 'overview' | 'domains' | 'connections' | 'governance' | 'sandbox' | 'twin'

// 沙盘推演与 AI 数字孪生入口开关。2026-11-06 恢复验收:两者重新暴露,
// 包括 nav 页签与 twinShare 分享链接直达。若需再次冻结发布,改为 false 即可,
// 后端路由、页面代码与测试始终保留。
const SANDBOX_TWIN_UI_ENABLED = true

const activeView = ref<StudioView>('domains')
// 分享链接直接进入 AI 数字孪生页签(令牌由 TwinPage 读取并校验)。
// 冻结期间不进入,避免绕过隐藏的入口。
if (SANDBOX_TWIN_UI_ENABLED && new URLSearchParams(window.location.search).has('twinShare')) {
    activeView.value = 'twin'
}
// 冻结期间即使 activeView 被外部改写(书签、旧代码、调试),也回落到域工作台;
// 开启时原样透传。
const view = computed<StudioView>(() => {
    if (!SANDBOX_TWIN_UI_ENABLED && (activeView.value === 'sandbox' || activeView.value === 'twin')) {
        return 'domains'
    }
    return activeView.value
})
const navCollapsed = ref(localStorage.getItem('kg_nav_collapsed') === '1')
const engineInfo = ref<ModuleInfo | null>(null)
const engineOnline = ref(false)

const ICONS: Record<string, string> = {
    overview: '<svg viewBox="0 0 18 18" width="18" height="18" fill="none"><rect x="2" y="2" width="6" height="6" rx="1.5" stroke="currentColor" stroke-width="1.3"/><rect x="10" y="10" width="6" height="6" rx="1.5" stroke="currentColor" stroke-width="1.3"/><path d="M8 5h4.5a1 1 0 0 1 1 1v4M10 13H5.5a1 1 0 0 1-1-1V8" stroke="currentColor" stroke-width="1.3" stroke-linecap="round"/></svg>',
    domains: '<svg viewBox="0 0 18 18" width="18" height="18" fill="none"><circle cx="9" cy="4" r="2" stroke="currentColor" stroke-width="1.3"/><circle cx="4" cy="13" r="2" stroke="currentColor" stroke-width="1.3"/><circle cx="14" cy="13" r="2" stroke="currentColor" stroke-width="1.3"/><path d="M8 5.8 5 11.2M10 5.8l3 5.4M6 13h6" stroke="currentColor" stroke-width="1.3"/></svg>',
    connections: '<svg viewBox="0 0 18 18" width="18" height="18" fill="none"><path d="M7.5 10.5 10.5 7.5" stroke="currentColor" stroke-width="1.3" stroke-linecap="round"/><rect x="2" y="8" width="5.5" height="4" rx="1.5" transform="rotate(-45 2 8)" stroke="currentColor" stroke-width="1.3"/><rect x="10.5" y="6" width="5.5" height="4" rx="1.5" transform="rotate(-45 10.5 6)" stroke="currentColor" stroke-width="1.3"/></svg>',
    governance: '<svg viewBox="0 0 18 18" width="18" height="18" fill="none"><path d="M9 2 3.5 4v4.2c0 3.4 2.3 6.4 5.5 7.3 3.2-.9 5.5-3.9 5.5-7.3V4L9 2Z" stroke="currentColor" stroke-width="1.3"/><path d="m6.5 9 1.8 1.8 3.2-3.6" stroke="currentColor" stroke-width="1.3" stroke-linecap="round"/></svg>',
    sandbox: '<svg viewBox="0 0 18 18" width="18" height="18" fill="none"><circle cx="9" cy="9" r="7" stroke="currentColor" stroke-width="1.3"/><path d="M9 2v14M2 9h14" stroke="currentColor" stroke-width="1.3" stroke-linecap="round"/><circle cx="11.5" cy="6.5" r="2" fill="currentColor" opacity=".85"/></svg>',
    twin: '<svg viewBox="0 0 18 18" width="18" height="18" fill="none"><rect x="2" y="2" width="8" height="8" rx="1.5" stroke="currentColor" stroke-width="1.3"/><rect x="8" y="8" width="8" height="8" rx="1.5" stroke="currentColor" stroke-width="1.3" fill="currentColor" opacity=".28"/><path d="M6 6l6 6" stroke="currentColor" stroke-width="1.3" stroke-linecap="round"/></svg>',
}

const navItems = computed(() => {
    const items = [
        { key: 'overview', label: 'kg.nav.overview', icon: ICONS.overview },
        { key: 'domains', label: 'kg.nav.domains', icon: ICONS.domains },
        { key: 'connections', label: 'kg.nav.connections', icon: ICONS.connections },
        { key: 'governance', label: 'kg.nav.governance', icon: ICONS.governance },
        { key: 'sandbox', label: 'kg.nav.sandbox', icon: ICONS.sandbox },
        { key: 'twin', label: 'kg.nav.twin', icon: ICONS.twin },
    ] as const
    if (SANDBOX_TWIN_UI_ENABLED) return items
    return items.filter((item) => item.key !== 'sandbox' && item.key !== 'twin')
})

function switchView(key: string) {
    activeView.value = key as typeof activeView.value
}

// 总览跳转:支持带域/页签定位(统计卡/待处理「去处理」直达)
function onOverviewGoto(payload: { view: string; domainId?: string; tab?: string } | string) {
    if (typeof payload === 'string') {
        switchView(payload)
        return
    }
    if (payload.view === 'domains' && payload.domainId) {
        const map: Record<string, string> = { mask: 'objects', vocabularies: 'vocab' }
        jumpDomain.value = payload.domainId
        jumpTab.value = map[payload.tab || ''] || payload.tab || ''
        jumpKey.value = `${payload.domainId}-${jumpTab.value}-${Date.now()}`
    }
    switchView(payload.view)
}

// ---- 全局语义搜索(§5.5) ----
const semQuery = ref('')
const semHits = ref<api.SemanticHit[]>([])
const semTried = ref(false)
let semTimer: ReturnType<typeof setTimeout> | null = null
function onSemInput() {
    if (semTimer) clearTimeout(semTimer)
    semTimer = setTimeout(async () => {
        const q = semQuery.value.trim()
        if (!q) { semHits.value = []; semTried.value = false; return }
        try {
            semHits.value = (await api.semanticSearch(q, 8)).hits || []
        } catch { semHits.value = [] }
        semTried.value = true
    }, 400)
}
function semKind(ty: string) {
    const map: Record<string, string> = { object: t('kg.dw.objects'), attribute: t('kg.gx.attrs'), relation: t('kg.dw.relations'), metric: t('kg.object.metrics'), vocab_term: t('kg.dw.vocab'), cq: t('kg.dw.cqs') }
    return map[ty] || ty
}
function goSemHit(h: api.SemanticHit) {
    semHits.value = []
    semQuery.value = ''
    switchView('domains')
    jumpDomain.value = h.domainId
    jumpTab.value = h.type === 'object' ? 'objects' : h.type === 'relation' ? 'relations' : h.type === 'vocab_term' ? 'vocab' : h.type === 'cq' ? 'cqs' : 'objects'
    jumpKey.value = `${h.domainId}-${jumpTab.value}-${Date.now()}`
}

// 治理页缺口「直达」:切换到域工作台的目标页签(mask→对象页签,词表页签名是 vocab)
const jumpDomain = ref('')
const jumpTab = ref('')
const jumpKey = ref('')
function onGovernanceJump(payload: { domainId: string; tab: string }) {
    const map: Record<string, string> = { mask: 'objects', vocabularies: 'vocab' }
    jumpDomain.value = payload.domainId
    jumpTab.value = map[payload.tab] || payload.tab
    jumpKey.value = `${payload.domainId}-${jumpTab.value}-${Date.now()}`
    switchView('domains')
}

onMounted(async () => {
    try {
        engineInfo.value = await getModuleInfo()
        engineOnline.value = !!engineInfo.value?.engine?.reachable
    } catch {
        engineOnline.value = false
    }
})
</script>

<style lang="less">
/* 模块级共享面板样式(dw-panel/dw-kvrow/dw-rowitem/...):非 scoped,供子组件共用 */
@import './styles/panels.less';
.kg-nav__item {
    position: relative;
}

.kg-nav__item[data-badge]::after {
    content: '';
    position: absolute;
    top: 10px;
    right: 10px;
    width: 7px;
    height: 7px;
    border-radius: 50%;
    background: var(--td-error-color, #d54941);
}
</style>

<style lang="less" scoped>
.kg-studio {
    display: flex;
    height: 100%;
    min-width: 0;
}

.kg-nav {
    width: 200px;
    flex-shrink: 0;
    display: flex;
    flex-direction: column;
    padding: 10px 8px;
    border-right: 1px solid var(--td-component-stroke);
    background: var(--td-bg-color-container);
    transition: width 220ms ease;

    &--rail {
        width: 56px;

        .kg-nav__item {
            justify-content: center;
        }
    }

    &__head {
        display: flex;
        align-items: center;
        justify-content: space-between;
        padding: 6px 8px 12px;
        cursor: pointer;
        color: var(--td-text-color-primary);
        font-size: var(--app-text-base, 15px);
        font-weight: 600;
        user-select: none;
    }

    &__chevron {
        transition: transform 220ms ease;
        color: var(--td-text-color-secondary);
    }

    &__item {
        display: flex;
        align-items: center;
        gap: 8px;
        height: 38px;
        padding: 8px 10px 8px 14px;
        border-radius: 4px;
        border: none;
        background: transparent;
        color: var(--td-text-color-primary);
        font-size: 14px;
        font-weight: 600;
        cursor: pointer;
        text-align: left;

        &:hover {
            background: var(--td-bg-color-container-hover);
        }

        &.is-active {
            background: var(--td-brand-color-light, color-mix(in srgb, var(--td-brand-color) 12%, transparent));
            color: var(--td-brand-color);
        }
    }

    &__icon {
        display: inline-flex;
        flex-shrink: 0;
    }

    &__label {
        white-space: nowrap;
        overflow: hidden;
        text-overflow: ellipsis;
    }

    &__foot {
        margin-top: auto;
        display: flex;
        align-items: center;
        gap: 6px;
        padding: 8px 10px;
        color: var(--td-text-color-secondary);
        font-size: var(--app-text-xs, 11px);
    }
}

.kg-dot {
    width: 8px;
    height: 8px;
    border-radius: 50%;
    flex-shrink: 0;

    &.is-ok {
        background: var(--td-success-color);
    }

    &.is-bad {
        background: var(--td-warning-color);
    }
}

.kg-content {
    flex: 1;
    min-width: 0;
    overflow: auto;
    padding: 20px 24px;
}
.kg-nav__item {
    position: relative;
}

.kg-nav__item[data-badge]::after {
    content: '';
    position: absolute;
    top: 10px;
    right: 10px;
    width: 7px;
    height: 7px;
    border-radius: 50%;
    background: var(--td-error-color, #d54941);
}

.kg-sem {
    padding: 8px 10px 4px;
    border-top: 1px solid var(--td-component-stroke);
}

.kg-sem__list {
    margin-top: 6px;
    max-height: 220px;
    overflow: auto;
    display: flex;
    flex-direction: column;
    gap: 2px;
}

.kg-sem__item {
    display: flex;
    align-items: center;
    gap: 6px;
    border: none;
    background: transparent;
    padding: 4px 6px;
    border-radius: 6px;
    cursor: pointer;
    text-align: left;
    font-size: 12px;

    &:hover {
        background: var(--td-bg-color-secondarycontainer);
    }
}

.kg-sem__name {
    flex: 1;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    color: var(--td-text-color-primary);
}

.kg-sem__score {
    font-size: 10px;
    color: var(--td-text-color-disabled);
}

.kg-sem__empty {
    font-size: 11px;
    color: var(--td-text-color-disabled);
    margin: 6px 0 2px;
}

.kg-assistant-launcher {
    position: fixed;
    top: 50%;
    right: 0;
    z-index: 1200;
    display: inline-flex;
    align-items: center;
    gap: 6px;
    padding: 8px 10px;
    border: 1px solid var(--td-component-stroke);
    border-right: 0;
    border-radius: var(--app-radius-lg, 8px) 0 0 var(--app-radius-lg, 8px);
    background: var(--td-bg-color-container);
    color: var(--td-brand-color);
    box-shadow: var(--td-shadow-1);
    transform: translateY(-50%);
    cursor: pointer;
    font-size: 12px;
    transition: box-shadow .2s ease, background .2s ease;
}

.kg-assistant-launcher:hover {
    background: var(--td-brand-color-light);
    box-shadow: var(--td-shadow-2);
}

.kg-assistant-launcher__spark {
    font-size: 15px;
    line-height: 1;
}
</style>
