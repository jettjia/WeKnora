<template>
    <div>
        <div class="cn-headrow">
            <div>
                <h2>{{ t('kg.nav.connections') }}</h2>
                <p class="cn-sub">{{ t('kg.conn.subtitle') }}</p>
            </div>
            <t-button theme="primary" size="small" @click="openWizard()">＋ {{ t('kg.conn.add') }}</t-button>
        </div>

        <!-- 结构变更黄条(平台只提示,绝不代改) -->
        <div v-if="staleHint" class="cn-stale">
            <span>⚠</span><span>{{ staleHint }}</span>
        </div>

        <!-- 类型筛选 chips(全部/数据库/API/文件/知识库) -->
        <div class="cn-chips">
            <button v-for="k in kindChips" :key="k.value" class="cn-chipbtn" :class="{ 'is-on': filter === k.value }"
                @click="filter = k.value">{{ k.label }}</button>
        </div>

        <!-- 卡片网格:图标块+名称 / 摘要行 / 状态 tags / 两行底部 / ⋯菜单 -->
        <div class="cn-grid">
            <div v-for="c in filtered" :key="c.id" class="cn-card" @click="openDetail(c)">
                <t-dropdown :options="cardMenu(c)" trigger="click" @click="(opt: any) => onCardMenu(String(opt.value), c)">
                    <button class="cn-card__more" @click.stop>⋯</button>
                </t-dropdown>
                <div class="cn-card__head">
                    <span class="cn-iconblock" :class="`ic-${c.kind}`" v-html="kindIcon(c.kind)"></span>
                    <span class="cn-card__title">{{ c.name }}</span>
                </div>
                <p class="cn-card__desc">{{ kindLabel(c.kind) === t('kg.chips.api') ? 'REST' : c.dbType.toUpperCase() }} · {{ hostText(c) }}</p>
                <div class="cn-card__tags">
                    <t-tag size="small" :theme="statusTheme(c.status)" variant="light">
                        <i class="cn-dot" :class="dotClass(c)"></i>{{ statusLabel(c.status) }}
                    </t-tag>
                    <t-tag size="small" variant="outline">{{ kindLabel(c.kind) }}</t-tag>
                    <t-tag size="small" variant="light" :theme="c.kind === 'file' ? 'warning' : 'default'">{{ capLabel(c.kind) }}</t-tag>
                    <t-tag v-if="c.status === 'fail'" size="small" theme="danger" variant="light">{{ t('kg.conn.affectsPush') }}</t-tag>
                </div>
                <div class="cn-card__bottom">
                    <template v-if="c.kind === 'kb'">
                        <span>{{ t('kg.conn.kbIngest') }}</span>
                        <span>{{ fmtTime(c.structureAt) }}</span>
                    </template>
                    <template v-else>
                        <span>{{ t('kg.conn.snapshotMapped', { n: c.totalTables ?? 0, x: c.mappedTables ?? 0, y: mappedPct(c) }) }}</span>
                        <span>{{ t('kg.conn.readAt', { t: fmtTime(c.structureAt) }) }}</span>
                    </template>
                </div>
            </div>
            <p v-if="!filtered.length" class="cn-empty">{{ t('kg.common.empty') }}</p>
        </div>

        <!-- 底部常驻:为什么这里没有「同步」? -->
        <div class="cn-doctrine">
            <b>{{ t('kg.conn.whyTitle') }}</b>　{{ t('kg.conn.whyNoSync') }}
        </div>

        <!-- 连接详情抽屉(560px,SettingDrawer 范式) -->
        <t-drawer v-model:visible="detailVisible" size="560px" :footer="false">
            <template #header>
                <div class="cn-dwhead">
                    <span class="cn-iconblock" :class="`ic-${detail?.kind}`" v-html="kindIcon(detail?.kind || 'db')"></span>
                    <b>{{ detail?.name }}</b>
                </div>
            </template>
            <template v-if="detail">
                <!-- 连接信息 -->
                <h4 class="cn-sectitle">{{ t('kg.ov.connHealth') === '' ? '' : t('kg.dw.connInfo') }}</h4>
                <div class="cn-kv"><span class="k">{{ t('kg.conn.dbType') }}</span><span class="v">{{ kindLabel(detail.kind) === t('kg.chips.api') ? 'REST' : detail.dbType.toUpperCase() }}</span></div>
                <div class="cn-kv"><span class="k">{{ t('kg.conn.hostAddr') }}</span><span class="v">{{ hostText(detail) }}</span></div>
                <div class="cn-kv">
                    <span class="k">{{ t('kg.common.status') }}</span>
                    <span class="v">
                        <t-tag size="small" :theme="statusTheme(detail.status)" variant="light"><i class="cn-dot" :class="dotClass(detail)"></i>{{ statusLabel(detail.status) }}</t-tag>
                        <t-button size="small" variant="text" :loading="testing" @click="test(detail.id)">{{ t('kg.conn.retest') }}</t-button>
                    </span>
                </div>
                <div class="cn-kv"><span class="k">{{ t('kg.ov.dataPlace') }}</span><span class="v">{{ t('kg.conn.placeNote') }}</span></div>
                <div class="cn-kv"><span class="k">{{ t('kg.conn.capability') }}</span><span class="v"><t-tag size="small" variant="light" :theme="detail.kind === 'file' ? 'warning' : 'default'">{{ capLabel(detail.kind) }}</t-tag></span></div>

                <!-- 认证(API 连接,密钥不回显) -->
                <template v-if="detail.kind === 'api'">
                    <h4 class="cn-sectitle">{{ t('kg.conn.auth') }}</h4>
                    <div class="cn-kv">
                        <span class="k">{{ t('kg.conn.authType') }}</span>
                        <span class="v">
                            <t-tag size="small" variant="outline">{{ authLabel(detail.authType) }}</t-tag>
                            <span class="cn-muted">🔐 {{ t('kg.conn.authEnc') }}<template v-if="detail.authUpdatedAt"> · {{ t('kg.conn.authUpdated', { t: fmtTime(detail.authUpdatedAt) }) }}</template></span>
                            <t-button size="small" variant="text" @click="startEdit(detail!)">{{ t('kg.conn.updateAuth') }}</t-button>
                        </span>
                    </div>
                    <p class="cn-note">{{ t('kg.conn.apiShapeHint') }}</p>
                </template>

                <!-- 知识库:知识入库情况 -->
                <template v-if="detail.kind === 'kb'">
                    <h4 class="cn-sectitle">{{ t('kg.conn.kbIngestTitle') }}</h4>
                    <p class="cn-note">{{ t('kg.conn.kbIngestNote') }}</p>
                </template>

                <!-- 被本体引用 -->
                <template v-if="detail.kind !== 'kb'">
                    <h4 class="cn-sectitle">{{ t('kg.conn.refsTitle') }} <span class="cn-pill">{{ (detail.refs || []).length }} {{ t('kg.ov.items') }}</span></h4>
                    <div class="cn-reftags">
                        <t-tag v-for="r in detail.refs || []" :key="r" size="small" variant="outline">{{ r }}</t-tag>
                        <span v-if="!(detail.refs || []).length" class="cn-muted">{{ t('kg.common.empty') }}</span>
                    </div>

                    <!-- 结构快照:表/端点 | 列数 | 映射状态 | 脱敏 -->
                    <h4 class="cn-sectitle">{{ t('kg.conn.snapTitle') }} <span class="cn-muted cn-plain">{{ t('kg.conn.snapSub', { t: fmtTime(detail.structureAt) }) }}</span></h4>
                    <t-table row-key="name" size="small" max-height="260" :data="detail.tableMeta || []" :columns="snapCols">
                        <template #mapped="{ row }">
                            <t-tag size="small" :theme="row.mapped ? 'success' : 'warning'" variant="light">
                                {{ row.mapped ? t('kg.conn.mappedYes') : t('kg.conn.mappedNo') }}
                            </t-tag>
                        </template>
                        <template #sensitive="{ row }">
                            <t-tag v-for="sc in row.sensitive || []" :key="sc" size="small" theme="danger" variant="light">{{ sc }}</t-tag>
                        </template>
                    </t-table>
                    <p class="cn-note">{{ t('kg.conn.snapNote') }}</p>

                    <!-- 重新读取结构:四段进度 + 差异结论 -->
                    <div v-if="opVisible" class="cn-op">
                        <div class="cn-op__row"><span class="cn-spin">◌</span><span>{{ opStage }}</span></div>
                        <div class="cn-op__bar"><div class="cn-op__fill" :style="{ width: opPct + '%' }"></div></div>
                    </div>
                    <p v-if="diffSummary" class="cn-diff">✓ {{ diffSummary }}</p>
                    <p v-if="diffNeedsFix" class="cn-stale cn-stale--inline">⚠ {{ t('kg.conn.staleCheck') }}</p>
                    <div v-if="structureChecks[0]?.diff?.affectedBindings?.length" class="cn-reftags">
                        <span class="cn-muted">{{ t('kg.conn.affectedBindings', { n: structureChecks[0].diff.affectedBindings.length }) }}</span>
                        <t-tag v-for="binding in structureChecks[0].diff.affectedBindings" :key="binding.attributeId" size="small" theme="warning" variant="light">
                            {{ binding.objectName }}.{{ binding.attributeName }}
                        </t-tag>
                    </div>
                    <div v-if="structureDrifts.some((event) => event.status === 'active')" class="cn-stale cn-stale--inline">
                        <strong>{{ t('kg.conn.driftQueriesBlocked') }}</strong>
                        <div v-for="event in structureDrifts.filter((item) => item.status === 'active')" :key="event.id" class="cn-check-history__row">
                            <span>{{ event.sourcePath }}</span>
                            <span>{{ t(`kg.conn.driftType.${event.driftType}`) }}</span>
                        </div>
                    </div>
                    <h4 class="cn-sectitle">{{ t('kg.conn.checkHistory') }}</h4>
                    <div v-if="structureChecks.length" class="cn-check-history">
                        <div v-for="check in structureChecks" :key="check.id" class="cn-check-history__row">
                            <span>{{ fmtTime(check.checkedAt) }}</span>
                            <span>{{ check.status === 'failed' ? t('kg.conn.checkFailed') : (check.diff?.summary || t('kg.conn.checkNoDiff')) }}</span>
                        </div>
                    </div>
                    <p v-else class="cn-muted">{{ t('kg.conn.checkEmpty') }}</p>
                </template>

                <!-- 纳入建模候选范围(多选) -->
                <template v-if="detail.kind === 'db'">
                    <h4 class="cn-sectitle">{{ t('kg.conn.scopeTitle') }}</h4>
                    <t-select v-model="scopeTables" multiple :min-collapsed-num="6" size="small">
                        <t-option v-for="tm in detail.tableMeta || []" :key="tm.name" :value="tm.name" :label="tm.name" />
                    </t-select>
                    <p class="cn-note">{{ t('kg.conn.scopeNote') }}</p>
                    <t-button size="small" variant="outline" @click="saveTables">{{ t('kg.common.save') }}</t-button>
                </template>
            </template>

            <!-- 底部操作 -->
            <template #footer v-if="detail">
                <div class="cn-dwft">
                    <t-button size="small" variant="outline" @click="startEdit(detail!)">{{ t('kg.conn.editConn') }}</t-button>
                    <t-button size="small" variant="outline" :loading="testing" @click="test(detail.id)">{{ t('kg.conn.test') }}</t-button>
                </div>
            </template>
        </t-drawer>

        <!-- 添加连接 = 全屏 4 步向导(§5.2 fswiz 范式) -->
        <teleport to="body">
            <div v-if="wizardVisible" class="fswiz">
                <div class="fswiz__hd">
                    <div class="fswiz__title">{{ editMode ? t('kg.conn.editConn') : t('kg.conn.wizTitle') }}</div>
                    <span class="cn-muted">{{ t('kg.conn.wizSub') }}</span>
                    <button class="fswiz__x" @click="wizardVisible = false">✕</button>
                </div>
                <!-- 步骤条 -->
                <div class="fswiz__steps">
                    <template v-for="(s, i) in wizSteps" :key="s">
                        <div class="fstep" :class="{ 'is-cur': step === i + 1, 'is-done': step > i + 1 }">
                            <span class="fstep__n">{{ step > i + 1 ? '✓' : i + 1 }}</span>{{ s }}
                        </div>
                        <span v-if="i < wizSteps.length - 1" class="fstep__line" :class="{ 'is-done': step > i + 1 }"></span>
                    </template>
                </div>

                <div class="fswiz__bd">
                    <!-- ① 选类型:精选 + 折叠(协议兼容) + 置灰(评估中) -->
                    <div v-if="step === 1">
                        <p class="cn-seclabel">{{ t('kg.conn.pickedTypes') }}</p>
                        <div class="cn-typegrid">
                            <div v-for="tp in pickedTypes" :key="tp.key" class="cn-typecard" :class="{ 'is-on': isTypePicked(tp) }" @click="pickType(tp)">
                                <span class="cn-iconblock" :class="`ic-${tp.cat}`" v-html="kindIcon(tp.cat)"></span>
                                <div class="cn-typecard__txt"><b>{{ tp.name }}</b><span>{{ tp.desc }}</span></div>
                                <span class="cn-typecard__check" v-if="isTypePicked(tp)">✓</span>
                            </div>
                        </div>
                        <p class="cn-seclabel">{{ t('kg.conn.moreTypes') }}</p>
                        <div class="cn-typegrid">
                            <div v-for="tp in moreTypes" :key="tp.key" class="cn-typecard" :class="{ 'is-on': isTypePicked(tp), 'is-disabled': !tp.ok }"
                                @click="tp.ok && pickType(tp)">
                                <span class="cn-iconblock ic-db" v-html="kindIcon('db')"></span>
                                <div class="cn-typecard__txt"><b>{{ tp.name }}</b><span>{{ tp.ok ? tp.desc : t('kg.conn.evaluating') }}</span></div>
                                <span class="cn-typecard__check" v-if="isTypePicked(tp)">✓</span>
                            </div>
                        </div>
                    </div>

                    <!-- ② 连接配置:按类型动态表单;API 六认证动态区 -->
                    <div v-else-if="step === 2">
                        <t-form label-width="110px">
                            <t-form-item :label="t('kg.common.name')"><t-input v-model="form.name" /></t-form-item>
                            <template v-if="form.kind === 'db'">
                                <t-form-item :label="t('kg.conn.host')"><t-input v-model="form.host" /></t-form-item>
                                <t-form-item :label="t('kg.conn.port')"><t-input-number v-model="form.port" :min="0" :max="65535" style="width: 160px" /></t-form-item>
                                <t-form-item :label="databaseLabel"><t-input v-model="form.database" /></t-form-item>
                                <t-form-item :label="t('kg.conn.username')"><t-input v-model="form.username" /></t-form-item>
                                <t-form-item :label="t('kg.conn.password')"><t-input v-model="form.password" type="password" /></t-form-item>
                                <p class="cn-note">{{ t('kg.conn.readonlyAccount') }}</p>
                            </template>
                            <template v-else-if="form.kind === 'api'">
                                <t-form-item label="URL"><t-input v-model="form.url" /></t-form-item>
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
                                    <t-form-item :label="t('kg.conn.authExpire')"><t-input v-model="authData.expire" placeholder="2026-12-31" /></t-form-item>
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
                                <t-form-item :label="t('kg.conn.fileLabel')"><input type="file" accept=".xlsx,.csv" @change="onFilePick" /></t-form-item>
                                <p v-if="fileTables.length" class="cn-note">✓ {{ t('kg.conn.fileParsed', { n: fileTables.length }) }}</p>
                                <t-form-item v-if="fileTables.length && isCSVFile" label="导入选项">
                                    <t-checkbox v-model="importToDuckDB">导入数据到 DuckDB（自动创建对象和属性）</t-checkbox>
                                    <p class="cn-note" style="margin-top: 4px;">勾选后，CSV 数据将导入 DuckDB 并自动创建业务对象，智能体可直接查询</p>
                                </t-form-item>
                                <div v-if="csvImportResult" class="cn-done-tip">
                                    <b>✓ CSV 导入成功</b>
                                    <p>表名: {{ csvImportResult.tableName }} | 行数: {{ csvImportResult.rowCount }} | 列数: {{ csvImportResult.columnCount }}</p>
                                </div>
                            </template>
                            <template v-else-if="form.kind === 'kb'">
                                <t-form-item :label="t('kg.chips.kb')">
                                    <t-select v-model="form.kbId" :placeholder="t('kg.conn.kbPick')">
                                        <t-option v-for="kb in kbList" :key="kb.id" :value="kb.id" :label="`${kb.name}(${kb.documents})`" />
                                    </t-select>
                                </t-form-item>
                                <p class="cn-note">{{ t('kg.conn.kbNote') }}</p>
                            </template>
                        </t-form>
                        <t-button variant="outline" size="small" :loading="testing" @click="testDraft">{{ t('kg.conn.test') }}</t-button>
                        <p v-if="draftStatus" class="cn-diff">✓ {{ t('kg.conn.testOK') }}</p>
                    </div>

                    <!-- ③ 选择表:搜索 + 分页,只读表目录,不爆扫字段 -->
                    <div v-else-if="step === 3">
                        <template v-if="form.kind === 'db'">
                            <div class="preview-toolbar">
                                <t-input
                                    v-model="tablePreviewSearch"
                                    clearable
                                    :placeholder="t('kg.conn.previewSearchPh')"
                                    @change="searchTablePreviews"
                                />
                                <t-select v-model="tablePreviewPageSize" class="preview-size" size="small" @change="loadTablePreviews(1, tablePreviewPageSize)">
                                    <t-option :value="20" label="20 / 页" />
                                    <t-option :value="50" label="50 / 页" />
                                    <t-option :value="100" label="100 / 页" />
                                </t-select>
                                <t-button variant="outline" size="small" @click="selectCurrentPreviewPage">全选本页</t-button>
                                <t-button variant="text" size="small" @click="clearCurrentPreviewPage">清空本页</t-button>
                            </div>

                            <div v-if="selectedTables.length" class="preview-selected-block">
                                <span class="preview-selected-label">{{ t('kg.conn.previewSelected', { n: selectedTables.length }) }}</span>
                                <div class="preview-selected-tags">
                                    <t-tag
                                        v-for="name in selectedTables"
                                        :key="name"
                                        size="small"
                                        closable
                                        theme="primary"
                                        variant="light"
                                        max-width="160"
                                        @close="removeSelectedTable(name)"
                                    >{{ name }}</t-tag>
                                </div>
                            </div>

                            <div class="preview-list" v-if="tablePreviewLoading">
                                <div class="cn-op__row"><span class="cn-spin">◌</span><span>{{ t('kg.conn.stage1') }}</span></div>
                            </div>
                            <t-checkbox-group v-else-if="tablePreviews.length" v-model="selectedTables" class="preview-list">
                                <label v-for="table in tablePreviews" :key="table.name" class="preview-row">
                                    <t-checkbox :value="table.name">
                                        <span class="preview-name">{{ table.name }}</span>
                                        <span v-if="table.comment" class="preview-comment">{{ table.comment }}</span>
                                        <span v-else class="preview-comment preview-comment--empty">{{ t('kg.common.empty') }}</span>
                                    </t-checkbox>
                                </label>
                            </t-checkbox-group>
                            <p v-else-if="!tablePreviewLoading" class="cn-empty">{{ t('kg.conn.previewEmpty') }}</p>

                            <div class="preview-footer">
                                <span>{{ t('kg.conn.previewCount', {
                                    total: tablePreviewTotal,
                                    page: tablePreviewPage,
                                    pages: tablePreviewPages,
                                }) }}</span>
                                <span class="preview-selected">{{ t('kg.conn.previewSelected', { n: selectedTables.length }) }}</span>
                                <t-button variant="outline" size="small" :disabled="tablePreviewLoading || tablePreviewPage <= 1" @click="prevTablePreviewPage">
                                    {{ t('kg.conn.prev') }}
                                </t-button>
                                <t-button variant="outline" size="small" :disabled="tablePreviewLoading || tablePreviewPage >= tablePreviewPages" @click="nextTablePreviewPage">
                                    {{ t('kg.conn.next') }}
                                </t-button>
                            </div>
                            <p class="cn-note">{{ t('kg.conn.previewNote') }}</p>
                        </template>
                        <template v-else>
                            <div class="cn-op" v-if="opVisible">
                                <div class="cn-op__row"><span class="cn-spin">◌</span><span>{{ opStage }}</span></div>
                                <div class="cn-op__bar"><div class="cn-op__fill" :style="{ width: opPct + '%' }"></div></div>
                            </div>
                            <p class="cn-note">{{ t('kg.conn.step3Note') }}</p>
                            <t-table v-if="savedSnapshot.length" row-key="name" size="small" max-height="240" :data="savedSnapshot"
                                :columns="[
                                    { colKey: 'name', title: () => t('kg.picker.table') },
                                    { colKey: 'columns', title: () => t('kg.conn.colCount'), width: 90, cell: (_h: unknown, { row }: any) => (row.columns?.length ?? 0) },
                                ]" />
                            <p v-if="!savedSnapshot.length && !opVisible" class="cn-empty">{{ t('kg.common.empty') }}</p>
                        </template>
                    </div>

                    <!-- ④ 完成接入:勾选纳入快照的表 + 脱敏候选识别 + 引导;终点=本体建模 -->
                    <div v-else>
                        <p class="cn-seclabel">{{ t('kg.conn.scopeTitle') }}</p>
                        <t-select v-model="scopeTables" multiple :min-collapsed-num="8" size="small">
                            <t-option v-for="tm in wizardMeta" :key="tm.name" :value="tm.name" :label="`${tm.name}(${tm.columns})`" />
                        </t-select>
                        <p class="cn-note">{{ t('kg.conn.scopeNote') }}</p>

                        <p class="cn-seclabel">{{ t('kg.gov.maskCands') }}</p>
                        <div v-if="wizardSensitive.length" class="cn-reftags">
                            <t-tag v-for="sc in wizardSensitive" :key="sc" size="small" theme="danger" variant="light">{{ sc }}</t-tag>
                        </div>
                        <p v-else class="cn-note">{{ t('kg.gov.noMaskCands') }}</p>
                        <p class="cn-note">{{ t('kg.conn.maskNote') }}</p>

                        <div class="cn-done-tip">
                            <b>{{ t('kg.conn.whatNext') }}</b>
                            <p>{{ t('kg.conn.step4Note') }}</p>
                        </div>
                    </div>
                </div>

                <div class="fswiz__ft">
                    <t-button v-if="step > 1" variant="text" size="small" @click="step--">{{ t('kg.conn.prev') }}</t-button>
                    <div class="fswiz__ft-r">
                        <t-button v-if="step === 2" variant="outline" size="small" :loading="testing" @click="testDraft">{{ t('kg.conn.test') }}</t-button>
                        <t-button v-if="step < 4" theme="primary" size="small" :disabled="!canNext" @click="nextStep">{{ t('kg.conn.next') }}</t-button>
                        <t-button v-else theme="primary" size="small" :loading="finishing" @click="finishWizard">{{ t('kg.nav.domains') }} →</t-button>
                    </div>
                </div>
            </div>
        </teleport>
    </div>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { DialogPlugin, MessagePlugin } from 'tdesign-vue-next'
