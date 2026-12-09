<template>
    <div class="dw">
        <!-- 壳层:面包屑 + 工作台头 + 只读提示 + chip 页签(v1.15 renderDomView) -->
        <div class="dw-crumb">
            <span class="dw-crumb__link" @click="$emit('back')">← {{ t('kg.domain.back') }}</span>
            <span class="dw-crumb__sep">/</span>
            <b>{{ domain?.name }}</b>
            <t-tag v-if="domain" size="small" :theme="domain.status === 'active' ? 'success' : 'warning'" variant="light">
                {{ domain.status === 'active' ? t('kg.common.active') : t('kg.common.prepare') }}
            </t-tag>
            <t-tag size="small" :theme="isDomainAdmin ? 'primary' : 'warning'" variant="light">{{ myRoleLabel }}</t-tag>
        </div>
        <div class="dw-head">
            <div>
                <div class="dw-title">{{ domain?.name }} · {{ t('kg.dw.workbench') }}</div>
                <div class="dw-sub">{{ domain?.description }}</div>
            </div>
            <div class="dw-actions">
                <t-button v-if="canManageDomainSettings" size="small" variant="outline" @click="editVisible = true">{{ t('kg.domain.editInfo') }}</t-button>
                <t-button v-if="canPublish" size="small" theme="primary" @click="openPub">{{ t('kg.dw.publish') }}</t-button>
            </div>
        </div>
        <div v-if="isViewer" class="dw-rotip">
            <svg viewBox="0 0 16 16" width="13" height="13" fill="none" stroke="currentColor" stroke-width="1.3">
                <path d="M1.5 8s2.6-4.5 6.5-4.5S14.5 8 14.5 8 11.9 12.5 8 12.5 1.5 8 1.5 8Z" /><circle cx="8" cy="8" r="2" />
            </svg>
            {{ t('kg.dw.roTip') }}
        </div>
        <div class="dw-chiprow">
            <button v-for="ct in tabChips" :key="ct.key" class="dw-chip" :class="{ on: tab === ct.key }" @click="tab = ct.key">
                {{ ct.label }}<span v-if="ct.n !== null" class="dw-chip__n">{{ ct.n }}</span>
            </button>
        </div>

        <div class="dw-body">
            <!-- ① 概览(v1.16 dwOverviewHTML:域信息/要素概览/图谱信息/访问摘要/版本与草稿) -->
            <template v-if="tab === 'overview'">
                <div class="dw-panel">
                    <div class="dw-panel__hd"><div class="dw-panel__title">{{ t('kg.dw.domainInfo') }}</div></div>
                    <div class="dw-panel__bd">
                        <div class="dw-kvrow"><span class="k">{{ t('kg.common.desc') }}</span><span class="v">{{ domain?.description || '—' }}</span></div>
                        <div class="dw-kvrow"><span class="k">{{ t('kg.domain.audience') }}</span><span class="v">{{ domain?.audience || '—' }}（{{ t('kg.dw.deliverNote') }}）</span></div>
                        <div class="dw-kvrow"><span class="k">{{ t('kg.domain.owner') }}</span><span class="v">{{ domain?.ownerName || '—' }}</span></div>
                        <div class="dw-kvrow"><span class="k">域 IRI</span><span class="v"><code class="dw-iri">{{ domain?.iri }}</code> · {{ t('kg.dw.iriNote') }}</span></div>
                    </div>
                </div>
                <div class="dw-panel">
                    <div class="dw-panel__hd">
                        <div class="dw-panel__title">{{ t('kg.dw.elemOverview') }}</div>
                        <span class="dw-panel__hint">{{ t('kg.dw.elemHint') }}</span>
                    </div>
                    <div class="dw-panel__bd">
                        <div class="dw-gwstats">
                            <div v-for="s in statTiles" :key="s.tab" class="dw-gwstat is-link" @click="tab = s.tab">
                                <b>{{ s.value }}</b>
                                <div class="dw-gwstat__label">{{ s.label }}</div>
                            </div>
                        </div>
                    </div>
                </div>
                <div class="dw-panel">
                    <div class="dw-panel__hd">
                        <div class="dw-panel__title">{{ t('kg.dw.graphInfo') }}</div>
                        <t-button variant="text" size="small" @click="$emit('explore', domainId)">{{ t('kg.dw.enterExplore') }} →</t-button>
                    </div>
                    <div class="dw-panel__bd">
                        <template v-if="graph && graph.nodes.length">
                            <div class="dw-gwstats">
                                <div class="dw-gwstat"><b>{{ graph.nodes.length }}</b><div class="dw-gwstat__label">{{ t('kg.dw.objects') }}</div></div>
                                <div class="dw-gwstat"><b>{{ graph.edges.length }}</b><div class="dw-gwstat__label">{{ t('kg.dw.relations') }}</div></div>
                                <div class="dw-gwstat"><b>{{ attrTotal }}</b><div class="dw-gwstat__label">{{ t('kg.gx.attrs') }}</div></div>
                                <div class="dw-gwstat"><b>{{ bindTotal }}</b><div class="dw-gwstat__label">{{ t('kg.gx.bound') }}</div></div>
                                <div class="dw-gwstat"><b>+{{ growth7 }}</b><div class="dw-gwstat__label">{{ t('kg.dw.growth7') }}</div></div>
                            </div>
                            <div class="dw-dist">
                                <div v-for="nd in graphDist" :key="nd.id" class="dw-dist__row">
                                    <span class="dw-dist__name">{{ nd.name }}</span>
                                    <span class="dw-dist__bar"><i :style="{ width: nd.pct + '%' }" /></span>
                                    <span class="dw-dist__num">{{ nd.attrCount }}</span>
                                </div>
                            </div>
                            <p class="dw-hint">{{ t('kg.dw.giFoot') }}</p>
                        </template>
                        <p v-else class="dw-hint">{{ t('kg.dw.giEmpty') }}</p>
                    </div>
                </div>
                <!-- 健康分五维 + 待办问题（原独立抽屉并入,2026-11-19 测评 F2;能力报告明细不上概览页,2026-11-23） -->
                <div class="dw-panel">
                    <div class="dw-panel__hd">
                        <div class="dw-panel__title">{{ t('kg.hl.title') }}</div>
                    </div>
                    <div class="dw-panel__bd">
                        <p class="dw-hint">{{ t('kg.hl.tip') }}</p>
                        <div v-for="d in healthDims" :key="d.key" class="dw-hbar">
                            <span class="dw-hbar__label">{{ d.label }}</span>
                            <span class="dw-hbar__track"><i :style="{ width: d.score + '%', background: d.ok ? 'var(--td-success-color)' : 'var(--td-warning-color)' }" /></span>
                            <span class="dw-hbar__num">{{ d.score }}</span>
                        </div>
                        <h4 class="dw-sectitle">{{ t('kg.hl.issues') }}</h4>
                        <div v-for="(it, i) in healthIssues" :key="i" class="dw-rowitem">
                            <i class="dw-dot" :class="it.sev === 'critical' ? 'is-red' : 'is-warn'" />
                            <span class="dw-rowitem__t">{{ it.msg }}</span>
                            <t-button variant="text" size="small" @click="goIssue(it.tab)">{{ t('kg.hl.fix') }}</t-button>
                        </div>
                        <p v-if="!healthIssues.length" class="dw-empty">{{ t('kg.common.empty') }}</p>
                        <p class="dw-hint" style="margin-top: 12px">{{ t('kg.hl.foot') }}</p>
                    </div>
                </div>
                <div class="dw-cols2">
                    <div class="dw-panel">
                        <div class="dw-panel__hd">
                            <div class="dw-panel__title">{{ t('kg.dw.accessSummary') }}</div>
                            <t-button variant="text" size="small" @click="tab = 'grants'">{{ t('kg.dw.grantTabLink') }}</t-button>
                        </div>
                        <div class="dw-panel__bd">
                            <div class="dw-roletags">
                                <t-tag size="small" theme="primary" variant="light">{{ t('kg.dw.owner') }} {{ grantCounts.owner }}</t-tag>
                                <t-tag size="small" theme="warning" variant="light">{{ t('kg.dw.editor') }} {{ grantCounts.editor }}</t-tag>
                                <t-tag size="small" theme="success" variant="light">{{ t('kg.dw.viewerRole') }} {{ grantCounts.viewer }}</t-tag>
                            </div>
                            <p class="dw-hint">{{ t('kg.dw.grantDerive') }}</p>
                        </div>
                    </div>
                    <div class="dw-panel">
                        <div class="dw-panel__hd">
                            <div class="dw-panel__title">{{ t('kg.dw.verDraft') }}</div>
                            <t-button variant="text" size="small" @click="tab = 'versions'">{{ t('kg.dw.verTabLink') }}</t-button>
                        </div>
                        <div class="dw-panel__bd">
                            <div class="dw-rowitem">
                                <t-tag size="small" theme="success" variant="light">{{ t('kg.dw.currentPub') }} {{ currentVersion || '—' }}</t-tag>
                                <span class="dw-rowitem__t">{{ t('kg.dw.fullSnap') }}</span>
                                <t-tag v-if="currentVersion" size="small" :theme="projection?.status === 'synced' ? 'success' : 'warning'" variant="light">{{ projectionLabel }}</t-tag>
                            </div>
                            <div class="dw-rowitem">
                                <t-tag size="small" theme="warning" variant="light">{{ t('kg.dw.draftChanges') }} {{ pendingChanges.length }} {{ t('kg.dw.items') }}</t-tag>
                                <span class="dw-rowitem__t">{{ t('kg.dw.draftNote') }}</span>
                            </div>
                        </div>
                    </div>
                </div>
            </template>

            <!-- ② 对象(panel-hd:域内对象 + 枢纽说明 + 新建/从连接选对象;点卡片内联下钻) -->
            <template v-else-if="tab === 'objects'">
                <!-- 内联子视图(原型 dwObjView=detail):子面包屑 + 对象工作台 -->
                <template v-if="wbObjectId">
                    <div class="dw-subcrumb">
                        <span class="dw-crumb__link" @click="wbObjectId = ''">← {{ t('kg.dw.objInDomain') }}（{{ objects.length }}）</span>
                        <span class="dw-crumb__sep">/</span>
                        <b>{{ objNames[wbObjectId] }}</b>
                        <t-tag v-if="selObj" size="small" :theme="selObj.status === 'published' ? 'success' : 'warning'" variant="light">
                            {{ selObj.status === 'published' ? t('kg.common.published') : t('kg.common.draft') }}
                        </t-tag>
                    </div>
                    <ObjectWorkbench :key="wbObjectId" :object-id="wbObjectId" :can-edit="canEdit" :versions="versions"
                        :object-names="objNames" :domain-name="domain?.name || ''" :refresh-key="objRefresh"
                        @reload="reload" @edit="editSelected" @deleted="wbObjectId = ''"
                        @goto-tab="switchFromObj"
                        @create-relation="(fromId: string) => openRel(undefined, fromId)"
                        @edit-relation="(r: Relation) => openRel(r)"
                        @delete-relation="(r: Relation) => removeRel(r)"
                        @create-action="(targetId: string) => openAct(undefined, targetId)"
                        @edit-action="(a: Action) => openAct(a)" />
                </template>
                <div v-else class="dw-panel">
                    <div class="dw-panel__hd">
                        <div class="dw-panel__title">{{ t('kg.dw.objects') }} <span class="dw-pill">{{ objects.length }}</span></div>
                        <span class="dw-panel__hint">{{ t('kg.dw.objHint') }}</span>
                        <t-button v-if="canEdit" size="small" variant="outline" @click="openFromConn">{{ t('kg.obj.fromConn') }}</t-button>
                        <t-button v-if="canEdit" size="small" theme="primary" @click="openObject()">＋ {{ t('kg.object.create') }}</t-button>
                    </div>
                    <div class="dw-panel__bd">
                        <div class="dw-objgrid">
                            <div v-for="o in objects" :key="o.id" class="dw-obj" @click="openWorkbench(o.id)">
                                <div class="dw-obj__head">
                                    <b>{{ o.name }}</b>
                                    <div style="margin-left: auto; display: flex; gap: 4px; align-items: center;">
                                        <t-tag v-if="objSourceTypes[o.id]" size="small" theme="primary" variant="light">
                                            {{ objSourceTypes[o.id] }}
                                        </t-tag>
                                        <t-tag size="small" :theme="o.status === 'published' ? 'success' : 'warning'" variant="light">
                                            {{ o.status === 'published' ? t('kg.common.published') : t('kg.common.draft') }}
                                        </t-tag>
                                    </div>
                                </div>
                                <div class="dw-obj__counts">
                                    {{ attrCounts[o.id] ?? 0 }} {{ t('kg.gx.attrs') }} · {{ relCountOf(o.id) }} {{ t('kg.dw.relations') }} · {{ actCountOf(o.id) }} {{ t('kg.dw.actions') }}
                                </div>
                            </div>
                            <p v-if="!objects.length" class="dw-empty">{{ t('kg.common.empty') }}</p>
                        </div>
                    </div>
                </div>
            </template>

            <!-- ③ 关系 -->
            <template v-else-if="tab === 'relations'">
                <div class="dw-panel">
                    <div class="dw-panel__hd">
                        <div class="dw-panel__title">{{ t('kg.dw.relations') }} <span class="dw-pill">{{ relations.length }}</span></div>
                        <t-button v-if="canEdit" size="small" theme="primary" @click="openRel()">＋ {{ t('kg.rel.create') }}</t-button>
                    </div>
                    <div class="dw-panel__bd">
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
                    </div>
                </div>
            </template>

            <!-- ④ 行动 -->
            <template v-else-if="tab === 'actions'">
                <div class="dw-panel">
                    <div class="dw-panel__hd">
                        <div class="dw-panel__title">{{ t('kg.dw.actions') }} <span class="dw-pill">{{ actions.length }}</span></div>
                        <t-button v-if="canEdit" size="small" theme="primary" @click="openAct()">＋ {{ t('kg.action.create') }}</t-button>
                    </div>
                    <div class="dw-panel__bd">
                        <t-table row-key="id" size="small" :data="actions" :columns="actCols">
                            <template #op="{ row }">
                                <t-button variant="text" size="small" :disabled="!canEdit" @click="openAct(row)">{{ t('kg.common.edit') }}</t-button>
                                <t-popconfirm :content="t('kg.common.delete') + '?'" @confirm="removeAct(row)">
                                    <t-button variant="text" theme="danger" size="small" :disabled="!canEdit">{{ t('kg.common.delete') }}</t-button>
                                </t-popconfirm>
                            </template>
                        </t-table>
                    </div>
                </div>
            </template>

            <!-- ⑤ 词表 -->
            <template v-else-if="tab === 'vocab'">
                <div class="dw-panel">
                    <div class="dw-panel__hd">
                        <div class="dw-panel__title">{{ t('kg.dw.vocab') }} <span class="dw-pill">{{ vocabs.length }}</span></div>
                        <t-button v-if="canEdit" size="small" theme="primary" @click="openVocab()">＋ {{ t('kg.vocab.create') }}</t-button>
                    </div>
                    <div class="dw-panel__bd">
                        <div class="dw-vocab-grid">
                            <div v-for="v in vocabs" :key="v.vocabulary.id" class="dw-panel dw-vocab">
                                <div class="dw-panel__hd">
                                    <div class="dw-panel__title">
                                        {{ v.vocabulary.name }}
                                        <span class="dw-pill">{{ v.terms.length }}</span>
                                    </div>
                                    <div class="dw-actions">
                                        <t-button variant="text" size="small" :disabled="!canEdit" @click="openVocabImport(v)">导入</t-button>
                                        <t-button variant="text" size="small" :disabled="!canEdit" @click="openTermAdd(v)">{{ t('kg.vocab.addTerm') }}</t-button>
                                        <t-button variant="text" size="small" theme="danger" :disabled="!canEdit" @click="removeVocab({ id: v.vocabulary.id })">{{ t('kg.common.delete') }}</t-button>
                                    </div>
                                </div>
                                <div class="dw-panel__bd">
                                    <div class="dw-kvrow"><span class="dw-kvrow__k">Scheme IRI</span><code class="dw-vocab__iri">{{ v.vocabulary.iri }}</code></div>
                                    <div class="dw-kvrow"><span class="dw-kvrow__k">{{ t('kg.vocab.usedBy') }}</span><span class="dw-kvrow__v">{{ (v.vocabulary.usedBy || []).join(' · ') || '—' }}</span></div>
                                    <div class="dw-sectitle">{{ t('kg.vocab.tree') }}（{{ v.terms.length }}）</div>
                                    <div class="vocab-tree">
                                        <div class="vocab-root">
                                            <t-icon name="book" style="color: var(--td-brand-color, #0052d9)" />
                                            {{ v.vocabulary.name }}
                                        </div>
                                        <div v-for="(term, ti) in v.terms" :key="term.id" class="vocab-node"
                                            :title="canEdit ? t('kg.vocab.nodeAria', { label: term.label }) : ''"
                                            :aria-label="canEdit ? t('kg.vocab.nodeAria', { label: term.label }) : undefined"
                                            :role="canEdit ? 'button' : undefined" :tabindex="canEdit ? 0 : undefined"
                                            @click="canEdit && openTermEdit(v, term)"
                                            @keydown.enter.prevent="canEdit && openTermEdit(v, term)"
                                            @keydown.space.prevent="canEdit && openTermEdit(v, term)">
                                            <span class="vn-pref">{{ (v.vocabulary.iri.split(':').pop() || '') }}:{{ ti + 1 }}</span>
                                            {{ term.label }}
                                        </div>
                                        <p v-if="!v.terms.length" class="dw-hint" style="margin: 4px 0 0">{{ t('kg.vocab.treeEmpty') }}</p>
                                    </div>
                                </div>
                            </div>
                        </div>
                        <p v-if="!vocabs.length" class="dw-empty">{{ t('kg.vocab.none') }}</p>
                    </div>
                </div>
            </template>

            <!-- ⑥ 约束 -->        <!-- ⑥ 约束 -->
            <template v-else-if="tab === 'shapes'">
                <div class="dw-panel">
                    <div class="dw-panel__hd">
                        <div class="dw-panel__title">{{ t('kg.dw.shapes') }} <span class="dw-pill">{{ shapes.length }}</span></div>
                        <div class="dw-actions">
                            <t-select v-model="qualityTier" size="small" style="width: 110px">
                                <t-option value="standard" label="standard" />
                                <t-option value="strict" label="strict" />
                            </t-select>
                            <t-button size="small" variant="outline" :disabled="!canEdit" @click="regen">{{ t('kg.shape.regen') }}</t-button>
                            <t-button size="small" variant="outline" @click="validate">{{ t('kg.shape.validate') }}</t-button>
                            <t-button size="small" variant="outline" @click="openTTL">{{ t('kg.shape.ttl') }}</t-button>
                        </div>
                    </div>
                    <div class="dw-panel__bd">
                        <t-table row-key="id" size="small" :data="shapes" :columns="shapeCols">
                            <template #target="{ row }">{{ objName(row.targetObjectId) }}</template>
                            <template #cons="{ row }">
                                <t-tag v-for="(c, i) in row.constraints" :key="i" size="small" variant="light" class="dw-cons-chip">
                                    {{ c.type }}: {{ shortVal(c.value) }}
                                </t-tag>
                            </template>
                        </t-table>
                    </div>
                </div>
            </template>

            <!-- ⑦ 能力问题 -->
            <template v-else-if="tab === 'cqs'">
                <div class="dw-panel">
                    <div class="dw-panel__hd">
                        <div class="dw-panel__title">{{ t('kg.dw.cqs') }} <span class="dw-pill">{{ cqs.length }}</span></div>
                        <t-button v-if="canEdit" size="small" variant="outline" :loading="cqGenBusy" @click="generateVerifications">{{ t('kg.cq.genBtn') }}</t-button>
                        <t-button v-if="canEdit" size="small" theme="primary" @click="openCQ()">＋ {{ t('kg.cq.create') }}</t-button>
                    </div>
                    <div class="dw-panel__bd">
                        <p class="dw-hint">{{ t('kg.dw.cqHint') }}</p>
                        <t-alert v-if="cqGenReport" :theme="cqGenReport.verified > 0 ? 'success' : 'warning'" class="dw-cqgen__report">
                            <template #message>
                                {{ t('kg.cq.genReport', { total: cqGenReport.total, ok: cqGenReport.verified, bad: cqGenReport.doublePass, mismatch: cqGenReport.dataMismatch, err: cqGenReport.generatorError + cqGenReport.sourceError + cqGenReport.rejectedSpec, rate: Math.round(cqGenReport.captureRate * 100) }) }}
                                <span v-if="cqGenRemaining > 0"> · {{ t('kg.cq.genRemaining', { n: cqGenRemaining }) }}</span>
                            </template>
                        </t-alert>
                        <div v-for="c in cqs" :key="c.id" class="dw-cq">
                            <span><t-tag size="small" :theme="cqTheme(c.status)" :title="t('kg.c1.coverage')">{{ cqLabel(c.status) }}</t-tag></span>
                            <CQEvidence :cq="c" :can-edit="canEdit" :readiness="cqReadiness(c.id)" :refresh-key="capabilityRefresh" @verified="refreshCapabilities" />
                            <t-tag size="small" variant="outline">{{ c.priority }}</t-tag>
                            <span class="dw-cq__q">{{ c.question }}</span>
                            <t-tag v-for="(h, i) in c.trace" :key="i" size="small" class="dw-trace">{{ h.kind }}:{{ h.name }}</t-tag>
                                                        <t-button variant="text" size="small" @click="openSemSuggest(c)">{{ t('kg.inst.semAdopt') }}</t-button>
