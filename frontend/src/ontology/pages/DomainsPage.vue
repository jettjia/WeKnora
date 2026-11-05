<template>
    <div class="dp">
        <!-- 域列表视图(v1.14/v1.16:域卡片 + 悬停 ⋯ 浮动菜单) -->
        <template v-if="!activeDomainId">
            <div class="dp-headrow">
                <div>
                    <h2>{{ t('kg.nav.domains') }}</h2>
                    <p class="dp-sub">{{ t('kg.domain.subtitle') }}</p>
                </div>
                <div class="dp-headbtns">
                    <button class="dp-chip" @click="openProposalsDrawer">
                        {{ t('kg.gov.proposals') }}
                        <span v-if="openProposals" class="dp-chip__num">{{ openProposals }}</span>
                    </button>
                    <template v-if="isGlobalAdmin">
                        <t-button size="small" variant="outline" @click="mgrVisible = true">{{ t('kg.domain.mgr') }}</t-button>
                        <t-button size="small" theme="primary" @click="openEditor()">＋ {{ t('kg.domain.create') }}</t-button>
                    </template>
                </div>
            </div>
            <div class="dp-grid">
                <div v-for="d in domains" :key="d.id" class="dp-card" :class="{ 'is-locked': d.myRole === '' }"
                    @click="onCardClick(d)">
                    <div v-if="d.myRole !== ''" class="dp-card__more" :title="t('kg.common.actions')"
                        @click.stop="toggleMenu($event, d)">
                        <svg viewBox="0 0 16 16" width="16" height="16" fill="currentColor">
                            <circle cx="3" cy="8" r="1.4" /><circle cx="8" cy="8" r="1.4" /><circle cx="13" cy="8" r="1.4" />
                        </svg>
                    </div>
                    <div class="dp-card__title">
                        <b>{{ d.name }}</b>
                        <t-tag size="small" :theme="d.status === 'active' ? 'success' : 'warning'" variant="light">
                            {{ d.status === 'active' ? t('kg.common.active') : t('kg.common.prepare') }}
                        </t-tag>
                        <t-tag size="small" variant="light" :theme="roleTheme(d.myRole)" class="dp-card__role">
                            <span v-if="d.myRole === ''" class="dp-card__lock">🔒</span>{{ roleLabel(d.myRole) }}
                        </t-tag>
                    </div>
                    <p class="dp-card__desc">{{ d.description || '—' }}</p>
                    <div class="dp-card__counts">
                        <span v-for="s in countChips(d)" :key="s.k"><b>{{ s.v }}</b> {{ s.k }}</span>
                    </div>
                    <div class="dp-card__foot">
                        <span>{{ t('kg.domain.deliverTo') }}{{ d.audience || '—' }} · {{ t('kg.domain.grantsN', { n: d.stats?.grants ?? 0 }) }}</span>
                        <span v-if="d.myRole === ''" class="dp-card__apply">{{ t('kg.domain.applyAccess') }}</span>
                        <span v-else class="dp-card__enter">{{ t('kg.domain.enterWork') }} →</span>
                    </div>
                </div>
                <p v-if="!domains.length" class="dp-empty">{{ t('kg.common.empty') }}</p>
            </div>
        </template>

        <!-- 域工作台视图 -->
        <template v-else>
            <DomainWorkbench :key="activeDomainId + entryTab" :domain-id="activeDomainId" :my-role="activeRole" :engine-mode="engineMode"
                :initial-tab="entryTab" @back="activeDomainId = ''" @explore="openExplore" @reload="loadDomains" />
        </template>

        <!-- 卡片 ⋯ 浮动菜单(参考知识库卡片交互,光标处弹出) -->
        <div v-if="menuDom" class="dp-menu-mask" @click="menuDom = null" />
        <div v-if="menuDom" class="dp-menu" :style="menuStyle">
            <div class="dp-menu__item" @click="menuAct('open')">{{ t('kg.domain.openWork') }}</div>
            <div v-if="menuDom.myRole === 'admin'" class="dp-menu__item" @click="menuAct('edit')">{{ t('kg.domain.editInfo') }}</div>
            <div v-if="menuDom.myRole === 'admin'" class="dp-menu__item" @click="menuAct('duplicate')">{{ t('kg.domain.duplicate') }}</div>
            <div v-if="canEditDom(menuDom)" class="dp-menu__item" @click="menuAct('export')">{{ t('kg.domain.exportOnt') }}</div>
            <template v-if="menuDom.myRole === 'admin'">
                <div class="dp-menu__sep" />
                <div class="dp-menu__item is-danger" @click="menuAct('delete')">{{ t('kg.domain.del') }}</div>
            </template>
        </div>

        <!-- 新建/编辑域(v1.13:域名称/状态/交付对象/负责人/域描述;新建支持"从导出包导入"一步建域) -->
        <t-dialog v-model:visible="editorVisible" :header="editId ? t('kg.domain.editInfo') : t('kg.domain.create')" width="560px"
            @confirm="saveDomain">
            <t-form label-width="150px">
                <t-form-item v-if="!editId" :label="t('kg.domain.createMode')">
                    <t-radio-group v-model="createMode">
                        <t-radio value="blank">{{ t('kg.domain.createBlank') }}</t-radio>
                        <t-radio value="import">{{ t('kg.domain.createImport') }}</t-radio>
                    </t-radio-group>
                </t-form-item>
                <template v-if="editId || createMode === 'blank'">
                    <t-form-item :label="t('kg.common.name')"><t-input v-model="form.name" :placeholder="t('kg.domain.namePh')" /></t-form-item>
                    <t-form-item :label="t('kg.common.status')">
                        <t-select v-model="form.status" style="width: 140px">
                            <t-option value="active" :label="t('kg.common.active')" />
                            <t-option value="draft" :label="t('kg.common.prepare')" />
                        </t-select>
                    </t-form-item>
                    <t-form-item :label="t('kg.domain.audience')"><t-input v-model="form.audience" :placeholder="t('kg.domain.audiencePh')" /></t-form-item>
                    <t-form-item :label="t('kg.domain.owner')"><t-input v-model="form.ownerName" /></t-form-item>
                    <t-form-item :label="t('kg.common.desc')"><t-textarea v-model="form.description" :autosize="{ minRows: 2 }" /></t-form-item>
                </template>
                <template v-else>
                    <t-form-item :label="t('kg.common.name')"><t-input v-model="form.name" :placeholder="t('kg.domain.importNamePh')" /></t-form-item>
                    <t-form-item :label="t('kg.domain.importFormat')">
                        <t-radio-group v-model="impFormat">
                            <t-radio value="package">JSON {{ t('kg.gov.expPanel') }}包</t-radio>
                            <t-radio value="ttl">TTL (Turtle)</t-radio>
                        </t-radio-group>
                    </t-form-item>
                    <t-form-item :label="t('kg.domain.importContent')">
                        <div style="width: 100%">
                            <input type="file" accept=".json,.ttl" class="dp-impfile" @change="onImportFile" />
                            <t-textarea v-model="impContent" :autosize="{ minRows: 4 }" :placeholder="t('kg.domain.importPastePh')" style="margin-top: 8px" />
                        </div>
                    </t-form-item>
                    <t-form-item :label="t('kg.common.desc')"><t-textarea v-model="form.description" :autosize="{ minRows: 2 }" /></t-form-item>
                </template>
            </t-form>
            <p class="dp-hint">{{ editId || createMode === 'blank' ? t('kg.domain.deliverTip') : t('kg.domain.importTip') }}</p>
        </t-dialog>

        <!-- 域总表(admin) -->
        <t-dialog v-model:visible="mgrVisible" :header="t('kg.domain.mgrTitle')" width="860px" :footer="false">
            <p class="dp-hint">{{ t('kg.domain.mgrTip') }}</p>
            <t-table row-key="id" size="small" :data="domains" :columns="mgrCols">
                <template #name="{ row }">
                    <b>{{ row.name }}</b>
                    <div class="dp-mgrdesc">{{ row.description }}</div>
                </template>
                <template #drafts="{ row }">{{ row.stats?.objects ?? 0 }}</template>
                <template #status="{ row }">
                    <t-tag size="small" :theme="row.status === 'active' ? 'success' : 'warning'" variant="light">
                        {{ row.status === 'active' ? t('kg.common.active') : t('kg.common.prepare') }}
                    </t-tag>
                </template>
                <template #op="{ row }">
                    <t-button variant="text" size="small" :disabled="row.myRole !== 'admin'" @click="openEditor(row)">{{ t('kg.common.edit') }}</t-button>
                    <t-button variant="text" size="small" @click="mgrGoto(row)">{{ t('kg.domain.enterWork') }}</t-button>
                </template>
            </t-table>
            <p class="dp-hint">{{ t('kg.domain.mgrFoot') }}</p>
        </t-dialog>

        <!-- 删除确认(级联清单先行,§5.3.0) -->
        <t-dialog v-model:visible="delVisible" :header="t('kg.domain.del')" width="480px"
            :confirm-btn="{ content: t('kg.common.delete'), theme: 'danger' }" @confirm="doDelete">
            <p>{{ t('kg.domain.deleteCascade') }}</p>
            <ul class="dp-cascade">
                <li v-for="s in cascade" :key="s.k"><b>{{ s.v }}</b> {{ s.k }}</li>
            </ul>
        </t-dialog>

        <!-- 提案评审弹层(原型 modal-lg 680px,内容单行不被挤压) -->
        <t-dialog v-model:visible="propVisible" :header="t('kg.gov.proposals')" width="680px" :footer="false">
            <div v-for="p in proposals" :key="p.id" class="dp-prop">
                <div class="dp-prop__head">
                    <b>{{ p.title }}</b>
                    <t-tag size="small" :theme="propTheme(p.status)" variant="light">{{ p.status }}</t-tag>
                </div>
                <p class="dp-prop__meta">{{ shortUser(p.submittedBy) }} · {{ new Date(p.createdAt).toLocaleString('zh-CN') }} · source: {{ p.source }}</p>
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
        </t-dialog>

        <!-- 图谱探索抽屉(批次 6) -->
        <GraphExploreDrawer v-model:visible="exploreVisible" :domain-id="exploreDomainId" />
    </div>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { MessagePlugin } from 'tdesign-vue-next'
