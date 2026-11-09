<template>
  <div class="ait-root h-full min-h-0 flex flex-col bg-[var(--ait-bg)] text-slate-100 overflow-hidden select-none text-xs"
    :data-ait-theme="effectiveTheme">
    <transition name="twin-toast">
      <div v-if="toast" class="fixed top-14 left-1/2 -translate-x-1/2 z-[90] bg-gradient-to-r from-cyan-600 via-blue-600 to-indigo-600 text-white px-4 py-2 rounded-lg shadow-2xl flex items-center gap-2 text-xs border border-cyan-300/40 font-medium">
        <Sparkles class="w-4 h-4 text-cyan-100 animate-pulse" />{{ toast }}
      </div>
    </transition>

    <header class="h-12 shrink-0 border-b border-slate-800 bg-[var(--ait-header)] px-4 flex items-center justify-between z-20">
      <div class="flex items-center gap-3">
        <div class="w-7 h-7 rounded-lg bg-gradient-to-tr from-cyan-500 via-blue-600 to-indigo-600 flex items-center justify-center text-white twin-logo">
          <Sparkles class="w-4 h-4 text-cyan-100" />
        </div>
        <div class="flex items-center gap-2">
          <span class="font-bold text-slate-100 text-xs tracking-wide">AI 数字孪生</span>
          <span class="text-[10px] text-cyan-400 font-mono">AI TWIN STUDIO</span>
        </div>
        <div class="h-4 w-px bg-slate-700" />
        <div class="flex items-center bg-slate-900 border border-slate-700/80 rounded-lg p-0.5 text-xs">
          <button class="px-3 py-1 rounded-md transition font-medium flex items-center gap-1.5"
            :class="page === 'library' ? 'bg-slate-700 text-slate-100 shadow' : 'text-slate-400 hover:text-slate-200'"
            @click="goLibrary">
            <List class="w-3.5 h-3.5" />场景库
          </button>
          <button class="px-3 py-1 rounded-md transition font-medium flex items-center gap-1.5"
            :class="page === 'creator' ? 'bg-slate-700 text-slate-100 shadow' : 'text-slate-400 hover:text-slate-200'"
            @click="openCreator">
            <Plus class="w-3.5 h-3.5" />新建场景
          </button>
        </div>
        <div v-if="page === 'scene' && currentScene" class="flex items-center gap-2 text-[11px] text-slate-400">
          <ChevronRight class="w-3 h-3" />
          <span class="text-slate-200 font-medium">{{ currentScene.title }}</span>
          <span class="px-1.5 py-0.5 rounded border" :class="sceneStatusClass(currentScene.status)">
            {{ sceneStatusLabel(currentScene.status) }}
          </span>
        </div>
      </div>
      <div class="flex items-center gap-2">
        <button class="flex items-center gap-1.5 px-3 py-1.5 rounded-lg bg-slate-800 hover:bg-slate-700 text-slate-200 border border-slate-700 text-xs transition font-medium"
          title="刷新" @click="refreshAll">
          <RefreshCw class="w-3.5 h-3.5 text-cyan-400" :class="{ 'animate-spin': loadingScenes || loadingMeta }" />刷新
        </button>
        <button class="flex items-center gap-1.5 px-3 py-1.5 rounded-lg bg-gradient-to-r from-blue-600 to-cyan-600 hover:from-blue-500 hover:to-cyan-500 text-white font-semibold text-xs transition shadow-md shadow-cyan-900/30 border border-cyan-400/40"
          @click="openCreator">
          <Plus class="w-3.5 h-3.5 text-cyan-100" />新建场景
        </button>
      </div>
    </header>

    <!-- 分享链接只读视图(租户内登录用户,仍需域数据权限) -->
    <div v-if="page === 'share'" class="flex-1 flex flex-col overflow-hidden bg-[var(--ait-surface)]">
      <div class="h-11 shrink-0 border-b border-slate-800 bg-[var(--ait-aside)] px-4 flex items-center justify-between gap-3">
        <div class="flex items-center gap-2 min-w-0">
          <Eye class="w-4 h-4 text-cyan-400 shrink-0" />
          <span class="text-xs font-semibold text-slate-100 truncate">{{ shareView?.scene.title || '分享场景' }}</span>
          <span v-if="shareView" class="text-[10px] text-slate-400 shrink-0">{{ shareView.scene.domainName }}</span>
          <span v-if="shareView" class="text-[10px] px-1.5 py-0.5 rounded border border-cyan-500/40 text-cyan-300 shrink-0">
            v{{ shareView.version.versionNo }} · 只读
          </span>
        </div>
        <div class="flex items-center gap-2 shrink-0">
          <span v-if="shareView" class="text-[10px] text-slate-500">链接有效期至 {{ formatTime(shareView.share.expiresAt) }}</span>
          <button class="px-2 py-1 rounded-lg bg-slate-800 hover:bg-slate-700 text-slate-300 text-[10px] flex items-center gap-1 transition"
            @click="refreshShare">
            <RefreshCw class="w-3 h-3" :class="{ 'animate-spin': shareLoading }" />刷新
          </button>
          <button class="px-2 py-1 rounded-lg bg-slate-800 hover:bg-slate-700 text-slate-300 text-[10px] flex items-center gap-1 transition"
            @click="closeShare">
            <List class="w-3 h-3" />返回场景库
          </button>
        </div>
      </div>
      <div v-if="shareLoading" class="flex-1 flex items-center justify-center text-slate-500 gap-2">
        <RefreshCw class="w-4 h-4 animate-spin" />打开分享场景…
      </div>
      <div v-else-if="shareError" class="flex-1 flex flex-col items-center justify-center text-slate-400 gap-3 px-8 text-center">
        <ShieldCheck class="w-10 h-10 stroke-[1.2] text-rose-400" />
        <p class="text-sm text-rose-300">{{ shareError }}</p>
        <p class="text-[11px] text-slate-500 max-w-lg leading-relaxed">
          分享链接只对已登录且拥有该业务域数据权限的成员生效；链接可能已过期、被撤销，或你的域授权已被回收。
        </p>
        <button class="px-3 py-1.5 rounded-lg bg-slate-800 hover:bg-slate-700 text-slate-200 text-xs transition" @click="closeShare">
          返回场景库
        </button>
      </div>
      <div v-else-if="shareHtml" class="flex-1 p-3">
        <iframe :srcdoc="shareHtml" sandbox="allow-scripts"
          class="w-full h-full rounded-xl border border-slate-800 bg-[var(--ait-surface)]"></iframe>
      </div>
    </div>

    <!-- 场景库 -->
    <div v-else-if="page === 'library'" class="flex-1 flex flex-col p-6 overflow-y-auto bg-[var(--ait-surface)]">
      <div class="flex items-center justify-between pb-4 border-b border-slate-800 mb-6">
        <div>
          <h2 class="text-base font-bold text-slate-100 tracking-wide flex items-center gap-2">
            <FolderOpen class="w-4 h-4 text-cyan-400" />孪生场景
          </h2>
          <p class="text-xs text-slate-400 mt-1">
            场景 = 业务域 + 声明式 Scene Spec + 不可变版本；生成走 WeKnora Agent/Skill，渲染按查看者注入真实数据。
          </p>
        </div>
        <div class="flex items-center gap-3">
          <select v-model="domainFilter" class="bg-slate-900 border border-slate-700 rounded-lg px-2.5 py-1 text-slate-200 focus:outline-none focus:border-cyan-400 text-xs">
            <option value="all">全部业务域</option>
            <option v-for="d in domains" :key="d.id" :value="d.id">{{ d.name }}</option>
          </select>
          <div class="relative">
            <Search class="w-3.5 h-3.5 text-slate-400 absolute left-2.5 top-2.5" />
            <input v-model="search" type="text" placeholder="搜索场景名称 / 描述..."
              class="bg-slate-900 border border-slate-700 rounded-lg pl-8 pr-3 py-1 text-xs text-slate-200 focus:outline-none focus:border-cyan-400 w-52 placeholder-slate-500" />
          </div>
        </div>
      </div>

      <div v-if="loadingScenes" class="flex-1 flex items-center justify-center text-slate-500 gap-2">
        <RefreshCw class="w-4 h-4 animate-spin" />加载场景库…
      </div>

      <div v-else-if="filteredScenes.length" class="grid grid-cols-1 md:grid-cols-2 xl:grid-cols-3 gap-5">
        <div v-for="sc in filteredScenes" :key="sc.id"
          class="group bg-[var(--ait-panel)] hover:bg-[var(--ait-panel-hover)] border border-slate-800 hover:border-cyan-500/70 rounded-2xl p-4 flex flex-col justify-between cursor-pointer transition-all duration-200 shadow-xl"
          @click="openScene(sc.id)">
          <div>
            <div class="flex items-center justify-between mb-2.5">
              <span class="text-[10px] px-2 py-0.5 rounded-full font-medium bg-cyan-950 text-cyan-300 border border-cyan-500/40">
                {{ sc.domainName }}
              </span>
              <span class="text-[10px] px-1.5 py-0.5 rounded border" :class="sceneStatusClass(sc.status)">
                {{ sceneStatusLabel(sc.status) }}
              </span>
            </div>
            <h3 class="text-sm font-bold text-slate-100 mb-1 leading-snug group-hover:text-cyan-200 transition">{{ sc.title }}</h3>
            <p class="text-[11px] text-slate-400 line-clamp-2 mb-3 leading-relaxed">{{ sc.description || '未填写描述' }}</p>

            <div class="grid grid-cols-4 gap-2 mb-3">
              <div class="bg-[var(--ait-inset)] rounded-lg p-2 border border-slate-800/80">
                <span class="text-[9px] text-slate-500 block">实体</span>
                <b class="text-cyan-300 font-mono text-xs">{{ sc.currentVersion?.stats?.entities ?? 0 }}</b>
              </div>
              <div class="bg-[var(--ait-inset)] rounded-lg p-2 border border-slate-800/80">
                <span class="text-[9px] text-slate-500 block">告警</span>
                <b class="font-mono text-xs" :class="sc.currentVersion?.stats?.alarms ? 'text-rose-400' : 'text-emerald-400'">{{ sc.currentVersion?.stats?.alarms ?? 0 }}</b>
              </div>
              <div class="bg-[var(--ait-inset)] rounded-lg p-2 border border-slate-800/80">
                <span class="text-[9px] text-slate-500 block">健康</span>
                <b class="text-emerald-300 font-mono text-xs">{{ sc.currentVersion?.stats?.health ?? '—' }}</b>
              </div>
              <div class="bg-[var(--ait-inset)] rounded-lg p-2 border border-slate-800/80">
                <span class="text-[9px] text-slate-500 block">版本</span>
                <b class="text-purple-300 font-mono text-xs">v{{ sc.currentVersion?.versionNo ?? 0 }}</b>
              </div>
            </div>

            <div class="flex items-center gap-2 text-[10px] text-slate-500 mb-3">
              <Clock class="w-3 h-3" />
              <span>数据 {{ timeAgo(sc.currentVersion?.dataAsOf) }}</span>
              <span class="text-slate-700">·</span>
              <span>{{ sc.versionCount }} 个版本</span>
            </div>
          </div>

          <div class="flex items-center justify-between pt-2.5 border-t border-slate-800/80">
            <button class="px-3 py-1.5 rounded-lg bg-gradient-to-r from-blue-600 to-cyan-600 hover:from-blue-500 hover:to-cyan-500 text-white font-semibold text-[11px] transition shadow-md"
              @click.stop="openScene(sc.id)">
              打开场景
            </button>
            <div class="flex items-center gap-1.5">
              <button v-if="sc.canReview && sc.currentVersion?.status === 'in_review'"
                class="p-1.5 rounded-lg bg-slate-800 hover:bg-emerald-950 text-slate-400 hover:text-emerald-300 transition"
                title="去评审" @click.stop="openScene(sc.id)">
                <CheckCircle2 class="w-3.5 h-3.5" />
              </button>
              <button class="p-1.5 rounded-lg bg-slate-800 hover:bg-red-950 text-slate-400 hover:text-red-300 transition"
                title="删除场景" @click.stop="removeScene(sc)">
                <Trash2 class="w-3.5 h-3.5" />
              </button>
            </div>
          </div>
        </div>
      </div>

      <div v-else class="flex-1 flex flex-col items-center justify-center text-slate-500 py-16">
        <FolderOpen class="w-12 h-12 stroke-[1.2] mb-3 text-slate-600" />
        <p class="text-sm">还没有符合条件的场景</p>
        <button class="mt-3 px-4 py-2 rounded-lg bg-blue-600 text-white text-xs font-semibold hover:bg-blue-500 transition" @click="openCreator">
          用 Agent + Skill 生成第一个场景
        </button>
      </div>
    </div>

    <!-- 创建器 -->
    <div v-else-if="page === 'creator'" class="flex-1 flex overflow-hidden">
      <aside class="w-[440px] border-r border-slate-800 bg-[var(--ait-aside)] flex flex-col overflow-y-auto p-4 space-y-4 shrink-0 select-text">
        <div class="bg-[var(--ait-panel)] border border-cyan-500/30 rounded-2xl p-4 shadow-xl">
          <div class="flex items-center justify-between pb-2.5 mb-3 border-b border-slate-800">
            <div class="flex items-center gap-2">
              <span class="w-5 h-5 rounded-full bg-cyan-600 text-white font-bold text-xs flex items-center justify-center">1</span>
              <h3 class="font-bold text-slate-100 text-xs">业务域与场景</h3>
            </div>
            <span class="text-[10px] text-cyan-400 font-mono">{{ domains.length }} 个域</span>
          </div>
          <select v-model="selectedDomainId" class="w-full bg-slate-900 border border-slate-700 rounded-lg px-2.5 py-2 text-slate-200 focus:outline-none focus:border-cyan-400 text-xs">
            <option value="" disabled>选择业务域</option>
            <option v-for="d in domains" :key="d.id" :value="d.id">{{ d.name }}</option>
          </select>
          <input v-model="title" type="text" placeholder="场景名称（可选）"
            class="mt-2 w-full bg-slate-900 border border-slate-700 rounded-lg px-2.5 py-2 text-slate-200 focus:outline-none focus:border-cyan-400 text-xs placeholder-slate-500" />
        </div>

        <div class="bg-[var(--ait-panel)] border border-slate-800 rounded-2xl p-4">
          <div class="flex items-center justify-between pb-2.5 mb-3 border-b border-slate-800">
            <div class="flex items-center gap-2">
              <span class="w-5 h-5 rounded-full bg-blue-600 text-white font-bold text-xs flex items-center justify-center">2</span>
              <h3 class="font-bold text-slate-100 text-xs">生成 Agent</h3>
            </div>
            <Bot class="w-4 h-4 text-blue-400" />
          </div>
          <select v-model="selectedAgentId" class="w-full bg-slate-900 border border-slate-700 rounded-lg px-2.5 py-2 text-slate-200 focus:outline-none focus:border-cyan-400 text-xs" @change="onAgentChange">
            <option value="" disabled>选择 WeKnora 智能体</option>
            <option v-for="a in agents" :key="a.id" :value="a.id">{{ a.name }}</option>
          </select>
          <div v-if="agentIssue" class="mt-2 text-[10px] text-amber-300 bg-amber-950/40 border border-amber-500/30 rounded-lg px-2 py-1.5 flex items-start gap-1">
            <AlertTriangle class="w-3 h-3 shrink-0 mt-0.5" />
            <span class="flex-1">{{ agentIssue }}</span>
            <button class="shrink-0 underline hover:text-slate-100" @click="goAgentSettings">去配置</button>
          </div>
          <div v-else-if="selectedAgent" class="mt-2 text-[10px] text-slate-500 space-y-0.5">
            <p>模型：{{ selectedAgent.config?.model_id || '未配置' }}</p>
            <p>沙箱：{{ selectedAgent.config?.sandbox_config_id || '未配置' }}</p>
            <p>技能模式：{{ selectedAgent.config?.skills_selection_mode || 'none' }}</p>
          </div>
        </div>

        <div class="bg-[var(--ait-panel)] border border-slate-800 rounded-2xl p-4">
          <div class="flex items-center justify-between pb-2.5 mb-3 border-b border-slate-800">
            <div class="flex items-center gap-2">
              <span class="w-5 h-5 rounded-full bg-purple-600 text-white font-bold text-xs flex items-center justify-center">3</span>
              <h3 class="font-bold text-slate-100 text-xs">Skills（来自 WeKnora）</h3>
            </div>
            <span class="text-[10px] text-purple-400 font-mono">{{ selectedSkills.length }} 已选</span>
          </div>
          <div v-if="loadingSkills" class="text-[11px] text-slate-500">加载 Skill 列表…</div>
          <div v-else-if="!skills.length" class="text-[11px] text-slate-500 leading-relaxed">
            该智能体没有可执行的 Skill。请先在智能体编辑器中配置沙箱并安装/选择 Skill。
          </div>
          <div v-else class="space-y-2 max-h-56 overflow-y-auto pr-1">
            <label v-for="s in skills" :key="s.name" class="flex items-start gap-2 p-2 rounded-lg border cursor-pointer transition"
              :class="selectedSkills.includes(s.name) ? 'bg-purple-950/30 border-purple-500/50' : 'bg-[var(--ait-inset)] border-slate-800 hover:border-slate-700'">
              <input type="checkbox" :value="s.name" v-model="selectedSkills" class="mt-0.5 accent-purple-500" />
              <span class="min-w-0">
                <span class="block text-[11px] font-medium text-slate-200">{{ s.name }}</span>
                <span class="block text-[10px] text-slate-500 leading-snug">{{ s.description || '无描述' }}</span>
              </span>
            </label>
          </div>
        </div>

        <div class="bg-[var(--ait-panel)] border border-slate-800 rounded-2xl p-4">
          <div class="flex items-center justify-between pb-2.5 mb-3 border-b border-slate-800">
            <div class="flex items-center gap-2">
              <span class="w-5 h-5 rounded-full bg-emerald-600 text-white font-bold text-xs flex items-center justify-center">4</span>
              <h3 class="font-bold text-slate-100 text-xs">生成意图与模式</h3>
            </div>
            <Workflow class="w-4 h-4 text-emerald-400" />
          </div>
          <textarea v-model="prompt" rows="5" placeholder="描述你要的运行界面：看什么指标、哪些对象/告警、点击后做什么…"
            class="w-full bg-slate-900 border border-slate-700 rounded-lg px-2.5 py-2 text-slate-200 focus:outline-none focus:border-cyan-400 text-xs placeholder-slate-500 resize-none"></textarea>
          <div class="mt-2 flex items-center gap-3 text-[10px] text-slate-400">
            <label class="flex items-center gap-1 cursor-pointer">
              <input type="radio" value="spec" v-model="mode" class="accent-cyan-500" />受控编排（推荐）
            </label>
            <label class="flex items-center gap-1 cursor-pointer">
              <input type="radio" value="html" v-model="mode" class="accent-amber-500" />自由 HTML（管理员）
            </label>
          </div>
          <label class="mt-2 flex items-start gap-2 cursor-pointer text-[10px] text-slate-400">
            <input type="checkbox" v-model="asyncMode" class="mt-0.5 accent-emerald-500" />
            <span>
              <b class="text-emerald-300">后台生成</b>：Agent 在服务端执行，关闭页面也会继续；完成后自动入库，回来刷新即可看到版本。
            </span>
          </label>
          <button class="mt-3 w-full py-2 rounded-lg bg-gradient-to-r from-blue-600 to-cyan-600 hover:from-blue-500 hover:to-cyan-500 disabled:opacity-40 disabled:cursor-not-allowed text-white font-semibold text-xs transition flex items-center justify-center gap-2"
            :disabled="!canGenerate || generating" @click="generate">
            <RefreshCw v-if="generating" class="w-3.5 h-3.5 animate-spin" />
            <Play v-else class="w-3.5 h-3.5" />
            {{ generating ? (asyncMode ? '后台 Agent 运行中…' : 'Agent 正在生成…') : (asyncMode ? '后台生成场景' : '生成场景') }}
          </button>
          <p class="mt-2 text-[10px] text-slate-500 leading-relaxed">
            生成会创建独立会话，Agent 调用选中的 Skill 在沙箱产出 HTML；采纳时服务端校验产物 hash 与 Scene Spec。
          </p>
        </div>
      </aside>

      <section class="flex-1 flex flex-col overflow-hidden bg-[var(--ait-surface)]">
        <div class="h-10 shrink-0 border-b border-slate-800 px-4 flex items-center justify-between">
          <div class="flex items-center gap-2 text-[11px] text-slate-300 font-medium">
            <Terminal class="w-3.5 h-3.5 text-cyan-400" />生成过程
          </div>
          <div class="flex items-center gap-2 text-[10px] text-slate-500">
            <span v-if="generating" class="w-1.5 h-1.5 rounded-full bg-emerald-400 animate-pulse" />
            {{ generating ? '运行中' : genLogs.length ? '已结束' : '待开始' }}
            <button v-if="generating" class="px-2 py-0.5 rounded bg-slate-800 hover:bg-red-950 text-slate-300 hover:text-red-300 transition flex items-center gap-1"
              @click="stopGeneration">
              <StopCircle class="w-3 h-3" />停止
            </button>
          </div>
        </div>
        <div class="flex-1 overflow-y-auto p-4 space-y-3 font-mono text-[11px] leading-relaxed">
          <div v-if="!genLogs.length" class="text-slate-500 flex flex-col items-center justify-center h-full gap-2">
            <Code2 class="w-10 h-10 stroke-[1.2]" />
            <span>选择域 / Agent / Skills，输入意图后开始生成</span>
          </div>
          <div v-for="(line, i) in genLogs" :key="i" class="flex gap-2">
            <span class="text-slate-600 shrink-0">{{ line.time }}</span>
            <span :class="line.tone">{{ line.text }}</span>
          </div>
          <div v-if="genError" class="mt-3 p-3 rounded-lg bg-red-950/40 border border-red-500/40 text-red-300">
            {{ genError }}
          </div>
        </div>
      </section>
    </div>

    <!-- 场景详情 -->
    <div v-else class="flex-1 flex overflow-hidden">
      <aside class="w-[380px] border-r border-slate-800 bg-[var(--ait-aside)] flex flex-col overflow-y-auto p-4 space-y-4 shrink-0">
        <div class="bg-[var(--ait-panel)] border border-slate-800 rounded-2xl p-4">
          <div class="flex items-start justify-between gap-2">
            <div>
              <h2 class="text-sm font-bold text-slate-100">{{ currentScene?.title }}</h2>
              <p class="text-[11px] text-slate-400 mt-1">{{ currentScene?.domainName }}</p>
            </div>
            <span class="text-[10px] px-1.5 py-0.5 rounded border shrink-0" :class="sceneStatusClass(currentScene?.status)">
              {{ sceneStatusLabel(currentScene?.status) }}
            </span>
          </div>
          <p class="text-[11px] text-slate-500 mt-2 leading-relaxed">{{ currentScene?.description || '无描述' }}</p>
          <div class="grid grid-cols-3 gap-2 mt-3">
            <div class="bg-[var(--ait-inset)] rounded-lg p-2 border border-slate-800">
              <span class="text-[9px] text-slate-500 block">实体</span>
              <b class="text-cyan-300 font-mono text-xs">{{ currentScene?.currentVersion?.stats?.entities ?? 0 }}</b>
            </div>
            <div class="bg-[var(--ait-inset)] rounded-lg p-2 border border-slate-800">
              <span class="text-[9px] text-slate-500 block">告警</span>
              <b class="text-rose-400 font-mono text-xs">{{ currentScene?.currentVersion?.stats?.alarms ?? 0 }}</b>
            </div>
            <div class="bg-[var(--ait-inset)] rounded-lg p-2 border border-slate-800">
              <span class="text-[9px] text-slate-500 block">健康</span>
              <b class="text-emerald-300 font-mono text-xs">{{ currentScene?.currentVersion?.stats?.health ?? '—' }}</b>
            </div>
          </div>
          <div class="mt-3 text-[10px] text-slate-500 space-y-1">
            <p>当前版本：{{ currentScene?.currentVersion ? 'v' + currentScene.currentVersion.versionNo : '未发布' }}</p>
            <p>数据时间：{{ formatTime(currentScene?.currentVersion?.dataAsOf) }}</p>
            <p>版本数：{{ currentScene?.versionCount ?? 0 }}</p>
          </div>
        </div>

        <div v-if="currentScene?.versions?.length" class="bg-[var(--ait-panel)] border border-slate-800 rounded-2xl p-4">
          <div class="flex items-center justify-between pb-2 mb-2 border-b border-slate-800">
            <h3 class="font-bold text-slate-100 text-xs flex items-center gap-1.5"><Layers class="w-3.5 h-3.5 text-purple-400" />版本</h3>
            <span class="text-[10px] text-slate-500">{{ currentScene.versions.length }}</span>
          </div>
          <div class="space-y-2">
            <button v-for="v in currentScene.versions" :key="v.id"
              class="w-full text-left p-2 rounded-lg border transition"
              :class="previewVersion?.id === v.id ? 'bg-cyan-950/30 border-cyan-500/50' : 'bg-[var(--ait-inset)] border-slate-800 hover:border-slate-700'"
              @click="loadVersionPreview(v)">
              <div class="flex items-center justify-between">
                <span class="text-[11px] font-medium text-slate-200">v{{ v.versionNo }}</span>
                <span class="text-[9px] px-1.5 py-0.5 rounded border" :class="versionStatusClass(v.status)">{{ versionStatusLabel(v.status) }}</span>
              </div>
              <div class="flex items-center gap-2 mt-1 text-[9px] text-slate-500">
                <span>{{ v.mode === 'spec' ? 'Spec' : 'HTML' }}</span>
                <span>·</span>
                <span>{{ v.specPresent ? 'Spec 已校验' : '无 Spec' }}</span>
                <span>·</span>
                <span>{{ timeAgo(v.createdAt) }}</span>
              </div>
            </button>
          </div>
        </div>

        <div v-if="runsLoading || runs.length" class="bg-[var(--ait-panel)] border border-slate-800 rounded-2xl p-4 space-y-2">
          <div class="flex items-center justify-between">
            <h3 class="font-bold text-slate-100 text-xs flex items-center gap-1.5"><Workflow class="w-3.5 h-3.5 text-cyan-400" />生成任务</h3>
            <span class="text-[9px] text-slate-500">{{ runs.length }}</span>
          </div>
          <div v-if="runsLoading" class="text-[10px] text-slate-500">加载生成任务…</div>
          <div v-else class="space-y-1 max-h-52 overflow-y-auto pr-1">
            <div v-for="r in runs" :key="r.id" class="text-[10px] bg-[var(--ait-inset)] rounded-lg px-2 py-1.5 border border-slate-800">
              <div class="flex items-center justify-between gap-2">
                <span class="flex items-center gap-1.5 min-w-0">
                  <span class="px-1.5 py-0.5 rounded border shrink-0" :class="runStatusClass(r.status)">{{ runStatusLabel(r.status) }}</span>
                  <span class="px-1.5 py-0.5 rounded border border-slate-700 text-slate-400 shrink-0">{{ r.origin === 'worker' ? '后台' : '浏览器' }}</span>
                  <span class="text-slate-500 truncate">{{ timeAgo(r.createdAt) }}</span>
                </span>
                <button v-if="r.version" class="shrink-0 text-cyan-300 hover:text-cyan-200" @click="openRunVersion(r)">
                  查看 v{{ r.version.versionNo }}
                </button>
              </div>
              <p v-if="r.error" class="mt-1 text-[9px] text-rose-300/90 truncate" :title="r.error">{{ r.error }}</p>
            </div>
          </div>
          <p class="text-[9px] text-slate-500 leading-snug">
            后台任务关闭页面后继续执行；刷新场景即可看到最新状态。
          </p>
        </div>

        <div v-if="previewVersion" class="bg-[var(--ait-panel)] border border-slate-800 rounded-2xl p-4 space-y-2">
          <h3 class="font-bold text-slate-100 text-xs flex items-center gap-1.5"><ShieldCheck class="w-3.5 h-3.5 text-emerald-400" />评审与发布</h3>
          <textarea v-model="reviewComment" rows="2" placeholder="评审意见（通过/驳回）"
            class="w-full bg-slate-900 border border-slate-700 rounded-lg px-2 py-1.5 text-slate-200 focus:outline-none focus:border-cyan-400 text-[11px] placeholder-slate-500 resize-none"></textarea>
          <div class="grid grid-cols-2 gap-2">
            <button v-if="previewVersion.status === 'candidate'" class="px-2 py-1.5 rounded-lg bg-blue-700 hover:bg-blue-600 text-white text-[11px] font-medium transition"
              @click="submitReview(previewVersion)">提交评审</button>
            <button v-if="previewVersion.status === 'in_review' && currentScene?.canReview" class="px-2 py-1.5 rounded-lg bg-emerald-700 hover:bg-emerald-600 text-white text-[11px] font-medium transition"
              @click="approveVersion(previewVersion)">通过</button>
            <button v-if="previewVersion.status === 'in_review' && currentScene?.canReview" class="px-2 py-1.5 rounded-lg bg-rose-800 hover:bg-rose-700 text-white text-[11px] font-medium transition"
              @click="rejectVersion(previewVersion)">驳回</button>
            <button v-if="previewVersion.status === 'approved' && currentScene?.canPublish" class="px-2 py-1.5 rounded-lg bg-gradient-to-r from-emerald-700 to-cyan-700 hover:from-emerald-600 hover:to-cyan-600 text-white text-[11px] font-medium transition"
              @click="publishVersion(previewVersion)">发布</button>
            <button v-if="(previewVersion.status === 'published' || previewVersion.status === 'superseded') && currentScene?.canPublish && previewVersion.id !== currentScene?.currentVersionId"
              class="px-2 py-1.5 rounded-lg bg-slate-700 hover:bg-slate-600 text-slate-100 text-[11px] font-medium transition"
              @click="rollbackVersion(previewVersion)">回滚到此版本</button>
          </div>
          <p class="text-[9px] text-slate-500 leading-relaxed">
            发布版本不可变；回滚只切换当前版本指针。自定义 HTML 版本仅管理员可发布。
          </p>
          <p class="text-[9px] text-amber-300/80 leading-relaxed">
            提交人不能审批自己的版本；管理员可覆盖。请由其他域负责人审批。
          </p>
        </div>

        <div v-if="previewVersion && (scope || scopeLoading)" class="bg-[var(--ait-panel)] border border-slate-800 rounded-2xl p-4 space-y-2">
          <div class="flex items-center justify-between">
            <h3 class="font-bold text-slate-100 text-xs flex items-center gap-1.5"><ShieldCheck class="w-3.5 h-3.5 text-cyan-400" />数据范围</h3>
            <span v-if="scope" class="text-[9px] px-1.5 py-0.5 rounded border border-slate-700 text-slate-400">{{ viewModeLabel(scope.viewMode) }}</span>
          </div>
          <div v-if="scopeLoading" class="text-[10px] text-slate-500">加载数据范围…</div>
          <template v-else-if="scope">
            <div class="grid grid-cols-2 gap-2 text-[10px]">
              <div class="bg-[var(--ait-inset)] rounded-lg p-2 border border-slate-800">
                <span class="text-slate-500 block">我的域角色</span>
                <b class="text-slate-200">{{ roleLabel(scope.viewerRole) }}</b>
              </div>
              <div class="bg-[var(--ait-inset)] rounded-lg p-2 border border-slate-800">
                <span class="text-slate-500 block">Scene Spec</span>
                <b :class="scope.specPresent ? 'text-emerald-300' : 'text-amber-300'">{{ scope.specPresent ? '已校验' : '缺失/自定义' }}</b>
              </div>
            </div>
            <div v-if="scope.warnings?.length" class="space-y-1">
              <p v-for="w in scope.warnings" :key="w" class="text-[9px] text-amber-300/90 leading-snug">⚠ {{ w }}</p>
            </div>
            <div v-if="scope.bindings?.length" class="space-y-1 max-h-44 overflow-y-auto pr-1">
              <div v-for="(b, i) in scope.bindings" :key="i" class="flex items-start gap-2 text-[10px] bg-slate-900/50 rounded-lg px-2 py-1.5 border border-slate-800/70">
                <span class="shrink-0 text-slate-500">{{ sectionTypeLabel(b.sectionType) }}</span>
                <span class="min-w-0 text-slate-300 truncate" :title="bindingLabel(b)">{{ bindingLabel(b) }}</span>
              </div>
            </div>
            <p v-if="scope.masking" class="text-[9px] text-slate-500">
              掩码：{{ scope.masking.policy || '—' }} · 小样本抑制 {{ scope.masking.smallCellSuppression ?? '—' }} · 行数上限 {{ scope.dataPolicies?.maxRowsPerSection ?? '—' }}
            </p>
          </template>
        </div>

        <div v-if="currentScene?.canReview" class="bg-[var(--ait-panel)] border border-slate-800 rounded-2xl p-4 space-y-2">
          <div class="flex items-center justify-between">
            <h3 class="font-bold text-slate-100 text-xs flex items-center gap-1.5"><ShieldCheck class="w-3.5 h-3.5 text-emerald-400" />访问控制</h3>
            <span class="text-[9px] text-slate-500">{{ visibilityLabel(currentScene.visibility) }}</span>
          </div>
          <select :value="currentScene.visibility" :disabled="visibilitySaving"
            class="w-full bg-slate-900 border border-slate-700 rounded-lg px-2 py-1.5 text-[10px] text-slate-200 focus:outline-none focus:border-cyan-400"
            @change="onVisibilitySelect">
            <option value="domain_grant">域内可见</option>
            <option value="scene_acl">指定成员</option>
            <option value="private">仅创建者/管理员</option>
          </select>
          <p v-if="currentScene.visibility === 'domain_grant'" class="text-[9px] text-slate-500 leading-snug">
            域内所有查看者可见；数据仍按域授权和字段掩码。
          </p>
          <p v-else-if="currentScene.visibility === 'private'" class="text-[9px] text-slate-500 leading-snug">
            仅创建者和管理员可见。
          </p>
          <template v-else>
            <div v-if="aclLoading" class="text-[10px] text-slate-500">加载成员…</div>
            <div v-else class="space-y-1 max-h-40 overflow-y-auto pr-1">
              <div v-for="p in permissions" :key="p.id" class="flex items-center justify-between gap-2 text-[10px] bg-[var(--ait-inset)] rounded-lg px-2 py-1.5 border border-slate-800">
                <span class="min-w-0 truncate text-slate-200" :title="permissionLabel(p)">{{ permissionLabel(p) }}</span>
                <span class="shrink-0 text-slate-500">{{ aclRoleLabel(p.role) }}</span>
                <button class="shrink-0 text-rose-300 hover:text-rose-200" @click="removePermission(p)">移除</button>
              </div>
              <p v-if="!permissions.length" class="text-[9px] text-slate-500 leading-snug">
                还没有指定成员；当前仅域编辑/负责人可见。
              </p>
            </div>
            <div class="flex items-center gap-1.5">
              <select v-model="newMemberId" class="flex-1 min-w-0 bg-slate-900 border border-slate-700 rounded-lg px-2 py-1 text-[10px] text-slate-200">
                <option value="">选择成员</option>
                <option v-for="m in memberChoices" :key="m.user_id" :value="m.user_id">{{ memberLabel(m) }}</option>
              </select>
              <select v-model="newMemberRole" class="bg-slate-900 border border-slate-700 rounded-lg px-1.5 py-1 text-[10px] text-slate-200">
                <option value="viewer">查看者</option>
                <option value="editor">编辑者</option>
              </select>
              <button class="px-2 py-1 rounded-lg bg-cyan-700 hover:bg-cyan-600 text-white text-[10px] disabled:opacity-40"
                :disabled="!newMemberId" @click="addPermission">添加</button>
            </div>
            <p class="text-[9px] text-slate-500 leading-snug">
              ACL 只收窄场景可见性；成员仍需业务域查看权限才能看到真实数据。
            </p>
          </template>
        </div>

        <div v-if="currentScene?.canEdit" class="bg-[var(--ait-panel)] border border-slate-800 rounded-2xl p-4 space-y-2">
          <div class="flex items-center justify-between">
            <h3 class="font-bold text-slate-100 text-xs flex items-center gap-1.5"><Link2 class="w-3.5 h-3.5 text-cyan-400" />分享链接</h3>
            <span class="text-[9px] text-slate-500">{{ shares.filter((s) => s.status === 'active').length }} 个有效</span>
          </div>
          <div v-if="sharesLoading" class="text-[10px] text-slate-500">加载分享链接…</div>
          <div v-else class="space-y-1 max-h-40 overflow-y-auto pr-1">
            <div v-for="s in shares" :key="s.id" class="text-[10px] bg-[var(--ait-inset)] rounded-lg px-2 py-1.5 border border-slate-800">
              <div class="flex items-center justify-between gap-2">
                <span class="font-mono text-slate-300">{{ s.tokenPrefix }}…</span>
                <span class="px-1.5 py-0.5 rounded border" :class="shareStatusClass(s.status)">{{ shareStatusLabel(s.status) }}</span>
              </div>
              <div class="flex items-center justify-between gap-2 mt-0.5 text-[9px] text-slate-500">
                <span>到期 {{ formatTime(s.expiresAt) }} · 访问 {{ s.accessCount }}</span>
                <div class="flex items-center gap-1.5">
                  <button v-if="s.status === 'active'" class="text-cyan-300 hover:text-cyan-200"
                    @click="copyShare(s)">复制链接</button>
                  <button v-if="s.status === 'active'" class="text-rose-300 hover:text-rose-200"
                    @click="revokeShare(s)">撤销</button>
                </div>
              </div>
            </div>
            <p v-if="!shares.length" class="text-[9px] text-slate-500 leading-snug">
              还没有分享链接。链接绑定当前发布版本，仅对已有域数据权限的成员生效。
            </p>
          </div>
          <div class="flex items-center gap-1.5">
            <select v-model.number="shareExpiryHours" class="flex-1 bg-slate-900 border border-slate-700 rounded-lg px-2 py-1 text-[10px] text-slate-200">
              <option :value="24">24 小时</option>
              <option :value="168">7 天</option>
              <option :value="720">30 天</option>
              <option :value="2160">90 天</option>
            </select>
            <button class="px-2 py-1 rounded-lg bg-cyan-700 hover:bg-cyan-600 text-white text-[10px] disabled:opacity-40"
              :disabled="shareCreating || currentScene.status !== 'published'" @click="createShare">
              {{ shareCreating ? '创建中…' : '创建链接' }}
            </button>
          </div>
          <p class="text-[9px] text-slate-500 leading-snug">
            令牌只返回一次；服务端只存 SHA-256。访问者必须已登录且仍有该域的数据权限。
          </p>
        </div>

        <div v-if="currentScene?.canEdit" class="bg-[var(--ait-panel)] border border-slate-800 rounded-2xl p-4 space-y-2">
          <div class="flex items-center justify-between">
            <h3 class="font-bold text-slate-100 text-xs flex items-center gap-1.5"><CalendarClock class="w-3.5 h-3.5 text-purple-400" />数据刷新计划</h3>
            <span class="text-[9px] text-slate-500">{{ schedules.length }} 条</span>
          </div>
          <div v-if="schedulesLoading" class="text-[10px] text-slate-500">加载刷新计划…</div>
          <div v-else class="space-y-1 max-h-44 overflow-y-auto pr-1">
            <div v-for="s in schedules" :key="s.id" class="text-[10px] bg-[var(--ait-inset)] rounded-lg px-2 py-1.5 border border-slate-800">
              <div class="flex items-center justify-between gap-2">
                <span class="font-mono text-slate-300">{{ s.cron }}</span>
                <span class="px-1.5 py-0.5 rounded border" :class="scheduleStatusClass(s.lastStatus)">{{ scheduleStatusLabel(s.lastStatus) }}</span>
              </div>
              <div class="mt-0.5 text-[9px] text-slate-500 space-y-0.5">
                <p>下次 {{ s.enabled ? formatTime(s.nextRunAt) : '已暂停' }} · 运行 {{ s.runCount }} 次</p>
                <p v-if="s.lastRunAt">上次 {{ timeAgo(s.lastRunAt) }} · 实体 {{ s.lastEntities }} · 告警 {{ s.lastAlarms }} · {{ s.lastDurationMs }}ms</p>
                <p v-if="s.lastChangeAt" class="text-amber-300/90">数据变化于 {{ formatTime(s.lastChangeAt) }}</p>
                <p v-if="s.lastError" class="text-rose-300/90 truncate" :title="s.lastError">{{ s.lastError }}</p>
              </div>
              <div class="flex items-center gap-2 mt-1">
                <button class="text-cyan-300 hover:text-cyan-200" :disabled="scheduleBusy" @click="runSchedule(s)">立即检查</button>
                <button class="text-slate-300 hover:text-slate-100" :disabled="scheduleBusy" @click="toggleSchedule(s)">{{ s.enabled ? '暂停' : '启用' }}</button>
                <button class="text-rose-300 hover:text-rose-200" :disabled="scheduleBusy" @click="removeSchedule(s)">删除</button>
              </div>
            </div>
            <p v-if="!schedules.length" class="text-[9px] text-slate-500 leading-snug">
              还没有刷新计划。计划只检查已发布场景的数据指纹与漂移，不复制业务数据。
            </p>
          </div>
          <div class="flex items-center gap-1.5">
            <input v-model="newCron" type="text" placeholder="*/15 * * * *"
              class="flex-1 min-w-0 bg-slate-900 border border-slate-700 rounded-lg px-2 py-1 text-[10px] text-slate-200 focus:outline-none focus:border-purple-400 placeholder-slate-600" />
            <select v-model="newCron" class="bg-slate-900 border border-slate-700 rounded-lg px-1.5 py-1 text-[10px] text-slate-200">
              <option value="*/15 * * * *">每 15 分钟</option>
              <option value="0 * * * *">每小时</option>
              <option value="0 9 * * *">每天 09:00</option>
              <option value="0 9 * * 1">每周一 09:00</option>
            </select>
            <button class="px-2 py-1 rounded-lg bg-[var(--td-brand-color)] hover:bg-[var(--td-brand-color-hover)] text-white text-[10px] disabled:opacity-40"
              :disabled="scheduleBusy || !newCron.trim()" @click="addSchedule">添加</button>
          </div>
          <p class="text-[9px] text-slate-500 leading-snug">
            最小间隔 5 分钟；场景未发布时计划记录“跳过”。指纹变化会标记数据漂移时间。
          </p>
        </div>
      </aside>

      <section class="flex-1 flex flex-col overflow-hidden bg-[var(--ait-surface)]">
        <div class="h-10 shrink-0 border-b border-slate-800 px-4 flex items-center justify-between">
          <div class="flex items-center gap-2 text-[11px] text-slate-300 font-medium">
            <Eye class="w-3.5 h-3.5 text-cyan-400" />
            {{ previewVersion ? `预览 v${previewVersion.versionNo} · ${previewVersion.mode === 'spec' ? '受控场景' : '自定义 HTML'}` : '预览' }}
          </div>
          <div class="flex items-center gap-2">
            <button class="px-2 py-1 rounded-lg bg-slate-800 hover:bg-slate-700 text-slate-300 text-[10px] flex items-center gap-1 transition"
              @click="toggleFullscreen">
              <Maximize2 class="w-3 h-3" />{{ previewFull ? '退出全屏' : '全屏' }}
            </button>
            <button class="px-2 py-1 rounded-lg bg-slate-800 hover:bg-slate-700 text-slate-300 text-[10px] flex items-center gap-1 transition"
              :disabled="!previewHtml" @click="downloadPreview">
              <Download class="w-3 h-3" />下载 HTML
            </button>
          </div>
        </div>
        <div ref="previewWrap" class="flex-1 relative twin-preview" :class="previewFull ? 'is-full' : ''">
          <button v-if="previewFull"
            class="absolute top-3 right-3 z-20 px-3 py-1.5 rounded-lg bg-slate-900/85 hover:bg-slate-800 text-slate-200 border border-slate-600 text-[11px] flex items-center gap-1.5 shadow-xl backdrop-blur"
            @click="toggleFullscreen">
            <Minimize2 class="w-3.5 h-3.5" />退出全屏
          </button>
          <div v-if="previewLoading" class="absolute inset-0 flex items-center justify-center text-slate-500 gap-2 bg-[var(--ait-surface)]">
            <RefreshCw class="w-4 h-4 animate-spin" />渲染场景…
          </div>
          <iframe v-else-if="previewHtml" :srcdoc="previewHtml" sandbox="allow-scripts"
            class="w-full h-full bg-[var(--ait-surface)]"
            :class="previewFull ? 'rounded-none border-0' : 'rounded-xl border border-slate-800'"></iframe>
          <div v-else class="absolute inset-0 flex flex-col items-center justify-center text-slate-500 gap-2">
            <Eye class="w-10 h-10 stroke-[1.2]" />
            <span class="text-xs">选择版本查看预览</span>
          </div>
        </div>
      </section>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import {
  AlertTriangle, Bot, CalendarClock, CheckCircle2, ChevronRight, Clock, Code2, Download, Eye,
  FolderOpen, Layers, Link2, List, Maximize2, Minimize2, Play, Plus, RefreshCw,
  Search, ShieldCheck, Sparkles, StopCircle, Terminal, Trash2, Workflow,
} from 'lucide-vue-next'
import {
  createTwinScene, deleteTwinScene, getTwinScene, getTwinVersionHTML, getTwinVersionScope,
  listDomains, listTwinScenes, startTwinRun, startTwinRunAsync, getTwinRun, listTwinRuns,
  adoptTwinArtifact, failTwinRun, cancelTwinRun,
  submitTwinVersion, approveTwinVersion, rejectTwinVersion, publishTwinVersion,
  rollbackTwinScene, setTwinSceneVisibility, listTwinScenePermissions,
  grantTwinScenePermission, revokeTwinScenePermission,
  createTwinSceneShare, listTwinSceneShares, revokeTwinSceneShare, openTwinShare, getTwinShareHTML,
  listTwinSchedules, createTwinSchedule, updateTwinSchedule, deleteTwinSchedule, runTwinScheduleNow,
  type DomainView, type TwinSceneDetail, type TwinSceneSummary,
  type TwinScopeView, type TwinScenePermission, type TwinVersionSummary,
  type TwinSceneShare, type TwinShareOpen, type TwinSceneSchedule, type TwinGenerationRun,
} from '../api'
import { listAgents } from '@/api/agent'
import { listSkills } from '@/api/skill'
import { createSessions, downloadArtifact } from '@/api/chat'
import { fetchAllTenantMembers, type TenantMember } from '@/api/tenant/members'
import { useAuthStore } from '@/stores/auth'
import { useTheme } from '@/composables/useTheme'
import { useTwinStream } from '../twin/twin-stream'
import { buildTwinScenePrompt } from '../twin/prompt'
import '../sandbox/sandbox.css'