<t-button variant="text" size="small" :disabled="!canEdit" @click="openCQ(c)">{{ t('kg.common.edit') }}</t-button>
                            <t-popconfirm :content="t('kg.common.delete') + '?'" @confirm="removeCQ(c)">
                                <t-button variant="text" theme="danger" size="small" :disabled="!canEdit">{{ t('kg.common.delete') }}</t-button>
                            </t-popconfirm>
                        </div>
                        <p v-if="!cqs.length" class="dw-empty">{{ t('kg.common.empty') }}</p>
                    </div>
                </div>
            </template>

            <!-- ⑧ 版本 -->
            <template v-else-if="tab === 'versions'">
                <p class="dw-hint">{{ t('kg.dw.verTip') }}</p>
                <div v-if="currentVersion" class="dw-verhead">
                    <t-tag size="small" theme="success" variant="light">{{ t('kg.dw.currentPub') }} {{ currentVersion }}</t-tag>
                    <t-tag size="small" :theme="projection?.status === 'synced' ? 'success' : 'warning'" variant="light">{{ projectionLabel }}</t-tag>
                    <t-button v-if="canRetryProjection" size="small" variant="outline" :loading="projectionRetrying" @click="retryProjection">{{ t('kg.dw.projectionRetry') }}</t-button>
                    <span v-if="projectionMeta" class="dw-verhead__meta" aria-live="polite">{{ projectionMeta }}</span>
                    <span class="dw-verhead__meta">{{ versions[0]?.publishedBy }} · {{ fmtTime(versions[0]?.publishedAt) }} · {{ t('kg.dw.pubSnap') }} <code>{{ versions[0]?.contentHash }}</code> · {{ t('kg.dw.pubImmutableShort') }}</span>
                </div>
                <div class="dw-actions" style="margin-bottom: 12px">
                    <t-button size="small" :disabled="!canPublish" @click="openPub">{{ t('kg.dw.publishWizard') }}</t-button>
                    <t-button size="small" variant="outline" :disabled="!canPublish" @click="impVisible = true">{{ t('kg.gov.importWiz') }}</t-button>
                    <t-button size="small" variant="outline" @click="doExport">{{ t('kg.gov.expPanel') }}</t-button>
                    <t-button size="small" variant="outline" :disabled="versions.length < 2" @click="cmpVisible = true">{{ t('kg.gov.compare') }}</t-button>
                </div>
                <div class="dw-panel">
                    <div class="dw-panel__hd">
                        <div class="dw-panel__title">{{ t('kg.dw.draftChanges') }} <span class="dw-pill">{{ pendingChanges.length }}</span></div>
                        <span class="dw-panel__hint">{{ t('kg.dw.draftNote') }}</span>
                    </div>
                    <div class="dw-panel__bd">
                        <div v-for="c in manualChanges" :key="c.id" class="dw-change">
                            <t-tag size="small" variant="outline">{{ c.section }}</t-tag>
                            <t-tag size="small" variant="light" theme="warning">{{ c.op }}</t-tag>
                            <span>{{ c.description }}</span>
                            <span class="dw-ver__meta">{{ t('kg.dw.srcManual') }}</span>
                        </div>
                        <template v-if="extractChanges.length">
                            <h4 class="dw-sectitle">{{ t('kg.dw.extractPool') }}</h4>
                            <div v-for="c in extractChanges" :key="c.id" class="dw-change">
                                <t-tag size="small" variant="light" theme="primary">✨ {{ t('kg.dw.extractTag') }}</t-tag>
                                <t-tag size="small" variant="outline">{{ c.section }}</t-tag>
                                <span>{{ c.description }}</span>
                                <span class="dw-ver__meta">{{ t('kg.dw.srcExtract') }}</span>
                            </div>
                        </template>
                        <p v-if="!pendingChanges.length" class="dw-empty">{{ t('kg.common.empty') }}</p>
                    </div>
                </div>
                <div class="dw-panel">
                    <div class="dw-panel__hd">
                        <div class="dw-panel__title">{{ t('kg.dw.history') }} <span class="dw-pill">{{ versions.length }}</span></div>
                        <t-button v-if="versions.length >= 2" variant="text" size="small" @click="cmpVisible = true">{{ t('kg.gov.compare') }}</t-button>
                    </div>
                    <div class="dw-panel__bd">
                        <div v-for="(v, vi) in versions" :key="v.id" class="dw-ver">
                            <t-tag size="small" :theme="verTheme(v.semverKind)" variant="light">{{ v.version }}</t-tag>
                            <t-tag v-if="v.kind === 'rollback'" size="small" variant="outline">rollback</t-tag>
                            <span class="dw-ver__note">{{ v.changelog }}</span>
                            <code>{{ v.contentHash }}</code>
                            <span class="dw-ver__meta">{{ v.publishedBy }} · {{ fmtTime(v.publishedAt) }}</span>
                            <span v-if="vi === 0" class="dw-ver__meta">{{ t('kg.dw.currentPub') }}</span>
                            <t-button v-else variant="text" size="small" :disabled="!canPublish" @click="rollback(v)">{{ t('kg.dw.rollbackTo') }}</t-button>
                            <t-button v-if="vi !== 0" variant="text" size="small" @click="downloadSnap(v)">{{ t('kg.dw.download') }}</t-button>
                        </div>
                        <p v-if="!versions.length" class="dw-empty">{{ t('kg.common.empty') }}</p>
                    </div>
                </div>
            </template>

            <!-- ⑨ 权限 -->
            <template v-else-if="tab === 'grants'">
                <div class="dw-panel">
                    <div class="dw-panel__hd">
                        <div class="dw-panel__title">{{ t('kg.dw.grants') }} <span class="dw-pill">{{ grants.length }}</span></div>
                        <t-button v-if="canManageDomainSettings" size="small" theme="primary" @click="openGrant()">＋ {{ t('kg.dw.grantAdd') }}</t-button>
                    </div>
                    <div class="dw-panel__bd">
                        <p class="dw-hint">{{ t('kg.dw.grantTip') }}</p>
                        <t-table row-key="id" size="small" :data="grants" :columns="grantCols">
                            <template #role="{ row }">
                                <t-select v-if="canManageDomainSettings && row.subjectType !== 'group'" :value="row.role" size="small" style="width: 110px" @change="(v: string) => changeRole(row, v)">
                                    <t-option value="owner" :label="t('kg.dw.owner')" />
                                    <t-option value="editor" :label="t('kg.dw.editor')" />
                                    <t-option value="viewer" :label="t('kg.dw.viewerRole')" />
                                </t-select>
                                <span v-else>{{ row.role }}</span>
                            </template>
                            <template #op="{ row }">
                                <t-popconfirm :content="t('kg.dw.remove') + '?'" @confirm="removeGrant(row)">
                                    <t-button variant="text" theme="danger" size="small" :disabled="!canManageDomainSettings">{{ t('kg.dw.remove') }}</t-button>
                                </t-popconfirm>
                            </template>
                        </t-table>
                        <div class="dw-pmm">
                            <PermissionMatrix :grants="grantsForMatrix" :can-edit="false" />
                        </div>
                    </div>
                </div>
            </template>
            <template v-else-if="tab === 'skill'">
                <div class="dw-panel">
                    <div class="dw-panel__hd">
                        <div class="dw-panel__title">{{ t('kg.dw.skillTab') }}</div>
                        <div>
                            <t-button v-if="canEdit" size="small" theme="primary" @click="skillEdit">{{ t('kg.dw.skillEdit') }}</t-button>
                            <t-button v-if="canEdit" size="small" variant="outline" style="margin-left: 6px" :loading="skillRegening" @click="skillRegen">{{ t('kg.dw.skillRegen') }}</t-button>
                            <t-button size="small" variant="outline" style="margin-left: 6px" @click="exportOntology">{{ t('kg.dw.exportOntology') }}</t-button>
                        </div>
                    </div>
                    <div class="dw-panel__bd">
                        <p class="dw-hint">{{ t('kg.dw.skillTip') }}</p>
                        <pre v-if="!skillEditing" class="dw-skilldoc">{{ skillContent || t('kg.common.empty') }}</pre>
                        <template v-else>
                            <t-textarea v-model="skillDraft" :autosize="{ minRows: 16, maxRows: 30 }" class="dw-skilldoc-edit" />
                            <div style="margin-top: 10px">
                                <t-button size="small" theme="primary" :loading="skillSaving" @click="skillSave">{{ t('kg.common.save') }}</t-button>
                                <t-button size="small" variant="outline" style="margin-left: 8px" @click="skillEditing = false">{{ t('kg.common.cancel') }}</t-button>
                            </div>
                        </template>
                    </div>
                </div>
            </template>
        </div>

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
        <!-- 语义追溯建议(§5.5):问句 → 本体要素,采纳并入追溯链 -->
        <t-dialog v-model:visible="semDlgVisible" :header="t('kg.inst.semAdopt')" width="560px" :footer="false">
            <p class="dw-hint">{{ semCq?.question }}</p>
            <div v-for="s in semSuggestions" :key="s.type + s.id" class="dw-rowitem">
                <t-tag size="small" theme="primary" variant="light">{{ semKindLabel(s.type) }}</t-tag>
                <span class="dw-rowitem__t">{{ s.name }}</span>
                <span class="dw-hint">{{ s.text }}</span>
                <span class="dw-hint">{{ t('kg.inst.semScore') }} {{ s.score.toFixed(2) }}</span>
                <t-button variant="text" size="small" :disabled="semAdoptedSet.has(semKey(s))" @click="adoptSem(s)">
                    {{ semAdoptedSet.has(semKey(s)) ? t('kg.inst.semAdopted') : t('kg.inst.semAdopt') }}
                </t-button>
            </div>
            <p v-if="!semSuggestions.length" class="dw-hint">{{ t('kg.inst.semEmpty') }}</p>
            <div style="display: flex; justify-content: flex-end; margin-top: 10px">
                <t-button size="small" theme="primary" :disabled="!semPending.length" :loading="semSaving" @click="saveSemTrace">
                    {{ t('kg.inst.semSave') }}（{{ semPending.length }}）
                </t-button>
            </div>
        </t-dialog>


        <!-- 对象编辑 -->
        <t-dialog v-model:visible="objVisible" :header="objForm.id ? t('kg.common.edit') : t('kg.object.create')" width="520px" @confirm="saveObject">
            <t-form label-width="88px">
                <t-form-item name="name" :label="t('kg.common.name')"><t-input v-model="objForm.name" /></t-form-item>
                <t-form-item name="alias" :label="t('kg.object.alias')"><t-input v-model="objForm.alias" /></t-form-item>
                <t-form-item name="parentId" :label="t('kg.object.parent')">
                    <t-select v-model="objForm.parentId" clearable>
                        <t-option v-for="o in objects.filter((x) => x.id !== objForm.id)" :key="o.id" :value="o.id" :label="o.name" />
                    </t-select>
                </t-form-item>
                <t-form-item name="group" :label="t('kg.object.group')"><t-input v-model="objForm.group" /></t-form-item>
                <t-form-item name="description" :label="t('kg.common.desc')"><t-textarea v-model="objForm.description" :autosize="{ minRows: 2 }" /></t-form-item>
            </t-form>
        </t-dialog>

        <!-- 从连接选对象(勾选表 → 预览零写入 → 携带 planHash 应用,草稿) -->
        <t-dialog v-model:visible="fromConnVisible" :header="t('kg.obj.fromConn')" width="680px"
            :confirm-btn="fromConnConfirm"
            @confirm="confirmFromConn">
            <p class="dw-hint">{{ t('kg.obj.fromConnTip') }}</p>
            <t-form label-width="88px">
                <t-form-item :label="t('kg.picker.conn')">
                    <t-select v-model="fromConnId" :disabled="fromConnLoading || fromConnBusy" @change="pickedTables = []">
                        <t-option v-for="c in pickerConnsAll" :key="c.id" :value="c.id" :label="`${c.name}（${c.kind}）`" />
                    </t-select>
                </t-form-item>
            </t-form>
            <template v-if="fromConn">
                <p class="dw-hint">{{ t('kg.obj.pickTables', { n: fromConn.structure?.length ?? 0 }) }}</p>
                <t-alert v-if="fromConn.kind === 'file'" theme="warning" :message="t('kg.obj.fileConnHint')" />
                <t-checkbox-group v-model="pickedTables">
                    <div class="dw-tablerows">
                        <label v-for="tb in fromConnTables" :key="tb.key" class="dw-tablerow">
                            <t-checkbox :value="tb.key" :disabled="tb.disabled || fromConnBusy">{{ tb.label }}</t-checkbox>
                            <span class="dw-tablerow__meta">{{ tb.table.columns?.length ?? 0 }} {{ t('kg.gx.attrs') }}<template v-if="tb.reason"> — {{ t('kg.c1.reasons.' + tb.reason) }}</template></span>
                        </label>
                    </div>
                    <p v-if="!fromConn.structure?.length" class="dw-empty">{{ t('kg.obj.noStructure') }}</p>
                </t-checkbox-group>
            </template>
            <template v-if="fromConnStep === 'preview' && fromConnPlan">
                <t-divider />
                <p class="dw-hint">{{ t('kg.obj.auto.previewTitle') }}</p>
                <div class="dw-autoplan">
                    <t-tag size="small" theme="primary" variant="light">{{ t('kg.obj.auto.objects', { n: fromConnPlan.counts.objectsNew }) }}</t-tag>
                    <t-tag size="small" theme="primary" variant="light">{{ t('kg.obj.auto.attributes', { n: fromConnPlan.counts.attributesNew }) }}</t-tag>
                    <t-tag size="small" theme="success" variant="light">{{ t('kg.obj.auto.relations', { n: fromConnPlan.counts.relationsNew }) }}</t-tag>
                    <t-tag v-if="fromConnPlan.counts.objectsExisting" size="small" variant="light">{{ t('kg.obj.auto.existing', { n: fromConnPlan.counts.objectsExisting }) }}</t-tag>
                    <t-tag v-if="fromConnPlan.counts.blockers" size="small" theme="danger" variant="light">{{ t('kg.obj.auto.blockers', { n: fromConnPlan.counts.blockers }) }}</t-tag>
                    <t-tag v-if="fromConnPlan.counts.warnings" size="small" theme="warning" variant="light">{{ t('kg.obj.auto.warnings', { n: fromConnPlan.counts.warnings }) }}</t-tag>
                </div>
                <ul v-if="fromConnPreviewObjects.length" class="dw-autoplan__list">
                    <li v-for="obj in fromConnPreviewObjects" :key="obj.table + obj.name">
                        {{ obj.name }} <span class="dw-autoplan__meta">{{ obj.table }} · {{ obj.attributes.length }} {{ t('kg.gx.attrs') }} · {{ t('kg.obj.auto.' + (obj.action === 'existing' ? 'objectExisting' : 'objectNew')) }}</span>
                    </li>
                </ul>
                <ul v-if="fromConnPlan.relations?.length" class="dw-autoplan__list">
                    <li v-for="rel in (fromConnPlan.relations || [])" :key="rel.name">
                        {{ rel.name }}：{{ rel.fromObject }} → {{ rel.toObject }} <code>{{ rel.viaNote }}</code>
                    </li>
                </ul>
                <template v-if="(fromConnPlan.candidates || []).length">
                    <p class="dw-hint">{{ t('kg.obj.auto.candidatesTitle') }}</p>
                    <t-checkbox-group v-model="pickedCandidates">
                        <div v-for="c in fromConnPlan.candidates" :key="c.sourceTable + '.' + c.sourceColumn" class="dw-autoplan__cand">
                            <t-checkbox :value="c.sourceTable + '.' + c.sourceColumn">{{ c.fromObject }} → {{ c.toObject }}<template v-if="c.sourceColumnNote">（{{ c.sourceColumnNote }}）</template></t-checkbox>
                            <code>{{ c.sourceTable }}.{{ c.sourceColumn }} → {{ c.targetTable }}.{{ c.targetColumn }}</code>
                            <span class="dw-autoplan__meta">{{ c.reason }}</span>
                        </div>
                    </t-checkbox-group>
                    <t-button size="small" variant="outline" :disabled="!pickedCandidates.length || fromConnBusy" @click="adoptCandidates">
                        {{ t('kg.obj.auto.adoptCandidates') }}
                    </t-button>
                </template>
                <t-alert v-if="fromConnPreviewIssues.length" theme="warning" :message="t('kg.obj.auto.issues')">
                    <ul class="dw-autoplan__issues">
                        <li v-for="issue in fromConnPreviewIssues" :key="issue.level + issue.code + issue.table + issue.column">
                            {{ issue.message }}
                        </li>
                    </ul>
                </t-alert>
                <p v-if="(fromConnPlan.issues || []).length > fromConnPreviewIssues.length" class="dw-hint">
                    {{ t('kg.obj.auto.moreIssues', { n: (fromConnPlan.issues || []).length - fromConnPreviewIssues.length }) }}
                </p>
            </template>
            <p v-if="fromConnError" class="dw-autoplan__error">{{ fromConnError }}</p>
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
                        <t-option value="inferred" label="命名推断（仅导航）" />
                    </t-select>
                </t-form-item>
                <t-form-item :label="t('kg.rel.viaNote')"><t-input v-model="relForm.viaNote" /></t-form-item>
                <t-form-item :label="t('kg.common.desc')"><t-textarea v-model="relForm.description" :autosize="{ minRows: 2 }" /></t-form-item>
            </t-form>
        </t-dialog>

        <!-- 行动编辑(批次A 契约升级:基本信息/执行绑定/输入参数/前置条件/安全边界);内容区限高滚动,确认按钮任何视口都可见 -->
        <t-dialog v-model:visible="actVisible" :header="actForm.id ? t('kg.common.edit') + ' · ' + actForm.name : t('kg.action.create')" width="680px" @confirm="saveAct">
          <div class="act-editor">
            <div class="dw-sectitle">{{ t('kg.action.sectBase') }}</div>
            <t-form label-width="88px">
                <t-form-item :label="t('kg.common.name')"><t-input v-model="actForm.name" /></t-form-item>
                <t-form-item :label="t('kg.action.target')">
                    <t-select v-model="actForm.targetObjectId" :disabled="actLocked" clearable @change="onActTargetChange">
                        <t-option v-for="o in objects" :key="o.id" :value="o.id" :label="o.name" />
                    </t-select>
                </t-form-item>
                <t-form-item :label="t('kg.common.desc')"><t-textarea v-model="actForm.description" :autosize="{ minRows: 2 }" /></t-form-item>
            </t-form>
            <div class="dw-sectitle">{{ t('kg.action.sectBinding') }}</div>
            <t-form label-width="88px">
                <t-form-item :label="t('kg.action.binding')">
                    <t-select v-model="actForm.binding">
                        <t-option value="rules" :label="t('kg.action.bindingRules')" />
                        <t-option value="api" :label="t('kg.action.bindingAPI')" />
                        <t-option value="mcp" :label="t('kg.action.bindingMCP')" />
                    </t-select>
                </t-form-item>
                <template v-if="actForm.binding === 'api'">
                    <t-form-item :label="t('kg.action.bindSource')">
                        <t-radio-group v-model="bindCfg.source">
                            <t-radio value="inline">{{ t('kg.action.bindInline') }}</t-radio>
                            <t-radio value="connection">{{ t('kg.action.bindRef') }}</t-radio>
                        </t-radio-group>
                    </t-form-item>
                    <template v-if="bindCfg.source === 'connection'">
                        <t-form-item :label="t('kg.action.bindApiConn')">
                            <t-select v-model="bindCfg.connectionId" clearable>
                                <t-option v-for="cn in apiConns" :key="cn.id" :value="cn.id" :label="cn.name" />
                            </t-select>
                        </t-form-item>
                        <p v-if="!apiConns.length" class="dw-hint">{{ t('kg.action.bindApiConnNone') }}</p>
                        <p class="dw-hint">{{ t('kg.action.bindRefHint') }}</p>
                    </template>
                    <template v-else>
                        <t-form-item label="URL"><t-input v-model="bindCfg.url" placeholder="https://api.example.com/v1/orders/{id}/cancel" /></t-form-item>
                        <t-form-item :label="t('kg.action.bindMethod')">
                            <t-select v-model="bindCfg.method">
                                <t-option value="POST" label="POST" /><t-option value="PATCH" label="PATCH" />
                                <t-option value="PUT" label="PUT" /><t-option value="GET" label="GET" />
                            </t-select>
                        </t-form-item>
                        <t-form-item :label="t('kg.conn.authType')">
                            <t-select v-model="bindCfg.authType">
                                <t-option value="none" :label="t('kg.conn.authNone')" />
                                <t-option value="apikey" :label="t('kg.conn.authApikey')" />
                                <t-option value="bearer" :label="t('kg.conn.authBearer')" />
                                <t-option value="basic" :label="t('kg.conn.authBasic')" />
                                <t-option value="oauth2" :label="t('kg.conn.authOauth2')" />
                                <t-option value="sig" :label="t('kg.conn.authSig')" />
                            </t-select>
                        </t-form-item>
                        <template v-if="bindCfg.authType === 'apikey'">
                            <t-form-item :label="t('kg.conn.authIn')">
                                <t-select v-model="bindCfg.authData!.in"><t-option value="header" :label="t('kg.conn.authHeader')" /><t-option value="query" :label="t('kg.conn.authQuery')" /></t-select>
                            </t-form-item>
                            <t-form-item :label="t('kg.conn.authParam')"><t-input v-model="bindCfg.authData!.param" /></t-form-item>
                            <t-form-item :label="t('kg.conn.authKey')"><t-input v-model="bindCfg.authData!.key" type="password" /></t-form-item>
                        </template>
                        <template v-else-if="bindCfg.authType === 'bearer'">
                            <t-form-item :label="t('kg.conn.authToken')"><t-input v-model="bindCfg.authData!.token" type="password" /></t-form-item>
                            <t-form-item :label="t('kg.conn.authPrefix')"><t-input v-model="bindCfg.authData!.prefix" placeholder="Bearer" /></t-form-item>
                        </template>
                        <template v-else-if="bindCfg.authType === 'basic'">
                            <t-form-item :label="t('kg.conn.authUser')"><t-input v-model="bindCfg.authData!.username" /></t-form-item>
                            <t-form-item :label="t('kg.conn.authPass')"><t-input v-model="bindCfg.authData!.password" type="password" /></t-form-item>
                        </template>
                        <template v-else-if="bindCfg.authType === 'oauth2'">
                            <t-form-item :label="t('kg.conn.authURL')"><t-input v-model="bindCfg.authData!.tokenUrl" /></t-form-item>
                            <t-form-item :label="t('kg.conn.authClient')"><t-input v-model="bindCfg.authData!.clientId" /></t-form-item>
                            <t-form-item :label="t('kg.conn.authSecret')"><t-input v-model="bindCfg.authData!.secret" type="password" /></t-form-item>
                            <t-form-item :label="t('kg.conn.authScope')"><t-input v-model="bindCfg.authData!.scope" /></t-form-item>
                        </template>
                        <template v-else-if="bindCfg.authType === 'sig'">
                            <t-form-item :label="t('kg.conn.authAk')"><t-input v-model="bindCfg.authData!.accessKey" /></t-form-item>
                            <t-form-item :label="t('kg.conn.authSk')"><t-input v-model="bindCfg.authData!.secretKey" type="password" /></t-form-item>
                            <t-form-item :label="t('kg.conn.authSign')"><t-input v-model="bindCfg.authData!.signHeader" /></t-form-item>
                        </template>
                        <p v-if="bindCfg.authType && bindCfg.authType !== 'none'" class="dw-hint">{{ t('kg.action.bindNoEcho') }}</p>
                    </template>
                </template>
                <template v-else-if="actForm.binding === 'mcp'">
                    <t-form-item :label="t('kg.action.bindMcpService')">
                        <t-select v-model="bindCfg.serviceId" clearable>
                            <t-option v-for="sv in mcpSvcs" :key="sv.id" :value="sv.id" :label="`${sv.name}（${sv.transport_type}）`" />
                        </t-select>
                    </t-form-item>
                    <t-form-item :label="t('kg.action.bindMcpTool')">
                        <div class="act-toolrow">
                            <t-input v-model="bindCfg.toolName" class="act-flex" placeholder="send_member_care" />
                            <t-button size="small" variant="outline" :disabled="!bindCfg.serviceId || mcpLoading" @click="discoverMcpTools">{{ t('kg.action.bindMcpDiscover') }}</t-button>
                        </div>
                    </t-form-item>
                    <template v-if="mcpTools.length">
                        <t-form-item :label="t('kg.action.bindMcpTool')">
                            <t-select :value="bindCfg.toolName" @change="(v: string) => bindCfg.toolName = v" clearable>
                                <t-option v-for="tl in mcpTools" :key="tl.name" :value="tl.name" :label="tl.name" />
                            </t-select>
                        </t-form-item>
                        <t-form-item :label="''">
                            <t-button size="small" variant="outline" :disabled="!bindCfg.toolName" @click="prefillFromTool(mcpTools.find((x) => x.name === bindCfg.toolName)!)">
                                {{ t('kg.action.bindMcpPrefill') }}
                            </t-button>
                        </t-form-item>
                    </template>
                    <p v-if="mcpMsg" class="dw-hint">{{ mcpMsg }}</p>
                    <p class="dw-hint">{{ t('kg.action.bindMcpToolHint') }}</p>
                </template>
            </t-form>
            <p v-if="actForm.binding === 'rules'" class="dw-hint">{{ t('kg.action.bindingHint') }}</p>
            <div class="dw-sectitle">
                {{ t('kg.action.sectParams') }} <span class="dw-pill">{{ actParams.length }}</span>
                <t-button variant="text" size="small" theme="primary" @click="addActParam">{{ t('kg.action.paramAdd') }}</t-button>
            </div>
            <p v-if="!actParams.length" class="dw-empty">{{ t('kg.action.paramNone') }}</p>
            <div v-for="(p, i) in actParams" :key="'p' + i" class="act-param">
                <div class="act-row">
                    <t-input v-model="p.name" class="act-w110" :placeholder="t('kg.action.paramName')" />
                    <t-input v-model="p.label" class="act-w110" :placeholder="t('kg.action.paramLabel')" />
                    <t-select v-model="p.type" class="act-w110">
                        <t-option value="string" label="文本" /><t-option value="number" label="数字" />
                        <t-option value="boolean" label="布尔" /><t-option value="date" label="日期" />
                        <t-option value="enum" label="枚举" /><t-option value="objectRef" label="对象引用" />
                    </t-select>
                    <t-checkbox v-model="p.required">{{ t('kg.action.paramRequired') }}</t-checkbox>
                    <t-button variant="text" theme="danger" size="small" @click="actParams.splice(i, 1)">✕</t-button>
                </div>
                <div v-if="p.type === 'enum'" class="act-row act-row--sub">
                    <t-select v-model="p.vocabId" class="act-w180" clearable :placeholder="t('kg.action.paramVocab')">
                        <t-option v-for="v in vocabs" :key="v.vocabulary.id" :value="v.vocabulary.id" :label="v.vocabulary.name" />
                    </t-select>
                    <t-input v-model="p.enumRaw" class="act-flex" :placeholder="t('kg.action.paramEnumVals')" />
                </div>
                <div v-else-if="p.type === 'number'" class="act-row act-row--sub">
                    <t-input-number v-model="p.min" class="act-w140" theme="column" :placeholder="t('kg.action.paramMin')" />
                    <t-input-number v-model="p.max" class="act-w140" theme="column" :placeholder="t('kg.action.paramMax')" />
                    <t-input v-model="p.defaultValue" class="act-flex" :placeholder="t('kg.action.paramDefault')" />
                </div>
                <div class="act-row act-row--sub">
                    <t-input v-model="p.desc" class="act-flex" :placeholder="t('kg.action.paramDesc')" />
                </div>
            </div>
            <div class="dw-sectitle">
                {{ t('kg.action.sectConds') }} <span class="dw-pill">{{ actConds.length }}</span>
                <t-button variant="text" size="small" theme="primary" :disabled="!actForm.targetObjectId" @click="addActCond">{{ t('kg.action.condAdd') }}</t-button>
            </div>
            <p v-if="!actForm.targetObjectId" class="dw-hint">{{ t('kg.action.pickTargetFirst') }}</p>
            <p v-else-if="!actConds.length" class="dw-empty">{{ t('kg.action.condNone') }}</p>
            <div v-for="(c, i) in actConds" :key="'c' + i" class="act-row">
                <t-select v-model="c.propertyId" class="act-w150" :placeholder="t('kg.action.condAttr')" @change="onCondAttr(c)">
                    <t-option v-for="at in targetAttrs" :key="at.id" :value="at.id" :label="at.name" />
                </t-select>
                <t-select v-model="c.op" class="act-w110">
                    <t-option value="eq" :label="t('kg.action.opEq')" /><t-option value="ne" :label="t('kg.action.opNe')" />
                    <t-option value="gt" :label="t('kg.action.opGt')" /><t-option value="lt" :label="t('kg.action.opLt')" />
                    <t-option value="notEmpty" :label="t('kg.action.opNotEmpty')" />
                </t-select>
                <t-input v-if="c.op !== 'notEmpty'" v-model="c.value" class="act-flex" :placeholder="t('kg.action.condValue')" />
                <span v-else class="act-flex" />
                <t-button variant="text" theme="danger" size="small" @click="actConds.splice(i, 1)">✕</t-button>
            </div>
            <template v-if="actForm.binding === 'rules'">
                <div class="dw-sectitle">{{ t('kg.action.rulesConfig') }}</div>
                <t-form label-width="88px">
                    <t-form-item :label="t('kg.action.bindApiConn')">
                        <t-select v-model="bindCfg.connectionId" clearable @change="onRulesConnChange">
                            <t-option v-for="cn in dbConns" :key="cn.id" :value="cn.id" :label="cn.name" />
                        </t-select>
                    </t-form-item>
                    <t-form-item :label="t('kg.action.rulesTable')">
                        <t-select v-model="bindCfg.table" clearable>
                            <t-option v-for="t2 in rulesTables" :key="t2" :value="t2" :label="t2" />
                        </t-select>
                    </t-form-item>
                </t-form>
                <div class="dw-sectitle">{{ t('kg.action.rulesEffects') }} <span class="dw-pill">{{ (bindCfg.effects || []).length }}</span>
                    <t-button variant="text" size="small" theme="primary" @click="addRuleEffect">{{ t('kg.action.ruleAdd') }}</t-button>
                </div>
                <p v-if="!(bindCfg.effects || []).length" class="dw-empty">{{ t('kg.action.ruleNone') }}</p>
                <div v-for="(e2, i) in bindCfg.effects" :key="'e' + i" class="act-row">
                    <t-select v-model="e2.column" class="act-w150" :placeholder="t('kg.action.ruleColumn')">
                        <t-option v-for="c in rulesColumns" :key="c" :value="c" :label="c" />
                    </t-select>
                    <span class="act-arrow">=</span>
                    <t-select v-model="e2.param" class="act-w150" :placeholder="t('kg.action.ruleParam')">
                        <t-option v-for="pp in paramNames" :key="pp" :value="pp" :label="pp" />
                    </t-select>
                    <t-button variant="text" theme="danger" size="small" @click="bindCfg.effects!.splice(i, 1)">✕</t-button>
                </div>
                <div class="dw-sectitle">{{ t('kg.action.rulesWhere') }} <span class="dw-pill">{{ (bindCfg.where || []).length }}</span>
                    <t-button variant="text" size="small" theme="primary" @click="addRuleWhere">{{ t('kg.action.ruleAdd') }}</t-button>
                </div>
                <p v-if="!(bindCfg.where || []).length" class="dw-empty">{{ t('kg.action.ruleWhereNone') }}</p>
                <div v-for="(w2, i) in bindCfg.where" :key="'w' + i" class="act-row">
                    <t-select v-model="w2.column" class="act-w150" :placeholder="t('kg.action.ruleColumn')">
                        <t-option v-for="c in rulesColumns" :key="c" :value="c" :label="c" />
                    </t-select>
                    <span class="act-arrow">=</span>
                    <t-select v-model="w2.param" class="act-w150" :placeholder="t('kg.action.ruleParam')">
                        <t-option v-for="pp in paramNames" :key="pp" :value="pp" :label="pp" />
                    </t-select>
                    <t-button variant="text" theme="danger" size="small" @click="bindCfg.where!.splice(i, 1)">✕</t-button>
                </div>
                <p class="dw-hint">{{ t('kg.action.rulesHint') }}</p>
            </template>
            <div class="dw-sectitle">{{ t('kg.action.sectSafety') }}</div>
            <t-form label-width="88px">
                <t-form-item :label="t('kg.action.risk')">
                    <t-select v-model="actForm.risk" @change="onRiskChange">
                        <t-option value="low" label="低" /><t-option value="mid" label="中" /><t-option value="high" label="高" />
                    </t-select>
                </t-form-item>
                <t-form-item :label="t('kg.action.approval')"><t-switch v-model="actForm.approvalRequired" :disabled="actForm.risk === 'high'" /></t-form-item>
                <t-form-item :label="t('kg.action.identity')"><t-input v-model="actForm.identity" /></t-form-item>
            </t-form>
          </div>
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
        <t-dialog v-model:visible="cqVisible" :header="t('kg.cq.create')" width="760px" :confirm-btn="{ disabled: cqSaving, loading: cqSaving }" @confirm="saveCQ">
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
            <CQSpecEditor v-model="cqForm.verificationSpec" :objects="objects" :attributes="cqAttributes" />
        </t-dialog>

        <!-- 授权添加 -->
        <t-dialog v-model:visible="grantVisible" :header="t('kg.dw.grantAdd')" width="460px" @confirm="saveGrant">
            <t-form label-width="88px">
                <t-form-item :label="t('kg.dw.subject')">
                    <t-select v-model="grantForm.subjectId" filterable clearable :placeholder="t('kg.dw.pickMember')" @change="onMemberPick">
                        <t-option v-for="m in memberOptions" :key="m.value" :value="m.value" :label="m.label" />
                    </t-select>
                </t-form-item>
                <t-form-item :label="t('kg.dw.role')">
                    <t-select v-model="grantForm.role">
                        <t-option value="owner" :label="t('kg.dw.owner')" /><t-option value="editor" :label="t('kg.dw.editor')" />
                        <t-option value="viewer" :label="t('kg.dw.viewerRole')" />
                    </t-select>
                </t-form-item>
            </t-form>
        </t-dialog>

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
                    <b>{{ sec }}</b>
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
                    <t-radio value="auto">{{ t('kg.gov.importAuto') }}</t-radio>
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
                    <p>对象 +{{ impPreview.objects.new }} / 跳过 {{ impPreview.objects.skipped }} · 属性 +{{ impPreview.attributes.new }} · 关系 +{{ impPreview.relations.new }} · 行动 +{{ impPreview.actions.new }} · 指标 +{{ impPreview.metrics.new }} · 词表术语 +{{ impPreview.vocabTerms.new }} · CQ +{{ impPreview.cqs.new }}</p>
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

        <!-- 发布四步向导(v1.9/§13:变更集 → 破坏性检测 → 兼容性验证 → 确认发布) -->
        <t-dialog v-model:visible="pubVisible" :header="t('kg.dw.publishWizard')" width="680px" :footer="false" @close="closePub">
            <div class="dw-psteps">
                <div v-for="(st, i) in pubSteps" :key="st" class="dw-pstep" :class="{ cur: pubStep === i + 1, done: pubStep > i + 1 }">
                    <span class="dw-pstep__n">{{ pubStep > i + 1 ? '✓' : i + 1 }}</span>{{ st }}
                </div>
            </div>
            <div v-if="pubStep === 1" class="dw-pubbody">
                <div class="dw-panel" style="margin-bottom: 0">
                    <div class="dw-panel__hd">
                        <div class="dw-panel__title">{{ t('kg.dw.pubChangeSet') }}</div>
                        <span class="dw-panel__hint">{{ t('kg.dw.pubChangeSetHint', { n: pendingChanges.length }) }}</span>
                    </div>
                    <div class="dw-panel__bd">
                        <div class="dw-roletags" style="margin-bottom: 8px">
                            <t-tag size="small" theme="success" variant="light">{{ t('kg.dw.opAdd') }} {{ pubAdds }}</t-tag>
                            <t-tag size="small" theme="warning" variant="light">{{ t('kg.dw.opMod') }} {{ pendingChanges.length - pubAdds }}</t-tag>
                        </div>
                        <t-table row-key="id" size="small" :data="pendingChanges" :columns="pubCols">
                            <template #op="{ row }">
                                <t-tag size="small" variant="light" :theme="row.op === '新建' || row.op === '新增' ? 'success' : row.op === '删除' ? 'danger' : 'warning'">{{ row.op }}</t-tag>
                            </template>

                        </t-table>
                        <p v-if="!pendingChanges.length" class="dw-empty">{{ t('kg.common.empty') }}</p>
                        <p v-if="!pendingChanges.length" class="dw-pubblock">{{ t('kg.dw.publishEmptyBlocked') }}</p>
                    </div>
                </div>
            </div>
            <div v-else-if="pubStep === 2" class="dw-pubbody">
                <div class="dw-panel" style="margin-bottom: 0">
                    <div class="dw-panel__hd">
                        <div class="dw-panel__title">{{ t('kg.dw.pubBreaking') }}</div>
                        <t-tag v-if="pubBreaking.length" size="small" variant="light" theme="danger">{{ t('kg.dw.pubBreakingN', { n: pubBreaking.length }) }}</t-tag>
                        <t-tag v-else size="small" variant="light" theme="success">{{ t('kg.dw.pubNoBreaking') }}</t-tag>
                    </div>
                    <div class="dw-panel__bd">
                        <div v-for="c in pubBreaking" :key="c.id" class="dw-rowitem">
                            <t-tag size="small" variant="light" theme="danger">breaking</t-tag>
                            <span class="dw-rowitem__t">{{ c.section }} · {{ c.description }}</span>
                        </div>
                        <div v-for="c in pubCompat" :key="'k' + c.id" class="dw-rowitem">
                            <t-tag size="small" variant="light" theme="success">{{ t('kg.dw.pubCompat') }}</t-tag>
                            <span class="dw-rowitem__t">{{ c.section }} · {{ c.description }}</span>
                        </div>
                        <p class="dw-hint" style="margin-top: 8px">{{ t('kg.dw.pubVerSuggest', { v: pubSuggestedVer, k: pubSemver }) }}</p>
                    </div>
                </div>
            </div>
            <div v-else-if="pubStep === 3" class="dw-pubbody">
                <div class="dw-panel" style="margin-bottom: 0">
                    <div class="dw-panel__hd">
                        <div class="dw-panel__title">{{ t('kg.dw.pubCompatCheck') }}</div>
                        <t-tag v-if="pubValidating" size="small" variant="light">{{ t('kg.dw.pubChecking') }}</t-tag>
                        <t-tag v-else-if="pubConforms" size="small" variant="light" theme="success">{{ t('kg.dw.pubPass') }}</t-tag>
                        <t-tag v-else size="small" variant="light" theme="danger">{{ t('kg.dw.pubNotPass') }}</t-tag>
                    </div>
                    <div class="dw-panel__bd">
                        <pre class="dw-ttl" style="max-height: 180px">{{ pubValidateMsg || t('kg.dw.pubChecking') }}</pre>
                        <div class="dw-pubactions">
                            <t-button v-if="!pubValidating && !pubConforms" size="small" variant="outline" @click="runPublishValidation">
                                {{ t('kg.dw.publishRetryValidation') }}
                            </t-button>
                        </div>
                        <p class="dw-hint">{{ t('kg.dw.pubCompatTip') }}</p>
                    </div>
                </div>
            </div>
            <div v-else class="dw-pubbody">
                <t-form label-width="90px">
                    <t-form-item :label="t('kg.dw.changeLog')">
                        <t-textarea v-model="changelog" :placeholder="t('kg.dw.changeLog')" :autosize="{ minRows: 2 }" />
                    </t-form-item>
                </t-form>
                <div class="dw-pubchecks">
                    <div class="dw-pubchecks__title">{{ t('kg.dw.publishReadyTitle') }}</div>
                    <t-tag size="small" variant="light" :theme="pendingChanges.length ? 'primary' : 'danger'">
                        {{ t('kg.dw.publishReadyChanges', { n: pendingChanges.length }) }}
                    </t-tag>
                    <t-tag size="small" variant="light" :theme="pubBreaking.length ? 'danger' : 'success'">
                        {{ t('kg.dw.publishReadyBreaking', { n: pubBreaking.length }) }}
                    </t-tag>
                    <t-tag size="small" variant="light" :theme="pubConforms ? 'success' : 'danger'">
                        {{ pubConforms ? t('kg.dw.publishReadyValidation') : t('kg.dw.pubNotPass') }}
                    </t-tag>
                </div>
                <div v-if="publishBlockers.length" class="dw-pubresult dw-pubresult--blocked">
                    <div class="dw-pubresult__title">{{ t('kg.dw.publishBlockedDetail', { n: publishBlockers.length }) }}</div>
                    <div v-for="(blocker, i) in publishBlockers" :key="`${blocker.id}-${i}`" class="dw-pubresult__row">
                        <div>
                            <b>{{ blocker.section }} · {{ blocker.name }}</b>
                            <p>{{ t('kg.dw.publishBlockerReason') }}：{{ blocker.reason }}</p>
                        </div>
                        <t-button v-if="blocker.goTo === 'objects' || blocker.goTo === 'relations'" size="small" variant="outline" @click="gotoPublishBlocker(blocker)">
                            {{ t('kg.dw.publishBlockerGoTo') }}
                        </t-button>
                    </div>
                </div>
                <div v-else-if="publishError" class="dw-pubresult dw-pubresult--error">
                    <div class="dw-pubresult__title">{{ t('kg.dw.publishServerError') }}</div>
                    <p>{{ publishError }}</p>
                </div>
                <div v-if="publishing" class="dw-pubrunning">
                    {{ t('kg.dw.publishRunning') }}
                </div>
                <div class="dw-kvrow"><span class="k">{{ t('kg.dw.version') }}</span><span class="v"><b>{{ pubSuggestedVer }}</b>（{{ pubSemver }}<template v-if="pubBreaking.length"> · breaking {{ pubBreaking.length }}</template>）</span></div>
                <div class="dw-kvrow"><span class="k">{{ t('kg.dw.pubAfter') }}</span><span class="v">{{ t('kg.dw.pubAfterNote') }}</span></div>
                <p class="dw-hint">{{ t('kg.dw.pubImmutable') }}</p>
            </div>
            <div class="dw-impnav">
                <t-button v-if="pubStep > 1" size="small" variant="text" @click="pubStep--">{{ t('kg.common.back') }}</t-button>
                <span class="dw-impnav__spacing" style="flex: 1 1 auto;"></span>
                <t-button size="small" variant="outline" @click="closePub">{{ t('kg.common.cancel') }}</t-button>
                <t-button size="small" theme="primary" :loading="publishing" :disabled="!pubCanEnterNextStep" @click="pubNext">
                    {{ pubStep === 4 ? t('kg.dw.publishConfirm') : t('kg.dw.pubNext') }}
                </t-button>
            </div>
        </t-dialog>

        <!-- TTL 只读投影 -->
        <t-dialog v-model:visible="ttlVisible" header="SHACL / OWL Turtle" width="720px" :footer="false">
            <pre class="dw-ttl">{{ ttlText }}</pre>
        </t-dialog>

        <!-- 添加受控概念(原型:概念标签输入) -->
        <t-dialog v-model:visible="termAddVisible" :header="t('kg.vocab.termAdd') + ' · ' + (termAddTarget?.vocabulary.name || '')" width="440px" @confirm="saveTermAdd">
            <t-form label-width="88px">
                <t-form-item :label="t('kg.vocab.conceptLabel')"><t-input v-model="termAddLabel" placeholder="如：VIP" /></t-form-item>
            </t-form>
        </t-dialog>

        <!-- 受控概念详情:所属 Scheme + 重命名 + 删除(原型三按钮布局) -->
        <t-dialog v-model:visible="termEditVisible" :header="t('kg.vocab.termTitle') + ' · ' + (termEditTerm?.label || '')" width="460px"
            :confirm-btn="{ content: t('kg.common.save'), theme: 'primary' }" @confirm="saveTermRename">
            <div class="dw-kvrow"><span class="dw-kvrow__k">{{ t('kg.vocab.scheme') }}</span>
                <span class="dw-kvrow__v">{{ termEditTarget?.vocabulary.name }}（<code>{{ termEditTarget?.vocabulary.iri }}</code>）</span></div>
            <t-form label-width="88px" style="margin-top: 10px">
                <t-form-item :label="t('kg.vocab.rename')"><t-input v-model="termEditLabel" /></t-form-item>
            </t-form>
            <template #footer>
                <t-button variant="text" theme="danger" style="margin-right: auto" @click="deleteTermConfirm">{{ t('kg.common.delete') }}</t-button>
                <t-button variant="outline" @click="termEditVisible = false">{{ t('kg.common.cancel') }}</t-button>
                <t-button theme="primary" @click="saveTermRename">{{ t('kg.common.save') }}</t-button>
            </template>
        </t-dialog>

        <!-- 批量导入(原型:多行粘贴) -->
        <t-dialog v-model:visible="vocabImportVisible" :header="t('kg.vocab.importTitle') + ' · ' + (vocabImportTarget?.vocabulary.name || '')" width="480px" @confirm="saveVocabImport">
            <t-form label-width="88px">
                <t-form-item :label="t('kg.vocab.importLabel')">
                    <t-textarea v-model="vocabImportRaw" :autosize="{ minRows: 4, maxRows: 8 }" placeholder="VIP&#10;普通&#10;黑卡" />
                </t-form-item>
            </t-form>
            <p class="dw-hint">{{ t('kg.vocab.importTip') }}</p>
        </t-dialog>

    </div>
