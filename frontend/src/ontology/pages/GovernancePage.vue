<template>
    <div>
        <div class="gv-headrow">
            <div>
                <h2>{{ t('kg.nav.governance') }}</h2>
                <p class="gv-sub">{{ t('kg.gov.subtitle') }}</p>
            </div>
            <div class="gv-headops">
                <t-input v-model="gvSearch" class="gv-search" size="small" clearable :placeholder="t('kg.gov.searchPlaceholder')" />
                <t-dropdown :options="quickActionOptions" trigger="click" @click="handleQuickAction">
                    <t-button size="small" variant="outline" :loading="quickBusy !== ''">⋯ {{ t('kg.gov.quickActions') }}</t-button>
                </t-dropdown>
                <t-button size="small" variant="outline" @click="exportReport">⬇ {{ t('kg.gov.exportReport') }}</t-button>
            </div>
        </div>
        <t-tabs v-model="tab">
            <!-- gv1 校验报告:分级统计卡 + 违规明细 + 发布拦截记录 -->
            <t-tab-panel value="report">
                <template #label>{{ t('kg.gov.report') }}</template>
                <div class="gv-panel">
                    <div class="gv-panel__hd">
                        <h4>{{ t('kg.gov.vioDetail') }}</h4>
                        <div class="gv-pills gv-pills--inline">
                            <button class="gv-pill" :class="{ 'is-on': reportLevel === 'BLOCKER' }" :title="t('kg.gov.clickToFilter')" @click="setLevelFilter('BLOCKER')">
                                {{ t('kg.gov.blocker') }} <b>{{ report?.blockers ?? 0 }}</b>
                            </button>
                            <button class="gv-pill" :class="{ 'is-on': reportLevel === '警告' }" :title="t('kg.gov.clickToFilter')" @click="setLevelFilter('警告')">
                                {{ t('kg.gov.warn') }} <b>{{ report?.warnings ?? 0 }}</b>
                            </button>
                            <button class="gv-pill" :class="{ 'is-on': reportLevel === '提示' }" :title="t('kg.gov.clickToFilter')" @click="setLevelFilter('提示')">
                                {{ t('kg.gov.hint') }} <b>{{ report?.hints ?? 0 }}</b>
                            </button>
                        </div>
                        <div class="gv-panel__hdr">
                            <span class="cn-muted">{{ t('kg.gov.checkedAt') }}: {{ checkedAtText }}</span>
                            <t-button size="small" variant="outline" :loading="validating" @click="loadReport">{{ t('kg.gov.rerun') }}</t-button>
                            <t-button size="small" variant="text" @click="exportViolationsCsv">{{ t('kg.gov.exportCSV') }}</t-button>
                        </div>
                    </div>
                    <div class="gv-panel__sub"><span class="cn-muted">{{ t('kg.gov.vioNote') }}</span></div>
                    <t-table row-key="_k" size="small" :data="visibleRows" :columns="vioCols" max-height="380">
                        <template #level="{ row }">
                            <t-tag size="small" variant="light" :theme="row.level === 'BLOCKER' ? 'danger' : row.level === '警告' ? 'warning' : 'default'">{{ row.level }}</t-tag>
                        </template>
                        <template #op="{ row }">
                            <t-button v-if="row._hintGroup" variant="text" size="small" @click="toggleHint(row._hintGroup)">{{ row._hintOpen ? t('kg.gov.hideDetail') : t('kg.gov.viewDetail') }}</t-button>
                            <t-button v-else-if="row.action === 'fix'" variant="text" size="small" @click="jumpFix(row)">{{ t('kg.gov.goFix') }}</t-button>
                            <t-button v-else-if="row.action === 'mask' && row.attrId" variant="text" size="small" @click="quickMask(row)">{{ t('kg.gov.goMask') }}</t-button>
                            <t-button v-else-if="row.action === 'later'" variant="text" size="small" @click="laterRow(row)">{{ t('kg.gov.later') }}</t-button>
                            <span v-else-if="row._hintChild" class="cn-muted"></span>
                            <span v-else class="cn-muted">{{ t('kg.gov.advice') }}</span>
                        </template>
                    </t-table>
                </div>
                <div class="gv-panel">
                    <div class="gv-panel__hd"><h4>{{ t('kg.gov.publishRecords') }}</h4></div>
                    <div v-for="(p, i) in report?.publishes || []" :key="i" class="gv-rowitem">
                        <t-tag size="small" :theme="p.passed ? 'success' : 'danger'" variant="light">
                            {{ p.passed ? t('kg.gov.passed') : 'BLOCKER' }}
                        </t-tag>
                        <div class="gv-rowitem__main">
                            <div class="gv-rowitem__title">{{ p.title }}</div>
                            <div class="gv-rowitem__sub">{{ p.sub }}</div>
                        </div>
                        <span class="cn-muted">{{ p.passed ? t('kg.gov.effective') : t('kg.gov.blocking') }}</span>
                    </div>
                    <p v-if="!(report?.publishes || []).length" class="gv-empty">{{ t('kg.common.empty') }}</p>
                </div>
            </t-tab-panel>

            <!-- gv2 脱敏与权限:脱敏规则(三态轮换·回写审计)+ 候选 + 可见性矩阵 -->
            <t-tab-panel value="mask">
                <template #label>{{ t('kg.gov.mask') }}</template>
                <div class="gv-cols">
                    <div class="gv-panel">
                        <div class="gv-panel__hd">
                            <h4>{{ t('kg.gov.maskRules') }}</h4>
                            <span class="cn-muted">{{ t('kg.gov.maskCycleNote') }}</span>
                        </div>
                        <t-table row-key="id" size="small" max-height="300" :data="maskRulesView" :columns="maskRuleCols">
                            <template #policy="{ row }">
                                <t-tag size="small" :theme="maskTheme(row.mask)" variant="light">{{ maskLabel(row.mask) }}</t-tag>
                            </template>
                            <template #sample="{ row }">{{ maskSample(row.mask, row.type) }}</template>
                            <template #cycle="{ row }">
                                <t-button variant="text" size="small" :loading="cycling === row.id" @click="cycleMask(row)">{{ t('kg.gov.cycle') }}</t-button>
                            </template>
                        </t-table>
                        <p class="cn-note">{{ t('kg.gov.maskRulesTip') }}</p>
                        <div class="gv-panel__hd" style="margin-top:10px">
                            <h4>{{ t('kg.gov.maskCands') }}</h4>
                            <t-button size="small" variant="text" :loading="maskLoading" @click="loadMaskAll">{{ t('kg.gov.rescan') }}</t-button>
                        </div>
                        <t-table row-key="attrId" size="small" max-height="220" :data="maskCandsView" :columns="maskCandCols">
                            <template #suggest="{ row }">
                                <t-tag size="small" variant="light" :theme="row.suggest === 'hash' ? 'danger' : 'warning'">
                                    {{ row.suggest === 'hash' ? t('kg.object.maskHash') : t('kg.object.maskMask') }}
                                </t-tag>
                            </template>
                            <template #apply="{ row }">
                                <t-dropdown :options="[
                                    { content: t('kg.object.maskMask'), value: 'mask' },
                                    { content: t('kg.object.maskHash'), value: 'hash' },
                                ]" trigger="click" @click="(opt: any) => applyMask(row, String(opt.value))">
                                    <t-button size="small" variant="outline">{{ t('kg.gov.applyMask') }}</t-button>
                                </t-dropdown>
                            </template>
                        </t-table>
                        <p v-if="!maskCandidates.length && !maskLoading" class="gv-empty">{{ t('kg.gov.noMaskCands') }}</p>
                    </div>
                    <div class="gv-panel">
                        <div class="gv-panel__hd">
                            <h4>{{ t('kg.gov.visMatrix') }}</h4>
                            <span class="cn-muted">{{ t('kg.gov.visNote') }}</span>
                        </div>
                        <t-table row-key="object" size="small" max-height="420" :data="visRows" :columns="visCols">
                            <template #admin="{ row }">
                                <t-tag size="small" theme="success" variant="light">{{ row.admin }}</t-tag>
                            </template>
                            <template #biz="{ row }">
                                <t-tag size="small" :theme="row.biz === '脱敏后' ? 'warning' : 'success'" variant="light">{{ row.biz }}</t-tag>
                            </template>
                            <template #agent="{ row }">
                                <t-tag size="small" :theme="row.agent === '脱敏后' ? 'warning' : 'success'" variant="light">{{ row.agent }}</t-tag>
                            </template>
                        </t-table>
                        <p class="cn-note">{{ t('kg.gov.whitelistTip') }}</p>
                    </div>
                </div>
            </t-tab-panel>

            <!-- gv5 对齐与合并:实体去重裁决 + 概念对齐建议 -->
            <t-tab-panel value="align">
                <template #label>
                    {{ t('kg.gov.align') }}
                    <span v-if="alignments.length" class="gv-tabcount">{{ alignments.length }}</span>
                </template>
                <div class="gv-cols">
                    <div class="gv-panel">
                        <div class="gv-panel__hd">
                            <h4>{{ t('kg.gov.dedup') }}</h4>
                            <t-button size="small" variant="text" :loading="alignLoading" @click="loadAlignments">{{ t('kg.gov.rescan') }}</t-button>
                        </div>
                        <div class="gv-panel__sub"><span class="cn-muted">{{ t('kg.gov.dedupNote') }}</span></div>
                        <div v-for="(a, i) in alignmentsView" :key="a.mergeId" class="gv-rowitem">
                            <t-tag size="small" :theme="a.kind === '重名' ? 'danger' : a.kind === '同源绑定' ? 'warning' : 'default'" variant="light">{{ a.kind }}</t-tag>
                            <div class="gv-rowitem__main">
                                <div class="gv-rowitem__title">{{ a.keepName }} ↔ {{ a.mergeName }}</div>
                                <div class="gv-rowitem__sub">{{ a.reason }}<template v-if="a.sharedAttrs"> · {{ t('kg.gov.sharedBinds', { n: a.sharedAttrs }) }}</template> · {{ a.domainName }}</div>
                            </div>
                            <t-button size="small" variant="outline" @click="openMerge(a)">{{ t('kg.gov.adjudicate') }}</t-button>
                            <t-button size="small" variant="text" @click="laterAlign(alignments.indexOf(a))">{{ t('kg.gov.laterShort') }}</t-button>
                        </div>
                        <p v-if="!alignmentsView.length && !alignLoading" class="gv-empty">{{ t('kg.gov.noAlign') }}</p>
                    </div>
                    <div class="gv-panel">
                        <div class="gv-panel__hd">
                            <h4>{{ t('kg.gov.alignSug') }}</h4>
                            <t-tag v-if="alignSugs.length" size="small" variant="light" theme="primary">
                                {{ alignSugs[0].source === 'engine' ? 'engine' : 'builtin' }}
                            </t-tag>
                        </div>
                        <div class="gv-panel__sub"><span class="cn-muted">{{ t('kg.gov.alignSugNote') }}</span></div>
                        <div v-for="(sg, i) in alignSugsView" :key="sg.objectId + sg.targetIRI" class="gv-rowitem">
                            <t-tag size="small" variant="light" :theme="sg.similarity >= 0.85 ? 'primary' : 'default'">
                                {{ t('kg.gov.sim') }} {{ sg.similarity.toFixed(2) }}
                            </t-tag>
                            <div class="gv-rowitem__main">
                                <div class="gv-rowitem__title">{{ sg.objectName }} ←→ {{ sg.targetLabel }}</div>
                                <div class="gv-rowitem__sub">{{ sg.note }} · {{ sg.domainName }}</div>
                            </div>
                            <t-button size="small" variant="outline" :loading="adopting === sg.objectId" @click="adoptSug(sg)">{{ t('kg.gov.adopt') }}</t-button>
                            <t-button size="small" variant="text" @click="laterSug(i)">{{ t('kg.gov.laterShort') }}</t-button>
                        </div>
                        <p v-if="!alignSugsView.length" class="gv-empty">{{ t('kg.gov.alignSugEmpty') }}</p>
                    </div>
                </div>
            </t-tab-panel>

            <!-- gv3 审计与决策:平台操作审计(筛选)+ 决策链回放 -->
            <t-tab-panel value="audit">
                <template #label>{{ t('kg.gov.audit') }}</template>
                <div class="gv-cols">
                    <div class="gv-panel">
                        <div class="gv-panel__hd">
                            <h4>{{ t('kg.gov.auditList') }}</h4>
                            <span class="cn-muted">{{ t('kg.gov.auditNote') }}</span>
                        </div>
                        <div class="gv-pills">
                            <button v-for="f in auditFilters" :key="f.value" class="gv-pill" :class="{ 'is-on': auditFilter === f.value }"
                                @click="auditFilter = f.value">{{ f.label }}</button>
                        </div>
                        <div class="gv-auditlist">
                            <div v-for="a in auditsView" :key="a.id" class="gv-rowitem is-click" @click="showAudit(a)">
                                <div class="gv-rowitem__main">
                                    <div class="gv-rowitem__title">{{ auditTitle(a) }}</div>
                                    <div class="gv-rowitem__sub">{{ fmtTime(a.createdAt) }} · {{ auditCat(a) }} · {{ t('kg.gov.clickDetail') }}</div>
                                </div>
                                <span class="gv-chev">›</span>
                            </div>
                            <p v-if="!auditsView.length" class="gv-empty">{{ t('kg.common.empty') }}</p>
                        </div>
                    </div>
                    <div class="gv-panel">
                        <div class="gv-panel__hd">
                            <h4>{{ t('kg.gov.decisions') }}</h4>
                            <span class="cn-muted">{{ t('kg.gov.decisionsNote') }}</span>
                            <t-button size="small" variant="text" :loading="decLoading" @click="loadDecisions">{{ t('kg.common.refresh') }}</t-button>
                        </div>
                        <div v-for="d in decisionsView" :key="d.id" class="gv-rowitem is-click" @click="openReplay(d)">
                            <i class="gv-dot is-purple"></i>
                            <div class="gv-rowitem__main">
                                <div class="gv-rowitem__title">{{ d.title }}</div>
                                <div class="gv-rowitem__sub">{{ d.sub }}</div>
                            </div>
                            <t-tag size="small" variant="outline">{{ t('kg.gov.replayable') }}</t-tag>
                            <t-button v-if="d.kind === '行动'" size="small" variant="outline" theme="primary"
                                :loading="forkingId === d.id" title="克隆当时的世界,在沙盘里试另一种做法(源库零写入)"
                                @click.stop="forkToSandbox(d)">沙盘分叉</t-button>
                        </div>
                        <p v-if="!decisionsView.length && !decLoading" class="gv-empty">{{ t('kg.gov.noDecisions') }}</p>
                    </div>
                </div>
            </t-tab-panel>

            <!-- gv4 知识缺口:清单 + 采纳(预填建概念入提案流) -->
            <t-tab-panel value="gap">
                <template #label>
                    {{ t('kg.gov.gap') }}
                    <span v-if="gapCount" class="gv-tabcount">{{ gapCount }}</span>
                </template>
                <div class="gv-panel">
                    <div class="gv-panel__hd">
                        <h4>{{ t('kg.gov.gapList') }}</h4>
                        <span class="cn-muted">{{ t('kg.gov.gapNote') }}</span>
                        <t-button size="small" variant="text" :loading="gapLoading" @click="loadGaps">{{ t('kg.gov.rescan') }}</t-button>
                    </div>
                    <div v-for="(g, i) in gapsView" :key="i" class="gv-rowitem" :class="`is-${g.severity}`">
                        <t-tag size="small" variant="light" :theme="g.severity === 'high' ? 'danger' : g.severity === 'mid' ? 'warning' : 'default'">
                            {{ g.severity === 'high' ? t('kg.gov.sevHigh') : g.severity === 'mid' ? t('kg.gov.sevMid') : t('kg.gov.sevLow') }}
                        </t-tag>
                        <div class="gv-rowitem__main">
                            <div class="gv-rowitem__title">{{ g.title }}</div>
                            <div class="gv-rowitem__sub">{{ g.kind }} · {{ g.suggestion }} · {{ g.domainName }}</div>
                        </div>
                        <t-button v-if="g.goTo === 'mask' && g.targetId" size="small" variant="outline" @click="emit('jump', { domainId: g.domainId, tab: 'mask' })">{{ t('kg.gov.goMask') }}</t-button>
                        <t-button v-else size="small" variant="outline" @click="openAdopt(g)">{{ t('kg.gov.adopt') }}</t-button>
                        <t-button size="small" variant="text" @click="emit('jump', { domainId: g.domainId, tab: g.goTo })">{{ t('kg.gov.goto') }}</t-button>
                    </div>
                    <p v-if="!gapsView.length && !gapLoading" class="gv-empty">{{ t('kg.gov.noGaps') }}</p>
                </div>
            </t-tab-panel>
        <t-tab-panel value="approvals">
            <template #label>
                {{ t('kg.gov.approvals') }}
                <span v-if="pendingRuns.length" class="gv-tabcount">{{ pendingRuns.length }}</span>
            </template>
            <div class="gv-panel">
                <div class="gv-panel__hd">
                    <h4>{{ t('kg.gov.runQueue') }} ({{ pendingRuns.length }})</h4>
                    <span class="cn-muted">{{ t('kg.gov.approvalsDesc') }}</span>
                    <t-button size="small" variant="text" @click="loadRuns">{{ t('kg.gov.rescan') }}</t-button>
                </div>
                <t-table v-if="pendingRuns.length" row-key="id" size="small" :data="pendingRunsView" :columns="runCols">
                    <template #status="{ row }"><t-tag size="small" theme="warning" variant="light">{{ t('kg.gov.runPending') }}</t-tag></template>
                    <template #params="{ row }">
                        <code class="run-params">{{ paramsSummary(row) }}</code>
                    </template>
                    <template #op="{ row }">
                        <t-button size="small" theme="primary" variant="outline" :disabled="row.canApprove !== true || !!actingRun"
                            @click="actRun(row, 'approve')">{{ t('kg.gov.runApprove') }}</t-button>
                        <t-button size="small" theme="danger" variant="outline" style="margin-left: 6px" :disabled="!!actingRun"
                            @click="actRun(row, 'reject')">{{ t('kg.gov.runReject') }}</t-button>
                        <div v-if="row.canApprove !== true" class="cn-note">{{ runBlockReason(row) }}</div>
                    </template>
                </t-table>
                <p v-else class="gv-empty">{{ t('kg.gov.runEmpty') }}</p>

                <div class="gv-panel__hd" style="margin-top: 18px">
                    <h4>{{ t('kg.gov.runHistory') }}</h4>
                </div>
                <t-table row-key="id" size="small" :data="historyRunsView" :columns="runHistoryCols">
                    <template #status="{ row }">
                        <t-tag size="small" variant="light" :theme="runTheme(row.status)">{{ t('kg.gov.run' + cap(row.status)) }}</t-tag>
                    </template>
                    <template #params="{ row }">
                        <code class="run-params">{{ paramsSummary(row) }}</code>
                    </template>
                    <template #result="{ row }">{{ resultSummary(row) }}</template>
                    <template #op="{ row }">
                        <t-button v-if="row.canRetry === true || row.status === 'failed' || row.status === 'unknown'" size="small" variant="text"
                            theme="primary" :disabled="row.canRetry !== true || !!retryingId" :loading="retryingId === row.id"
                            @click="retryRun(row)">{{ t('kg.gov.runRetry') }}</t-button>
                        <div v-if="row.canRetry !== true && (row.executionBlockReason || row.status === 'failed' || row.status === 'unknown' || row.status === 'executing')"
                            class="cn-note">{{ runBlockReason(row) }}</div>
                    </template>
                </t-table>
            </div>
        </t-tab-panel>
        <t-tab-panel value="risks">
            <template #label>{{ t('kg.gov.riskReg') }}</template>
            <div class="gv-panel">
                <div class="gv-panel__hd">
                    <h4>{{ t('kg.gov.riskReg') }}</h4>
                    <span class="cn-muted">{{ t('kg.gov.riskRegDesc') }}</span>
                    <t-button size="small" theme="primary" variant="outline" @click="riskOpen()">{{ t('kg.gov.riskNew') }}</t-button>
                    <t-button size="small" variant="text" @click="loadRisks">{{ t('kg.gov.rescan') }}</t-button>
                </div>
                <t-table row-key="id" size="small" :data="risksView" :columns="riskCols">
                    <template #level="{ row }">
                        <t-tag size="small" variant="light" :theme="row.level === 'high' ? 'danger' : row.level === 'mid' ? 'warning' : 'success'">{{ t('kg.gov.riskLevel' + row.level.charAt(0).toUpperCase() + row.level.slice(1)) }}</t-tag>
                    </template>
                    <template #op="{ row }">
                        <t-button size="small" variant="text" theme="primary" @click="riskOpen(row)">{{ t('kg.common.edit') }}</t-button>
                        <t-popconfirm :content="t('kg.gov.riskDelConfirm')" @confirm="riskDel(row)"><t-button size="small" variant="text" theme="danger">{{ t('kg.common.delete') }}</t-button></t-popconfirm>
                    </template>
                </t-table>
                <p v-if="!risks.length" class="gv-empty">{{ t('kg.gov.riskEmpty') }}</p>
            </div>
        </t-tab-panel>
    </t-tabs>

    <!-- 风险登记表编辑弹窗 -->
    <t-dialog v-model:visible="riskVisible" :header="riskForm.id ? t('kg.gov.riskEdit') : t('kg.gov.riskNew')" width="560px" @confirm="riskSave">
        <div class="act-appr">
            <div class="act-appr__sect">{{ t('kg.gov.riskName') }}</div>
            <t-input v-model="riskForm.name" :placeholder="t('kg.gov.riskNamePh')" />
            <div class="act-appr__sect" style="margin-top: 10px">{{ t('kg.gov.riskLevel') }}</div>
            <t-select v-model="riskForm.level" style="width: 200px">
                <t-option value="high" :label="t('kg.gov.riskLevelHigh')" />
                <t-option value="mid" :label="t('kg.gov.riskLevelMid')" />
                <t-option value="low" :label="t('kg.gov.riskLevelLow')" />
            </t-select>
            <div class="act-appr__sect" style="margin-top: 10px">{{ t('kg.gov.riskTriggers') }}</div>
            <t-textarea v-model="riskForm.triggers" :autosize="{ minRows: 2, maxRows: 4 }" :placeholder="t('kg.gov.riskTriggersPh')" />
            <div class="act-appr__sect" style="margin-top: 10px">{{ t('kg.gov.riskPolicyLabel') }}</div>
            <t-textarea v-model="riskForm.policy" :autosize="{ minRows: 3, maxRows: 6 }" :placeholder="t('kg.gov.riskPolicyPh')" />
        </div>
    </t-dialog>

    <!-- 审批弹窗:冻结入参明细 + 意见(正式弹窗,替代 prompt) -->
    <t-dialog v-model:visible="actVisible" :header="(actKind === 'approve' ? t('kg.gov.runApprove') : t('kg.gov.runReject')) + ' · ' + (actTarget?.actionName || '')" width="560px"
        :confirm-btn="{ disabled: actConfirmDisabled, loading: !!actingRun }" @confirm="actConfirm">
        <div class="act-appr">
            <p v-if="actTarget" class="cn-note">{{ t('kg.gov.runIdentity') }}: {{ actTarget.id }}</p>
            <p v-if="actTarget?.modelVersionId" class="cn-note">{{ t('kg.gov.runModelVersion') }}: {{ actTarget.modelVersion || actTarget.modelVersionId }}</p>
            <p v-if="actTarget?.contractHash" class="cn-note">{{ t('kg.gov.runContractHash') }}: {{ actTarget.contractHash }}</p>
            <p v-if="actPreviewLoading" class="cn-note" role="status">{{ t('kg.gov.runPreviewLoading') }}</p>
            <p v-if="actPreviewIssue" class="cn-note" role="alert">{{ actPreviewIssue }}</p>
            <div v-if="actTarget?.actionImpact" class="act-appr__sect">{{ t('kg.gov.runImpact') }}</div>
            <p v-if="actTarget?.actionImpact" class="act-appr__impact">{{ actTarget.actionImpact }}</p>
            <template v-if="actTarget?.riskPolicy">
                <div class="act-appr__sect">{{ t('kg.gov.riskPolicyRef') }} · {{ actTarget.riskPolicy.name }}({{ actTarget.riskPolicy.level }})</div>
                <p class="act-appr__impact act-appr__impact--policy">{{ actTarget.riskPolicy.policy }}</p>
            </template>
            <div class="act-appr__sect">{{ t('kg.gov.runParams') }}</div>
            <table class="act-appr__params">
                <tbody>
                    <tr v-for="r in actParamRows" :key="r.key">
                        <td class="act-appr__k">{{ r.key }}</td>
                        <td class="act-appr__v">{{ r.value }}</td>
                    </tr>
                    <tr v-if="!actParamRows.length">
                        <td class="act-appr__v">{{ t('kg.action.paramNone') }}</td>
                    </tr>
                </tbody>
            </table>
            <template v-if="actPreview">
                <p v-if="actPreview.definitionSource === 'frozen_contract'" class="cn-note">{{ t('kg.gov.runFrozenDefinition') }}</p>
                <p v-if="actPreview.currentData === true || actPreview.dataSource === 'live'" class="cn-note">{{ t('kg.gov.runLiveData') }}</p>
                <p v-else-if="actPreview.dataSource === 'none'" class="cn-note">{{ t('kg.gov.runNoDataPreview') }}</p>
                <div v-if="actPreview.binding === 'rules'" class="act-appr__sect">{{ t('kg.gov.runPreview') }}</div>
                <table v-if="actPreview.binding === 'rules' && previewRows.length" class="act-appr__params">
                    <tbody>
                        <tr>
                            <td class="act-appr__k">{{ t('kg.gov.runPreviewBefore') }}</td>
                            <td class="act-appr__k">{{ t('kg.gov.runPreviewAfter') }}</td>
                        </tr>
                        <tr v-for="r in previewRows" :key="r.key">
                            <td class="act-appr__v">{{ r.before }}</td>
                            <td class="act-appr__v act-appr__after">{{ r.after }}</td>
                        </tr>
                    </tbody>
                </table>
                <div v-if="actPreview.targetSummary" class="act-appr__sect">{{ t('kg.gov.runPreviewTarget') }}</div>
                <code v-if="actPreview.targetSummary" class="act-appr__req">{{ actPreview.method }} {{ actPreview.targetSummary }}</code>
            </template>
            <div class="act-appr__sect">{{ t('kg.gov.runComment') }}</div>
            <t-textarea v-model="actComment" :autosize="{ minRows: 2, maxRows: 4 }" :placeholder="t('kg.gov.runCommentPh')" />
            <div v-if="actKind === 'reject'" class="act-appr__reasons">
                <t-tag v-for="r in ['信息不全,退回补充', '不符合业务规则', '重复提交', '审批权限存疑']" :key="r" size="small"
                    variant="outline" style="cursor: pointer" @click="actComment = r">{{ r }}</t-tag>
            </div>
            <p class="act-appr__hint">{{ actKind === 'approve' ? t('kg.gov.runApproveHint') : t('kg.gov.runRejectHint') }}</p>
        </div>
    </t-dialog>

        <!-- 审计详情弹层 -->
        <t-dialog v-model:visible="auditVisible" :header="t('kg.gov.auditDetail')" width="560px" :footer="false">
            <pre class="gv-json">{{ auditDetailText }}</pre>
            <p class="cn-note">{{ t('kg.gov.auditTip') }}</p>
        </t-dialog>

        <!-- 合并裁决弹层(实体去重) -->
        <t-dialog v-model:visible="mergeVisible" :header="t('kg.gov.mergeTitle')" width="520px"
            :confirm-btn="{ content: t('kg.gov.merge'), theme: 'warning' }" @confirm="doMerge">
            <p class="cn-note">{{ t('kg.gov.mergeConfirmText', { merge: mergePair?.mergeName, keep: mergePair?.keepName }) }}</p>
            <div class="cn-kv"><span class="k">{{ t('kg.gov.alignKeep') }}</span><span class="v"><b>{{ mergePair?.keepName }}</b> · {{ t('kg.gov.mergeKeepHint') }}</span></div>
            <div class="cn-kv"><span class="k">{{ t('kg.gov.alignMerge') }}</span><span class="v"><b>{{ mergePair?.mergeName }}</b> · {{ t('kg.gov.mergeIntoHint') }}</span></div>
            <p class="cn-note">{{ t('kg.gov.mergeAuditNote') }}</p>
        </t-dialog>

        <!-- 决策链回放弹层(六段 + PROV-O) -->
        <t-dialog v-model:visible="replayVisible" :header="replay?.title || t('kg.gov.replayTitle')" width="680px" :footer="false">
            <template v-if="replay">
                <div class="gv-replaytags">
                    <t-tag size="small" theme="primary" variant="light">{{ replay.id.slice(0, 8) }}</t-tag>
                    <t-tag size="small" variant="outline">record_decision · {{ t('kg.gov.replayable') }}</t-tag>
                </div>
                <table class="gv-stagetable">
                    <tbody>
                        <tr v-for="(s, i) in replay.stages" :key="i">
                            <td class="k">{{ s[0] }}</td>
                            <td>{{ s[1] }}</td>
                        </tr>
                    </tbody>
                </table>
                <h4 class="cn-sectitle">{{ t('kg.gov.provTitle') }}</h4>
                <pre class="gv-json">{{ replay.prov }}</pre>
                <t-button size="small" variant="outline" @click="copyProv">{{ t('kg.gov.copyProv') }}</t-button>
            </template>
        </t-dialog>

        <!-- 缺口采纳弹层(预填新建概念) -->
        <t-dialog v-model:visible="adoptVisible" :header="t('kg.gov.adoptTitle')" width="520px" @confirm="doAdopt">
            <p class="cn-note">{{ t('kg.gov.adoptNote') }}</p>
            <t-form label-width="88px">
                <t-form-item :label="t('kg.nav.domains')">
                    <t-select v-model="adoptForm.domainId">
                        <t-option v-for="d in domains" :key="d.id" :value="d.id" :label="d.name" />
                    </t-select>
                </t-form-item>
                <t-form-item :label="t('kg.common.name')"><t-input v-model="adoptForm.title" /></t-form-item>
                <t-form-item :label="t('kg.object.attr')">
                    <t-textarea v-model="adoptForm.attributes" :autosize="{ minRows: 2 }" :placeholder="t('kg.vocab.initial')" />
                </t-form-item>
            </t-form>
        </t-dialog>
    </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { MessagePlugin } from 'tdesign-vue-next'
