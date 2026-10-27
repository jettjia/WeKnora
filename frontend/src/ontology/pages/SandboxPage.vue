<template>
  <div ref="rootEl" class="sbx">
    <!-- ① 顶栏:品牌块 + 世界切换器 + 态势指标 + 操作簇 -->
    <div class="sbx__top">
      <div class="sbx__brandblk">
        <span class="sbx__logo">
          <svg viewBox="0 0 24 24" fill="none">
            <path d="M12 2 3 7v10l9 5 9-5V7l-9-5Z" stroke="url(#sbg)" stroke-width="1.6" />
            <path d="M12 2v20M3 7l9 5 9-5" stroke="url(#sbg)" stroke-width="1.1" opacity=".65" />
            <defs><linearGradient id="sbg" x1="3" y1="2" x2="21" y2="22">
              <stop stop-color="#b9c0ff" /><stop offset="1" stop-color="#7c4dff" />
            </linearGradient></defs>
          </svg>
        </span>
        <div class="sbx__brandtxt">
          <b>{{ t('kg.sb.sbBrand') }}</b>
          <small>{{ t('kg.sb.sbBrandSub') }}</small>
        </div>
      </div>
      <t-tooltip v-if="!leftOpen && worldId" :content="t('kg.sb.timeline')">
        <t-button size="small" variant="text" @click="leftOpen = true"><t-icon name="chevron-right" /></t-button>
      </t-tooltip>

      <t-popup v-model="wpopVisible" trigger="click" placement="bottom-left" overlay-class-name="sbx-wpop" destroy-on-close>
        <t-tooltip :content="t('kg.sb.cloneNote', { n: state?.config?.samplePerObject ?? 20 })">
          <button class="sbx__wswitch" :class="{ 'is-arch': archived }">
            <span class="sbx__wdot" :class="archived ? 'is-gray' : 'is-live'" />
            <span class="sbx__wname">{{ curWorld?.name || t('kg.sb.worlds') }}</span>
            <span v-if="curWorld" class="sbx__wmeta">T{{ state?.world?.tick ?? 0 }}</span>
            <t-icon name="chevron-down" size="13px" />
          </button>
        </t-tooltip>
        <template #content>
          <div class="sbx__wpop">
            <div class="sbx__wpop-h">{{ t('kg.sb.worlds') }}<span>{{ worlds.length }}</span></div>
            <button v-for="wd in activeWorlds" :key="wd.id" class="sbx__wpop-row" :class="{ 'is-on': wd.id === worldId }" @click="pickWorld(wd.id)">
              <span class="sbx__wdot is-live" />
              <span class="sbx__wpop-name">{{ wd.name }}</span>
              <span class="sbx__wpop-badge">{{ t('kg.sb.running') }}</span>
            </button>
            <div v-if="!activeWorlds.length" class="sbx__wpop-none">{{ t('kg.sb.worldsNone') }}</div>
            <template v-if="archivedWorlds.length">
              <button class="sbx__wpop-fold" @click="archOpen = !archOpen">
                <t-icon :name="archOpen ? 'chevron-down' : 'chevron-right'" size="12px" />
                {{ t('kg.sb.sbArchived') }} · {{ archivedWorlds.length }}
              </button>
              <template v-if="archOpen">
                <button v-for="wd in archivedWorlds" :key="wd.id" class="sbx__wpop-row is-arch" @click="pickWorld(wd.id)">
                  <span class="sbx__wdot is-gray" />
                  <span class="sbx__wpop-name">{{ wd.name }}</span>
                  <span class="sbx__wpop-ro">{{ t('kg.sb.ro') }}</span>
                </button>
              </template>
            </template>
            <button class="sbx__wpop-new" @click="createWorld"><t-icon name="add" size="14px" />{{ t('kg.sb.newWorld') }}</button>
          </div>
        </template>
      </t-popup>

      <div v-if="curWorld" class="sbx__chips">
        <div class="sbx__chip"><small>{{ t('kg.sb.tick') }}</small><b>T{{ state?.world?.tick ?? 0 }}</b></div>
        <div class="sbx__chip" :class="`is-${posture?.status || 'normal'}`">
          <small>{{ t('kg.sb.posture') }}</small><b>{{ postureLabel }}</b>
        </div>
        <div class="sbx__chip sbx__chip-time"><small>{{ t('kg.sb.simTime') }}</small><b>{{ fmtTime(state?.world?.simTime) }}</b></div>
      </div>

      <div class="sbx__sp" />
      <div class="sbx__ops">
        <t-dropdown trigger="click" @click="onActionsMenu">
          <t-button size="small" variant="outline">
            {{ t('kg.sb.actionsAvail') }} <span class="sbx__count">{{ actions.length }}</span> <t-icon name="chevron-down" />
          </t-button>
          <t-dropdown-menu>
            <t-dropdown-item v-for="a in actions" :key="a.id" :value="a.id">
              {{ a.name }} · {{ t('kg.sb.actRisk') }}:{{ a.risk }}
            </t-dropdown-item>
            <t-dropdown-item v-if="!actions.length" value="-" disabled>-</t-dropdown-item>
          </t-dropdown-menu>
        </t-dropdown>
        <t-select v-model="autoRun" size="small" class="sbx__auto" :disabled="!worldId || archived">
          <t-option value="" :label="t('kg.sb.autoOff')" />
          <t-option value="2000" :label="t('kg.sb.auto2s')" />
          <t-option value="5000" :label="t('kg.sb.auto5s')" />
        </t-select>
        <t-tooltip :content="t('kg.sb.saveCp')">
          <t-button size="small" variant="outline" :disabled="!worldId || archived" @click="cpDrawer = true">
            <t-icon name="bookmark" />
          </t-button>
        </t-tooltip>
        <t-tooltip :content="t('kg.sb.checkpoints')">
          <t-button size="small" variant="outline" class="sbx__op-ic" :disabled="!worldId" @click="openCps">
            <t-icon name="history" />
            <span v-if="checkpoints.length" class="sbx__op-badge">{{ checkpoints.length }}</span>
          </t-button>
        </t-tooltip>
        <t-tooltip :content="t('kg.sb.kpiBtn')">
          <t-button size="small" variant="outline" :disabled="!worldId" @click="kpiDrawer = true">
            <t-icon name="chart-bar" />
          </t-button>
        </t-tooltip>
        <t-tooltip :content="t('kg.sb.refresh')">
          <t-button size="small" variant="outline" :disabled="!worldId" @click="refreshAll">
            <t-icon name="refresh" />
          </t-button>
        </t-tooltip>
        <t-popconfirm v-if="worldId && !archived" :content="t('kg.sb.archiveConfirm', { n: curWorld?.name || '' })" @confirm="doArchive">
          <t-tooltip :content="t('kg.sb.archive')">
            <t-button size="small" variant="outline" class="sbx__op-danger">
              <t-icon name="archive" />
            </t-button>
          </t-tooltip>
        </t-popconfirm>
        <t-tooltip :content="isFull ? t('kg.sb.fullExit') : t('kg.sb.full')">
          <t-button size="small" variant="outline" @click="toggleFull">
            <t-icon :name="isFull ? 'fullscreen-exit' : 'fullscreen'" />
          </t-button>
        </t-tooltip>
      </div>
    </div>

    <!-- 无世界空态 -->
    <div v-if="!worldId" class="sbx__empty">
      <div class="sbx__empty-card">
        <div class="sbx__empty-title">{{ t('kg.sb.newWorldTitle') }}</div>
        <p class="sbx__empty-sub">{{ t('kg.sb.cloneNote', { n: 20 }) }}</p>
        <t-button theme="primary" @click="openNewWorld">{{ t('kg.sb.newWorld') }}</t-button>
      </div>
    </div>

    <!-- ② 五区主体 -->
    <div v-else class="sbx__body">
      <!-- 左栏:推进控制 + 态势卡组 + 场景探索 -->
      <div v-show="leftOpen" class="sbx__left" :style="{ width: colLeft + 'px', flexBasis: colLeft + 'px' }">
        <div class="sbx__left-h">
          <span>{{ t('kg.sb.timeline') }}</span>
          <t-button size="small" variant="text" @click="leftOpen = false"><t-icon name="chevron-left" /></t-button>
        </div>
        <div class="sbx__ctrl">
          <t-button size="small" theme="primary" block :disabled="archived" :loading="stepping" @click="doStep(1)">
            {{ t('kg.sb.step1') }}
          </t-button>
          <t-button size="small" variant="outline" block :disabled="archived" :loading="stepping" @click="doStep(10)">
            {{ t('kg.sb.step10') }}
          </t-button>
          <div class="sbx__tick">
            <span class="sbx__tick-n">{{ t('kg.sb.tick') }} {{ state?.world?.tick ?? 0 }}</span>
            <span class="sbx__tick-t">{{ t('kg.sb.simTime') }} {{ fmtTime(state?.world?.simTime) }}</span>
          </div>
        </div>

        <div class="sbx__cards">
          <div class="sbx__card" :class="`is-${posture?.status || 'normal'}`">
            <div class="sbx__card-h">{{ t('kg.sb.posture') }}</div>
            <div class="sbx__card-main">
              <t-tag size="small" :theme="postureTag" variant="light">{{ postureLabel }}</t-tag>
              <t-tag size="small" variant="outline">{{ t('kg.sb.health') }} {{ posture?.health || 'A' }}</t-tag>
              <t-tag size="small" variant="outline">{{ t('kg.sb.controllability') }} {{ posture?.controllability || '-' }}</t-tag>
            </div>
            <div class="sbx__card-sub">{{ posture?.summary }}</div>
          </div>

          <div class="sbx__card">
            <div class="sbx__card-h">{{ t('kg.sb.timingWindow') }}</div>
            <div class="sbx__card-sub" v-if="deadlineEvent">
              {{ t('kg.sb.tick') }} {{ state?.world?.tick }}~#{{ deadlineEvent.tickDue }} {{ t('kg.sb.timingWindow') }} · {{ evtLabel(deadlineEvent) }}
            </div>
            <div class="sbx__card-sub" v-else>{{ t('kg.sb.noDeadline') }}</div>
          </div>

          <div class="sbx__card">
            <div class="sbx__card-h">{{ t('kg.sb.goalCard') }}</div>
            <div v-if="!goalRows.length" class="sbx__card-sub">{{ t('kg.sb.goalEmpty') }}</div>
            <div v-for="g in goalRows" :key="g.name" class="sbx__goal" :class="{ 'is-ok': g.pass, 'is-bad': !g.pass }">
              <div class="sbx__goal-row">
                <span class="sbx__goal-name">{{ g.name }}</span>
                <span class="sbx__goal-state">{{ g.pass ? '✓ ' + t('kg.sb.goalOk') : '✗ ' + t('kg.sb.goalBad') }}</span>
              </div>
              <div class="sbx__goal-bar"><i :style="{ width: g.pct + '%' }" /></div>
              <div class="sbx__goal-sub">{{ t('kg.sb.goalCur') }} {{ g.cur }}{{ g.unit }} / {{ t('kg.sb.goalTarget') }} {{ g.target }}{{ g.unit }} · {{ g.pct }}%</div>
            </div>

            <div class="sbx__card-h">{{ t('kg.sb.riskTop') }}</div>
            <template v-if="posture?.risks?.length">
              <div v-for="(rk, i) in posture.risks" :key="i" class="sbx__risk">
                <span class="sbx__risk-idx">{{ i + 1 }}. {{ rk.label }}</span>
                <t-tag size="small" :theme="rk.score > 1.2 ? 'danger' : 'warning'" variant="light">{{ rk.score.toFixed(2) }}</t-tag>
              </div>
              <div class="sbx__risk-reason" v-if="posture.risks[0]?.reasons?.length">{{ posture.risks[0].reasons[0] }}</div>
            </template>
            <div v-else class="sbx__card-sub">{{ t('kg.sb.riskEmpty') }}</div>
          </div>
        </div>

        <div class="sbx__tl">
          <div class="sbx__tl-h">{{ t('kg.sb.timeline') }}</div>
          <div class="sbx__tl-body">
            <div v-if="!timeline.length" class="sbx__card-sub">{{ t('kg.sb.timelineEmpty') }}</div>
            <div v-for="grp in timeline" :key="grp.tick" class="sbx__tl-item" :class="{ 'is-cur': grp.tick === state?.world?.tick }"
              @click="jumpToTick(grp.tick)">
              <div class="sbx__tl-tick">T{{ grp.tick }}</div>
              <div class="sbx__tl-evt" v-for="ef in grp.items" :key="ef.id">
                <t-tag size="small" :theme="ef.level === 'L1' ? 'primary' : 'warning'" variant="light">
                  {{ ef.level === 'L1' ? t('kg.sb.effectL1') : t('kg.sb.effectL2') }}
                </t-tag>
                <span class="sbx__tl-desc">{{ ef.detail?.desc || ef.detail?.error || '-' }}</span>
              </div>
            </div>
          </div>
        </div>
      </div>

      <PanelSplitter v-if="leftOpen" :width="colLeft" :min="180" :max="420" side="l" @resize="(w: number) => setCol('left', w)" />

      <!-- 中央:四模式画布 -->
      <div class="sbx__center">
        <div class="sbx__modes">
          <button v-for="m in modes" :key="m.key" class="sbx__mode" :class="{ 'is-on': mode === m.key }" @click="setMode(m.key)">
            {{ m.label }}
          </button>
          <div class="sbx__modes-spacer" />
          <t-input v-if="mode !== 'inst'" v-model="nodeFilter" size="small" class="sbx__search" clearable
            :placeholder="t('kg.sb.searchNode')" />
          <t-radio-group v-if="mode !== 'inst'" :value="layoutKind" size="small" variant="default-filled" @change="setLayout">
            <t-radio-button value="hier">{{ t('kg.sb.layoutHier') }}</t-radio-button>
            <t-radio-button value="force">{{ t('kg.sb.layoutForce') }}</t-radio-button>
          </t-radio-group>
          <t-button size="small" variant="text" @click="fitView">{{ t('kg.sb.fit') }}</t-button>
          <t-button size="small" variant="text" @click="redrawCurrent(true)">
            <t-icon name="refresh" />
          </t-button>
        </div>
        <!-- 推演传播:真数据因果链播放器(参照官方) -->
        <SandboxPropPlayer v-if="mode === 'prop'" class="sbx__player"
          :effects="state?.recentEffects || []" :tick="state?.world?.tick ?? 0"
          @step="doStep(1)" @replay="redrawCurrent(true)" @ask="onAiAsk" />
        <template v-else>
          <!-- 世界概览:KPI 卡条 -->
          <div v-if="mode === 'world'" class="sbx__ovkpis">
            <div class="sbx__ovkpi"><span>{{ t('kg.sb.ovEntities') }}</span>
              <b>{{ state?.entities?.length || 0 }}</b><small>{{ t('kg.sb.ovEntitiesSub') }}</small></div>
            <div class="sbx__ovkpi"><span>{{ t('kg.sb.ovEdges') }}</span>
              <b class="is-purple">{{ ovEdgeCount }}</b><small>MODIFIES · CAUSES</small></div>
            <div class="sbx__ovkpi"><span>{{ t('kg.sb.ovHealth') }}</span>
              <b class="is-green">{{ healthScore }}%</b><small>{{ postureLabel }} · {{ t('kg.sb.health') }} {{ posture?.health || '-' }}</small></div>
            <div class="sbx__ovkpi"><span>{{ t('kg.sb.ovGoals') }}</span>
              <b :class="goalOkCount === goalRows.length ? 'is-green' : 'is-amber'">{{ goalOkCount }}/{{ goalRows.length }}</b>
              <small>{{ t('kg.sb.ovGoalsSub') }}</small></div>
          </div>
          <div ref="canvasEl" class="sbx__canvas" :class="{ 'is-short': mode === 'world' }"></div>
        </template>
        <div class="sbx__chain" v-if="mode === 'inst'">{{ instSource }}</div>
      </div>

      <PanelSplitter :width="colMid" :min="240" :max="480" side="r" @resize="(w: number) => setCol('mid', w)" />
      <!-- 右中:传播过程 / 未来事件 / 规则系统 -->
      <div class="sbx__mid" :style="{ width: colMid + 'px', flex: `0 0 ${colMid}px` }">
        <div class="sbx__mid-tabs">
          <button v-for="tb in midTabs" :key="tb.key" class="sbx__mid-tab" :class="{ 'is-on': midTab === tb.key }"
            @click="midTab = tb.key">{{ tb.label }}</button>
        </div>

        <!-- 传播过程 -->
        <div v-if="midTab === 'trace'" class="sbx__mid-body">
          <div class="sbx__statrow">
            <span class="sbx__statrow-h">{{ t('kg.sb.thisTick') }} (T{{ state?.world?.tick }})</span>
            <t-button size="small" variant="text" @click="setMode('prop')">{{ t('kg.sb.viewChain') }}</t-button>
          </div>
          <div class="sbx__statrow-sub">
            <t-tag size="small" variant="outline">{{ t('kg.sb.entAffected') }} {{ tickStats.entities }}</t-tag>
            <t-tag size="small" variant="outline">{{ t('kg.sb.ruleAffected') }} {{ tickStats.rules }}</t-tag>
          </div>
          <div v-if="deadlineEvent" class="sbx__obs is-timing">
            <span class="sbx__obs-chip">{{ t('kg.sb.timingWindow') }}</span>
            {{ t('kg.sb.tick') }} {{ state?.world?.tick }}~#{{ deadlineEvent.tickDue }} · {{ evtLabel(deadlineEvent) }}
          </div>
          <div class="sbx__sect-h">{{ t('kg.sb.observations') }}</div>
          <div v-if="!observations.length" class="sbx__obsempty">
            <t-icon name="layer-2" />
            <span>{{ t('kg.sb.obsEmpty') }}</span>
          </div>
          <div v-for="(ob, i) in observations" :key="i" class="sbx__obs"><span class="sbx__obs-chip">{{ t('kg.sb.observations') }}</span>{{ ob }}</div>
          <div class="sbx__sect-h">{{ t('kg.sb.recent') }}</div>
          <div v-for="ef in state?.recentEffects || []" :key="ef.id" class="sbx__eff">
            <t-tag size="small" :theme="ef.level === 'L1' ? 'primary' : 'warning'" variant="light">
              {{ ef.level === 'L1' ? t('kg.sb.effectL1') : t('kg.sb.effectL2') }}
            </t-tag>
            <span class="sbx__eff-t">T{{ ef.tick }}</span>
            <span class="sbx__eff-d">{{ ef.detail?.desc || ef.detail?.error || '-' }}</span>
          </div>
        </div>

        <!-- 未来事件 -->
        <div v-else-if="midTab === 'events'" class="sbx__mid-body">
          <div class="sbx__statrow">
            <span class="sbx__statrow-h">{{ t('kg.sb.pendingEvents') }} ({{ pendingEvents.length }})</span>
          </div>
          <div v-if="!pendingEvents.length" class="sbx__card-sub">{{ t('kg.sb.pendingEmpty') }}</div>
          <div v-for="ev in pendingEvents" :key="ev.id" class="sbx__evt">
            <div class="sbx__evt-head">
              <t-tag size="small" :theme="ev.kind === 'rule' ? 'warning' : 'primary'" variant="light">
                {{ ev.kind === 'rule' ? t('kg.sb.evtKindRule') : t('kg.sb.evtKindAction') }}
              </t-tag>
              <span class="sbx__evt-due">T{{ ev.tickDue }}</span>
              <t-tag v-if="ev.deadline" size="small" theme="danger" variant="light">deadline</t-tag>
              <t-button size="small" variant="text" theme="danger" @click="doCancelEvent(ev.id)">{{ t('kg.sb.evtCancel') }}</t-button>
            </div>
            <div class="sbx__evt-desc">{{ evtLabel(ev) }}</div>
          </div>
        </div>

        <!-- 规则系统 -->
        <div v-else class="sbx__mid-body">
          <div class="sbx__statrow">
            <span class="sbx__statrow-h">{{ t('kg.sb.traceTabRules') }} ({{ rules.length }})</span>
            <div>
              <t-button size="small" variant="text" @click="suggestRules">{{ t('kg.sb.ruleSuggest') }}</t-button>
              <t-button size="small" variant="text" theme="primary" @click="openRule()">{{ t('kg.sb.ruleAdd') }}</t-button>
            </div>
          </div>
          <div v-if="!rules.length" class="sbx__card-sub">{{ t('kg.sb.ruleEmpty') }}</div>
          <div v-for="r in rules" :key="r.id" class="sbx__rule" :class="{ 'is-off': !r.enabled }">
            <div class="sbx__rule-head">
              <t-switch size="small" :value="r.enabled" @change="(v: any) => toggleRule(r, !!v)" />
              <span class="sbx__rule-name">{{ r.name }}</span>
              <t-button size="small" variant="text" @click="openRule(r)"><t-icon name="edit" /></t-button>
              <t-popconfirm :content="t('kg.sb.ruleDeleteConfirm', { n: r.name })" @confirm="removeRule(r)">
                <t-button size="small" variant="text" theme="danger"><t-icon name="delete" /></t-button>
              </t-popconfirm>
            </div>
            <div class="sbx__rule-desc">
              {{ r.whenObject }}.{{ r.whenAttr }} {{ opLabel(r.whenOp) }} {{ r.whenValue }} →
              {{ r.thenObject }}.{{ r.thenAttr }} {{ effectLabel(r.thenEffect, r.thenValue) }} ({{ t('kg.sb.ruleDelay') }} {{ r.delayTicks }})
            </div>
          </div>
        </div>
      </div>

      <PanelSplitter v-if="!aiCollapsed" :width="colAi" :min="260" :max="520" side="r" @resize="(w: number) => setCol('ai', w)" />
      <!-- AI 推演指挥 -->
      <SandboxAIPanel ref="aiPanel" :domain-id="curWorld?.domainId || ''" :domain-name="domainNameOf(curWorld)" :world-id="worldId"
        :collapsed="aiCollapsed" @toggle="toggleAi"
        :style="aiCollapsed ? { flex: '0 0 46px', width: '46px' } : { flex: `0 0 ${colAi}px`, width: colAi + 'px' }" />
    </div>

    <!-- 新建世界 -->
    <t-dialog attach="body" v-model:visible="newDlg" :header="t('kg.sb.newWorldTitle')" width="520px" :confirm-btn="{ content: t('kg.sb.create'), loading: creating }" @confirm="doCreateWorld">
      <t-form label-align="top">
        <t-form-item :label="t('kg.sb.domainPick')">
          <t-select v-model="newForm.domainId" :placeholder="t('kg.sb.domainPickPh')" filterable>
            <t-option v-for="d in domains" :key="d.id" :value="d.id" :label="d.name" />
          </t-select>
        </t-form-item>
        <t-form-item :label="t('kg.sb.worldName')">
          <t-input v-model="newForm.name" :placeholder="t('kg.sb.worldNamePh')" />
        </t-form-item>
        <div class="sbx__formrow">
          <t-form-item :label="t('kg.sb.samplePerObject')"><t-input-number v-model="newForm.samplePerObject" :min="1" :max="50" /></t-form-item>
          <t-form-item :label="t('kg.sb.tickMinutes')"><t-input-number v-model="newForm.tickMinutes" :min="1" :max="1440" /></t-form-item>
        </div>
        <p class="sbx__note">{{ t('kg.sb.cloneNote', { n: newForm.samplePerObject }) }}</p>
      </t-form>
    </t-dialog>

    <!-- 施加行动(参数→预览→执行/排期) -->
    <t-drawer attach="body" v-model:visible="actDrawer" :header="t('kg.sb.actDrawer')" size="460px" :footer="false">
      <div v-if="!actForm.actionId">
        <div class="sbx__sect-h">{{ t('kg.sb.actPick') }}</div>
        <button v-for="a in actions" :key="a.id" class="sbx__act" @click="pickAction(a)">
          <div class="sbx__act-name">
            {{ a.name }}
            <t-tag size="small" :theme="a.risk === 'high' ? 'danger' : a.risk === 'mid' ? 'warning' : 'success'" variant="light">
              {{ t('kg.sb.actRisk') }}:{{ a.risk }}
            </t-tag>
          </div>
          <div class="sbx__act-desc">{{ a.description || a.impact }}</div>
        </button>
        <div v-if="!actions.length" class="sbx__card-sub">{{ t('kg.common.empty') }}</div>
      </div>
      <div v-else>
        <div class="sbx__sect-h">{{ t('kg.sb.actParams') }} · {{ actForm.actionName }}</div>
        <t-form label-align="top">
          <t-form-item v-for="p in actForm.paramsMeta" :key="p.name" :label="p.name">
            <t-input-number v-if="p.type === 'number'" v-model="actForm.params[p.name]" />
            <t-input v-else v-model="actForm.params[p.name]" />
          </t-form-item>
          <t-form-item :label="t('kg.sb.actTarget')">
            <t-select v-model="actForm.entityKey" clearable>
              <t-option value="" :label="t('kg.sb.actTargetAuto')" />
              <t-option v-for="e in targetEntities" :key="e.entityKey" :value="e.entityKey"
                :label="`${e.label}(${e.entityKey})`" />
            </t-select>
          </t-form-item>
        </t-form>
        <div class="sbx__btnrow">
          <t-button size="small" variant="outline" @click="actForm.actionId = ''">{{ t('kg.common.cancel') }}</t-button>
          <t-button size="small" variant="outline" :loading="actPreviewing" @click="doPreview">{{ t('kg.sb.actPreview') }}</t-button>
        </div>
        <template v-if="actForm.preview">
          <div class="sbx__sect-h">{{ t('kg.sb.actPreview') }}</div>
          <div v-for="(ef, i) in actForm.preview.effects" :key="i" class="sbx__pve">
            <div class="sbx__pve-ref">{{ ef.refs?.object }} · {{ ef.refs?.entityKey }}</div>
            <div v-for="(v, k) in ef.after || {}" :key="k" class="sbx__pve-kv">
              <span>{{ k }}</span>
              <span>{{ t('kg.sb.propBefore') }} {{ fmtAny(ef.before?.[k]) }} → {{ t('kg.sb.propAfter') }} {{ fmtAny(v) }}</span>
            </div>
            <t-tag v-if="ef.detail?.skipped" size="small" theme="warning" variant="light">{{ t('kg.sb.propSkipped') }}</t-tag>
          </div>
          <div v-if="actForm.preview.propagated" class="sbx__note">{{ t('kg.sb.actPropagated', { n: actForm.preview.propagated }) }}</div>
          <div v-for="(ob, i) in actForm.preview.observation" :key="'o' + i" class="sbx__obs">{{ ob }}</div>
        </template>
        <div class="sbx__btnrow sbx__btnrow--bt">
          <t-input-number v-model="actForm.tickDue" :min="(state?.world?.tick ?? 0) + 1" size="small" style="width: 130px" />
          <t-button size="small" variant="outline" :disabled="archived" @click="doSchedule">{{ t('kg.sb.actSchedule') }}</t-button>
          <t-button size="small" theme="primary" :disabled="archived" :loading="actApplying" @click="doApply">{{ t('kg.sb.actExecute') }}</t-button>
        </div>
      </div>
    </t-drawer>

    <!-- 检查点抽屉(保存+列表+恢复+对比入口) -->
    <t-drawer attach="body" v-model:visible="cpDrawer" :header="t('kg.sb.checkpoints')" size="420px" :footer="false">
      <div class="sbx__btnrow">
        <t-input v-model="cpName" size="small" :placeholder="t('kg.sb.cpNamePh', { tick: state?.world?.tick ?? 0 })" style="flex: 1" />
        <t-button size="small" theme="primary" :disabled="archived" @click="doSaveCp">{{ t('kg.sb.saveCp') }}</t-button>
      </div>
      <div class="sbx__btnrow">
        <t-select v-model="cmpA" size="small" style="flex: 1" :placeholder="t('kg.sb.cpA')">
          <t-option v-for="c in checkpoints" :key="c.id" :value="c.id" :label="`${c.name} (T${c.tick})`" />
        </t-select>
        <t-select v-model="cmpB" size="small" style="flex: 1" :placeholder="t('kg.sb.cpB')">
          <t-option value="current" :label="t('kg.sb.current')" />
          <t-option v-for="c in checkpoints" :key="c.id" :value="c.id" :label="`${c.name} (T${c.tick})`" />
        </t-select>
        <t-button size="small" :disabled="!cmpA || !cmpB" @click="doCompare">{{ t('kg.sb.compareRun') }}</t-button>
      </div>
      <div v-for="c in checkpoints" :key="c.id" class="sbx__cp">
        <div class="sbx__cp-head">
          <span class="sbx__cp-name">{{ c.name }}</span>
          <span class="sbx__cp-tick">T{{ c.tick }}</span>
          <t-button size="small" variant="text" :disabled="archived" @click="doRestore(c)">{{ t('kg.sb.restore') }}</t-button>
        </div>
      </div>
    </t-drawer>

    <!-- 对比结果 -->
    <t-dialog attach="body" v-model:visible="cmpDlg" :header="t('kg.sb.compareTitle')" width="760px" :footer="false">
      <div v-if="cmpResult" class="sbx__cmp">
        <div class="sbx__cmp-heads">
          <div class="sbx__cmp-side">
            <b>{{ cmpResult.a.name }} (T{{ cmpResult.a.tick }})</b>
            <t-tag size="small" :theme="postureTheme(cmpResult.a.posture?.status)" variant="light">{{ postureText(cmpResult.a.posture?.status) }}</t-tag>
          </div>
          <div class="sbx__cmp-side">
            <b>{{ cmpResult.b.name }} (T{{ cmpResult.b.tick }})</b>
            <t-tag size="small" :theme="postureTheme(cmpResult.b.posture?.status)" variant="light">{{ postureText(cmpResult.b.posture?.status) }}</t-tag>
          </div>
        </div>
        <t-table :data="cmpResult.diffs" row-key="entity" size="small" max-height="420"
          :columns="cmpCols">
          <template #empty><span class="sbx__card-sub">{{ t('kg.common.empty') }}</span></template>
        </t-table>
      </div>
    </t-dialog>

    <!-- KPI 抽屉 -->
    <t-drawer attach="body" v-model:visible="kpiDrawer" :header="t('kg.sb.kpiTitle')" size="480px" :footer="false">
      <div v-for="(k, i) in kpiDraft" :key="i" class="sbx__kpi">
        <t-input v-model="k.name" size="small" :placeholder="t('kg.sb.kpiName')" style="width: 110px" />
        <t-input v-model="k.object" size="small" :placeholder="t('kg.sb.kpiObject')" style="width: 110px" />
        <t-input v-model="k.attr" size="small" :placeholder="t('kg.sb.kpiAttr')" style="width: 110px" />
        <t-select v-model="k.agg" size="small" style="width: 72px">
          <t-option value="sum" label="sum" /><t-option value="count" label="count" /><t-option value="avg" label="avg" />
        </t-select>
        <t-input-number v-model="k.target" size="small" :min="0" :placeholder="t('kg.sb.kpiTarget')" style="width: 88px" />
        <t-select v-model="k.op" size="small" style="width: 64px">
          <t-option value="gte" :label="t('kg.sb.kpiGte')" /><t-option value="lte" :label="t('kg.sb.kpiLte')" />
        </t-select>
        <t-button size="small" variant="text" theme="danger" @click="kpiDraft.splice(i, 1)"><t-icon name="delete" /></t-button>
      </div>
      <div class="sbx__btnrow">
        <t-button size="small" variant="dashed" @click="kpiDraft.push({ name: '', object: '', attr: '', agg: 'sum' })">
          {{ t('kg.sb.kpiAdd') }}
        </t-button>
        <t-button size="small" theme="primary" :disabled="archived" @click="doSaveKpis">{{ t('kg.common.save') }}</t-button>
      </div>
      <div class="sbx__sect-h">{{ t('kg.sb.kpiTrend') }}</div>
      <div v-for="row in kpiTrendCols" :key="row.name" class="sbx__spark">
        <div class="sbx__spark-name">{{ row.name }}</div>
        <svg viewBox="0 0 200 40" preserveAspectRatio="none" class="sbx__spark-svg">
          <polyline :points="row.points" fill="none" stroke="var(--app-accent-purple, #7c4dff)" stroke-width="1.6" />
        </svg>
        <div class="sbx__spark-val">{{ row.last }}</div>
      </div>
      <div v-if="!kpiTrendCols.length" class="sbx__card-sub">{{ t('kg.common.empty') }}</div>
    </t-drawer>

    <!-- 规则编辑 -->
    <t-dialog attach="body" v-model:visible="ruleDlg" :header="ruleForm.id ? t('kg.sb.ruleEdit') : t('kg.sb.ruleAdd')" width="640px"
      :confirm-btn="{ content: t('kg.common.save'), loading: ruleSaving }" @confirm="doSaveRule">
      <t-form label-align="top">
        <t-form-item :label="t('kg.sb.ruleName')"><t-input v-model="ruleForm.name" /></t-form-item>
        <div class="sbx__sect-h">{{ t('kg.sb.ruleWhen') }}</div>
        <div class="sbx__formrow sbx__formrow--4">
          <t-form-item :label="t('kg.sb.kpiObject')"><t-input v-model="ruleForm.whenObject" /></t-form-item>
          <t-form-item :label="t('kg.sb.kpiAttr')"><t-input v-model="ruleForm.whenAttr" /></t-form-item>
          <t-form-item :label="t('kg.sb.ruleOp')">
            <t-select v-model="ruleForm.whenOp">
              <t-option v-for="o in ['lt', 'lte', 'gt', 'gte', 'eq', 'ne', 'notEmpty']" :key="o" :value="o" :label="opLabel(o)" />
            </t-select>
          </t-form-item>
          <t-form-item :label="t('kg.sb.ruleValue')"><t-input v-model="ruleForm.whenValue" /></t-form-item>
        </div>
        <div class="sbx__sect-h">{{ t('kg.sb.ruleThen') }}</div>
        <div class="sbx__formrow sbx__formrow--4">
          <t-form-item :label="t('kg.sb.kpiObject')"><t-input v-model="ruleForm.thenObject" /></t-form-item>
          <t-form-item :label="t('kg.sb.kpiAttr')"><t-input v-model="ruleForm.thenAttr" /></t-form-item>
          <t-form-item :label="t('kg.sb.ruleEffect')">
            <t-select v-model="ruleForm.thenEffect">
              <t-option value="delta" label="delta(增减)" /><t-option value="set" label="set(置为)" /><t-option value="pct" label="pct(百分比)" />
            </t-select>
          </t-form-item>
          <t-form-item :label="t('kg.sb.ruleValue')"><t-input v-model="ruleForm.thenValue" /></t-form-item>
        </div>
        <div class="sbx__formrow sbx__formrow--4">
          <t-form-item :label="t('kg.sb.ruleDelay')"><t-input-number v-model="ruleForm.delayTicks" :min="0" :max="50" /></t-form-item>
          <t-form-item :label="t('kg.sb.ruleCooldown')"><t-input-number v-model="ruleForm.cooldownTicks" :min="0" :max="100" /></t-form-item>
          <t-form-item :label="t('kg.sb.rulePriority')"><t-input-number v-model="ruleForm.priority" :min="1" :max="999" /></t-form-item>
          <t-form-item :label="t('kg.sb.ruleEnabled')"><t-switch v-model="ruleForm.enabled" /></t-form-item>
        </div>
        <t-form-item :label="t('kg.sb.ruleNote')"><t-textarea v-model="ruleForm.note" :autosize="{ minRows: 2 }" /></t-form-item>
      </t-form>
    </t-dialog>

    <!-- 建议规则采纳 -->
    <t-dialog attach="body" v-model:visible="sugDlg" :header="t('kg.sb.ruleSuggest')" width="680px" :footer="false">
      <div v-if="!suggestions.length" class="sbx__card-sub">{{ t('kg.common.empty') }}</div>
      <div v-for="(s, i) in suggestions" :key="i" class="sbx__sug">
        <div class="sbx__rule-desc">{{ s.name }}</div>
        <div class="sbx__rule-desc sbx__muted">
          {{ s.whenObject }}.{{ s.whenAttr }} {{ opLabel(s.whenOp) }} {{ s.whenValue }} → {{ s.thenObject }}.{{ s.thenAttr }}
        </div>
        <div class="sbx__rule-desc sbx__muted">{{ s.note }}</div>
        <t-button size="small" variant="outline" @click="adoptRule(s)">{{ t('kg.sb.ruleAdopt') }}</t-button>
      </div>
    </t-dialog>

    <!-- 世界模型节点 → 实体钻取 -->
    <t-drawer attach="body" v-model:visible="entDrawer" :header="entDrawerTitle" size="520px" :footer="false">
      <t-table :data="drawerEnts" size="small" max-height="600" row-key="id" :columns="entCols">
        <template #empty><span class="sbx__card-sub">{{ t('kg.common.empty') }}</span></template>
      </t-table>
    </t-drawer>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { MessagePlugin } from 'tdesign-vue-next'
