<template>
    <div>
        <div class="ov-headrow">
            <div>
                <h2>{{ t('kg.nav.overview') }}</h2>
                <p class="ov-sub">{{ t('kg.ov.subtitle') }}</p>
            </div>
            <div class="ov-headbtns">
                <t-button size="small" variant="outline" @click="$emit('goto', { view: 'connections' })">{{ t('kg.ov.manageConn') }}</t-button>
                <t-button size="small" theme="primary" @click="$emit('goto', { view: 'domains' })">{{ t('kg.ov.enterModeling') }}</t-button>
            </div>
        </div>

        <!-- 投影降级/代次落后横幅(C1 自愈:后端正按 30s/2min/10min 自动重试,恢复前持续可见) -->
        <t-alert v-if="projectionBanner" :theme="projectionBanner.theme" class="ov-proj-banner">
            <span>{{ projectionBanner.text }}</span>
        </t-alert>

        <!-- 统计卡 ×4(§5.1:概念/关系含草稿数 · 连接数带"纯链接"角标 · 可答率 · 近 7 日问数) -->
        <div class="ov-grid">
            <div class="ov-card" @click="$emit('goto', { view: 'domains' })">
                <div class="ov-card__label">
                    {{ t('kg.ov.conceptRel') }}
                    <t-tag v-if="data?.objectsDraft || data?.relationsDraft" size="small" theme="warning" variant="light">
                        {{ t('kg.ov.draftN', { n: (data?.objectsDraft || 0) + (data?.relationsDraft || 0) }) }}
                    </t-tag>
                </div>
                <b>{{ data?.objects ?? 0 }} · {{ data?.relations ?? 0 }}</b>
            </div>
            <div class="ov-card" @click="$emit('goto', { view: 'connections' })">
                <div class="ov-card__label">
                    {{ t('kg.nav.connections') }}
                    <t-tag size="small" variant="light">{{ t('kg.ov.pureLink') }}</t-tag>
                </div>
                <b>{{ data?.connections ?? 0 }}</b>
            </div>
            <div class="ov-card" @click="$emit('goto', { view: 'domains' })">
                <div class="ov-card__label">{{ t('kg.ov.cqRate') }}
                    <t-tag v-if="data?.cqTotal" size="small" theme="primary" variant="light">
                        {{ t('kg.ov.cqDetail', { n: data?.cqTotal, m: Math.round(((data?.cqAnswerRate ?? 0) * (data?.cqTotal)) / 100) }) }}
                    </t-tag>
                </div>
                <b>{{ data?.cqTotal ? (data.cqAnswerRate ?? 0) + '%' : '—' }}</b>
                <small v-if="!data?.cqTotal">{{ t('kg.c1.noCoverage') }}</small>
            </div>
            <div class="ov-card">
                <div class="ov-card__label">{{ t('kg.ov.queries7d') }}</div>
                <b>{{ data?.kgQueries7d ?? 0 }}</b>
            </div>
        </div>

        <!-- 连接健康条(绿=正常 红=失败 黄=待复核 紫=知识库挂载;悬停显名称与快照时间) -->
        <div class="ov-panel">
            <div class="ov-panel__hd">
                <h4>{{ t('kg.ov.connHealth') }}</h4>
                <span class="ov-muted">{{ t('kg.ov.connHealthSub') }}</span>
            </div>
            <div class="ov-strip">
                <t-tooltip v-for="h in data?.health || []" :key="h.id" :content="`${h.name} · ${structureText(h.structureAt)}`">
                    <div class="ov-seg" :class="segClass(h)" @click="$emit('goto', { view: 'connections' })"></div>
                </t-tooltip>
                <span v-if="!(data?.health || []).length" class="ov-muted ov-empty-inline">{{ t('kg.common.empty') }}</span>
            </div>
            <div class="ov-legend">
                <span><i class="ov-dot is-green"></i>{{ t('kg.conn.ok') }}</span>
                <span><i class="ov-dot is-red"></i>{{ t('kg.conn.fail') }}</span>
                <span><i class="ov-dot is-warn"></i>{{ t('kg.ov.stale') }}</span>
                <span><i class="ov-dot is-purple"></i>{{ t('kg.ov.kbMount') }}</span>
            </div>
        </div>

        <!-- 待处理 ×4 类 | 最近动态 双栏 -->
        <div class="ov-cols">
            <div class="ov-panel">
                <div class="ov-panel__hd">
                    <h4>{{ t('kg.ov.todo') }}
                        <t-tag v-if="pendingRows.length" size="small" theme="danger" variant="light">{{ pendingRows.length }} {{ t('kg.ov.items') }}</t-tag>
                    </h4>
                </div>
                <div v-for="(p, i) in pendingRows" :key="i" class="ov-row">
                    <i class="ov-dot" :class="`is-${p.level}`"></i>
                    <div class="ov-row__main">
                        <div class="ov-row__title">{{ p.title }}</div>
                        <div class="ov-row__sub">{{ p.sub }}</div>
                    </div>
                    <t-button variant="text" size="small" @click="$emit('goto', { view: p.goTo, domainId: p.domainId, tab: p.tab })">
                        {{ p.kind === 'conn' ? t('kg.ov.retest') : p.kind === 'proposal' ? t('kg.ov.review') : t('kg.ov.fix') }}
                    </t-button>
                </div>
                <p v-if="!pendingRows.length" class="ov-empty">{{ t('kg.ov.allClear') }}</p>
            </div>
            <div class="ov-panel">
                <div class="ov-panel__hd">
                    <h4>{{ t('kg.ov.recent') }}</h4>
                    <span class="ov-muted">{{ t('kg.ov.recentSub') }}</span>
                </div>
                <div v-for="(r, i) in data?.recent || []" :key="i" class="ov-row">
                    <i class="ov-dot" :class="`is-${r.dot}`"></i>
                    <div class="ov-row__main">
                        <div class="ov-row__title">{{ r.title }}</div>
                        <div class="ov-row__sub">{{ fmtTime(r.at) }} · {{ r.sub }}</div>
                    </div>
                    <t-tag size="small" variant="light">{{ r.tag }}</t-tag>
                </div>
                <p v-if="!(data?.recent || []).length" class="ov-empty">{{ t('kg.common.empty') }}</p>
            </div>
        </div>

        <!-- 业务域交付条(§5.3.0:交付对象/概念数/草稿数,点击直达该域工作台) -->
        <div class="ov-panel">
            <div class="ov-panel__hd">
                <h4>{{ t('kg.ov.domainBars') }}</h4>
                <span class="ov-muted">{{ t('kg.ov.domainBarsSub') }}</span>
            </div>
            <div class="ov-domgrid">
                <div v-for="d in data?.domainBars || []" :key="d.id" class="ov-dom" @click="$emit('goto', { view: 'domains', domainId: d.id })">
                    <div class="ov-dom__head">
                        <b>{{ d.name }}</b>
                        <t-tag size="small" :theme="d.status === 'active' ? 'success' : 'default'" variant="light">
                            {{ d.status === 'active' ? t('kg.common.active') : t('kg.common.prepare') }}
                        </t-tag>
                    </div>
                    <p class="ov-dom__aud">{{ t('kg.domain.audience') }}: {{ d.audience || '—' }}</p>
                    <div class="ov-dom__nums">
                        <span>{{ t('kg.dw.objects') }} <b>{{ d.objects }}</b></span>
                        <span class="ov-dom__draft">{{ t('kg.ov.draftN', { n: d.drafts }) }}</span>
                    </div>
                </div>
                <p v-if="!(data?.domainBars || []).length" class="ov-empty">{{ t('kg.common.empty') }}</p>
            </div>
        </div>

        <!-- 引擎状态卡(心跳/图存储/版本/溯源事件/校验策略/数据放置/升级档;离线红色态) -->
        <div class="ov-panel" :class="{ 'is-offline': !engineOnline }">
            <div class="ov-panel__hd">
                <h4>{{ t('kg.engine.label') }}</h4>
                <t-tag :theme="engineOnline ? 'success' : 'danger'" variant="light" size="small">
                    {{ t('kg.engine.label') }} · {{ engineOnline ? t('kg.engine.online') : t('kg.engine.offline') }}
                </t-tag>
            </div>
            <div class="ov-kvs">
                <div class="ov-kv"><span>{{ t('kg.ov.graphStore') }}</span><b>{{ data?.engine?.storage || t('kg.engine.storage') }}</b></div>
                <div class="ov-kv"><span>{{ t('kg.ov.engineVer') }}</span><b>{{ data?.engine?.version || '—' }}</b></div>
                <div class="ov-kv"><span>{{ t('kg.ov.provEvents') }}</span><b>{{ provEventsText }}</b></div>
                <div class="ov-kv"><span>{{ t('kg.ov.validatePolicy') }}</span><b>{{ t('kg.ov.validatePolicyV') }}</b></div>
                <div class="ov-kv"><span>{{ t('kg.ov.dataPlace') }}</span><b>{{ t('kg.ov.dataPlaceV') }}</b></div>
                <div class="ov-kv"><span>{{ t('kg.ov.upgradePath') }}</span><b>{{ t('kg.ov.upgradePathV') }}</b></div>
            </div>
        </div>
    </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { getOverview, type Overview } from '../api'

