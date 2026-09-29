<template>
    <div>
        <div class="cn-headrow">
            <div>
                <h2>{{ t('kg.nav.connections') }}</h2>
                <p class="cn-sub">{{ t('kg.conn.subtitle') }}</p>
            </div>
            <t-button theme="primary" size="small" @click="openWizard()">{{ t('kg.conn.add') }}</t-button>
        </div>

        <!-- 类型筛选 chips -->
        <div class="cn-chips">
            <t-tag v-for="k in kinds" :key="k.value" size="medium" class="cn-chip"
                :theme="filter === k.value ? 'primary' : 'default'" :variant="filter === k.value ? 'light' : 'outline'"
                @click="filter = k.value">
                {{ k.label }}
            </t-tag>
        </div>

        <div class="cn-grid">
            <div v-for="c in filtered" :key="c.id" class="cn-card" @click="openDetail(c)">
                <div class="cn-card__head">
                    <span class="cn-icon" v-html="kindIcon(c.kind)"></span>
                    <b>{{ c.name }}</b>
                    <t-tag size="small" variant="light" :theme="statusTheme(c.status)">{{ statusLabel(c.status) }}</t-tag>
                </div>
                <p class="cn-card__meta">{{ c.kind === 'db' ? `${c.dbType} · ${c.host}:${c.port}/${c.database}` : c.url }}</p>
                <p class="cn-card__meta">
                    {{ t('kg.conn.snapshotN', { n: c.totalTables ?? c.structureSnapshot?.length ?? 0 }) }} ·
                    {{ c.mappedTables }} 已映射
                    · {{ t('kg.conn.readAt', { t: fmtTime(c.structureAt) }) }}
                    <t-tag v-if="c.refCount" size="small" variant="outline">bind ×{{ c.refCount }}</t-tag>
                </p>
            </div>
            <p v-if="!filtered.length" class="cn-empty">{{ t('kg.common.empty') }}</p>
        </div>

        <p class="cn-doctrine">{{ t('kg.conn.whyNoSync') }}</p>

        <!-- 连接详情抽屉(SettingDrawer 范式,560px) -->
        <t-drawer v-model:visible="detailVisible" size="560px" :header="detail?.name">
            <template v-if="detail">
                <div class="cn-sec">
                    <h4>{{ t('kg.common.status') }}</h4>
                    <div class="cn-kv">
                        <t-tag :theme="statusTheme(detail.status)" variant="light" size="small">{{ statusLabel(detail.status) }}</t-tag>
                        <span v-if="detail.lastLatencyMS">{{ detail.lastLatencyMS }}ms</span>
                        <t-button size="small" variant="outline" :loading="testing" @click="test(detail.id)">{{ t('kg.conn.test') }}</t-button>
                    </div>
                    <p class="cn-note">{{ t('kg.conn.placeNote') }}</p>
                </div>
                <div class="cn-sec">
                    <h4>{{ t('kg.conn.auth') }}</h4>
                    <div class="cn-kv">
                        <t-tag size="small" variant="outline">{{ authLabel(detail.authType) }}</t-tag>
                        <span class="cn-note">🔐 {{ t('kg.conn.authEnc') }}</span>
                    </div>
                </div>
                <div class="cn-sec">
                    <h4>{{ t('kg.conn.snapshotN', { n: detail.structureSnapshot?.length ?? 0 }) }}</h4>
                    <t-table row-key="name" size="small" max-height="240" :data="detail.structureSnapshot || []" :columns="snapCols" />
                    <t-button size="small" variant="outline" class="cn-refresh" :loading="refreshing" @click="refresh(detail.id)">
                        {{ t('kg.conn.refresh') }}
                    </t-button>
                    <p v-if="diffSummary" class="cn-note">✓ {{ diffSummary }}</p>
                </div>
                <div class="cn-sec">
                    <h4>{{ t('kg.conn.stepType') }}</h4>
                    <t-table row-key="name" size="small" max-height="200" :data="detail.structureSnapshot || []"
                        v-model:selected-row-keys="selTable"
                        :columns="[{ colKey: 'row-select', type: 'single' }, { colKey: 'name', title: () => t('kg.picker.table'), width: 160 }, { colKey: 'columns', title: () => t('kg.object.attr'), cell: (_h: unknown, { row }: any) => (row.columns?.length ?? 0) }]" />
                    <p class="cn-note">勾选建模候选可见范围的基准表(重读结构后仍保留该范围)。</p>
                    <t-button size="small" variant="outline" @click="saveTables">{{ t('kg.common.save') }}</t-button>
                </div>
                <div class="cn-sec cn-danger">
                    <t-button size="small" variant="outline" @click="toggleEnabled">{{ detail.status === 'off' ? t('kg.conn.test') : t('kg.conn.disable') }}</t-button>
                    <t-button size="small" theme="danger" variant="outline" @click="remove(detail.id)">{{ t('kg.common.delete') }}</t-button>
                </div>
            </template>
        </t-drawer>

        <!-- 添加连接 = 全屏 4 步向导(§5.2) -->
        <t-dialog v-model:visible="wizardVisible" :header="t('kg.conn.add')" width="640px" :footer="false">
            <t-steps :current="step" class="cn-steps">
                <t-step :title="t('kg.conn.stepType')" />
                <t-step :title="t('kg.conn.stepConfig')" />
                <t-step :title="t('kg.conn.stepStructure')" />
                <t-step :title="t('kg.conn.stepDone')" />
            </t-steps>

            <div v-if="step === 1" class="cn-stepbody">
                <div class="cn-typegrid">
                    <div v-for="k in ['mysql', 'postgres', 'clickhouse', 'sqlserver']" :key="k"
                        class="cn-type" :class="{ 'is-active': form.dbType === k && form.kind === 'db' }"
                        @click="form.kind = 'db'; form.dbType = k">
                        <b>{{ k }}</b>
                    </div>
                    <div class="cn-type" :class="{ 'is-active': form.kind === 'api' }" @click="form.kind = 'api'">
                        <b>HTTP API</b>
                    </div>
                    <div class="cn-type" :class="{ 'is-active': form.kind === 'file' }" @click="form.kind = 'file'"><b>Excel / CSV</b></div>
                    <div class="cn-type" :class="{ 'is-active': form.kind === 'kb' }" @click="form.kind = 'kb'"><b>知识库挂载</b></div>
                </div>
                <p class="cn-note">协议兼容(MariaDB / TiDB / OceanBase / Doris,零成本):</p>
                <div class="cn-typegrid">
                    <div v-for="k in ['mariadb', 'tidb', 'oceanbase', 'doris']" :key="k"
                        class="cn-type" :class="{ 'is-active': form.dbType === k && form.kind === 'db' }"
                        @click="form.kind = 'db'; form.dbType = k">
                        <b>{{ k }}</b>
                    </div>
                </div>
            </div>

            <div v-else-if="step === 2" class="cn-stepbody">
                <t-form label-width="100px">
                    <t-form-item :label="t('kg.common.name')"><t-input v-model="form.name" /></t-form-item>
                    <template v-if="form.kind === 'db'">
                        <t-form-item :label="t('kg.conn.host')"><t-input v-model="form.host" /></t-form-item>
                        <t-form-item :label="t('kg.conn.port')"><t-input-number v-model="form.port" :min="0" :max="65535" style="width: 160px" /></t-form-item>
                        <t-form-item :label="t('kg.conn.db')"><t-input v-model="form.database" /></t-form-item>
                        <t-form-item :label="t('kg.conn.username')"><t-input v-model="form.username" /></t-form-item>
                        <t-form-item :label="t('kg.conn.password')"><t-input v-model="form.password" type="password" /></t-form-item>
                        <p class="cn-note">{{ t('kg.conn.readonlyAccount') }}</p>
                    </template>
                    <template v-else-if="form.kind === 'api'">
                        <t-form-item :label="'URL'"><t-input v-model="form.url" /></t-form-item>
                        <t-form-item :label="t('kg.conn.authType')">
                            <t-select v-model="form.authType">
                                <t-option value="none" :label="t('kg.conn.authNone')" />
                                <t-option value="apikey" :label="t('kg.conn.authApikey')" />
                                <t-option value="bearer" :label="t('kg.conn.authBearer')" />
                                <t-option value="basic" :label="t('kg.conn.authBasic')" />
                                <t-option value="oauth2" :label="t('kg.conn.authOauth2')" />
                                <t-option value="sig" :label="t('kg.conn.authSig')" />
                            </t-select>
                        </t-form-item>
                        <!-- 六种认证方式动态表单(§5.2 v1.5) -->
                        <template v-if="form.authType === 'apikey'">
                            <t-form-item :label="t('kg.conn.authIn')">
                                <t-select v-model="authData.in"><t-option value="header" :label="t('kg.conn.authHeader')" /><t-option value="query" :label="t('kg.conn.authQuery')" /></t-select>
                            </t-form-item>
                            <t-form-item :label="t('kg.conn.authParam')"><t-input v-model="authData.param" /></t-form-item>
                            <t-form-item :label="t('kg.conn.authKey')"><t-input v-model="authData.key" type="password" /></t-form-item>
                        </template>
                        <template v-else-if="form.authType === 'bearer'">
                            <t-form-item :label="t('kg.conn.authToken')"><t-input v-model="authData.token" type="password" /></t-form-item>
                            <t-form-item :label="t('kg.conn.authPrefix')"><t-input v-model="authData.prefix" placeholder="Bearer" /></t-form-item>
                        </template>
                        <template v-else-if="form.authType === 'basic'">
                            <t-form-item :label="t('kg.conn.authUser')"><t-input v-model="authData.username" /></t-form-item>
                            <t-form-item :label="t('kg.conn.authPass')"><t-input v-model="authData.password" type="password" /></t-form-item>
                        </template>
                        <template v-else-if="form.authType === 'oauth2'">
                            <t-form-item :label="t('kg.conn.authURL')"><t-input v-model="authData.tokenUrl" /></t-form-item>
                            <t-form-item :label="t('kg.conn.authClient')"><t-input v-model="authData.clientId" /></t-form-item>
                            <t-form-item :label="t('kg.conn.authSecret')"><t-input v-model="authData.secret" type="password" /></t-form-item>
                            <t-form-item :label="t('kg.conn.authScope')"><t-input v-model="authData.scope" /></t-form-item>
                        </template>
                        <template v-else-if="form.authType === 'sig'">
                            <t-form-item :label="t('kg.conn.authAk')"><t-input v-model="authData.accessKey" /></t-form-item>
                            <t-form-item :label="t('kg.conn.authSk')"><t-input v-model="authData.secretKey" type="password" /></t-form-item>
                            <t-form-item :label="t('kg.conn.authSign')"><t-input v-model="authData.signHeader" /></t-form-item>
                        </template>
                    </template>
                    <template v-else-if="form.kind === 'file'">
                        <t-form-item :label="'文件'">
                            <input type="file" accept=".xlsx,.csv" @change="onFilePick" />
                        </t-form-item>
                        <p v-if="fileTables.length" class="cn-note">✓ 解析出 {{ fileTables.length }} 个工作表(只取元数据,不拷数据)</p>
                    </template>
                    <template v-else-if="form.kind === 'kb'">
                        <t-form-item :label="'知识库'">
                            <t-select v-model="form.kbId" :placeholder="'选择要挂载的知识库'">
                                <t-option v-for="kb in kbList" :key="kb.id" :value="kb.id" :label="`${kb.name}(${kb.documents})`" />
                            </t-select>
                        </t-form-item>
                        <p class="cn-note">挂载 = 选库 + 授权:文档元数据(title/type/file_name 等)可被本体绑定,文档内容由知识库 RAG 既有链路处理。</p>
                    </template>
                    <template v-else>
                        <t-form-item :label="'URL'"><t-input v-model="form.url" /></t-form-item>
                    </template>
                </t-form>
                <t-button variant="outline" size="small" :loading="testing" @click="testDraft">{{ t('kg.conn.test') }}</t-button>
                <p v-if="draftStatus" class="cn-note">✓ {{ t('kg.conn.testOK') }}</p>
            </div>

            <div v-else-if="step === 3" class="cn-stepbody">
                <p class="cn-note">{{ t('kg.conn.readonlyAccount') }}</p>
                <t-button variant="outline" size="small" :loading="refreshing" :disabled="!savedId" @click="refresh(savedId!)">
                    {{ t('kg.conn.refresh') }}
                </t-button>
                <p v-if="diffSummary" class="cn-note">✓ {{ diffSummary }}</p>
                <t-table v-if="savedSnapshot.length" row-key="name" size="small" max-height="220" :data="savedSnapshot" :columns="snapCols" />
            </div>

            <div v-else class="cn-stepbody">
                <p class="cn-note">{{ t('kg.conn.step4Note') }}</p>
            </div>

            <div class="cn-wizfoot">
                <t-button v-if="step > 1" variant="outline" size="small" @click="step--">{{ t('kg.common.cancel') }}</t-button>
                <t-button v-if="step < 4" theme="primary" size="small" :disabled="!canNext" @click="nextStep">
                    {{ step === 3 ? t('kg.common.confirm') : t('kg.common.confirm') }}
                </t-button>
                <t-button v-if="step === 4" theme="primary" size="small" @click="finishWizard">{{ t('kg.nav.domains') }} →</t-button>
            </div>
        </t-dialog>
    </div>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { MessagePlugin } from 'tdesign-vue-next'