const page = ref<'library' | 'creator' | 'scene' | 'share'>('library')
const scenes = ref<TwinSceneSummary[]>([])
const domains = ref<DomainView[]>([])
const agents = ref<any[]>([])
const skills = ref<Array<{ name: string; description: string }>>([])
const loadingScenes = ref(false)
const loadingMeta = ref(true)
const loadingSkills = ref(false)
const toast = ref('')
const search = ref('')
const domainFilter = ref('all')
const currentScene = ref<TwinSceneDetail | null>(null)
const previewVersion = ref<TwinVersionSummary | null>(null)
const previewHtml = ref('')
const previewLoading = ref(false)
const scope = ref<TwinScopeView | null>(null)
const scopeLoading = ref(false)
const permissions = ref<TwinScenePermission[]>([])
const tenantMembers = ref<TenantMember[]>([])
const aclLoading = ref(false)
const newMemberId = ref('')
const newMemberRole = ref<'viewer' | 'editor'>('viewer')
const visibilitySaving = ref(false)
const previewFull = ref(false)
const pseudoFull = ref(false)
const previewWrap = ref<HTMLElement | null>(null)
const reviewComment = ref('')

// 工作室主题跟随 WeKnora 的当前主题；不修改 documentElement 的 theme-mode，
// 也不提供独立的孪生主题开关。
const { effectiveTheme } = useTheme()