defineProps<{ engineInfo: unknown }>()
defineEmits<{ (e: 'goto', v: { view: string; domainId?: string; tab?: string }): void }>()
const { t } = useI18n()
const data = ref<Overview | null>(null)
const engineOnline = computed(() => !!data.value?.engine?.reachable)
const pendingRows = computed(() => data.value?.pending || [])
const provEventsText = computed(() => (data.value?.provEvents ?? 0).toLocaleString())

// 投影横幅:降级(自愈进行中)或引擎确认代次落后(图谱基于旧版本渲染)时可见
const projectionBanner = computed<{ theme: 'error' | 'warning'; text: string } | null>(() => {
    const p = data.value?.projection
    if (!p) return null
    if (p.status === 'degraded') {
        return {
            theme: 'error',
            text: `发布投影降级（${p.errorCode || '原因未知'}）：系统正按 30s/2min/10min 退避自动重试，恢复前图谱与孪生基于最近一次确认的版本渲染`,
        }
    }
    if (p.generation > p.confirmedGeneration && p.confirmedGeneration > 0) {
        return {
            theme: 'warning',
            text: `图谱基于 v${p.confirmedVersion || p.confirmedGeneration} 的图渲染，最新发布为 v${p.version || p.generation}，正在同步`,
        }
    }
    return null
})

