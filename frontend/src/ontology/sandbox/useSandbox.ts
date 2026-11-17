// 沙盘推演 —— 共享状态与真实引擎接线(单例;页面同一时刻只有一个实例)
import { computed, ref, watch } from 'vue'
import { MessagePlugin } from 'tdesign-vue-next'
import {
  applyHypothesis, applySimAction, applySandboxScenario, archiveWorld, cancelSimEvent, compareCheckpoints,
  createWorld, deleteSimRule, downloadSandboxReport, getWorldState, listActions, listCheckpoints, listDomains,
  listSandboxScenarios, listSimRules, listWorlds, previewSimAction, restoreCheckpoint, saveCheckpoint,
  saveSimRule, scheduleSimEvent, stepWorld, suggestSimRules, updateSimRule, updateWorldKpis,
  type Action, type Domain, type SandboxScenario, type SimCheckpoint, type SimEffect, type SimRule,
  type SimWorld, type WorldKpi, type WorldState,
} from '../api'

export type SubTab = 'overview' | 'ontology' | 'propagation' | 'instances'

// ---- 基础状态 ----
export const worlds = ref<SimWorld[]>([])
export const worldId = ref('')
export const st = ref<WorldState | null>(null)
export const actions = ref<Action[]>([])
export const rules = ref<SimRule[]>([])
export const checkpoints = ref<SimCheckpoint[]>([])
export const domains = ref<{ id: string; name: string }[]>([])
export const stepping = ref(false)
export const loading = ref(false)
export const archOpen = ref(false)
export const selectedSubTab = ref<SubTab>('propagation')
export const instFilter = ref('')

export const curWorld = computed(() => worlds.value.find((w) => w.id === worldId.value))
export const archived = computed(() => curWorld.value?.status === 'archived')
// 业务域筛选:左侧推演世界列表只显示选定域的世界(切换域会自动切到该域第一个世界)
export const domainFilter = ref('')
export const activeWorlds = computed(() => worlds.value.filter((w) =>
  w.status !== 'archived' && (!domainFilter.value || w.domainId === domainFilter.value)))
export const archivedWorlds = computed(() => worlds.value.filter((w) =>
  w.status === 'archived' && (!domainFilter.value || w.domainId === domainFilter.value)))
export function domainNameOf(w?: SimWorld) {
  return domains.value.find((d) => d.id === w?.domainId)?.name || ''
}
export const filterDomainName = computed(() => domains.value.find((d) => d.id === domainFilter.value)?.name || '')
// 进入即构建:选中业务域且该域没有可推演世界时,自动克隆一个沙盘世界(源库零写入)
export const autoBuilding = ref(false)
export const autoBuildError = ref('')
export async function ensureWorldForDomain(domainId: string) {
  if (!domainId || autoBuilding.value) return
  autoBuilding.value = true
  autoBuildError.value = ''
  try {
    const w = await createWorld({
      domainId, name: '',
      config: { tickMinutes: 30, samplePerObject: 20, kpis: [] },
    })
    await loadWorlds()
    if (w?.id) {
      worldId.value = w.id
      localStorage.setItem(WORLD_KEY, w.id)
      localStorage.setItem(DOMAIN_KEY, domainId)
      await refreshAll()
    }
    MessagePlugin.success(`已为「${domains.value.find((d) => d.id === domainId)?.name || '该域'}」构建沙盘世界(隔离克隆,源库零写入)`)
  } catch (e: any) {
    autoBuildError.value = e?.message || String(e)
    MessagePlugin.error(autoBuildError.value)
  } finally {
    autoBuilding.value = false
  }
}
watch(domainFilter, (id) => {
  if (!id) return
  localStorage.setItem(DOMAIN_KEY, id)
  const cur = curWorld.value
  if (cur && cur.domainId === id) return
  const firstActive = worlds.value.find((w) => w.domainId === id && w.status !== 'archived')
  if (firstActive) { void switchWorld(firstActive.id); return }
  // 该域没有可推演世界:联动构建(归档世界只读,不足以推演)
  void ensureWorldForDomain(id)
})
export const tick = computed(() => st.value?.world?.tick ?? 0)
export const posture = computed(() => st.value?.posture)
export const entities = computed(() => st.value?.entities || [])
export const effects = computed(() => st.value?.recentEffects || [])
export const pendingEvents = computed(() => st.value?.pendingEvents || [])
export const deadlineEvent = computed(() => pendingEvents.value.find((e) => e.deadline) || null)
export const kpis = computed<WorldKpi[]>(() => st.value?.config?.kpis || [])
export const domainName = computed(() => domains.value.find((d) => d.id === curWorld.value?.domainId)?.name || '')