const shareToken = ref('')
const shareView = ref<TwinShareOpen | null>(null)
const shareHtml = ref('')
const shareLoading = ref(false)
const shareError = ref('')
const shares = ref<TwinSceneShare[]>([])
const sharesLoading = ref(false)
const shareExpiryHours = ref(168)
const shareCreating = ref(false)
const shareTokens = ref<Record<string, string>>({})

const schedules = ref<TwinSceneSchedule[]>([])
const schedulesLoading = ref(false)
const newCron = ref('0 * * * *')
const scheduleBusy = ref(false)
const runs = ref<TwinGenerationRun[]>([])
const runsLoading = ref(false)

const selectedDomainId = ref('')
const selectedAgentId = ref('')
const selectedSkills = ref<string[]>([])
const title = ref('')
const prompt = ref('')
const mode = ref<'spec' | 'html'>('spec')
const asyncMode = ref(false)
const generating = ref(false)
const generationStopped = ref(false)
const genLogs = ref<Array<{ time: string; text: string; tone: string }>>([])
const genError = ref('')
const runId = ref('')
const sessionId = ref('')
const agentIssue = ref('')

const stream = useTwinStream()
const router = useRouter()
const auth = useAuthStore()

const memberChoices = computed(() => {
  const granted = new Set(permissions.value.map((p) => p.subjectId))
  return tenantMembers.value.filter((m) => !granted.has(m.user_id))
})