import * as api from '../api'
import type {
    AlignmentCandidate, AuditEntry, DecisionRow, DomainView, Gap, MaskCandidate, ViolationRow,
} from '../api'

const emit = defineEmits<{ (e: 'jump', payload: { domainId: string; tab: string }): void }>()
const { t } = useI18n()

const tab = ref('report')
// ---- 前端改进(2026-10-22):本页搜索过滤 + 统计卡级别联动 + 快捷操作 + 表级 CSV ----
const gvSearch = ref('')
const reportLevel = ref<'' | 'BLOCKER' | '警告' | '提示'>('')
function setLevelFilter(level: '' | 'BLOCKER' | '警告' | '提示') {
    reportLevel.value = reportLevel.value === level ? '' : level
}
const searchQ = computed(() => gvSearch.value.trim().toLowerCase())
function hitAny(row: unknown, fields: string[]): boolean {
    if (!searchQ.value) return true
    const r = row as Record<string, unknown>
    return fields.some((f) => String(r[f] ?? '').toLowerCase().includes(searchQ.value))
}
const domains = ref<DomainView[]>([])
const report = ref<api.ValidationReport | null>(null)
const validating = ref(false)
const audits = ref<AuditEntry[]>([])
const auditFilter = ref('all')
const auditVisible = ref(false)
const auditDetailText = ref('')
const alignments = ref<AlignmentCandidate[]>([])
const alignLoading = ref(false)
const alignSugs = ref<api.AlignmentSuggestion[]>([])
const laterSugIdx = ref<number[]>([])
const adopting = ref('')
const shownAlignSugs = computed(() => alignSugs.value.filter((_, i) => !laterSugIdx.value.includes(i)))