onMounted(async () => {
    try {
        data.value = await getOverview()
    } catch {
        data.value = null
    }
})

function segClass(h: { kind: string; status: string; structureAt: string | null }) {
    if (h.kind === 'kb') return 'is-purple'
    if (h.status === 'ok') return 'is-green'
    if (h.status === 'fail') return 'is-red'
    return 'is-warn'
}

function structureText(at: string | null) {
    if (!at) return ''
    return t('kg.conn.readAt', { t: new Date(at).toLocaleString() })
}

function fmtTime(v: string) {
    const d = new Date(v)
    const today = new Date()
    const sameDay = d.toDateString() === today.toDateString()
    return sameDay
        ? t('kg.ov.today') + ' ' + d.toTimeString().slice(0, 5)
        : `${d.getMonth() + 1}-${d.getDate()} ${d.toTimeString().slice(0, 5)}`
}
</script>

<style lang="less" scoped>
.ov-proj-banner {
    margin-bottom: 12px;
}

.ov-headrow {
    display: flex;
    align-items: flex-start;
    justify-content: space-between;

    h2 {
        margin: 0;
        font-size: var(--app-text-2xl, 20px);
        font-weight: 600;
    }
}

.ov-headbtns {
    display: flex;
    gap: 8px;
}

.ov-sub {
    color: var(--td-text-color-secondary);
    font-size: 13px;
    margin: 4px 0 0;
}

.ov-grid {
    display: grid;
    grid-template-columns: repeat(4, 1fr);
    gap: 12px;
    margin: 16px 0;
}