import * as api from '../api'
import type { Connection, ConnectionInput, SnapshotTable, StructureDiff } from '../api'
import { snapshotTableNames } from '../connectionScope'

const emit = defineEmits<{ (e: 'mapped'): void }>()
const { t } = useI18n()

const connections = ref<Connection[]>([])
const filter = ref('')
const detailVisible = ref(false)
const detail = ref<Connection | null>(null)
const testing = ref(false)
const finishing = ref(false)
const diffSummary = ref('')
const diffNeedsFix = ref(false)
const staleHint = ref('')
const wizardVisible = ref(false)
const editMode = ref(false)
const step = ref(1)
const savedId = ref('')
const savedSnapshot = ref<SnapshotTable[]>([])
const draftStatus = ref(false)
const fileTables = ref<SnapshotTable[]>([])
const importToDuckDB = ref(false)
const csvImportResult = ref<any>(null)
const kbList = ref<{ id: string; name: string; documents: number }[]>([])
const scopeTables = ref<string[]>([])
const wizardMeta = ref<{ name: string; columns: number; sensitive: string[] }[]>([])
const tablePreviews = ref<api.TablePreview[]>([])
const tablePreviewSearch = ref('')
const tablePreviewPage = ref(1)
const tablePreviewPageSize = ref(20)
const tablePreviewTotal = ref(0)
const tablePreviewLoading = ref(false)
const selectedTables = ref<string[]>([])
const opVisible = ref(false)
const opStage = ref('')
const opPct = ref(0)
const structureChecks = ref<api.StructureCheck[]>([])
const structureDrifts = ref<api.StructureDriftEvent[]>([])

