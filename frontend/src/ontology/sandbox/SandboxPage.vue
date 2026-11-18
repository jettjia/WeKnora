<template>
  <div ref="rootEl" class="sbx-root h-full min-h-0 flex-1 flex flex-col bg-[var(--sbx-bg)] text-slate-100 overflow-hidden select-none text-xs"
    :class="{ 'fixed inset-0 z-[999]': pseudoFull }" :data-sbx-theme="effectiveTheme">
    <!-- 1. 子头部:面包屑 + 世界切换 + 操作簇 -->
    <div class="h-10 shrink-0 bg-[var(--sbx-header)] border-b border-slate-800 px-4 flex items-center justify-between relative z-30">
      <div class="flex items-center gap-3 min-w-0 overflow-x-auto whitespace-nowrap">
        <div class="flex items-center gap-1.5 font-medium shrink-0 whitespace-nowrap">
          <span class="text-slate-100">推演沙盘</span>
          <span class="text-slate-500">/</span>
          <button class="flex items-center gap-1.5 text-slate-300 hover:text-slate-100 transition px-1.5 py-0.5 rounded hover:bg-slate-800/70 whitespace-nowrap"
            @click="wpop = !wpop">
            <span class="truncate max-w-[180px]">{{ curWorld?.name || '未选择世界' }}</span>
            <ChevronDown class="w-3 h-3 text-slate-500 shrink-0" />
          </button>
          <span v-if="curWorld" class="px-1.5 py-0.5 rounded text-[10px] border"
            :class="archived ? 'bg-slate-800 text-slate-400 border-slate-700' : 'bg-emerald-950 text-emerald-400 border-emerald-500/50'">
            {{ archived ? '已归档' : '运行中' }}
          </span>
        </div>

        <div class="h-3.5 w-px bg-slate-700 shrink-0" />

        <div class="flex items-center gap-1.5 text-slate-400 shrink-0">
          <span>场景:</span>
          <span class="bg-slate-800 px-2 py-0.5 rounded text-slate-200 border border-slate-700 font-mono text-[11px]">主时间线</span>
        </div>
        <div class="flex items-center gap-1.5 text-slate-400 shrink-0 min-w-0">
          <span>主图谱:</span>
          <span class="bg-slate-800 px-2 py-0.5 rounded text-slate-200 border border-slate-700 font-mono text-[11px] truncate max-w-[140px]">
            {{ domainName || '—' }}
          </span>
        </div>
      </div>

      <div class="flex items-center gap-2 shrink-0">
        <t-dropdown trigger="click">
          <span class="text-slate-400 font-mono text-[11px] cursor-pointer hover:text-cyan-300 transition">
            可选行动 {{ actions.length }}/{{ actions.length }}
          </span>
          <t-dropdown-menu>
            <t-dropdown-item v-for="a in actions" :key="a.id" :value="a.id" @click="onActionsMenu(a.id)">{{ a.name }} · 风险 {{ a.risk || '-' }}</t-dropdown-item>
            <t-dropdown-item v-if="!actions.length" value="-" disabled>本域暂无已发布行动</t-dropdown-item>
          </t-dropdown-menu>
        </t-dropdown>

        <button class="px-2.5 py-1 rounded bg-slate-800 hover:bg-slate-700 text-slate-200 border border-slate-700 transition disabled:opacity-40"
          :disabled="!worldId || archived" @click="saveCpQuick">保存检查点</button>

        <button class="relative px-2.5 py-1 rounded bg-slate-800 hover:bg-slate-700 text-slate-200 border border-slate-700 transition disabled:opacity-40"
          :disabled="!worldId" @click="openCps">
          <span>检查点</span>
          <span v-if="checkpoints.length" class="ml-1 px-1 py-0.5 bg-rose-600 text-white rounded-full text-[9px] font-bold">{{ checkpoints.length }}</span>
        </button>

        <button class="px-2.5 py-1 rounded bg-slate-800 hover:bg-slate-700 text-slate-200 border border-slate-700 transition disabled:opacity-40"
          :disabled="!worldId" @click="refreshAll">刷新状态</button>

        <button class="px-2.5 py-1 rounded bg-slate-800 hover:bg-slate-700 text-slate-200 border border-slate-700 transition flex items-center gap-1 disabled:opacity-40"
          :disabled="!worldId" :title="reportExporting ? '正在导出…' : '导出推演报告(Markdown)'" @click="doExportReport">
          <Bookmark class="w-3 h-3 text-cyan-400" />
          <span>导出报告</span>
        </button>

        <button class="px-2.5 py-1 rounded bg-slate-800 hover:bg-slate-700 text-slate-200 border border-slate-700 transition flex items-center gap-1"
          @click="toggleRight">
          <Columns class="w-3 h-3 text-cyan-400" />
          <span>{{ rightOpen ? '全屏图谱' : '展开控制台' }}</span>
        </button>
        <button class="px-2 py-1 rounded bg-slate-800 hover:bg-slate-700 text-slate-200 border border-slate-700 transition flex items-center"
          :title="isFull ? '退出全屏' : '整页全屏'" @click="toggleFull">
          <Minimize2 v-if="isFull" class="w-3.5 h-3.5 text-cyan-300" />
          <Maximize2 v-else class="w-3.5 h-3.5 text-cyan-300" />
        </button>
      </div>
    </div>

    <!-- 世界切换弹层 -->
    <div v-if="wpop" class="fixed inset-0 z-40" @click="wpop = false" />
    <div v-if="wpop" class="absolute left-24 top-9 z-50 w-80 rounded-lg border border-slate-700 bg-[var(--sbx-popover)] shadow-2xl p-2">
      <div class="flex items-center justify-between px-2 py-1.5 text-[10px] text-slate-500 tracking-widest border-b border-slate-800 mb-1">
        <span>推演世界 · {{ filterDomainName || '—' }}</span>
        <span class="font-mono">{{ activeWorlds.length + archivedWorlds.length }}</span>
      </div>
      <button v-for="wd in activeWorlds" :key="wd.id"
        class="w-full flex items-center gap-2 px-2 py-1.5 rounded text-left transition"
        :class="wd.id === worldId ? 'bg-[var(--td-brand-color-light)] text-[var(--td-brand-color)]' : 'text-slate-300 hover:bg-slate-800/70'"
        @click="pickWorld(wd.id)">
        <span class="w-2 h-2 rounded-full bg-emerald-400 shrink-0" style="box-shadow:0 0 6px rgba(52,211,153,.8)" />
        <span class="min-w-0 flex-1">
          <span class="block truncate">{{ wd.name }}</span>
          <span class="block text-[10px] text-[var(--td-text-color-secondary)] truncate">{{ domainNameOf(wd) || '—' }} · T{{ wd.tick }}</span>
        </span>
        <span class="text-[9px] px-1.5 py-0.5 rounded border border-emerald-500/40 text-emerald-400 bg-emerald-950 shrink-0">运行中</span>
      </button>
      <div v-if="!activeWorlds.length" class="px-2 py-3 text-[11px] text-slate-500 text-center">该业务域暂无运行中的世界</div>

      <template v-if="archivedWorlds.length">
        <button class="w-full flex items-center gap-1 px-2 py-1.5 mt-1 rounded text-left text-[11px] text-slate-500 hover:text-slate-300 transition"
          @click="archOpen = !archOpen">
          <ChevronDown v-if="archOpen" class="w-3 h-3" /><ChevronRight v-else class="w-3 h-3" />
          已归档世界 · {{ archivedWorlds.length }}
        </button>
        <template v-if="archOpen">
          <button v-for="wd in archivedWorlds" :key="wd.id"
            class="w-full flex items-center gap-2 px-2 py-1.5 rounded text-left text-slate-400 hover:bg-slate-800/50 transition"
            @click="pickWorld(wd.id)">
            <span class="w-2 h-2 rounded-full bg-slate-600 shrink-0" />
            <span class="truncate flex-1">{{ wd.name }}</span>
            <span class="text-[9px] px-1.5 py-0.5 rounded border border-slate-700 text-slate-500 shrink-0">只读</span>
          </button>
        </template>
      </template>

      <button class="w-full mt-1.5 py-1.5 rounded border border-dashed border-[var(--td-brand-color)] text-[var(--td-brand-color)] text-[11px] hover:bg-[var(--td-brand-color-light)] transition flex items-center justify-center gap-1"
        @click="wpop = false; openNewWorld()">
        <Plus class="w-3 h-3" /> 新建世界
      </button>
    </div>

    <!-- 2. 顶部状态条:12 栅格 7 卡 -->
    <div class="h-24 shrink-0 bg-[var(--sbx-panel)] border-b border-slate-800 px-4 py-2 grid grid-cols-12 gap-2.5 items-stretch">
      <!-- 卡1 推进控制 -->
      <div class="col-span-2 bg-slate-900/80 border border-slate-800 rounded-lg p-2 flex flex-col justify-between">
        <div class="text-[9px] text-slate-500 truncate" title="what-if 推演由 AI 对话驱动;手动步进用于专家检查世界状态">
          what-if 推演 → 右侧 AI 对话提问
        </div>
        <div class="flex items-center gap-1.5 my-1">
          <button class="flex-1 py-0.5 rounded bg-slate-800 hover:bg-slate-700 text-slate-200 border border-slate-700 font-mono transition text-[11px] disabled:opacity-40"
            :disabled="archived || stepping" @click="doStep(1)">Step +1</button>
          <button class="flex-1 py-0.5 rounded bg-slate-800 hover:bg-slate-700 text-slate-200 border border-slate-700 font-mono transition text-[11px] disabled:opacity-40"
            :disabled="archived || stepping" @click="doStep(10)">Step +10</button>
        </div>
        <div class="text-[10px] text-slate-400 font-mono leading-tight truncate">
          <div>Tick: <b class="text-cyan-400 font-bold">{{ tick }}</b> · 阶段: <b class="text-purple-400 font-bold">{{ curStage }}/{{ propStages.length }}</b></div>
          <div class="text-[9px] truncate" :class="pendingEventCount ? 'text-emerald-400' : 'text-amber-400'">
            {{ pendingEventCount ? `待执行事件 ${pendingEventCount} 条` : '无待执行事件:推进不会产生业务变化' }}
          </div>
          <div class="text-[9px] text-slate-500">sim_time: {{ fmtTime(st?.world?.simTime) }}</div>
        </div>
      </div>

      <!-- 卡2 传播阶段 -->
      <div class="col-span-1 bg-slate-900/80 border border-slate-800 rounded-lg p-2 flex flex-col justify-between min-w-0">
        <span class="text-slate-400 text-[10px]">因果传播阶段</span>
        <div class="text-sm font-bold font-mono text-purple-400 truncate">
          {{ propStages[Math.max(0, curStage - 1)]?.pill || '待触发' }}
        </div>
        <span class="text-[10px] text-slate-500 truncate">
          最新 T{{ propStages[Math.max(0, curStage - 1)]?.tick ?? '—' }} · {{ propStages[Math.max(0, curStage - 1)]?.level ?? '—' }}
        </span>
      </div>

      <!-- 卡3 世界状态 -->
      <div class="col-span-2 bg-slate-900/80 border border-slate-800 rounded-lg p-2 flex flex-col justify-between cursor-pointer hover:border-slate-700 transition min-w-0"
        @click="selectedSubTab = 'overview'">
        <div class="flex items-center justify-between text-[10px] text-slate-400">
          <span>世界状态</span>
          <span class="flex items-center gap-1 font-medium"
            :class="posture?.status === 'alert' ? 'text-rose-400' : posture?.status === 'watch' ? 'text-amber-400' : 'text-emerald-400'">
            <span class="w-1.5 h-1.5 rounded-full"
              :class="posture?.status === 'alert' ? 'bg-rose-400' : posture?.status === 'watch' ? 'bg-amber-400' : 'bg-emerald-400'" />
            态势{{ postureLabel }}
          </span>
        </div>
        <div class="flex items-baseline gap-2 min-w-0">
          <span class="font-semibold text-xs truncate"
            :class="posture?.status === 'alert' ? 'text-rose-400' : posture?.status === 'watch' ? 'text-amber-300' : 'text-emerald-300'">
            {{ posture?.summary || '世界平稳运行' }}
          </span>
        </div>
        <span class="text-[9px] text-slate-500">健康 {{ (posture as any)?.health || 'A' }} · 可控性 {{ (posture as any)?.controllability || '-' }} · 点击查看详情</span>
      </div>

      <!-- 卡4 阻断预警 -->
      <div class="col-span-1 bg-slate-900/80 border border-slate-800 rounded-lg p-2 flex flex-col justify-between min-w-0">
        <span class="text-slate-400 text-[10px]">阻断预警</span>
        <div class="text-base font-bold font-mono" :class="violatedCount ? 'text-rose-400' : 'text-emerald-400'">{{ violatedCount }}</div>
        <span class="text-[10px] text-slate-500 truncate">实体规则违反</span>
      </div>

      <!-- 卡5 时机感知窗口 -->
      <div class="col-span-2 bg-slate-900/80 border border-slate-800 rounded-lg p-2 flex flex-col justify-between min-w-0">
        <span class="text-slate-400 text-[10px]">时机感知窗口</span>
        <div class="font-bold text-xs truncate" :class="deadlineEvent ? 'text-amber-400' : 'text-slate-500'">
          {{ deadlineEvent ? `Tick #${tick}~#${deadlineEvent.tickDue}` : '暂无干预窗口' }}
        </div>
        <span class="text-[10px] leading-snug truncate" :class="deadlineEvent ? 'text-amber-300/80' : 'text-slate-500'">
          {{ deadlineEvent ? evtLabel(deadlineEvent) + ' · 截止窗口已标记' : '排期行动并标记截止窗口' }}
        </span>
      </div>

      <!-- 卡6 实时风险 -->
      <div class="col-span-2 bg-slate-900/80 border border-slate-800 rounded-lg p-1.5 flex flex-col justify-between min-w-0">
        <span class="text-slate-400 text-[10px]">实时风险评分</span>
        <div class="space-y-0.5 text-[10px]">
          <div v-for="(r, i) in topRisks" :key="i" class="flex items-center justify-between gap-2">
            <span class="truncate text-slate-300">{{ Number(i) + 1 }} {{ r.label }}</span>
            <span class="font-mono font-bold shrink-0" :class="r.score >= 0.5 ? 'text-rose-400' : 'text-amber-400'">
              {{ Number(r.score || 0).toFixed(2) }}
            </span>
          </div>
          <div v-if="!topRisks.length" class="text-slate-500">暂无风险实体</div>
        </div>
      </div>

      <!-- 卡7 激活因果规则 -->
      <div class="col-span-2 bg-slate-900/80 border border-slate-800 rounded-lg p-2 flex flex-col justify-between min-w-0">
        <span class="text-slate-400 text-[10px]">激活因果规则</span>
        <div class="text-cyan-300 font-mono text-[10px] truncate">{{ latestRule?.name || (rules.filter((r) => r.enabled).length + ' 条规则已启用') }}</div>
        <span class="text-[10px] text-slate-500 truncate">
          {{ latestRule ? `${latestRule.whenObject}.${latestRule.whenAttr} ${opLabel(latestRule.whenOp)} ${latestRule.whenValue}` : '域级 L2 传播规则' }}
        </span>
      </div>
    </div>

    <!-- 3. 工作区 -->
    <div ref="bodyEl" class="flex-1 flex overflow-hidden min-h-0">
      <!-- 左:推演世界(场景探索) -->
      <template v-if="leftOpen">
        <div :style="{ width: leftWidth + 'px' }" class="shrink-0 bg-[var(--sbx-aside)] border-r border-slate-800 flex flex-col justify-between p-2 overflow-hidden">
          <div class="min-h-0 flex flex-col">
            <div class="flex items-center justify-between pb-2 border-b border-slate-800 text-slate-300 font-medium shrink-0">
              <span class="truncate">推演世界</span>
              <div class="flex items-center gap-1 text-slate-500">
                <RefreshCw class="w-3 h-3 hover:text-slate-300 cursor-pointer" title="刷新世界" @click="refreshAll" />
                <Plus class="w-3 h-3 hover:text-slate-300 cursor-pointer" title="新建世界" @click="openNewWorld" />
                <button class="hover:text-slate-300 p-0.5 rounded" title="收起世界栏" @click="leftOpen = false">
                  <ChevronLeft class="w-3.5 h-3.5 text-slate-400 hover:text-cyan-400" />
                </button>
              </div>
            </div>
            <div class="mt-2 shrink-0">
              <select v-model="domainFilter"
                class="w-full bg-slate-900/80 border border-slate-800 rounded px-1.5 py-1 text-[11px] text-slate-300 focus:outline-none focus:border-cyan-500/50 cursor-pointer"
                title="业务域(沙盘按域隔离)">
                <option v-for="d in domains" :key="d.id" :value="d.id">{{ d.name }}</option>
              </select>
            </div>
            <div class="mt-1.5 space-y-1 overflow-y-auto pr-0.5">
              <div v-for="wd in activeWorlds" :key="wd.id" @click="pickWorld(wd.id)"
                class="p-1.5 rounded border text-xs cursor-pointer transition"
                :class="wd.id === worldId
                  ? 'bg-[var(--td-brand-color-light)] border-[var(--td-brand-color)] text-[var(--td-brand-color)]'
                  : 'bg-[var(--td-bg-color-container)] hover:bg-[var(--td-bg-color-container-hover)] border-[var(--td-component-stroke)] text-[var(--td-text-color-secondary)]'">
                <div class="flex items-center justify-between gap-1 min-w-0">
                  <div class="flex items-center gap-1.5 min-w-0">
                    <span class="w-2 h-2 rounded-full shrink-0" :class="wd.id === worldId ? 'bg-[var(--td-brand-color)]' : 'bg-[var(--td-success-color)]'" />
                    <span class="truncate">{{ wd.name }}</span>
                  </div>
                  <span v-if="wd.id === worldId" class="text-[9px] px-1 py-0.2 rounded bg-[var(--td-brand-color-light)] text-[var(--td-brand-color)] border border-[var(--td-brand-color)] shrink-0">激活</span>
                </div>
                <div class="text-[10px] text-[var(--td-text-color-secondary)] mt-0.5 pl-3.5 truncate">{{ domainNameOf(wd) || '—' }} · T{{ wd.tick }}</div>
              </div>
              <div v-if="!activeWorlds.length" class="text-[11px] text-slate-500 p-2">
                <div v-if="autoBuilding" class="flex items-center gap-1.5 text-cyan-300">
                  <span class="w-1.5 h-1.5 rounded-full bg-cyan-400 animate-ping shrink-0" />
                  正在为「{{ filterDomainName || '该业务域' }}」构建推演世界(抽样克隆)…
                </div>
                <template v-else-if="autoBuildError">
                  <div class="text-rose-400 leading-snug mb-1.5">{{ autoBuildError }}</div>
                  <button class="px-2 py-1 rounded bg-slate-800 border border-slate-700 text-slate-300 text-[10px] hover:bg-slate-700 transition"
                    @click="ensureWorldForDomain(domainFilter)">重试构建</button>
                </template>
                <template v-else>
                  {{ domainFilter ? '正在准备该业务域的推演世界…' : '暂无运行中的世界' }}
                </template>
              </div>

              <button v-if="archivedWorlds.length" class="w-full flex items-center gap-1 pt-1.5 text-[10px] text-slate-500 hover:text-slate-300 transition"
                @click="archOpen = !archOpen">
                <ChevronDown v-if="archOpen" class="w-3 h-3" /><ChevronRight v-else class="w-3 h-3" />
                已归档 · {{ archivedWorlds.length }}
              </button>
              <template v-if="archOpen">
                <div v-for="wd in archivedWorlds" :key="wd.id" @click="pickWorld(wd.id)"
                  class="p-1.5 rounded border text-[11px] cursor-pointer transition flex items-center justify-between gap-1 border-slate-800/70 text-slate-500 hover:bg-slate-800/40"
                  :class="wd.id === worldId ? 'bg-slate-800/60' : ''">
                  <div class="flex items-center gap-1.5 min-w-0">
                    <span class="w-2 h-2 rounded-full bg-slate-600 shrink-0" />
                    <span class="truncate">{{ wd.name }}</span>
                  </div>
                  <span class="text-[9px] px-1 rounded border border-slate-700 shrink-0">只读</span>
                </div>
              </template>
            </div>
          </div>
          <div class="grid grid-cols-3 gap-1 pt-2 border-t border-slate-800 shrink-0">
            <button class="py-1 rounded bg-slate-800 hover:bg-slate-700 text-slate-300 text-center transition text-[10px]" @click="openNewWorld">新建</button>
            <t-popconfirm content="归档当前世界?归档后只读保留" @confirm="doArchive">
              <button class="py-1 w-full rounded bg-slate-800 hover:bg-slate-700 text-slate-300 text-center transition text-[10px] disabled:opacity-40"
                :disabled="!worldId || archived">归档</button>
            </t-popconfirm>
            <button class="py-1 rounded bg-slate-800 hover:bg-slate-700 text-slate-300 text-center transition text-[10px]" @click="kpiDlg = true">KPI</button>
          </div>
        </div>
        <div class="w-1.5 shrink-0 cursor-col-resize bg-slate-900/80 hover:bg-cyan-500/70 border-r border-slate-800/80 transition-colors"
          title="拖拽调整宽度" @mousedown="startDrag('left', $event)" @dblclick="leftWidth = 184" />
      </template>
      <div v-else class="w-8 shrink-0 bg-[var(--sbx-aside)] border-r border-slate-800 flex flex-col items-center py-3 cursor-pointer hover:bg-slate-800/50 transition group"
        title="展开世界栏" @click="leftOpen = true">
        <ChevronRight class="w-3.5 h-3.5 text-slate-400 group-hover:text-cyan-400 mb-2" />
        <span class="text-[11px] text-slate-400 group-hover:text-cyan-300 tracking-widest font-medium" style="writing-mode: vertical-lr">推演世界</span>
      </div>

      <!-- 中央:4 页签画布 -->
      <div class="flex-1 flex flex-col min-w-0 bg-[var(--sbx-canvas)] overflow-hidden relative">
        <div class="h-11 shrink-0 bg-[var(--sbx-header)] border-b border-slate-800/90 px-4 flex items-center gap-3 z-20 overflow-x-auto">
          <button v-for="tb in subTabs" :key="tb.key" @click="selectedSubTab = tb.key"
            class="flex items-center gap-1.5 px-3.5 py-1.5 transition text-xs whitespace-nowrap shrink-0"
            :class="tb.key === 'propagation'
              ? (selectedSubTab === tb.key
                ? 'rounded-lg font-bold bg-[var(--td-brand-color-light)] border-2 border-[var(--td-brand-color)] text-[var(--td-brand-color)]'
                : 'rounded-lg font-bold text-slate-400 hover:text-slate-200 hover:bg-slate-900')
              : (selectedSubTab === tb.key
                ? 'rounded-md font-medium bg-slate-800 text-slate-100 border border-slate-700 shadow-sm'
                : 'rounded-md font-medium text-slate-400 hover:text-slate-200')">
            <span :class="tb.iconClass">{{ tb.icon }}</span>
            <span>{{ tb.label }}</span>
          </button>
        </div>

        <OverviewTab v-if="selectedSubTab === 'overview'" />
        <OntologyTab v-else-if="selectedSubTab === 'ontology'" />
        <PropagationTab v-else-if="selectedSubTab === 'propagation'" @ask="askAi" />
        <InstancesTab v-else />
      </div>

      <!-- 右:传播过程 + AI 指挥台 -->
      <template v-if="rightOpen">
        <div class="w-1.5 shrink-0 cursor-col-resize bg-slate-900/80 hover:bg-cyan-500/70 border-l border-slate-800/80 transition-colors"
          title="拖拽调整宽度" @mousedown="startDrag('trace', $event)" @dblclick="traceWidth = 290" />
        <div :style="{ width: traceWidth + 'px' }" class="shrink-0 bg-[var(--sbx-header)] flex flex-col justify-between overflow-y-auto overflow-x-hidden">
          <div>
            <div class="flex items-center border-b border-slate-800 text-[11px] overflow-x-auto shrink-0">
              <button v-for="tb in traceTabs" :key="tb.key" @click="traceTab = tb.key"
                class="px-2.5 py-1.5 font-medium border-b-2 transition whitespace-nowrap"
                :class="traceTab === tb.key ? 'border-blue-500 text-cyan-300 bg-[var(--sbx-inset)]' : 'border-transparent text-slate-400 hover:text-slate-200'">
                {{ tb.label }}
              </button>
            </div>

            <!-- 传播过程 -->
            <template v-if="traceTab === 'trace'">
              <div class="p-2.5 border-b border-slate-800/80 flex items-center justify-between">
                <div>
                  <span class="font-semibold text-slate-200 text-xs">传播过程 (Propagation Trace)</span>
                  <span class="text-[10px] text-slate-500 block">当前 Tick {{ tick }} · 阶段 {{ curStage }}/{{ propStages.length }}</span>
                </div>
                <button class="px-2 py-0.5 rounded bg-slate-800 hover:bg-slate-700 text-slate-200 flex items-center gap-1 text-[10px]" @click="refreshAll">
                  <RefreshCw class="w-2.5 h-2.5" /><span>刷新</span>
                </button>
              </div>
              <div class="p-2.5 flex items-center gap-2 border-b border-slate-800/60 font-mono text-[10px] text-slate-400">
                <span class="bg-slate-900 px-1.5 py-0.5 rounded border border-slate-800">本 Tick 传导</span>
                <span>实体 <b class="text-cyan-300">{{ tickStats.entities }}</b></span>
                <span>边 <b class="text-purple-300">{{ tickStats.edges }}</b></span>
                <span>规则 <b class="text-amber-300">{{ tickStats.rules }}</b></span>
              </div>
              <div class="p-2.5 space-y-2.5">
                <div class="p-2.5 bg-slate-900/80 border rounded-lg space-y-1"
                  :class="deadlineEvent ? 'border-amber-500/30' : 'border-slate-800'">
                  <div class="flex items-center justify-between">
                    <span class="font-semibold text-xs flex items-center gap-1" :class="deadlineEvent ? 'text-amber-400' : 'text-slate-400'">
                      <Clock class="w-3 h-3" /> 时机感知 Tick #{{ tick }}
                    </span>
                    <span class="px-1.5 py-0.2 rounded text-[10px]"
                      :class="deadlineEvent ? 'bg-amber-950 text-amber-400 border border-amber-500/50' : 'bg-slate-800 text-slate-500'">
                      {{ deadlineEvent ? '窗口开启' : '空闲' }}
                    </span>
                  </div>
                  <p class="text-slate-300 text-[11px] leading-relaxed">
                    {{ deadlineEvent ? `${evtLabel(deadlineEvent)} 排期于 Tick #${deadlineEvent.tickDue},应在此之前完成干预。` : '暂无截止窗口 —— 可在排期行动时标记为截止窗口。' }}
                  </p>
                </div>

                <div v-for="ef in currentTickEffects" :key="ef.id"
                  class="p-2.5 rounded-lg space-y-1 border"
                  :class="ef.level === 'L1' ? 'bg-blue-950/20 border-blue-500/30' : 'bg-purple-950/20 border-purple-500/40'">
                  <div class="flex items-center justify-between">
                    <span class="px-1.5 py-0.2 rounded text-[10px] font-bold"
                      :class="ef.level === 'L1' ? 'bg-blue-900/60 text-blue-300' : 'bg-purple-900/60 text-purple-300'">
                      {{ ef.level === 'L1' ? '行动效果' : '规则传播' }}
                    </span>
                    <span class="text-cyan-400 font-mono text-[10px]">{{ ef.level === 'L1' ? 'MODIFIES' : 'CAUSES' }}</span>
                  </div>
                  <p class="text-slate-200 text-[11px] leading-snug">{{ ef.detail?.desc || ef.detail?.summary || '-' }}</p>
                  <p class="text-slate-500 text-[10px] font-mono">{{ ef.entityRefs?.object }} · {{ ef.entityRefs?.entityKey || '-' }}
                    <template v-if="ef.entityRefs?.delta"> ({{ ef.entityRefs.delta }})</template>
                  </p>
                </div>
                <div v-if="!currentTickEffects.length" class="text-[11px] text-slate-500 p-2 border border-dashed border-slate-800 rounded-lg">
                  本 Tick 无新增传播 —— 推进世界或施加行动后刷新。
                </div>

                <div v-for="(ob, i) in observations" :key="'ob' + i" class="p-2 rounded-lg bg-[var(--sbx-inset)] border border-slate-800 text-[10px] text-amber-300/90 flex items-start gap-1.5">
                  <AlertTriangle class="w-3 h-3 mt-0.5 shrink-0" /><span>{{ ob }}</span>
                </div>

                <!-- 推演结论:AI 对话跑完推演后,结论按世界挂到这里,看传播链时直接对照 -->
                <div v-if="simConclusion && simConclusion.worldId === worldId"
                  class="p-2.5 rounded-lg bg-cyan-950/30 border border-cyan-500/30 space-y-1">
                  <div class="flex items-center justify-between">
                    <span class="font-semibold text-xs text-cyan-300 flex items-center gap-1">
                      <Sparkles class="w-3 h-3" /> 推演结论
                    </span>
                    <span class="text-[10px] text-slate-500 font-mono">{{ simConclusion.at }}</span>
                  </div>
                  <p class="text-slate-200 text-[11px] leading-relaxed whitespace-pre-wrap max-h-64 overflow-y-auto">{{ simConclusion.text }}</p>
                  <p class="text-[10px] text-slate-500">来自右侧 AI 推演对话 · 沙盘模拟结果,业务库零写入</p>
                </div>
              </div>
            </template>

            <!-- 未来事件 -->
            <template v-else-if="traceTab === 'future'">
              <div class="p-2.5 border-b border-slate-800/80">
                <span class="font-semibold text-slate-200 text-xs">未来事件队列</span>
                <span class="text-[10px] text-slate-500 block">待执行 {{ pendingEvents.length }} 条 · 到期自动执行</span>
              </div>
              <div class="p-2.5 space-y-2">
                <div v-for="ev in pendingEvents" :key="ev.id" class="p-2.5 bg-slate-900/80 border border-slate-800 rounded-lg space-y-1">
                  <div class="flex items-center justify-between">
                    <span class="text-cyan-300 font-mono text-[11px] font-bold">T{{ ev.tickDue }}</span>
                    <div class="flex items-center gap-1">
                      <span v-if="ev.deadline" class="px-1.5 py-0.2 rounded bg-amber-950 text-amber-400 border border-amber-500/50 text-[9px]">截止窗口</span>
                      <button class="text-slate-500 hover:text-rose-400 text-[10px] px-1" @click="doCancelEvent(ev.id)">取消</button>
                    </div>
                  </div>
                  <p class="text-slate-200 text-[11px] leading-snug">{{ evtLabel(ev) }}</p>
                  <span class="text-[9px] text-slate-500 font-mono">{{ ev.kind === 'rule' ? '规则后果' : '排期行动' }}</span>
                </div>
                <div v-if="!pendingEvents.length" class="text-[11px] text-slate-500 p-2 border border-dashed border-slate-800 rounded-lg">
                  暂无待排事件 —— 在施加行动时选择「排期到未来 Tick」。
                </div>
              </div>
            </template>

            <!-- 规则系统 -->
            <template v-else-if="traceTab === 'rules'">
              <div class="p-2.5 border-b border-slate-800/80 flex items-center justify-between">
                <div>
                  <span class="font-semibold text-slate-200 text-xs">仿真规则 (L2)</span>
                  <span class="text-[10px] text-slate-500 block">{{ rules.filter((r) => r.enabled).length }}/{{ rules.length }} 启用 · 前件命中后沿关系传播</span>
                </div>
                <div class="flex items-center gap-1">
                  <button class="px-1.5 py-0.5 rounded bg-slate-800 hover:bg-slate-700 text-slate-300 text-[10px]" @click="openSuggest">建议</button>
                  <button class="px-1.5 py-0.5 rounded bg-blue-600 hover:bg-blue-500 text-white text-[10px]" @click="openRule()">+ 规则</button>
                </div>
              </div>
              <div class="p-2.5 space-y-2">
                <div v-for="r in rules" :key="r.id" class="p-2.5 bg-slate-900/80 border border-slate-800 rounded-lg space-y-1.5">
                  <div class="flex items-center justify-between gap-2">
                    <span class="text-slate-100 font-semibold text-[11px] truncate">{{ r.name }}</span>
                    <t-switch size="small" :value="r.enabled" @change="(v: any) => toggleRule(r, !!v)" />
                  </div>
                  <div class="text-[10px] text-slate-400 font-mono leading-relaxed">
                    <div><span class="text-cyan-400/80">WHEN</span> {{ r.whenObject }}.{{ r.whenAttr }} {{ opLabel(r.whenOp) }} {{ r.whenValue }}</div>
                    <div>
                      <span class="text-purple-400/80">THEN</span> {{ r.thenObject }}.{{ r.thenAttr }} {{ effectLabel(r.thenEffect, r.thenValue) }}
                      <span v-if="r.viaRelation" class="text-slate-500"> via {{ r.viaRelation }}</span>
                      <span class="text-slate-500"> · delay {{ r.delayTicks }}T</span>
                    </div>
                  </div>
                  <div class="flex items-center justify-between text-[9px] text-slate-600">
                    <span>优先级 {{ r.priority }} · 冷却 {{ r.cooldownTicks }}T</span>
                    <div class="flex items-center gap-2">
                      <button class="hover:text-cyan-300" @click="openRule(r)">编辑</button>
                      <t-popconfirm :content="`删除规则「${r.name}」?`" @confirm="removeRule(r)">
                        <button class="hover:text-rose-400">删除</button>
                      </t-popconfirm>
                    </div>
                  </div>
                </div>
                <div v-if="!rules.length" class="text-[11px] text-slate-500 p-2 border border-dashed border-slate-800 rounded-lg">
                  还没有 L2 传播规则 —— 从行动条件生成建议,或手工新建。
                </div>
              </div>
            </template>

            <!-- 目标体系 -->
            <template v-else>
              <div class="p-2.5 border-b border-slate-800/80 flex items-center justify-between">
                <div>
                  <span class="font-semibold text-slate-200 text-xs">目标体系</span>
                  <span class="text-[10px] text-slate-500 block">KPI 当前值 vs 目标值 · {{ goalOkCount }}/{{ goalRows.length }} 达标</span>
                </div>
                <button class="px-1.5 py-0.5 rounded bg-slate-800 hover:bg-slate-700 text-slate-300 text-[10px]" @click="kpiDlg = true">编辑 KPI</button>
              </div>
              <div class="p-2.5 space-y-2.5">
                <div v-for="g in goalRows" :key="g.name" class="p-2.5 bg-slate-900/80 border rounded-lg space-y-1.5"
                  :class="g.pass ? 'border-emerald-500/30' : 'border-rose-500/30'">
                  <div class="flex items-center justify-between">
                    <span class="text-slate-100 font-semibold text-[11px]">{{ g.name }}</span>
                    <span class="text-[10px] px-1.5 py-0.2 rounded"
                      :class="g.pass ? 'bg-emerald-950 text-emerald-400 border border-emerald-500/40' : 'bg-rose-950 text-rose-400 border border-rose-500/40'">
                      {{ g.pass ? '✓ 达标' : '✗ 未达标' }}
                    </span>
                  </div>
                  <div class="flex items-baseline justify-between text-[10px] text-slate-400">
                    <span>当前 <b class="font-mono text-slate-100">{{ g.cur }}{{ g.unit }}</b></span>
                    <span>目标 <b class="font-mono">{{ g.op === 'lte' ? '≤' : '≥' }} {{ g.target }}{{ g.unit }}</b></span>
                  </div>
                  <div class="h-1.5 rounded-full bg-slate-800 overflow-hidden">
                    <div class="h-full rounded-full transition-all"
                      :class="g.pass ? 'bg-emerald-500' : 'bg-rose-500'" :style="{ width: g.pct + '%' }" />
                  </div>
                  <span class="text-[9px] text-slate-500">完成度 {{ g.pctRaw }}%</span>
                </div>
                <div v-if="!goalRows.length" class="text-[11px] text-slate-500 p-2 border border-dashed border-slate-800 rounded-lg">
                  在「编辑 KPI」中定义目标值后,这里跟踪达标进度。
                </div>
                <!-- KPI 趋势(按 Tick 折线,数据来自 kpiHist) -->
                <div v-if="kpiSeries.hist.length > 1" class="p-2.5 bg-slate-900/80 border border-slate-800 rounded-lg space-y-1.5">
                  <div class="flex items-center justify-between">
                    <span class="text-[10px] text-slate-400 font-semibold">KPI 趋势</span>
                    <span class="text-[9px] text-slate-500 font-mono">T{{ kpiSeries.ticks[0] }} → T{{ kpiSeries.ticks[kpiSeries.ticks.length - 1] }}</span>
                  </div>
                  <div v-for="n in kpiSeries.names" :key="n" class="space-y-0.5">
                    <div class="flex items-center justify-between text-[10px]">
                      <span class="text-slate-300 truncate">{{ n }}</span>
                      <span class="font-mono text-slate-400">{{ kpiSeries.hist[kpiSeries.hist.length - 1]?.values?.[n] ?? '—' }}</span>
                    </div>
                    <svg viewBox="0 0 100 24" preserveAspectRatio="none" class="w-full h-6">
                      <polyline :points="kpiLine(n)" fill="none" stroke="var(--td-brand-color)" stroke-width="1.5" />
                    </svg>
                  </div>
                </div>
              </div>
            </template>
          </div>

          <div class="p-3 border-t border-slate-800 bg-slate-950/60 text-center space-y-2 shrink-0">
            <div class="w-8 h-8 rounded-lg bg-slate-900 border border-slate-800 flex items-center justify-center mx-auto text-slate-400">
              <Bookmark class="w-4 h-4" />
            </div>
            <p class="text-[11px] text-slate-400">推进世界并刷新传播链(只读世界不可推进)</p>
            <button class="w-full py-1.5 rounded bg-slate-800 hover:bg-slate-700 text-slate-200 border border-slate-700 text-xs transition disabled:opacity-40"
              :disabled="archived || stepping" @click="doStep(1)">
              推进并刷新传播链
            </button>
          </div>
        </div>

        <div class="w-1.5 shrink-0 cursor-col-resize bg-slate-900/80 hover:bg-cyan-500/70 border-l border-slate-800/80 transition-colors"
          title="拖拽调整宽度" @mousedown="startDrag('ai', $event)" @dblclick="aiWidth = 340" />
        <div :style="{ width: aiWidth + 'px' }" class="shrink-0 select-none overflow-hidden">
          <AiCockpit ref="aiRef" :domain-id="curWorld?.domainId || ''" @collapse="rightOpen = false" />
        </div>
      </template>
      <div v-else class="w-8 shrink-0 bg-[var(--sbx-aside)] border-l border-slate-800 flex flex-col items-center py-3 cursor-pointer hover:bg-slate-800/50 transition group"
        title="展开传播与 AI 控制台" @click="rightOpen = true">
        <ChevronLeft class="w-3.5 h-3.5 text-slate-400 group-hover:text-cyan-400 mb-2" />
        <span class="text-[11px] text-slate-400 group-hover:text-cyan-300 tracking-widest font-medium" style="writing-mode: vertical-lr">传播与 AI 控制台</span>
      </div>
    </div>

    <!-- 弹窗:新建世界 -->
    <t-dialog v-model:visible="newDlg" header="新建推演世界" width="560px" :confirm-btn="{ content: '构建世界', loading: creating }" cancel-btn="取消" @confirm="doCreateWorld">
      <div class="space-y-3">
        <div class="text-[11px] text-slate-500 leading-relaxed">
          沙盘样本世界:每对象抽样 ≤{{ newForm.samplePerObject }} 实体,全部变更留在隔离世界,源库零写入。
        </div>
        <!-- 场景预设:一键把真实业务场景落到克隆世界(行动自动排期,解析不到目标时如实未就绪) -->
        <div v-if="scenarios.length" class="rounded border border-slate-800 bg-slate-900/40 p-2 space-y-1.5">
          <div class="text-[10px] text-slate-500 tracking-widest">场景预设 · 点击直接建世界并排期步骤</div>
          <div v-for="sc in scenarios" :key="sc.key"
            class="p-2 rounded border text-[11px] transition"
            :class="sc.ready
              ? 'border-[var(--td-brand-color)]/50 bg-[var(--td-brand-color-light)]/20 cursor-pointer hover:bg-[var(--td-brand-color-light)]/40'
              : 'border-slate-800 bg-slate-900/60 opacity-60'">
            <div class="flex items-center justify-between gap-2">
              <span class="font-medium" :class="sc.ready ? 'text-[var(--td-brand-color)]' : 'text-slate-400'">{{ sc.title }}</span>
              <t-button v-if="sc.ready" size="small" theme="primary" variant="outline"
                :loading="scenarioApplying === sc.key" @click="doApplyScenario(sc)">应用场景</t-button>
              <span v-else class="text-[10px] text-slate-500 shrink-0">未就绪</span>
            </div>
            <div class="text-[10px] text-slate-500 mt-0.5 leading-snug">{{ sc.description }}</div>
            <div v-for="(p, i) in sc.plan || []" :key="i" class="text-[10px] text-slate-400 mt-0.5">· {{ p.summary }}</div>
            <div v-for="(m, i) in sc.missing || []" :key="'m' + i" class="text-[10px] text-amber-400/80 mt-0.5">✗ {{ m }}</div>
            <div v-if="sc.suggestedRule" class="text-[10px] text-cyan-300/80 mt-0.5">⚖ {{ sc.suggestedRule }}</div>
          </div>
        </div>
        <div class="grid grid-cols-2 gap-3">
          <label class="space-y-1 col-span-2">
            <span class="text-xs">业务域(需已发布版本)</span>
            <t-select v-model="newForm.domainId" placeholder="请选择业务域">
              <t-option v-for="d in domains" :key="d.id" :value="d.id" :label="d.name" />
            </t-select>
          </label>
          <label class="space-y-1 col-span-2">
            <span class="text-xs">世界名称</span>
            <t-input v-model="newForm.name" placeholder="留空自动生成:沙盘-域名-时间" />
          </label>
          <label class="space-y-1">
            <span class="text-xs">每对象抽样上限</span>
            <t-input-number v-model="newForm.samplePerObject" :min="1" :max="200" theme="normal" />
          </label>
          <label class="space-y-1">
            <span class="text-xs">Tick 粒度(分钟)</span>
            <t-input-number v-model="newForm.tickMinutes" :min="1" :max="1440" theme="normal" />
          </label>
        </div>
      </div>
    </t-dialog>

    <!-- 弹窗:检查点 -->
    <t-dialog v-model:visible="cpDlg" header="检查点 / 分支对比" width="560px" :footer="false">
      <div class="space-y-3">
        <div class="flex items-center gap-2">
          <t-input v-model="cpName" placeholder="检查点名称(默认 T{tick})" class="flex-1" />
          <t-button theme="primary" :disabled="!worldId || archived" @click="doSaveCp">保存当前</t-button>
        </div>
        <div class="space-y-1.5 max-h-64 overflow-y-auto">
          <div v-for="c in checkpoints" :key="c.id" class="flex items-center justify-between p-2 rounded border border-slate-800 bg-slate-900/50 text-xs">
            <div>
              <span class="font-medium">{{ c.name }}</span>
              <span class="ml-2 text-[10px] text-slate-500 font-mono">T{{ c.tick }}</span>
            </div>
            <t-popconfirm content="恢复到该检查点?当前 tick 之后的变更将回滚" @confirm="doRestore(c)">
              <t-button size="small" variant="outline">恢复</t-button>
            </t-popconfirm>
          </div>
          <div v-if="!checkpoints.length" class="text-[11px] text-slate-500 p-2">暂无检查点</div>
        </div>
        <div class="pt-2 border-t border-slate-800 flex items-center gap-2">
          <t-select v-model="cmpA" placeholder="基线检查点" class="flex-1" size="small">
            <t-option v-for="c in checkpoints" :key="c.id" :value="c.id" :label="`${c.name} (T${c.tick})`" />
          </t-select>
          <t-select v-model="cmpB" class="flex-1" size="small">
            <t-option value="current" label="当前状态" />
            <t-option v-for="c in checkpoints" :key="c.id" :value="c.id" :label="`${c.name} (T${c.tick})`" />
          </t-select>
          <t-button size="small" variant="outline" :disabled="!cmpA" @click="doCompare">对比</t-button>
        </div>
      </div>
    </t-dialog>

    <!-- 弹窗:检查点对比结果 -->
    <t-dialog v-model:visible="cmpDlg" header="检查点对比" width="620px" :footer="false">
      <div v-if="cmpResult" class="space-y-2 text-xs">
        <div class="flex items-center gap-6 text-[11px] text-slate-500">
          <span>基线: {{ cmpResult.a?.name }} (T{{ cmpResult.a?.tick }})</span>
          <span>对比: {{ cmpResult.b?.name }} (T{{ cmpResult.b?.tick }})</span>
        </div>
        <!-- KPI 对比:基线快照值 vs 当前值,含目标线 -->
        <div v-if="(cmpResult.kpi || []).length" class="rounded border border-slate-800 bg-slate-900/50 p-2">
          <div class="text-[10px] text-slate-500 mb-1 tracking-widest">KPI 变化</div>
          <div v-for="k in cmpResult.kpi" :key="k.name" class="flex items-center gap-2 text-[11px] py-0.5">
            <span class="w-28 truncate">{{ k.name }}</span>
            <span class="font-mono text-slate-400">{{ k.from ?? '—' }}</span>
            <span class="text-slate-600">→</span>
            <span class="font-mono" :class="(k.delta ?? 0) > 0 ? 'text-emerald-300' : (k.delta ?? 0) < 0 ? 'text-rose-300' : 'text-slate-300'">{{ k.to ?? '—' }}</span>
            <span class="font-mono" :class="(k.delta ?? 0) > 0 ? 'text-emerald-400' : (k.delta ?? 0) < 0 ? 'text-rose-400' : 'text-slate-500'">
              {{ k.delta === undefined || k.delta === null ? '' : (k.delta > 0 ? '+' : '') + k.delta }}
            </span>
            <span v-if="(k.target ?? 0) > 0" class="text-[10px] text-slate-500 ml-auto">目标 {{ k.target }}</span>
          </div>
        </div>
        <table class="w-full text-left text-[11px]">
          <thead class="text-slate-500 border-b border-slate-800">
            <tr><th class="p-1.5">实体</th><th class="p-1.5">属性</th><th class="p-1.5">前</th><th class="p-1.5">后</th><th class="p-1.5">类型</th></tr>
          </thead>
          <tbody>
            <tr v-for="(d, i) in cmpResult.diffs || []" :key="i" class="border-b border-slate-800/60">
              <td class="p-1.5 font-mono">{{ d.entity }}</td>
              <td class="p-1.5 font-mono">{{ d.attr }}</td>
              <td class="p-1.5 text-rose-300">{{ d.from }}</td>
              <td class="p-1.5 text-emerald-300">{{ d.to }}</td>
              <td class="p-1.5 text-slate-500">{{ d.kind }}</td>
            </tr>
            <tr v-if="!(cmpResult.diffs || []).length"><td colspan="5" class="p-3 text-center text-slate-500">无差异</td></tr>
          </tbody>
        </table>
      </div>
    </t-dialog>

    <!-- 弹窗:KPI -->
    <t-dialog v-model:visible="kpiDlg" header="场景 KPI / 目标体系" width="720px" :confirm-btn="{ content: '保存 KPI' }" cancel-btn="取消" @confirm="doSaveKpis">
      <div class="space-y-2">
        <div v-for="(k, i) in kpiDraft" :key="i" class="grid grid-cols-12 gap-1.5 items-center">
          <t-input v-model="k.name" size="small" placeholder="指标名" class="col-span-3" />
          <t-input v-model="k.object" size="small" placeholder="对象" class="col-span-2" />
          <t-input v-model="k.attr" size="small" placeholder="属性(物理列)" class="col-span-2" />
          <t-select v-model="k.agg" size="small" class="col-span-1">
            <t-option value="avg" label="avg" /><t-option value="sum" label="sum" /><t-option value="max" label="max" /><t-option value="min" label="min" />
          </t-select>
          <t-input v-model="k.unit" size="small" placeholder="单位" class="col-span-1" />
          <t-input-number v-model="k.target" size="small" placeholder="目标" class="col-span-1" :min="0" />
          <t-select v-model="k.op" size="small" class="col-span-1">
            <t-option value="lte" label="≤" /><t-option value="gte" label="≥" />
          </t-select>
          <button class="col-span-1 text-rose-400 text-[11px] hover:underline" @click="removeKpiRow(i)">移除</button>
        </div>
        <t-button size="small" variant="dashed" block @click="addKpiRow">+ 添加 KPI</t-button>
        <p class="text-[10px] text-slate-500">目标值 &gt; 0 的 KPI 会进入「目标体系」跟踪;≤ 越低越好,≥ 越高越好。</p>
      </div>
    </t-dialog>

    <!-- 弹窗:施加行动 -->
    <t-dialog v-model:visible="actDlg" :header="`施加行动 · ${actForm.actionName}`" width="520px" :footer="false">
      <div class="space-y-3">
        <div class="space-y-2">
          <label v-for="m in actForm.paramsMeta" :key="m.name" class="flex items-center gap-2">
            <span class="text-xs text-slate-400 w-24 shrink-0">{{ m.name }}</span>
            <t-input-number v-if="m.type === 'number'" v-model="actForm.params[m.name]" size="small" class="flex-1" />
            <t-input v-else v-model="actForm.params[m.name]" size="small" placeholder="(留空自动匹配)" class="flex-1" />
          </label>
          <div v-if="!actForm.paramsMeta.length" class="text-[11px] text-slate-500">该行动无参数 —— 按 WHERE 自动匹配目标。</div>
          <label class="flex items-center gap-2">
            <span class="text-xs text-slate-400 w-24 shrink-0">目标实体</span>
            <t-input v-model="actForm.entityKey" size="small" placeholder="留空 = 自动(WHERE 匹配)" class="flex-1" />
          </label>
        </div>
        <div class="flex items-center gap-2">
          <t-button size="small" variant="outline" :loading="actPreviewing" @click="doPreview">模拟预览</t-button>
          <t-button size="small" theme="primary" :loading="actApplying" :disabled="archived" @click="doApply">立即执行</t-button>
          <div class="flex items-center gap-1 text-[11px] text-slate-400 ml-auto">
            <span>排期到 Tick</span>
            <t-input-number v-model="actForm.tickDue" size="small" :min="tick + 1" style="width: 90px" />
            <t-button size="small" variant="outline" @click="doSchedule">排期</t-button>
          </div>
        </div>
        <div v-if="actForm.preview" class="rounded border border-slate-800 bg-[var(--sbx-inset)] p-2.5 space-y-1 text-[11px] max-h-56 overflow-y-auto">
          <div class="text-slate-400">预估效果 {{ actForm.preview.effects?.length || 0 }} 条 · 下游传播 {{ actForm.preview.propagated || 0 }} 条</div>
          <div v-for="(e, i) in actForm.preview.effects || []" :key="i" class="text-slate-300 font-mono">
            {{ e.refs?.entityKey || e.refs?.object }}: {{ JSON.stringify(e.before) }} ➔ {{ JSON.stringify(e.after) }}
          </div>
          <div v-for="(o, i) in actForm.preview.observation || []" :key="'o' + i" class="text-amber-300/90">⚠ {{ o }}</div>
        </div>
      </div>
    </t-dialog>

    <!-- 弹窗:规则编辑 -->
    <t-dialog v-model:visible="ruleDlg" :header="ruleForm.id ? '编辑规则' : '新建仿真规则'" width="640px" :confirm-btn="{ content: '保存规则', loading: ruleSaving }" cancel-btn="取消" @confirm="doSaveRule">
      <div class="grid grid-cols-2 gap-3">
        <label class="col-span-2 space-y-1">
          <span class="text-xs">规则名称</span>
          <t-input v-model="ruleForm.name" placeholder="如:高温触发维保工单" />
        </label>
        <label class="space-y-1">
          <span class="text-xs">前件对象</span>
          <t-input v-model="ruleForm.whenObject" placeholder="设备" />
        </label>
        <label class="space-y-1">
          <span class="text-xs">前件属性</span>
          <t-input v-model="ruleForm.whenAttr" placeholder="温度" />
        </label>
        <label class="space-y-1">
          <span class="text-xs">算子</span>
          <t-select v-model="ruleForm.whenOp">
            <t-option value="lt" label="<" /><t-option value="lte" label="≤" /><t-option value="gt" label=">" />
            <t-option value="gte" label="≥" /><t-option value="eq" label="=" /><t-option value="notEmpty" label="非空" />
          </t-select>
        </label>
        <label class="space-y-1">
          <span class="text-xs">阈值</span>
          <t-input v-model="ruleForm.whenValue" placeholder="70" />
        </label>
        <label class="space-y-1">
          <span class="text-xs">后件对象</span>
          <t-input v-model="ruleForm.thenObject" placeholder="工单" />
        </label>
        <label class="space-y-1">
          <span class="text-xs">后件属性</span>
          <t-input v-model="ruleForm.thenAttr" placeholder="预估费用" />
        </label>
        <label class="space-y-1">
          <span class="text-xs">效果算子</span>
          <t-select v-model="ruleForm.thenEffect">
            <t-option value="delta" label="增量 ±" /><t-option value="set" label="置为" /><t-option value="pct" label="百分比 ±" />
          </t-select>
        </label>
        <label class="space-y-1">
          <span class="text-xs">值</span>
          <t-input v-model="ruleForm.thenValue" placeholder="500" />
        </label>
        <label class="space-y-1">
          <span class="text-xs">经关系(可选)</span>
          <t-input v-model="ruleForm.viaRelation" placeholder="设备工单" />
        </label>
        <label class="space-y-1">
          <span class="text-xs">延迟 Tick</span>
          <t-input-number v-model="ruleForm.delayTicks" :min="0" theme="normal" />
        </label>
        <label class="space-y-1">
          <span class="text-xs">优先级</span>
          <t-input-number v-model="ruleForm.priority" :min="1" theme="normal" />
        </label>
        <label class="space-y-1">
          <span class="text-xs">冷却 Tick</span>
          <t-input-number v-model="ruleForm.cooldownTicks" :min="0" theme="normal" />
        </label>
        <label class="col-span-2 space-y-1">
          <span class="text-xs">备注</span>
          <t-input v-model="ruleForm.note" />
        </label>
        <label class="col-span-2 flex items-center gap-2">
          <t-switch v-model="ruleForm.enabled" size="small" />
          <span class="text-xs">启用</span>
        </label>
      </div>
    </t-dialog>

    <!-- 弹窗:规则建议 -->
    <t-dialog v-model:visible="sugDlg" header="从行动条件建议规则" width="560px" :footer="false">
      <div class="space-y-2 max-h-96 overflow-y-auto">
        <div v-for="(s, i) in suggestions" :key="i" class="p-2.5 rounded border border-slate-800 bg-slate-900/50 space-y-1">
          <div class="flex items-center justify-between">
            <span class="text-xs font-medium">{{ s.name }}</span>
            <t-button size="small" variant="outline" @click="adoptRule(s)">采纳</t-button>
          </div>
          <div class="text-[10px] text-slate-500 font-mono">
            WHEN {{ s.whenObject }}.{{ s.whenAttr }} {{ opLabel(s.whenOp) }} {{ s.whenValue }} → THEN {{ s.thenObject }}.{{ s.thenAttr }} {{ effectLabel(s.thenEffect, s.thenValue) }}
          </div>
        </div>
        <div v-if="!suggestions.length" class="text-[11px] text-slate-500 p-2">暂无可用建议</div>
      </div>
    </t-dialog>

    <!-- 弹窗:假设注入(仅克隆态;掩码列由后端拒绝) -->
    <t-dialog v-model:visible="hypDlg" :header="`假设注入 · ${hypEntity?.label || ''}`" width="520px"
      :confirm-btn="{ content: '注入假设', loading: hypSaving }" cancel-btn="取消" @confirm="doHypothesis">
      <div class="space-y-3">
        <div class="text-[11px] text-slate-500 leading-relaxed">
          直接修改克隆实体的属性值,模拟"如果这个值变了会怎样"。变更只发生在沙盘克隆态,源库零写入;
          修改会立即写进传播因果链,并触发规则/态势重算。掩码列(如打码后的编码)由服务端拒绝修改。
        </div>
        <div class="space-y-1.5 max-h-72 overflow-y-auto">
          <label v-for="(v, k) in hypForm" :key="k" class="flex items-center gap-2">
            <span class="text-xs text-slate-400 w-28 shrink-0 truncate" :title="String(k)">{{ k }}</span>
            <t-input-number v-if="typeof v === 'number'" v-model="hypForm[k]" size="small" theme="normal" class="flex-1" />
            <t-input v-else v-model="hypForm[k]" size="small" class="flex-1" />
          </label>
          <div v-if="!Object.keys(hypForm).length" class="text-[11px] text-slate-500 p-2">该实体没有可见属性</div>
        </div>
      </div>
    </t-dialog>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useTheme } from '@/composables/useTheme'