function goAgentSettings() {
  router.push('/agents')
}

const selectedAgent = computed(() => agents.value.find((a) => a.id === selectedAgentId.value))
const filteredScenes = computed(() => {
  const q = search.value.trim().toLowerCase()
  return scenes.value.filter((s) => {
    if (domainFilter.value !== 'all' && s.domainId !== domainFilter.value) return false
    if (!q) return true
    return `${s.title} ${s.description} ${s.domainName}`.toLowerCase().includes(q)
  })
})
const canGenerate = computed(() => Boolean(selectedDomainId.value && selectedAgentId.value && prompt.value.trim() && !agentIssue.value))

function showToast(msg: string) {
  toast.value = msg
  window.setTimeout(() => { if (toast.value === msg) toast.value = '' }, 2600)
}

async function loadScenes() {
  loadingScenes.value = true
  try {
    scenes.value = (await listTwinScenes(domainFilter.value === 'all' ? undefined : domainFilter.value)) || []
  } catch (e: any) {
    showToast(e?.message || '加载场景失败')
  } finally {
    loadingScenes.value = false
  }
}

async function loadMeta() {
  loadingMeta.value = true
  try {
    const [ds, ag] = await Promise.all([
      listDomains().catch(() => []),
      listAgents().then((r: any) => r?.data || []).catch(() => []),
    ])
    domains.value = ds || []
    agents.value = ag || []
    if (!selectedDomainId.value && domains.value.length) selectedDomainId.value = domains.value[0].id
    if (!selectedAgentId.value && agents.value.length) {
      const preferred = agents.value.find((a: any) => a.config?.sandbox_config_id && a.config?.skills_selection_mode !== 'none')
      selectedAgentId.value = (preferred || agents.value[0]).id
      await onAgentChange()
    }
  } finally {
    loadingMeta.value = false
  }
}