</template>


<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import PermissionMatrix from './PermissionMatrix.vue'
import { useI18n } from 'vue-i18n'
import { MessagePlugin } from 'tdesign-vue-next'
import ObjectWorkbench from './ObjectWorkbench.vue'
import CQEvidence from './CQEvidence.vue'
import CQSpecEditor from './CQSpecEditor.vue'
import { verificationSpecError } from '../cqVerification'
import { canImportTables, tableCandidates } from '../tableCandidates'
import { canEditDomainContent, canManageDomainSettings as domainSettingsAllowed } from '../domainPermissions'
import * as api from '../api'
import type { Action, ActionCondition, ActionParam, Attribute, Change, CQ, DomainStats, Grant, OntObject, Relation, Shape, Version, VocabularyWithTerms } from '../api'
import { fetchAllTenantMembers } from '@/api/tenant/members'
import { useAuthStore } from '@/stores/auth'
import { setOntologyAssistantContext } from '../assistant/state'

const props = defineProps<{ domainId: string; myRole: string; engineMode: string; initialTab?: string }>()
const emit = defineEmits<{ (e: 'back'): void; (e: 'explore', domainId: string): void; (e: 'reload'): void }>()
const { t } = useI18n()

const tab = ref(props.initialTab || 'overview')
// 业务建模助手上下文:域由 DomainsPage 提供，这里只同步当前页签。
watch(tab, (value) => setOntologyAssistantContext({ tab: value }), { immediate: true })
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
const projection = ref<api.ProjectionState | null>(null)
const projectionLabel = computed(() => {
    const status = projection.value?.status
    return t(status === 'synced' ? 'kg.dw.projectionSynced'
        : status === 'unsupported' ? 'kg.dw.projectionUnsupported'
        : status === 'pending' ? 'kg.dw.projectionPending'
        : status === 'degraded' ? 'kg.dw.projectionDegraded' : 'kg.dw.projectionUnknown')
})
const projectionSafeCode = computed(() => {
    const code = projection.value?.errorCode || ''
    return /^[a-z0-9_]{1,80}$/.test(code) ? code : ''
})
const projectionMeta = computed(() => projection.value
    ? t('kg.dw.projectionMeta', { v: projection.value.version, g: projection.value.generation, c: projection.value.confirmedGeneration }) +
      (projectionSafeCode.value ? ` · ${projectionSafeCode.value}` : '') : '')