export const postureLabel = computed(() => {
  const s = posture.value?.status
  return s === 'alert' ? '告警' : s === 'watch' ? '需关注' : '平稳'
})
// 规则违反实体数
export const violatedCount = computed(() => entities.value.filter((e) => (e.violations || []).length > 0).length)
export const topRisks = computed(() => ((posture.value as any)?.risks || []).slice(0, 3))

// ---- 目标体系:KPI 当前值 vs 目标值(lte 越低越好 / gte 越高越好) ----
export const goalRows = computed(() => {
  const defs = kpis.value.filter((k) => k.name && (k.target ?? 0) > 0)
  if (!defs.length) return [] as Array<{ name: string; cur: number; target: number; unit: string; pass: boolean; pct: number; pctRaw: number; op: 'lte' | 'gte' }>
  const hist = [...(st.value?.kpiHist || [])].sort((a, b) => a.tick - b.tick)
  const last = hist[hist.length - 1]?.values || {}
  return defs.map((k) => {
    const target = k.target ?? 0
    const cur = Number(last[k.name] ?? 0)
    const lte = k.op === 'lte'
    const pass = lte ? cur <= target : cur >= target
    const pctRaw = lte
      ? (target > 0 ? (1 - Math.max(0, cur - target) / target) * 100 : 0)
      : (target > 0 ? (cur / target) * 100 : 0)
    const pct = Math.max(0, Math.min(999, Math.round(pctRaw)))
    const fmt = (v: number) => Math.round(v * 100) / 100
    return { name: k.name, cur: fmt(cur), target: fmt(target), unit: k.unit || '', pass, pct: Math.min(pct, 100), pctRaw: pct, op: (k.op === 'lte' ? 'lte' : 'gte') as 'lte' | 'gte' }
  }).sort((a, b) => (a.pass === b.pass ? b.pctRaw - a.pctRaw : a.pass ? -1 : 1))
})
export const goalOkCount = computed(() => goalRows.value.filter((g) => g.pass).length)

// ---- 传播链:从真实 effects 推导舞台(最近 6 条,按 tick 升序) ----
export interface PropStage {
  i: number
  level: 'L1' | 'L2'
  tick: number
  pill: string
  rel: string
  srcLabel: string
  tgtLabel: string
  desc: string
  delta: string
  skipped: boolean
  objectName: string
  entityKey: string
  after: Record<string, any>
}
export const propStages = computed<PropStage[]>(() => {
  const effs = [...effects.value].sort((a, b) => a.tick - b.tick).slice(-6)
  return effs.map((ef: SimEffect, i) => {
    const skipped = !!(ef.detail as any)?.skipped
    const delta = ef.entityRefs?.delta || (skipped ? '已跳过' : '')
    return {
      i: i + 1,
      level: ef.level,
      tick: ef.tick,
      pill: ef.level === 'L1' ? '行动触发' : '规则传导',
      rel: ef.level === 'L1' ? 'MODIFIES' : 'CAUSES',
      srcLabel: ef.detail?.action || ef.detail?.rule || (ef.level === 'L1' ? '行动' : '规则'),
      tgtLabel: ef.entityRefs?.entityKey || ef.entityRefs?.object || '-',
      desc: ef.detail?.desc || ef.detail?.error || ef.detail?.summary || '-',
      delta,
      skipped,
      objectName: ef.entityRefs?.object || '',
      entityKey: ef.entityRefs?.entityKey || '',
      after: ef.after || {},
    }
  })
})
export const curStage = ref(0) // 0 = 初始(尚未点亮),1..N = 播放到第 N 个
watch(propStages, (v) => { if (curStage.value > v.length) curStage.value = v.length })

// 当前 tick 统计(右栏传播过程 pill 数字)
export const tickStats = computed(() => {
  const cur = tick.value
  const ef = effects.value.filter((e) => e.tick === cur)
  const ents = new Set<string>()
  for (const e of ef) if (e.entityRefs?.entityKey) ents.add(e.entityRefs.entityKey)
  return { entities: ents.size || ef.length, rules: ef.filter((e) => e.level === 'L2').length, edges: ef.length }
})

