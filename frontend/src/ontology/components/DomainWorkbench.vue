<template>
    <div class="dw">
        <!-- 面包屑 + 头部操作 -->
        <div class="dw-crumb">
            <t-button variant="text" size="small" @click="$emit('back')">← {{ t('kg.domain.back') }}</t-button>
            <span class="dw-crumb__name">{{ domain?.name }}</span>
            <t-tag v-if="domain" size="small" :theme="domain.status === 'active' ? 'success' : 'default'" variant="light">
                {{ domain.status === 'active' ? t('kg.common.active') : t('kg.common.prepare') }}
            </t-tag>
            <t-tag v-if="!canEdit" theme="danger" variant="light" size="small">{{ t('kg.common.readonlyTip') }}</t-tag>
        </div>
        <div class="dw-headrow">
            <p class="dw-sub">{{ domain?.description }}</p>
            <div class="dw-actions">
                <t-button size="small" variant="outline" :disabled="!canEdit" @click="editVisible = true">{{ t('kg.domain.editInfo') }}</t-button>
                <t-button size="small" variant="outline" @click="openTTL">TTL</t-button>
            </div>
        </div>

        <t-tabs v-model="tab" class="dw-tabs">
            <!-- ① 概览 -->
            <t-tab-panel value="overview" :label="t('kg.dw.overview')">
                <div class="dw-grid">
                    <div class="dw-card" v-for="s in statTiles" :key="s.label">
                        <b>{{ s.value }}</b>
                        <span>{{ s.label }}</span>
                    </div>
                </div>
                <div class="dw-panel">
                    <div class="dw-panel__head">
                        <h4>{{ t('kg.dw.graphInfo') }}</h4>
                        <t-button size="small" variant="outline" @click="$emit('explore', domainId)">{{ t('kg.dw.enterExplore') }}</t-button>
                    </div>
                    <div class="dw-kv">
                        <span>{{ t('kg.engine.label') }}</span>
                        <code>{{ engineMode }}</code>
                        <span>{{ t('kg.engine.note') }}</span>
                    </div>
                </div>
                <div class="dw-panel">
                    <h4>{{ t('kg.dw.version') }}</h4>
                    <div class="dw-kv">
                        <b>{{ currentVersion || '—' }}</b>
                        <span>{{ pendingChanges.length }} {{ t('kg.dw.draftChanges') }}</span>
                    </div>
                </div>
            </t-tab-panel>

            <!-- ② 对象 -->
            <t-tab-panel value="objects" :label="`${t('kg.dw.objects')} (${stats?.objects ?? 0})`">
                <t-button size="small" class="dw-add" :disabled="!canEdit" @click="openObject()">＋ {{ t('kg.object.create') }}</t-button>
                <div class="dw-objgrid">
                    <div v-for="o in objects" :key="o.id" class="dw-obj" @click="openWorkbench(o.id)">
                        <div class="dw-obj__head">
                            <b>{{ o.name }}</b>
                            <t-tag size="small" :theme="o.status === 'published' ? 'success' : 'warning'" variant="light">
                                {{ o.status === 'published' ? t('kg.common.published') : t('kg.common.draft') }}
                            </t-tag>
                        </div>
                        <span class="dw-obj__desc">{{ o.description || o.alias }}</span>
                    </div>
                    <p v-if="!objects.length" class="dw-empty">{{ t('kg.common.empty') }}</p>
                </div>
            </t-tab-panel>

            <!-- ③ 关系 -->
            <t-tab-panel value="relations" :label="`${t('kg.dw.relations')} (${stats?.relations ?? 0})`">
                <t-button size="small" class="dw-add" :disabled="!canEdit" @click="openRel()">＋ {{ t('kg.rel.create') }}</t-button>
                <t-table row-key="id" size="small" :data="relations" :columns="relCols">
                    <template #flow="{ row }">
                        <span class="dw-flow">{{ objName(row.fromObjectId) }} → {{ objName(row.toObjectId) }}</span>
                    </template>
                    <template #op="{ row }">
                        <t-button variant="text" size="small" :disabled="!canEdit" @click="openRel(row)">{{ t('kg.common.edit') }}</t-button>
                        <t-popconfirm :content="t('kg.common.delete') + '?'" @confirm="removeRel(row)">
                            <t-button variant="text" theme="danger" size="small" :disabled="!canEdit">{{ t('kg.common.delete') }}</t-button>
                        </t-popconfirm>
                    </template>
                </t-table>
            </t-tab-panel>

            <!-- ④ 行动 -->
            <t-tab-panel value="actions" :label="`${t('kg.dw.actions')} (${stats?.actions ?? 0})`">
                <t-button size="small" class="dw-add" :disabled="!canEdit" @click="openAct()">＋ {{ t('kg.action.create') }}</t-button>
                <t-table row-key="id" size="small" :data="actions" :columns="actCols">
                    <template #op="{ row }">
                        <t-button variant="text" size="small" :disabled="!canEdit" @click="openAct(row)">{{ t('kg.common.edit') }}</t-button>
                        <t-popconfirm :content="t('kg.common.delete') + '?'" @confirm="removeAct(row)">
                            <t-button variant="text" theme="danger" size="small" :disabled="!canEdit">{{ t('kg.common.delete') }}</t-button>
                        </t-popconfirm>
                    </template>
                </t-table>
            </t-tab-panel>

            <!-- ⑤ 词表 -->
            <t-tab-panel value="vocab" :label="`${t('kg.dw.vocab')} (${stats?.vocabularies ?? 0})`">
                <t-button size="small" class="dw-add" :disabled="!canEdit" @click="openVocab()">＋ {{ t('kg.vocab.create') }}</t-button>
                <div v-for="v in vocabs" :key="v.vocabulary.id" class="dw-vocab">
                    <div class="dw-vocab__head">
                        <b>{{ v.vocabulary.name }}</b>
                        <code>{{ v.vocabulary.iri }}</code>
                        <span class="dw-vocab__meta">{{ t('kg.vocab.usedBy') }}: {{ (v.vocabulary.usedBy || []).join(', ') || '—' }}</span>
                        <t-button variant="text" size="small" :disabled="!canEdit" @click="addTermVisible = v.vocabulary.id">＋ {{ t('kg.vocab.addTerm') }}</t-button>
                        <t-popconfirm :content="t('kg.vocab.deleteWarn')" @confirm="removeVocab(v.vocabulary)">
                            <t-button variant="text" theme="danger" size="small" :disabled="!canEdit">{{ t('kg.common.delete') }}</t-button>
                        </t-popconfirm>
                    </div>
                    <div class="dw-vocab__terms">
                        <t-tag v-for="term in v.terms" :key="term.id" class="dw-term"
                            @click="canEdit && renameTerm(v.vocabulary.id, term)">
                            {{ term.label }}
                        </t-tag>
                        <span v-if="!v.terms.length" class="dw-empty">{{ t('kg.common.empty') }}</span>
                    </div>
                </div>
            </t-tab-panel>

            <!-- ⑥ 约束 -->
            <t-tab-panel value="shapes" :label="`${t('kg.dw.shapes')} (${stats?.shapes ?? 0})`">
                <div class="dw-actions dw-add">
                    <t-select v-model="qualityTier" size="small" style="width: 120px">
                        <t-option value="standard" label="standard" />
                        <t-option value="strict" label="strict" />
                    </t-select>
                    <t-button size="small" :disabled="!canEdit" @click="regen">{{ t('kg.shape.regen') }}</t-button>
                    <t-button size="small" :disabled="!canEdit" @click="validate">{{ t('kg.shape.validate') }}</t-button>
                </div>
                <t-table row-key="id" size="small" :data="shapes" :columns="shapeCols">
                    <template #target="{ row }">{{ objName(row.targetObjectId) }}</template>
                    <template #cons="{ row }">
                        <t-tag v-for="(c, i) in row.constraints" :key="i" size="small" variant="light" class="dw-cons-chip">
                            {{ c.type }}: {{ shortVal(c.value) }}
                        </t-tag>
                    </template>
                </t-table>
            </t-tab-panel>

            <!-- ⑦ 能力问题 -->
            <t-tab-panel value="cqs" :label="`${t('kg.dw.cqs')} (${stats?.competencyQuestions ?? 0})`">
                <t-button size="small" class="dw-add" :disabled="!canEdit" @click="openCQ()">＋ {{ t('kg.cq.create') }}</t-button>
                <div v-for="c in cqs" :key="c.id" class="dw-cq">
                    <t-tag size="small" :theme="cqTheme(c.status)">{{ cqLabel(c.status) }}</t-tag>
                    <t-tag size="small" variant="outline">{{ c.priority }}</t-tag>
                    <span class="dw-cq__q">{{ c.question }}</span>
                    <t-tag v-for="(h, i) in c.trace" :key="i" size="small" class="dw-trace">{{ h.kind }}:{{ h.name }}</t-tag>
                    <t-button variant="text" size="small" :disabled="!canEdit" @click="openCQ(c)">{{ t('kg.common.edit') }}</t-button>
                    <t-popconfirm :content="t('kg.common.delete') + '?'" @confirm="removeCQ(c)">
                        <t-button variant="text" theme="danger" size="small" :disabled="!canEdit">{{ t('kg.common.delete') }}</t-button>
                    </t-popconfirm>
                </div>
                <p v-if="!cqs.length" class="dw-empty">{{ t('kg.common.empty') }}</p>
            </t-tab-panel>

            <!-- ⑧ 版本 -->
            <t-tab-panel value="versions" :label="`${t('kg.dw.versions')} (${versions.length})`">
                <div class="dw-actions dw-add">
                    <t-button size="small" :disabled="!canPublish" @click="pubVisible = true">{{ t('kg.dw.publishWizard') }}</t-button>
                    <t-button size="small" variant="outline" :disabled="!canPublish" @click="impVisible = true">{{ t('kg.gov.importWiz') }}</t-button>
                    <t-button size="small" variant="outline" @click="doExport">{{ t('kg.gov.expPanel') }}</t-button>
                    <t-button size="small" variant="outline" :disabled="versions.length < 2" @click="cmpVisible = true">{{ t('kg.gov.compare') }}</t-button>
                </div>
                <h4 class="dw-sub">{{ t('kg.dw.draftChanges') }}</h4>
                <div v-for="c in pendingChanges" :key="c.id" class="dw-change">
                    <t-tag size="small" variant="light" :theme="c.origin === 'manual' ? 'default' : 'warning'">{{ c.origin }}</t-tag>
                    <t-tag size="small" variant="outline">{{ c.section }}</t-tag>
                    <span>{{ c.op }} · {{ c.description }}</span>
                </div>
                <p v-if="!pendingChanges.length" class="dw-empty">{{ t('kg.common.empty') }}</p>
                <h4 class="dw-sub">{{ t('kg.dw.history') }}</h4>
                <div v-for="v in versions" :key="v.id" class="dw-ver">
                    <t-tag size="small" :theme="verTheme(v.semverKind)" variant="light">{{ v.version }}</t-tag>
                    <t-tag v-if="v.kind === 'rollback'" size="small" variant="outline">rollback</t-tag>
                    <span class="dw-ver__note">{{ v.changelog }}</span>
                    <code>{{ v.contentHash }}</code>
                    <span class="dw-ver__meta">{{ v.publishedBy }} · {{ fmtTime(v.publishedAt) }}</span>
                    <t-button variant="text" size="small" :disabled="!canPublish" @click="rollback(v)">{{ t('kg.dw.rollbackTo') }}</t-button>
                </div>
                <p v-if="!versions.length" class="dw-empty">{{ t('kg.common.empty') }}</p>
            </t-tab-panel>

            <!-- ⑨ 权限 -->
            <t-tab-panel value="grants" :label="`${t('kg.dw.grants')} (${stats?.grants ?? 0})`">
                <t-button size="small" class="dw-add" :disabled="!isAdmin" @click="openGrant()">＋ {{ t('kg.dw.grantAdd') }}</t-button>
                <t-table row-key="id" size="small" :data="grants" :columns="grantCols">
                    <template #role="{ row }">
                        <t-select v-if="isAdmin" :value="row.role" size="small" style="width: 110px" @change="(v: string) => changeRole(row, v)">
                            <t-option value="owner" :label="t('kg.dw.owner')" />
                            <t-option value="editor" :label="t('kg.dw.editor')" />
                            <t-option value="viewer" :label="t('kg.dw.viewerRole')" />
                        </t-select>
                        <span v-else>{{ row.role }}</span>
                    </template>
                    <template #op="{ row }">
                        <t-popconfirm :content="t('kg.dw.remove') + '?'" @confirm="removeGrant(row)">
                            <t-button variant="text" theme="danger" size="small" :disabled="!isAdmin">{{ t('kg.dw.remove') }}</t-button>
                        </t-popconfirm>
                    </template>
                </t-table>
            </t-tab-panel>
        </t-tabs>

        <!-- 域信息编辑 -->
        <t-dialog v-model:visible="editVisible" :header="t('kg.domain.editInfo')" width="520px" @confirm="saveDomain">
            <t-form label-width="88px">
                <t-form-item :label="t('kg.common.name')"><t-input v-model="editForm.name" /></t-form-item>
                <t-form-item :label="t('kg.common.desc')"><t-textarea v-model="editForm.description" :autosize="{ minRows: 2 }" /></t-form-item>
                <t-form-item :label="t('kg.common.status')">
                    <t-select v-model="editForm.status">
                        <t-option value="active" :label="t('kg.common.active')" />
                        <t-option value="draft" :label="t('kg.common.prepare')" />
                    </t-select>
                </t-form-item>
                <t-form-item :label="t('kg.domain.audience')"><t-input v-model="editForm.audience" /></t-form-item>
                <t-form-item :label="t('kg.domain.owner')"><t-input v-model="editForm.ownerName" /></t-form-item>
            </t-form>
        </t-dialog>

        <!-- 对象编辑 -->
        <t-dialog v-model:visible="objVisible" :header="objForm.id ? t('kg.common.edit') : t('kg.object.create')" width="520px" @confirm="saveObject">
            <t-form label-width="88px">
                <t-form-item :label="t('kg.common.name')"><t-input v-model="objForm.name" /></t-form-item>
                <t-form-item :label="t('kg.object.alias')"><t-input v-model="objForm.alias" /></t-form-item>
                <t-form-item :label="t('kg.object.parent')">
                    <t-select v-model="objForm.parentId" clearable>
                        <t-option v-for="o in objects.filter((x) => x.id !== objForm.id)" :key="o.id" :value="o.id" :label="o.name" />
                    </t-select>
                </t-form-item>
                <t-form-item :label="t('kg.object.group')"><t-input v-model="objForm.group" /></t-form-item>
                <t-form-item :label="t('kg.common.desc')"><t-textarea v-model="objForm.description" :autosize="{ minRows: 2 }" /></t-form-item>
            </t-form>
        </t-dialog>

        <!-- 关系编辑 -->
        <t-dialog v-model:visible="relVisible" :header="t('kg.rel.create')" width="520px" @confirm="saveRel">
            <t-form label-width="88px">
                <t-form-item :label="t('kg.common.name')"><t-input v-model="relForm.name" /></t-form-item>
                <t-form-item :label="t('kg.rel.from')">
                    <t-select v-model="relForm.fromObjectId" :disabled="relLocked">
                        <t-option v-for="o in objects" :key="o.id" :value="o.id" :label="o.name" />
                    </t-select>
                </t-form-item>
                <t-form-item :label="t('kg.rel.to')">
                    <t-select v-model="relForm.toObjectId">
                        <t-option v-for="o in objects" :key="o.id" :value="o.id" :label="o.name" />
                    </t-select>
                </t-form-item>
                <t-form-item :label="t('kg.rel.card')">
                    <t-select v-model="relForm.cardinality">
                        <t-option v-for="x in ['1:1', '1:N', 'N:1', 'N:M']" :key="x" :value="x" :label="x" />
                    </t-select>
                </t-form-item>
                <t-form-item :label="t('kg.rel.via')">
                    <t-select v-model="relForm.viaType">
                        <t-option value="fk" label="外键" /><t-option value="junction" label="中间表" />
                        <t-option value="align" label="跨连接对齐" /><t-option value="api" label="API 方式调用" />
                        <t-option value="doc" label="文档知识" />
                    </t-select>
                </t-form-item>
                <t-form-item :label="t('kg.rel.viaNote')"><t-input v-model="relForm.viaNote" /></t-form-item>
                <t-form-item :label="t('kg.common.desc')"><t-textarea v-model="relForm.description" :autosize="{ minRows: 2 }" /></t-form-item>
            </t-form>
        </t-dialog>

        <!-- 行动编辑 -->
        <t-dialog v-model:visible="actVisible" :header="t('kg.action.create')" width="560px" @confirm="saveAct">
            <t-form label-width="88px">
                <t-form-item :label="t('kg.common.name')"><t-input v-model="actForm.name" /></t-form-item>
                <t-form-item :label="t('kg.action.target')">
                    <t-select v-model="actForm.targetObjectId" :disabled="actLocked" clearable>
                        <t-option v-for="o in objects" :key="o.id" :value="o.id" :label="o.name" />
                    </t-select>
                </t-form-item>
                <t-form-item :label="t('kg.action.risk')">
                    <t-select v-model="actForm.risk" @change="onRiskChange">
                        <t-option value="low" label="低" /><t-option value="mid" label="中" /><t-option value="high" label="高" />
                    </t-select>
                </t-form-item>
                <t-form-item :label="t('kg.action.approval')"><t-switch v-model="actForm.approvalRequired" :disabled="actForm.risk === 'high'" /></t-form-item>
                <t-form-item :label="t('kg.action.identity')"><t-input v-model="actForm.identity" /></t-form-item>
                <t-form-item :label="t('kg.common.desc')"><t-textarea v-model="actForm.description" :autosize="{ minRows: 2 }" /></t-form-item>
            </t-form>
        </t-dialog>

        <!-- 词表新建 -->
        <t-dialog v-model:visible="vocabVisible" :header="t('kg.vocab.create')" width="520px" @confirm="saveVocab">
            <t-form label-width="88px">
                <t-form-item :label="t('kg.common.name')"><t-input v-model="vocabForm.name" /></t-form-item>
                <t-form-item :label="t('kg.vocab.purpose')"><t-input v-model="vocabForm.purpose" /></t-form-item>
                <t-form-item :label="t('kg.vocab.initial')">
                    <t-textarea v-model="vocabForm.initialRaw" :autosize="{ minRows: 4 }" />
                    <span class="dw-hint">{{ (parsedInitial || []).length }} 个概念</span>
                </t-form-item>
            </t-form>
        </t-dialog>

        <!-- CQ 编辑 -->
        <t-dialog v-model:visible="cqVisible" :header="t('kg.cq.create')" width="520px" @confirm="saveCQ">
            <t-form label-width="88px">
                <t-form-item :label="t('kg.cq.create')"><t-textarea v-model="cqForm.question" :autosize="{ minRows: 2 }" /></t-form-item>
                <t-form-item :label="t('kg.cq.pri')">
                    <t-select v-model="cqForm.priority"><t-option value="P1" /><t-option value="P2" /><t-option value="P3" /></t-select>
                </t-form-item>
                <t-form-item :label="t('kg.cq.cat')">
                    <t-select v-model="cqForm.category">
                        <t-option value="aggregate" label="聚合" /><t-option value="relation" label="关联" />
                        <t-option value="metric" label="指标" /><t-option value="value" label="取值" />
                        <t-option value="temporal" label="时序" />
                    </t-select>
                </t-form-item>
                <t-form-item :label="t('kg.common.desc')"><t-input v-model="cqForm.note" /></t-form-item>
            </t-form>
        </t-dialog>

        <!-- 授权添加 -->
        <t-dialog v-model:visible="grantVisible" :header="t('kg.dw.grantAdd')" width="460px" @confirm="saveGrant">
            <t-form label-width="88px">
                <t-form-item :label="t('kg.dw.subjectType')">
                    <t-select v-model="grantForm.subjectType">
                        <t-option value="user" :label="t('kg.dw.user')" /><t-option value="group" :label="t('kg.dw.group')" />
                    </t-select>
                </t-form-item>
                <t-form-item :label="t('kg.dw.subject')"><t-input v-model="grantForm.subjectId" /></t-form-item>
                <t-form-item :label="t('kg.dw.role')">
                    <t-select v-model="grantForm.role">
                        <t-option value="owner" :label="t('kg.dw.owner')" /><t-option value="editor" :label="t('kg.dw.editor')" />
                        <t-option value="viewer" :label="t('kg.dw.viewerRole')" />
                    </t-select>
                </t-form-item>
            </t-form>
        </t-dialog>

        <!-- 发布向导 -->
        <!-- 版本对比弹层(v1.9) -->
        <t-dialog v-model:visible="cmpVisible" :header="t('kg.gov.compare')" width="640px" :footer="false">
            <div class="dw-cmpsel">
                <t-select v-model="cmpA" size="small" style="width: 180px" :placeholder="t('kg.gov.compareWith')">
                    <t-option v-for="v in versions" :key="v.id" :value="v.id" :label="v.version" />
                </t-select>
                <span>→</span>
                <t-select v-model="cmpB" size="small" style="width: 180px" :placeholder="versions[0]?.version || ''">
                    <t-option v-for="v in versions" :key="v.id" :value="v.id" :label="v.version" />
                </t-select>
            </div>
            <template v-if="cmpDiff">
                <div v-for="sec in (['objects','relations','attributes','actions'] as const)" :key="sec" class="dw-cmpsec">
                    <b>{{ t('kg.gov.objAdded') && sec }}</b>
                    <div class="dw-cmprow is-add" v-for="(x, i) in cmpDiff[sec].added" :key="`a${i}`">+ {{ x }}</div>
                    <div class="dw-cmprow is-del" v-for="(x, i) in cmpDiff[sec].removed" :key="`r${i}`">− {{ x }}</div>
                    <div class="dw-cmprow is-chg" v-for="(x, i) in cmpDiff[sec].changed" :key="`c${i}`">~ {{ x }}</div>
                </div>
            </template>
            <t-button size="small" variant="outline" :disabled="!cmpA || !cmpB || cmpA === cmpB" class="dw-cmprun" @click="runCompare">{{ t('kg.gov.compare') }}</t-button>
        </t-dialog>

        <!-- 导入五步向导:①选格式 ②粘贴/上传 ③解析预览 ④确认落草稿 ⑤结果 -->
        <t-dialog v-model:visible="impVisible" :header="t('kg.gov.importWiz')" width="620px"
            :confirm-btn="impStep === 4 ? { content: t('kg.common.confirm') } : null" :footer="impStep === 4"
            @confirm="doImport">
            <div v-if="impStep === 1" class="dw-impstep">
                <p class="dw-sub">① {{ t('kg.gov.importWiz') }} — {{ t('kg.gov.alignKind') }}</p>
                <t-radio-group v-model="impFormat">
                    <t-radio value="package">JSON {{ t('kg.gov.expPanel') }} 包</t-radio>
                    <t-radio value="ttl">TTL (Turtle)</t-radio>
                </t-radio-group>
            </div>
            <div v-else-if="impStep === 2" class="dw-impstep">
                <p class="dw-sub">② {{ t('kg.common.desc') }}</p>
                <t-textarea v-model="impContent" :autosize="{ minRows: 6 }" placeholder="JSON package 或 TTL 文档内容" />
                <input type="file" accept=".json,.ttl" class="dw-impfile" @change="onImportFile" />
            </div>
            <div v-else-if="impStep === 3" class="dw-impstep">
                <p class="dw-sub">③ {{ t('kg.gov.compare') }} / {{ t('kg.gov.suggest') }}</p>
                <template v-if="impPreview">
                    <p>对象 +{{ impPreview.objects.new }} / 跳过 {{ impPreview.objects.skipped }} · 属性 +{{ impPreview.attributes.new }} · 关系 +{{ impPreview.relations.new }} · 词表术语 +{{ impPreview.vocabTerms.new }} · CQ +{{ impPreview.cqs.new }}</p>
                    <p v-for="(n, i) in impPreview.notes" :key="i" class="dw-impnote">{{ n }}</p>
                </template>
                <p v-if="impError" class="dw-imperr">{{ impError }}</p>
            </div>
            <div v-else-if="impStep === 4" class="dw-impstep">
                <p class="dw-sub">④ {{ t('kg.common.confirm') }}</p>
                <p>{{ t('kg.ai.draftFrom') }}</p>
            </div>
            <div v-else-if="impStep === 5" class="dw-impstep">
                <p class="dw-sub">⑤ {{ t('kg.common.status') }}</p>
                <t-tag v-if="impDone" theme="success" variant="light">+{{ impDone.objects.new }} / {{ impDone.attributes.new }} / {{ impDone.relations.new }}</t-tag>
            </div>
            <div class="dw-impnav">
                <t-button size="small" variant="outline" :disabled="impStep <= 1" @click="impStep--">{{ t('kg.common.cancel') }}</t-button>
                <t-button v-if="impStep === 2" size="small" theme="primary" :disabled="!impContent.trim()" @click="runPreview">{{ t('kg.gov.compare') }}</t-button>
                <t-button v-else-if="impStep === 3" size="small" theme="primary" :disabled="!impPreview" @click="impStep = 4">{{ t('kg.common.confirm') }}</t-button>
                <t-button v-else-if="impStep < 5" size="small" theme="primary" :disabled="impStep === 4" @click="impStep++">{{ t('kg.common.confirm') }}</t-button>
                <t-button v-if="impStep === 5" size="small" @click="impVisible = false">{{ t('kg.common.save') }}</t-button>
            </div>
        </t-dialog>

        <t-dialog v-model:visible="pubVisible" :header="t('kg.dw.publishWizard')" width="560px" @confirm="publish">
            <p class="dw-hint">{{ t('kg.engine.note') }}</p>
            <t-textarea v-model="changelog" :placeholder="t('kg.dw.changeLog')" :autosize="{ minRows: 3 }" />
        </t-dialog>

        <!-- TTL 只读投影 -->
        <t-dialog v-model:visible="ttlVisible" header="SHACL / OWL Turtle" width="720px" :footer="false">
            <pre class="dw-ttl">{{ ttlText }}</pre>
        </t-dialog>

        <!-- 对象工作台(下钻) -->
        <ObjectWorkbench v-model:visible="wbVisible" :object-id="wbObjectId" :can-edit="canEdit"
            :object-names="objNames" @reload="reload"
            @create-relation="(fromId: string) => { openRel(undefined, fromId) }"
            @edit-relation="(r: Relation) => openRel(r)"
            @create-action="(targetId: string) => openAct(undefined, targetId)"
            @edit-action="(a: Action) => openAct(a)" />
    </div>
