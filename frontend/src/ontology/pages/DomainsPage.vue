<template>
    <div class="dp">
        <!-- 域列表视图 -->
        <template v-if="!activeDomainId">
            <div class="dp-headrow">
                <div>
                    <h2>{{ t('kg.nav.domains') }}</h2>
                    <p class="dp-sub">{{ t('kg.domain.subtitle') }}</p>
                </div>
                <div class="dp-headbtns">
                    <t-button size="small" variant="outline" @click="aiVisible = true">✨ {{ t('kg.ai.draft') }}</t-button>
                    <t-badge :count="openProposals" size="small">
                        <t-button size="small" variant="outline" @click="openProposalsDrawer">{{ t('kg.gov.detail') === '' ? '' : '提案评审' }}</t-button>
                    </t-badge>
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
            <DomainWorkbench :key="activeDomainId + (props.initialTab || '')" :domain-id="activeDomainId" :my-role="activeRole" :engine-mode="engineMode"
                :initial-tab="props.initialTab" @back="activeDomainId = ''" @explore="openExplore" @reload="loadDomains" />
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

        <!-- AI 起草:从连接结构归纳候选(origin=extract,永不直接生效);
             知识库挂载连接 → 词频抽取词表候选 -->
        <t-dialog v-model:visible="aiVisible" :header="t('kg.ai.draft')" width="480px"
            :confirm-btn="aiConnKind === 'kb' ? t('kg.gov.kbExtract') : t('kg.common.confirm')" @confirm="aiConnKind === 'kb' ? runKbExtract() : runAiDraft()">
            <p class="dp-hint">{{ aiConnKind === 'kb' ? t('kg.gov.kbExtractHint') : t('kg.ai.draftFrom') }}</p>
            <t-select v-model="aiConnId" :placeholder="t('kg.ai.pickConn')">
                <t-option v-for="c in pickerConns" :key="c.id" :value="c.id" :label="`${c.name}（${c.kind}）`" />
            </t-select>
        </t-dialog>

        <!-- 提案评审抽屉 -->
        <t-drawer v-model:visible="propVisible" size="560px" header="提案评审">
            <div v-for="p in proposals" :key="p.id" class="dp-prop">
                <div class="dp-prop__head">
                    <b>{{ p.title }}</b>
                    <t-tag size="small" :theme="propTheme(p.status)" variant="light">{{ p.status }}</t-tag>
                </div>
                <p class="dp-prop__meta">{{ p.submittedBy }} · {{ new Date(p.createdAt).toLocaleString() }} · source: {{ p.source }}</p>
                <div class="dp-prop__changes">
                    <span v-for="(c, i) in (p.changes || []).slice(0, 5)" :key="i">{{ c.section }} · {{ c.op }} — {{ c.description }}</span>
                </div>
                <div class="dp-prop__ops">
                    <t-tag size="small" :theme="p.shaclPreflight?.blockers ? 'danger' : 'success'" variant="light">
                        BLOCKER {{ p.shaclPreflight?.blockers ?? 0 }}
                    </t-tag>
                    <t-button v-if="p.status === 'proposed'" size="small" variant="outline" @click="review(p, 'approve')">批准</t-button>
                    <t-button v-if="p.status === 'proposed'" size="small" variant="outline" theme="danger" @click="review(p, 'reject')">驳回</t-button>
                    <t-button v-if="p.status === 'approved'" size="small" theme="primary" @click="review(p, 'publish')">发布</t-button>
                    <t-button size="small" variant="text" @click="openComments(p)">{{ t('kg.gov.comments') }}<t-badge v-if="commentCount(p.id)" :count="commentCount(p.id)" size="small" /></t-button>
                </div>
                <!-- 行内评论列表 -->
                <div v-if="commentsFor === p.id" class="dp-prop__comments">
                    <div v-for="cm in comments" :key="cm.id" class="dp-prop__comment">
                        <b>{{ cm.userId }}</b>
                        <span>{{ cm.content }}</span>
                        <i>{{ new Date(cm.createdAt).toLocaleString() }}</i>
                    </div>
                    <p v-if="!comments.length" class="dp-empty">{{ t('kg.gov.noComments') }}</p>
                    <div class="dp-prop__cmtrow">
                        <t-input v-model="commentDraft" size="small" :placeholder="t('kg.gov.addComment')" @enter="sendComment(p)" />
                        <t-button size="small" variant="outline" @click="sendComment(p)">{{ t('kg.gov.sendComment') }}</t-button>
                    </div>
                </div>
            </div>
            <p v-if="!proposals.length" class="dp-empty">暂无提案</p>
            <t-button v-if="pendingCount" block variant="outline" @click="submitProposalFromDraft">将 {{ pendingCount }} 条草稿变更提交评审</t-button>
        </t-drawer>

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
import type { DomainView, Proposal } from '../api'