import DomainWorkbench from '../components/DomainWorkbench.vue'
import GraphExploreDrawer from '../components/GraphExploreDrawer.vue'
import * as api from '../api'
import type { DomainView, Proposal } from '../api'
import { setOntologyAssistantContext } from '../assistant/state'

const props = defineProps<{ initialDomainId?: string; initialTab?: string }>()

const { t } = useI18n()
const domains = ref<DomainView[]>([])
const activeDomainId = ref(props.initialDomainId || '')

// 业务建模助手跟随当前域:进入工作台带域，返回列表清空。
watch(activeDomainId, (id) => {
    const d = domains.value.find((x) => x.id === id)
    setOntologyAssistantContext({
        domainId: id,
        domainName: d?.name || '',
        tab: id ? 'overview' : '',
        objectId: '',
        objectName: '',
    })
}, { immediate: true })
// 域列表刷新时只补名称，不重置工作台当前页签。
watch(domains, () => {
    if (!activeDomainId.value) return
    const d = domains.value.find((x) => x.id === activeDomainId.value)
    if (d?.name) setOntologyAssistantContext({ domainName: d.name })
})
const activeRole = ref('admin')
const engineMode = ref('engine')
const editorVisible = ref(false)
const editId = ref('')
const mgrVisible = ref(false)
const delVisible = ref(false)
const exploreVisible = ref(false)
const exploreDomainId = ref('')
const delTarget = ref<DomainView | null>(null)
const form = reactive({ name: '', description: '', status: 'draft', audience: '', ownerName: '' })
// 新建域两模式:blank 空白新建 / import 从导出包一步建域+导入(域交接)
const createMode = ref<'blank' | 'import'>('blank')
const impFormat = ref('package')
const impContent = ref('')
const propVisible = ref(false)
const proposals = ref<Proposal[]>([])
const commentsFor = ref('')
const comments = ref<api.ProposalComment[]>([])
const commentDraft = ref('')
const menuDom = ref<DomainView | null>(null)
const menuStyle = ref<Record<string, string>>({})
// 治理页「直达」页签只在第一次进入时生效;之后从卡片进入默认概览
const entryTab = ref(props.initialTab || '')
const tabOnce = ref(true)