import { useI18n } from 'vue-i18n'
import SandboxAIPanel from '../components/SandboxAIPanel.vue'
import SandboxPropPlayer from '../components/SandboxPropPlayer.vue'
import PanelSplitter from '../components/PanelSplitter.vue'
import {
  archiveWorld, cancelSimEvent, compareCheckpoints, createWorld, deleteSimRule, domainGraph, getWorldState,
  listActions, listCheckpoints, listDomains, listObjects, listSimRules, listWorlds, objectInstanceGraph,
  previewSimAction, applySimAction, restoreCheckpoint, saveCheckpoint, scheduleSimEvent, stepWorld,
  suggestSimRules, updateSimRule, updateWorldKpis, worldGraph, worldPropagation, saveSimRule,
  type Action, type Domain, type SandboxEntity, type SimCheckpoint, type SimEffect, type SimEvent,
  type SimRule, type SimWorld, type WorldKpi, type WorldState,
} from '../api'

const { t } = useI18n()

// ---- 布局:分栏宽度(持久化)+全屏 ----
const rootEl = ref<HTMLElement>()
const COL_KEY = 'weknora.sb.cols'
const savedCols = (() => { try { return JSON.parse(localStorage.getItem(COL_KEY) || '{}') } catch { return {} } })()
// aiOff=用户手动折叠(持久);自动折叠(放不下)仅会话级,大屏自动展开
const aiCollapsed = ref(savedCols.aiOff === true || (typeof window !== 'undefined' && window.innerWidth < 1500))
const aiCollapsedByUser = ref(savedCols.aiOff === true)
const colLeft = ref(Math.max(savedCols.left || 280, 180))
const colMid = ref(Math.max(savedCols.mid || 330, 240))
const colAi = ref(Math.max(savedCols.ai || 350, 260))
// 画布优先:窄屏(<1500)首访默认收起左栏(与孪生页同策略;用户手动展开后记忆)
const leftOpen = ref(savedCols.leftOff !== undefined ? savedCols.leftOff !== true : (typeof window !== 'undefined' && window.innerWidth >= 1800))
// 可用宽度 = 根容器 - 中央画布保底 - 手柄;单列拖宽不得把其他栏挤出屏幕
function availFor(k: 'left' | 'mid' | 'ai'): number {
  const total = rootEl.value?.clientWidth || 1280
  const centerMin = 280
  const splitters = 15
  const others = (k === 'left' ? colMid.value + colAi.value : k === 'mid' ? colLeft.value + colAi.value : colLeft.value + colMid.value)
  return Math.max(200, total - centerMin - splitters - others)
}
// 拖宽某栏时,不足的空间从其他侧栏匀出(各栏不低于自身下限;中央画布保持保底)
function yieldSpace(k: 'left' | 'mid' | 'ai', deficit: number) {
  const others: Array<{ name: 'left' | 'mid' | 'ai'; ref: { value: number }; min: number }> =
    k === 'left' ? [{ name: 'mid', ref: colMid, min: 240 }, { name: 'ai', ref: colAi, min: 260 }]
    : k === 'mid' ? [{ name: 'left', ref: colLeft, min: 180 }, { name: 'ai', ref: colAi, min: 260 }]
    : [{ name: 'left', ref: colLeft, min: 180 }, { name: 'mid', ref: colMid, min: 240 }]
  for (const o of others) {
    if (deficit <= 0) break
    const canGive = o.ref.value - o.min
    if (canGive > 0) {
      const give = Math.min(canGive, deficit)
      o.ref.value -= give
      deficit -= give
    }
  }
}
function setCol(k: 'left' | 'mid' | 'ai', w: number) {
  w = Math.round(w)
  // 拖拽只改宽度,不联动折叠(折叠走显式按钮)
  const want = w - availFor(k)
  if (want > 0) yieldSpace(k, want)
  w = Math.min(w, availFor(k))
  if (k === 'left') colLeft.value = w
  if (k === 'mid') colMid.value = w
  if (k === 'ai') colAi.value = w
  localStorage.setItem(COL_KEY, JSON.stringify({ left: colLeft.value, mid: colMid.value, ai: colAi.value, leftOff: !leftOpen.value }))
}
function toggleAi() { setAiCollapsed(!aiCollapsed.value) }
function setAiCollapsed(v: boolean) {
  aiCollapsed.value = v
  aiCollapsedByUser.value = v
  localStorage.setItem(COL_KEY, JSON.stringify({ left: colLeft.value, mid: colMid.value, ai: colAi.value, leftOff: !leftOpen.value, aiOff: v }))
}
// 窗口变化/初始:超宽时按 ai→mid→left 顺序收缩,保证 AI 面板始终可见
function fitCols() {
  const body = rootEl.value?.querySelector('.sbx__body') as HTMLElement | null
  // 守卫:布局未就绪(body 过窄,如引导弹层/首帧)时不误判溢出
  if (!body || body.clientWidth < 500) return
  // 纯算术判定(Vue 异步渲染下量 scrollWidth 是陈旧值):列宽+手柄+画布保底 ≤ 可用
  const avail = body.clientWidth
  const SPL = 15 // 三个分栏手柄
  const centerMin = 280
  const fixedW = () => (aiCollapsed.value ? colLeft.value + colMid.value + 46 : colLeft.value + colMid.value + colAi.value) + SPL + centerMin
  let guard = 40
  while (fixedW() > avail && guard-- > 0) {
    if (aiCollapsed.value) {
      if (colMid.value > 240) colMid.value -= 20
      else if (colLeft.value > 180) colLeft.value -= 20
      else break
    } else if (colAi.value > 260) colAi.value -= 20
    else if (colMid.value > 240) colMid.value -= 20
    else if (colLeft.value > 180) colLeft.value -= 20
    else { aiCollapsed.value = true; break }
  }
  // 地板仍放不下 → 自动折叠 AI 面板(会话级;用户手动折叠过的保持折叠)
  if (fixedW() > avail && !aiCollapsed.value) {
    aiCollapsed.value = true
    return
  }
  // 空间充裕且非用户折叠 → 自动展开
  if (aiCollapsed.value && !aiCollapsedByUser.value && fixedW() + 300 <= avail) {
    aiCollapsed.value = false
  }
  localStorage.setItem(COL_KEY, JSON.stringify({ left: colLeft.value, mid: colMid.value, ai: colAi.value, leftOff: !leftOpen.value }))
}
let resizeTimer: number | null = null
function onWinResize() {
  if (resizeTimer) clearTimeout(resizeTimer)
  resizeTimer = window.setTimeout(() => { fitCols() }, 200)
}
if (typeof window !== 'undefined') window.addEventListener('resize', onWinResize)
onBeforeUnmount(() => { if (resizeTimer) clearTimeout(resizeTimer); window.removeEventListener('resize', onWinResize) })
const isFull = ref(false)
async function toggleFull() {
  try {
    if (!document.fullscreenElement) { await rootEl.value?.requestFullscreen(); } else { await document.exitFullscreen() }
  } catch { /* 用户拒绝/不支持时静默 */ }
}
function onFullChange() { isFull.value = !!document.fullscreenElement }
if (typeof document !== 'undefined') document.addEventListener('fullscreenchange', onFullChange)
onBeforeUnmount(() => document.removeEventListener('fullscreenchange', onFullChange))