async function onAgentChange() {
  selectedSkills.value = []
  skills.value = []
  agentIssue.value = ''
  const agent = selectedAgent.value
  if (!agent) return
  const cfg = agent.config || {}
  if (!cfg.sandbox_config_id) {
    agentIssue.value = '该智能体未配置沙箱，无法执行 Skill。请先在智能体编辑器中配置沙箱。'
    return
  }
  if (!cfg.skills_selection_mode || cfg.skills_selection_mode === 'none') {
    agentIssue.value = '该智能体未开启 Skills 选择（none/unset），无法按场景挂载 Skill。请在智能体编辑器中选择 all 或 selected。'
    return
  }
  loadingSkills.value = true
  try {
    const res: any = await listSkills(cfg.sandbox_config_id, { agentId: agent.id })
    const available = Boolean(res?.skills_available)
    const all: Array<{ name: string; description: string }> = res?.data || []
    if (!available) {
      agentIssue.value = '当前沙箱没有可执行的 Skill。请安装/启用 Skill 后重试。'
      skills.value = []
    } else if (cfg.skills_selection_mode === 'selected') {
      // Per-request skill_names is a pin, not an allowlist. Showing a skill the
      // agent did not select would let the user pick something the run ignores.
      const allowed = new Set<string>(Array.isArray(cfg.selected_skills) ? cfg.selected_skills : [])
      skills.value = all.filter((s) => allowed.has(s.name))
      selectedSkills.value = skills.value.map((s) => s.name)
      if (!skills.value.length) {
        agentIssue.value = '该智能体没有勾选任何 Skill。请先在智能体编辑器中启用 Skill。'
      }
    } else {
      skills.value = all
    }
  } catch (e: any) {
    agentIssue.value = e?.message || '加载 Skill 失败'
  } finally {
    loadingSkills.value = false
  }
}