import * as api from '../api'
import type { Connection, ConnectionInput, SnapshotTable, StructureDiff } from '../api'

const emit = defineEmits<{ (e: 'mapped'): void }>()
const { t } = useI18n()

const connections = ref<Connection[]>([])
const filter = ref('')
const detailVisible = ref(false)
const detail = ref<Connection | null>(null)
const testing = ref(false)
const refreshing = ref(false)
const diffSummary = ref('')
const wizardVisible = ref(false)
const step = ref(1)
const savedId = ref('')
const savedSnapshot = ref<SnapshotTable[]>([])
const draftStatus = ref(false)
const fileTables = ref<SnapshotTable[]>([])
const kbList = ref<{ id: string; name: string; documents: number }[]>([])

const kinds = computed(() => [
    { value: '', label: 'All' },
    { value: 'db', label: 'DB' },
    { value: 'api', label: 'API' },
    { value: 'file', label: 'File' },
    { value: 'kb', label: 'KB' },
])
const filtered = computed(() => connections.value.filter((c) => !filter.value || c.kind === filter.value))

const form = reactive<ConnectionInput>({
    name: '', kind: 'db', dbType: 'mysql', host: '', port: 3306, database: '', username: '',
    password: '', url: '', authType: 'none', authData: {}, kbId: '',
})
const authData = reactive<Record<string, string>>({
    in: 'header', param: '', key: '', token: '', prefix: '', username: '', password: '',
    tokenUrl: '', clientId: '', secret: '', scope: '', accessKey: '', secretKey: '', signHeader: '',
})