const kindChips = computed(() => [
    { value: '', label: t('kg.chips.all') },
    { value: 'db', label: t('kg.chips.db') },
    { value: 'api', label: t('kg.chips.api') },
    { value: 'file', label: t('kg.chips.file') },
    { value: 'kb', label: t('kg.chips.kb') },
])
const filtered = computed(() => connections.value.filter((c) => !filter.value || c.kind === filter.value))

const form = reactive<ConnectionInput>({
    name: '', kind: 'db', dbType: 'mysql', host: '', port: 3306, database: '', username: '',
    password: '', url: '', authType: 'none', authData: {}, kbId: '',
})
const authData = reactive<Record<string, string>>({
    in: 'header', param: '', key: '', token: '', prefix: '', expire: '', username: '', password: '',
    tokenUrl: '', clientId: '', secret: '', scope: '', accessKey: '', secretKey: '', signHeader: '',
})

// 类型注册表(§5.2 ①):精选 + 协议兼容 + 评估中置灰
interface TypeCard { key: string; name: string; desc: string; cat: string; ok: boolean; dbType?: string }
const pickedTypes = computed<TypeCard[]>(() => [
    { key: 'mysql', name: 'MySQL', desc: t('kg.conn.tMysql'), cat: 'db', ok: true, dbType: 'mysql' },
    { key: 'postgres', name: 'PostgreSQL', desc: t('kg.conn.tPg'), cat: 'db', ok: true, dbType: 'postgres' },
    { key: 'api', name: 'HTTP API', desc: t('kg.conn.tApi'), cat: 'api', ok: true },
    { key: 'file', name: 'Excel / CSV', desc: t('kg.conn.tFile'), cat: 'file', ok: true },
    { key: 'kb', name: t('kg.chips.kb'), desc: t('kg.conn.tKb'), cat: 'kb', ok: true },
])
const moreTypes = computed<TypeCard[]>(() => [
    { key: 'mariadb', name: 'MariaDB', desc: t('kg.conn.tCompat'), cat: 'db', ok: true, dbType: 'mariadb' },
    { key: 'tidb', name: 'TiDB', desc: t('kg.conn.tCompat'), cat: 'db', ok: true, dbType: 'tidb' },
    { key: 'oceanbase', name: 'OceanBase', desc: t('kg.conn.tCompat'), cat: 'db', ok: true, dbType: 'oceanbase' },
    { key: 'doris', name: 'Doris', desc: t('kg.conn.tCompat'), cat: 'db', ok: true, dbType: 'doris' },
    { key: 'clickhouse', name: 'ClickHouse', desc: '', cat: 'db', ok: true, dbType: 'clickhouse' },
    { key: 'sqlserver', name: 'SQL Server', desc: '', cat: 'db', ok: true, dbType: 'sqlserver' },
    { key: 'oracle', name: 'Oracle', desc: t('kg.conn.tOracle'), cat: 'db', ok: true, dbType: 'oracle' },
    { key: 'sap', name: 'SAP OData', desc: '', cat: 'db', ok: false },
])