function openCreator() {
  page.value = 'creator'
  genLogs.value = []
  genError.value = ''
  runId.value = ''
  sessionId.value = ''
  if (!selectedDomainId.value && domains.value.length) selectedDomainId.value = domains.value[0].id
}

function goLibrary() {
  page.value = 'library'
  currentScene.value = null
  previewHtml.value = ''
  previewVersion.value = null
  previewFull.value = false
  permissions.value = []
  tenantMembers.value = []
  shares.value = []
  shareTokens.value = {}
  schedules.value = []
  runs.value = []
  shareView.value = null
  shareToken.value = ''
  shareHtml.value = ''
  shareError.value = ''
  const u = new URL(window.location.href)
  if (u.searchParams.has('twinShare')) {
    u.searchParams.delete('twinShare')
    window.history.replaceState({}, '', u.toString())
  }
  loadScenes()
}

async function refreshAll() {
  if (page.value === 'share' && shareToken.value) {
    await loadShare(shareToken.value)
    return
  }
  await Promise.all([loadMeta(), loadScenes()])
  if (page.value === 'scene' && currentScene.value) await openScene(currentScene.value.id)
}

function log(text: string, tone = 'text-slate-400') {
  genLogs.value.push({ time: new Date().toLocaleTimeString(), text, tone })
  if (genLogs.value.length > 200) genLogs.value.shift()
}

function stopGeneration() {
  generationStopped.value = true
  stream.abort()
  if (runId.value) void cancelTwinRun(runId.value).catch(() => {})
  generating.value = false
  log('已请求停止生成', 'text-amber-300')
}

/** Poll a backend run until it is adopted, failed or cancelled. */
async function pollTwinRun(id: string): Promise<TwinVersionSummary> {
  const deadline = Date.now() + 10 * 60 * 1000
  let announced = false
  while (Date.now() < deadline) {
    await new Promise((resolve) => window.setTimeout(resolve, 2000))
    if (generationStopped.value || runId.value !== id) throw new Error('已停止后台生成')
    const run = await getTwinRun(id)
    if (run.status === 'adopted') {
      if (!run.version) throw new Error('任务已采纳但缺少版本信息')
      return run.version
    }
    if (run.status === 'failed') throw new Error(run.error || '后台生成失败')
    if (run.status === 'cancelled') throw new Error('后台生成已取消')
    if (!announced) {
      log('服务端 Agent 运行中…可以关闭页面，稍后回来刷新查看', 'text-cyan-300')
      announced = true
    }
  }
  throw new Error('后台生成超时（10 分钟）')
}

async function generate() {
  if (!canGenerate.value || generating.value) return
  const agent = selectedAgent.value
  if (!agent) return
  generating.value = true
  generationStopped.value = false
  runId.value = ''
  genError.value = ''
  genLogs.value = []
  const domainId = selectedDomainId.value
  const sceneTitle = title.value.trim() || `${domains.value.find((d) => d.id === domainId)?.name || '业务域'} · 智能孪生场景`
  const scenePrompt = prompt.value.trim()
  try {
    log('创建场景草稿…', 'text-slate-300')
    const scene = await createTwinScene({ domainId, title: sceneTitle, description: scenePrompt })
    log(`场景已创建：${scene.title}`, 'text-cyan-300')

    const compiledPrompt = buildTwinScenePrompt({
      sceneId: scene.id,
      sceneTitle,
      domainId,
      domainName: domains.value.find((d) => d.id === domainId)?.name || '业务域',
      skills: selectedSkills.value,
      userIntent: scenePrompt,
      mode: mode.value,
    })

    if (asyncMode.value) {
      const run = await startTwinRunAsync(scene.id, {
        agentId: agent.id,
        skills: selectedSkills.value,
        prompt: compiledPrompt,
        mode: mode.value,
      })
      runId.value = run.id
      log(`后台任务已创建：${run.id}`, 'text-cyan-300')
      log(`服务端执行中 · 挂载 Skills：${selectedSkills.value.length ? selectedSkills.value.join('、') : '未选择'}`, 'text-purple-300')
      const version = await pollTwinRun(run.id)
      log(`后台生成完成：v${version.versionNo}（${version.specPresent ? 'Spec 已校验' : '无 Spec 自定义 HTML'}）`, 'text-emerald-300')
      showToast(`场景已生成：v${version.versionNo}`)
      prompt.value = ''
      await openScene(scene.id)
      await loadVersionPreview(version)
      return
    }

    log('创建 WeKnora 生成会话…', 'text-slate-300')
    const sess: any = await createSessions({ title: `孪生生成 · ${sceneTitle}`, description: 'AI 数字孪生生成会话', kind: 'twin' })
    sessionId.value = sess?.data?.id || sess?.id
    if (!sessionId.value) throw new Error('创建会话失败')

    const run = await startTwinRun(scene.id, {
      sessionId: sessionId.value,
      agentId: agent.id,
      skills: selectedSkills.value,
      prompt: compiledPrompt,
      mode: mode.value,
    })
    runId.value = run.id
    log(`生成任务已创建：${run.id}`, 'text-cyan-300')
    log(`已编译 Scene Spec 契约 · 挂载 Skills：${selectedSkills.value.length ? selectedSkills.value.join('、') : '未选择'}`, 'text-purple-300')

    const result = await stream.run({
      sessionId: sessionId.value,
      agentId: agent.id,
      domainId,
      skillNames: selectedSkills.value,
      query: compiledPrompt,
      callbacks: {
        onAnswer: (delta) => {
          const text = delta.trim()
          if (text) log(text.slice(0, 160), 'text-slate-400')
        },
        onTool: (tool) => log(`工具调用：${tool}`, 'text-amber-300'),
      },
    })
    if (!result.messageId) throw new Error('生成结束但没有 message_id')
    const artifact = result.artifacts.find((a) => {
      const name = (a.file_name || '').toLowerCase()
      const type = (a.file_type || '').toLowerCase()
      return type === '.html' || type === '.htm' || name.endsWith('.html') || name.endsWith('.htm')
    }) || result.artifacts[0]
    if (!artifact) throw new Error('生成结束但没有找到 HTML 产物')

    log(`读取产物 ${artifact.file_name}…`, 'text-slate-300')
    const blob = await downloadArtifact(sessionId.value, result.messageId, artifact.index)
    const html = await blob.text()
    log('服务端校验产物 hash 与 Scene Spec…', 'text-cyan-300')
    const version = await adoptTwinArtifact(run.id, {
      sessionId: sessionId.value,
      messageId: result.messageId,
      artifactIndex: artifact.index,
      html,
      agentName: agent.name,
      modelId: agent.config?.model_id,
      usage: result.usage,
    })
    log(`版本 v${version.versionNo} 已入库（${version.specPresent ? 'Spec 已校验' : '无 Spec 自定义 HTML'}）`, 'text-emerald-300')
    showToast(`场景已生成：v${version.versionNo}`)
    prompt.value = ''
    await openScene(scene.id)
    await loadVersionPreview(version)
  } catch (e: any) {
    if (generationStopped.value) {
      log('生成已停止', 'text-amber-300')
      return
    }
    const msg = e?.message || String(e)
    genError.value = msg
    log(msg, 'text-red-300')
    if (runId.value) void failTwinRun(runId.value, msg).catch(() => {})
  } finally {
    generating.value = false
  }
}