import {
  AlertTriangle, Bookmark, ChevronDown, ChevronLeft, ChevronRight, Clock, Columns, Maximize2, Minimize2,
  Plus, RefreshCw, Sparkles,
} from 'lucide-vue-next'
import AiCockpit from './AiCockpit.vue'
import OverviewTab from './tabs/OverviewTab.vue'
import OntologyTab from './tabs/OntologyTab.vue'
import PropagationTab from './tabs/PropagationTab.vue'
import InstancesTab from './tabs/InstancesTab.vue'
import {
  actApplying, actDlg, actForm, actPreviewing, actions, activeWorlds, addKpiRow, adoptForkWorld, adoptRule,
  archived, archivedWorlds, archOpen, checkpoints, cmpA, cmpB, cmpDlg, cmpResult, cpDlg, cpName,
  creating, curStage, curWorld, currentTickEffects, deadlineEvent, doApply, doArchive, doCancelEvent,
  doCompare, doCreateWorld, doExportReport, doHypothesis, doPreview, doRestore, doSaveCp, doSaveKpis,
  doSaveRule, doSchedule, doStep, doApplyScenario,
  autoBuildError, autoBuilding, domainFilter, domainName, domainNameOf, domains, effectLabel,
  ensureWorldForDomain, evtLabel, filterDomainName, fmtTime, goalOkCount, goalRows, hypDlg, hypEntity,
  hypForm, hypSaving, kpiDlg, kpiDraft, kpiSeries, latestRule, listenForkOpen,
  loadWorlds, newDlg, newForm, observations, openCps, openNewWorld, openRule, openSuggest, opLabel,
  pendingEvents, pickAction, posture, postureLabel, propStages, refreshAll, removeKpiRow, removeRule,
  reportExporting, ruleDlg, ruleForm,
  ruleSaving, rules, scenarioApplying, scenarios, selectedSubTab, simConclusion, st, stepping, sugDlg,
  suggestions, switchWorld, tick,
  tickStats, toggleRule, topRisks, violatedCount, worldId, worlds,
} from './useSandbox'
import { listDomains } from '../api'
import './sandbox.css'