.ov-card {
    background: var(--td-bg-color-container);
    border: 1px solid var(--td-component-stroke);
    border-radius: 8px;
    padding: 14px 16px;
    cursor: pointer;
    display: flex;
    flex-direction: column;
    gap: 6px;

    &:hover {
        border-color: color-mix(in srgb, var(--td-brand-color) 40%, var(--td-component-stroke));
    }

    &__label {
        display: flex;
        align-items: center;
        gap: 6px;
        color: var(--td-text-color-secondary);
        font-size: 12px;
        flex-wrap: wrap;
    }

    b {
        font-size: var(--app-text-3xl, 28px);
    }
}

.ov-panel {
    border: 1px solid var(--td-component-stroke);
    border-radius: 8px;
    padding: 14px;
    margin-bottom: 12px;

    &.is-offline {
        border-color: color-mix(in srgb, var(--td-error-color) 55%, var(--td-component-stroke));
        background: color-mix(in srgb, var(--td-error-color) 4%, var(--td-bg-color-container));
    }

    &__hd {
        display: flex;
        align-items: center;
        gap: 10px;
        margin-bottom: 10px;

        h4 {
            margin: 0;
            font-size: 13px;
            display: flex;
            align-items: center;
            gap: 6px;
        }
    }
}

.ov-muted {
    color: var(--td-text-color-secondary);
    font-size: 12px;
}

.ov-empty-inline {
    font-size: 12px;
}

.ov-strip {
    display: flex;
    gap: 4px;
    min-height: 14px;
    align-items: center;
}

.ov-seg {
    flex: 1;
    height: 12px;
    border-radius: 3px;
    cursor: pointer;
    min-width: 28px;
    max-width: 180px;

    &.is-green { background: var(--td-success-color); }
    &.is-red { background: var(--td-error-color); }
    &.is-warn { background: var(--td-warning-color); }
    &.is-purple { background: var(--app-accent-purple, #8c6fd1); }
}

.ov-legend {
    display: flex;
    gap: 16px;
    margin-top: 10px;
    font-size: 12px;
    color: var(--td-text-color-secondary);

    span { display: inline-flex; align-items: center; gap: 5px; }
}

.ov-dot {
    width: 8px;
    height: 8px;
    border-radius: 50%;
    flex-shrink: 0;

    &.is-green { background: var(--td-success-color); }
    &.is-red { background: var(--td-error-color); }
    &.is-warn { background: var(--td-warning-color); }
    &.is-purple { background: var(--app-accent-purple, #8c6fd1); }
}

.ov-cols {
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: 12px;

    .ov-panel { margin-bottom: 0; }
}

.ov-row {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 8px 0;
    border-bottom: 1px solid var(--td-component-stroke);

    &:last-of-type { border-bottom: none; }

    &__main { flex: 1; min-width: 0; }

    &__title { font-size: 13px; font-weight: 600; }

    &__sub {
        color: var(--td-text-color-secondary);
        font-size: 12px;
        margin-top: 2px;
        overflow: hidden;
        text-overflow: ellipsis;
        white-space: nowrap;
    }
}

.ov-empty {
    color: var(--td-text-color-secondary);
    font-size: 13px;
}

.ov-domgrid {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(240px, 1fr));
    gap: 10px;
}

.ov-dom {
    border: 1px solid var(--td-component-stroke);
    border-radius: 8px;
    padding: 10px 12px;
    cursor: pointer;

    &:hover { border-color: color-mix(in srgb, var(--td-brand-color) 40%, var(--td-component-stroke)); }

    &__head {
        display: flex;
        align-items: center;
        gap: 8px;
        font-size: 13px;
    }

    &__aud {
        color: var(--td-text-color-secondary);
        font-size: 12px;
        margin: 4px 0 6px;
    }

    &__nums {
        display: flex;
        gap: 12px;
        font-size: 12px;
        color: var(--td-text-color-secondary);

        b { color: var(--td-text-color-primary); }
    }

    &__draft { color: var(--td-warning-color); }
}

.ov-kvs {
    display: flex;
    gap: 32px;
    flex-wrap: wrap;
}

.ov-kv {
    display: flex;
    flex-direction: column;
    gap: 2px;

    span {
        color: var(--td-text-color-secondary);
        font-size: 12px;
    }

    b { font-size: 13px; }
}
</style>