const projectionRetrying = ref(false)
const qualityTier = ref('strict')
const graph = ref<api.DomainGraph | null>(null)
const objDetails = ref<Record<string, api.ObjectDetail>>({})

const canManageDomainSettings = computed(() => domainSettingsAllowed(props.myRole))
const canEdit = computed(() => canEditDomainContent(props.myRole))
const canPublish = computed(() => canManageDomainSettings.value)
const canRetryProjection = computed(() => canPublish.value && (projection.value?.status === 'degraded' || projection.value?.status === 'pending'))
async function retryProjection() {
    projectionRetrying.value = true
    try {
        projection.value = await api.retryProjection()
        if (projection.value.status === 'synced') {
            MessagePlugin.success(t('kg.dw.projectionRetryOK'))
        } else {
            MessagePlugin.warning(t('kg.dw.projectionRetryPending', { code: projection.value.errorCode || '' }))
        }
    } catch {
        MessagePlugin.error(t('kg.dw.projectionRetryFailed'))
    } finally {
        projectionRetrying.value = false
    }
}
const isDomainAdmin = computed(() => props.myRole === 'admin')
const isViewer = computed(() => props.myRole === 'viewer')
const myRoleLabel = computed(() => {
    if (props.myRole === 'admin') return '管理员'
    if (props.myRole === 'owner') return t('kg.dw.myRole') + ':' + t('kg.dw.owner')
    if (props.myRole === 'editor') return t('kg.dw.myRole') + ':' + t('kg.dw.editor')
    return t('kg.dw.myRole') + ':' + t('kg.dw.viewerRole')
})
const objNames = computed(() => {
    const m: Record<string, string> = {}
    objects.value.forEach((o) => (m[o.id] = o.name))
    return m
})
const objName = (id: string) => objNames.value[id] || id
// 对象卡片属性计数:直接取 /graph 的 attrCount(免逐对象请求);健康分打开时才补属性明细
const attrCounts = computed<Record<string, number>>(() => {
    const m: Record<string, number> = {}
    graph.value?.nodes.forEach((n) => { m[n.id] = n.attrCount || 0 })
    Object.entries(objDetails.value).forEach(([id, d]) => { m[id] = d.attributes?.length ?? m[id] ?? 0 })
    return m
})
// 对象数据源类型:从属性 bind 字段提取连接名(格式:连接名。表名。字段名)
const objSourceTypes = computed<Record<string, string>>(() => {
    const m: Record<string, string> = {}
    Object.entries(objDetails.value).forEach(([id, d]) => {
        const attrs = d.attributes || []
        if (attrs.length > 0 && attrs[0].bind) {
            const parts = attrs[0].bind.split('.')
            if (parts.length >= 1) {
                m[id] = parts[0]
            }
        }
    })
    return m
})
const relCountOf = (id: string) => relations.value.filter((r) => r.fromObjectId === id || r.toObjectId === id).length
const actCountOf = (id: string) => actions.value.filter((a) => a.targetObjectId === id).length
const attrTotal = computed(() => (graph.value?.nodes || []).reduce((s, n) => s + (n.attrCount || 0), 0))
const bindTotal = computed(() => (graph.value?.nodes || []).reduce((s, n) => s + (n.bindCount || 0), 0))
const graphDist = computed(() => {
    const nodes = [...(graph.value?.nodes || [])].sort((a, b) => b.attrCount - a.attrCount).slice(0, 8)
    const max = Math.max(1, ...nodes.map((n) => n.attrCount))
    return nodes.map((n) => ({ id: n.id, name: n.name, attrCount: n.attrCount, pct: Math.round((n.attrCount / max) * 100) }))
})
const grantCounts = computed(() => ({
    owner: grants.value.filter((g) => g.role === 'owner').length,
    editor: grants.value.filter((g) => g.role === 'editor').length,
    viewer: grants.value.filter((g) => g.role === 'viewer').length,
}))
const statTiles = computed(() => [
    { tab: 'objects', label: t('kg.dw.objects'), value: stats.value?.objects ?? 0 },
    { tab: 'relations', label: t('kg.dw.relations'), value: stats.value?.relations ?? 0 },
    { tab: 'actions', label: t('kg.dw.actions'), value: stats.value?.actions ?? 0 },
    { tab: 'vocab', label: t('kg.dw.vocab'), value: stats.value?.vocabularies ?? 0 },
    { tab: 'shapes', label: t('kg.dw.shapes'), value: stats.value?.shapes ?? 0 },
    { tab: 'cqs', label: t('kg.dw.cqs'), value: stats.value?.competencyQuestions ?? 0 },
])
const tabChips = computed(() => [
    { key: 'overview', label: t('kg.dw.overview'), n: null as number | null },
    { key: 'objects', label: t('kg.dw.objects'), n: stats.value?.objects ?? 0 },
    { key: 'relations', label: t('kg.dw.relations'), n: stats.value?.relations ?? 0 },
    { key: 'actions', label: t('kg.dw.actions'), n: stats.value?.actions ?? 0 },
    { key: 'vocab', label: t('kg.dw.vocab'), n: stats.value?.vocabularies ?? 0 },
    { key: 'shapes', label: t('kg.dw.shapes'), n: stats.value?.shapes ?? 0 },
    { key: 'cqs', label: t('kg.dw.cqs'), n: stats.value?.competencyQuestions ?? 0 },
    { key: 'versions', label: t('kg.dw.versions'), n: versions.value.length },
    { key: 'grants', label: t('kg.dw.grants'), n: stats.value?.grants ?? 0 },
    { key: 'skill', label: t('kg.dw.skillTab'), n: null as number | null },
])