const wizSteps = computed(() => [
    t('kg.conn.stepType'), t('kg.conn.stepConfig'), t('kg.conn.stepStructure'), t('kg.conn.stepDone'),
])

const snapCols = [
    { colKey: 'name', title: () => t('kg.picker.table') },
    { colKey: 'columns', title: () => t('kg.conn.colCount'), width: 80 },
    { colKey: 'mapped', title: () => t('kg.conn.mappedCol'), width: 96, cell: 'mapped' },
    { colKey: 'sensitive', title: () => t('kg.gov.mask'), width: 160, cell: 'sensitive' },
]

const canNext = computed(() => {
    if (step.value === 1) return isTypePickedCurrent.value
    if (step.value === 3 && form.kind === 'db') return selectedTables.value.length > 0
    if (step.value === 2) {
        if (!form.name) return false
        if (form.kind === 'file') return fileTables.value.length > 0
        if (form.kind === 'kb') return !!form.kbId
        return true
    }
    return true
})
const databaseLabel = computed(() =>
    form.dbType === 'oracle' ? t('kg.conn.oracleServiceName') : t('kg.conn.db'))
const isTypePickedCurrent = computed(() =>
    form.kind === 'db' ? !!form.dbType : !!form.kind)

const wizardSensitive = computed(() => wizardMeta.value.flatMap((m) => m.sensitive.map((c) => `${m.name}.${c}`)))
const tablePreviewPages = computed(() =>
    Math.max(1, Math.ceil(tablePreviewTotal.value / tablePreviewPageSize.value)))