// ---- 行动审批(批次B 审批闭环) ----
const runs = ref<api.ActionRun[]>([])
const runsLoading = ref(false)
const pendingRuns = computed(() => runs.value.filter((r) => r.status === 'pending'))
const historyRuns = computed(() => runs.value.filter((r) => r.status !== 'pending'))
const actingRun = ref('')

async function loadRuns() {
    runsLoading.value = true
    try {
        runs.value = await api.listActionRuns()
    } finally {
        runsLoading.value = false
    }
}

function paramsSummary(run: api.ActionRun) {
    const p = run.params || {}
    return Object.entries(p).map(([k, v]) => `${k}=${String(v)}`).join(', ') || '—'
}

function resultSummary(run: api.ActionRun) {
    const r = run.result || {}
    const bits: string[] = []
    if (r.detail) bits.push(String(r.detail))
    if (r.httpStatus) bits.push(`HTTP ${r.httpStatus}`)
    if (r.latencyMs) bits.push(`${r.latencyMs}ms`)
    return bits.join(' · ') || '—'
}

function runTheme(status: string) {
    return status === 'success' ? 'success' : status === 'failed' || status === 'unknown' ? 'danger' : status === 'rejected' ? 'default' : 'warning'
}

function runBlockReason(run: api.ActionRun) {
    if (run.executionBlockReason) return run.executionBlockReason
    if (run.status === 'unknown') return t('kg.gov.runUnknownReason')
    if (run.status === 'executing') return t('kg.gov.runExecutingReason')
    if (!run.contractVersion) return t('kg.gov.runLegacyReason')
    return t('kg.gov.runNotAllowed')
}