// ---- 自动执行 ----
export const autoRun = ref('') // '' | '2000' | '5000'
let autoTimer: number | null = null
watch(autoRun, (v) => {
  if (autoTimer) { clearInterval(autoTimer); autoTimer = null }
  if (v && worldId.value && !archived.value) autoTimer = window.setInterval(() => { void doStep(1, true) }, Number(v))
})
export function stopAuto() { autoRun.value = '' }

// ---- 加载 ----
const WORLD_KEY = 'weknora.sbx.lastWorld'
const DOMAIN_KEY = 'weknora.sbx.lastDomain'
let initialFilterApplied = false
export async function loadWorlds() {
  worlds.value = (await listWorlds()) || []
  if (!worldId.value || !worlds.value.find((w) => w.id === worldId.value)) {
    // 优先恢复上次打开的世界;否则打开推进最深的世界(通常是最有内容的一个)
    const saved = worlds.value.find((w) => w.id === localStorage.getItem(WORLD_KEY))
    const deepest = [...worlds.value].filter((w) => w.status === 'active').sort((a, b) => b.tick - a.tick)[0]
    worldId.value = saved?.id || deepest?.id || worlds.value[0]?.id || ''
  }
  // 首屏:业务域始终是单一明确域(当前世界域 → 上次选择的域 → 第一个域)
  if (!initialFilterApplied && !domainFilter.value) {
    const savedDomain = localStorage.getItem(DOMAIN_KEY) || ''
    domainFilter.value = curWorld.value?.domainId
      || (domains.value.some((d) => d.id === savedDomain) ? savedDomain : domains.value[0]?.id || '')
  }
  initialFilterApplied = true
  if (worldId.value) await refreshAll()
}
export async function switchWorld(id: string) {
  if (!id) return
  worldId.value = id
  instFilter.value = ''
  localStorage.setItem(WORLD_KEY, id)
  const w = worlds.value.find((x) => x.id === id)
  if (w?.domainId) localStorage.setItem(DOMAIN_KEY, w.domainId)
  await refreshAll()
}
export async function refreshAll() {
  if (!worldId.value) return
  loading.value = true
  try {
    st.value = await getWorldState(worldId.value)
    const domId = st.value?.world?.domainId
    if (domId) {
      actions.value = ((await listActions(domId)) || []).filter((a) => a.status === 'published')
      rules.value = (await listSimRules(domId)) || []
    }
    checkpoints.value = (await listCheckpoints(worldId.value)) || []
  } catch (e: any) {
    MessagePlugin.error(e?.message || String(e))
  } finally {
    loading.value = false
  }
}
export async function doStep(n: number, silent = false) {
  if (!worldId.value || archived.value || stepping.value) return
  stepping.value = true
  try {
    const w = await stepWorld(worldId.value, n)
    if (st.value) st.value = { ...st.value, world: w }
    await refreshAll()
    if (!silent) MessagePlugin.success(`已推进 ${n} 个 Tick → T${st.value?.world?.tick ?? '?'}`)
  } catch (e: any) {
    MessagePlugin.error(e?.message || String(e))
  } finally {
    stepping.value = false
  }
}
export async function doArchive() {
  if (!worldId.value) return
  await archiveWorld(worldId.value)
  await loadWorlds()
  MessagePlugin.success('世界已归档(只读保留)')
}