// ---- 子页签 ----
const subTabs = [
  { key: 'overview' as const, icon: '🗺', iconClass: '', label: '世界概览' },
  { key: 'ontology' as const, icon: '🔷', iconClass: 'text-cyan-400', label: '本体结构' },
  { key: 'propagation' as const, icon: '♟', iconClass: 'text-purple-300', label: '推演传播' },
  { key: 'instances' as const, icon: '🔍', iconClass: '', label: '实例探索' },
]
const traceTabs = [
  { key: 'trace' as const, label: '传播过程' },
  { key: 'future' as const, label: '未来事件' },
  { key: 'rules' as const, label: '规则系统' },
  { key: 'goals' as const, label: '目标体系' },
]
const traceTab = ref<'trace' | 'future' | 'rules' | 'goals'>('trace')
const rootEl = ref<HTMLElement | null>(null)

// 推演沙盘跟随 WeKnora 当前主题；不再强制 documentElement 的 theme-mode。
const { effectiveTheme } = useTheme()

// ---- 世界切换弹层 ----
const wpop = ref(false)
function pickWorld(id: string) {
  wpop.value = false
  void switchWorld(id)
}

// ---- 布局:可拖拽分栏(宽度持久化) ----
const LK = 'weknora.sbx.layout.v2'
const saved = (() => { try { return JSON.parse(localStorage.getItem(LK) || '{}') } catch { return {} } })()
const leftOpen = ref(saved.leftOff !== true)
const rightOpen = ref(saved.rightOff !== true)
const leftWidth = ref(Math.max(150, Math.min(340, Number(saved.left) || 168)))
const traceWidth = ref(Math.max(240, Math.min(460, Number(saved.trace) || 272)))
const aiWidth = ref(Math.max(260, Math.min(520, Number(saved.ai) || 320)))
function persistLayout() {
  localStorage.setItem(LK, JSON.stringify({
    left: leftWidth.value, trace: traceWidth.value, ai: aiWidth.value,
    leftOff: !leftOpen.value, rightOff: !rightOpen.value,
  }))
}
function startDrag(kind: 'left' | 'trace' | 'ai', e: MouseEvent) {
  e.preventDefault()
  const startX = e.clientX
  const startW = kind === 'left' ? leftWidth.value : kind === 'trace' ? traceWidth.value : aiWidth.value
  const min = kind === 'left' ? 150 : kind === 'trace' ? 240 : 260
  const max = kind === 'left' ? 340 : kind === 'trace' ? 460 : 520
  const sign = kind === 'ai' ? -1 : 1
  function onMove(ev: MouseEvent) {
    const w = Math.max(min, Math.min(max, startW + sign * (ev.clientX - startX)))
    if (kind === 'left') leftWidth.value = w
    else if (kind === 'trace') traceWidth.value = w
    else aiWidth.value = w
  }
  function onUp() {
    window.removeEventListener('mousemove', onMove)
    window.removeEventListener('mouseup', onUp)
    persistLayout()
  }
  window.addEventListener('mousemove', onMove)
  window.addEventListener('mouseup', onUp)
}