</template>

<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { MessagePlugin } from 'tdesign-vue-next'
import ObjectWorkbench from './ObjectWorkbench.vue'
import * as api from '../api'
import type { Action, Attribute, Change, CQ, DomainStats, Grant, OntObject, Relation, Shape, Version, VocabularyWithTerms } from '../api'

const props = defineProps<{ domainId: string; myRole: string; engineMode: string; initialTab?: string }>()
const emit = defineEmits<{ (e: 'back'): void; (e: 'explore', domainId: string): void; (e: 'reload'): void }>()
const { t } = useI18n()

const tab = ref(props.initialTab || 'overview')
const domain = ref<api.DomainView | null>(null)
const stats = ref<DomainStats | null>(null)
const objects = ref<OntObject[]>([])
const relations = ref<Relation[]>([])
const actions = ref<Action[]>([])
const vocabs = ref<VocabularyWithTerms[]>([])
const shapes = ref<Shape[]>([])
const cqs = ref<CQ[]>([])
const versions = ref<Version[]>([])
const grants = ref<Grant[]>([])
const pendingChanges = ref<Change[]>([])
const currentVersion = ref('')
const qualityTier = ref('strict')

const canEdit = computed(() => props.myRole === 'admin' || props.myRole === 'owner' || props.myRole === 'editor')
const canPublish = computed(() => canEdit.value)
const isAdmin = computed(() => props.myRole === 'admin' || props.myRole === 'owner')
const objNames = computed(() => {
    const m: Record<string, string> = {}
    objects.value.forEach((o) => (m[o.id] = o.name))
    return m
})
const objName = (id: string) => objNames.value[id] || id
const statTiles = computed(() => [
    { label: t('kg.dw.objects'), value: stats.value?.objects ?? 0 },
    { label: t('kg.dw.relations'), value: stats.value?.relations ?? 0 },
    { label: t('kg.dw.actions'), value: stats.value?.actions ?? 0 },
    { label: t('kg.dw.vocab'), value: stats.value?.vocabularies ?? 0 },
    { label: t('kg.dw.shapes'), value: stats.value?.shapes ?? 0 },
    { label: t('kg.dw.cqs'), value: stats.value?.competencyQuestions ?? 0 },
])