function notifyRunResult(run: api.ActionRun) {
    if (run.status === 'success') MessagePlugin.success(t('kg.gov.runSuccess'))
    else if (run.status === 'failed') MessagePlugin.error(t('kg.gov.runFailed'))
    else MessagePlugin.warning(run.executionBlockReason || t('kg.gov.run' + cap(run.status)))
}

function cap(s: string) {
    return s.charAt(0).toUpperCase() + s.slice(1)
}

// 审批弹窗(正式):展示冻结入参明细 + 审批意见;驳回时给常用理由快捷项
const actVisible = ref(false)
const actKind = ref<'approve' | 'reject'>('approve')
const actTarget = ref<api.ActionRun | null>(null)
const actComment = ref('')
const REJECT_REASONS = ['信息不全,退回补充', '不符合业务规则', '重复提交', '审批权限存疑']

const actPreview = ref<api.RunPreview | null>(null)
const actPreviewLoading = ref(false)
const actPreviewError = ref('')
let actPreviewRequest = 0
const actPreviewIssue = computed(() => {
    if (actPreviewError.value) return actPreviewError.value
    const preview = actPreview.value
    if (preview?.blockReason || preview?.error) return preview.blockReason || preview.error || ''
    if (actKind.value !== 'approve') return ''
    if (actTarget.value && actTarget.value.canApprove !== true) return runBlockReason(actTarget.value)
    if (preview && (preview.executable !== true || preview.definitionSource !== 'frozen_contract')) return t('kg.gov.runPreviewBlocked')
    return ''
})
const actConfirmDisabled = computed(() => {
    if (!actTarget.value || actingRun.value) return true
    // Reject remains available for legacy contracts and unavailable previews.
    if (actKind.value === 'reject') return false
    return actTarget.value.canApprove !== true || actPreviewLoading.value || !actPreview.value || !!actPreviewIssue.value
})
const previewRows = computed(() => {
    const pv = actPreview.value
    if (!pv?.before && !pv?.after) return []
    const keys = new Set([...Object.keys(pv.before || {}), ...Object.keys(pv.after || {})])
    return [...keys].map((k) => ({ key: k, before: String((pv.before || {})[k] ?? '—'), after: String((pv.after || {})[k] ?? '—') }))
})