// ---- 健康分(五维 + 待办问题;渲染并入能力报告卡 #health 插槽) ----
// F 批次验收:分数必须与真实缺口联动——"能力问题覆盖"扣掉未配验证的条目,
// "约束覆盖"在未做实例校验时封顶 69,不再显示虚假满分。
const shapeValidated = ref(false)
const healthDims = computed(() => {
    const objs = objects.value
    const withReq = objs.filter((o) => (objDetails.value[o.id]?.attributes || []).some((a) => a.required))
    const complete = withReq.filter((o) => (objDetails.value[o.id]?.attributes || []).every((a) => !a.required || a.bind)).length
    const pct = (n: number, d: number) => (d ? Math.round((n / d) * 100) : 0)
    const namingScore = pct(objs.filter((o) => o.description || o.alias).length, objs.length)
    const cqVerified = cqs.value.filter((q) => q.status === 'ok' && q.verificationSpec).length
    const cqScore = pct(cqVerified, cqs.value.length)
    const shapeCoverage = pct(shapes.value.length, objs.length)
    const shapeScore = shapes.value.length && !shapeValidated.value ? Math.min(shapeCoverage, 69) : shapeCoverage
    return [
        { key: 'completeness', label: t('kg.hl.completeness'), score: pct(complete, withReq.length), ok: pct(complete, withReq.length) >= 80 },
        { key: 'rel', label: t('kg.hl.rel'), score: pct(relations.value.filter((r) => r.viaType && r.viaNote).length, relations.value.length), ok: relations.value.every((r) => r.viaType && r.viaNote) },
        { key: 'cq', label: t('kg.hl.cq'), score: cqScore, ok: cqs.value.length > 0 && cqScore >= 80 },
        { key: 'naming', label: t('kg.hl.naming'), score: namingScore, ok: namingScore >= 80 },
        // 覆盖率只是存在性;未做实例校验时封顶,实例校验缺口在下方待办问题里明示。
        { key: 'shape', label: t('kg.hl.shape'), score: shapeScore, ok: shapes.value.length >= objs.length && (shapeValidated.value || shapes.value.length === 0) },
    ]
})
const healthIssues = computed(() => {
    const out: { sev: string; msg: string; tab: string }[] = []
    objects.value.forEach((o) => {
        ;(objDetails.value[o.id]?.attributes || []).forEach((a) => {
            if (a.required && !a.bind) out.push({ sev: 'critical', msg: `${o.name}.${a.name} ${t('kg.hl.reqUnbound')}`, tab: 'objects' })
        })
    })
    relations.value.forEach((r) => {
        if (!r.viaType || !r.viaNote) out.push({ sev: 'critical', msg: `${t('kg.dw.relations')}「${r.name}」${t('kg.hl.relMissing')}`, tab: 'relations' })
    })
    cqs.value.filter((q) => q.status === 'no').forEach((q) => {
        out.push({ sev: 'warn', msg: `${t('kg.dw.cqs')}: ${q.question}`, tab: 'cqs' })
    })
    // 概念已覆盖但未配确定性验证:不算健康,进待办(F 批次验收)
    cqs.value.filter((q) => q.status === 'ok' && !q.verificationSpec).forEach((q) => {
        out.push({ sev: 'warn', msg: `${q.question} — ${t('kg.hl.cqUnverified')}`, tab: 'cqs' })
    })
    if (shapes.value.length > 0) {
        out.push({ sev: 'warn', msg: t('kg.hl.shapeUnverified'), tab: 'shapes' })
    }
    return out
})
function goIssue(tabKey: string) {
    tab.value = tabKey
}

// ---- 编辑器状态 ----
const editVisible = ref(false)
const editForm = reactive({ name: '', description: '', status: 'draft', audience: '', ownerName: '' })
const objVisible = ref(false)
const objForm = reactive<Partial<OntObject>>({})
const wbObjectId = ref('')
const objRefresh = ref(0)
const selObj = computed(() => objects.value.find((o) => o.id === wbObjectId.value) || null)
// 从连接选对象(选需要的表:销售域只要 销售订单/客户/商品,不是全部表;Excel/API 同样适用)
const fromConnVisible = ref(false)
const fromConnId = ref('')
const fromConnBusy = ref(false)
const fromConnLoading = ref(false)
let fromConnRequest = 0
const pickedTables = ref<string[]>([])
const pickerConnsAll = ref<api.PickerConnection[]>([])
const fromConn = computed(() => pickerConnsAll.value.find((c) => c.id === fromConnId.value) || null)
const fromConnTables = computed(() => tableCandidates(fromConn.value))
const selectedImportTables = computed(() => pickedTables.value.map(key => fromConnTables.value.find(table => table.key === key)))
const canCreateFromConn = computed(() => !fromConnLoading.value && selectedImportTables.value.every(table => !!table && !table.disabled) &&
    canImportTables(fromConn.value, selectedImportTables.value.map(table => table?.name || '')))
// 两步：选表 → 预览（零写入）→ 应用（携带 planHash）。预览后改选择会自动退
// 回选表步，避免把旧预览应用到新的表集合。
const fromConnStep = ref<'select' | 'preview'>('select')
const fromConnPlan = ref<api.AutoDraftPlan | null>(null)
const pickedCandidates = ref<string[]>([])
const fromConnError = ref('')
const canPreviewFromConn = computed(() => canCreateFromConn.value && !fromConnBusy.value)
const fromConnConfirm = computed(() => fromConnStep.value === 'select'
    ? { content: t('kg.obj.auto.preview'), disabled: !canPreviewFromConn.value, loading: fromConnBusy.value }
    : { content: t('kg.obj.auto.apply'), disabled: !fromConnPlan.value || fromConnBusy.value, loading: fromConnBusy.value })
const fromConnPreviewIssues = computed(() => (fromConnPlan.value?.issues || []).slice(0, 8))
const fromConnPreviewObjects = computed(() => (fromConnPlan.value?.objects || []).slice(0, 12))
watch([pickedTables, fromConnId], () => {
    if (fromConnStep.value !== 'preview' || !fromConnPlan.value) return
    // Replacing picker metadata can make the checkbox group emit an equal
    // selection as a new array. Only a real selection change invalidates the
    // reviewed plan.
    const current = selectedImportTables.value.filter(Boolean).map(table => table!.name).sort()
    const planned = [...fromConnPlan.value.tables].sort()
    if (fromConnId.value === fromConnPlan.value.connectionId && JSON.stringify(current) === JSON.stringify(planned)) return
    fromConnStep.value = 'select'
    fromConnPlan.value = null
    fromConnError.value = ''
}, { flush: 'sync' })
const objRefreshBump = () => (objRefresh.value++)
const relVisible = ref(false)
const relForm = reactive<Partial<Relation>>({})
const relLocked = ref(false)
const actVisible = ref(false)
const actForm = reactive<Partial<Action>>({})
const actParams = ref<(ActionParam & { enumRaw?: string })[]>([])
const actConds = ref<ActionCondition[]>([])
const targetAttrs = ref<Attribute[]>([])
// 绑定配置(批次A2):api=引用连接或内联六认证;mcp=MCP 服务+工具发现
const bindCfg = reactive<api.ActionBindingConfig>({})
const apiConns = ref<{ id: string; name: string }[]>([])
const mcpSvcs = ref<api.MCPServiceLite[]>([])
const mcpTools = ref<api.MCPToolLite[]>([])
const mcpLoading = ref(false)
const mcpMsg = ref('')
// 规则式绑定(批次P1):db 连接/表/列白名单来自连接结构快照
const dbConns = ref<{ id: string; name: string; database?: string }[]>([])
const rulesTables = ref<string[]>([])
const rulesColumns = ref<string[]>([])
const connPickerCache = ref<{ id: string; name: string; kind: string; database?: string; structure: { name: string; schema?: string; columns: { name: string }[] }[] }[]>([])
const paramNames = computed(() => actParams.value.filter((p) => p.name).map((p) => p.name))

async function loadDbConns() {
    if (dbConns.value.length) return
    try {
        if (!connPickerCache.value.length) {
            const all = await api.connectionsForPicker()
            connPickerCache.value = (all || []).map(c => ({ ...c, structure: c.structure || [] }))
        }
        dbConns.value = connPickerCache.value.filter((c) => c.kind === 'db')
    } catch { dbConns.value = [] }
}

function onRulesConnChange() {
    bindCfg.table = ''
    rulesTables.value = []
    rulesColumns.value = []
    const conn = dbConns.value.find((c) => c.id === bindCfg.connectionId)
    const structure = (conn as any)?.structure || []
    const ownDb = (conn as any)?.database || ''
    // 快照枚举整实例(跨 schema):表下拉限定连接自身 database 的同名表
    rulesTables.value = structure
        .filter((t: any) => !t.schema || t.schema === ownDb)
        .map((t: any) => t.name)
}

function addRuleEffect() { (bindCfg.effects = bindCfg.effects || []).push({ column: '', param: '' }) }
function addRuleWhere() { (bindCfg.where = bindCfg.where || []).push({ column: '', param: '' }) }