// ---- 编辑器状态 ----
const editVisible = ref(false)
const editForm = reactive({ name: '', description: '', status: 'draft', audience: '', ownerName: '' })
const objVisible = ref(false)
const objForm = reactive<Partial<OntObject>>({})
const wbVisible = ref(false)
const wbObjectId = ref('')
const relVisible = ref(false)
const relForm = reactive<Partial<Relation>>({})
const relLocked = ref(false)
const actVisible = ref(false)
const actForm = reactive<Partial<Action>>({})
const actLocked = ref(false)
const vocabVisible = ref(false)
const vocabForm = reactive({ name: '', purpose: '', initialRaw: '' })
const cqVisible = ref(false)
const cqForm = reactive<Partial<CQ>>({})
const grantVisible = ref(false)
const grantForm = reactive({ subjectType: 'user', subjectId: '', role: 'viewer' })
const pubVisible = ref(false)
// 版本对比 / 导入导出(批次收尾)
const cmpVisible = ref(false)
const cmpA = ref('')
const cmpB = ref('')
const cmpDiff = ref<api.VersionDiff | null>(null)
const impVisible = ref(false)
const impStep = ref(1)
const impFormat = ref('package')
const impContent = ref('')
const impPreview = ref<api.ImportPreview | null>(null)
const impError = ref('')
const impDone = ref<api.ImportPreview | null>(null)