const snapCols = [
    { colKey: 'name', title: () => t('kg.picker.table'), width: 160 },
    { colKey: 'columns', title: () => t('kg.object.attr'), cell: (_h: unknown, { row }: any) => (row.columns?.length ?? 0) },
]

const canNext = computed(() => {
    if (step.value === 1) return form.kind === 'db' ? !!form.dbType : !!form.kind
    if (step.value === 2) {
        if (!form.name) return false
        if (form.kind === 'file') return fileTables.value.length > 0
        if (form.kind === 'kb') return !!form.kbId
        return true
    }
    return true
})

const kindIcon = (kind: string) => {
    if (kind === 'db') return '<svg viewBox="0 0 18 18" width="18" height="18" fill="none"><ellipse cx="9" cy="4.5" rx="6" ry="2.5" stroke="currentColor" stroke-width="1.3"/><path d="M3 4.5v9c0 1.4 2.7 2.5 6 2.5s6-1.1 6-2.5v-9M3 9c0 1.4 2.7 2.5 6 2.5s6-1.1 6-2.5" stroke="currentColor" stroke-width="1.3"/></svg>'
    if (kind === 'api') return '<svg viewBox="0 0 18 18" width="18" height="18" fill="none"><path d="m7 6-3 3 3 3m4-6 3 3-3 3" stroke="currentColor" stroke-width="1.3" stroke-linecap="round"/></svg>'
    return '<svg viewBox="0 0 18 18" width="18" height="18" fill="none"><path d="M5 2h5.5L14 5.5V16H5V2Z" stroke="currentColor" stroke-width="1.3"/></svg>'
}