const props = defineProps<{ initialDomainId?: string; initialTab?: string }>()

const { t } = useI18n()
const domains = ref<DomainView[]>([])
const activeDomainId = ref(props.initialDomainId || '')
const activeRole = ref('admin')
const engineMode = ref('engine')
const createVisible = ref(false)
const delVisible = ref(false)
const exploreVisible = ref(false)
const exploreDomainId = ref('')
const delTarget = ref<DomainView | null>(null)
const form = reactive({ name: '', description: '', status: 'draft', audience: '', ownerName: '' })
const aiVisible = ref(false)
const aiConnId = ref('')
const pickerConns = ref<{ id: string; name: string }[]>([])
const propVisible = ref(false)
const proposals = ref<Proposal[]>([])
const commentsFor = ref('')
const comments = ref<api.ProposalComment[]>([])
const commentDraft = ref('')

function commentCount(pid: string) {
    return commentsFor.value === pid ? comments.value.length : 0
}

async function openComments(p: Proposal) {
    if (commentsFor.value === p.id) {
        commentsFor.value = ''
        return
    }
    commentsFor.value = p.id
    comments.value = (await api.listProposalComments(p.id)).comments || []
}

async function sendComment(p: Proposal) {
    const content = commentDraft.value.trim()
    if (!content) return
    await api.addProposalComment(p.id, content)
    commentDraft.value = ''
    comments.value = (await api.listProposalComments(p.id)).comments || []
}
const openProposals = computed(() => proposals.value.filter((p) => p.status === 'proposed').length)
const pendingCount = computed(() => 0)

async function openProposalsDrawer() {
    proposals.value = (await api.listProposals()) || []
    propVisible.value = true
}

function propTheme(s: string) {
    return s === 'approved' ? 'primary' : s === 'published' ? 'success' : s === 'rejected' ? 'danger' : 'warning'
}

const aiConnKind = computed(() => pickerConns.value.find((c) => c.id === aiConnId.value)?.kind || 'db')

async function runKbExtract() {
    if (!aiConnId.value) return
    const target = domains.value.find((d) => d.myRole !== '')
    if (!target) return
    const r = await api.extractKBTerms(target.id, aiConnId.value)
    MessagePlugin.success(t('kg.gov.kbExtractOK', { v: r.vocabulary, n: r.terms.length, d: r.docs }))
    aiVisible.value = false
    await loadDomains()
}

async function runAiDraft() {
    if (!aiConnId.value) return
    // AI 起草作用于选择的域:无选中域时提示先进某个域;简化——对第一个有权限域执行
    const target = domains.value.find((d) => d.myRole !== '')
    if (!target) return
    const r = await api.aiDraft(target.id, aiConnId.value)
    MessagePlugin.success(t('kg.ai.generated', { n: r.count }))
    aiVisible.value = false
    await loadDomains()
}

async function review(p: Proposal, action: 'approve' | 'reject' | 'publish') {
    if (action === 'approve') await api.approveProposal(p.id)
    else if (action === 'reject') await api.rejectProposal(p.id)
    else await api.publishProposal(p.id)
    proposals.value = (await api.listProposals()) || []
}

async function submitProposalFromDraft() {
    await api.submitProposal('草稿区变更 ' + new Date().toLocaleDateString())
    proposals.value = (await api.listProposals()) || []
}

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

onMounted(async () => {
    await loadDomains()
    // 治理页「直达」跳转:打开指定域工作台的目标页签
    if (props.initialDomainId && props.initialTab) {
        const d = domains.value.find((x) => x.id === props.initialDomainId)
        if (d) onCardClick(d)
    }
})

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
.dp-headbtns {
    display: flex;
    gap: 8px;
    align-items: center;
}

.dp-hint {
    color: var(--td-text-color-secondary);
    font-size: 12px;
    margin: 0 0 10px;
}

.dp-prop {
    border: 1px solid var(--td-component-stroke);
    border-radius: 8px;
    padding: 10px 12px;
    margin-bottom: 10px;

    &__head {
        display: flex;
        align-items: center;
        justify-content: space-between;
    }

    &__meta {
        color: var(--td-text-color-secondary);
        font-size: 12px;
        margin: 4px 0;
    }

    &__changes {
        display: flex;
        flex-direction: column;
        gap: 2px;
        font-size: 12px;
        color: var(--td-text-color-secondary);
        margin-bottom: 6px;
    }

    &__ops {
        display: flex;
        gap: 8px;
        align-items: center;
    }
}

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