async function runCompare() {
    cmpDiff.value = await api.compareVersions(cmpA.value, cmpB.value)
}

function doExport() {
    api.exportDomain(props.domainId)
}

async function onImportFile(e: Event) {
    const f = (e.target as HTMLInputElement).files?.[0]
    if (!f) return
    impContent.value = await f.text()
    if (f.name.toLowerCase().endsWith('.ttl')) impFormat.value = 'ttl'
}

async function runPreview() {
    impError.value = ''
    try {
        impPreview.value = await api.previewImport(props.domainId, impFormat.value, impContent.value)
        impStep.value = 3
    } catch (e: any) {
        impPreview.value = null
        impError.value = e?.message || String(e)
    }
}

async function doImport() {
    impDone.value = await api.applyImport(props.domainId, impFormat.value, impContent.value)
    impStep.value = 5
    await reload()
    emit('reload')
}
const changelog = ref('')
const ttlVisible = ref(false)
const ttlText = ref('')
const addTermVisible = ref('')

const parsedInitial = computed(() => api.parseTermList(vocabForm.initialRaw))

const relCols = [
    { colKey: 'name', title: () => t('kg.common.name'), width: 120 },
    { colKey: 'flow', title: `${t('kg.rel.from')}→${t('kg.rel.to')}`, cell: 'flow' },
    { colKey: 'cardinality', title: () => t('kg.rel.card'), width: 80 },
    { colKey: 'viaType', title: () => t('kg.rel.via'), width: 100 },
    { colKey: 'status', title: () => t('kg.common.status'), width: 90 },
    { colKey: 'op', title: () => t('kg.common.actions'), width: 140, cell: 'op' },
]
const actCols = [
    { colKey: 'name', title: () => t('kg.common.name'), width: 140 },
    { colKey: 'risk', title: () => t('kg.action.risk'), width: 70 },
    { colKey: 'approvalRequired', title: () => t('kg.action.approval'), width: 90, cell: (_h: unknown, { row }: any) => (row.approvalRequired ? '✓' : '') },
    { colKey: 'status', title: () => t('kg.common.status'), width: 90 },
    { colKey: 'op', title: () => t('kg.common.actions'), width: 140, cell: 'op' },
]
const shapeCols = [
    { colKey: 'target', title: () => t('kg.shape.target'), width: 130, cell: 'target' },
    { colKey: 'constraints', title: () => t('kg.shape.n'), cell: 'cons' },
]
const grantCols = [
    { colKey: 'subjectName', title: () => t('kg.dw.subject'), width: 140 },
    { colKey: 'subjectType', title: () => t('kg.dw.subjectType'), width: 90 },
    { colKey: 'role', title: () => t('kg.dw.role'), width: 130, cell: 'role' },
    { colKey: 'grantedBy', title: () => t('kg.dw.by'), width: 120 },
    { colKey: 'grantedAt', title: () => t('kg.dw.at'), width: 170, cell: (_h: unknown, { row }: any) => fmtTime(row.grantedAt) },
    { colKey: 'op', title: () => t('kg.common.actions'), width: 90, cell: 'op' },
]

