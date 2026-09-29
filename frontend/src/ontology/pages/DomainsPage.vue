<template>
    <div class="dp">
        <!-- 域列表视图 -->
        <template v-if="!activeDomainId">
            <div class="dp-headrow">
                <div>
                    <h2>{{ t('kg.nav.domains') }}</h2>
                    <p class="dp-sub">{{ t('kg.domain.subtitle') }}</p>
                </div>
            </div>
            <div class="dp-grid">
                <div v-for="d in visibleDomains" :key="d.id" class="dp-card"
                    :class="{ 'is-locked': d.myRole === '' }" @click="onCardClick(d)">
                    <div class="dp-card__head">
                        <b>{{ d.name }}</b>
                        <t-tag size="small" :theme="d.status === 'active' ? 'success' : 'default'" variant="light">
                            {{ d.status === 'active' ? t('kg.common.active') : t('kg.common.prepare') }}
                        </t-tag>
                        <span v-if="d.myRole === ''" class="dp-lock">🔒</span>
                    </div>
                    <p class="dp-card__desc">{{ d.description }}</p>
                    <div class="dp-card__counts">
                        <span v-for="s in countChips(d)" :key="s.k">{{ s.k }} {{ s.v }}</span>
                    </div>
                    <div class="dp-card__foot">
                        <span>{{ t('kg.domain.audience') }}: {{ d.audience || '—' }}</span>
                        <t-tag size="small" variant="light" :theme="roleTheme(d.myRole)">{{ roleLabel(d.myRole) }}</t-tag>
                        <span>{{ t('kg.domain.grantsN', { n: d.stats?.grants ?? 0 }) }}</span>
                        <t-dropdown v-if="d.myRole !== ''" :options="cardMenu" trigger="click" @click="(item: any) => onCardMenu(item.value, d)">
                            <t-button variant="text" size="small" @click.stop>⋯</t-button>
                        </t-dropdown>
                    </div>
                </div>
                <p v-if="!domains.length" class="dp-empty">{{ t('kg.common.empty') }}</p>
            </div>
        </template>

        <!-- 域工作台视图 -->
        <template v-else>
            <DomainWorkbench :domain-id="activeDomainId" :my-role="activeRole" :engine-mode="engineMode"
                @back="activeDomainId = ''" @explore="openExplore" @reload="loadDomains" />
        </template>

        <!-- 新建域 -->
        <t-dialog v-model:visible="createVisible" :header="t('kg.domain.create')" width="520px" @confirm="createDomain">
            <t-form label-width="88px">
                <t-form-item :label="t('kg.common.name')"><t-input v-model="form.name" /></t-form-item>
                <t-form-item :label="t('kg.common.desc')"><t-textarea v-model="form.description" :autosize="{ minRows: 2 }" /></t-form-item>
                <t-form-item :label="t('kg.common.status')">
                    <t-select v-model="form.status">
                        <t-option value="active" :label="t('kg.common.active')" />
                        <t-option value="draft" :label="t('kg.common.prepare')" />
                    </t-select>
                </t-form-item>
                <t-form-item :label="t('kg.domain.audience')"><t-input v-model="form.audience" /></t-form-item>
                <t-form-item :label="t('kg.domain.owner')"><t-input v-model="form.ownerName" /></t-form-item>
            </t-form>
        </t-dialog>

        <!-- 删除确认(级联清单先行,§5.3.0) -->
        <t-dialog v-model:visible="delVisible" :header="t('kg.domain.del')" width="480px"
            :confirm-btn="{ content: t('kg.common.delete'), theme: 'danger' }" @confirm="doDelete">
            <p>{{ t('kg.domain.deleteCascade') }}</p>
            <ul class="dp-cascade">
                <li v-for="s in cascade" :key="s.k"><b>{{ s.v }}</b> {{ s.k }}</li>
            </ul>
        </t-dialog>

        <!-- 图谱探索抽屉(批次 6) -->
        <GraphExploreDrawer v-model:visible="exploreVisible" :domain-id="exploreDomainId" />
    </div>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { MessagePlugin } from 'tdesign-vue-next'
import DomainWorkbench from '../components/DomainWorkbench.vue'
import GraphExploreDrawer from '../components/GraphExploreDrawer.vue'
import * as api from '../api'
import type { DomainView } from '../api'

const { t } = useI18n()
const domains = ref<DomainView[]>([])
const activeDomainId = ref('')
const activeRole = ref('admin')
const engineMode = ref('engine')
const createVisible = ref(false)
const delVisible = ref(false)
const exploreVisible = ref(false)
const exploreDomainId = ref('')
const delTarget = ref<DomainView | null>(null)
const form = reactive({ name: '', description: '', status: 'draft', audience: '', ownerName: '' })

const visibleDomains = computed(() => domains.value)
const cascade = computed(() => {
    const s = delTarget.value?.stats
    return s
        ? [
            { k: t('kg.dw.objects'), v: s.objects },
            { k: t('kg.dw.relations'), v: s.relations },
            { k: t('kg.dw.actions'), v: s.actions },
            { k: t('kg.dw.vocab'), v: s.vocabularies },
            { k: t('kg.dw.shapes'), v: s.shapes },
            { k: t('kg.dw.cqs'), v: s.competencyQuestions },
            { k: t('kg.dw.grants'), v: s.grants },
        ]
        : []
})