const isGlobalAdmin = computed(() => domains.value.some((d) => d.myRole === 'admin'))
const editableDomains = computed(() => domains.value.filter((d) => canEditDom(d)))

function canEditDom(d: DomainView) {
    return d.myRole === 'admin' || d.myRole === 'owner' || d.myRole === 'editor'
}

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

function shortUser(u: string) {
    return u && u.length > 12 ? u.slice(0, 8) + '…' : u || '—'
}

function propTheme(s: string) {
    return s === 'approved' ? 'primary' : s === 'published' ? 'success' : s === 'rejected' ? 'danger' : 'warning'
}

// 三模式(原型 md-draft):data=连接结构 / text=知识库文档 / scratch=引擎 LLM 通道(当前版本不可用,给明示)


async function review(p: Proposal, action: 'approve' | 'reject' | 'publish') {
    if (action === 'approve') await api.approveProposal(p.id)
    else if (action === 'reject') await api.rejectProposal(p.id)
    else {
        const result = await api.publishProposal(p.id)
        if (result.projectionStatus === 'synced' && result.projected) {
            MessagePlugin.success(t('kg.dw.publishOK', { v: result.version }))
        } else {
            MessagePlugin.warning(t(result.projectionStatus === 'unsupported' ? 'kg.dw.publishUnsupported' : 'kg.dw.publishDegraded', { v: result.version }))
        }
    }
    proposals.value = (await api.listProposals()) || []
}