async function reload() {
    if (!props.domainId) return
    const [d, st, objs, rels, acts, vb, sh, cqs_, vers, gr, chg] = await Promise.all([
        api.listDomains(), api.domainStats(props.domainId), api.listObjects(props.domainId),
        api.listRelations(props.domainId), api.listActions(props.domainId), api.listVocabularies(props.domainId),
        api.listShapes(props.domainId), api.listCQs(props.domainId), api.listVersions(),
        api.listGrants(props.domainId), api.listChanges({ status: 'pending' }),
    ])
    domain.value = (d || []).find((x) => x.id === props.domainId) || null
    stats.value = st
    objects.value = objs || []
    relations.value = rels || []
    actions.value = acts || []
    vocabs.value = vb || []
    shapes.value = sh || []
    cqs.value = cqs_ || []
    versions.value = vers || []
    grants.value = gr || []
    pendingChanges.value = (chg || []).filter((c) => !c.domainId || c.domainId === props.domainId)
    currentVersion.value = versions.value[0]?.version || ''
    Object.assign(editForm, {
        name: domain.value?.name || '', description: domain.value?.description || '',
        status: domain.value?.status || 'draft', audience: domain.value?.audience || '', ownerName: domain.value?.ownerName || '',
    })
}
watch(() => props.domainId, () => reload(), { immediate: true })