// ---- 头部/状态条交互 ----
function toggleRight() { rightOpen.value = !rightOpen.value; persistLayout() }
// 待执行事件数:0 条时手动步进只会推进时间,不会产生任何业务变化——
// 必须让用户在推进前就知道,否则"Step"看起来就是"点了没效果"。
const pendingEventCount = computed(() => (st.value?.pendingEvents || []).length)
function saveCpQuick() { void doSaveCp() }
function onActionsMenu(v: string | number) {
  const a = actions.value.find((x) => x.id === String(v))
  if (a) pickAction(a)
}
const aiRef = ref<InstanceType<typeof AiCockpit>>()
function askAi(text: string) {
  rightOpen.value = true
  aiRef.value?.ask(text)
}

// KPI 折线坐标(0-100 × 0-24 视口;空数据退化为底线)
function kpiLine(name: string): string {
  const vals = kpiSeries.value.hist.map((r) => Number(r.values?.[name] ?? 0))
  if (!vals.length) return '0,24 100,24'
  const min = Math.min(...vals)
  const max = Math.max(...vals)
  const span = max - min || 1
  return kpiSeries.value.hist
    .map((r, i) => `${(i / Math.max(1, kpiSeries.value.hist.length - 1)) * 100},${22 - ((Number(r.values?.[name] ?? 0) - min) / span) * 20}`)
    .join(' ')
}