async function loadTablePreviews(page = 1, pageSize = tablePreviewPageSize.value) {
    if (!savedId.value) return
    tablePreviewLoading.value = true
    try {
        const result = await api.listTablePreviews(savedId.value, tablePreviewSearch.value, page, pageSize)
        tablePreviews.value = result.tables
        tablePreviewTotal.value = result.total
        tablePreviewPage.value = result.page
        tablePreviewPageSize.value = result.pageSize
    } finally {
        tablePreviewLoading.value = false
    }
}

function searchTablePreviews() {
    tablePreviewPage.value = 1
    void loadTablePreviews(1)
}

function prevTablePreviewPage() {
    if (tablePreviewPage.value <= 1) return
    void loadTablePreviews(tablePreviewPage.value - 1)
}

function nextTablePreviewPage() {
    if (tablePreviewPage.value >= tablePreviewPages.value) return
    void loadTablePreviews(tablePreviewPage.value + 1)
}

function selectCurrentPreviewPage() {
    const next = new Set(selectedTables.value)
    for (const table of tablePreviews.value) {
        next.add(table.name)
    }
    selectedTables.value = Array.from(next)
}

function clearCurrentPreviewPage() {
    const page = new Set(tablePreviews.value.map((table) => table.name))
    selectedTables.value = selectedTables.value.filter((name) => !page.has(name))
}

function removeSelectedTable(name: string) {
    selectedTables.value = selectedTables.value.filter((item) => item !== name)
}

watch(step, async (value) => {
    if (value === 3 && form.kind === 'db') {
        tablePreviewSearch.value = ''
        tablePreviewPage.value = 1
        await loadTablePreviews(1)
    }
})

function isTypePicked(tp: TypeCard) {
    if (tp.cat === 'db') return form.kind === 'db' && form.dbType === tp.dbType
    return form.kind === tp.cat
}
function pickType(tp: TypeCard) {
    form.kind = tp.cat as ConnectionInput['kind']
    if (tp.dbType) {
        form.dbType = tp.dbType
        const defaultPorts: Record<string, number> = {
            mysql: 3306, postgres: 5432, clickhouse: 9000, sqlserver: 1433,
            mariadb: 3306, tidb: 4000, oceanbase: 2881, doris: 9030, oracle: 1521,
        }
        form.port = defaultPorts[tp.dbType] || form.port
    } else {
        form.port = 0
    }
    if (!editMode.value) form.name = form.name || tp.name
}

const kindIcon = (kind: string) => {
    if (kind === 'db') return '<svg viewBox="0 0 18 18" width="18" height="18" fill="none"><ellipse cx="9" cy="4.5" rx="6" ry="2.5" stroke="currentColor" stroke-width="1.3"/><path d="M3 4.5v9c0 1.4 2.7 2.5 6 2.5s6-1.1 6-2.5v-9M3 9c0 1.4 2.7 2.5 6 2.5s6-1.1 6-2.5" stroke="currentColor" stroke-width="1.3"/></svg>'
    if (kind === 'api') return '<svg viewBox="0 0 18 18" width="18" height="18" fill="none"><path d="m7 6-3 3 3 3m4-6 3 3-3 3" stroke="currentColor" stroke-width="1.3" stroke-linecap="round"/></svg>'
    if (kind === 'kb') return '<svg viewBox="0 0 18 18" width="18" height="18" fill="none"><path d="M9 3.5C7.5 2.4 5.4 2 3 2v12c2.4 0 4.5.4 6 1.5 1.5-1.1 3.6-1.5 6-1.5V2c-2.4 0-4.5.4-6 1.5Zm0 0V15" stroke="currentColor" stroke-width="1.3"/></svg>'
    return '<svg viewBox="0 0 18 18" width="18" height="18" fill="none"><path d="M5 2h5.5L14 5.5V16H5V2Z" stroke="currentColor" stroke-width="1.3"/></svg>'
}

function kindLabel(kind: string) {
    return kind === 'db' ? t('kg.chips.db') : kind === 'api' ? t('kg.chips.api') : kind === 'file' ? t('kg.chips.file') : t('kg.chips.kb')
}
// 能力标签:四类源行为差异大(实测 file 源可建模不可问数),开卡前先讲清能干什么。
function capLabel(kind: string) {
    return kind === 'db' ? t('kg.conn.capDb') : kind === 'api' ? t('kg.conn.capApi') : kind === 'file' ? t('kg.conn.capFile') : t('kg.conn.capKb')
}
function statusLabel(s: string) {
    return s === 'ok' ? t('kg.conn.ok') : s === 'fail' ? t('kg.conn.fail') : s === 'off' ? t('kg.conn.off') : t('kg.conn.unverified')
}
function statusTheme(s: string) {
    return s === 'ok' ? 'success' : s === 'fail' ? 'danger' : s === 'off' ? 'default' : 'warning'
}
function dotClass(c: Connection) {
    if (c.kind === 'kb') return 'is-purple'
    return c.status === 'ok' ? 'is-green' : c.status === 'fail' ? 'is-red' : c.status === 'off' ? 'is-gray' : 'is-warn'
}
function authLabel(a: string) {
    const m: Record<string, string> = { none: t('kg.conn.authNone'), apikey: t('kg.conn.authApikey'), bearer: t('kg.conn.authBearer'), basic: t('kg.conn.authBasic'), oauth2: t('kg.conn.authOauth2'), sig: t('kg.conn.authSig') }
    return m[a] || a
}
function hostText(c: Connection) {
    if (c.kind === 'db') return `${c.host}:${c.port}/${c.database}`
    if (c.kind === 'api') return c.url
    if (c.kind === 'file') return c.url || '—'
    return c.url || c.database || '—'
}
function mappedPct(c: Connection) {
    const total = c.totalTables ?? 0
    return total ? Math.round(((c.mappedTables ?? 0) / total) * 100) : 0
}
function fmtTime(v: string | null | undefined) {
    if (!v) return '—'
    const d = new Date(v)
    const today = new Date()
    if (d.toDateString() === today.toDateString()) return t('kg.ov.today') + ' ' + d.toTimeString().slice(0, 5)
    return `${d.getMonth() + 1}-${d.getDate()} ${d.toTimeString().slice(0, 5)}`
}