function fmtTime(v: string) {
    return v ? new Date(v).toLocaleString() : ''
}
function shortVal(v: unknown) {
    const s = JSON.stringify(v)
    return s.length > 40 ? s.slice(0, 40) + '…' : s
}
function cqLabel(s: string) {
    return s === 'ok' ? t('kg.cq.ok') : s === 'part' ? t('kg.cq.part') : t('kg.cq.no')
}
function cqTheme(s: string) {
    return s === 'ok' ? 'success' : s === 'part' ? 'warning' : 'danger'
}
function verTheme(k: string) {
    return k === 'major' ? 'danger' : k === 'minor' ? 'primary' : 'default'
}

// ---- 域信息 ----
async function saveDomain() {
    await api.updateDomain(props.domainId, editForm)
    editVisible.value = false
    await reload()
    emit('reload')
    MessagePlugin.success(t('kg.common.save'))
}

// ---- 对象 ----
function openObject(o?: OntObject) {
    Object.assign(objForm, o || { domainId: props.domainId, name: '', alias: '', parentId: '', group: '', description: '' })
    objVisible.value = true
}
async function saveObject() {
    if (objForm.id) await api.updateObject(objForm.id, objForm)
    else await api.createObject(objForm)
    objVisible.value = false
    await reload()
    MessagePlugin.success(t('kg.common.save'))
}
function openWorkbench(id: string) {
    wbObjectId.value = id
    wbVisible.value = true
}