// ---- 基础状态 ----
const worlds = ref<SimWorld[]>([])
const worldId = ref('')
const state = ref<WorldState | null>(null)
// 世界切换器:激活世界平铺,归档世界折叠进只读分组(不再铺满顶栏)
const wpopVisible = ref(false)
const archOpen = ref(false)
const activeWorlds = computed(() => worlds.value.filter((w) => w.status !== 'archived'))
const archivedWorlds = computed(() => worlds.value.filter((w) => w.status === 'archived'))
function pickWorld(id: string) { wpopVisible.value = false; if (id !== worldId.value) switchWorld(id) }
function createWorld() { wpopVisible.value = false; openNewWorld() }
const actions = ref<Action[]>([])
const rules = ref<SimRule[]>([])
const checkpoints = ref<SimCheckpoint[]>([])
const domains = ref<Array<{ id: string; name: string }>>([])
const stepping = ref(false)
const aiPanel = ref<InstanceType<typeof SandboxAIPanel>>()

const curWorld = computed(() => worlds.value.find((w) => w.id === worldId.value))
const archived = computed(() => curWorld.value?.status === 'archived')
const posture = computed(() => state.value?.posture)
const pendingEvents = computed(() => state.value?.pendingEvents || [])
const deadlineEvent = computed(() => pendingEvents.value.find((e) => e.deadline) || null)
// 世界概览 KPI 卡
const ovEdgeCount = computed(() => (state.value?.recentEffects || []).length)
const healthScore = computed(() => {
  const h = (state.value?.posture && JSON.parse(JSON.stringify(state.value.posture)).health) || 'A'
  return h === 'A' ? 92 : h === 'B' ? 78 : 65
})
const goalOkCount = computed(() => goalRows.value.filter((g: any) => g.pass).length)
function onAiAsk(text: string) {
  aiPanel.value?.ask?.(text)
  if (aiCollapsed.value) aiCollapsed.value = false
}