function cardMenu(c: Connection) {
    return [
        { content: t('kg.conn.test'), value: 'test' },
        { content: t('kg.conn.editConn'), value: 'edit' },
        { content: c.status === 'off' ? t('kg.conn.enable') : t('kg.conn.disable'), value: 'toggle' },
        { content: t('kg.common.delete'), value: 'delete' },
    ]
}

async function onCardMenu(value: string, c: Connection) {
    if (value === 'test') { detailVisible.value = true; detail.value = c; await test(c.id) }
    else if (value === 'edit') { startEdit(c) }
    else if (value === 'toggle') {
        await api.setConnectionEnabled(c.id, c.status === 'off')
        await load()
        detail.value = connections.value.find((x) => x.id === c.id) || detail.value
    } else if (value === 'delete') {
        if ((c.refCount ?? 0) > 0) {
            MessagePlugin.warning(t('kg.conn.refGuard', { n: c.refCount }))
            return
        }
        const dlg = DialogPlugin.confirm({
            header: t('kg.conn.delTitle', { name: c.name }),
            body: t('kg.conn.delBody'),
            confirmBtn: { content: t('kg.common.delete'), theme: 'danger' },
            cancelBtn: t('kg.common.cancel'),
            onConfirm: async () => {
                try {
                    await api.deleteConnection(c.id)
                    await load()
                    MessagePlugin.success(t('kg.conn.deleted', { name: c.name }))
                } catch (e: unknown) {
                    MessagePlugin.warning(String((e as Error)?.message || e))
                }
                dlg.destroy()
            },
            onClose: () => dlg.destroy(),
        })
    }
}

async function load() {
    const [conns, kbs] = await Promise.all([
        api.listConnections(),
        api.listKBs()
    ])
    connections.value = conns || []
    kbList.value = kbs || []
}
onMounted(load)

function openDetail(c: Connection) {
    detail.value = c
    diffSummary.value = ''
    diffNeedsFix.value = false
    scopeTables.value = snapshotTableNames(c)
    detailVisible.value = true
    structureChecks.value = []
    structureDrifts.value = []
    if (c.kind === 'db') {
        Promise.all([api.listStructureChecks(c.id), api.listStructureDrifts(c.id)]).then(([checks, drifts]) => {
            structureChecks.value = checks
            structureDrifts.value = drifts
        }).catch(() => {
            structureChecks.value = []
            structureDrifts.value = []
        })
    }
}

function openWizard() {
    editMode.value = false
    step.value = 1
    savedId.value = ''
    savedSnapshot.value = []
    draftStatus.value = false
    diffSummary.value = ''
    fileTables.value = []
    importToDuckDB.value = false
    csvImportResult.value = null
    selectedTables.value = []
    tablePreviews.value = []
    tablePreviewSearch.value = ''
    tablePreviewPage.value = 1
    tablePreviewPageSize.value = 20
    tablePreviewTotal.value = 0
    Object.assign(form, { name: '', kind: 'db', dbType: 'mysql', host: '', port: 3306, database: '', username: '', password: '', url: '', authType: 'none', authData: {}, kbId: '' })
    wizardVisible.value = true
}

// 编辑连接:关掉抽屉(免得盖住全屏向导),回填表单;密码留空 = 沿用原凭据(不回显)
function startEdit(c: Connection) {
    detailVisible.value = false
    editMode.value = true
    savedId.value = c.id
    savedSnapshot.value = []
    draftStatus.value = false
    diffSummary.value = ''
    fileTables.value = []
    importToDuckDB.value = false
    csvImportResult.value = null
    selectedTables.value = snapshotTableNames(c)
    tablePreviews.value = []
    tablePreviewSearch.value = ''
    tablePreviewPage.value = 1
    tablePreviewPageSize.value = 20
    tablePreviewTotal.value = 0
    Object.assign(form, {
        name: c.name, kind: c.kind, dbType: c.dbType || 'mysql', host: c.host, port: c.port,
        database: c.database, username: c.username, password: '',
        url: c.url, authType: c.authType || 'none', authData: {}, kbId: c.database || '',
    })
    Object.assign(authData, { in: 'header', param: '', key: '', token: '', prefix: '', expire: '', username: '', password: '', tokenUrl: '', clientId: '', secret: '', scope: '', accessKey: '', secretKey: '', signHeader: '' })
    step.value = 2
    wizardVisible.value = true
}