// ---- 新建世界 ----
export const newDlg = ref(false)
export const creating = ref(false)
export const newForm = ref({ domainId: '', name: '', samplePerObject: 20, tickMinutes: 30 })
// 场景预设:一键把"真实业务场景"落到克隆世界(解析自已发布模型,未就绪卡如实显示原因)
export const scenarios = ref<SandboxScenario[]>([])
export const scenarioApplying = ref('')
export async function openNewWorld() {
  newDlg.value = true
  if (!domains.value.length) domains.value = (await listDomains()) || []
  if (domainFilter.value && domains.value.some((d) => d.id === domainFilter.value)) {
    newForm.value.domainId = domainFilter.value
  } else if (!newForm.value.domainId && domains.value.length) {
    newForm.value.domainId = domains.value[0].id
  }
  void loadScenarios(newForm.value.domainId)
}
async function loadScenarios(domainId: string) {
  scenarios.value = []
  if (!domainId) return
  try {
    scenarios.value = (await listSandboxScenarios(domainId)) || []
  } catch { scenarios.value = [] }
}
watch(() => newForm.value.domainId, (id) => { void loadScenarios(id) })
export async function doApplyScenario(sc: SandboxScenario) {
  if (!sc.ready || scenarioApplying.value) return
  scenarioApplying.value = sc.key
  try {
    const r = await applySandboxScenario(newForm.value.domainId, sc.key)
    MessagePlugin.success(`场景「${sc.title}」已应用:${(r?.applied || []).join(';') || '无排期步骤'}`)
    newDlg.value = false
    await loadWorlds()
    if (r?.world?.id) {
      domainFilter.value = r.world.domainId || ''
      worldId.value = r.world.id
      await refreshAll()
    }
  } catch (e: any) {
    MessagePlugin.error(e?.message || String(e))
  } finally { scenarioApplying.value = '' }
}
export async function doCreateWorld() {
  if (!newForm.value.domainId) return
  creating.value = true
  try {
    const w = await createWorld({
      domainId: newForm.value.domainId, name: newForm.value.name,
      config: { tickMinutes: newForm.value.tickMinutes, samplePerObject: newForm.value.samplePerObject, kpis: [] },
    })
    MessagePlugin.success('世界已构建(隔离克隆,不回写源库)')
    newDlg.value = false
    await loadWorlds()
    if (w?.id) { domainFilter.value = w.domainId || ''; worldId.value = w.id; await refreshAll() }
  } catch (e: any) {
    MessagePlugin.error(e?.message || String(e))
  } finally {
    creating.value = false
  }
}

// ---- 施加行动 ----
export const actDlg = ref(false)
export const actForm = ref({
  actionId: '', actionName: '', params: {} as Record<string, any>,
  paramsMeta: [] as Array<{ name: string; type: string }>, entityKey: '', preview: null as any,
  tickDue: 1,
})
export const actPreviewing = ref(false)
export const actApplying = ref(false)
export function pickAction(a: Action) {
  let meta: Array<{ name: string; type: string }> = []
  try {
    const schema = typeof a.paramsSchema === 'string' ? JSON.parse(a.paramsSchema as any) : a.paramsSchema
    meta = ((schema as any[]) || []).map((p: any) => ({ name: p.name, type: p.type || 'string' }))
  } catch { meta = [] }
  const params: Record<string, any> = {}
  for (const m of meta) params[m.name] = m.type === 'number' ? 0 : ''
  actForm.value = { actionId: a.id, actionName: a.name, params, paramsMeta: meta, entityKey: '', preview: null, tickDue: tick.value + 1 }
  actDlg.value = true
}
export async function doPreview() {
  actPreviewing.value = true
  try {
    actForm.value.preview = await previewSimAction(worldId.value, actForm.value.actionId,
      { params: actForm.value.params, entityKey: actForm.value.entityKey })
  } catch (e: any) {
    MessagePlugin.error(e?.message || String(e))
  } finally { actPreviewing.value = false }
}
export async function doApply() {
  actApplying.value = true
  try {
    const res = await applySimAction(worldId.value, actForm.value.actionId,
      { params: actForm.value.params, entityKey: actForm.value.entityKey })
    MessagePlugin.success(`行动已在沙盘内执行(L1 效果 ${res?.effects?.length ?? 0} 条)`)
    actDlg.value = false
    await refreshAll()
  } catch (e: any) {
    MessagePlugin.error(e?.message || String(e))
  } finally { actApplying.value = false }
}
export async function doSchedule() {
  try {
    await scheduleSimEvent(worldId.value, {
      actionId: actForm.value.actionId, params: actForm.value.params,
      entityKey: actForm.value.entityKey, tickDue: actForm.value.tickDue, deadline: true,
    })
    MessagePlugin.success(`已排期到 Tick ${actForm.value.tickDue}`)
    actDlg.value = false
    await refreshAll()
  } catch (e: any) {
    MessagePlugin.error(e?.message || String(e))
  }
}
export async function doCancelEvent(id: string) {
  try {
    await cancelSimEvent(worldId.value, id)
    MessagePlugin.success('事件已取消')
    await refreshAll()
  } catch (e: any) {
    MessagePlugin.error(e?.message || String(e))
  }
}