async function actRun(run: api.ActionRun, kind: 'approve' | 'reject') {
    if (actingRun.value || (kind === 'approve' && run.canApprove !== true)) return
    const request = ++actPreviewRequest
    actTarget.value = run
    actKind.value = kind
    actComment.value = ''
    actVisible.value = true
    actPreview.value = null
    actPreviewError.value = ''
    actPreviewLoading.value = true
    // Both reads address the durable run, never a mutable workspace action.
    // A generation token also prevents stale responses after reopening one run.
    try {
        const [detail, preview] = await Promise.all([api.getActionRun(run.id), api.previewRun(run.id)])
        if (request !== actPreviewRequest || !actVisible.value) return
        actTarget.value = detail
        actPreview.value = preview
    } catch {
        if (request === actPreviewRequest && actVisible.value) actPreviewError.value = t('kg.gov.runPreviewFailed')
    } finally {
        if (request === actPreviewRequest) actPreviewLoading.value = false
    }
}

const actParamRows = computed(() => {
    const p = actTarget.value?.params || {}
    return Object.entries(p).map(([k, v]) => ({ key: k, value: String(v) }))
})

async function actConfirm() {
    if (!actTarget.value || actConfirmDisabled.value) return
    actingRun.value = actTarget.value.id
    try {
        if (actKind.value === 'approve') {
            const result = await api.approveActionRun(actTarget.value.id, actComment.value)
            notifyRunResult(result)
        } else {
            await api.rejectActionRun(actTarget.value.id, actComment.value)
            MessagePlugin.success(t('kg.gov.runRejectOK'))
        }
        actVisible.value = false
    } catch (e) {
        const msg = String((e as Error)?.message || e)
        MessagePlugin.error(msg.includes('审批权限') ? t('kg.gov.runNoPerm') : msg)
    } finally {
        actingRun.value = ''
        await loadRuns()
    }
}

// 重跑资格由服务端结合冻结契约、执行结果和当前授权计算,不按审批人/状态猜测。
const retryingId = ref('')
async function retryRun(run: api.ActionRun) {
    if (run.canRetry !== true || retryingId.value) return
    retryingId.value = run.id
    try {
        const result = await api.retryActionRun(run.id)
        notifyRunResult(result)
    } catch (e) {
        const msg = String((e as Error)?.message || e)
        MessagePlugin.error(msg.includes('审批权限') ? t('kg.gov.runNoPerm') : msg)
    } finally {
        retryingId.value = ''
        await loadRuns()
    }
}

const runCols = [
    { colKey: 'actionName', title: () => t('kg.gov.runAction'), width: 150 },
    { colKey: 'actionImpact', title: () => t('kg.gov.runImpact'), ellipsis: true },
    { colKey: 'requestedBy', title: () => t('kg.gov.runBy'), width: 130 },
    { colKey: 'requestVia', title: () => t('kg.gov.runVia'), width: 80, cell: (_h: unknown, { row }: any) => (row.requestVia === 'agent' ? '智能体' : '手动') },
    { colKey: 'params', title: () => t('kg.gov.runParams'), cell: 'params' },
    { colKey: 'status', title: () => t('kg.gov.runStatus'), width: 90, cell: 'status' },
    { colKey: 'createdAt', title: () => t('kg.gov.runTime'), width: 160, cell: (_h: unknown, { row }: any) => fmtTime(row.createdAt) },
    { colKey: 'op', title: () => t('kg.common.actions'), width: 170, cell: 'op' },
]
const runHistoryCols = [
    { colKey: 'actionName', title: () => t('kg.gov.runAction'), width: 150 },
    { colKey: 'actionImpact', title: () => t('kg.gov.runImpact'), ellipsis: true },
    { colKey: 'requestedBy', title: () => t('kg.gov.runBy'), width: 120 },
    { colKey: 'params', title: () => t('kg.gov.runParams'), cell: 'params' },
    { colKey: 'status', title: () => t('kg.gov.runStatus'), width: 100, cell: 'status' },
    { colKey: 'result', title: () => t('kg.gov.runResult'), cell: 'result' },
    { colKey: 'approverName', title: () => t('kg.gov.runApprover'), width: 120 },
    { colKey: 'createdAt', title: () => t('kg.gov.runTime'), width: 160, cell: (_h: unknown, { row }: any) => fmtTime(row.createdAt) },
    { colKey: 'op', title: () => t('kg.common.actions'), width: 90, cell: 'op' },
]

async function adoptSug(sg: api.AlignmentSuggestion) {
    adopting.value = sg.objectId
    try {
        await api.adoptAlignment(sg.objectId, sg.targetIRI)
        MessagePlugin.success(t('kg.gov.adoptOK', { a: sg.objectName, b: sg.targetLabel }))
        laterSugIdx.value = [...laterSugIdx.value, alignSugs.value.indexOf(sg)]
    } finally {
        adopting.value = ''
    }
}

function laterSug(i: number) {
    laterSugIdx.value = [...laterSugIdx.value, i]
}
const gaps = ref<Gap[]>([])
const gapLoading = ref(false)
const maskCandidates = ref<MaskCandidate[]>([])
const maskLoading = ref(false)
const maskRules = ref<{ id: string; object: string; name: string; type: string; mask: string; domain: string }[]>([])
const cycling = ref('')
const visRows = ref<{ domain: string; object: string; admin: string; biz: string; agent: string; maskedN: number }[]>([])
const decisionRows = ref<DecisionRow[]>([])
const decLoading = ref(false)
const replayVisible = ref(false)
const replay = ref<{ id: string; title: string; stages: [string, string][]; prov: string } | null>(null)
const mergeVisible = ref(false)
const mergePair = ref<AlignmentCandidate | null>(null)
const adoptVisible = ref(false)
const adoptForm = ref({ domainId: '', title: '', attributes: '' })
const laterAlignIdx = ref<Set<number>>(new Set())
const laterRowKeys = ref<Set<string>>(new Set())