function statusLabel(s: string) {
    return s === 'ok' ? t('kg.conn.ok') : s === 'fail' ? t('kg.conn.fail') : s === 'off' ? t('kg.conn.off') : t('kg.conn.unverified')
}
function statusTheme(s: string) {
    return s === 'ok' ? 'success' : s === 'fail' ? 'danger' : 'warning'
}
function authLabel(a: string) {
    const m: Record<string, string> = { none: t('kg.conn.authNone'), apikey: t('kg.conn.authApikey'), bearer: t('kg.conn.authBearer'), basic: t('kg.conn.authBasic'), oauth2: t('kg.conn.authOauth2'), sig: t('kg.conn.authSig') }
    return m[a] || a
}
function fmtTime(v: string | null) {
    return v ? new Date(v).toLocaleString() : '—'
}

async function load() {
    connections.value = (await api.listConnections()) || []
}
onMounted(load)

function openDetail(c: Connection) {
    detail.value = c
    diffSummary.value = ''
    detailVisible.value = true
}

function openWizard() {
    step.value = 1
    savedId.value = ''
    savedSnapshot.value = []
    draftStatus.value = false
    diffSummary.value = ''
    Object.assign(form, { name: '', kind: 'db', dbType: 'mysql', host: '', port: 3306, database: '', username: '', password: '', url: '', authType: 'none', authData: {}, kbId: '' })
    wizardVisible.value = true
}