async function openScene(id: string) {
  try {
    const detail = await getTwinScene(id)
    currentScene.value = detail
    page.value = 'scene'
    previewFull.value = false
    reviewComment.value = ''
    void loadSceneACL(detail)
    void loadShares(detail)
    void loadSchedules(detail)
    void loadRuns(detail)
    const v = detail.currentVersion || detail.versions?.[0]
    if (v) await loadVersionPreview(v)
    else {
      previewVersion.value = null
      previewHtml.value = ''
    }
  } catch (e: any) {
    showToast(e?.message || '打开场景失败')
  }
}

async function loadVersionPreview(v: TwinVersionSummary) {
  previewVersion.value = v
  previewLoading.value = true
  scopeLoading.value = true
  previewHtml.value = ''
  scope.value = null
  try {
    const [html, sc] = await Promise.all([
      getTwinVersionHTML(v.id),
      getTwinVersionScope(v.id).catch(() => null),
    ])
    previewHtml.value = html
    scope.value = sc
  } catch (e: any) {
    showToast(e?.message || '预览失败')
  } finally {
    previewLoading.value = false
    scopeLoading.value = false
  }
}

async function loadSceneACL(detail: TwinSceneDetail) {
  permissions.value = []
  tenantMembers.value = []
  if (!detail.canReview || detail.visibility !== 'scene_acl') return
  aclLoading.value = true
  try {
    permissions.value = await listTwinScenePermissions(detail.id)
    const tid = auth.currentTenantId
    if (tid) tenantMembers.value = await fetchAllTenantMembers(Number(tid))
  } catch {
    permissions.value = []
  } finally {
    aclLoading.value = false
  }
}

function onVisibilitySelect(e: Event) {
  const v = (e.target as HTMLSelectElement).value as 'domain_grant' | 'scene_acl' | 'private'
  void changeVisibility(v)
}

async function changeVisibility(visibility: 'domain_grant' | 'scene_acl' | 'private') {
  if (!currentScene.value || visibilitySaving.value) return
  visibilitySaving.value = true
  try {
    await setTwinSceneVisibility(currentScene.value.id, visibility)
    showToast('访问范围已更新')
    await reloadScene()
  } catch (e: any) {
    showToast(e?.message || '更新访问范围失败')
  } finally {
    visibilitySaving.value = false
  }
}

async function addPermission() {
  if (!currentScene.value || !newMemberId.value) return
  const member = tenantMembers.value.find((m) => m.user_id === newMemberId.value)
  if (!member) return
  try {
    await grantTwinScenePermission(currentScene.value.id, {
      subjectId: member.user_id,
      subjectName: member.username || member.email || member.user_id,
      role: newMemberRole.value,
    })
    newMemberId.value = ''
    showToast('已添加场景成员')
    await loadSceneACL(currentScene.value)
  } catch (e: any) {
    showToast(e?.message || '添加成员失败')
  }
}

async function removePermission(p: TwinScenePermission) {
  if (!currentScene.value) return
  try {
    await revokeTwinScenePermission(currentScene.value.id, p.id)
    showToast('已移除成员')
    await loadSceneACL(currentScene.value)
  } catch (e: any) {
    showToast(e?.message || '移除成员失败')
  }
}

async function reloadScene() {
  if (!currentScene.value) return
  const keep = previewVersion.value?.id
  await openScene(currentScene.value.id)
  const v = currentScene.value?.versions?.find((x) => x.id === keep)
  if (v) await loadVersionPreview(v)
}

// ---- 分享链接 ----

function shareUrl(token: string) {
  const u = new URL(window.location.href)
  u.search = ''
  u.searchParams.set('twinShare', token)
  return u.toString()
}

async function copyText(text: string) {
  try {
    await navigator.clipboard.writeText(text)
  } catch {
    const ta = document.createElement('textarea')
    ta.value = text
    ta.style.position = 'fixed'
    ta.style.opacity = '0'
    document.body.appendChild(ta)
    ta.select()
    document.execCommand('copy')
    document.body.removeChild(ta)
  }
}

async function loadShares(detail: TwinSceneDetail) {
  shares.value = []
  if (!detail.canEdit) return
  sharesLoading.value = true
  try {
    shares.value = (await listTwinSceneShares(detail.id)) || []
  } catch {
    shares.value = []
  } finally {
    sharesLoading.value = false
  }
}

async function createShare() {
  if (!currentScene.value || shareCreating.value) return
  shareCreating.value = true
  try {
    const created = await createTwinSceneShare(currentScene.value.id, { expiresInHours: shareExpiryHours.value })
    shareTokens.value[created.id] = created.token
    shares.value = [created, ...shares.value]
    showToast('分享链接已创建')
    try {
      await copyText(shareUrl(created.token))
      showToast('分享链接已复制，令牌只显示一次')
    } catch { /* 复制失败时用户仍可在当前会话查看/再次复制 */ }
  } catch (e: any) {
    showToast(e?.message || '创建分享链接失败')
  } finally {
    shareCreating.value = false
  }
}

async function copyShare(s: TwinSceneShare) {
  const token = shareTokens.value[s.id]
  if (!token) {
    showToast('令牌只在创建时返回一次，请撤销后重新创建链接')
    return
  }
  await copyText(shareUrl(token))
  showToast('分享链接已复制')
}

async function revokeShare(s: TwinSceneShare) {
  if (!currentScene.value) return
  if (!window.confirm(`撤销分享链接 ${s.tokenPrefix}…？撤销后立即失效。`)) return
  try {
    await revokeTwinSceneShare(s.id)
    delete shareTokens.value[s.id]
    shares.value = shares.value.map((x) => (x.id === s.id ? { ...x, status: 'revoked', revokedAt: new Date().toISOString() } : x))
    showToast('分享链接已撤销')
  } catch (e: any) {
    showToast(e?.message || '撤销失败')
  }
}

async function loadShare(token: string) {
  shareToken.value = token
  shareLoading.value = true
  shareError.value = ''
  shareView.value = null
  shareHtml.value = ''
  page.value = 'share'
  try {
    const meta = await openTwinShare(token)
    shareView.value = meta
    shareHtml.value = await getTwinShareHTML(token)
  } catch (e: any) {
    shareError.value = e?.message || '分享链接不可用'
  } finally {
    shareLoading.value = false
  }
}

async function refreshShare() {
  if (shareToken.value) await loadShare(shareToken.value)
}

function closeShare() {
  goLibrary()
  void loadMeta()
}

// ---- 数据刷新计划 ----

async function loadSchedules(detail: TwinSceneDetail) {
  schedules.value = []
  if (!detail.canEdit) return
  schedulesLoading.value = true
  try {
    schedules.value = (await listTwinSchedules(detail.id)) || []
  } catch {
    schedules.value = []
  } finally {
    schedulesLoading.value = false
  }
}

async function loadRuns(detail: TwinSceneDetail) {
  runs.value = []
  runsLoading.value = true
  try {
    runs.value = (await listTwinRuns(detail.id)) || []
  } catch {
    runs.value = []
  } finally {
    runsLoading.value = false
  }
}

function openRunVersion(run: TwinGenerationRun) {
  if (!run.version) return
  const v = currentScene.value?.versions?.find((x) => x.id === run.version?.id) || run.version
  void loadVersionPreview(v)
}

function replaceSchedule(updated: TwinSceneSchedule) {
  schedules.value = schedules.value.map((s) => (s.id === updated.id ? updated : s))
}

async function addSchedule() {
  if (!currentScene.value || scheduleBusy.value) return
  scheduleBusy.value = true
  try {
    const created = await createTwinSchedule(currentScene.value.id, { cron: newCron.value.trim() })
    schedules.value = [...schedules.value, created]
    showToast('刷新计划已创建')
  } catch (e: any) {
    showToast(e?.message || '创建刷新计划失败')
  } finally {
    scheduleBusy.value = false
  }
}

async function toggleSchedule(s: TwinSceneSchedule) {
  if (scheduleBusy.value) return
  scheduleBusy.value = true
  try {
    replaceSchedule(await updateTwinSchedule(s.id, { enabled: !s.enabled }))
  } catch (e: any) {
    showToast(e?.message || '更新刷新计划失败')
  } finally {
    scheduleBusy.value = false
  }
}

async function runSchedule(s: TwinSceneSchedule) {
  if (scheduleBusy.value) return
  scheduleBusy.value = true
  try {
    replaceSchedule(await runTwinScheduleNow(s.id))
    showToast('数据检查已完成')
  } catch (e: any) {
    showToast(e?.message || '执行检查失败')
  } finally {
    scheduleBusy.value = false
  }
}

async function removeSchedule(s: TwinSceneSchedule) {
  if (scheduleBusy.value) return
  if (!window.confirm(`删除刷新计划 ${s.cron}？`)) return
  scheduleBusy.value = true
  try {
    await deleteTwinSchedule(s.id)
    schedules.value = schedules.value.filter((x) => x.id !== s.id)
    showToast('刷新计划已删除')
  } catch (e: any) {
    showToast(e?.message || '删除失败')
  } finally {
    scheduleBusy.value = false
  }
}