async function submitProposalFromDraft() {
    await api.submitProposal('草稿区变更 ' + new Date().toLocaleDateString())
    proposals.value = (await api.listProposals()) || []
}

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

const mgrCols = [
    { colKey: 'name', title: () => t('kg.domain.mgrName'), width: 220, cell: 'name' },
    { colKey: 'audience', title: () => t('kg.domain.audience'), width: 130 },
    { colKey: 'ownerName', title: () => t('kg.domain.owner'), width: 90 },
    { colKey: 'drafts', title: () => t('kg.domain.mgrConcepts'), width: 80, cell: 'drafts' },
    { colKey: 'grantsN', title: () => t('kg.domain.mgrGrants'), width: 90, cell: (_h: unknown, { row }: any) => `${row.stats?.grants ?? 0} 项` },
    { colKey: 'status', title: () => t('kg.common.status'), width: 90, cell: 'status' },
    { colKey: 'op', title: () => t('kg.common.actions'), width: 150, cell: 'op' },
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
    return t('kg.domain.unauthorized')
}
function roleTheme(r: string) {
    if (r === 'admin' || r === 'owner') return 'primary'
    if (r === 'editor') return 'warning'
    if (r === 'viewer') return 'success'
    return 'default'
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
    if (!tabOnce.value) entryTab.value = ''
    tabOnce.value = false
    activeDomainId.value = d.id
    activeRole.value = d.myRole || 'viewer'
}

// ---- 卡片 ⋯ 浮动菜单(光标处弹出,点外部关闭) ----
function toggleMenu(ev: MouseEvent, d: DomainView) {
    menuDom.value = d
    const w = 168
    const h = 210
    const x = Math.max(8, Math.min(ev.clientX, window.innerWidth - w - 12))
    const y = Math.max(8, Math.min(ev.clientY + 6, window.innerHeight - h - 12))
    menuStyle.value = { left: `${x}px`, top: `${y}px` }
}

async function menuAct(act: string) {
    const d = menuDom.value
    menuDom.value = null
    if (!d) return
    if (act === 'open') onCardClick(d)
    else if (act === 'edit') openEditor(d)
    else if (act === 'duplicate') duplicate(d)
    else if (act === 'export') exportOnt(d)
    else if (act === 'delete') {
        delTarget.value = d
        delVisible.value = true
    }
}

async function exportOnt(d: DomainView) {
    await api.exportDomain(d.id)
    MessagePlugin.success(t('kg.domain.exportOK', { n: d.name }))
}