// ---- 关系 ----
function openRel(r?: Relation, lockedFromId?: string) {
    relLocked.value = !r && !!lockedFromId
    Object.assign(relForm, r || { domainId: props.domainId, name: '', fromObjectId: lockedFromId || '', toObjectId: '', cardinality: 'N:1', viaType: 'fk', viaNote: '', description: '' })
    relVisible.value = true
}
async function saveRel() {
    if (relForm.fromObjectId === relForm.toObjectId) {
        MessagePlugin.warning(t('kg.rel.from') + ' = ' + t('kg.rel.to'))
        return
    }
    if (relForm.id) await api.updateRelation(relForm.id, relForm)
    else await api.createRelation(relForm)
    relVisible.value = false
    await reload()
    MessagePlugin.success(t('kg.common.save'))
}
async function removeRel(r: Relation) {
    await api.deleteRelation(r.id)
    await reload()
}

// ---- 行动 ----
function openAct(a?: Action, lockedTarget?: string) {
    actLocked.value = !a && !!lockedTarget
    Object.assign(actForm, a || { domainId: props.domainId, name: '', targetObjectId: lockedTarget || '', targetType: 'connection', risk: 'low', approvalRequired: false, identity: '', description: '' })
    actVisible.value = true
}
function onRiskChange(v: string) {
    if (v === 'high') actForm.approvalRequired = true // 高风险强制审批
}
async function saveAct() {
    if (actForm.id) await api.updateAction(actForm.id, actForm)
    else await api.createAction(actForm)
    actVisible.value = false
    await reload()
    MessagePlugin.success(t('kg.common.save'))
}
async function removeAct(a: Action) {
    await api.deleteAction(a.id)
    await reload()
}

// ---- 词表 ----
function openVocab() {
    Object.assign(vocabForm, { name: '', purpose: '', initialRaw: '' })
    vocabVisible.value = true
}
async function saveVocab() {
    await api.createVocabulary({ domainId: props.domainId, name: vocabForm.name, purpose: vocabForm.purpose, initial: parsedInitial.value || [] })
    vocabVisible.value = false
    await reload()
    MessagePlugin.success(t('kg.common.save'))
}
async function removeVocab(v: { id: string }) {
    await api.deleteVocabulary(v.id)
    await reload()
}
async function renameTerm(vocabId: string, term: { id: string; label: string }) {
    const name = window.prompt(t('kg.common.edit'), term.label)
    if (!name || name === term.label) return
    await api.updateTerm(term.id, name)
    await reload()
}
watch(addTermVisible, async (v) => {
    if (!v) return
    const label = window.prompt(t('kg.vocab.addTerm'))
    if (label) {
        await api.addTerm(v, label)
        await reload()
    }
    addTermVisible.value = ''
})

// ---- 约束 ----
async function regen() {
    await api.regenerateShapes(props.domainId, qualityTier.value)
    await reload()
    MessagePlugin.success(t('kg.shape.regen'))
}
async function validate() {
    const r = await api.validateDomain(props.domainId)
    ttlText.value = `${r.conforms ? '✓ ' + t('kg.shape.conforms') : '✗ ' + t('kg.shape.notConforms')}\n\n${r.message || ''}`
    ttlVisible.value = true
}
async function openTTL() {
    ttlText.value = await api.domainTTL(props.domainId)
    ttlVisible.value = true
}

// ---- CQ ----
function openCQ(c?: CQ) {
    Object.assign(cqForm, c || { domainId: props.domainId, question: '', priority: 'P2', category: 'aggregate', note: '' })
    cqVisible.value = true
}
async function saveCQ() {
    if (cqForm.id) await api.updateCQ(cqForm.id, cqForm)
    else await api.createCQ(cqForm)
    cqVisible.value = false
    await reload()
    MessagePlugin.success(t('kg.common.save'))
}
async function removeCQ(c: CQ) {
    await api.deleteCQ(c.id)
    await reload()
}

// ---- 授权 ----
function openGrant() {
    Object.assign(grantForm, { subjectType: 'user', subjectId: '', role: 'viewer' })
    grantVisible.value = true
}
async function saveGrant() {
    await api.createGrant(props.domainId, { ...grantForm, subjectName: grantForm.subjectId } as never)
    grantVisible.value = false
    await reload()
}
async function changeRole(g: Grant, role: string) {
    await api.updateGrant(g.id, role)
    await reload()
}
async function removeGrant(g: Grant) {
    await api.deleteGrant(g.id)
    await reload()
}