watch(() => bindCfg.table, (t2) => {
    const conn = dbConns.value.find((c) => c.id === bindCfg.connectionId)
    const structure = (conn as any)?.structure || []
    const ownDb = (conn as any)?.database || ''
    const table = structure.find((t: any) => t.name === t2 && (!t.schema || t.schema === ownDb))
    rulesColumns.value = table ? (table.columns || []).map((c: any) => c.name) : []
})
const actLocked = ref(false)
const vocabVisible = ref(false)
const vocabForm = reactive({ name: '', purpose: '', initialRaw: '' })
const cqVisible = ref(false)
const cqForm = reactive<Partial<CQ>>({})
const cqSaving = ref(false)
const cqAttributes = computed(() => Object.values(objDetails.value).flatMap(d => d.attributes || []))
const capabilityRefresh = ref(0)
const workspaceCapabilities = ref<api.CapabilityReport | null>(null)
let capabilityRequest = 0
async function refreshCapabilities() {
    capabilityRefresh.value++
    const seq = ++capabilityRequest
    workspaceCapabilities.value = null
    try {
        const report = await api.getCapabilities(props.domainId, 'workspace')
        if (seq === capabilityRequest) workspaceCapabilities.value = report
    } catch { /* unavailable is unconfirmed, never ready */ }
}
function cqReadiness(id: string) {
    return workspaceCapabilities.value?.items.find(i => i.kind === 'cq' && i.id === id)?.readiness
}
const grantVisible = ref(false)
const grantForm = reactive({ subjectType: 'user', subjectId: '', subjectName: '', role: 'viewer' })
// 授权主体接 WeKnora 空间成员(批次B1):用户=成员下拉(不再手输 id);用户组保留手输
const authStore = useAuthStore()
const memberOptions = ref<{ value: string; label: string }[]>([])
const membersLoaded = ref(false)
async function loadMembers() {
    if (membersLoaded.value) return
    membersLoaded.value = true
    try {
        const tid = authStore.selectedTenantId ?? Number(authStore.tenant?.id ?? 0)
        if (!tid) return
        const ms = await fetchAllTenantMembers(tid)
        memberOptions.value = (ms || [])
            .filter((m) => m.status === 'active')
            .map((m) => ({ value: m.user_id, label: m.username ? `${m.username}（${m.email}）` : m.email }))
    } catch { memberOptions.value = [] }
}
// 权限矩阵展示:用户行解析为 WeKnora 成员用户名(旧数据 subjectName 存的是 ID 也能显示名字)
const memberNameMap = ref<Record<string, string>>({})
watch(() => tab.value === 'skill', async (on) => {
    if (on && !skillContent.value) await loadSkill()
})
watch(() => tab.value === 'grants', async (on) => {
    if (!on || Object.keys(memberNameMap.value).length) return
    try {
        const tid = authStore.selectedTenantId ?? Number(authStore.tenant?.id ?? 0)
        if (!tid) return
        const ms = await fetchAllTenantMembers(tid)
        const map: Record<string, string> = {}
        for (const m of ms) map[m.user_id] = m.username ? `${m.username}（${m.email}）` : m.email
        memberNameMap.value = map
    } catch { /* 成员不可得时回退 subjectName */ }
})
// group 主体没有成员解析,不进入有效授权矩阵;历史记录只在上方表格查看/移除。
const grantsForMatrix = computed(() =>
    grants.value.filter((g) => g.subjectType !== 'group').map((g) => ({ ...g, subjectName: memberNameOf(g) })),
)

function memberNameOf(g: Grant) {
    if (g.subjectType !== 'user') return g.subjectName || g.subjectId
    return memberNameMap.value[g.subjectId] || g.subjectName || g.subjectId
}
function onMemberPick(v: string) {
    grantForm.subjectName = memberOptions.value.find((m) => m.value === v)?.label || v
}
const pubVisible = ref(false)
const pubStep = ref(1)
const pubValidating = ref(false)
const pubConforms = ref(false)
const pubValidateMsg = ref('')
const publishBlockers = ref<api.PublishBlocker[]>([])
const publishError = ref('')
const publishing = ref(false)
const changesAll = ref<Change[]>([])
// 发布四步向导(§13):变更集 → 破坏性检测(§13.4 规则的确定性词面判定) → 引擎 SHACL 重放 → 确认
const pubSteps = computed(() => [t('kg.dw.pubStep1'), t('kg.dw.pubStep2'), t('kg.dw.pubStep3'), t('kg.dw.pubStep4')])
const pubAdds = computed(() => pendingChanges.value.filter((c) => c.op === '新建' || c.op === '新增').length)
const pubBreaking = computed(() => pendingChanges.value.filter((c) => c.op === '删除' || /脱敏|必填|取消绑定|绑定移除/.test(c.description)))
const pubCompat = computed(() => pendingChanges.value.filter((c) => !pubBreaking.value.includes(c)))
const pubSemver = computed(() => (pubBreaking.value.length ? 'major' : 'minor'))
const pubSuggestedVer = computed(() => {
    const cur = currentVersion.value.replace(/^v/, '')
    const [maj, min] = cur.split('.').map((x) => parseInt(x, 10) || 0)
    return pubBreaking.value.length ? `v${maj + 1}.0` : `v${maj}.${min + 1}`
})
const pubCanEnterNextStep = computed(() => {
    if (pubStep.value === 1) return pendingChanges.value.length > 0
    if (pubStep.value === 3) return pubConforms.value && !pubValidating.value
    if (pubStep.value === 4) {
        return pendingChanges.value.length > 0 && pubConforms.value && !publishing.value && !publishBlockers.value.length && !publishError.value
    }
    return true
})
function dedupePendingChanges(rows: Change[]) {
    const seen = new Set<string>()
    const out: Change[] = []
    for (const row of rows) {
        const isStructureRefresh = row.section === '连接' && row.op === '编辑' && row.description.includes('重新读取结构')
        const key = isStructureRefresh
            ? `structure:${row.description.split('重新读取结构')[0]}`
            : row.id
        if (seen.has(key)) continue
        seen.add(key)
        out.push(row)
    }
    return out
}

const manualChanges = computed(() => pendingChanges.value.filter((c) => c.origin === 'manual'))
const extractChanges = computed(() => pendingChanges.value.filter((c) => c.origin !== 'manual'))
// 近 7 日新增(全模块变更流水)
const growth7 = computed(() => {
    const week = Date.now() - 7 * 24 * 3600 * 1000
    return changesAll.value.filter((c) => new Date(c.createdAt).getTime() >= week).length
})
const pubCols = [
    { colKey: 'section', title: () => t('kg.dw.pubColSec'), width: 90 },
    { colKey: 'op', title: () => t('kg.common.status'), width: 80, cell: 'op' },
    { colKey: 'description', title: () => t('kg.common.desc') },
]
function closePub() {
    pubVisible.value = false
    pubStep.value = 1
}

function openPub() {
    pubStep.value = 1
    changelog.value = ''
    pubConforms.value = false
    pubValidateMsg.value = ''
    publishBlockers.value = []
    publishError.value = ''
    pubVisible.value = true
}
async function runPublishValidation() {
    pubValidating.value = true
    pubConforms.value = false
    pubValidateMsg.value = ''
    publishBlockers.value = []
    publishError.value = ''
    try {
        const r = await api.validateDomain(props.domainId)
        pubConforms.value = !!r.conforms
        pubValidateMsg.value = (r.conforms ? t('kg.shape.conforms') : t('kg.shape.notConforms')) + '\n' + t(r.validationMode === 'data' ? 'kg.dw.validationData' : 'kg.dw.validationModelOnly') + '\n\n' + (r.message || '') + '\n[' + (r.source === 'engine' ? t('kg.shape.srcEngine') : t('kg.shape.srcBuiltin')) + ']'
    } catch (e: any) {
        const detail = e?.response?.data?.message || e?.response?.data?.error || e?.message || e
        pubValidateMsg.value = `${t('kg.dw.validationUnavailable')}：${detail}`
    } finally {
        pubValidating.value = false
    }
}

async function pubNext() {
    if (!pubCanEnterNextStep.value) return
    if (pubStep.value < 4) {
        if (pubStep.value === 2) {
            pubStep.value = 3
            await runPublishValidation()
            return
        }
        pubStep.value++
        return
    }
    await publish()
}

function gotoPublishBlocker(blocker: api.PublishBlocker) {
    if (blocker.goTo === 'objects' || blocker.goTo === 'relations') {
        tab.value = blocker.goTo
        pubVisible.value = false
    }
}
function downloadSnap(v: Version) {
    api.downloadVersionSnapshot(v)
}
// 版本对比 / 导入导出(批次收尾)
const cmpVisible = ref(false)
const cmpA = ref('')
const cmpB = ref('')
const cmpDiff = ref<api.VersionDiff | null>(null)
const impVisible = ref(false)
const impStep = ref(1)
const impFormat = ref('auto')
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

// ---- 使用指南(SKILL,借鉴 open_bkn) + .bkn 导出 ----
const skillContent = ref('')
const skillEditing = ref(false)
const skillDraft = ref('')
const skillSaving = ref(false)
const skillRegening = ref(false)

async function loadSkill() {
    try {
        const d = await api.getDomainSkill(props.domainId)
        skillContent.value = d.content || ''
    } catch { skillContent.value = '' }
}

function skillEdit() {
    skillDraft.value = skillContent.value
    skillEditing.value = true
}

async function skillSave() {
    skillSaving.value = true
    try {
        await api.saveDomainSkill(props.domainId, skillDraft.value)
        skillContent.value = skillDraft.value
        skillEditing.value = false
    } finally {
        skillSaving.value = false
    }
}

async function skillRegen() {
    skillRegening.value = true
    try {
        // 重新自动生成:取服务端生成稿覆盖保存(自定义稿被替换,可再编辑)
        const d = await api.getDomainSkill(props.domainId, true)
        await api.saveDomainSkill(props.domainId, d.content)
        await loadSkill()
    } finally {
        skillRegening.value = false
    }
}

async function exportOntology() {
    const blob = await api.exportDomainOntology(props.domainId)
    const url = URL.createObjectURL(blob)
    const a = document.createElement('a')
    a.href = url
    a.download = `${domain.value?.name || props.domainId}.ontology.md`
    a.click()
    URL.revokeObjectURL(url)
}

async function onImportFile(e: Event) {
    const f = (e.target as HTMLInputElement).files?.[0]
    if (!f) return
    impContent.value = await f.text()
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
// 词表交互(批次:对齐原型)——添加/编辑/删除概念与批量导入全部走正式弹窗
const termAddVisible = ref(false)
const termAddTarget = ref<VocabularyWithTerms | null>(null)
const termAddLabel = ref('')
const termEditVisible = ref(false)
const termEditTarget = ref<VocabularyWithTerms | null>(null)
const termEditTerm = ref<{ id: string; label: string } | null>(null)
const termEditLabel = ref('')
const vocabImportVisible = ref(false)
const vocabImportTarget = ref<VocabularyWithTerms | null>(null)
const vocabImportRaw = ref('')

function openTermAdd(v: VocabularyWithTerms) {
    termAddTarget.value = v
    termAddLabel.value = ''
    termAddVisible.value = true
}

async function saveTermAdd() {
    const label = termAddLabel.value.trim()
    if (!label || !termAddTarget.value) {
        MessagePlugin.error(t('kg.common.nameRequired'))
        return
    }
    await api.addTerm(termAddTarget.value.vocabulary.id, label)
    termAddVisible.value = false
    await reload()
    MessagePlugin.success(t('kg.vocab.termAdded'))
}

function openTermEdit(v: VocabularyWithTerms, term: { id: string; label: string }) {
    termEditTarget.value = v
    termEditTerm.value = term
    termEditLabel.value = term.label
    termEditVisible.value = true
}

async function saveTermRename() {
    const nn = termEditLabel.value.trim()
    if (!nn) {
        MessagePlugin.error(t('kg.common.nameRequired'))
        return
    }
    if (!termEditTerm.value || nn === termEditTerm.value.label) {
        termEditVisible.value = false
        return
    }
    await api.updateTerm(termEditTerm.value.id, nn)
    termEditVisible.value = false
    await reload()
    MessagePlugin.success(t('kg.common.save'))
}

async function deleteTermConfirm() {
    if (!termEditTerm.value) return
    await api.deleteTerm(termEditTerm.value.id)
    termEditVisible.value = false
    await reload()
    MessagePlugin.success(t('kg.vocab.termDeleted'))
}

function openVocabImport(v: VocabularyWithTerms) {
    vocabImportTarget.value = v
    vocabImportRaw.value = ''
    vocabImportVisible.value = true
}

async function saveVocabImport() {
    const lines = vocabImportRaw.value.split('\n').map(x => x.trim()).filter(Boolean)
    if (!lines.length || !vocabImportTarget.value) {
        MessagePlugin.warning(t('kg.vocab.importEmpty'))
        return
    }
    for (const label of lines) {
        await api.addTerm(vocabImportTarget.value.vocabulary.id, label)
    }
    vocabImportVisible.value = false
    await reload()
    MessagePlugin.success(t('kg.vocab.imported', { n: lines.length }))
}

const parsedInitial = computed(() => api.parseTermList(vocabForm.initialRaw))

const relCols = [
    { colKey: 'name', title: () => t('kg.common.name'), width: 120 },
    { colKey: 'flow', title: `${t('kg.rel.from')}→${t('kg.rel.to')}`, cell: 'flow' },
    { colKey: 'cardinality', title: () => t('kg.rel.card'), width: 80 },
    { colKey: 'viaType', title: () => t('kg.rel.via'), width: 220, cell: (_h: unknown, { row }: any) => (row.viaNote ? `${row.viaType} · ${row.viaNote}` : row.viaType) },
    { colKey: 'status', title: () => t('kg.common.status'), width: 90 },
    { colKey: 'op', title: () => t('kg.common.actions'), width: 140, cell: 'op' },
]
const actCols = [
    { colKey: 'name', title: () => t('kg.common.name'), width: 130 },
    { colKey: 'binding', title: () => t('kg.action.binding'), width: 130, cell: (_h: unknown, { row }: any) => bindingLabel(row.binding) },
    { colKey: 'contract', title: () => t('kg.action.params') + ' / ' + t('kg.action.conds'), width: 170, cell: actContractCell },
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
    { colKey: 'subjectName', title: () => t('kg.dw.subject'), width: 170, cell: (_h: unknown, { row }: any) => memberNameOf(row) },
    { colKey: 'subjectType', title: () => t('kg.dw.subjectType'), width: 90 },
    { colKey: 'role', title: () => t('kg.dw.role'), width: 130, cell: 'role' },
    { colKey: 'via', title: () => t('kg.dw.via'), width: 90, cell: (_h: unknown, { row }: any) => (row.subjectType === 'group' ? t('kg.dw.group') : t('kg.dw.directGrant')) },
    { colKey: 'grantedBy', title: () => t('kg.dw.by'), width: 120 },
    { colKey: 'grantedAt', title: () => t('kg.dw.at'), width: 170, cell: (_h: unknown, { row }: any) => fmtTime(row.grantedAt) },
    { colKey: 'op', title: () => t('kg.common.actions'), width: 90, cell: 'op' },
]

async function reload() {
    if (!props.domainId) return
    const [d, st, objs, rels, acts, vb, sh, cqs_, vers, gr, chg, projectionState] = await Promise.all([
        api.listDomains(), api.domainStats(props.domainId), api.listObjects(props.domainId),
        api.listRelations(props.domainId), api.listActions(props.domainId), api.listVocabularies(props.domainId),
        api.listShapes(props.domainId), api.listCQs(props.domainId), api.listVersions(),
        api.listGrants(props.domainId), api.listChanges(), api.projectionStatus().catch(() => null),
    ])
    domain.value = (d || []).find((x) => x.id === props.domainId) || null
    stats.value = st
    objects.value = objs || []
    relations.value = rels || []
    // 加载对象详情以获取数据源类型
    await loadObjectSourceTypes()
    actions.value = acts || []
    vocabs.value = vb || []
    shapes.value = sh || []
    cqs.value = cqs_ || []
    void refreshCapabilities()
    objRefresh.value++
    versions.value = vers || []
    projection.value = projectionState
    grants.value = gr || []
    changesAll.value = chg || []
    pendingChanges.value = dedupePendingChanges((chg || []).filter((c) => c.status === 'pending' && (!c.domainId || c.domainId === props.domainId)))
    currentVersion.value = versions.value[0]?.version || ''
    Object.assign(editForm, {
        name: domain.value?.name || '', description: domain.value?.description || '',
        status: domain.value?.status || 'draft', audience: domain.value?.audience || '', ownerName: domain.value?.ownerName || '',
    })
    // 图谱信息面板(建模口径,同时供对象卡片计数);属性明细懒加载给健康分
    api.domainGraph(props.domainId).then((g) => (graph.value = g)).catch(() => (graph.value = null))
}
watch(() => props.domainId, () => reload(), { immediate: true })

// 加载对象数据源类型(从属性 bind 字段提取连接名)
async function loadObjectSourceTypes() {
    const results = await Promise.allSettled(objects.value.map((o) => api.getObject(o.id)))
    const details: Record<string, api.ObjectDetail> = {}
    results.forEach((r, i) => {
        if (r.status === 'fulfilled') details[objects.value[i].id] = r.value
    })
    objDetails.value = { ...objDetails.value, ...details }
}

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
    if (!editForm.name.trim()) {
        MessagePlugin.error(t('kg.common.nameRequired'))
        return
    }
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
    if (!(objForm.name || '').trim()) {
        MessagePlugin.error(t('kg.common.nameRequired'))
        return
    }
    if (objForm.id) await api.updateObject(objForm.id, objForm)
    else await api.createObject(objForm)
    objVisible.value = false
    await reload()
    objRefreshBump()
    MessagePlugin.success(t('kg.common.save'))
}
function openWorkbench(id: string) {
    wbObjectId.value = id
}