// ---- 检查点 ----
export const cpDlg = ref(false)
export const cpName = ref('')
export const cmpA = ref('')
export const cmpB = ref('current')
export const cmpDlg = ref(false)
export const cmpResult = ref<any>(null)
export async function openCps() {
  cpDlg.value = true
  checkpoints.value = (await listCheckpoints(worldId.value)) || []
}
export async function doSaveCp() {
  const cp = await saveCheckpoint(worldId.value, cpName.value || undefined)
  MessagePlugin.success(`检查点「${cp?.name || ''}」已保存`)
  cpName.value = ''
  checkpoints.value = (await listCheckpoints(worldId.value)) || []
}
export async function doRestore(c: SimCheckpoint) {
  await restoreCheckpoint(worldId.value, c.id)
  await refreshAll()
  MessagePlugin.success(`已恢复「${c.name}」→ T${tick.value}`)
}
export async function doCompare() {
  if (!cmpA.value) return
  cmpResult.value = await compareCheckpoints(worldId.value, cmpA.value, cmpB.value)
  cmpDlg.value = true
}

// ---- KPI ----
export const kpiDlg = ref(false)
export const kpiDraft = ref<WorldKpi[]>([])
watch(kpiDlg, (v) => { if (v) kpiDraft.value = JSON.parse(JSON.stringify(kpis.value)) })
export function addKpiRow() {
  kpiDraft.value.push({ name: '', object: '', attr: '', agg: 'avg', unit: '', target: 0, op: 'lte' } as WorldKpi)
}
export function removeKpiRow(i: number) { kpiDraft.value.splice(i, 1) }
export async function doSaveKpis() {
  await updateWorldKpis(worldId.value, kpiDraft.value)
  kpiDlg.value = false
  await refreshAll()
  MessagePlugin.success('KPI 已保存')
}

// ---- 规则 ----
export function emptyRule(): SimRule {
  return { name: '', enabled: true, priority: 100, cooldownTicks: 5, whenObject: '', whenAttr: '', whenOp: 'lt',
    whenValue: '', thenObject: '', thenAttr: '', thenEffect: 'delta', thenValue: '', viaRelation: '', delayTicks: 1, note: '' }
}
export const ruleDlg = ref(false)
export const ruleSaving = ref(false)
export const ruleForm = ref<SimRule>(emptyRule())
export const sugDlg = ref(false)
export const suggestions = ref<SimRule[]>([])
export function openRule(r?: SimRule) { ruleForm.value = r ? { ...r } : emptyRule(); ruleDlg.value = true }
export async function doSaveRule() {
  ruleSaving.value = true
  try {
    if (ruleForm.value.id) await updateSimRule(ruleForm.value.id, ruleForm.value)
    else await saveSimRule(curWorld.value?.domainId || '', ruleForm.value)
    MessagePlugin.success('规则已保存')
    ruleDlg.value = false
    rules.value = (await listSimRules(curWorld.value?.domainId || '')) || []
  } catch (e: any) {
    MessagePlugin.error(e?.message || String(e))
  } finally { ruleSaving.value = false }
}
export async function toggleRule(r: SimRule, v: boolean) {
  await updateSimRule(r.id!, { ...r, enabled: v })
  rules.value = (await listSimRules(curWorld.value?.domainId || '')) || []
}
export async function removeRule(r: SimRule) {
  await deleteSimRule(r.id!)
  MessagePlugin.success('规则已删除')
  rules.value = (await listSimRules(curWorld.value?.domainId || '')) || []
}
export async function openSuggest() {
  suggestions.value = (await suggestSimRules(curWorld.value?.domainId || '')) || []
  sugDlg.value = true
}
export async function adoptRule(s: SimRule) {
  await saveSimRule(curWorld.value?.domainId || '', { ...s, enabled: true })
  sugDlg.value = false
  rules.value = (await listSimRules(curWorld.value?.domainId || '')) || []
  MessagePlugin.success('规则已采纳')
}