function openEditor(d?: DomainView) {
    editId.value = d?.id || ''
    Object.assign(form, d
        ? { name: d.name, description: d.description, status: d.status, audience: d.audience, ownerName: d.ownerName }
        : { name: '', description: '', status: 'draft', audience: '', ownerName: '' })
    createMode.value = 'blank'
    impFormat.value = 'package'
    impContent.value = ''
    editorVisible.value = true
}

function onImportFile(e: Event) {
    const f = (e.target as HTMLInputElement).files?.[0]
    if (!f) return
    f.text().then((txt) => {
        impContent.value = txt
        if (f.name.toLowerCase().endsWith('.ttl')) impFormat.value = 'ttl'
    })
}

async function saveDomain() {
    if (editId.value) {
        if (!form.name.trim() || !form.audience.trim()) {
            MessagePlugin.warning(t('kg.domain.required'))
            return
        }
        await api.updateDomain(editId.value, { ...form })
    } else if (createMode.value === 'import') {
        if (!impContent.value.trim()) {
            MessagePlugin.warning(t('kg.domain.importNeedContent'))
            return
        }
        const res = await api.importNewDomain({
            name: form.name, description: form.description, format: impFormat.value, content: impContent.value,
        })
        editorVisible.value = false
        await loadDomains()
        MessagePlugin.success(t('kg.domain.importOK', {
            a: res.domain.name, o: res.preview.objects.new, p: res.preview.attributes.new,
            r: res.preview.relations.new, x: res.preview.actions.new, m: res.preview.metrics.new,
        }))
        const fresh = domains.value.find((d) => d.id === res.domain.id)
        if (fresh) onCardClick(fresh)
        return
    } else {
        if (!form.name.trim() || !form.audience.trim()) {
            MessagePlugin.warning(t('kg.domain.required'))
            return
        }
        await api.createDomain({ ...form })
    }
    editorVisible.value = false
    await loadDomains()
    MessagePlugin.success(t('kg.common.save'))
}

function mgrGoto(d: DomainView) {
    mgrVisible.value = false
    onCardClick(d)
}

async function duplicate(d: DomainView) {
    await api.duplicateDomain(d.id)
    await loadDomains()
    MessagePlugin.success(t('kg.domain.dupOK', { a: d.name }))
}

async function doDelete() {
    if (!delTarget.value) return
    await api.deleteDomain(delTarget.value.id)
    delVisible.value = false
    await loadDomains()
    MessagePlugin.success(t('kg.domain.delOK', { n: delTarget.value.name }))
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
    flex-shrink: 0;
    flex-wrap: nowrap;
}

.dp-radiopills {
    display: flex;
    gap: 6px;
    margin-bottom: 10px;

    button {
        height: 28px;
        padding: 0 12px;
        border-radius: 14px;
        border: 1px solid var(--td-component-border);
        background: var(--td-bg-color-container);
        font-size: 12px;
        color: var(--td-text-color-secondary);
        cursor: pointer;

        &:hover {
            border-color: var(--td-brand-color);
            color: var(--td-brand-color);
        }

        &.on {
            background: var(--td-brand-color);
            border-color: var(--td-brand-color);
            color: #fff;
            font-weight: 500;
        }
    }
}

/* 提案评审 pill(原型 hdr-chip:圆角胶囊 + 红色数字角标) */
.dp-chip {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    height: 30px;
    padding: 0 10px;
    white-space: nowrap;
    flex-shrink: 0;
    border-radius: 16px;
    border: 1px solid var(--td-component-border);
    background: var(--td-bg-color-container);
    font-size: 13px;
    font-weight: 500;
    cursor: pointer;
    color: var(--td-text-color-primary);

    &:hover {
        border-color: var(--td-brand-color);
        color: var(--td-brand-color);
    }

    &__num {
        min-width: 16px;
        height: 16px;
        padding: 0 4px;
        border-radius: 8px;
        background: var(--td-error-color);
        color: #fff;
        font-size: 11px;
        font-weight: 600;
        display: inline-flex;
        align-items: center;
        justify-content: center;
    }
}

