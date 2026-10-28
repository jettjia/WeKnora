<template>
  <div class="ait-root h-full min-h-0 flex flex-col bg-[#060a14] text-slate-100 overflow-hidden select-none text-xs">
    <!-- Toast -->
    <transition name="ait-toast">
      <div v-if="toast" class="fixed top-14 left-1/2 -translate-x-1/2 z-[80] bg-gradient-to-r from-cyan-600 via-blue-600 to-indigo-600 text-white px-4 py-2 rounded-lg shadow-2xl flex items-center gap-2 text-xs border border-cyan-300/40 font-medium">
        <Sparkles class="w-4 h-4 text-cyan-100 animate-pulse" />{{ toast }}
      </div>
    </transition>

    <!-- 顶部 -->
    <header class="h-12 shrink-0 border-b border-slate-800 bg-[#080d1b] px-4 flex items-center justify-between z-20">
      <div class="flex items-center gap-3">
        <div class="w-7 h-7 rounded-lg bg-gradient-to-tr from-cyan-500 via-blue-600 to-indigo-600 flex items-center justify-center text-white shadow-[0_0_15px_rgba(6,182,212,0.6)]">
          <Sparkles class="w-4 h-4 text-cyan-100" />
        </div>
        <div class="flex items-center gap-2">
          <span class="font-bold text-slate-100 text-xs tracking-wide">AI 数字孪生</span>
          <span class="text-[10px] text-cyan-400 font-mono">AI TWIN STUDIO</span>
        </div>
        <div class="h-4 w-px bg-slate-700" />
        <div class="flex items-center bg-slate-900 border border-slate-700/80 rounded-lg p-0.5 text-xs">
          <button class="px-3 py-1 rounded-md transition font-medium flex items-center gap-1.5"
            :class="view === 'library' ? 'bg-slate-800 text-white shadow' : 'text-slate-400 hover:text-slate-200'"
            @click="view = 'library'">
            <List class="w-3.5 h-3.5" />场景库
          </button>
          <button class="px-3 py-1 rounded-md transition font-medium flex items-center gap-1.5"
            :class="view === 'creator' ? 'bg-slate-800 text-white shadow' : 'text-slate-400 hover:text-slate-200'"
            @click="openCreator">
            <Plus class="w-3.5 h-3.5" />新建场景
          </button>
        </div>
      </div>
      <div class="flex items-center gap-2">
        <button class="flex items-center gap-1.5 px-3 py-1.5 rounded-lg bg-slate-800 hover:bg-slate-700 text-slate-200 border border-slate-700 text-xs transition font-medium"
          title="刷新场景库" @click="loadScenes">
          <RefreshCw class="w-3.5 h-3.5 text-cyan-400" :class="{ 'animate-spin': loadingScenes }" />刷新
        </button>
        <button class="flex items-center gap-1.5 px-3 py-1.5 rounded-lg bg-gradient-to-r from-blue-600 to-cyan-600 hover:from-blue-500 hover:to-cyan-500 text-white font-semibold text-xs transition shadow-md shadow-cyan-900/30 border border-cyan-400/40"
          @click="openCreator">
          <Plus class="w-3.5 h-3.5 text-cyan-100" />新建场景
        </button>
      </div>
    </header>

    <!-- 场景库 -->
    <div v-if="view === 'library'" class="flex-1 flex flex-col p-6 overflow-y-auto bg-[#050813]">
      <div class="flex items-center justify-between pb-4 border-b border-slate-800 mb-6">
        <div>
          <h2 class="text-base font-bold text-slate-100 tracking-wide flex items-center gap-2">
            <FolderOpen class="w-4 h-4 text-cyan-400" />已入库数字孪生场景
          </h2>
          <p class="text-xs text-slate-400 mt-1">
            场景 = 已发布业务域的真实数据快照 + 声明式 Scene Spec;产物为自包含 HTML 大屏,支持全屏沉浸与本地导出。
          </p>
        </div>
        <div class="flex items-center gap-3">
          <div class="flex items-center gap-1.5 text-xs text-slate-400">
            <span>业务域:</span>
            <select v-model="domainFilter" class="bg-slate-900 border border-slate-700 rounded-lg px-2.5 py-1 text-slate-200 focus:outline-none focus:border-cyan-400 text-xs cursor-pointer">
              <option value="all">全部</option>
              <option v-for="d in domains" :key="d.id" :value="d.id">{{ d.name }}</option>
            </select>
          </div>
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

      <div v-else-if="filteredScenes.length" class="grid grid-cols-1 md:grid-cols-2 lg:grid-cols-3 gap-5">
        <div v-for="sc in filteredScenes" :key="sc.id"
          class="group bg-[#090f23] hover:bg-[#0c1430] border border-slate-800 hover:border-cyan-500/70 rounded-2xl p-4 flex flex-col justify-between cursor-pointer transition-all duration-200 shadow-xl hover:shadow-[0_0_25px_rgba(6,182,212,0.25)] relative overflow-hidden"
          @click="openScene(sc)">
          <div>
            <div class="flex items-center justify-between mb-2.5">
              <span class="text-[10px] px-2 py-0.5 rounded-full font-medium bg-cyan-950 text-cyan-300 border border-cyan-500/40">
                {{ sc.domainName }}
              </span>
              <div class="flex items-center gap-1.5">
                <span class="w-2 h-2 rounded-full" :class="sc.status === 'published' ? 'bg-emerald-400 animate-pulse' : 'bg-amber-400'" />
                <span class="text-[10px] font-mono" :class="sc.status === 'published' ? 'text-emerald-400' : 'text-amber-400'">
                  {{ sc.status === 'published' ? '运行中' : '草稿' }}
                </span>
              </div>
            </div>
            <h3 class="text-sm font-bold text-slate-100 mb-1 leading-snug group-hover:text-cyan-200 transition">{{ sc.title }}</h3>
            <p class="text-[11px] text-slate-400 line-clamp-2 mb-3 leading-relaxed">{{ sc.description || sc.prompt }}</p>

            <div class="grid grid-cols-4 gap-2 mb-3">
              <div class="bg-slate-900/70 rounded-lg p-2 border border-slate-800/80">
                <span class="text-[9px] text-slate-500 block">实体</span>
                <b class="text-cyan-300 font-mono text-xs">{{ sc.stats?.entities ?? 0 }}</b>
              </div>
              <div class="bg-slate-900/70 rounded-lg p-2 border border-slate-800/80">
                <span class="text-[9px] text-slate-500 block">告警</span>
                <b class="font-mono text-xs" :class="sc.stats?.alarms ? 'text-rose-400' : 'text-emerald-400'">{{ sc.stats?.alarms ?? 0 }}</b>
              </div>
              <div class="bg-slate-900/70 rounded-lg p-2 border border-slate-800/80">
                <span class="text-[9px] text-slate-500 block">健康度</span>
                <b class="text-emerald-300 font-mono text-xs">{{ sc.stats?.health ?? 100 }}%</b>
              </div>
              <div class="bg-slate-900/70 rounded-lg p-2 border border-slate-800/80">
                <span class="text-[9px] text-slate-500 block">关系</span>
                <b class="text-purple-300 font-mono text-xs">{{ sc.stats?.relations ?? 0 }}</b>
              </div>
            </div>

            <div class="flex flex-wrap gap-1 mb-3 min-h-[20px]">
              <span v-for="s in (sc.skills || []).slice(0, 3)" :key="s"
                class="text-[9px] px-1.5 py-0.5 rounded bg-purple-950/60 text-purple-300 border border-purple-500/30">
                {{ skillNameOf(s) }}
              </span>
              <span v-if="(sc.skills || []).length > 3" class="text-[9px] text-slate-500 px-1">+{{ sc.skills.length - 3 }}</span>
            </div>
          </div>

          <div class="flex items-center justify-between pt-2.5 border-t border-slate-800/80">
            <button class="px-3 py-1.5 rounded-lg bg-gradient-to-r from-blue-600 to-cyan-600 hover:from-blue-500 hover:to-cyan-500 text-white font-semibold text-[11px] transition shadow-md"
              @click.stop="openScene(sc)">
              查看大屏
            </button>
            <div class="flex items-center gap-1.5">
              <button v-if="sc.status !== 'published'" class="p-1.5 rounded-lg bg-slate-800 hover:bg-emerald-950 text-slate-400 hover:text-emerald-300 transition"
                title="发布场景" @click.stop="onPublish(sc)">
                <ShieldCheck class="w-3.5 h-3.5" />
              </button>
              <button class="p-1.5 rounded-lg bg-slate-800 hover:bg-slate-700 text-slate-300 hover:text-white transition"
                title="新窗口打开" @click.stop="openInNewTab(sc)">
                <ExternalLink class="w-3.5 h-3.5" />
              </button>
              <button class="p-1.5 rounded-lg bg-slate-800 hover:bg-slate-700 text-slate-300 hover:text-white transition"
                title="下载独立 HTML 文件" @click.stop="downloadHtml(sc)">
                <Download class="w-3.5 h-3.5" />
              </button>
              <t-popconfirm content="删除该场景?此操作不可恢复" @confirm="onDelete(sc)">
                <button class="p-1.5 rounded-lg bg-slate-800 hover:bg-red-950 text-slate-400 hover:text-red-300 transition"
                  title="删除场景" @click.stop>
                  <Trash2 class="w-3.5 h-3.5" />
                </button>
              </t-popconfirm>
            </div>
          </div>
        </div>
      </div>

      <div v-else class="flex-1 flex flex-col items-center justify-center text-slate-500 py-16">
        <FolderOpen class="w-12 h-12 stroke-[1.2] mb-3 text-slate-600" />
        <p class="text-sm">暂未检索到符合条件的已入库场景</p>
        <button class="mt-3 px-4 py-2 rounded-lg bg-blue-600 text-white text-xs font-semibold hover:bg-blue-500 transition" @click="openCreator">
          立即构建一个新孪生场景
        </button>
      </div>
    </div>

    <!-- 创建器 -->
    <div v-else class="flex-1 flex overflow-hidden">
      <!-- 左:Step1 业务域 + Step2 Skills -->
      <aside class="w-[430px] border-r border-slate-800 bg-[#070b18] flex flex-col overflow-y-auto p-4 space-y-4 shrink-0 select-text">
        <div class="bg-[#090f23] border border-cyan-500/30 rounded-2xl p-4 shadow-xl">
          <div class="flex items-center justify-between pb-2.5 mb-3 border-b border-slate-800">
            <div class="flex items-center gap-2">
              <span class="w-5 h-5 rounded-full bg-cyan-600 text-white font-bold text-xs flex items-center justify-center">1</span>
              <h3 class="font-bold text-slate-100 text-xs">选择已有 Ontology 建模业务域</h3>
            </div>
            <span class="text-[10px] text-cyan-400 font-mono">{{ domains.length }} 个配置库</span>
          </div>
          <div class="space-y-2">
            <div v-for="d in domains" :key="d.id" @click="pickDomain(d)"
              class="p-3 rounded-xl border cursor-pointer transition-all"
              :class="d.id === selectedDomainId
                ? 'bg-blue-900/30 border-cyan-400 shadow-[0_0_15px_rgba(6,182,212,0.25)]'
                : 'bg-slate-900/70 border-slate-800 hover:border-slate-700 hover:bg-slate-900'">
              <div class="flex items-center justify-between mb-1">
                <span class="font-bold text-xs text-slate-100">{{ d.name }}</span>
                <CheckCircle2 v-if="d.id === selectedDomainId" class="w-4 h-4 text-cyan-400" />
              </div>
              <p class="text-[11px] text-slate-400 line-clamp-2 mb-2 leading-relaxed">{{ d.description || '已发布的业务本体域' }}</p>
              <div class="flex items-center justify-between text-[10px] text-slate-500 font-mono border-t border-slate-800/80 pt-1.5">
                <span>对象: {{ d.stats?.objects ?? 0 }}</span>
                <span>关系: {{ d.stats?.relations ?? 0 }}</span>
                <span class="text-cyan-400">{{ d.status === 'active' ? '交付中' : '草稿' }}</span>
              </div>
              <div v-if="keyEntities[d.id]?.length" class="text-[9px] text-cyan-300/80 font-mono mt-1.5 truncate">
                {{ keyEntities[d.id].join(' · ') }}
              </div>
            </div>
            <div v-if="!domains.length && !loadingDomains" class="text-[11px] text-slate-500 p-2">
              暂无已发布业务域 —— 先到「本体建模」完成对象发布。
            </div>
          </div>
        </div>

        <div class="bg-[#090f23] border border-slate-800 rounded-2xl p-4 shadow-xl">
          <div class="flex items-center justify-between pb-2.5 mb-3 border-b border-slate-800">
            <div class="flex items-center gap-2">
              <span class="w-5 h-5 rounded-full bg-purple-600 text-white font-bold text-xs flex items-center justify-center">2</span>
              <h3 class="font-bold text-slate-100 text-xs">从 Skill 列表中挑选原子能力 ({{ selectedSkillIds.length }})</h3>
            </div>
            <button class="text-[10px] text-purple-300 hover:text-white underline font-mono" @click="selectRecommended">智能勾选推荐</button>
          </div>
          <div class="space-y-2">
            <div v-for="sk in skills" :key="sk.id" @click="toggleSkill(sk.id)"
              class="p-2.5 rounded-xl border cursor-pointer transition flex items-start gap-2.5"
              :class="selectedSkillIds.includes(sk.id)
                ? 'bg-purple-950/40 border-purple-500/60 text-purple-100'
                : 'bg-slate-900/60 border-slate-800 text-slate-400 hover:border-slate-700'">
              <div class="mt-0.5 shrink-0">
                <CheckSquare v-if="selectedSkillIds.includes(sk.id)" class="w-4 h-4 text-purple-400" />
                <Square v-else class="w-4 h-4 text-slate-600" />
              </div>
              <div class="flex-1 min-w-0">
                <div class="flex items-center justify-between mb-0.5">
                  <span class="font-semibold text-xs text-slate-100">{{ sk.name }}</span>
                  <span v-if="isRecommended(sk)" class="text-[9px] px-1 rounded bg-purple-900/80 text-purple-300 border border-purple-500/30">匹配推荐</span>
                </div>
                <p class="text-[10px] text-slate-400 leading-tight">{{ sk.description }}</p>
              </div>
            </div>
            <div v-if="!skills.length" class="text-[11px] text-slate-500 p-2">Skill 目录加载中…</div>
          </div>
        </div>
      </aside>

      <!-- 右:Step3 提示词 + 生成 -->
      <main class="flex-1 flex flex-col bg-[#050812] p-5 overflow-y-auto space-y-4">
        <div class="bg-[#090f23] border border-slate-800 rounded-2xl p-4 flex items-center justify-between shadow-xl">
          <div>
            <div class="flex items-center gap-2">
              <span class="w-5 h-5 rounded-full bg-blue-600 text-white font-bold text-xs flex items-center justify-center">3</span>
              <h2 class="font-bold text-slate-100 text-sm">与 Agent 对话，编排合成独立 HTML 数字孪生大屏</h2>
            </div>
            <p class="text-xs text-slate-400 mt-1">
              当前已绑定业务域: <span class="text-cyan-400">{{ selectedDomain?.name || '—' }}</span> ·
              已选择 <span class="text-purple-300">{{ selectedSkillIds.length }} 个 Skills</span>。
              合成产物为标准自包含 HTML 大屏,生成后自动入库到场景列表。
            </p>
          </div>
          <div class="text-right text-[11px] font-mono text-slate-400">
            <span>产物规格: Standalone HTML 5</span>
            <span class="block text-emerald-400">真实实体快照 · 掩码渲染</span>
          </div>
        </div>

        <div class="bg-[#090f23] border border-blue-500/30 rounded-2xl p-4 shadow-xl space-y-3">
          <label class="block text-xs font-semibold text-slate-200">描述您的数字孪生场景需求与呈现重点:</label>
          <textarea v-model="prompt" rows="4" placeholder="例如:请基于选中的业务域实体,生成一个全域监控孪生大屏,把告警严重的实体标红,同时展示关系拓扑与关键指标..."
            class="w-full bg-slate-900 border border-slate-700 rounded-xl p-3 text-xs text-slate-100 focus:outline-none focus:border-cyan-400 placeholder-slate-500 resize-none" />
          <div>
            <span class="text-[10px] text-slate-400 block mb-1.5 font-medium">快捷灵感需求建议:</span>
            <div class="grid grid-cols-2 gap-2">
              <button v-for="(tip, i) in inspirations" :key="i" @click="prompt = tip"
                class="p-2 rounded-lg bg-slate-900/80 hover:bg-slate-800 border border-slate-800 text-left text-[11px] text-slate-300 transition truncate">
                💡 {{ tip }}
              </button>
            </div>
          </div>
          <div class="flex items-center justify-between pt-2 border-t border-slate-800">
            <span class="text-[11px] text-slate-400">点击后 Agent 将执行意图拆解与 Skill 合成,生成独立大屏并自动持久化</span>
            <button class="px-5 py-2 rounded-xl text-xs font-semibold flex items-center gap-2 transition"
              :class="synthesizing || !prompt.trim() || !selectedDomainId
                ? 'bg-slate-800 text-slate-500 cursor-not-allowed'
                : 'bg-gradient-to-r from-blue-600 via-cyan-600 to-indigo-600 hover:from-blue-500 hover:to-cyan-500 text-white shadow-lg shadow-cyan-900/40 active:scale-95'"
              :disabled="synthesizing || !prompt.trim() || !selectedDomainId" @click="generate">
              <RefreshCw v-if="synthesizing" class="w-4 h-4 animate-spin text-cyan-200" />
              <Sparkles v-else class="w-4 h-4 text-cyan-100" />
              <span>{{ synthesizing ? 'Agent 正在编排生成大屏中...' : 'AI+Skill 生成数字孪生 HTML 产物并入库' }}</span>
            </button>
          </div>
        </div>

        <!-- 生成日志 -->
        <div v-if="synthesizing || logs.length" class="bg-[#050813] border border-cyan-500/40 rounded-2xl p-4 space-y-2 shadow-xl">
          <div class="flex items-center justify-between pb-2 border-b border-slate-800 text-xs text-cyan-300 font-semibold font-mono">
            <span class="flex items-center gap-2">
              <RefreshCw class="w-3.5 h-3.5" :class="{ 'animate-spin': synthesizing }" />Agent & Skill Compiler Execution
            </span>
            <span>{{ synthesizing ? 'Synthesizing HTML...' : 'Done' }}</span>
          </div>
          <div class="space-y-1.5 font-mono text-xs">
            <div v-for="(log, i) in logs" :key="i" class="p-1.5 rounded bg-slate-900/80 text-slate-300">{{ log }}</div>
          </div>
        </div>

        <div class="grid grid-cols-3 gap-3 pt-2">
          <div class="p-3.5 bg-slate-900/70 border border-slate-800 rounded-xl">
            <span class="text-cyan-400 font-bold text-xs block mb-1">1. 独立自包含 HTML</span>
            <p class="text-[11px] text-slate-400">生成独立 HTML 大屏,内置深色工业主题、等距实体舞台与动态探针。</p>
          </div>
          <div class="p-3.5 bg-slate-900/70 border border-slate-800 rounded-xl">
            <span class="text-purple-400 font-bold text-xs block mb-1">2. 真实绑定已有建模</span>
            <p class="text-[11px] text-slate-400">严格使用已发布 Ontology 的对象、属性与关系,不虚构不存在的对象。</p>
          </div>
          <div class="p-3.5 bg-slate-900/70 border border-slate-800 rounded-xl">
            <span class="text-emerald-400 font-bold text-xs block mb-1">3. 沉浸点开与随时回看</span>
            <p class="text-[11px] text-slate-400">自动入库到场景列表,可随时查看数字孪生大屏并一键下载独立文件。</p>
          </div>
        </div>
      </main>
    </div>

    <!-- 大屏预览 -->
    <div v-if="viewing" class="fixed inset-0 bg-black/85 backdrop-blur-md z-50 flex items-center justify-center p-4">
      <div class="w-full bg-[#050813] border border-cyan-500/50 rounded-2xl shadow-2xl flex flex-col overflow-hidden transition-all"
        :class="viewerFull ? 'h-full max-w-full rounded-none' : 'max-w-6xl h-[90vh]'">
        <div class="h-11 shrink-0 border-b border-slate-800 bg-[#080d1b] px-4 flex items-center justify-between text-xs">
          <div class="flex items-center gap-2.5 min-w-0">
            <div class="w-5 h-5 rounded bg-cyan-600 flex items-center justify-center text-white font-bold text-[10px] shrink-0">HTML</div>
            <span class="font-bold text-slate-100 text-xs truncate">{{ viewing.title }} · 数字孪生大屏产物预览</span>
            <span class="text-[10px] text-cyan-400 font-mono shrink-0">[{{ viewing.domainName }}]</span>
          </div>
          <div class="flex items-center gap-2 shrink-0">
            <button class="px-2.5 py-1 rounded bg-slate-800 hover:bg-slate-700 text-slate-200 border border-slate-700 text-[11px] flex items-center gap-1 transition"
              @click="openInNewTab(viewing)">
              <ExternalLink class="w-3 h-3" />新窗口全屏打开
            </button>
            <button class="px-2.5 py-1 rounded bg-slate-800 hover:bg-slate-700 text-slate-200 border border-slate-700 text-[11px] flex items-center gap-1 transition"
              @click="downloadHtml(viewing)">
              <Download class="w-3 h-3" />下载 HTML 文件
            </button>
            <button class="p-1 rounded text-slate-400 hover:text-white hover:bg-slate-800 transition" :title="viewerFull ? '还原' : '铺满'"
              @click="viewerFull = !viewerFull">
              <Minimize2 v-if="viewerFull" class="w-4 h-4" />
              <Maximize2 v-else class="w-4 h-4" />
            </button>
            <button class="text-slate-400 hover:text-white p-1 rounded hover:bg-slate-800 transition ml-1" title="关闭预览" @click="closeViewer">
              <X class="w-4 h-4" />
            </button>
          </div>
        </div>
        <div class="flex-1 w-full h-full bg-[#030611] relative">
          <div v-if="!viewing.html" class="absolute inset-0 flex items-center justify-center text-slate-500 gap-2">
            <RefreshCw class="w-4 h-4 animate-spin" />加载大屏产物…
          </div>
          <iframe v-else :title="viewing.title" :srcdoc="viewing.html" class="w-full h-full border-none"
            sandbox="allow-scripts allow-same-origin allow-modals" />
        </div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import {
  CheckCircle2, CheckSquare, Download, ExternalLink, FolderOpen, List, Maximize2, Minimize2, Plus,
  RefreshCw, Search, ShieldCheck, Sparkles, Square, Trash2, X,
} from 'lucide-vue-next'
import {
  deleteTwinScene, generateTwinScene, getTwinScene, listDomains, listObjects, listTwinScenes,
  listTwinSkills, publishTwinScene,
  type DomainView, type TwinScene, type TwinSkill,
} from '../api'
import '../sandbox/sandbox.css'