function editSelected() {
    if (selObj.value) openObject(selObj.value)
}

function switchFromObj(tabKey: string) {
    tab.value = tabKey
}

watch(fromConnVisible, visible => {
    if (!visible) {
        ++fromConnRequest
        fromConnLoading.value = false
        resetFromConnPreview()
    }
})

async function openFromConn() {
    if (fromConnBusy.value) return
    const seq = ++fromConnRequest
    pickedTables.value = []
    pickerConnsAll.value = []
    resetFromConnPreview()
    fromConnLoading.value = true
    fromConnVisible.value = true
    try {
        const connections = await api.connectionsForPicker()
        if (seq !== fromConnRequest || !fromConnVisible.value) return
        pickerConnsAll.value = connections
        if (!connections.some(c => c.id === fromConnId.value)) fromConnId.value = connections[0]?.id || ''
    } catch {
        if (seq === fromConnRequest) pickerConnsAll.value = []
    } finally {
        if (seq === fromConnRequest) fromConnLoading.value = false
    }
}

// Revalidate the whole selection against authoritative metadata before any
// preview or apply. Returns null when the selection went stale.
async function revalidateFromConn(): Promise<{ connectionId: string; tableNames: string[] } | null> {
    if (!fromConnId.value || !fromConn.value) return null
    const connectionId = fromConnId.value
    const domainId = props.domainId
    const tableNames = selectedImportTables.value.map(table => table!.name)
    const selectionKeys = [...pickedTables.value]
    const previous = fromConn.value
    const seq = ++fromConnRequest
    // Revalidate the entire selection against authoritative metadata before
    // issuing any draft request. Never import a valid subset of a stale set.
    const connections = await api.connectionsForPicker()
    if (seq !== fromConnRequest || !fromConnVisible.value || connectionId !== fromConnId.value || domainId !== props.domainId ||
        JSON.stringify(selectionKeys) !== JSON.stringify(pickedTables.value)) return null
    const current = connections.find(c => c.id === connectionId)
    const sameSource = current && ['name', 'kind', 'dbType', 'database'].every(key =>
        current[key as keyof api.PickerConnection] === previous[key as keyof api.PickerConnection])
    pickerConnsAll.value = connections
    if (!sameSource || !canImportTables(current, tableNames)) {
        MessagePlugin.warning(t('kg.picker.selectionChanged'))
        return null
    }
    return { connectionId, tableNames }
}

function resetFromConnPreview() {
    fromConnStep.value = 'select'
    fromConnPlan.value = null
    fromConnError.value = ''
    pickedCandidates.value = []
}

function candidateKey(c: api.AutoDraftCandidateRelation) {
    return c.sourceTable + '.' + c.sourceColumn
}

// 采纳勾选的命名推断候选：独立端点写入 inferred 草稿关系；成功后重新预览
// 刷新候选（planHash 随草稿变化失效）。
async function adoptCandidates() {
    if (!fromConnPlan.value || fromConnBusy.value || !pickedCandidates.value.length) return
    fromConnBusy.value = true
    fromConnError.value = ''
    try {
        const selection = await revalidateFromConn()
        if (!selection) return
        const plan = fromConnPlan.value
        const picks = (plan.candidates || []).filter((c) => pickedCandidates.value.includes(candidateKey(c)))
        const res = await api.applyAutoDraftCandidates(props.domainId, plan.connectionId, plan.planHash, picks, selection.tableNames)
        MessagePlugin.success(t('kg.obj.auto.candidatesAdopted', { n: res.created }))
        pickedCandidates.value = []
        await reload()
        emit('reload')
        fromConnPlan.value = await api.previewAutoDraft(props.domainId, selection.connectionId, selection.tableNames)
    } catch (err) {
        const status = (err as { status?: number })?.status
        if (status === 409) {
            resetFromConnPreview()
            fromConnError.value = t('kg.obj.auto.stale')
        } else {
            fromConnError.value = (err as { message?: string })?.message || String(err)
        }
        MessagePlugin.error(fromConnError.value)
    } finally {
        fromConnBusy.value = false
    }
}

async function previewFromConn() {
    if (!fromConnId.value || !canPreviewFromConn.value) return
    fromConnBusy.value = true
    fromConnError.value = ''
    try {
        const selection = await revalidateFromConn()
        if (!selection) return
        fromConnPlan.value = await api.previewAutoDraft(props.domainId, selection.connectionId, selection.tableNames)
        fromConnStep.value = 'preview'
    } catch (err) {
        fromConnError.value = (err as { message?: string })?.message || String(err)
        MessagePlugin.error(fromConnError.value)
    } finally {
        fromConnBusy.value = false
    }
}

async function applyFromConn() {
    if (!fromConnPlan.value || fromConnBusy.value) return
    fromConnBusy.value = true
    fromConnError.value = ''
    try {
        const selection = await revalidateFromConn()
        if (!selection) return
        const plan = fromConnPlan.value
        if (plan.connectionId !== selection.connectionId ||
            JSON.stringify([...plan.tables].sort()) !== JSON.stringify([...selection.tableNames].sort())) {
            resetFromConnPreview()
            MessagePlugin.warning(t('kg.obj.auto.selectionChanged'))
            return
        }
        const applied = await api.applyAutoDraft(props.domainId, selection.connectionId, plan.planHash, selection.tableNames)
        MessagePlugin.success(t('kg.obj.auto.applied', {
            o: applied.counts.objectsNew, a: applied.counts.attributesNew, r: applied.counts.relationsNew,
        }))
        fromConnVisible.value = false
        resetFromConnPreview()
        pickedTables.value = []
        await reload()
        emit('reload')
    } catch (err) {
        const status = (err as { status?: number })?.status
        if (status === 409) {
            resetFromConnPreview()
            fromConnError.value = t('kg.obj.auto.stale')
        } else {
            fromConnError.value = (err as { message?: string })?.message || String(err)
        }
        MessagePlugin.error(fromConnError.value)
    } finally {
        fromConnBusy.value = false
    }
}

function confirmFromConn() {
    if (fromConnStep.value === 'select') return previewFromConn()
    return applyFromConn()
}

// ---- 关系 ----
function openRel(r?: Relation, lockedFromId?: string) {
    relLocked.value = !r && !!lockedFromId
    Object.assign(relForm, r || { domainId: props.domainId, name: '', fromObjectId: lockedFromId || '', toObjectId: '', cardinality: 'N:1', viaType: 'fk', viaNote: '', description: '' })
    relVisible.value = true
}
async function saveRel() {
    if (!(relForm.name || '').trim()) {
        MessagePlugin.error(t('kg.common.nameRequired'))
        return
    }
    if (!relForm.fromObjectId || !relForm.toObjectId) {
        MessagePlugin.error(t('kg.rel.fromToRequired'))
        return
    }
    if (relForm.fromObjectId === relForm.toObjectId) {
        MessagePlugin.error(t('kg.rel.sameFromTo'))
        return
    }
    if (relForm.id) await api.updateRelation(relForm.id, relForm)
    else await api.createRelation(relForm)
    relVisible.value = false
    await reload()
    objRefreshBump()
    MessagePlugin.success(t('kg.common.save'))
}
async function removeRel(r: Relation) {
    await api.deleteRelation(r.id)
    await reload()
    objRefreshBump()
}

// ---- 行动(批次A 契约:基本信息/执行绑定/输入参数/前置条件/安全边界) ----
function openAct(a?: Action, lockedTarget?: string) {
    actLocked.value = !a && !!lockedTarget
    // 显式重置全字段:编辑后新建不得残留上一次的 id/表单值
    Object.assign(actForm, {
        id: '', domainId: props.domainId, name: '', targetObjectId: lockedTarget || '',
        targetType: 'connection', binding: 'rules', risk: 'low', approvalRequired: false,
        identity: '', description: '', paramsSchema: [], conditions: [],
    }, a || {})
    actParams.value = a && Array.isArray(a.paramsSchema)
        ? (a.paramsSchema as api.ActionParam[]).map((p) => ({
            ...p,
            // 未绑词表的枚举:已有取值回填到原始输入,避免保存时被空输入覆盖
            enumRaw: p.type === 'enum' && !p.vocabId ? (p.enumValues || []).join('、') : '',
        }))
        : []
    actConds.value = a?.conditions ? a.conditions.map((c) => ({ ...c })) : []
    Object.assign(bindCfg, { source: 'inline', connectionId: '', url: '', method: 'POST', authType: 'none', authData: {}, serviceId: '', toolName: '', table: '', effects: [], where: [] }, a?.bindingConfig || {})
    bindCfg.authData = { ...(a?.bindingConfig?.authData || {}) } // 密钥不回显:读路径本就不带,留空即沿用
    mcpTools.value = []
    mcpMsg.value = ''
    actVisible.value = true
    void loadTargetAttrs(actForm.targetObjectId || '')
    void loadBindingRefs()
}

// api/mcp 绑定所需的引用数据(连接清单、MCP 服务清单),失败静默(选择器为空即可见)
async function loadBindingRefs() {
    try {
        const conns = await api.connectionsForPicker()
        connPickerCache.value = (conns || []).map(c => ({ ...c, structure: c.structure || [] }))
        apiConns.value = connPickerCache.value.filter((x) => x.kind === 'api')
        dbConns.value = connPickerCache.value.filter((x) => x.kind === 'db')
    } catch { apiConns.value = []; dbConns.value = [] }
    try {
        mcpSvcs.value = await api.listMCPServicesLite()
    } catch { mcpSvcs.value = [] }
}

async function discoverMcpTools() {
    if (!bindCfg.serviceId) return
    mcpLoading.value = true
    mcpMsg.value = ''
    mcpTools.value = []
    try {
        mcpTools.value = await api.mcpServiceTools(bindCfg.serviceId)
        if (!mcpTools.value.length) mcpMsg.value = t('kg.action.bindMcpNoTools')
    } catch {
        mcpMsg.value = t('kg.action.bindMcpNoTools')
    } finally {
        mcpLoading.value = false
    }
}

// 按工具 inputSchema 一键预填行动参数(名称/类型/必填/说明)
function prefillFromTool(tl: api.MCPToolLite) {
    const props = tl.inputSchema?.properties || {}
    const required: string[] = tl.inputSchema?.required || []
    const mapType = (ty: string): ActionParam['type'] => (ty === 'number' || ty === 'integer' ? 'number' : ty === 'boolean' ? 'boolean' : 'string')
    const imported = Object.entries(props).map(([name, sch]: [string, any]) => ({
        name,
        label: sch.title || name,
        type: mapType(String(sch.type || 'string')),
        required: required.includes(name),
        desc: sch.description || '',
    }))
    if (imported.length) {
        actParams.value = imported
        mcpMsg.value = t('kg.action.bindMcpImported', { n: imported.length })
    }
}

async function loadTargetAttrs(objectId: string) {
    targetAttrs.value = []
    if (!objectId) return
    try {
        const d = await api.getObject(objectId)
        targetAttrs.value = d.attributes || []
    } catch { /* 属性加载失败时条件编辑器仅无选项 */ }
}

function onActTargetChange(v: string) {
    void loadTargetAttrs(v)
    actConds.value = [] // 换目标后旧条件指向其他对象的属性,清空待重配
}

function addActParam() {
    actParams.value.push({ name: '', label: '', type: 'string' })
}

function addActCond() {
    actConds.value.push({ propertyId: '', propertyName: '', op: 'eq', value: '' })
}

function onCondAttr(c: ActionCondition) {
    const attr = targetAttrs.value.find((x) => x.id === c.propertyId)
    c.propertyName = attr?.name || ''
}

function bindingLabel(b?: string) {
    if (b === 'api') return t('kg.action.bindingAPI')
    if (b === 'mcp') return t('kg.action.bindingMCP')
    return t('kg.action.bindingRules')
}

function actContractCell(_h: unknown, { row }: { row: Action }) {
    const params = Array.isArray(row.paramsSchema) ? (row.paramsSchema as unknown[]).length : 0
    const conds = Array.isArray(row.conditions) ? row.conditions.length : 0
    return `${t('kg.action.paramN', { n: params })} · ${conds} ${t('kg.action.conds')}`
}

function onRiskChange(v: string) {
    if (v === 'high') actForm.approvalRequired = true // 高风险强制审批
}
async function saveAct() {
    if (!(actForm.name || '').trim()) {
        MessagePlugin.error(t('kg.common.nameRequired'))
        return
    }
    // 枚举参数:逗号/顿号/空白分隔的原始输入拆为取值数组;原始输入为空时保留已存取值
    const params = actParams.value.map((p) => {
        if (p.type === 'enum' && !p.vocabId) {
            const raw = (p.enumRaw || '').split(/[,，、\s]+/).map((s) => s.trim()).filter(Boolean)
            const vals = raw.length ? raw : (p.enumValues || [])
            return { ...p, enumValues: vals }
        }
        const { enumRaw: _drop, ...rest } = p
        return rest
    })
    actForm.paramsSchema = params
    actForm.conditions = actConds.value
    actForm.bindingConfig = { ...bindCfg, authData: Object.values(bindCfg.authData || {}).some((v) => v) ? { ...bindCfg.authData } : undefined }
    try {
        if (actForm.id) await api.updateAction(actForm.id, actForm)
        else await api.createAction(actForm)
    } catch (e) {
        MessagePlugin.error(String((e as Error)?.message || e)) // 契约校验错误留在编辑器内修正
        return
    }
    actVisible.value = false
    await reload()
    objRefreshBump()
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
    if (!vocabForm.name.trim()) {
        MessagePlugin.error(t('kg.common.nameRequired'))
        return
    }
    await api.createVocabulary({ domainId: props.domainId, name: vocabForm.name, purpose: vocabForm.purpose, initial: parsedInitial.value || [] })
    vocabVisible.value = false
    await reload()
    MessagePlugin.success(t('kg.common.save'))
}
async function removeVocab(v: { id: string }) {
    await api.deleteVocabulary(v.id)
    await reload()
}



// ---- 约束 ----
async function regen() {
    await api.regenerateShapes(props.domainId, qualityTier.value)
    await reload()
    MessagePlugin.success(t('kg.shape.regen'))
}
async function validate() {
    const r = await api.validateDomain(props.domainId)
    // 实例校验证据:健康分"约束覆盖"维据此解除封顶(F 批次验收:不能永远 100)
    shapeValidated.value = r.conforms && r.validationMode === 'data'
    ttlText.value = `${r.conforms ? t('kg.shape.conforms') : t('kg.shape.notConforms')}\n${t(r.validationMode === 'data' ? 'kg.dw.validationData' : 'kg.dw.validationModelOnly')}\n\n${r.message || ''}\n[${r.source === 'engine' ? t('kg.shape.srcEngine') : t('kg.shape.srcBuiltin')}]`
    ttlVisible.value = true
}
async function openTTL() {
    ttlText.value = await api.domainTTL(props.domainId)
    ttlVisible.value = true
}

// ---- CQ ----
function openCQ(c?: CQ) {
    // Clear old reactive keys and clone the specification; cancelling must not mutate the list.
    Object.keys(cqForm).forEach(key => delete (cqForm as Record<string, unknown>)[key])
    Object.assign(cqForm, c ? JSON.parse(JSON.stringify(c)) : { domainId: props.domainId, question: '', priority: 'P2', category: 'aggregate', note: '', verificationSpec: null })
    cqVisible.value = true
}
async function saveCQ() {
    if (!canEdit.value || cqSaving.value) return
    if (!(cqForm.question || '').trim()) {
        MessagePlugin.error(t('kg.common.questionRequired'))
        return
    }
    const error = verificationSpecError(cqForm.verificationSpec, objects.value, cqAttributes.value)
    if (error) { MessagePlugin.error(t('kg.c1.' + error)); return }
    cqSaving.value = true
    try {
        if (cqForm.id) await api.updateCQ(cqForm.id, cqForm)
        else await api.createCQ(cqForm)
        cqVisible.value = false
        await reload()
        MessagePlugin.success(t('kg.common.save'))
    } catch { MessagePlugin.error(t('kg.c1.saveFailed')) }
    finally { cqSaving.value = false }
}
async function removeCQ(c: CQ) {
    await api.deleteCQ(c.id)
    await reload()
}

// ---- M1 验证规格批量生成:每批 ≤12 条(端点串行跑 LLM+正反验证),循环点到没有未配置为止 ----
const cqGenBusy = ref(false)
const cqGenReport = ref<api.CQGenerationReport | null>(null)
const cqGenRemaining = ref(0)
async function generateVerifications() {
    if (cqGenBusy.value || !canEdit.value) return
    cqGenBusy.value = true
    try {
        for (let i = 0; i < 10; i++) {
            const report = await api.generateCQVerifications(props.domainId)
            cqGenReport.value = report
            await reload()
            cqGenRemaining.value = cqs.value.filter((c) => !c.verificationSpec).length
            if (report.total < 12 || cqGenRemaining.value === 0) break
        }
        const r = cqGenReport.value
        if (r && r.verified > 0) MessagePlugin.success(t('kg.cq.genDone', { ok: r.verified }))
    } catch {
        MessagePlugin.error(t('kg.cq.genFailed'))
    } finally {
        cqGenBusy.value = false
    }
}