const gapCount = computed(() => gaps.value.filter((g) => g.severity !== 'low').length)
const checkedAtText = computed(() => {
    if (!report.value?.checkedAt) return '—'
    const d = new Date(report.value.checkedAt)
    const now = new Date()
    return d.toDateString() === now.toDateString()
        ? t('kg.ov.today') + ' ' + d.toTimeString().slice(0, 5)
        : `${d.getMonth() + 1}-${d.getDate()} ${d.toTimeString().slice(0, 5)}`
})
const filteredRows = computed(() =>
    (report.value?.rows || [])
        .map((r, i) => ({ ...r, _k: `${i}-${r.target}` }))
        .filter((r) => !laterRowKeys.value.has(r._k))
        .filter((r) => !reportLevel.value || r.level === reportLevel.value)
        .filter((r) => hitAny(r, ['target', 'detail', 'kind', 'domain'])),
)
// 同质建模提示按「约束类型+说明」聚合(实测 60 条里 54 条同文 minLength,
// 淹没 BLOCKER/警告);搜索单个属性时跳过聚合直接列原始行。点击展开明细。
const expandedHints = ref<string[]>([])
function toggleHint(key: string) {
    expandedHints.value = expandedHints.value.includes(key)
        ? expandedHints.value.filter((k) => k !== key)
        : [...expandedHints.value, key]
}
const visibleRows = computed(() => {
    if (searchQ.value) return filteredRows.value
    const out: (api.ViolationRow & { _k: string; _hintGroup?: string; _hintOpen?: boolean; _hintChild?: boolean })[] = []
    const groups = new Map<string, (api.ViolationRow & { _k: string })[]>()
    for (const r of filteredRows.value) {
        if (r.level !== '提示') { out.push(r); continue }
        const key = `${r.kind}\u0000${r.detail}`
        const g = groups.get(key)
        if (g) g.push(r)
        else groups.set(key, [r])
    }
    for (const [key, g] of groups) {
        const doms = [...new Set(g.map((r) => r.domain).filter(Boolean))]
        const domText = doms.length > 1 ? `${doms[0]} ${t('kg.gov.hintDomainMore', { n: doms.length - 1 })}` : doms[0] || ''
        const open = expandedHints.value.includes(key)
        out.push({ ...g[0], target: t('kg.gov.hintAttrs', { n: g.length }), domain: domText,
            _k: 'hint-' + key, _hintGroup: key, _hintOpen: open })
        if (open) for (const r of g) out.push({ ...r, _hintChild: true })
    }
    return out
})
const shownAlignments = computed(() => alignments.value.filter((_, i) => !laterAlignIdx.value.has(i)))

const auditFilters = computed(() => [
    { value: 'all', label: t('kg.chips.all') },
    { value: 'onto', label: t('kg.gov.catOnto') },
    { value: 'gov', label: t('kg.gov.catGov') },
    { value: 'conn', label: t('kg.nav.connections') },
    { value: 'kg', label: t('kg.gov.catAsk') },
])
const filteredAudits = computed(() =>
    audits.value.filter((a) => auditFilter.value === 'all' || auditCat(a) === auditFilter.value),
)

const auditsView = computed(() => filteredAudits.value.filter((a) => hitAny(a, ['target', 'userId', 'action'])))
const maskRulesView = computed(() => maskRules.value.filter((r) => hitAny(r, ['object', 'name', 'mask', 'domain'])))
const maskCandsView = computed(() => maskCandidates.value.filter((r) => hitAny(r, ['objectName', 'attrName', 'domainName', 'suggest'])))
const alignmentsView = computed(() => shownAlignments.value.filter((a) => hitAny(a, ['keepName', 'mergeName', 'reason', 'domainName'])))
const alignSugsView = computed(() => shownAlignSugs.value.filter((sg) => hitAny(sg, ['objectName', 'targetLabel', 'note', 'domainName'])))
const decisionsView = computed(() => decisionRows.value.filter((d) => hitAny(d, ['title', 'sub', 'kind'])))
const gapsView = computed(() => gaps.value.filter((g) => hitAny(g, ['title', 'kind', 'suggestion', 'domainName'])))
const pendingRunsView = computed(() => pendingRuns.value.filter((r) => hitAny(r, ['actionName', 'status', 'requesterName'])))
const historyRunsView = computed(() => historyRuns.value.filter((r) => hitAny(r, ['actionName', 'status', 'requesterName'])))
const risksView = computed(() => risks.value.filter((r) => hitAny(r, ['name', 'level', 'triggers', 'policy'])))

// ---- 快捷操作(头部下拉):聚合现有加载器 ----
const quickActionOptions = computed(() => [
    { content: t('kg.gov.quickRefresh'), value: 'refresh' },
    { content: t('kg.gov.quickValidate'), value: 'validate' },
    { content: t('kg.gov.quickRescan'), value: 'rescan' },
])
const quickBusy = ref('')
async function handleQuickAction(v: unknown) {
    const val = typeof v === 'object' && v !== null ? String((v as { value?: unknown }).value ?? '') : String(v)
    if (!val) return
    quickBusy.value = val
    try {
        if (val === 'refresh') await load()
        else if (val === 'validate') await loadReport()
        else if (val === 'rescan') await Promise.all([loadMaskAll(), loadAlignments(), loadGaps()])
    } finally {
        quickBusy.value = ''
    }
}

// ---- 表级 CSV(当前过滤视图) ----
function exportCsv(name: string, headers: string[], rows: (string | number)[][]) {
    try {
        const esc = (v: unknown) => `"${String(v ?? '').replace(/"/g, '""')}"`
        const csv = '\ufeff' + [headers, ...rows].map((r) => r.map(esc).join(',')).join('\n')
        const url = URL.createObjectURL(new Blob([csv], { type: 'text/csv;charset=utf-8' }))
        const link = document.createElement('a')
        link.href = url
        link.download = `${name}_${new Date().toISOString().slice(0, 10)}.csv`
        link.click()
        URL.revokeObjectURL(url)
        MessagePlugin.success(t('kg.gov.exportOK', { name }))
    } catch {
        MessagePlugin.error(t('kg.gov.exportFailed'))
    }
}
function exportViolationsCsv() {
    exportCsv('governance_violations', ['级别', '域', '目标', '类型', '说明'],
        filteredRows.value.map((r) => [r.level, r.domain, r.target, r.kind, r.detail]))
}
function exportAuditsCsv() {
    exportCsv('governance_audits', ['时间', '分类', '对象', '操作人'],
        auditsView.value.map((a) => [fmtTime(a.createdAt), auditCat(a), auditTitle(a), a.userId || '']))
}
function exportGapsCsv() {
    exportCsv('governance_gaps', ['级别', '类型', '标题', '建议', '域'],
        gapsView.value.map((g) => [g.severity, g.kind, g.title, g.suggestion, g.domainName]))
}
function exportRisksCsv() {
    exportCsv('governance_risks', ['名称', '等级', '触发情形', '控制策略'],
        risksView.value.map((r) => [r.name, r.level, r.triggers, r.policy]))
}

function auditCat(a: AuditEntry): string {
    const act = a.action || ''
    if (act.startsWith('connection.')) return 'conn'
    if (act === 'kg.query') return 'kg'
    if (act.startsWith('grant.') || act === 'gap.adopt' || act === 'proposal.comment') return 'gov'
    return 'onto'
}
function auditTitle(a: AuditEntry) {
    // userId 是 UUID,展示取前 8 位;target 剥掉 "connection:" 等前缀
    const uid = a.userId ? (a.userId.includes('-') ? a.userId.slice(0, 8) : a.userId) : '—'
    const target = (a.target || '').replace(/^[a-z]+:/, '')
    return `${uid} · ${a.action} · ${target}`
}

const vioCols = [
    { colKey: 'level', title: () => t('kg.gov.level'), width: 92, cell: 'level' },
    { colKey: 'target', title: () => t('kg.gov.conceptAttr'), width: 190 },
    { colKey: 'kind', title: () => t('kg.gov.constraint'), width: 96 },
    { colKey: 'detail', title: () => t('kg.common.desc') },
    { colKey: 'domain', title: () => t('kg.nav.domains'), width: 100 },
    { colKey: 'op', title: () => t('kg.common.actions'), width: 96, cell: 'op' },
]

const maskRuleCols = [
    { colKey: 'name', title: () => t('kg.gov.field'), cell: (_h: unknown, { row }: any) => `${row.object}.${row.name}` },
    { colKey: 'mask', title: () => t('kg.gov.policy'), width: 92, cell: 'policy' },
    { colKey: 'sample', title: () => t('kg.gov.sample'), width: 130, cell: 'sample' },
    { colKey: 'scope', title: () => t('kg.gov.scope'), width: 140, cell: (_h: unknown, { row }: any) => (row.mask ? t('kg.gov.scopeMasked') : t('kg.gov.scopePlain')) },
    { colKey: 'cycle', title: () => t('kg.gov.cycleOp'), width: 76, cell: 'cycle' },
]