const view = ref<'library' | 'creator'>('library')
const domains = ref<DomainView[]>([])
const scenes = ref<TwinScene[]>([])
const skills = ref<TwinSkill[]>([])
const keyEntities = ref<Record<string, string[]>>({})
const loadingDomains = ref(false)
const loadingScenes = ref(false)
const search = ref('')
const domainFilter = ref('all')
const selectedDomainId = ref('')
const selectedSkillIds = ref<string[]>([])
const prompt = ref('')
const synthesizing = ref(false)
const logs = ref<string[]>([])
const viewing = ref<TwinScene | null>(null)
const viewerFull = ref(false)
const toast = ref('')

let toastTimer: number | null = null
function showToast(msg: string) {
  toast.value = msg
  if (toastTimer) window.clearTimeout(toastTimer)
  toastTimer = window.setTimeout(() => { toast.value = '' }, 3200)
}

const selectedDomain = computed(() => domains.value.find((d) => d.id === selectedDomainId.value))
const skillMap = computed(() => Object.fromEntries(skills.value.map((s) => [s.id, s])))
function skillNameOf(id: string) { return skillMap.value[id]?.name || id }
function isRecommended(sk: TwinSkill) {
  const name = selectedDomain.value?.name || ''
  return sk.recommendedFor.some((kw) => kw && name.includes(kw))
}
const filteredScenes = computed(() => scenes.value.filter((sc) => {
  const q = search.value.trim().toLowerCase()
  const okSearch = !q || `${sc.title} ${sc.description} ${sc.domainName}`.toLowerCase().includes(q)
  const okDomain = domainFilter.value === 'all' || sc.domainId === domainFilter.value
  return okSearch && okDomain
}))
const inspirations = computed(() => {
  const name = selectedDomain.value?.name || '业务域'
  return [
    `基于「${name}」已发布本体,生成全域运营监控孪生大屏,突出告警实体与关键指标。`,
    `生成「${name}」实体拓扑视图,按状态着色并展示对象间关系链路。`,
    `聚焦「${name}」异常实体,生成告警联动与处置建议大屏。`,
    `生成「${name}」实例明细看板,支持点击实体下钻查看掩码字段。`,
  ]
})