// ---- 版本 ----
async function publish() {
    try {
        const r = await api.publishVersion(changelog.value)
        pubVisible.value = false
        changelog.value = ''
        MessagePlugin.success(t('kg.dw.publishOK', { v: r.version }))
    } catch (e: unknown) {
        const payload = (e as { response?: { data?: { blockers?: unknown[] } } })?.response?.data
        if (payload?.blockers) MessagePlugin.warning(t('kg.dw.publishBlocked'))
        else throw e
    }
    await reload()
}
async function rollback(v: Version) {
    const r = await api.rollbackVersion(v.id)
    MessagePlugin.success(t('kg.dw.rollbackOK', { v: r.version }))
    await reload()
}
</script>

<style lang="less" scoped>
.dw-crumb {
    display: flex;
    align-items: center;
    gap: 8px;
}

.dw-crumb__name {
    font-size: var(--app-text-lg, 18px);
    font-weight: 600;
}

.dw-headrow {
    display: flex;
    align-items: center;
    justify-content: space-between;
    margin: 6px 0 12px;
}

.dw-sub {
    color: var(--td-text-color-secondary);
    font-size: 13px;
    margin: 0;
}

.dw-actions {
    display: flex;
    gap: 8px;
    align-items: center;
}

.dw-tabs {
    margin-top: 4px;
}

.dw-add {
    margin-bottom: 10px;
}

.dw-grid {
    display: grid;
    grid-template-columns: repeat(6, 1fr);
    gap: 10px;
    margin-bottom: 16px;
}

.dw-card {
    background: var(--td-bg-color-container);
    border: 1px solid var(--td-component-stroke);
    border-radius: 8px;
    padding: 12px;
    display: flex;
    flex-direction: column;
    gap: 4px;

    b {
        font-size: var(--app-text-2xl, 24px);
    }

    span {
        color: var(--td-text-color-secondary);
        font-size: 12px;
    }
}

.dw-panel {
    border: 1px solid var(--td-component-stroke);
    border-radius: 8px;
    padding: 12px;
    margin-bottom: 12px;

    h4 {
        margin: 0 0 8px;
        font-size: 13px;
    }

    &__head {
        display: flex;
        align-items: center;
        justify-content: space-between;
        margin-bottom: 8px;

        h4 {
            margin: 0;
        }
    }
}

.dw-kv {
    display: flex;
    gap: 10px;
    align-items: center;
    font-size: 13px;
    color: var(--td-text-color-secondary);

    b {
        font-size: var(--app-text-base, 15px);
        color: var(--td-text-color-primary);
    }

    code {
        background: var(--td-bg-color-secondarycontainer, #f3f3f3);
        padding: 1px 6px;
        border-radius: 4px;
    }
}

.dw-objgrid {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(220px, 1fr));
    gap: 10px;
}

.dw-obj {
    border: 1px solid var(--td-component-stroke);
    border-radius: 8px;
    padding: 12px;
    cursor: pointer;
    display: flex;
    flex-direction: column;
    gap: 6px;

    &:hover {
        border-color: color-mix(in srgb, var(--td-brand-color) 40%, var(--td-component-stroke));
    }

    &__head {
        display: flex;
        align-items: center;
        justify-content: space-between;
    }

    &__desc {
        color: var(--td-text-color-secondary);
        font-size: 12px;
        min-height: 18px;
    }
}

.dw-flow {
    font-family: ui-monospace, monospace;
    font-size: 12px;
}

.dw-empty {
    color: var(--td-text-color-secondary);
    font-size: 12px;
}

.dw-vocab {
    border: 1px solid var(--td-component-stroke);
    border-radius: 8px;
    padding: 10px 12px;
    margin-bottom: 10px;

    &__head {
        display: flex;
        align-items: center;
        gap: 8px;
        margin-bottom: 8px;

        code {
            font-size: 11px;
            color: var(--td-text-color-secondary);
        }
    }

    &__meta {
        color: var(--td-text-color-secondary);
        font-size: 12px;
        flex: 1;
        overflow: hidden;
        text-overflow: ellipsis;
    }

    &__terms {
        display: flex;
        flex-wrap: wrap;
        gap: 6px;
    }
}

.dw-term {
    cursor: pointer;
}

.dw-cons-chip {
    margin-right: 4px;
}

.dw-cq {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 6px 0;
    border-bottom: 1px solid var(--td-component-stroke);
    font-size: 13px;

    &__q {
        flex: 1;
    }
}

.dw-trace {
    background: color-mix(in srgb, var(--app-accent-purple) 10%, transparent);
    color: var(--app-accent-purple);
}

.dw-change {
    display: flex;
    align-items: center;
    gap: 8px;
    font-size: 13px;
    padding: 4px 0;
}

.dw-ver {
    display: flex;
    align-items: center;
    gap: 8px;
    font-size: 13px;
    padding: 6px 0;
    border-bottom: 1px solid var(--td-component-stroke);

    &__note {
        flex: 1;
        overflow: hidden;
        text-overflow: ellipsis;
        white-space: nowrap;
    }

    &__meta {
        color: var(--td-text-color-secondary);
        font-size: 12px;
    }

    code {
        font-size: 11px;
        color: var(--td-text-color-secondary);
    }
}

.dw-hint {
    color: var(--td-text-color-secondary);
    font-size: 12px;
}

.dw-ttl {
    max-height: 480px;
    overflow: auto;
    font-size: 12px;
    background: var(--td-bg-color-secondarycontainer, #f6f6f6);
    padding: 12px;
    border-radius: 8px;
    white-space: pre-wrap;
}
</style>
