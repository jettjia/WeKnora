/**
 * 证据面板的数据组装（纯函数，可单测）。
 *
 * 数据全部来自消息里已有的字段，不改后端：
 * - session.agentEventStream 的 tool_call 事件（含 arguments/output/error/duration）
 * - kg_* 工具成功输出的 JSON：fields[]（id/name/object）做 UUID→业务名映射，
 *   metadata（executor/modelVersionId/row_coverage/observedAt/rowScope）做口径与范围
 * - session.knowledge_references 做引用
 * - agent_complete 事件的 usage / total_duration_ms 做用量
 */

const UUID_RE = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i

export interface EvidenceStep {
  toolCallId: string
  tool: string
  /** 人类可读的参数行（"键=值"，UUID 已映射为业务名），超长截断 */
  argsHuman: string[]
  ok: boolean
  durationMs?: number
  rowCount?: number
  error?: { code?: string; errorClass?: string; message?: string }
}

export interface EvidenceCaliber {
  executor?: string
  modelVersion?: string
  observedAt?: string
  /** full | partial | unknown —— 与后端 row_coverage 同源 */
  rowCoverage?: string
  /** 行级策略命中的可见范围描述，例如 "客户组织 equals orgA" */
  rowScope: string[]
  scopeNote?: string
  /** 本次读取的指标口径，例如 ["退款额(sum)"] */
  metrics?: string[]
}

export interface EvidenceCitation {
  title: string
}

export interface EvidenceUsage {
  promptTokens?: number
  completionTokens?: number
  totalTokens?: number
}

export interface Evidence {
  /** 是否有值得展示的证据（无工具/无引用/无用量的纯聊天为 false） */
  has: boolean
  caliber?: EvidenceCaliber
  steps: EvidenceStep[]
  citations: EvidenceCitation[]
  usage?: EvidenceUsage
  totalMs?: number
}

const MAX_ARG_LEN = 60

const isRecord = (v: unknown): v is Record<string, unknown> =>
  typeof v === 'object' && v !== null && !Array.isArray(v)

const tryParseJSON = (raw: unknown): Record<string, unknown> | null => {
  if (typeof raw !== 'string') return isRecord(raw) ? raw : null
  const s = raw.trim()
  if (!s.startsWith('{')) return null
  try {
    const p = JSON.parse(s)
    return isRecord(p) ? p : null
  } catch {
    return null
  }
}

/** 从一次工具输出 JSON 里收集 id→name 映射（fields[]、catalog 对象/属性/指标通用） */
const collectNameMap = (node: unknown, map: Map<string, string>, depth = 0): void => {
  if (depth > 6 || Array.isArray(node)) {
    if (Array.isArray(node)) node.forEach((n) => collectNameMap(n, map, depth + 1))
    return
  }
  if (!isRecord(node)) return
  const id = node.id
  const name = node.name
  if (typeof id === 'string' && UUID_RE.test(id) && typeof name === 'string' && name.trim()) {
    if (!map.has(id)) map.set(id, name)
  }
  for (const v of Object.values(node)) collectNameMap(v, map, depth + 1)
}

/** 一次工具输出 JSON 里的行数（returnedRows 优先，rows 数组兜底） */
const outputRowCount = (out: Record<string, unknown>): number | undefined => {
  const meta = isRecord(out.metadata) ? out.metadata : {}
  if (typeof meta.returnedRows === 'number') return meta.returnedRows
  if (Array.isArray(out.rows)) return out.rows.length
  return undefined
}

const formatArgValue = (v: unknown, nameMap: Map<string, string>): string => {
  if (typeof v === 'string') {
    const resolved = UUID_RE.test(v) ? nameMap.get(v) : undefined
    const text = resolved || v
    return text.length > MAX_ARG_LEN ? `${text.slice(0, MAX_ARG_LEN)}…` : text
  }
  if (Array.isArray(v)) {
    const items = v.slice(0, 4).map((item) => formatArgValue(item, nameMap))
    if (v.length > 4) items.push(`… 共 ${v.length} 项`)
    return items.join(', ')
  }
  if (isRecord(v)) return JSON.stringify(v).slice(0, MAX_ARG_LEN)
  return String(v)
}

const buildArgsHuman = (args: unknown, nameMap: Map<string, string>): string[] => {
  if (!isRecord(args)) return []
  return Object.entries(args)
    .filter(([, v]) => v !== undefined && v !== null && v !== '' && v !== false)
    .map(([k, v]) => `${k}=${formatArgValue(v, nameMap)}`)
}