async function loadDomains() {
  loadingDomains.value = true
  try {
    domains.value = (await listDomains()) || []
    if (!selectedDomainId.value && domains.value.length) pickDomain(domains.value[0])
    // 域核心对象名(展示用)
    await Promise.all(domains.value.slice(0, 6).map(async (d) => {
      try {
        const objs = (await listObjects(d.id)) || []
        keyEntities.value[d.id] = objs.filter((o) => o.status === 'published').slice(0, 4).map((o) => o.name)
      } catch { keyEntities.value[d.id] = [] }
    }))
  } finally {
    loadingDomains.value = false
  }
}
async function loadSkills() {
  try {
    const res = await listTwinSkills()
    skills.value = res?.skills || []
  } catch { skills.value = [] }
}
async function loadScenes() {
  loadingScenes.value = true
  try { scenes.value = (await listTwinScenes()) || [] } catch { scenes.value = [] } finally { loadingScenes.value = false }
}

function pickDomain(d: DomainView) {
  selectedDomainId.value = d.id
  const rec = skills.value.filter((s) => isRecommendedFor(s, d.name)).map((s) => s.id)
  selectedSkillIds.value = rec.length ? rec : ['skill_3d_scene', 'skill_entity_status', 'skill_kpi_cards', 'skill_alarm_linkage']
  prompt.value = `基于「${d.name}」已发布本体,生成全域运营监控孪生大屏,突出告警实体与关键指标。`
}
function isRecommendedFor(sk: TwinSkill, name: string) {
  return sk.recommendedFor.some((kw) => kw && name.includes(kw))
}
function toggleSkill(id: string) {
  selectedSkillIds.value = selectedSkillIds.value.includes(id)
    ? selectedSkillIds.value.filter((x) => x !== id)
    : [...selectedSkillIds.value, id]
}
function selectRecommended() {
  const rec = skills.value.filter((s) => isRecommended(s)).map((s) => s.id)
  selectedSkillIds.value = rec
  showToast(`已自动勾选适合【${selectedDomain.value?.name || ''}】的 ${rec.length} 个推荐 Skills`)
}
function openCreator() {
  view.value = 'creator'
  if (!prompt.value && selectedDomain.value) pickDomain(selectedDomain.value)
}