async function submitReview(v: TwinVersionSummary) {
  try {
    await submitTwinVersion(v.id)
    showToast('已提交评审')
    await reloadScene()
  } catch (e: any) { showToast(e?.message || '提交失败') }
}

async function approveVersion(v: TwinVersionSummary) {
  try {
    await approveTwinVersion(v.id, reviewComment.value)
    showToast('评审已通过')
    await reloadScene()
  } catch (e: any) { showToast(e?.message || '通过失败') }
}

async function rejectVersion(v: TwinVersionSummary) {
  try {
    await rejectTwinVersion(v.id, reviewComment.value)
    showToast('已驳回')
    await reloadScene()
  } catch (e: any) { showToast(e?.message || '驳回失败') }
}

async function publishVersion(v: TwinVersionSummary) {
  try {
    await publishTwinVersion(v.id)
    showToast('已发布')
    await reloadScene()
  } catch (e: any) { showToast(e?.message || '发布失败') }
}

async function rollbackVersion(v: TwinVersionSummary) {
  if (!currentScene.value) return
  try {
    await rollbackTwinScene(currentScene.value.id, v.id)
    showToast(`已回滚到 v${v.versionNo}`)
    await reloadScene()
  } catch (e: any) { showToast(e?.message || '回滚失败') }
}

async function removeScene(sc: TwinSceneSummary) {
  if (!window.confirm(`删除场景「${sc.title}」及其全部版本？此操作不可恢复。`)) return
  try {
    await deleteTwinScene(sc.id)
    showToast('场景已删除')
    if (currentScene.value?.id === sc.id) goLibrary()
    await loadScenes()
  } catch (e: any) { showToast(e?.message || '删除失败') }
}

function syncFullscreen() {
  if (document.fullscreenElement) {
    pseudoFull.value = false
    previewFull.value = true
  } else {
    previewFull.value = pseudoFull.value
  }
}

async function toggleFullscreen() {
  if (document.fullscreenElement) {
    await document.exitFullscreen().catch(() => {})
    return
  }
  if (pseudoFull.value) {
    pseudoFull.value = false
    previewFull.value = false
    return
  }
  const el = previewWrap.value
  if (el?.requestFullscreen) {
    try {
      await el.requestFullscreen()
      previewFull.value = true
      return
    } catch {
      // Fall back to an in-app overlay when the browser refuses the API
      // (embedded webviews, permissions policy, etc.).
    }
  }
  pseudoFull.value = true
  previewFull.value = true
}

function downloadPreview() {
  if (!previewHtml.value || !previewVersion.value) return
  const blob = new Blob([previewHtml.value], { type: 'text/html;charset=utf-8' })
  const a = document.createElement('a')
  a.href = URL.createObjectURL(blob)
  a.download = `twin-${currentScene.value?.id || 'scene'}-v${previewVersion.value.versionNo}.html`
  a.click()
  URL.revokeObjectURL(a.href)
}

function sceneStatusLabel(s?: string) {
  return ({ draft: '草稿', in_review: '评审中', approved: '已通过', published: '已发布', archived: '已归档' } as Record<string, string>)[s || ''] || s || '—'
}

function sceneStatusClass(s?: string) {
  return ({
    draft: 'bg-amber-950 text-amber-300 border-amber-500/40',
    in_review: 'bg-blue-950 text-blue-300 border-blue-500/40',
    approved: 'bg-cyan-950 text-cyan-300 border-cyan-500/40',
    published: 'bg-emerald-950 text-emerald-300 border-emerald-500/40',
    archived: 'bg-slate-800 text-slate-400 border-slate-600',
  } as Record<string, string>)[s || ''] || 'bg-slate-800 text-slate-400 border-slate-600'
}

function versionStatusLabel(s?: string) {
  return ({ candidate: '候选', in_review: '评审中', approved: '已通过', published: '已发布', rejected: '已驳回', superseded: '已替代' } as Record<string, string>)[s || ''] || s || '—'
}

function versionStatusClass(s?: string) {
  return ({
    candidate: 'bg-amber-950 text-amber-300 border-amber-500/40',
    in_review: 'bg-blue-950 text-blue-300 border-blue-500/40',
    approved: 'bg-cyan-950 text-cyan-300 border-cyan-500/40',
    published: 'bg-emerald-950 text-emerald-300 border-emerald-500/40',
    rejected: 'bg-rose-950 text-rose-300 border-rose-500/40',
    superseded: 'bg-slate-800 text-slate-400 border-slate-600',
  } as Record<string, string>)[s || ''] || 'bg-slate-800 text-slate-400 border-slate-600'
}

function visibilityLabel(v?: string) {
  return ({ domain_grant: '域内可见', scene_acl: '指定成员', private: '仅创建者/管理员' } as Record<string, string>)[v || ''] || v || '—'
}

function aclRoleLabel(r?: string) {
  return ({ viewer: '查看者', editor: '编辑者' } as Record<string, string>)[r || ''] || r || '—'
}

function shareStatusLabel(s?: string) {
  return ({ active: '有效', expired: '已过期', revoked: '已撤销' } as Record<string, string>)[s || ''] || s || '—'
}

function shareStatusClass(s?: string) {
  return ({
    active: 'bg-emerald-950 text-emerald-300 border-emerald-500/40',
    expired: 'bg-amber-950 text-amber-300 border-amber-500/40',
    revoked: 'bg-slate-800 text-slate-400 border-slate-600',
  } as Record<string, string>)[s || ''] || 'bg-slate-800 text-slate-400 border-slate-600'
}

function scheduleStatusLabel(s?: string) {
  return ({ never: '未运行', ok: '正常', error: '失败', skipped: '跳过' } as Record<string, string>)[s || ''] || s || '—'
}

function scheduleStatusClass(s?: string) {
  return ({
    never: 'bg-slate-800 text-slate-400 border-slate-600',
    ok: 'bg-emerald-950 text-emerald-300 border-emerald-500/40',
    error: 'bg-rose-950 text-rose-300 border-rose-500/40',
    skipped: 'bg-amber-950 text-amber-300 border-amber-500/40',
  } as Record<string, string>)[s || ''] || 'bg-slate-800 text-slate-400 border-slate-600'
}

function runStatusLabel(s?: string) {
  return ({ running: '运行中', adopted: '已采纳', failed: '失败', cancelled: '已取消' } as Record<string, string>)[s || ''] || s || '—'
}

function runStatusClass(s?: string) {
  return ({
    running: 'bg-blue-950 text-blue-300 border-blue-500/40',
    adopted: 'bg-emerald-950 text-emerald-300 border-emerald-500/40',
    failed: 'bg-rose-950 text-rose-300 border-rose-500/40',
    cancelled: 'bg-slate-800 text-slate-400 border-slate-600',
  } as Record<string, string>)[s || ''] || 'bg-slate-800 text-slate-400 border-slate-600'
}

function memberLabel(m: TenantMember) {
  return m.username || m.email || m.user_id
}

function permissionLabel(p: TwinScenePermission) {
  return p.subjectName || p.subjectId
}

function viewModeLabel(m?: string) {
  return ({ domain_grant: '域授权', scene_acl: '场景 ACL', public_link: '公开链接' } as Record<string, string>)[m || ''] || m || '—'
}

function roleLabel(r?: string) {
  return ({ admin: '管理员', owner: '域负责人', editor: '域编辑', viewer: '域查看者' } as Record<string, string>)[r || ''] || r || '未授权'
}

function sectionTypeLabel(t?: string) {
  return ({
    'kpi-grid': 'KPI',
    'status-board': '状态板',
    'relation-topology': '拓扑',
    'alarm-list': '告警',
    'instance-table': '明细表',
    'trend-chart': '趋势',
    'distribution-chart': '分布',
    'text-note': '说明',
    'custom-html': '自定义',
  } as Record<string, string>)[t || ''] || t || '区块'
}

function bindingLabel(b: TwinScopeView['bindings'][number]) {
  const parts: string[] = []
  if (b.metric) parts.push(b.window ? `${b.metric} · ${b.window}` : b.metric)
  if (b.object) parts.push(b.object)
  if (b.statusAttr) parts.push(`状态:${b.statusAttr}`)
  if (b.attributes?.length) parts.push(b.attributes.slice(0, 3).join('/'))
  if (b.relations?.length) parts.push(`关系:${b.relations.join('/')}`)
  return parts.join(' · ') || b.kind
}

function timeAgo(iso?: string) {
  if (!iso) return '—'
  const t = new Date(iso).getTime()
  if (!Number.isFinite(t)) return '—'
  const diff = Math.max(0, Date.now() - t)
  if (diff < 60_000) return `${Math.floor(diff / 1000)}s 前`
  if (diff < 3_600_000) return `${Math.floor(diff / 60_000)}m 前`
  if (diff < 86_400_000) return `${Math.floor(diff / 3_600_000)}h 前`
  return `${Math.floor(diff / 86_400_000)}d 前`
}

function formatTime(iso?: string) {
  if (!iso) return '—'
  const d = new Date(iso)
  return Number.isFinite(d.getTime()) ? d.toLocaleString() : '—'
}

onMounted(async () => {
  document.addEventListener('fullscreenchange', syncFullscreen)

  const token = new URLSearchParams(window.location.search).get('twinShare')
  if (token) {
    await loadShare(token)
    return
  }
  await loadMeta()
  await loadScenes()
})

onBeforeUnmount(() => {
  document.removeEventListener('fullscreenchange', syncFullscreen)
  if (document.fullscreenElement === previewWrap.value) {
    void document.exitFullscreen().catch(() => {})
  }
})
</script>

<style scoped>
.twin-toast-enter-active,
.twin-toast-leave-active { transition: all 0.2s ease; }
.twin-toast-enter-from,
.twin-toast-leave-to { opacity: 0; transform: translate(-50%, -8px); }

/* 预览全屏：原生 Fullscreen API 为主，内嵌 webview 拒绝时退化为覆盖层。 */
.twin-preview.is-full {
  position: fixed;
  inset: 0;
  z-index: 999;
  width: 100vw;
  height: 100vh;
  padding: 0;
  background: var(--ait-surface);
}
.twin-preview.is-full::backdrop { background: var(--ait-surface); }
</style>