// ---- 通用格式化 ----
export function fmtTime(v?: string) {
  if (!v) return '-'
  const d = new Date(v)
  const p = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}`
}
export function fmtAny(v: any): string { return v === undefined || v === null ? '-' : String(v) }
export function opLabel(op: string) {
  return ({ lt: '<', lte: '≤', gt: '>', gte: '≥', eq: '=', ne: '≠', notEmpty: '非空' } as Record<string, string>)[op] || op
}
export function effectLabel(effect: string, value: string) {
  return effect === 'set' ? `置为 ${value}` : effect === 'pct' ? `±${value}%` : `±${value}`
}
export function evtLabel(ev: { kind: string; payload?: any }): string {
  if (ev.kind === 'rule') return ev.payload?.summary || ev.payload?.actionId || '-'
  const act = actions.value.find((a) => a.id === ev.payload?.actionId)
  return act?.name || ev.payload?.actionId || '-'
}

// 最近命中的 L2 规则(卡片展示);无命中则回退到首条启用规则
export const latestRule = computed(() => {
  const l2 = [...effects.value].reverse().find((e) => e.level === 'L2')
  const hit = l2?.detail?.rule ? rules.value.find((r) => r.name === l2.detail?.rule) : null
  return hit || rules.value.find((r) => r.enabled) || null
})
// 观察:效果里携带的摘要/错误
export const observations = computed(() => {
  const out: string[] = []
  for (const ef of effects.value) {
    if (ef.detail?.error) out.push(`T${ef.tick} ${ef.detail.error}`)
    if (ef.detail?.summary) out.push(`T${ef.tick} ${ef.detail.summary}`)
  }
  return out.slice(0, 5)
})
export const currentTickEffects = computed(() => effects.value.filter((e) => e.tick === tick.value))

// ---- 假设注入:直接编辑克隆实体属性(掩码列由后端拒绝),改完即时重算态势 ----
export const hypDlg = ref(false)
export const hypSaving = ref(false)
export const hypEntity = ref<{ id: string; label: string } | null>(null)
export const hypForm = ref<Record<string, any>>({})
export function openHypothesis(e: { id: string; label: string; attrs: Record<string, any> }) {
  hypEntity.value = { id: e.id, label: e.label }
  const draft: Record<string, any> = {}
  for (const [k, v] of Object.entries(e.attrs || {})) draft[k] = v
  hypForm.value = draft
  hypDlg.value = true
}
export async function doHypothesis() {
  if (!hypEntity.value || !worldId.value) return
  hypSaving.value = true
  try {
    const res = await applyHypothesis(worldId.value, hypEntity.value.id, hypForm.value)
    MessagePlugin.success(`假设已注入并在克隆态生效(效果 ${res?.effects?.length ?? 0} 条,推演未写业务库)`)
    hypDlg.value = false
    await refreshAll()
  } catch (e: any) {
    MessagePlugin.error(e?.message || String(e))
  } finally { hypSaving.value = false }
}

// ---- 推演报告(Markdown 下载) ----
export const reportExporting = ref(false)
export async function doExportReport() {
  const w = curWorld.value
  if (!w || reportExporting.value) return
  reportExporting.value = true
  try {
    await downloadSandboxReport(w)
    MessagePlugin.success('推演报告已导出(Markdown)')
  } catch (e: any) {
    MessagePlugin.error(e?.message || String(e))
  } finally { reportExporting.value = false }
}

// ---- 推演对比(基线检查点 vs 当前):KPI 差值 + 态势变化 + 实体 diff ----
export const diffBase = ref('')
export const diffData = ref<any>(null)
export const diffLoading = ref(false)
export const diffOpen = ref(false)
export async function doDiffSummary() {
  if (!diffBase.value || !worldId.value) return
  diffLoading.value = true
  try {
    diffData.value = await compareCheckpoints(worldId.value, diffBase.value, 'current')
  } catch (e: any) {
    MessagePlugin.error(e?.message || String(e))
  } finally { diffLoading.value = false }
}

// ---- KPI 趋势(目标体系栏折线;数据来自 kpiHist) ----
export const kpiSeries = computed(() => {
  const hist = [...(st.value?.kpiHist || [])].sort((a, b) => a.tick - b.tick)
  const names = new Set<string>()
  for (const row of hist) for (const k of Object.keys(row.values || {})) names.add(k)
  return { ticks: hist.map((r) => r.tick), names: [...names], hist }
})

// ---- 决策分叉接管:治理页创建分叉世界后,沙盘页收编为当前世界 ----
export async function adoptForkWorld(id: string) {
  await loadWorlds()
  if (id && worlds.value.some((w) => w.id === id)) await switchWorld(id)
}
export const SANDBOX_OPEN_EVENT = 'weknora:sandbox-open'
export function listenForkOpen(onOpen: (worldId: string) => void) {
  const handler = (ev: Event) => {
    const detail = (ev as CustomEvent).detail || {}
    if (detail?.worldId) onOpen(String(detail.worldId))
  }
  window.addEventListener(SANDBOX_OPEN_EVENT, handler)
  return () => window.removeEventListener(SANDBOX_OPEN_EVENT, handler)
}