async function generate() {
  if (synthesizing.value || !prompt.value.trim() || !selectedDomainId.value) return
  synthesizing.value = true
  logs.value = [
    '[Agent] 意图解析:读取自然语言需求与业务呈现目标…',
    `[Ontology Adapter] 绑定业务域「${selectedDomain.value?.name || ''}」:读取已发布对象/属性/关系…`,
    `[Skill Registry] 挂载 ${selectedSkillIds.value.length} 个原子 Skills:${selectedSkillIds.value.map(skillNameOf).join('、')}`,
    '[Instance Sampler] 实例下推采样(≤12/对象,掩码态),计算状态分布与健康度…',
    '[HTML Generator] 解算等距舞台、实体卡片与告警面板,渲染自包含 HTML 产物…',
  ]
  const t0 = Date.now()
  try {
    const scene = await generateTwinScene({
      domainId: selectedDomainId.value,
      prompt: prompt.value.trim(),
      skills: selectedSkillIds.value,
    })
    // 保证日志演示节奏(最短 1.4s)
    const wait = Math.max(0, 1400 - (Date.now() - t0))
    if (wait) await new Promise((r) => window.setTimeout(r, wait))
    logs.value.push(`[Persist] 场景「${scene.title}」已入库:实体 ${scene.stats?.entities ?? 0} · 告警 ${scene.stats?.alarms ?? 0} · 健康度 ${scene.stats?.health ?? 100}%`)
    scenes.value = [scene, ...scenes.value]
    viewing.value = scene
    showToast(`数字孪生场景「${scene.title}」已成功合成并入库!`)
  } catch (e: any) {
    logs.value.push(`[Error] ${e?.message || String(e)}`)
    showToast(e?.message || '生成失败')
  } finally {
    synthesizing.value = false
  }
}