const postureLabel = computed(() => {
  const s = posture.value?.status || 'normal'
  return s === 'alert' ? t('kg.sb.postureAlert') : s === 'watch' ? t('kg.sb.postureWatch') : t('kg.sb.postureNormal')
})
const postureTag = computed(() => (posture.value?.status === 'alert' ? 'danger' : posture.value?.status === 'watch' ? 'warning' : 'success'))
function postureTheme(s?: string) { return s === 'alert' ? 'danger' : s === 'watch' ? 'warning' : 'success' }
function postureText(s?: string) { return s === 'alert' ? t('kg.sb.postureAlert') : s === 'watch' ? t('kg.sb.postureWatch') : t('kg.sb.postureNormal') }

// ---- 时间线/观察 ----
interface TimelineGrp { tick: number; items: SimEffect[] }
const timeline = computed<TimelineGrp[]>(() => {
  const all: SimEffect[] = [...(state.value?.recentEffects || [])].sort((a, b) => a.tick - b.tick)
  const out: TimelineGrp[] = []
  for (const ef of all) {
    let g = out.find((x) => x.tick === ef.tick)
    if (!g) { g = { tick: ef.tick, items: [] }; out.push(g) }
    g.items.push(ef)
  }
  return out
})
const observations = computed(() => {
  const obs: string[] = []
  for (const ef of state.value?.recentEffects || []) {
    if (ef.detail?.error) obs.push(`T${ef.tick} ${ef.detail.error}`)
    if (ef.detail?.summary) obs.push(`T${ef.tick} ${ef.detail.summary}`)
  }
  return obs.slice(0, 6)
})
const tickStats = computed(() => {
  const cur = state.value?.world?.tick ?? 0
  const ef = (state.value?.recentEffects || []).filter((e) => e.tick === cur)
  return { entities: ef.length, rules: ef.filter((e) => e.level === 'L2').length }
})