// 判断是否为 CSV 文件
const isCSVFile = computed(() => {
    return fileTables.value.length > 0 && fileTables.value[0].schema === 'csv'
})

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
        // CSV 导入到 DuckDB 的特殊流程
        if (form.kind === 'file' && importToDuckDB.value && isCSVFile.value && !savedId.value) {
            const fileInput = document.querySelector('input[type="file"]') as HTMLInputElement
            const file = fileInput?.files?.[0]
            if (!file) {
                MessagePlugin.error('请先选择 CSV 文件')
                return
            }
            
            // 需要选择目标域
            const domains = await api.listDomains()
            if (!domains.length) {
                MessagePlugin.error('请先创建业务域')
                return
            }
            
            // 使用第一个域（或者可以让用户选择）
            const targetDomain = domains[0]
            const tableName = form.name || file.name.replace(/\.csv$/i, '')
            
            const result = await api.csvImport(file, targetDomain.id, tableName)
            csvImportResult.value = result
            draftStatus.value = true
            MessagePlugin.success(`CSV 导入成功：${result.rowCount} 行数据已导入 DuckDB`)
            return
        }
        
        // 原有的连接创建/更新流程
        if (savedId.value) {
            const payload: ConnectionInput = { ...form, fileTables: fileTables.value }
            if (form.kind === 'api') payload.authData = { ...authData }
            await api.updateConnection(savedId.value, payload)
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

// 四段进度文案(连接源库→拉取清单→与快照比对→完成)
async function runStages(id: string, refreshOp: () => Promise<{ connection: Connection; diff: StructureDiff }>): Promise<boolean> {
    opVisible.value = true
    let refreshOK = true
    const stages = [t('kg.conn.stage1'), t('kg.conn.stage2'), t('kg.conn.stage3')]
    for (let i = 0; i < stages.length; i++) {
        opStage.value = stages[i]
        opPct.value = 8 + i * 28
        if (i === 2) {
            // 源库不可达等情况:失败结论也要落到界面,进度必须走完(不能卡住遮罩)
            try {
                const r = await refreshOp()
                savedSnapshot.value = r.connection.structureSnapshot || []
                diffSummary.value = t('kg.conn.diffSummary', { s: r.diff.summary })
                diffNeedsFix.value = r.diff.needsFix
                structureChecks.value = await api.listStructureChecks(id)
                structureDrifts.value = await api.listStructureDrifts(id)
                if (r.diff.needsFix) {
                    staleHint.value = t('kg.conn.staleHint')
                    MessagePlugin.warning(staleHint.value)
                }
            } catch (e: unknown) {
                refreshOK = false
                diffSummary.value = ''
                diffNeedsFix.value = false
                MessagePlugin.error(String((e as Error)?.message || e))
            }
        } else {
            await new Promise((res) => setTimeout(res, 350))
        }
    }
    opStage.value = t('kg.conn.stage4')
    opPct.value = 100
    setTimeout(() => { opVisible.value = false }, 600)
    await load()
    if (detail.value?.id === id) {
        detail.value = connections.value.find((x) => x.id === id) || detail.value
        scopeTables.value = snapshotTableNames(detail.value)
    }
    return refreshOK
}

async function nextStep() {
    if (step.value === 2 && !savedId.value) {
        try {
            const created = await api.createConnection({ ...form, authData: { ...authData }, fileTables: fileTables.value })
            savedId.value = created.id
        } catch (e) {
            MessagePlugin.error(String((e as Error)?.message || e))
            return
        }
    }
    if (step.value === 3) {
        if (!savedId.value) return
        if (form.kind === 'db') {
            const refreshOK = await runStages(savedId.value, async () => await api.refreshStructure(savedId.value, selectedTables.value))
            if (!refreshOK) return
            const view = connections.value.find((x) => x.id === savedId.value)
            wizardMeta.value = (view?.tableMeta || []).map((tm) => ({ name: tm.name, columns: tm.columns, sensitive: tm.sensitive || [] }))
            scopeTables.value = (view?.tableMeta || []).map((tm) => tm.name)
            step.value = 4
            return
        }
        step.value++
        return
    }
    step.value++
}

async function test(id: string) {
    testing.value = true
    try {
        await api.testConnection(id)
        await load()
        // 动作后从列表取回完整视图(refs/tableMeta 在 ConnectionView 上)
        detail.value = connections.value.find((x) => x.id === id) || detail.value
    } finally {
        testing.value = false
    }
}

async function saveTables() {
    if (!detail.value) return
    await api.setConnectionTables(detail.value.id, scopeTables.value)
    await load()
    detail.value = connections.value.find((x) => x.id === detail.value?.id) || detail.value
    MessagePlugin.success(t('kg.common.save'))
}

async function finishWizard() {
    if (finishing.value) return
    if (form.kind === 'db') {
        if (!savedId.value) return
        if (!scopeTables.value.length) {
            MessagePlugin.warning(t('kg.conn.scopeEmpty'))
            return
        }
        finishing.value = true
        try {
            await api.setConnectionTables(savedId.value, scopeTables.value)
            await load()
        } catch (e: unknown) {
            MessagePlugin.error(String((e as Error)?.message || e))
            return
        } finally {
            finishing.value = false
        }
    }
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

.cn-stale {
    display: flex;
    align-items: center;
    gap: 8px;
    margin: 12px 0;
    padding: 9px 12px;
    border: 1px solid color-mix(in srgb, var(--td-warning-color) 40%, var(--td-component-stroke));
    background: color-mix(in srgb, var(--td-warning-color) 8%, transparent);
    border-radius: 8px;
    color: var(--td-text-color-primary);
    font-size: 13px;

    &--inline { margin: 8px 0 0; }
}

.cn-chips {
    display: flex;
    gap: 8px;
    margin: 12px 0;
}

.cn-chipbtn {
    border: 1px solid var(--td-component-stroke);
    background: var(--td-bg-color-container);
    border-radius: 16px;
    padding: 4px 14px;
    font-size: 13px;
    cursor: pointer;
    color: var(--td-text-color-primary);

    &.is-on {
        background: var(--td-brand-color);
        border-color: var(--td-brand-color);
        color: #fff;
    }
}

.cn-grid {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(280px, 1fr));
    gap: 12px;
}

.cn-card {
    position: relative;
    border: 1px solid var(--td-component-stroke);
    border-radius: 10px;
    padding: 14px;
    cursor: pointer;
    display: flex;
    flex-direction: column;
    gap: 8px;
    background: var(--td-bg-color-container);

    &:hover {
        border-color: color-mix(in srgb, var(--td-brand-color) 45%, var(--td-component-stroke));
        box-shadow: 0 2px 10px rgba(0, 0, 0, 0.06);
    }

    &__more {
        position: absolute;
        top: 8px;
        right: 8px;
        border: none;
        background: transparent;
        font-size: 16px;
        color: var(--td-text-color-secondary);
        cursor: pointer;
        padding: 2px 6px;
        border-radius: 4px;

        &:hover { background: var(--td-bg-color-container-hover); }
    }

    &__head {
        display: flex;
        align-items: center;
        gap: 10px;
    }

    &__title {
        font-size: 14px;
        font-weight: 600;
    }

    &__desc {
        color: var(--td-text-color-secondary);
        font-size: 12px;
        margin: 0;
        overflow: hidden;
        text-overflow: ellipsis;
        white-space: nowrap;
    }

    &__tags {
        display: flex;
        align-items: center;
        gap: 8px;
        flex-wrap: wrap;
    }

    &__bottom {
        display: flex;
        justify-content: space-between;
        gap: 8px;
        border-top: 1px solid var(--td-component-stroke);
        padding-top: 8px;
        color: var(--td-text-color-secondary);
        font-size: 12px;
        flex-wrap: wrap;
    }
}

.cn-iconblock {
    width: 30px;
    height: 30px;
    border-radius: 8px;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    flex-shrink: 0;

    &.ic-db { background: color-mix(in srgb, var(--td-brand-color) 12%, transparent); color: var(--td-brand-color); }
    &.ic-api { background: color-mix(in srgb, var(--td-success-color) 12%, transparent); color: var(--td-success-color); }
    &.ic-file { background: color-mix(in srgb, var(--td-warning-color) 14%, transparent); color: var(--td-warning-color); }
    &.ic-kb { background: color-mix(in srgb, var(--app-accent-purple, #8c6fd1) 14%, transparent); color: var(--app-accent-purple, #8c6fd1); }
}

.cn-dot {
    display: inline-block;
    width: 6px;
    height: 6px;
    border-radius: 50%;
    margin-right: 4px;

    &.is-green { background: var(--td-success-color); }
    &.is-red { background: var(--td-error-color); }
    &.is-warn { background: var(--td-warning-color); }
    &.is-purple { background: var(--app-accent-purple, #8c6fd1); }
    &.is-gray { background: var(--td-text-color-disabled); }
}

.cn-empty {
    color: var(--td-text-color-secondary);
}

.cn-doctrine {
    color: var(--td-text-color-secondary);
    font-size: 12px;
    background: var(--td-bg-color-secondarycontainer, #f6f6f6);
    border-radius: 8px;
    padding: 10px 14px;
    margin-top: 16px;
    max-width: 860px;
    line-height: 1.7;
}

// 详情抽屉
.cn-dwhead {
    display: flex;
    align-items: center;
    gap: 10px;
}

.cn-sectitle {
    margin: 16px 0 8px;
    font-size: 13px;
    display: flex;
    align-items: center;
    gap: 8px;
}

.cn-seclabel {
    margin: 14px 0 8px;
    font-size: 13px;
    font-weight: 600;
}

.cn-plain { font-weight: 400; }

.cn-kv {
    display: flex;
    gap: 10px;
    padding: 3px 0;
    font-size: 13px;

    .k { color: var(--td-text-color-secondary); width: 88px; flex-shrink: 0; }
    .v { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; min-width: 0; word-break: break-all; }
}

.cn-muted {
    color: var(--td-text-color-secondary);
    font-size: 12px;
}

.cn-pill {
    background: var(--td-bg-color-secondarycontainer);
    border-radius: 10px;
    font-size: 11px;
    padding: 1px 8px;
    color: var(--td-text-color-secondary);
}

.cn-reftags {
    display: flex;
    gap: 6px;
    flex-wrap: wrap;
}

.cn-note {
    color: var(--td-text-color-secondary);
    font-size: 12px;
    margin: 6px 0;
}

.cn-op {
    margin: 10px 0;

    &__row {
        display: flex;
        align-items: center;
        gap: 8px;
        font-size: 12px;
        color: var(--td-text-color-secondary);
        margin-bottom: 6px;
    }

    &__bar {
        height: 6px;
        border-radius: 3px;
        background: var(--td-bg-color-secondarycontainer);
        overflow: hidden;
    }

    &__fill {
        height: 100%;
        border-radius: 3px;
        background: var(--td-brand-color);
        transition: width 0.4s ease;
    }
}

.cn-spin { display: inline-block; animation: cn-rotate 1s linear infinite; }
@keyframes cn-rotate { to { transform: rotate(360deg); } }

.cn-diff {
    color: var(--td-success-color);
    font-size: 12px;
    margin: 8px 0 0;
}

.cn-dwft {
    display: flex;
    gap: 8px;
    justify-content: flex-end;
}

// 全屏向导(fswiz 范式)
.fswiz {
    position: fixed;
    inset: 0;
    z-index: 1600;
    background: var(--td-bg-color-page, var(--td-bg-color-container));
    display: flex;
    flex-direction: column;

    &__hd {
        display: flex;
        align-items: center;
        gap: 14px;
        padding: 14px 22px;
        border-bottom: 1px solid var(--td-component-stroke);
    }

    &__title { font-size: 16px; font-weight: 600; }

    &__x {
        margin-left: auto;
        border: none;
        background: transparent;
        font-size: 15px;
        cursor: pointer;
        color: var(--td-text-color-secondary);
        padding: 4px 8px;
        border-radius: 4px;

        &:hover { background: var(--td-bg-color-container-hover); }
    }

    &__steps {
        display: flex;
        align-items: center;
        gap: 10px;
        padding: 14px 22px;
    }

    &__bd {
        flex: 1;
        overflow: auto;
        padding: 6px 22px 20px;
    }

    &__ft {
        display: flex;
        align-items: center;
        justify-content: space-between;
        padding: 12px 22px;
        border-top: 1px solid var(--td-component-stroke);

        &-r { display: flex; gap: 8px; }
    }
}

.fstep {
    display: flex;
    align-items: center;
    gap: 7px;
    font-size: 13px;
    color: var(--td-text-color-secondary);

    &__n {
        width: 20px;
        height: 20px;
        border-radius: 50%;
        border: 1px solid var(--td-component-stroke);
        display: inline-flex;
        align-items: center;
        justify-content: center;
        font-size: 11px;
        background: var(--td-bg-color-container);
    }

    &.is-cur {
        color: var(--td-text-color-primary);
        font-weight: 600;

        .fstep__n { border-color: var(--td-brand-color); color: var(--td-brand-color); }
    }

    &.is-done {
        color: var(--td-success-color);

        .fstep__n { border-color: var(--td-success-color); background: var(--td-success-color); color: #fff; }
    }

    &__line {
        width: 46px;
        height: 1px;
        background: var(--td-component-stroke);

        &.is-done { background: var(--td-success-color); }
    }
}

.cn-typegrid {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(220px, 1fr));
    gap: 10px;
    margin-bottom: 6px;
}

.cn-typecard {
    display: flex;
    align-items: center;
    gap: 10px;
    border: 1px solid var(--td-component-stroke);
    border-radius: 10px;
    padding: 12px;
    cursor: pointer;
    position: relative;
    background: var(--td-bg-color-container);

    &:hover { border-color: color-mix(in srgb, var(--td-brand-color) 45%, var(--td-component-stroke)); }

    &.is-on {
        border-color: var(--td-brand-color);
        background: color-mix(in srgb, var(--td-brand-color) 6%, transparent);
    }

    &.is-disabled {
        opacity: 0.45;
        cursor: not-allowed;
    }

    &__txt {
        display: flex;
        flex-direction: column;
        gap: 2px;
        min-width: 0;

        b { font-size: 13px; }
        span { color: var(--td-text-color-secondary); font-size: 12px; }
    }

    &__check {
        position: absolute;
        top: 8px;
        right: 10px;
        color: var(--td-brand-color);
        font-size: 13px;
    }
}

.cn-done-tip {
    margin-top: 14px;
    border: 1px solid color-mix(in srgb, var(--td-brand-color) 35%, var(--td-component-stroke));
    background: color-mix(in srgb, var(--td-brand-color) 5%, transparent);
    border-radius: 8px;
    padding: 12px 14px;
    font-size: 13px;

    b { display: block; margin-bottom: 4px; }

    p { margin: 0; color: var(--td-text-color-secondary); font-size: 12px; }
}
.preview-toolbar {
    display: flex;
    align-items: center;
    gap: 10px;
    margin-bottom: 10px;

    > .t-input { flex: 1; }
    > .preview-size { width: 108px; }
}

.preview-list {
    display: flex;
    flex-direction: column;
    gap: 6px;
    border: 1px solid var(--td-component-stroke);
    border-radius: 8px;
    padding: 8px 10px;
    background: var(--td-bg-color-container);
    min-height: 160px;
    max-height: 320px;
    overflow: auto;
}

.preview-row {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 3px 0;
    border-bottom: 1px solid var(--td-component-stroke);

    &:last-child { border-bottom: none; }

    > .t-checkbox { flex: 1; }

    .t-checkbox__label { display: flex; align-items: center; flex-wrap: nowrap; }
}

.preview-name {
    font-size: 13px;
    color: var(--td-text-color-primary);
    margin-right: 8px;
}

.preview-comment {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    white-space: nowrap;
    text-overflow: ellipsis;
    color: var(--td-text-color-secondary);
    font-size: 12px;
}

.preview-footer {
    display: flex;
    align-items: center;
    gap: 8px;
    margin-top: 6px;
    font-size: 12px;
    color: var(--td-text-color-secondary);

    .t-button { line-height: 22px; padding: 0 10px; }
}

.preview-selected {
    color: var(--td-brand-color);
    font-weight: 600;
}

.preview-selected-block {
    margin: 10px 0;
    padding: 8px 10px;
    border: 1px solid color-mix(in srgb, var(--td-brand-color) 28%, var(--td-component-stroke));
    border-radius: 8px;
    background: color-mix(in srgb, var(--td-brand-color) 6%, transparent);
}

.preview-selected-label {
    display: block;
    margin-bottom: 6px;
    color: var(--td-brand-color);
    font-size: 12px;
    font-weight: 600;
}

.preview-selected-tags {
    display: flex;
    gap: 6px;
    flex-wrap: wrap;
    max-height: 112px;
    overflow: auto;
}

.preview-comment--empty { color: var(--td-text-color-placeholder); }
</style>