async function onFilePick(ev: Event) {
    const input = ev.target as HTMLInputElement
    if (!input.files?.length) return
    try {
        const r = await api.uploadFileStructure(input.files[0])
        fileTables.value = r.tables || []
        form.name = form.name || input.files[0].name.replace(/\.[^.]+$/, '')
    } catch (e) {
        MessagePlugin.error(String((e as Error)?.message || e))
    }
}

async function testDraft() {
    testing.value = true
    try {
        if (savedId.value) {
            await api.testConnection(savedId.value)
        } else {
            const created = await api.createConnection({ ...form, authData: { ...authData }, fileTables: fileTables.value })
            savedId.value = created.id
            await api.testConnection(created.id)
        }
        draftStatus.value = true
        MessagePlugin.success(t('kg.conn.testOK'))
    } catch (e) {
        draftStatus.value = false
        MessagePlugin.error(String((e as Error)?.message || e))
    } finally {
        testing.value = false
    }
}

async function nextStep() {
    if (step.value === 2 && !savedId.value) {
        // 步骤②进入③时保存连接(含凭据)
        try {
            const created = await api.createConnection({ ...form, authData: { ...authData }, fileTables: fileTables.value })
            savedId.value = created.id
        } catch (e) {
            MessagePlugin.error(String((e as Error)?.message || e))
            return
        }
    }
    step.value++
}