const maskCandCols = [
    { colKey: 'objectName', title: () => t('kg.dw.objects'), width: 110 },
    { colKey: 'attrName', title: () => t('kg.object.attr'), width: 130 },
    { colKey: 'reason', title: () => t('kg.gov.alignReason'), width: 160 },
    { colKey: 'suggest', title: () => t('kg.gov.suggest'), width: 84, cell: 'suggest' },
    { colKey: 'apply', title: '', width: 92, cell: 'apply' },
]

const visCols = [
    { colKey: 'object', title: () => t('kg.dw.objects'), width: 150 },
    { colKey: 'admin', title: () => t('kg.gov.roleAdmin'), width: 96, cell: 'admin' },
    { colKey: 'biz', title: () => t('kg.gov.roleBiz'), width: 96, cell: 'biz' },
    { colKey: 'agent', title: () => t('kg.gov.roleAgent'), width: 96, cell: 'agent' },
]

async function load() {
    domains.value = (await api.listDomains()) || []
    loadReport()
    loadAudits()
    loadAlignments()
    loadGaps()
    loadMaskAll()
    loadVis()
    loadDecisions()
}
// ---- 风险登记表(借鉴 open_bkn risk_types) ----
const risks = ref<api.RiskType[]>([])
const riskVisible = ref(false)
const riskForm = ref<{ id: string; name: string; level: string; triggers: string; policy: string }>(
  { id: '', name: '', level: 'mid', triggers: '', policy: '' })

const riskCols = computed(() => [
  { colKey: 'name', title: t('kg.gov.riskName') },
  { colKey: 'level', title: t('kg.gov.riskLevel'), cell: 'level', width: 90 },
  { colKey: 'triggers', title: t('kg.gov.riskTriggers'), ellipsis: true },
  { colKey: 'policy', title: t('kg.gov.riskPolicyLabel'), ellipsis: true },
  { colKey: 'op', title: t('kg.common.actions'), cell: 'op', width: 130 },
])

async function loadRisks() {
  risks.value = await api.listRiskTypes()
}

function riskOpen(row?: api.RiskType) {
  riskForm.value = row
    ? { id: row.id, name: row.name, level: row.level, triggers: row.triggers || '', policy: row.policy || '' }
    : { id: '', name: '', level: 'mid', triggers: '', policy: '' }
  riskVisible.value = true
}

async function riskSave() {
  if (!riskForm.value.name.trim()) return
  if (riskForm.value.id) await api.updateRiskType(riskForm.value.id, riskForm.value)
  else await api.createRiskType(riskForm.value)
  riskVisible.value = false
  await loadRisks()
}

async function riskDel(row: api.RiskType) {
  await api.deleteRiskType(row.id)
  await loadRisks()
}

onMounted(load)
onMounted(loadRuns)
onMounted(loadRisks)

async function loadReport() {
    validating.value = true
    try {
        report.value = await api.validationReport()
    } finally {
        validating.value = false
    }
}

async function loadAudits() {
    audits.value = (await api.listAudit()) || []
}

async function loadAlignments() {
    alignLoading.value = true
    try {
        alignments.value = (await api.listAlignments()).candidates || []
        const r = await api.alignmentSuggest()
        alignSugs.value = r.suggestions || []
    } finally {
        alignLoading.value = false
    }
}

async function loadGaps() {
    gapLoading.value = true
    try {
        gaps.value = (await api.listGaps()).gaps || []
    } finally {
        gapLoading.value = false
    }
}

async function loadMaskAll() {
    maskLoading.value = true
    try {
        maskCandidates.value = (await api.listMaskCandidates()).candidates || []
    } finally {
        maskLoading.value = false
    }
    // 脱敏规则清单:全部对象属性(轮换操作直接作用于属性)
    const rows: { id: string; object: string; name: string; type: string; mask: string; domain: string }[] = []
    for (const d of domains.value) {
        const objs = (await api.listObjects(d.id)) || []
        for (const o of objs) {
            const detail = await api.getObject(o.id)
            for (const a of detail.attributes || []) {
                rows.push({ id: a.id, object: o.name, name: a.name, type: a.type, mask: a.mask, domain: d.name })
            }
        }
    }
    maskRules.value = rows
}

async function loadVis() {
    visRows.value = (await api.visibilityMatrix()).rows || []
}

async function loadDecisions() {
    decLoading.value = true
    try {
        decisionRows.value = (await api.decisions()).decisions || []
    } finally {
        decLoading.value = false
    }
}

// gv1 操作
function jumpFix(row: ViolationRow) {
    emit('jump', { domainId: row.domainId, tab: row.goTo === 'shapes' ? 'shapes' : row.goTo })
}
async function quickMask(row: ViolationRow) {
    if (!row.attrId) return
    await api.setAttrMask(row.attrId, 'mask')
    MessagePlugin.success(t('kg.gov.maskApplied', { name: row.target }))
    loadReport()
    loadMaskAll()
}
function laterRow(row: { _k: string }) {
    laterRowKeys.value = new Set([...laterRowKeys.value, row._k])
    MessagePlugin.success(t('kg.gov.laterAdded'))
}
function exportReport() {
    if (!report.value) return
    const blob = new Blob([JSON.stringify(report.value, null, 2)], { type: 'application/json' })
    const url = URL.createObjectURL(blob)
    const a = document.createElement('a')
    a.href = url
    a.download = `governance-report-${new Date().toISOString().slice(0, 10)}.json`
    a.click()
    URL.revokeObjectURL(url)
}

// gv2:三态轮换(明文→掩码→哈希),后端 UpdateAttribute 自动回写审计
async function cycleMask(row: { id: string; mask: string; object: string; name: string }) {
    cycling.value = row.id
    try {
        const next = row.mask === '' ? 'mask' : row.mask === 'mask' ? 'hash' : ''
        await api.setAttrMask(row.id, next as '' | 'mask' | 'hash')
        MessagePlugin.success(t('kg.gov.cycled', { name: `${row.object}.${row.name}`, to: maskLabel(next) }))
        await loadMaskAll()
        loadReport()
    } finally {
        cycling.value = ''
    }
}
async function applyMask(row: MaskCandidate, mask: string) {
    await api.setAttrMask(row.attrId, mask as '' | 'mask' | 'hash')
    MessagePlugin.success(t('kg.gov.maskApplied', { name: `${row.objectName}.${row.attrName}` }))
    await loadMaskAll()
    loadReport()
}
function maskLabel(m: string) {
    return m === 'mask' ? t('kg.object.maskMask') : m === 'hash' ? t('kg.object.maskHash') : t('kg.object.maskNone')
}
function maskTheme(m: string) {
    return m === 'mask' ? 'warning' : m === 'hash' ? 'danger' : 'success'
}
function maskSample(m: string, type = 'string') {
    // The sample belongs to the field's type, not to a phone number. A date
    // column must not preview "13800006688" merely because masking is enabled.
    const kind = (type || 'string').toLowerCase()
    const plain = kind === 'date' ? '2026-01-01'
        : kind === 'boolean' ? 'true'
        : kind === 'decimal' || kind === 'number' ? '1234.56'
        : kind === 'integer' ? '1234'
        : kind === 'enum' ? 'A' : '示例文本'
    if (m === 'mask') {
        return kind === 'date' ? '2026-**-**'
            : kind === 'boolean' ? '***'
            : kind === 'decimal' || kind === 'number' || kind === 'integer' ? '12****56'
            : '示****本'
    }
    if (m === 'hash') return 'a3f****9'
    return plain
}

// gv5:合并裁决
function openMerge(a: AlignmentCandidate) {
    mergePair.value = a
    mergeVisible.value = true
}
async function doMerge() {
    if (!mergePair.value) return
    const { keepId, keepName, mergeId, mergeName } = mergePair.value
    await api.mergeObjects(keepId, mergeId)
    MessagePlugin.success(t('kg.gov.merged', { keep: keepName, merge: mergeName }))
    mergeVisible.value = false
    await loadAlignments()
    loadReport()
}
function laterAlign(i: number) {
    laterAlignIdx.value = new Set([...laterAlignIdx.value, i])
    MessagePlugin.success(t('kg.gov.laterAdded'))
}