async function openScene(sc: TwinScene) {
  viewing.value = { ...sc }
  viewerFull.value = false
  if (!sc.html) {
    try { viewing.value = await getTwinScene(sc.id) } catch (e: any) { showToast(e?.message || '加载失败') }
  }
}
function closeViewer() { viewing.value = null; viewerFull.value = false }
function blobUrl(sc: TwinScene) {
  const html = sc.html || ''
  return URL.createObjectURL(new Blob([html], { type: 'text/html;charset=utf-8' }))
}
function openInNewTab(sc: TwinScene) {
  if (!sc.html) { showToast('场景产物尚未加载'); return }
  const url = blobUrl(sc)
  window.open(url, '_blank')
  window.setTimeout(() => URL.revokeObjectURL(url), 30000)
}
function downloadHtml(sc: TwinScene) {
  if (!sc.html) { showToast('场景产物尚未加载'); return }
  const url = blobUrl(sc)
  const a = document.createElement('a')
  a.href = url
  a.download = `${sc.title.replace(/[\\/:*?"<>|]/g, '_')}.html`
  a.click()
  URL.revokeObjectURL(url)
  showToast(`已下载独立数字孪生 HTML 产物「${a.download}」`)
}
async function onPublish(sc: TwinScene) {
  try {
    const updated = await publishTwinScene(sc.id)
    const i = scenes.value.findIndex((x) => x.id === sc.id)
    if (i >= 0) scenes.value[i] = { ...scenes.value[i], status: updated.status }
    showToast('场景已发布')
  } catch (e: any) { showToast(e?.message || '发布失败') }
}
async function onDelete(sc: TwinScene) {
  try {
    await deleteTwinScene(sc.id)
    scenes.value = scenes.value.filter((x) => x.id !== sc.id)
    showToast('场景已从入库列表移除')
  } catch (e: any) { showToast(e?.message || '删除失败') }
}

onMounted(async () => {
  await Promise.all([loadDomains(), loadSkills(), loadScenes()])
})
</script>

<style scoped>
.ait-toast-enter-active, .ait-toast-leave-active { transition: opacity .25s, transform .25s; }
.ait-toast-enter-from, .ait-toast-leave-to { opacity: 0; transform: translate(-50%, -8px); }
</style>