const cardMenu = [
    { value: 'open', label: () => t('kg.domain.enterWork') },
    { value: 'edit', label: () => t('kg.domain.editInfo') },
    { value: 'duplicate', label: () => t('kg.domain.duplicate') },
    { value: 'delete', label: () => t('kg.domain.del') },
]

function countChips(d: DomainView) {
    const s = d.stats
    return [
        { k: t('kg.dw.objects'), v: s?.objects ?? 0 },
        { k: t('kg.dw.relations'), v: s?.relations ?? 0 },
        { k: t('kg.dw.actions'), v: s?.actions ?? 0 },
        { k: t('kg.dw.vocab'), v: s?.vocabularies ?? 0 },
        { k: t('kg.dw.shapes'), v: s?.shapes ?? 0 },
        { k: t('kg.dw.cqs'), v: s?.competencyQuestions ?? 0 },
    ]
}

function roleLabel(r: string) {
    if (r === 'admin') return '管理员'
    if (r === 'owner') return t('kg.dw.owner')
    if (r === 'editor') return t('kg.dw.editor')
    if (r === 'viewer') return t('kg.dw.viewerRole')
    return '—'
}
function roleTheme(r: string) {
    return r ? 'primary' : 'default'
}

async function loadDomains() {
    domains.value = (await api.listDomains()) || []
}

onMounted(loadDomains)

function onCardClick(d: DomainView) {
    if (d.myRole === '') {
        MessagePlugin.warning(t('kg.domain.noPermission'))
        return
    }
    activeDomainId.value = d.id
    activeRole.value = d.myRole || 'viewer'
}

function onCardMenu(value: string, d: DomainView) {
    if (value === 'open') onCardClick(d)
    else if (value === 'duplicate') duplicate(d)
    else if (value === 'delete') {
        delTarget.value = d
        delVisible.value = true
    }
}

async function createDomain() {
    await api.createDomain({ ...form })
    createVisible.value = false
    Object.assign(form, { name: '', description: '', status: 'draft', audience: '', ownerName: '' })
    await loadDomains()
    MessagePlugin.success(t('kg.common.save'))
}

async function duplicate(d: DomainView) {
    await api.duplicateDomain(d.id)
    await loadDomains()
    MessagePlugin.success(t('kg.common.save'))
}

async function doDelete() {
    if (!delTarget.value) return
    await api.deleteDomain(delTarget.value.id)
    delVisible.value = false
    await loadDomains()
}

function openExplore(domainId: string) {
    exploreDomainId.value = domainId
    exploreVisible.value = true
}
</script>

<style lang="less" scoped>
.dp-headrow {
    display: flex;
    align-items: flex-end;
    justify-content: space-between;
    margin-bottom: 14px;

    h2 {
        margin: 0;
        font-size: var(--app-text-2xl, 20px);
        font-weight: 600;
    }
}

.dp-sub {
    color: var(--td-text-color-secondary);
    font-size: 13px;
    margin: 4px 0 0;
}

.dp-grid {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(280px, 1fr));
    gap: 12px;
}

.dp-card {
    border: 1px solid var(--td-component-stroke);
    border-radius: 8px;
    padding: 14px;
    cursor: pointer;
    display: flex;
    flex-direction: column;
    gap: 8px;
    min-height: 132px;

    &:hover {
        border-color: color-mix(in srgb, var(--td-brand-color) 40%, var(--td-component-stroke));
    }

    &.is-locked {
        opacity: 0.55;
        filter: grayscale(0.4);
    }

    &__head {
        display: flex;
        align-items: center;
        gap: 8px;
    }

    &__desc {
        color: var(--td-text-color-secondary);
        font-size: 12px;
        margin: 0;
        flex: 1;
        overflow: hidden;
        text-overflow: ellipsis;
        display: -webkit-box;
        -webkit-line-clamp: 2;
        -webkit-box-orient: vertical;
    }

    &__counts {
        display: flex;
        flex-wrap: wrap;
        gap: 8px;
        color: var(--td-text-color-secondary);
        font-size: 11px;

        span::before {
            content: '· ';
        }

        span:first-child::before {
            content: '';
        }
    }

    &__foot {
        display: flex;
        align-items: center;
        gap: 8px;
        font-size: 12px;
        color: var(--td-text-color-secondary);

        span:first-child {
            flex: 1;
            overflow: hidden;
            text-overflow: ellipsis;
            white-space: nowrap;
        }
    }
}

.dp-lock {
    margin-left: auto;
}

.dp-empty {
    color: var(--td-text-color-secondary);
    font-size: 13px;
}

.dp-cascade {
    margin: 8px 0 0;
    padding-left: 20px;

    li {
        font-size: 13px;
        color: var(--td-text-color-secondary);
    }

    b {
        color: var(--td-text-color-primary);
    }
}
</style>