// gv3:审计详情 + 决策回放
function showAudit(row: AuditEntry) {
    auditDetailText.value = JSON.stringify(row, null, 2)
    auditVisible.value = true
}
async function openReplay(d: DecisionRow) {
    replay.value = await api.decisionReplay(d.id)
    replayVisible.value = true
}
// 沙盘分叉:行动类决策 → 克隆世界 + 分叉基线检查点,跳转沙盘试替代方案(源库零写入)
const forkingId = ref('')
async function forkToSandbox(d: DecisionRow) {
    if (forkingId.value) return
    forkingId.value = d.id
    try {
        const r = await api.createForkWorld(d.id)
        MessagePlugin.success(`已创建沙盘分叉「${r.world?.name || ''}」:克隆世界 + 分叉基线 T0,可试另一种做法`)
        window.dispatchEvent(new CustomEvent('weknora:sandbox-open', { detail: { worldId: r.world?.id || '' } }))
    } catch (e: any) {
        MessagePlugin.error(e?.message || String(e))
    } finally {
        forkingId.value = ''
    }
}
async function copyProv() {
    if (!replay.value) return
    try {
        await navigator.clipboard.writeText(replay.value.prov)
        MessagePlugin.success(t('kg.gov.provCopied'))
    } catch {
        MessagePlugin.warning(replay.value.prov)
    }
}

// gv4:缺口采纳(预填建概念,落草稿区走提案流)
function openAdopt(g: Gap) {
    adoptForm.value = {
        domainId: g.domainId,
        title: g.title.replace(/「|」/g, '').split('「')[0].slice(0, 40),
        attributes: '',
    }
    adoptVisible.value = true
}
async function doAdopt() {
    const attrs = adoptForm.value.attributes.split(/[\n,，、;；]/).map((s) => s.trim()).filter(Boolean)
    const obj = await api.adoptGap(adoptForm.value.domainId, adoptForm.value.title, attrs)
    MessagePlugin.success(t('kg.gov.adopted', { name: obj.name }))
    adoptVisible.value = false
    await loadGaps()
}

function fmtTime(v: string) {
    const d = new Date(v)
    const now = new Date()
    return d.toDateString() === now.toDateString()
        ? t('kg.ov.today') + ' ' + d.toTimeString().slice(0, 5)
        : `${d.getMonth() + 1}-${d.getDate()} ${d.toTimeString().slice(0, 5)}`
}
</script>

<style lang="less" scoped>
.gv-headrow {
    display: flex;
    align-items: flex-start;
    justify-content: space-between;

    h2 {
        margin: 0;
        font-size: var(--app-text-2xl, 20px);
        font-weight: 600;
    }
}

.gv-headops {
    display: flex;
    align-items: center;
    gap: 8px;
}

.gv-search {
    width: 180px;
}

.gv-sub {
    color: var(--td-text-color-secondary);
    font-size: 13px;
    margin: 4px 0 0;
}

.gv-panel {
    border: 1px solid var(--td-component-stroke);
    border-radius: 8px;
    padding: 14px;
    margin-bottom: 12px;

    &__hd {
        display: flex;
        align-items: center;
        gap: 10px;
        margin-bottom: 10px;

        h4 { margin: 0; font-size: 13px; }
    }

    &__hdr {
        margin-left: auto;
        display: flex;
        align-items: center;
        gap: 10px;
    }

    &__sub { margin: -4px 0 8px; }
}

.gv-cols {
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: 12px;
    align-items: start;
}

.gv-rowitem {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 9px 0;
    border-bottom: 1px solid var(--td-component-stroke);

    &:last-of-type { border-bottom: none; }

    &.is-click { cursor: pointer; }

    &.is-high { border-left: 3px solid var(--td-error-color); padding-left: 10px; }
    &.is-mid { border-left: 3px solid var(--td-warning-color); padding-left: 10px; }
    &.is-low { border-left: 3px solid var(--td-component-stroke); padding-left: 10px; }

    &__main { flex: 1; min-width: 0; }

    &__title { font-size: 13px; font-weight: 600; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }

    &__sub {
        color: var(--td-text-color-secondary);
        font-size: 12px;
        margin-top: 2px;
        overflow: hidden;
        text-overflow: ellipsis;
        white-space: nowrap;
    }
}

.gv-dot {
    width: 8px;
    height: 8px;
    border-radius: 50%;
    flex-shrink: 0;

    &.is-purple { background: var(--app-accent-purple, #8c6fd1); }
}

.gv-chev { color: var(--td-text-color-secondary); }

.gv-pills {
    display: flex;
    gap: 6px;
    margin-bottom: 10px;
    flex-wrap: wrap;
}

/* 明细表头内的紧凑统计 pill(替代原顶部大统计卡):不占行、直接联动过滤 */
.gv-pills--inline {
    margin-bottom: 0;
}

/* 页签计数:小号上标胶囊,紧跟文字之后不压字(替代 t-badge 的绝对定位叠字) */
.gv-tabcount {
    display: inline-block;
    margin-left: 5px;
    min-width: 14px;
    padding: 0 5px;
    border-radius: 9px;
    background: var(--td-error-color);
    color: #fff;
    font-size: 10px;
    line-height: 16px;
    font-weight: 400;
    text-align: center;
    vertical-align: 2px;
}

.gv-pill b {
    font-weight: 600;
    margin-left: 2px;
}

.gv-pill {
    border: 1px solid var(--td-component-stroke);
    background: var(--td-bg-color-container);
    border-radius: 14px;
    padding: 3px 12px;
    font-size: 12px;
    cursor: pointer;

    &.is-on {
        background: var(--td-brand-color);
        border-color: var(--td-brand-color);
        color: #fff;
    }
}

.gv-auditlist { max-height: 420px; overflow: auto; }

.gv-empty {
    color: var(--td-text-color-secondary);
    font-size: 13px;
}

.gv-json {
    max-height: 320px;
    overflow: auto;
    font-size: 12px;
    background: var(--td-bg-color-secondarycontainer, #f6f6f6);
    padding: 12px;
    border-radius: 8px;
    white-space: pre-wrap;
    margin-bottom: 8px;
}

.gv-replaytags { display: flex; gap: 8px; margin-bottom: 10px; }

.gv-stagetable {
    width: 100%;
    border-collapse: collapse;
    font-size: 13px;

    td { border-bottom: 1px solid var(--td-component-stroke); padding: 8px 10px; vertical-align: top; }

    .k {
        width: 96px;
        color: var(--td-text-color-secondary);
        white-space: nowrap;
    }
}

.cn-note {
    color: var(--td-text-color-secondary);
    font-size: 12px;
    margin: 6px 0;
}

.cn-muted {
    color: var(--td-text-color-secondary);
    font-size: 12px;
}

.cn-kv {
    display: flex;
    gap: 10px;
    padding: 3px 0;
    font-size: 13px;

    .k { color: var(--td-text-color-secondary); width: 88px; flex-shrink: 0; }
    .v { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
}

.cn-sectitle {
    margin: 14px 0 8px;
    font-size: 13px;
}
.run-params {
    font-size: 12px;
    color: var(--td-text-color-secondary, #666);
}
.act-appr__sect {
    font-weight: 600;
    margin: 10px 0 6px;
}

.act-appr__impact {
    margin: 0 0 6px;
    padding: 8px 10px;
    border-radius: 6px;
    background: var(--td-warning-color-1, #fdf3e6);
    color: var(--td-warning-color-7, #a06a00);
    font-size: 12.5px;
    line-height: 1.5;
}

.act-appr__impact--policy {
    background: var(--td-danger-color-1, #fdecee);
    color: var(--td-danger-color-7, #b4232f);
}

.act-appr__params {
    width: 100%;
    border-collapse: collapse;
    font-size: 12px;
}

.act-appr__params td {
    border: 1px solid var(--td-component-border, #e0e0e0);
    padding: 6px 10px;
}

.act-appr__k {
    width: 40%;
    color: var(--td-text-color-secondary, #666);
    font-family: monospace;
}

.act-appr__reasons {
    display: flex;
    gap: 6px;
    flex-wrap: wrap;
    margin-top: 8px;
}

.act-appr__hint {
    margin-top: 10px;
    font-size: 12px;
    color: var(--td-text-color-placeholder, #999);
}
.act-appr__after {
    color: var(--td-brand-color, #0052d9);
    font-weight: 600;
}

.act-appr__req {
    display: block;
    font-size: 12px;
    padding: 6px 8px;
    background: var(--td-bg-color-secondarycontainer, #f3f3f3);
    border-radius: 4px;
    word-break: break-all;
}
</style>