.dp-hint {
    color: var(--td-text-color-secondary);
    font-size: 12px;
    margin: 0 0 10px;
}

.dp-impfile {
    font-size: 12px;
    max-width: 100%;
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
    gap: 12px;
    flex-wrap: wrap;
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
    grid-template-columns: repeat(auto-fill, minmax(320px, 1fr));
    gap: 14px;
}

.dp-card {
    position: relative;
    background: var(--td-bg-color-container);
    border: 1px solid var(--td-component-stroke);
    border-radius: 10px;
    padding: 16px;
    cursor: pointer;
    transition: border-color 0.2s, box-shadow 0.2s, transform 0.2s;

    &:hover {
        border-color: var(--td-brand-color);
        box-shadow: 0 6px 20px rgba(0, 0, 0, 0.09);
        transform: translateY(-2px);

        .dp-card__more {
            opacity: 1;
        }
    }

    &.is-locked {
        opacity: 0.55;

        &:hover {
            border-color: var(--td-component-stroke);
            box-shadow: none;
            transform: none;
        }
    }

    &__more {
        position: absolute;
        top: 12px;
        right: 12px;
        width: 26px;
        height: 26px;
        border-radius: 6px;
        display: flex;
        align-items: center;
        justify-content: center;
        color: var(--td-text-color-secondary);
        cursor: pointer;
        opacity: 0;
        transition: opacity 0.15s, background 0.15s;

        &:hover {
            background: var(--td-bg-color-container-hover);
            color: var(--td-text-color-primary);
        }
    }

    &__title {
        display: flex;
        align-items: center;
        gap: 8px;
        padding-right: 26px;

        b {
            font-size: 15px;
        }
    }

    &__role {
        margin-left: auto;
    }

    &__lock {
        font-size: 11px;
        margin-right: 2px;
    }

    &__desc {
        color: var(--td-text-color-secondary);
        font-size: 13px;
        margin: 8px 0 10px;
        min-height: 36px;
        overflow: hidden;
        text-overflow: ellipsis;
        display: -webkit-box;
        -webkit-line-clamp: 2;
        -webkit-box-orient: vertical;
    }

    &__counts {
        display: flex;
        gap: 10px;
        flex-wrap: wrap;
        color: var(--td-text-color-secondary);
        font-size: 11px;

        b {
            color: var(--td-text-color-primary);
        }
    }

    &__foot {
        display: flex;
        align-items: center;
        justify-content: space-between;
        margin-top: 10px;
        padding-top: 10px;
        border-top: 1px solid var(--td-component-stroke);
        font-size: 11px;
        color: var(--td-text-color-secondary);

        > span:first-child {
            overflow: hidden;
            text-overflow: ellipsis;
            white-space: nowrap;
        }
    }

    &__enter {
        color: var(--td-brand-color);
        flex-shrink: 0;
        cursor: pointer;
    }

    &__apply {
        flex-shrink: 0;
    }
}

/* ⋯ 浮动菜单(原型 dom-menu:fixed 定位 + 分隔线 + 危险项) */
.dp-menu-mask {
    position: fixed;
    inset: 0;
    z-index: 2690;
}

.dp-menu {
    position: fixed;
    z-index: 2700;
    min-width: 152px;
    background: var(--td-bg-color-container);
    border: 1px solid var(--td-component-stroke);
    border-radius: 8px;
    box-shadow: var(--td-shadow-3, 0 8px 24px rgba(0, 0, 0, 0.12));
    padding: 5px;

    &__item {
        display: flex;
        align-items: center;
        gap: 8px;
        padding: 7px 10px;
        border-radius: 6px;
        font-size: 13px;
        cursor: pointer;
        color: var(--td-text-color-primary);
        white-space: nowrap;

        &:hover {
            background: var(--td-bg-color-container-hover);
        }

        &.is-danger {
            color: var(--td-error-color);
        }
    }

    &__sep {
        height: 1px;
        background: var(--td-component-stroke);
        margin: 4px 6px;
    }
}

.dp-mgrdesc {
    color: var(--td-text-color-secondary);
    font-size: 11px;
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