/** 从成功输出提取口径（取最后一条带 metadata 的 kg 读取，即最接近答案的那次） */
const buildCaliber = (outputs: Array<Record<string, unknown>>): EvidenceCaliber | undefined => {
  for (let i = outputs.length - 1; i >= 0; i -= 1) {
    const meta = outputs[i].metadata
    if (!isRecord(meta)) continue
    const caliber: EvidenceCaliber = { rowScope: [] }
    if (typeof meta.executor === 'string') caliber.executor = meta.executor
    if (typeof meta.modelVersionId === 'string') caliber.modelVersion = meta.modelVersionId
    if (typeof meta.row_coverage === 'string') caliber.rowCoverage = meta.row_coverage
    if (Array.isArray(outputs[i].fields)) {
      const metrics = (outputs[i].fields as unknown[])
        .filter(
          (f): f is Record<string, unknown> =>
            isRecord(f) && f.kind === 'metric' && typeof f.aggregation === 'string' && !!f.aggregation,
        )
        .map((f) => `${String(f.name)}(${String(f.aggregation)})`)
      if (metrics.length) caliber.metrics = metrics
    }
    if (typeof meta.observedAt === 'string') {
      const t = new Date(meta.observedAt)
      caliber.observedAt = Number.isNaN(t.getTime())
        ? meta.observedAt
        : t.toLocaleString('zh-CN', { hour12: false })
    }
    const scope = meta.rowScope
    if (isRecord(scope)) {
      if (Array.isArray(scope.visibleScope)) {
        caliber.rowScope = scope.visibleScope.filter((s): s is string => typeof s === 'string')
      }
      if (typeof scope.note === 'string') caliber.scopeNote = scope.note
    }
    if (caliber.executor || caliber.modelVersion || caliber.rowCoverage || caliber.rowScope.length) {
      return caliber
    }
  }
  return undefined
}

const buildSteps = (events: any[], nameMap: Map<string, string>): EvidenceStep[] =>
  events
    .filter((e) => e?.type === 'tool_call' && !e.pending && e.tool_name !== 'thinking')
    .map((e) => {
      const out = e.success === false ? null : tryParseJSON(e.output)
      const problem = e.success === false ? tryParseJSON(e.output) : null
      const step: EvidenceStep = {
        toolCallId: String(e.tool_call_id || ''),
        tool: String(e.tool_name || ''),
        argsHuman: buildArgsHuman(e.arguments, nameMap),
        ok: e.success !== false,
        durationMs: typeof e.duration_ms === 'number' ? e.duration_ms : undefined,
        rowCount: out ? outputRowCount(out) : undefined,
      }
      if (step.ok && out) step.rowCount = outputRowCount(out)
      if (!step.ok && problem && (problem.code || problem.remedy)) {
        step.error = {
          code: typeof problem.code === 'string' ? problem.code : undefined,
          errorClass: typeof problem.error_class === 'string' ? problem.error_class : undefined,
          message: typeof problem.message === 'string' ? problem.message : String(e.error || ''),
        }
      } else if (!step.ok) {
        step.error = { message: String(e.error || '执行失败') }
      }
      return step
    })

const buildUsage = (usage: unknown): EvidenceUsage | undefined => {
  if (!isRecord(usage)) return undefined
  const num = (v: unknown) => (typeof v === 'number' && v >= 0 ? v : undefined)
  const result: EvidenceUsage = {
    promptTokens: num(usage.prompt_tokens) ?? num(usage.promptTokens),
    completionTokens: num(usage.completion_tokens) ?? num(usage.completionTokens),
    totalTokens: num(usage.total_tokens) ?? num(usage.totalTokens),
  }
  return result.promptTokens || result.completionTokens || result.totalTokens ? result : undefined
}

const buildCitations = (session: any): EvidenceCitation[] => {
  const refs = session?.knowledge_references
  if (!Array.isArray(refs)) return []
  const seen = new Set<string>()
  const result: EvidenceCitation[] = []
  for (const ref of refs) {
    if (!isRecord(ref)) continue
    const title = [ref.knowledge_title, ref.knowledge_filename].find(
      (t) => typeof t === 'string' && t.trim(),
    ) as string | undefined
    if (!title) continue
    if (seen.has(title)) continue
    seen.add(title)
    result.push({ title })
  }
  return result
}

/**
 * 组装证据面板数据。返回 null 表示无证据可展示（纯聊天/无工具轮次）。
 */
export const buildEvidence = (session: any): Evidence | null => {
  const stream = session?.agentEventStream
  if (!Array.isArray(stream)) return null

  // 先扫一遍全部成功输出，收集 id→业务名，再渲染步骤参数
  const nameMap = new Map<string, string>()
  const outputs: Array<Record<string, unknown>> = []
  for (const e of stream) {
    if (e?.type !== 'tool_call' || e.pending || e.success === false) continue
    const out = tryParseJSON(e.output)
    if (!out) continue
    outputs.push(out)
    collectNameMap(out, nameMap)
  }

  const steps = buildSteps(stream, nameMap)
  const caliber = buildCaliber(outputs)
  const citations = buildCitations(session)
  const complete = stream.find((e) => e?.type === 'agent_complete')
  const usage = buildUsage(complete?.usage)
  const totalMs =
    typeof complete?.total_duration_ms === 'number'
      ? complete.total_duration_ms
      : typeof session?.agent_duration_ms === 'number'
        ? session.agent_duration_ms
        : undefined

  const has = steps.length > 0 || Boolean(caliber) || citations.length > 0
  if (!has) return null

  return { has, caliber, steps, citations, usage, totalMs }
}

export const formatTokens = (n?: number): string => {
  if (typeof n !== 'number' || n < 0) return ''
  if (n >= 10000) return `${(n / 1000).toFixed(1)}k`
  return String(n)
}