function evtLabel(ev: SimEvent): string {
  if (ev.kind === 'rule') return ev.payload?.summary || ev.payload?.actionId || '-'
  const act = actions.value.find((a) => a.id === ev.payload?.actionId)
  return act?.name || ev.payload?.actionId || '-'
}
function fmtTime(v?: string) {
  if (!v) return '-'
  const d = new Date(v)
  const p = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}`
}
function fmtAny(v: any): string { return v === undefined || v === null ? '-' : String(v) }
function opLabel(op: string) {
  return { lt: '<', lte: '≤', gt: '>', gte: '≥', eq: '=', ne: '≠', notEmpty: '非空' }[op] || op
}
function effectLabel(effect: string, value: string) {
  return effect === 'set' ? `置为 ${value}` : effect === 'pct' ? `±${value}%` : `±${value}`
}
function domainNameOf(w?: SimWorld) { return domains.value.find((d) => d.id === w?.domainId)?.name || '' }

// ---- 自动执行 ----
const autoRun = ref('')
let autoTimer: number | null = null
watch(autoRun, (v) => {
  if (autoTimer) { clearInterval(autoTimer); autoTimer = null }
  if (v && !archived.value) autoTimer = window.setInterval(() => doStep(1, true), Number(v))
})
onBeforeUnmount(() => { if (autoTimer) clearInterval(autoTimer) })

// ---- 加载 ----
async function loadWorlds() {
  worlds.value = (await listWorlds()) || []
  if (!worldId.value || !worlds.value.find((w) => w.id === worldId.value)) {
    worldId.value = worlds.value.find((w) => w.status === 'active')?.id || worlds.value[0]?.id || ''
  }
  if (worldId.value) await refreshAll()
}
async function switchWorld(id: string) {
  worldId.value = id
  await refreshAll()
  redrawCurrent(true)
}
async function refreshAll() {
  if (!worldId.value) return
  try {
    state.value = await getWorldState(worldId.value)
    const domId = state.value?.world?.domainId
    if (domId) {
      actions.value = (await listActions(domId))?.filter((a) => a.status === 'published') || []
      rules.value = (await listSimRules(domId)) || []
    }
    checkpoints.value = (await listCheckpoints(worldId.value)) || []
    aiPanel.value?.loadEffects?.()
  } catch (e: any) {
    MessagePlugin.error(e?.message || String(e))
  }
}
async function doStep(n: number, silent = false) {
  if (!worldId.value || archived.value) return
  stepping.value = true
  try {
    state.value = { ...(state.value as WorldState), world: (await stepWorld(worldId.value, n)) }
    await refreshAll()
    redrawCurrent(true)
    if (!silent) aiPanel.value?.appendNote?.(`[指挥] Step +${n} → ${t('kg.sb.tick')} ${state.value?.world?.tick}`)
  } catch (e: any) {
    MessagePlugin.error(e?.message || String(e))
  } finally {
    stepping.value = false
  }
}
function jumpToTick(tick: number) { propFrom.value = Math.max(0, tick - 3); setMode('prop') }

// ---- 新建世界 ----
const newDlg = ref(false)
const creating = ref(false)
const newForm = ref({ domainId: '', name: '', samplePerObject: 20, tickMinutes: 30 })
async function openNewWorld() {
  newDlg.value = true
  if (!domains.value.length) {
    domains.value = (await listDomains()) || []
  }
  if (!newForm.value.domainId && domains.value.length) newForm.value.domainId = domains.value[0].id
}
async function doCreateWorld() {
  if (!newForm.value.domainId) return
  creating.value = true
  try {
    const w = await createWorld({
      domainId: newForm.value.domainId, name: newForm.value.name,
      config: { tickMinutes: newForm.value.tickMinutes, samplePerObject: newForm.value.samplePerObject, kpis: [] },
    })
    MessagePlugin.success(t('kg.sb.createOK'))
    newDlg.value = false
    await loadWorlds()
    if (w?.id) { worldId.value = w.id; await refreshAll(); redrawCurrent(true) }
  } catch (e: any) {
    MessagePlugin.error(e?.message || String(e))
  } finally {
    creating.value = false
  }
}
async function doArchive() {
  if (!worldId.value) return
  await archiveWorld(worldId.value)
  await loadWorlds()
}

// ---- 施加行动 ----
const actDrawer = ref(false)
const actForm = ref({
  actionId: '', actionName: '', params: {} as Record<string, any>, paramsMeta: [] as Array<{ name: string; type: string }>,
  entityKey: '', preview: null as any, tickDue: 1,
})
const actPreviewing = ref(false)
const actApplying = ref(false)
const targetEntities = computed(() => {
  const obj = actions.value.find((a) => a.id === actForm.value.actionId)
  if (!obj) return []
  return (state.value?.entities || []).filter((e) => e.objectName === (obj as any).targetObjectName || true).slice(0, 50)
})
function onActionsMenu(v: string) { if (v && v !== '-') pickAction(actions.value.find((a) => a.id === v)!) }
function openActions() { actDrawer.value = true }
function pickAction(a: Action) {
  let meta: Array<{ name: string; type: string }> = []
  try {
    const schema = typeof a.paramsSchema === 'string' ? JSON.parse(a.paramsSchema as any) : a.paramsSchema
    meta = (schema || []).map((p: any) => ({ name: p.name, type: p.type || 'string' }))
  } catch { meta = [] }
  const params: Record<string, any> = {}
  for (const m of meta) params[m.name] = m.type === 'number' ? 0 : ''
  actForm.value = { actionId: a.id, actionName: a.name, params, paramsMeta: meta, entityKey: '', preview: null, tickDue: (state.value?.world?.tick ?? 0) + 1 }
}
async function doPreview() {
  actPreviewing.value = true
  try {
    actForm.value.preview = await previewSimAction(worldId.value, actForm.value.actionId,
      { params: actForm.value.params, entityKey: actForm.value.entityKey })
  } catch (e: any) {
    MessagePlugin.error(e?.message || String(e))
  } finally { actPreviewing.value = false }
}
async function doApply() {
  actApplying.value = true
  try {
    const res = await applySimAction(worldId.value, actForm.value.actionId,
      { params: actForm.value.params, entityKey: actForm.value.entityKey })
    MessagePlugin.success(t('kg.sb.actApplyOK', { n: res?.effects?.length ?? 0 }))
    actDrawer.value = false
    await refreshAll()
    redrawCurrent(true)
    aiPanel.value?.appendNote?.(`[指挥] ${t('kg.sb.actExecute')}: ${actForm.value.actionName} → T${state.value?.world?.tick}`)
  } catch (e: any) {
    MessagePlugin.error(e?.message || String(e))
  } finally { actApplying.value = false }
}
async function doSchedule() {
  try {
    await scheduleSimEvent(worldId.value, { actionId: actForm.value.actionId, params: actForm.value.params,
      entityKey: actForm.value.entityKey, tickDue: actForm.value.tickDue, deadline: true })
    MessagePlugin.success(t('kg.sb.evtSchedule') + ' T' + actForm.value.tickDue)
    actDrawer.value = false
    await refreshAll()
  } catch (e: any) {
    MessagePlugin.error(e?.message || String(e))
  }
}
async function doCancelEvent(id: string) {
  await cancelSimEvent(worldId.value, id)
  MessagePlugin.success(t('kg.sb.evtCancelOK'))
  await refreshAll()
}

// ---- 检查点 ----
const cpDrawer = ref(false)
const cpName = ref('')
const cmpA = ref('')
const cmpB = ref('current')
const cmpDlg = ref(false)
const cmpResult = ref<any>(null)
const cmpCols = [
  { colKey: 'entity', title: '实体', width: 150 },
  { colKey: 'attr', title: '属性', width: 130 },
  { colKey: 'from', title: t('kg.sb.propBefore'), width: 130 },
  { colKey: 'to', title: t('kg.sb.propAfter'), width: 130 },
  { colKey: 'kind', title: '类型', width: 80 },
]
async function openCps() {
  cpDrawer.value = true
  checkpoints.value = (await listCheckpoints(worldId.value)) || []
}
async function doSaveCp() {
  const cp = await saveCheckpoint(worldId.value, cpName.value || undefined)
  MessagePlugin.success(t('kg.sb.cpSaveOK'))
  cpName.value = ''
  checkpoints.value = (await listCheckpoints(worldId.value)) || []
  aiPanel.value?.appendNote?.(`[指挥] ${t('kg.sb.saveCp')}: ${cp?.name} (T${cp?.tick})`)
}
async function doRestore(c: SimCheckpoint) {
  await restoreCheckpoint(worldId.value, c.id)
  await refreshAll()
  redrawCurrent(true)
  aiPanel.value?.appendNote?.(`[指挥] ${t('kg.sb.restore')} ${c.name} → T${state.value?.world?.tick}`)
}
async function doCompare() {
  cmpResult.value = await compareCheckpoints(worldId.value, cmpA.value, cmpB.value)
  cmpDlg.value = true
}

// ---- KPI ----
const kpiDrawer = ref(false)
const kpiDraft = ref<WorldKpi[]>([])
const kpiTrendCols = computed(() => {
  const hist = [...(state.value?.kpiHist || [])].sort((a, b) => a.tick - b.tick)
  if (!hist.length) return []
  const names = Object.keys(hist[0].values || {})
  return names.map((name) => {
    const vals = hist.map((h) => Number(h.values?.[name] ?? 0))
    const max = Math.max(...vals, 1)
    const min = Math.min(...vals, 0)
    const span = max - min || 1
    const pts = vals.map((v, i) => `${(i / Math.max(vals.length - 1, 1)) * 200},${38 - ((v - min) / span) * 34}`).join(' ')
    return { name, points: pts, last: vals[vals.length - 1] }
  })
})
// 目标体系:KPI 当前值 vs 目标值(lte 越低越好 / gte 越高越好),进度=完成度
const goalRows = computed(() => {
  const kpis = (state.value?.config?.kpis || []).filter((k: WorldKpi) => k.name && (k.target ?? 0) > 0)
  if (!kpis.length) return []
  const hist = [...(state.value?.kpiHist || [])].sort((a, b) => a.tick - b.tick)
  const last = hist[hist.length - 1]?.values || {}
  return kpis.map((k: WorldKpi) => {
    const target = k.target ?? 0
    const cur = Number(last[k.name] ?? 0)
    const lte = k.op === 'lte'
    const pass = lte ? cur <= target : cur >= target
    const pctRaw = lte
      ? (target > 0 ? (1 - Math.max(0, cur - target) / target) * 100 : 0)
      : (target > 0 ? (cur / target) * 100 : 0)
    const pct = Math.max(0, Math.min(999, Math.round(pctRaw)))
    const fmt = (v: number) => Math.round(v * 100) / 100
    return { name: k.name, cur: fmt(cur), target: fmt(target), unit: k.unit || '', pass, pct: Math.min(pct, 100), pctRaw: pct }
  }).sort((a: any, b: any) => (a.pass === b.pass ? b.pctRaw - a.pctRaw : a.pass ? -1 : 1))
})
watch(kpiDrawer, (v) => { if (v) kpiDraft.value = JSON.parse(JSON.stringify(state.value?.config?.kpis || [])) })
async function doSaveKpis() {
  state.value = { ...(state.value as WorldState), world: await updateWorldKpis(worldId.value, kpiDraft.value) }
  await refreshAll()
}

// ---- 规则 ----
const ruleDlg = ref(false)
const ruleSaving = ref(false)
const ruleForm = ref<SimRule>(emptyRule())
const sugDlg = ref(false)
const suggestions = ref<SimRule[]>([])
function emptyRule(): SimRule {
  return { name: '', enabled: true, priority: 100, cooldownTicks: 5, whenObject: '', whenAttr: '', whenOp: 'lt',
    whenValue: '', thenObject: '', thenAttr: '', thenEffect: 'delta', thenValue: '', viaRelation: '', delayTicks: 1, note: '' }
}
function openRule(r?: SimRule) { ruleForm.value = r ? { ...r } : emptyRule(); ruleDlg.value = true }
async function doSaveRule() {
  ruleSaving.value = true
  try {
    if (ruleForm.value.id) await updateSimRule(ruleForm.value.id, ruleForm.value)
    else await saveSimRule(curWorld.value?.domainId || '', ruleForm.value)
    MessagePlugin.success(t('kg.sb.ruleSaved'))
    ruleDlg.value = false
    rules.value = (await listSimRules(curWorld.value?.domainId || '')) || []
  } catch (e: any) {
    MessagePlugin.error(e?.message || String(e))
  } finally { ruleSaving.value = false }
}
async function toggleRule(r: SimRule, v: boolean) {
  await updateSimRule(r.id!, { ...r, enabled: v })
  rules.value = (await listSimRules(curWorld.value?.domainId || '')) || []
}
async function removeRule(r: SimRule) {
  await deleteSimRule(r.id!)
  MessagePlugin.success(t('kg.sb.ruleDeleted'))
  rules.value = (await listSimRules(curWorld.value?.domainId || '')) || []
}
async function suggestRules() {
  suggestions.value = (await suggestSimRules(curWorld.value?.domainId || '')) || []
  sugDlg.value = true
}
async function adoptRule(s: SimRule) {
  await saveSimRule(curWorld.value?.domainId || '', { ...s, enabled: true })
  sugDlg.value = false
  rules.value = (await listSimRules(curWorld.value?.domainId || '')) || []
  MessagePlugin.success(t('kg.sb.ruleSaved'))
}

// ---- G6 画布 ----
type G6Any = any
const canvasEl = ref<HTMLElement>()
const mode = ref<'world' | 'model' | 'prop' | 'inst'>('world')
const modes = [
  { key: 'world' as const, label: t('kg.sb.modeWorld') },
  { key: 'model' as const, label: t('kg.sb.modeModel') },
  { key: 'prop' as const, label: t('kg.sb.modeProp') },
  { key: 'inst' as const, label: t('kg.sb.modeInst') },
]
const midTab = ref<'trace' | 'events' | 'rules'>('trace')
const midTabs = [
  { key: 'trace' as const, label: t('kg.sb.traceTabTrace') },
  { key: 'events' as const, label: t('kg.sb.traceTabEvents') },
  { key: 'rules' as const, label: t('kg.sb.traceTabRules') },
]
const nodeFilter = ref('')
const layoutKind = ref<'hier' | 'force'>('hier')
const instSource = ref('')
let g6: G6Any = null
let g6Lib: G6Any = null
let ro: ResizeObserver | null = null
const propFrom = ref(0)

function setMode(m: 'world' | 'model' | 'prop' | 'inst') {
  mode.value = m
  redrawCurrent(true)
}
function setLayout(v: unknown) { layoutKind.value = (v as 'hier' | 'force') || 'hier'; redrawCurrent(true) }

function palette() {
  const css = getComputedStyle(document.documentElement)
  const get = (n: string, fb: string) => css.getPropertyValue(n).trim() || fb
  return {
    brand: get('--app-accent-purple', '#7c4dff'),
    blue: get('--app-accent-blue', '#2f6bff'),
    teal: get('--app-accent-teal', '#0f8f83'),
    danger: get('--td-error-color', '#d54941'),
    warn: get('--td-warning-color', '#e37318'),
    ok: get('--td-success-color', '#2ba471'),
    text: get('--td-text-color-primary', '#333'),
    stroke: get('--td-component-stroke', '#e7e7e7'),
  }
}
function layoutCfg(kind: 'hier' | 'force') {
  return kind === 'hier'
    ? { type: 'antv-dagre', rankdir: 'LR', nodesep: 26, ranksep: 70 }
    : { type: 'force', linkDistance: 120, nodeStrength: 800, preventOverlap: true }
}
async function ensureGraph() {
  if (g6 && canvasEl.value) return
  if (!canvasEl.value || !canvasEl.value.offsetWidth) return
  if (!g6Lib) g6Lib = await import('@antv/g6')
  const p = palette()
  g6 = new g6Lib.Graph({
    container: canvasEl.value,
    autoFit: 'view',
    autoResize: true,
    padding: 24,
    animation: false,
    layout: layoutCfg(layoutKind.value),
    behaviors: ['zoom-canvas', 'drag-canvas', 'drag-element'],
    node: { style: { size: 26, fill: p.brand, fillOpacity: 0.16, stroke: p.brand, lineWidth: 1.4,
      labelText: (d: any) => d.data?.label || d.id, labelPlacement: 'bottom', labelFontSize: 11, labelFill: p.text } },
    edge: { style: { stroke: p.stroke, endArrow: true, labelText: (d: any) => d.data?.label || '', labelFontSize: 10,
      labelBackground: true, labelBackgroundFill: getComputedStyle(document.documentElement).getPropertyValue('--td-bg-color-container').trim() || '#fff' } },
  })
  g6.on('node:click', (e: any) => onNodeClick(String(e.target?.id || '')))
  let roFit = 0
  ro = new ResizeObserver(() => {
    if (!canvasEl.value || !g6) return
    g6.setSize(canvasEl.value.offsetWidth, canvasEl.value.offsetHeight)
    window.clearTimeout(roFit)
    roFit = window.setTimeout(() => { try { g6.fitView({ padding: 24 }) } catch (err) { console.warn('[sbx] fitView(resize) fail', err) } }, 160)
  })
  ro.observe(canvasEl.value)
}
function destroyGraph() {
  try { g6?.destroy() } catch { /* noop */ }
  g6 = null
  ro?.disconnect()
  ro = null
}
function fitView() { try { g6?.fitView({ padding: 24 }) } catch (err) { console.warn('[sbx] fitView(btn) fail', err) } }

async function redrawCurrent(rebuild = false) {
  if (!worldId.value) return
  if (mode.value === 'inst') { await drawInstances(); return }
  if (rebuild) destroyGraph()
  await nextTick()
  await ensureGraph()
  if (!g6) return
  try {
    if (mode.value === 'world') await drawWorldModel()
    else if (mode.value === 'model') await drawModelGraph()
    else if (mode.value === 'prop') await drawPropagation()
    applyFilter()
  } catch (e) {
    console.warn('[sandbox] draw failed', e)
  }
}
function graphData(nodes: any[], edges: any[]) {
  if (!g6) return
  const p = palette()
  g6.setData({
    nodes: nodes.map((n) => ({ id: String(n.id), data: { label: n.label || n.name || String(n.id), raw: n },
      style: nodeStyle(n, p) })),
    edges: edges.map((e) => ({ id: String(e.id), source: String(e.from), target: String(e.to), data: { label: e.label || e.name || '' } })),
  })
  Promise.resolve(g6.render()).finally(() => {
    window.setTimeout(() => { try { g6?.fitView({ padding: 24 }) } catch (err) { console.warn('[sbx] fitView(render) fail', err) } }, 80)
  })
}
function nodeStyle(n: any, p: ReturnType<typeof palette>) {
  if (n.kind === 'SimAction') return { fill: p.blue, stroke: p.blue, size: 30 }
  if (n.kind === 'SimRule') return { fill: p.warn, stroke: p.warn, size: 30 }
  if (n.kind === 'SimEntity') return { fill: n.violate ? p.danger : p.teal, stroke: n.violate ? p.danger : p.teal, size: 24 }
  if (n.entities !== undefined) {
    return { fill: n.violate ? p.danger : p.brand, stroke: n.violate ? p.danger : p.brand,
      size: 22 + Math.min(n.entities, 20), iconText: String(n.entities) }
  }
  return {}
}
function applyFilter() {
  if (!g6 || !nodeFilter.value) return
  const kw = nodeFilter.value.toLowerCase()
  try {
    const data = g6.getData()
    const keep = new Set<string>()
    for (const n of data.nodes || []) {
      if (String(n.data?.label || n.id).toLowerCase().includes(kw)) {
        keep.add(String(n.id))
        for (const e of data.edges || []) {
          if (String(e.source) === String(n.id)) keep.add(String(e.target))
          if (String(e.target) === String(n.id)) keep.add(String(e.source))
        }
      }
    }
    const states: Record<string, string[]> = {}
    for (const n of data.nodes || []) if (!keep.has(String(n.id))) states[String(n.id)] = ['inactive']
    g6.setElementState(states)
  } catch { /* noop */ }
}

async function drawWorldModel() {
  const g = await worldGraph(worldId.value)
  graphData(g.nodes, g.edges)
}
async function drawModelGraph() {
  const domId = curWorld.value?.domainId
  if (!domId) return
  const g = await domainGraph(domId)
  graphData(g.nodes.map((n) => ({ id: n.id, label: n.name, entities: undefined })), g.edges)
}
async function drawPropagation() {
  const g = await worldPropagation(worldId.value, propFrom.value, state.value?.world?.tick ?? 0)
  graphData(g.nodes, g.edges)
}
async function drawInstances() {
  const domId = curWorld.value?.domainId
  if (!domId) return
  const objs = await listObjects(domId)
  const target = (objs || []).find((o) => o.status === 'published')
  if (!target) return
  const g = await objectInstanceGraph(target.id, 12)
  instSource.value = g.source || ''
  graphData(g.nodes.map((n) => ({ id: n.id, label: (n as any).label || (n as any).name || n.id })), g.edges)
}

// 世界模型点开对象 → 实体钻取
const entDrawer = ref(false)
const entDrawerTitle = ref('')
const drawerEnts = ref<SandboxEntity[]>([])
const entCols = [
  { colKey: 'label', title: '实体', width: 130 },
  { colKey: 'attrsView', title: '状态', cell: 'attrsCell' },
  { colKey: 'violations', title: '告警', width: 80, cell: 'violCell' },
]
async function onNodeClick(id: string) {
  if (mode.value !== 'world') return
  const g = await worldGraph(worldId.value)
  if (!g.nodes.find((n) => n.id === id)) return
  drawerEnts.value = await import('../api').then((m) => m.worldEntities(worldId.value, id))
  entDrawerTitle.value = id
  entDrawer.value = true
}

// ---- 挂载 ----
// 作战台暗色:TDesign 弹层/组件跟随,卸载恢复(与孪生页同法)
let prevThemeMode: string | null = null
onMounted(() => {
  prevThemeMode = document.documentElement.getAttribute('theme-mode')
  document.documentElement.setAttribute('theme-mode', 'dark')
})
onBeforeUnmount(() => {
  if (prevThemeMode === null) document.documentElement.removeAttribute('theme-mode')
  else document.documentElement.setAttribute('theme-mode', prevThemeMode)
})
onMounted(async () => {
  domains.value = (await listDomains()) || []
  await loadWorlds()
  await nextTick()
  // 挂载时字体/引导层会扰动布局,延迟到稳定后再判定溢出
  window.setTimeout(() => fitCols(), 1200)
  await redrawCurrent(true)
})
defineExpose({ openActions })
</script>

<style lang="less" scoped>
@keyframes sbx-pulse {
  0%, 100% { box-shadow: 0 0 0 0 rgba(0, 212, 160, .55); }
  55% { box-shadow: 0 0 0 5px rgba(0, 212, 160, 0); }
}
.sbx {
  height: 100%; display: flex; flex-direction: column; overflow: hidden;
  // 深色作战台:深海军蓝底 + 顶部紫罗兰光晕 + 网格纹(参照官方 11_sandbox.png)
  --sbx-bg: #0b0f1a;
  --sbx-panel: rgba(21, 27, 45, .92);
  --sbx-line: rgba(124, 129, 255, .22);
  background:
    radial-gradient(1100px 420px at 50% -8%, rgba(124, 77, 255, .14), transparent 60%),
    radial-gradient(800px 380px at 92% 108%, rgba(34, 211, 238, .07), transparent 60%),
    var(--sbx-bg);
  color: var(--td-text-color-primary);
  &::before {
    content: ''; position: absolute; inset: 0; pointer-events: none; z-index: 0;
    background-image:
      linear-gradient(rgba(124, 129, 255, .05) 1px, transparent 1px),
      linear-gradient(90deg, rgba(124, 129, 255, .05) 1px, transparent 1px);
    background-size: 40px 40px;
    mask-image: linear-gradient(180deg, rgba(0,0,0,.85), rgba(0,0,0,.3) 45%, rgba(0,0,0,.12));
  }
  > * { position: relative; z-index: 1; }

  &__top {
    display: flex; align-items: center; gap: 10px; flex: none;
    height: 52px; padding: 0 14px;
    background: linear-gradient(180deg, rgba(23, 29, 52, .97), rgba(15, 20, 38, .94));
    border-bottom: 1px solid var(--sbx-line);
    box-shadow: 0 8px 28px rgba(0, 0, 0, .28);
    overflow-x: auto; overflow-y: hidden;
    &::-webkit-scrollbar { height: 0; }
  }
  &__brandblk { display: flex; align-items: center; gap: 9px; flex: none; margin-right: 2px; }
  &__logo {
    width: 30px; height: 30px; border-radius: 8px; display: grid; place-items: center; flex: none;
    background: linear-gradient(135deg, rgba(124, 77, 255, .3), rgba(34, 211, 238, .12));
    border: 1px solid rgba(124, 129, 255, .42);
    box-shadow: 0 0 14px rgba(124, 77, 255, .28), inset 0 0 8px rgba(124, 77, 255, .14);
    svg { width: 17px; height: 17px; }
  }
  &__brandtxt {
    display: flex; flex-direction: column; line-height: 1.2; white-space: nowrap;
    b {
      font-size: 13.5px; font-weight: 700; letter-spacing: .5px;
      background: linear-gradient(90deg, #e2e6ff, #9aa2ff);
      -webkit-background-clip: text; background-clip: text; -webkit-text-fill-color: transparent;
    }
    small { font-size: 10px; color: var(--td-text-color-placeholder); letter-spacing: .7px; }
  }
  // —— 世界切换器:当前世界 + 下拉(激活平铺/归档折叠只读) ——
  &__wswitch {
    display: inline-flex; align-items: center; gap: 8px; flex: none; height: 32px;
    padding: 0 9px; border-radius: 8px; cursor: pointer; max-width: 300px;
    background: linear-gradient(160deg, rgba(38, 46, 80, .75), rgba(24, 30, 54, .85));
    border: 1px solid rgba(124, 129, 255, .35);
    transition: border-color .18s, box-shadow .18s;
    &:hover { border-color: rgba(124, 129, 255, .62); box-shadow: 0 0 12px rgba(124, 77, 255, .2); }
    &.is-arch { opacity: .72; }
  }
  &__wdot {
    width: 7px; height: 7px; border-radius: 50%; flex: none;
    &.is-live { background: #00d4a0; animation: sbx-pulse 2.2s infinite; }
    &.is-gray { background: #5a6478; }
  }
  &__wname {
    font-size: 12.5px; font-weight: 600; color: var(--td-text-color-primary);
    overflow: hidden; text-overflow: ellipsis; white-space: nowrap;
  }
  &__wmeta {
    font-size: 10px; font-weight: 700; padding: 1px 5px; border-radius: 4px; flex: none;
    background: rgba(124, 77, 255, .18); border: 1px solid rgba(124, 77, 255, .42); color: #b9c0ff;
  }
  // —— 态势指标 chips ——
  &__chips { display: flex; align-items: center; gap: 8px; flex: none; }
  &__chip {
    display: flex; flex-direction: column; align-items: flex-start; gap: 1px; white-space: nowrap;
    padding: 3px 10px; border-radius: 7px;
    border: 1px solid rgba(124, 129, 255, .16); background: rgba(19, 25, 44, .6);
    small { font-size: 9.5px; color: var(--td-text-color-placeholder); letter-spacing: .6px; }
    b { font-size: 12px; font-weight: 700; color: var(--td-text-color-primary); }
    &.is-normal b { color: #35d0b0; }
    &.is-watch b { color: #e8a23c; }
    &.is-alert b { color: #ff6b5e; }
  }
  &__chip-time b { font-size: 11px; font-variant-numeric: tabular-nums; }
  &__sp { flex: 1 1 12px; min-width: 12px; }
  // —— 操作簇:深色玻璃按钮 ——
  &__ops {
    display: flex; align-items: center; gap: 6px; flex: none;
    :deep(.t-button) {
      border-color: rgba(124, 129, 255, .28); background: rgba(26, 33, 58, .55);
      color: var(--td-text-color-primary); transition: border-color .15s, box-shadow .15s, color .15s, background .15s;
      &:hover:not(.t-is-disabled) { border-color: rgba(124, 129, 255, .62); color: #c3caff; background: rgba(38, 46, 80, .72); }
    }
  }
  &__op-ic { position: relative; }
  &__op-danger:hover:not(.t-is-disabled) { border-color: rgba(245, 90, 80, .6) !important; color: #ff8a7f !important; }
  &__op-badge {
    position: absolute; top: -5px; right: -5px; min-width: 14px; height: 14px; padding: 0 3px;
    border-radius: 7px; background: var(--app-accent-purple, #7c4dff); color: #fff;
    font-size: 9px; line-height: 14px; text-align: center; font-weight: 700;
    box-shadow: 0 0 8px rgba(124, 77, 255, .55);
  }
  &__count {
    display: inline-block; min-width: 16px; text-align: center; border-radius: 8px; font-size: 10px;
    background: var(--app-accent-purple, #7c4dff); color: #fff; padding: 0 4px; margin-left: 2px;
    box-shadow: 0 0 8px rgba(124, 77, 255, .4);
  }
  &__auto { width: 92px; }

  &__empty { flex: 1; display: flex; align-items: center; justify-content: center; }
  &__empty-card { text-align: center; padding: 48px 64px; border: 1px dashed var(--sbx-line, var(--td-component-stroke)); border-radius: 12px; }
  &__empty-title { font-size: 16px; font-weight: 700; margin-bottom: 8px; }
  &__empty-sub { color: var(--td-text-color-secondary); font-size: 12px; margin-bottom: 16px; }

  &__body { flex: 1; display: flex; min-height: 0; }

  &__left {
    flex: 0 0 auto; overflow-y: auto; padding: 10px;
    border-right: 1px solid var(--sbx-line); background: rgba(17, 22, 40, .82);
    display: flex; flex-direction: column; gap: 10px;
  }
  &__ctrl { display: flex; flex-direction: column; gap: 6px; }
  &__tick { display: flex; justify-content: space-between; font-size: 12px; color: var(--td-text-color-secondary); }
  &__tick-n { font-weight: 700; color: var(--app-accent-purple, #7c4dff); font-size: 14px; }
  &__cards { display: flex; flex-direction: column; gap: 8px; }
  &__card {
    border: 1px solid var(--sbx-line); border-radius: 8px; padding: 8px 10px;
    background: linear-gradient(160deg, rgba(28, 35, 60, .85), rgba(19, 25, 44, .9));
    box-shadow: inset 0 1px 0 rgba(150, 160, 255, .05);
    &.is-alert { border-color: rgba(245, 90, 80, .55); box-shadow: 0 0 12px rgba(245, 90, 80, .12), inset 0 1px 0 rgba(255, 120, 110, .08); }
    &.is-watch { border-color: rgba(232, 115, 24, .5); }
  }
  &__card-h { font-size: 11px; color: var(--td-text-color-secondary); margin-bottom: 6px; }
  &__card-main { display: flex; gap: 6px; flex-wrap: wrap; margin-bottom: 4px; }
  &__card-sub { font-size: 12px; color: var(--td-text-color-secondary); line-height: 1.5; }
  &__goal { border-left: 3px solid rgba(124, 129, 255, .5); padding: 5px 8px 6px; margin-bottom: 6px;
    border-radius: 6px; background: rgba(24, 30, 52, .55);
    &.is-ok { border-left-color: #22c55e; }
    &.is-bad { border-left-color: #ef4444; } }
  &__goal-row { display: flex; align-items: center; justify-content: space-between; font-size: 12px; }
  &__goal-name { font-weight: 600; color: var(--td-text-color-primary); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  &__goal-state { font-size: 11px; font-weight: 700; flex: 0 0 auto; }
  &__goal.is-ok &__goal-state { color: #4ade80; }
  &__goal.is-bad &__goal-state { color: #f87171; }
  &__goal-bar { height: 5px; border-radius: 3px; background: rgba(124, 129, 255, .16); margin: 5px 0 3px; overflow: hidden;
    i { display: block; height: 100%; background: linear-gradient(90deg, #7c81ff, #22d3ee); transition: width .6s ease; } }
  &__goal.is-bad &__goal-bar i { background: linear-gradient(90deg, #ef4444, #f59e0b); }
  &__goal-sub { font-size: 10px; color: var(--td-text-color-secondary); }
  &__risk { display: flex; align-items: center; justify-content: space-between; font-size: 12px; padding: 2px 0; }
  &__risk-idx { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  &__risk-reason { font-size: 11px; color: var(--td-text-color-secondary); margin-top: 4px; line-height: 1.5; }

  &__tl { flex: 1; min-height: 120px; display: flex; flex-direction: column; }
  &__tl-h { font-size: 11px; color: var(--td-text-color-secondary); margin-bottom: 6px; }
  &__tl-body { flex: 1; overflow-y: auto; display: flex; flex-direction: column; gap: 4px; }
  &__tl-item {
    border: 1px solid var(--sbx-line); border-radius: 6px; padding: 6px; cursor: pointer;
    background: rgba(24, 30, 52, .6);
    &:hover { border-color: rgba(124, 129, 255, .5); }
    &.is-cur { border-color: var(--app-accent-purple, #7c4dff); box-shadow: 0 0 10px rgba(124, 77, 255, .2); }
  }
  &__tl-tick { font-size: 11px; font-weight: 700; color: var(--app-accent-purple, #7c4dff); margin-bottom: 4px; }
  &__tl-evt { display: flex; align-items: flex-start; gap: 6px; margin-bottom: 3px; }
  &__tl-desc { font-size: 11px; line-height: 1.4; color: var(--td-text-color-primary); }

  &__center { flex: 1 1 280px; min-width: 280px; display: flex; flex-direction: column; background: rgba(15, 20, 36, .72); }
  &__modes {
    display: flex; align-items: center; gap: 6px; padding: 8px 12px; flex-wrap: nowrap;
    overflow-x: auto; overflow-y: hidden;
    border-bottom: 1px solid var(--sbx-line, var(--td-component-stroke));
    &::-webkit-scrollbar { height: 0; }
  }
  &__modes-spacer { flex: 1; }
  &__mode {
    border: none; background: transparent; cursor: pointer; font-size: 12px; padding: 5px 12px;
    border-radius: 14px; color: var(--td-text-color-secondary); white-space: nowrap; flex-shrink: 0;
    &.is-on { background: var(--app-accent-purple, #7c4dff); color: #fff; font-weight: 600; }
  }
  &__search { width: 160px; }
  &__player { flex: 1; min-height: 0; }
  &__ovkpis { flex: 0 0 auto; display: grid; grid-template-columns: repeat(4, 1fr); gap: 10px; padding: 12px 14px 4px; }
  &__ovkpi {
    border: 1px solid var(--sbx-line, var(--td-component-stroke)); border-radius: 10px; padding: 9px 12px;
    background: linear-gradient(160deg, rgba(28, 35, 60, .85), rgba(19, 25, 44, .9));
    span { display: block; font-size: 11px; color: var(--td-text-color-secondary); }
    b { display: block; font-size: 22px; font-weight: 800; font-family: monospace; color: #22d3ee; margin: 2px 0;
      &.is-purple { color: #c084fc; } &.is-green { color: #34d399; } &.is-amber { color: #fbbf24; } }
    small { font-size: 10px; color: var(--td-text-color-secondary); }
  }
  &__canvas { flex: 1; min-height: 0; position: relative; }
  &__chain {
    padding: 6px 12px; font-size: 11px; color: var(--td-text-color-placeholder);
    border-top: 1px solid var(--sbx-line, var(--td-component-stroke));
  }

  &__mid {
    width: 330px; flex: 0 0 330px; display: flex; flex-direction: column; overflow: hidden;
    border-left: 1px solid var(--sbx-line, var(--td-component-stroke)); background: rgba(17, 22, 40, .82);
  }
  &__mid-tabs { display: flex; border-bottom: 1px solid var(--sbx-line, var(--td-component-stroke)); }
  &__mid-tab {
    flex: 1; border: none; background: transparent; padding: 9px 0; cursor: pointer; font-size: 12px;
    color: var(--td-text-color-secondary); border-bottom: 2px solid transparent;
    &.is-on { color: var(--td-brand-color); border-bottom-color: var(--td-brand-color); font-weight: 600; }
  }
  &__mid-body { flex: 1; overflow-y: auto; padding: 10px; display: flex; flex-direction: column; gap: 8px; }
  &__statrow { display: flex; align-items: center; justify-content: space-between; }
  &__statrow-h { font-weight: 600; font-size: 13px; }
  &__statrow-sub { display: flex; gap: 6px; }
  &__sect-h { font-size: 11px; color: var(--td-text-color-secondary); margin-top: 4px; }
  &__obs {
    position: relative; border-left: 3px solid rgba(232, 115, 24, .75);
    background: linear-gradient(160deg, rgba(56, 42, 22, .55), rgba(30, 24, 18, .6));
    border-radius: 6px; padding: 7px 9px 7px 12px; font-size: 12px; line-height: 1.55;
    color: var(--td-text-color-primary); margin-bottom: 6px;
  }
  &__obs.is-timing { border-left-color: rgba(34, 211, 238, .8);
    background: linear-gradient(160deg, rgba(16, 42, 56, .55), rgba(12, 26, 38, .6)); }
  &__obs.is-timing &__obs-chip { color: #67e8f9; border-color: rgba(34, 211, 238, .55); }
  &__obs-chip {
    display: inline-block; font-size: 10px; font-weight: 700; color: #f8b26a;
    border: 1px solid rgba(232, 115, 24, .55); border-radius: 4px; padding: 0 5px; margin-right: 6px;
    vertical-align: 1px;
  }
  &__obsempty {
    display: flex; flex-direction: column; align-items: center; gap: 6px; padding: 22px 0;
    color: var(--td-text-color-secondary); font-size: 12px;
    :deep(.t-icon) { font-size: 26px; opacity: .5; }
  }
  &__obs-x {
    font-size: 12px; line-height: 1.5; padding: 6px 8px; border-radius: 6px;
    background: var(--td-warning-color-1, rgba(227, 115, 24, .08)); color: var(--td-text-color-primary);
  }
  &__eff { display: flex; align-items: flex-start; gap: 6px; font-size: 12px; }
  &__eff-t { color: var(--td-text-color-secondary); font-size: 11px; flex-shrink: 0; }
  &__eff-d { line-height: 1.4; }
  &__evt { border: 1px solid var(--sbx-line, var(--td-component-stroke)); border-radius: 8px; padding: 8px;
    background: linear-gradient(160deg, rgba(28, 35, 60, .8), rgba(19, 25, 44, .88)); }
  &__evt-head { display: flex; align-items: center; gap: 6px; }
  &__evt-due { font-weight: 700; color: var(--app-accent-purple, #7c4dff); }
  &__evt-desc { font-size: 12px; color: var(--td-text-color-secondary); margin-top: 4px; line-height: 1.5; }
  &__rule { border: 1px solid var(--sbx-line, var(--td-component-stroke)); border-radius: 8px; padding: 8px;
    background: linear-gradient(160deg, rgba(28, 35, 60, .8), rgba(19, 25, 44, .88)); &.is-off { opacity: .5; } }
  &__rule-head { display: flex; align-items: center; gap: 6px; }
  &__rule-name { font-size: 12px; font-weight: 600; flex: 1; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  &__rule-desc { font-size: 11px; color: var(--td-text-color-secondary); margin-top: 4px; line-height: 1.5; }
  &__muted { color: var(--td-text-color-placeholder); }
  &__sug { border: 1px solid var(--sbx-line, var(--td-component-stroke)); border-radius: 8px; padding: 8px;
    background: linear-gradient(160deg, rgba(28, 35, 60, .8), rgba(19, 25, 44, .88)); margin-bottom: 8px; display: flex; flex-direction: column; gap: 4px; align-items: flex-start; }

  &__formrow { display: flex; gap: 10px; &--4 > * { flex: 1; } }
  &__note { font-size: 11px; color: var(--td-text-color-placeholder); line-height: 1.6; }
  &__btnrow { display: flex; gap: 8px; align-items: center; margin: 8px 0; &--bt { border-top: 1px solid var(--sbx-line, var(--td-component-stroke)); padding-top: 10px; } }
  &__act {
    width: 100%; text-align: left; border: 1px solid var(--sbx-line, var(--td-component-stroke)); border-radius: 8px;
    padding: 10px; margin-bottom: 8px; cursor: pointer; background: transparent;
    &:hover { border-color: var(--td-brand-color); }
  }
  &__act-name { display: flex; align-items: center; gap: 8px; font-weight: 600; font-size: 13px; }
  &__act-desc { font-size: 12px; color: var(--td-text-color-secondary); margin-top: 4px; line-height: 1.5; }
  &__pve { border: 1px solid var(--sbx-line, var(--td-component-stroke)); border-radius: 8px; padding: 8px;
    background: linear-gradient(160deg, rgba(28, 35, 60, .8), rgba(19, 25, 44, .88)); margin-bottom: 6px; }
  &__pve-ref { font-size: 12px; font-weight: 600; margin-bottom: 4px; }
  &__pve-kv { display: flex; justify-content: space-between; font-size: 12px; color: var(--td-text-color-secondary); }
  &__cp { border-bottom: 1px solid var(--sbx-line, var(--td-component-stroke)); padding: 8px 0; }
  &__cp-head { display: flex; align-items: center; gap: 8px; }
  &__cp-name { font-weight: 600; font-size: 13px; flex: 1; }
  &__cp-tick { color: var(--td-text-color-secondary); font-size: 12px; }
  &__kpi { display: flex; gap: 6px; margin-bottom: 6px; align-items: center; }
  &__spark { display: flex; align-items: center; gap: 8px; margin-bottom: 6px; }
  &__spark-name { width: 90px; font-size: 12px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  &__spark-svg { flex: 1; height: 40px; border: 1px solid var(--sbx-line, var(--td-component-stroke)); border-radius: 6px; background: rgba(15, 20, 36, .6); }
  &__spark-val { width: 60px; text-align: right; font-size: 12px; font-weight: 600; }
  &__cmp-heads { display: flex; gap: 16px; margin-bottom: 10px; }
  &__cmp-side { display: flex; align-items: center; gap: 8px; }
}
:global(.sbx-inactive) { opacity: .25; }
</style>

<style lang="less">
/* 世界切换器弹层(t-popup 传送至 body,需全局样式) */
.sbx-wpop .t-popup__content {
  padding: 0; border-radius: 10px;
  border: 1px solid rgba(124, 129, 255, .3);
  background: linear-gradient(175deg, #12182c, #0c1120);
  box-shadow: 0 14px 44px rgba(0, 0, 0, .55);
}
.sbx__wpop { width: 272px; padding: 6px; display: flex; flex-direction: column; }
.sbx__wpop-h {
  font-size: 10.5px; color: #8b93b8; letter-spacing: 1px; padding: 6px 8px 7px;
  display: flex; justify-content: space-between; align-items: center;
  border-bottom: 1px solid rgba(124, 129, 255, .14); margin-bottom: 5px;
  span { color: #565f80; font-weight: 700; }
}
.sbx__wpop-none { padding: 10px 9px; color: #565f80; font-size: 11.5px; text-align: center; }
.sbx__wpop-row {
  display: flex; align-items: center; gap: 8px; width: 100%; text-align: left;
  padding: 7px 9px; border: 0; border-radius: 7px; background: transparent; cursor: pointer;
  color: #ccd2ee; font-size: 12.5px; transition: background .12s;
  &:hover { background: rgba(124, 129, 255, .1); }
  &.is-on { background: rgba(124, 77, 255, .16); color: #fff; }
  &.is-arch { color: #79819f; &:hover { background: rgba(124, 129, 255, .07); } }
}
.sbx__wpop-name { flex: 1; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; text-align: left; }
.sbx__wpop-badge {
  font-size: 9.5px; padding: 1px 6px; border-radius: 8px; flex: none;
  color: #35d0b0; border: 1px solid rgba(53, 208, 176, .4); background: rgba(53, 208, 176, .1);
}
.sbx__wpop-ro {
  font-size: 9.5px; padding: 1px 6px; border-radius: 8px; flex: none;
  color: #79819f; border: 1px solid rgba(121, 129, 159, .35);
}
.sbx__wpop-fold {
  display: flex; align-items: center; gap: 4px; width: 100%; padding: 6px 9px; margin-top: 2px;
  background: transparent; border: 0; color: #79819f; font-size: 11px; cursor: pointer;
  text-align: left; border-radius: 7px;
  &:hover { color: #aab1d4; }
}
.sbx__wpop-new {
  display: flex; align-items: center; justify-content: center; gap: 5px; margin-top: 5px;
  padding: 7px; border-radius: 7px; border: 1px dashed rgba(124, 129, 255, .4);
  background: transparent; color: #b9c0ff; font-size: 12px; cursor: pointer; transition: all .15s;
  &:hover { border-color: rgba(124, 77, 255, .7); background: rgba(124, 77, 255, .12); }
}
</style>