// ---- 整页全屏:优先原生 Fullscreen API;CSP/浏览器拒绝时退化为 fixed 覆盖层 ----
const isFull = ref(false)
const pseudoFull = ref(false)
function syncFull() { isFull.value = !!document.fullscreenElement || pseudoFull.value }
async function toggleFull() {
  if (!isFull.value) {
    try { await rootEl.value?.requestFullscreen() } catch { /* fallthrough */ }
    if (!document.fullscreenElement) pseudoFull.value = true
  } else {
    if (document.fullscreenElement) { try { await document.exitFullscreen() } catch { /* noop */ } }
    pseudoFull.value = false
  }
  syncFull()
}
function onFullChange() { syncFull() }

// ---- 生命周期 ----
let offFork: (() => void) | null = null
onMounted(async () => {
  document.addEventListener('fullscreenchange', onFullChange)
  domains.value = (await listDomains().catch(() => [])) || []
  await loadWorlds()
  // 决策分叉:治理审计页创建分叉世界后,本页接管为当前世界
  offFork = listenForkOpen((id) => { void adoptForkWorld(id) })
})
onBeforeUnmount(() => {
  document.removeEventListener('fullscreenchange', onFullChange)
  if (offFork) offFork()
})
</script>

<style scoped>
/* Tailwind utilities 承担全部视觉样式;这里仅保留 hover 光标细节 */
</style>