async function refresh(id: string) {
    refreshing.value = true
    try {
        const r = await api.refreshStructure(id)
        savedSnapshot.value = r.connection.structureSnapshot || []
        diffSummary.value = r.diff.summary
        if (r.diff.needsFix) MessagePlugin.warning(t('kg.conn.diffSummary', { s: r.diff.summary }))
        await load()
        if (detail.value?.id === id) detail.value = r.connection
    } finally {
        refreshing.value = false
    }
}

async function test(id: string) {
    testing.value = true
    try {
        detail.value = await api.testConnection(id)
        await load()
    } finally {
        testing.value = false
    }
}

const selTable = ref('')

async function saveTables() {
    if (!detail.value || !selTable.value) return
    detail.value = await api.setConnectionTables(detail.value.id, [selTable.value])
    await load()
    MessagePlugin.success(t('kg.common.save'))
}

async function toggleEnabled() {
    if (!detail.value) return
    detail.value = await api.setConnectionEnabled(detail.value.id, detail.value.status === 'off')
    await load()
}

async function remove(id: string) {
    try {
        await api.deleteConnection(id)
        detailVisible.value = false
        await load()
    } catch (e: unknown) {
        MessagePlugin.warning(String((e as Error)?.message || e))
    }
}

function finishWizard() {
    wizardVisible.value = false
    emit('mapped')
}
</script>

<style lang="less" scoped>
.cn-headrow {
    display: flex;
    align-items: flex-end;
    justify-content: space-between;

    h2 {
        margin: 0;
        font-size: var(--app-text-2xl, 20px);
        font-weight: 600;
    }
}

.cn-sub {
    color: var(--td-text-color-secondary);
    font-size: 13px;
    margin: 4px 0 0;
}

.cn-chips {
    display: flex;
    gap: 8px;
    margin: 12px 0;
}

.cn-chip {
    cursor: pointer;
}

.cn-grid {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(260px, 1fr));
    gap: 12px;
}

.cn-card {
    border: 1px solid var(--td-component-stroke);
    border-radius: 8px;
    padding: 14px;
    cursor: pointer;
    display: flex;
    flex-direction: column;
    gap: 8px;
    min-height: 120px;

    &:hover {
        border-color: color-mix(in srgb, var(--td-brand-color) 40%, var(--td-component-stroke));
    }

    &__head {
        display: flex;
        align-items: center;
        gap: 8px;
    }

    &__meta {
        color: var(--td-text-color-secondary);
        font-size: 12px;
        margin: 0;
    }
}

.cn-icon {
    display: inline-flex;
    color: var(--td-brand-color);
}

.cn-empty {
    color: var(--td-text-color-secondary);
}

.cn-doctrine {
    color: var(--td-text-color-secondary);
    font-size: 12px;
    border-top: 1px dashed var(--td-component-stroke);
    padding-top: 12px;
    margin-top: 16px;
}

.cn-sec {
    margin-bottom: 16px;

    h4 {
        margin: 0 0 8px;
        font-size: 13px;
    }
}

.cn-kv {
    display: flex;
    align-items: center;
    gap: 8px;
}

.cn-note {
    color: var(--td-text-color-secondary);
    font-size: 12px;
    margin: 6px 0;
}

.cn-danger {
    border-top: 1px solid var(--td-component-stroke);
    padding-top: 12px;
}

.cn-steps {
    margin: 8px 0 16px;
}

.cn-stepbody {
    min-height: 200px;
}

.cn-typegrid {
    display: grid;
    grid-template-columns: repeat(3, 1fr);
    gap: 10px;
}

.cn-type {
    border: 1px solid var(--td-component-stroke);
    border-radius: 8px;
    padding: 18px 12px;
    text-align: center;
    cursor: pointer;

    &.is-active {
        border-color: var(--td-brand-color);
        color: var(--td-brand-color);
        background: color-mix(in srgb, var(--td-brand-color) 8%, transparent);
    }
}

.cn-refresh {
    margin-top: 8px;
}

.cn-wizfoot {
    display: flex;
    justify-content: flex-end;
    gap: 8px;
    margin-top: 16px;
}
</style>