// ---- 能力问题语义追溯建议(§5.5) ----
const semDlgVisible = ref(false)
const semCq = ref<api.CQ | null>(null)
const semSuggestions = ref<api.SemanticHit[]>([])
const semPending = ref<api.TraceHit[]>([])
const semSaving = ref(false)
const semAdoptedSet = computed(() => new Set([...(semCq.value?.trace || []).map((h) => `${h.kind}|${h.name}`), ...semPending.value.map((h) => `${h.kind}|${h.name}`)]))

async function openSemSuggest(c: api.CQ) {
    semCq.value = c
    semSuggestions.value = []
    semPending.value = []
    semDlgVisible.value = true
    try {
        semSuggestions.value = (await api.cqSuggest(c.question)).suggestions || []
    } catch {
        semSuggestions.value = []
    }
}

function semKindLabel(ty: string) {
    // 中文文案与关键词追溯(traceCQ)的 kind 一致,采纳去重键才能对上(硬编码同 riskLabel 先例)
    const map: Record<string, string> = { object: '概念', attribute: '属性', relation: '关系' }
    return map[ty] || ty
}

function semKey(s: api.SemanticHit) {
    return semKindLabel(s.type) + '|' + s.name
}

function adoptSem(s: api.SemanticHit) {
    const kind = semKindLabel(s.type)
    semPending.value = [...semPending.value, { kind, name: s.name }]
}

async function saveSemTrace() {
    if (!semCq.value || !semPending.value.length) return
    semSaving.value = true
    try {
        const c = semCq.value
        await api.updateCQWithTrace(c.id, { question: c.question, priority: c.priority, category: c.category, note: c.note }, semPending.value)
        await reload()
        semDlgVisible.value = false
        MessagePlugin.success(t('kg.common.save'))
    } catch (e: any) {
        MessagePlugin.error(String(e?.message || e))
    } finally {
        semSaving.value = false
    }
}


// ---- 授权 ----
function openGrant() {
    Object.assign(grantForm, { subjectType: 'user', subjectId: '', subjectName: '', role: 'viewer' })
    void loadMembers()
    grantVisible.value = true
}
async function saveGrant() {
    if (!(grantForm.subjectId || '').trim()) {
        MessagePlugin.error(t('kg.common.subjectRequired'))
        return
    }
    await api.createGrant(props.domainId, { ...grantForm, subjectName: grantForm.subjectName || grantForm.subjectId } as never)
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
    if (publishing.value) return
    publishing.value = true
    publishBlockers.value = []
    publishError.value = ''
    try {
        const r = await api.publishVersion(changelog.value)
        if (r.published === false || r.blockers?.length) {
            publishBlockers.value = r.blockers || []
            publishError.value = t('kg.dw.publishBlockedDetail', { n: publishBlockers.value.length })
            MessagePlugin.warning(publishError.value)
            return
        }
        pubVisible.value = false
        changelog.value = ''
        if (r.projectionStatus === 'synced' && r.projected) {
            MessagePlugin.success(t('kg.dw.publishOK', { v: r.version }))
        } else {
            MessagePlugin.warning(t(r.projectionStatus === 'unsupported' ? 'kg.dw.publishUnsupported' : 'kg.dw.publishDegraded', { v: r.version }))
        }
    } catch (e: unknown) {
        const error = e as { response?: { data?: { blockers?: api.PublishBlocker[]; message?: string; error?: string } }; message?: string }
        const payload = error.response?.data
        if (Array.isArray(payload?.blockers) && payload.blockers.length) {
            publishBlockers.value = payload.blockers
            publishError.value = t('kg.dw.publishBlockedDetail', { n: payload.blockers.length })
            MessagePlugin.warning(publishError.value)
        } else {
            const detail = typeof payload === 'string'
                ? payload
                : payload?.message || payload?.error || error.message || String(e)
            publishError.value = detail
            MessagePlugin.error(publishError.value)
        }
    } finally {
        publishing.value = false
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
    margin-bottom: 12px;
    font-size: 13px;
    flex-wrap: wrap;

    &__link {
        color: var(--td-brand-color);
        cursor: pointer;
    }

    &__sep {
        color: var(--td-text-color-placeholder);
    }
}

.dw-head {
    display: flex;
    align-items: flex-start;
    justify-content: space-between;
    gap: 12px;
}

.dw-title {
    font-size: 18px;
    font-weight: 600;
}

.dw-sub {
    color: var(--td-text-color-secondary);
    font-size: 13px;
    margin: 2px 0 0;
}

.dw-actions {
    display: flex;
    gap: 8px;
    align-items: center;
    flex-shrink: 0;
}

.dw-rotip {
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 8px 12px;
    border: 1px solid #f0d9a8;
    background: #fdf6ea;
    border-radius: 6px;
    font-size: 12px;
    color: #9c7427;
    margin: 8px 0 4px;
}

/* chip 页签(原型 DW_TABS:胶囊 chip + 小计数) */
.dw-chiprow {
    display: flex;
    gap: 8px;
    flex-wrap: wrap;
    margin: 10px 0 12px;
}

.dw-chip {
    height: 28px;
    padding: 0 12px;
    border-radius: 16px;
    border: 1px solid var(--td-component-border);
    background: var(--td-bg-color-container);
    font-size: 13px;
    color: var(--td-text-color-secondary);
    cursor: pointer;
    display: inline-flex;
    align-items: center;
    gap: 4px;
    transition: all 0.15s ease;

    &:hover {
        border-color: var(--td-brand-color);
        color: var(--td-brand-color);
    }

    &.on {
        background: var(--td-brand-color);
        border-color: var(--td-brand-color);
        color: var(--td-text-color-anti, #fff);
        font-weight: 500;

        .dw-chip__n {
            color: var(--td-text-color-anti, #fff);
        }
    }

    &__n {
        font-size: 11px;
        color: var(--td-text-color-secondary);
    }
}

/* panel(原型 .panel/.panel-hd/.p-title) */
.dw-pmm {
    margin-top: 14px;
    border-top: 1px dashed var(--td-component-stroke);
    padding-top: 10px;
}

.dw-panel {
    background: var(--td-bg-color-container);
    border: 1px solid var(--td-component-stroke);
    border-radius: 10px;
    margin-bottom: 12px;

    &__hd {
        display: flex;
        align-items: center;
        gap: 10px;
        padding: 10px 14px;
        border-bottom: 1px solid var(--td-component-stroke);
    }

    &__title {
        font-size: 14px;
        font-weight: 600;
        display: flex;
        align-items: center;
        gap: 6px;
    }

    &__hint {
        font-size: 11px;
        color: var(--td-text-color-secondary);
        flex: 1;
    }

    &__bd {
        padding: 12px 14px;
    }
}

.dw-pill {
    min-width: 20px;
    height: 18px;
    padding: 0 6px;
    border-radius: 9px;
    background: var(--td-brand-color-light, color-mix(in srgb, var(--td-brand-color) 12%, transparent));
    color: var(--td-brand-color);
    font-size: 11px;
    font-weight: 600;
    display: inline-flex;
    align-items: center;
    justify-content: center;
}

.dw-kvrow {
    display: flex;
    gap: 12px;
    padding: 5px 0;
    font-size: 13px;

    .k {
        width: 90px;
        flex-shrink: 0;
        color: var(--td-text-color-secondary);
    }

    .v {
        color: var(--td-text-color-primary);
    }
}

.dw-iri {
    font-size: 11px;
    background: var(--td-bg-color-secondarycontainer, transparent);
    padding: 1px 6px;
    border-radius: 4px;
}

.dw-subcrumb {
    display: flex;
    align-items: center;
    gap: 8px;
    margin-bottom: 10px;
    font-size: 13px;
}

.dw-tablerows {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(260px, 1fr));
    gap: 6px;
    max-height: 320px;
    overflow: auto;
    padding: 2px;
}

.dw-tablerow {
    display: flex;
    align-items: center;
    gap: 8px;
    border: 1px solid var(--td-component-stroke);
    border-radius: 6px;
    padding: 6px 10px;

    &__meta {
        margin-left: auto;
        font-size: 11px;
        color: var(--td-text-color-secondary);
    }
}

.dw-autoplan {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
    margin-bottom: 8px;
}

.dw-autoplan__list {
    margin: 0 0 8px;
    padding-left: 18px;
    font-size: 12px;
    line-height: 1.8;

    code {
        margin-left: 6px;
        font-size: 11px;
        color: var(--td-text-color-secondary);
    }
}

.dw-autoplan__meta {
    margin-left: 6px;
    font-size: 11px;
    color: var(--td-text-color-secondary);
}

.dw-autoplan__cand {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
    font-size: 12px;
    margin-bottom: 4px;

    code {
        font-size: 11px;
        color: var(--td-text-color-secondary);
    }
}

.dw-autoplan__issues {
    margin: 4px 0 0;
    padding-left: 18px;
    font-size: 12px;
    line-height: 1.8;
}

.dw-autoplan__error {
    margin: 8px 0 0;
    color: var(--td-error-color);
    font-size: 12px;
}

/* gw-stat(原型 .gw-stats) */
.dw-gwstats {
    display: flex;
    gap: 8px;
    flex-wrap: wrap;
}

.dw-gwstat {
    border: 1px solid var(--td-component-stroke);
    border-radius: 8px;
    padding: 8px 14px;
    min-width: 88px;
    text-align: center;

    b {
        font-size: 16px;
        color: var(--td-brand-color);
    }

    &__label {
        font-size: 11px;
        color: var(--td-text-color-secondary);
        margin-top: 2px;
    }
}

.dw-gwstat.is-link {
    cursor: pointer;

    &:hover {
        border-color: var(--td-brand-color);
    }
}

.dw-dist {
    margin-top: 10px;
    display: flex;
    flex-direction: column;
    gap: 6px;

    &__row {
        display: flex;
        align-items: center;
        gap: 8px;
    }

    &__name {
        width: 72px;
        text-align: right;
        flex-shrink: 0;
        font-size: 11px;
        color: var(--td-text-color-secondary);
        overflow: hidden;
        text-overflow: ellipsis;
        white-space: nowrap;
    }

    &__bar {
        height: 8px;
        border-radius: 4px;
        background: var(--td-brand-color-light, color-mix(in srgb, var(--td-brand-color) 12%, transparent));
        flex: 1;
        display: inline-block;
        position: relative;
        overflow: hidden;

        i {
            position: absolute;
            left: 0;
            top: 0;
            bottom: 0;
            border-radius: 4px;
            background: var(--td-brand-color);
        }
    }

    &__num {
        width: 44px;
        font-size: 11px;
    }
}

.dw-cols2 {
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: 12px;
    align-items: stretch;

    @media (max-width: 1000px) {
        grid-template-columns: 1fr;
    }
}

.dw-roletags {
    display: flex;
    gap: 8px;
    flex-wrap: wrap;
}

.dw-rowitem {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 6px 0;

    &__t {
        font-size: 13px;
        flex: 1;
    }
}

.dw-dot {
    width: 8px;
    height: 8px;
    border-radius: 50%;
    flex-shrink: 0;

    &.is-red {
        background: var(--td-error-color);
    }

    &.is-warn {
        background: var(--td-warning-color);
    }
}

/* 发布四步向导步条 */
.dw-psteps {
    display: flex;
    gap: 8px;
    margin-bottom: 12px;
}

.dw-pstep {
    display: flex;
    align-items: center;
    gap: 5px;
    font-size: 12px;
    color: var(--td-text-color-secondary);
    padding: 4px 10px;
    border: 1px solid var(--td-component-stroke);
    border-radius: 14px;

    &.cur {
        border-color: var(--td-brand-color);
        color: var(--td-brand-color);
        font-weight: 600;
    }

    &.done {
        color: var(--td-success-color);
        border-color: color-mix(in srgb, var(--td-success-color) 40%, transparent);
    }

    &__n {
        display: inline-flex;
        align-items: center;
        justify-content: center;
        min-width: 16px;
        height: 16px;
        border-radius: 8px;
        background: var(--td-bg-color-secondarycontainer, #f0f0f0);
        font-size: 11px;
    }
}

.dw-pubbody {
    max-height: 52vh;
    overflow: auto;
}

.dw-pubblock {
    margin: 8px 0 0;
    color: var(--td-error-color);
    font-size: 12px;
}

.dw-pubactions {
    display: flex;
    justify-content: flex-end;
    margin-top: 8px;
}

.dw-pubchecks {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
    padding: 8px 10px;
    border: 1px solid var(--td-component-stroke);
    border-radius: 8px;
    margin-bottom: 10px;

    &__title {
        font-size: 13px;
        font-weight: 600;
        margin-right: 4px;
    }
}

.dw-pubrunning {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 8px 10px;
    border-radius: 8px;
    background: var(--td-bg-color-secondarycontainer);
    color: var(--td-text-color-secondary);
    font-size: 12px;
    margin-bottom: 10px;
}

.dw-pubresult {
    padding: 8px 10px;
    border-radius: 8px;
    margin-bottom: 10px;
    font-size: 12px;

    &--blocked {
        border: 1px solid color-mix(in srgb, var(--td-error-color) 45%, transparent);
        background: color-mix(in srgb, var(--td-error-color) 8%, transparent);
    }

    &--error {
        border: 1px solid var(--td-component-stroke);
        background: var(--td-bg-color-secondarycontainer);
    }

    &__title {
        color: var(--td-error-color);
        font-weight: 600;
        margin-bottom: 6px;
    }

    &__row {
        display: flex;
        align-items: flex-start;
        justify-content: space-between;
        gap: 10px;
        padding: 6px 0;

        &:not(:first-child) {
            border-top: 1px solid color-mix(in srgb, var(--td-error-color) 18%, transparent);
        }

        b {
            display: block;
            font-size: 13px;
        }

        p {
            margin: 2px 0 0;
            color: var(--td-text-color-secondary);
            line-height: 1.5;
        }
    }
}

.dw-verhead {
    display: flex;
    align-items: center;
    gap: 10px;
    flex-wrap: wrap;
    margin-bottom: 10px;

    &__meta {
        font-size: 11px;
        color: var(--td-text-color-secondary);

        code {
            font-size: 11px;
        }
    }
}

/* 健康分条 */
.dw-hbar {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 5px 0;

    &__label {
        width: 110px;
        flex-shrink: 0;
        font-size: 13px;
    }

    &__track {
        flex: 1;
        height: 8px;
        border-radius: 4px;
        background: var(--td-bg-color-secondarycontainer, #f0f0f0);
        display: inline-block;
        position: relative;
        overflow: hidden;

        i {
            position: absolute;
            left: 0;
            top: 0;
            bottom: 0;
            border-radius: 4px;
        }
    }

    &__num {
        width: 32px;
        text-align: right;
        font-size: 13px;
    }
}

.dw-sectitle {
    margin: 14px 0 6px;
    font-size: 13px;
}

.dw-add {
    margin-bottom: 10px;
}

.dw-objgrid {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(220px, 1fr));
    gap: 10px;
}

.dw-obj {
    border: 1px solid var(--td-component-stroke);
    border-radius: 8px;
    padding: 10px 12px;
    cursor: pointer;

    &:hover {
        border-color: var(--td-brand-color);
    }

    &__head {
        display: flex;
        align-items: center;
        gap: 6px;

        b {
            font-size: 13px;
        }
    }

    &__counts {
        margin-top: 4px;
        font-size: 11px;
        color: var(--td-text-color-secondary);
    }
}

.dw-flow {
    font-size: 12px;
}

/* 词表(原型:卡片栅格 + 概念层级树线 + 编号前缀) */
.dw-vocab-grid {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(380px, 1fr));
    gap: 14px;
    align-items: start;
}

.dw-vocab__iri {
    font-size: 12px;
    color: var(--td-text-color-secondary, #666);
}

.vocab-tree {
    padding-left: 2px;
}

.vocab-root {
    display: flex;
    align-items: center;
    gap: 8px;
    font-weight: 600;
    padding: 6px 0;
}

.vocab-node {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 5px 0 5px 22px;
    position: relative;
    cursor: pointer;
}

.vocab-node:hover {
    color: var(--td-brand-color, #0052d9);
}

.vocab-node::before {
    content: '';
    position: absolute;
    left: 8px;
    top: 0;
    bottom: 50%;
    width: 1px;
    background: var(--td-component-stroke, #dcdcdc);
}

.vocab-node::after {
    content: '';
    position: absolute;
    left: 8px;
    top: 50%;
    width: 10px;
    height: 1px;
    background: var(--td-component-stroke, #dcdcdc);
}

.vn-pref {
    font-size: 12px;
    color: var(--td-text-color-placeholder, #999);
    font-family: var(--td-font-family-mono, monospace);
}
</style>

/* 使用指南(SKILL)文档块 */
.dw-skilldoc {
    margin: 0;
    padding: 14px 16px;
    border-radius: 8px;
    border: 1px solid var(--td-component-border);
    background: var(--td-bg-color-container);
    font-size: 12.5px;
    line-height: 1.65;
    white-space: pre-wrap;
    max-height: 62vh;
    overflow: auto;
}

.dw-skilldoc-edit {
    font-family: inherit;
}
