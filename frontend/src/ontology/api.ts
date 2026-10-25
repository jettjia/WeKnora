// 知识图谱·本体建模模块 API 客户端 — 全部走 WeKnora BFF(/api/v1/ontology/*),
// 引擎永不对浏览器暴露(§2.1 铁律)。
import { get, post, put, del, getDown } from '@/utils/request'

const BASE = '/api/v1/ontology'

// ---- 通用 ----

export interface EngineStatus {
  reachable: boolean
  version: string
  storage: string
  mode: 'engine' | 'degraded'
}

export interface ModuleInfo {
  enabled: boolean
  engine: EngineStatus
  auditLimit: number
}

export const getModuleInfo = () => get<ModuleInfo>(`${BASE}/info`)
export const getEngineHealth = () => get<EngineStatus>(`${BASE}/health`)

export interface Overview {
  domains: number
  objects: number
  relations: number
  connections: number
  cqAnswerRate: number
  pendingChanges: number
  objectsDraft: number
  relationsDraft: number
  cqTotal: number
  kgQueries7d: number
  provEvents: number
  health: { id: string; name: string; kind: string; status: string; structureAt: string | null }[]
  pending: { kind: string; level: string; title: string; sub: string; goTo: string; domainId?: string; tab?: string }[]
  recent: { at: string; dot: string; title: string; sub: string; tag: string }[]
  domainBars: { id: string; name: string; status: string; audience: string; objects: number; drafts: number; myRole: string }[]
  engine: EngineStatus
}

export const getOverview = () => get<Overview>(`${BASE}/overview`)

// ---- 域 ----

export interface Domain {
  id: string
  name: string
  iri: string
  description: string
  status: 'active' | 'draft'
  audience: string
  ownerName: string
  createdBy: string
  createdAt: string
}

export interface DomainStats {
  objects: number
  relations: number
  actions: number
  vocabularies: number
  shapes: number
  competencyQuestions: number
  grants: number
}

export interface DomainView {
  id: string
  name: string
  iri: string
  description: string
  status: 'active' | 'draft'
  audience: string
  ownerName: string
  myRole: 'admin' | 'owner' | 'editor' | 'viewer' | ''
  stats: DomainStats
}

export interface DomainInput {
  name: string
  description: string
  status: string
  audience: string
  ownerName: string
}

export const listDomains = () => get<DomainView[]>(`${BASE}/domains`)
export const createDomain = (b: DomainInput) => post<Domain>(`${BASE}/domains`, b)
export const updateDomain = (id: string, b: DomainInput) => put<Domain>(`${BASE}/domains/${id}`, b)
export const deleteDomain = (id: string) => del(`${BASE}/domains/${id}`)
export const duplicateDomain = (id: string) => post<Domain>(`${BASE}/domains/${id}/duplicate`, {})
export const domainStats = (id: string) => get<DomainStats>(`${BASE}/domains/${id}/stats`)
export const domainRole = (id: string) => get<{ role: string; canEdit: boolean }>(`${BASE}/domains/${id}/role`)
export const domainTTL = (id: string) => get<string>(`${BASE}/domains/${id}/ttl`)

// ---- 对象 / 属性 / 口径 ----

export interface Attribute {
  id: string
  objectId: string
  name: string
  type: string
  required: boolean
  bind: string
  mask: '' | 'mask' | 'hash'
  vocabId: string
  note: string
}

export interface Metric {
  id: string
  objectId: string
  name: string
  expr: string
  window: string
  ownerName: string
}

export interface Relation {
  id: string
  domainId: string
  name: string
  fromObjectId: string
  toObjectId: string
  cardinality: string
  viaType: string
  viaNote: string
  description: string
  status: string
}

export interface ActionParam {
  name: string
  label: string
  type: 'string' | 'number' | 'boolean' | 'date' | 'enum' | 'objectRef'
  required?: boolean
  enumValues?: string[]
  vocabId?: string
  min?: number
  max?: number
  defaultValue?: string
  bindPropertyId?: string
  desc?: string
}

export interface ActionCondition {
  propertyId: string
  propertyName: string
  op: 'eq' | 'ne' | 'gt' | 'lt' | 'notEmpty'
  value?: string
}

export interface ActionBindingConfig {
  source?: 'connection' | 'inline'
  connectionId?: string
  url?: string
  method?: string
  authType?: string
  authData?: Record<string, string>
  serviceId?: string
  toolName?: string
  table?: string
  effects?: { column: string; param: string }[]
  where?: { column: string; param: string }[]
}

export interface ActionPreview {
  binding: string
  table?: string
  before?: Record<string, unknown>
  after?: Record<string, unknown>
  method?: string
  url?: string
  body?: Record<string, unknown>
  error?: string
  conditions?: { violations: string[]; skipped: number }
}

export interface MCPServiceLite {
  id: string
  name: string
  description: string
  enabled: boolean
  transport_type: string
  url?: string
}

export interface MCPToolLite {
  name: string
  description: string
  inputSchema: Record<string, any>
}

export interface Action {
  id: string
  domainId: string
  name: string
  targetObjectId: string
  targetType: string
  binding: string
  bindingConfig: ActionBindingConfig | null
  paramsSchema: unknown
  conditions: ActionCondition[] | null
  risk: string
  impact: string
  riskTypeId: string
  approvalRequired: boolean
  identity: string
  description: string
  status: string
}

export interface OntObject {
  id: string
  domainId: string
  name: string
  alias: string
  parentId: string
  group: string
  description: string
  status: 'published' | 'draft'
}

export interface ObjectDetail extends OntObject {
  attributes: Attribute[]
  metrics: Metric[]
  relations: Relation[]
}

export const listObjects = (domainId: string) => get<OntObject[]>(`${BASE}/domains/${domainId}/objects`)
export const createObject = (b: Partial<OntObject>) => post<OntObject>(`${BASE}/objects`, b)
export const getObject = (id: string) => get<ObjectDetail>(`${BASE}/objects/${id}`)
export const updateObject = (id: string, b: Partial<OntObject>) => put<OntObject>(`${BASE}/objects/${id}`, b)
export const deleteObject = (id: string) => del(`${BASE}/objects/${id}`)
export const createAttribute = (b: Partial<Attribute>) => post<Attribute>(`${BASE}/objects/${b.objectId}/attributes`, b)
export const updateAttribute = (id: string, b: Partial<Attribute>) => put<Attribute>(`${BASE}/attributes/${id}`, b)
export const deleteAttribute = (id: string) => del(`${BASE}/attributes/${id}`)
export const createMetric = (b: Partial<Metric>) => post<Metric>(`${BASE}/objects/${b.objectId}/metrics`, b)
export const deleteMetric = (id: string) => del(`${BASE}/metrics/${id}`)

// ---- 关系 / 行动 ----

export const listRelations = (domainId: string) => get<Relation[]>(`${BASE}/domains/${domainId}/relations`)
export const createRelation = (b: Partial<Relation>) => post<Relation>(`${BASE}/relations`, b)
export const updateRelation = (id: string, b: Partial<Relation>) => put<Relation>(`${BASE}/relations/${id}`, b)
export const deleteRelation = (id: string) => del(`${BASE}/relations/${id}`)

export const listActions = (domainId: string) => get<Action[]>(`${BASE}/domains/${domainId}/actions`)
export const createAction = (b: Partial<Action>) => post<Action>(`${BASE}/actions`, b)
export const updateAction = (id: string, b: Partial<Action>) => put<Action>(`${BASE}/actions/${id}`, b)
export const deleteAction = (id: string) => del(`${BASE}/actions/${id}`)

// MCP 服务/工具发现(复用宿主 /api/v1/mcp-services 端点,envelope 为 {success,data})
// ---- 行动审批(批次B 审批闭环) ----
export interface RiskTypePolicy {
  id: string
  name: string
  level: string
  policy: string
  triggers: string
}

export interface ActionRun {
  id: string
  actionId: string
  actionName: string
  actionImpact: string
  riskPolicy: RiskTypePolicy | null
  domainId: string
  binding: string
  params: Record<string, unknown> | null
  status: 'pending' | 'approved' | 'rejected' | 'success' | 'failed'
  requestVia: string
  requestedBy: string
  approverName: string
  approveComment: string
  executedAt: string | null
  result: Record<string, unknown> | null
  createdAt: string
}

export const listActionRuns = (status?: string, actionId?: string) => {
  const qs = new URLSearchParams()
  if (status) qs.set('status', status)
  if (actionId) qs.set('actionId', actionId)
  const q = qs.toString()
  return get<ActionRun[]>(`${BASE}/action-runs${q ? `?${q}` : ''}`)
}
export const approveActionRun = (id: string, comment: string) =>
  post<ActionRun>(`${BASE}/action-runs/${id}/approve`, { comment })
export const rejectActionRun = (id: string, comment: string) =>
  post<ActionRun>(`${BASE}/action-runs/${id}/reject`, { comment })
export const retryActionRun = (id: string) =>
  post<ActionRun>(`${BASE}/action-runs/${id}/retry`, {})
export const previewAction = (id: string, params: Record<string, unknown>) =>
  post<ActionPreview>(`${BASE}/actions/${id}/preview`, { params })

export const listMCPServicesLite = async () => {
  const r: any = await get('/api/v1/mcp-services')
  return (r?.data || r || []) as MCPServiceLite[]
}
export const mcpServiceTools = async (id: string) => {
  const r: any = await get(`/api/v1/mcp-services/${id}/tools`)
  return (r?.data || []) as MCPToolLite[]
}

// ---- 词表 ----

export interface VocabTerm {
  id: string
  label: string
  parentId: string
}

export interface Vocabulary {
  id: string
  domainId: string
  name: string
  iri: string
  purpose: string
  usedBy: string[]
}

export interface VocabularyWithTerms {
  vocabulary: Vocabulary
  terms: VocabTerm[]
}

export const listVocabularies = (domainId: string) => get<VocabularyWithTerms[]>(`${BASE}/domains/${domainId}/vocabularies`)
export const createVocabulary = (b: { domainId: string; name: string; purpose: string; initial: string[] }) =>
  post<Vocabulary>(`${BASE}/vocabularies`, b)
export const deleteVocabulary = (id: string) => del(`${BASE}/vocabularies/${id}`)
export const addTerm = (vocabId: string, label: string, parentId = '') =>
  post<VocabTerm>(`${BASE}/vocabularies/${vocabId}/terms`, { label, parentId })
export const updateTerm = (id: string, label: string) => put<VocabTerm>(`${BASE}/terms/${id}`, { label })
export const deleteTerm = (id: string) => del(`${BASE}/terms/${id}`)

// ---- 约束 ----

export interface ShapeConstraint {
  type: string
  value: unknown
  note?: string
}

export interface Shape {
  id: string
  domainId: string
  targetObjectId: string
  constraints: ShapeConstraint[]
  violationCount: number
  generatedAt: string
}

export const listShapes = (domainId: string) => get<Shape[]>(`${BASE}/domains/${domainId}/shapes`)
export const regenerateShapes = (domainId: string, qualityTier = 'strict') =>
  post<Shape[]>(`${BASE}/domains/${domainId}/shapes/regenerate?quality_tier=${qualityTier}`, {})
export const validateDomain = (domainId: string) =>
  post<{ uri: string; conforms: boolean; message?: string; source?: string }>(`${BASE}/domains/${domainId}/validate`, {})

// ---- 能力问题 ----

export interface TraceHit {
  kind: string
  name: string
}

export interface CQ {
  id: string
  domainId: string
  question: string
  priority: string
  category: string
  status: 'ok' | 'part' | 'no'
  trace: TraceHit[]
  note: string
}

export const listCQs = (domainId: string) => get<CQ[]>(`${BASE}/domains/${domainId}/cqs`)
export const createCQ = (b: Partial<CQ>) => post<CQ>(`${BASE}/cqs`, b)
export const updateCQ = (id: string, b: Partial<CQ>) => put<CQ>(`${BASE}/cqs/${id}`, b)
export const deleteCQ = (id: string) => del(`${BASE}/cqs/${id}`)

// ---- 授权矩阵 ----

export interface Grant {
  id: string
  domainId: string
  subjectType: 'group' | 'user'
  subjectId: string
  subjectName: string
  role: 'owner' | 'editor' | 'viewer'
  grantedBy: string
  grantedAt: string
}

export const listGrants = (domainId: string) => get<Grant[]>(`${BASE}/domains/${domainId}/grants`)
export const createGrant = (domainId: string, b: Omit<Grant, 'id' | 'domainId' | 'grantedBy' | 'grantedAt'>) =>
  post<Grant>(`${BASE}/domains/${domainId}/grants`, b)
export const updateGrant = (id: string, role: string) => put<Grant>(`${BASE}/grants/${id}`, { role })
export const deleteGrant = (id: string) => del(`${BASE}/grants/${id}`)

// ---- 变更 / 版本 ----

export interface Change {
  id: string
  domainId: string
  section: string
  op: string
  description: string
  origin: 'manual' | 'extract' | 'import'
  status: string
  createdBy: string
  createdAt: string
}

export interface Version {
  id: string
  version: string
  semverKind: string
  kind: 'release' | 'rollback'
  changelog: string
  contentHash: string
  publishedBy: string
  publishedAt: string
}

export const listChanges = (params: { domainId?: string; status?: string } = {}) => {
  const qs = new URLSearchParams()
  if (params.domainId) qs.set('domainId', params.domainId)
  if (params.status) qs.set('status', params.status)
  return get<Change[]>(`${BASE}/changes?${qs}`)
}
export const listVersions = () => get<Version[]>(`${BASE}/versions`)
export const publishVersion = (changelog: string) =>
  post<{ version: string; semverKind: string; contentHash: string; blockers: unknown[]; projected: boolean }>(
    `${BASE}/versions/publish`, { changelog },
  )
export const rollbackVersion = (id: string) => post<Version>(`${BASE}/versions/${id}/rollback`, {})

// ---- 数据连接 ----

export interface SnapshotColumn {
  name: string
  data_type: string
  primary_key: boolean
  nullable: boolean
}

export interface SnapshotTable {
  schema: string
  name: string
  columns: SnapshotColumn[]
}

export interface Connection {
  id: string
  name: string
  kind: 'db' | 'api' | 'file' | 'kb'
  dbType: string
  host: string
  port: number
  database: string
  username: string
  url: string
  authType: string
  status: 'ok' | 'fail' | 'unverified' | 'off'
  structureSnapshot: SnapshotTable[] | null
  structureAt: string | null
  lastTestedAt: string | null
  lastLatencyMS: number
  authUpdatedAt: string | null
  refCount: number
  refs: string[]
  mappedTables: number
  totalTables: number
  tableMeta: { name: string; columns: number; mapped: boolean; sensitive: string[] }[]
  maskSuggest: string[]
}

export interface ConnectionInput {
  name: string
  kind: string
  dbType: string
  host: string
  port: number
  database: string
  username: string
  password: string
  url: string
  authType: string
  authData: Record<string, string>
  fileTables?: SnapshotTable[]
  kbId?: string
}

export interface StructureDiff {
  total: number
  added: string[]
  removed: string[]
  changed: string[]
  needsFix: boolean
  summary: string
}

export const listConnections = () => get<Connection[]>(`${BASE}/connections`)
export const connectionsForPicker = () =>
  get<{ id: string; name: string; kind: string; status: string; structure: SnapshotTable[] }[]>(`${BASE}/connections/for-picker`)
export const connectionTypes = () => get<{ guided: string[] }>(`${BASE}/connections/types`)
export const listKBs = () => get<{ id: string; name: string; description: string; documents: number }[]>(`${BASE}/kb-list`)
export const uploadFileStructure = (file: File) => {
  const fd = new FormData()
  fd.append('file', file)
  return post<{ tables: SnapshotTable[] }>(`${BASE}/connections/file-structure`, fd)
}

// CSV 导入到 DuckDB（自动创建连接、对象、属性）
export interface CSVImportResult {
  connectionId: string
  objectId: string
  tableName: string
  rowCount: number
  columnCount: number
}

export const csvImport = (file: File, domainId: string, tableName?: string) => {
  const fd = new FormData()
  fd.append('file', file)
  fd.append('domainId', domainId)
  if (tableName) fd.append('tableName', tableName)
  return post<CSVImportResult>(`${BASE}/connections/csv-import`, fd)
}
export const createConnection = (b: ConnectionInput) => post<Connection>(`${BASE}/connections`, b)
export const updateConnection = (id: string, b: ConnectionInput) => put<Connection>(`${BASE}/connections/${id}`, b)
export const deleteConnection = (id: string) => del(`${BASE}/connections/${id}`)
export const testConnection = (id: string) => post<Connection>(`${BASE}/connections/${id}/test`, {})
export const refreshStructure = (id: string) =>
  post<{ connection: Connection; diff: StructureDiff }>(`${BASE}/connections/${id}/refresh-structure`, {})
export const setConnectionTables = (id: string, names: string[]) =>
  put<Connection>(`${BASE}/connections/${id}/tables`, { names })
export const setConnectionEnabled = (id: string, enabled: boolean) =>
  put<Connection>(`${BASE}/connections/${id}/enabled`, { enabled })

// ---- 审计 ----

export interface AuditEntry {
  id: string
  userId: string
  action: string
  target: string
  detail: Record<string, unknown>
  createdAt: string
}

export const listAudit = (limit = 100) => get<AuditEntry[]>(`${BASE}/audit?limit=${limit}`)

// ---- 客户端工具 ----

// 词表批量粘贴解析(换行/逗号/顿号/分号分隔 + 去重),与后端 ParseTermList 一致
export function parseTermList(raw: string): string[] {
  const seen = new Set<string>()
  const out: string[] = []
  for (const f of raw.split(/[\n\r,，、;；]/)) {
    const s = f.trim()
    if (!s || seen.has(s)) continue
    seen.add(s)
    out.push(s)
  }
  return out
}

// ---- 提案评审 + AI 起草(批次 7) ----

export interface Proposal {
  id: string
  title: string
  status: 'draft' | 'proposed' | 'approved' | 'rejected' | 'published'
  changes: { section: string; op: string; description: string }[]
  impact: Record<string, number>
  shaclPreflight: { blockers: number }
  source: string
  submittedBy: string
  reviewedBy: string
  createdAt: string
}

export const listProposals = (status = '') => get<Proposal[]>(`${BASE}/proposals?status=${status}`)
export const submitProposal = (title: string) => post<Proposal>(`${BASE}/proposals`, { title })
export const approveProposal = (id: string) => post<Proposal>(`${BASE}/proposals/${id}/approve`, {})
export const rejectProposal = (id: string) => post<Proposal>(`${BASE}/proposals/${id}/reject`, {})
export const publishProposal = (id: string) =>
  post<{ version: string; published: boolean }>(`${BASE}/proposals/${id}/publish`, {})
export const aiDraft = (domainId: string, connectionId: string, tables?: string[]) =>
  post<{ count: number }>(`${BASE}/domains/${domainId}/ai-draft`, { connectionId, tables })

// ---- 治理审计(§5.6):对齐合并/知识缺口/脱敏候选(批次收尾) ----

export interface AlignmentCandidate {
  domainId: string
  domainName: string
  kind: string // 重名 | 包含 | 同源绑定
  keepId: string
  keepName: string
  mergeId: string
  mergeName: string
  reason: string
  sharedAttrs: number
}

export interface Gap {
  kind: string
  severity: 'high' | 'mid' | 'low'
  domainId: string
  domainName: string
  targetId: string
  title: string
  suggestion: string
  goTo: string
}

export interface MaskCandidate {
  domainId: string
  domainName: string
  objectId: string
  objectName: string
  attrId: string
  attrName: string
  bind: string
  suggest: 'mask' | 'hash'
  reason: string
}

export const listAlignments = () => get<{ candidates: AlignmentCandidate[] }>(`${BASE}/governance/alignments`)
export const mergeObjects = (keepId: string, mergeId: string) =>
  post<OntObject>(`${BASE}/governance/merge`, { keepId, mergeId })
export const listGaps = () => get<{ gaps: Gap[] }>(`${BASE}/governance/gaps`)
export const listMaskCandidates = () => get<{ candidates: MaskCandidate[] }>(`${BASE}/governance/mask-candidates`)
export const setAttrMask = (attrId: string, mask: '' | 'mask' | 'hash') =>
  put<Attribute>(`${BASE}/attributes/${attrId}`, { mask })

// ---- 版本对比 / 导入导出(v1.9) ----

export interface DiffList {
  added: string[]
  removed: string[]
  changed: string[]
}

export interface VersionDiff {
  fromVersion: string
  toVersion: string
  objects: DiffList
  relations: DiffList
  attributes: DiffList
  actions: DiffList
}

export const compareVersions = (aId: string, bId: string) =>
  get<VersionDiff>(`${BASE}/versions/${aId}/compare/${bId}`)

export const exportDomain = async (id: string) => {
  const blob = await getDown(`${BASE}/domains/${id}/export`)
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = `ontology-export-${id}.json`
  a.click()
  URL.revokeObjectURL(url)
}

// ---- 概念对齐建议(引擎优先,内置标准词表回退) ----
export interface AlignmentSuggestion {
  objectId: string
  objectName: string
  domainId: string
  domainName: string
  targetIRI: string
  targetLabel: string
  similarity: number
  note: string
  source: 'engine' | 'builtin'
}
export const alignmentSuggest = () => get<{ suggestions: AlignmentSuggestion[] }>(`${BASE}/governance/alignment-suggest`)
export const adoptAlignment = (objectId: string, targetIRI: string) =>
  post<OntObject>(`${BASE}/governance/alignment-suggest/adopt`, { objectId, targetIRI })

export const downloadVersionSnapshot = async (v: Version) => {
  const blob = await getDown(`${BASE}/versions/${v.id}/snapshot`)
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = `snapshot-${v.version}.json`
  a.click()
  URL.revokeObjectURL(url)
}

export interface ImportCounts {
  new: number
  skipped: number
  updated: number
  detail: string[]
}

export interface ImportPreview {
  format: string
  domainName: string
  objects: ImportCounts
  attributes: ImportCounts
  relations: ImportCounts
  actions: ImportCounts
  metrics: ImportCounts
  vocabTerms: ImportCounts
  cqs: ImportCounts
  notes: string[]
}

export const previewImport = (domainId: string, format: string, content: string) =>
  post<ImportPreview>(`${BASE}/domains/${domainId}/import/preview`, { format, content, mode: 'preview' })
export const applyImport = (domainId: string, format: string, content: string) =>
  post<ImportPreview>(`${BASE}/domains/${domainId}/import`, { format, content, mode: 'apply' })
// 一步建域+导入:新环境拿导出包直接生成完整草稿域(域交接)
export const importNewDomain = (payload: { name?: string; description?: string; format: string; content: string }) =>
  post<{ domain: Domain; preview: ImportPreview }>(`${BASE}/governance/import-domain`, payload)

// ---- SPARQL 工作台(治理代理:白名单/LIMIT/缓存/审计在服务端) ----
export interface SparqlTemplate {
  id: string
  label: string
  query: string
}
export interface SparqlResult {
  columns: string[]
  rows: Record<string, unknown>[]
  total: number
  truncated: boolean
  cached: boolean
  elapsedMs: number
  scope: string
}
export const sparqlTemplates = () => get<SparqlTemplate[]>(`${BASE}/sparql/templates`)
export const domainSparql = (domainId: string, query: string) =>
  post<SparqlResult>(`${BASE}/domains/${domainId}/sparql`, { query })

// ---- 图谱探索(§5.4 纯本域子图) ----

export interface GraphNode {
  id: string
  name: string
  status: string
  sortGroup: string
  attrCount: number
  bindCount: number
}

export interface GraphEdge {
  id: string
  name: string
  fromId: string
  toId: string
  cardinality: string
  viaType: string
  status: string
}

export interface DomainGraph {
  domainId: string
  nodes: GraphNode[]
  edges: GraphEdge[]
}

export const domainGraph = (domainId: string) => get<DomainGraph>(`${BASE}/domains/${domainId}/graph`)
export const objectLiveSample = (objectId: string, limit = 10) =>
  get<{ source: string; sql: string; columns: string[]; rows: Record<string, unknown>[]; limited: boolean }>(
    `${BASE}/objects/${objectId}/live-sample?limit=${limit}`,
  )


// ---- 实例层(对象实例浏览器 + 实例级关系图,§5.4 实例级延伸) ----

export interface InstanceColumn {
  name: string
  column: string
  type: string
  mask: string
}

export interface InstancePage {
  source: string
  table: string
  sql: string
  columns: InstanceColumn[]
  rows: Record<string, unknown>[]
  total: number
  offset: number
  limit: number
  limited: boolean
  keyCol?: string
  nodeKeys?: string[]
}

export interface InstanceQueryParams {
  limit?: number
  offset?: number
  filterCol?: string
  filterOp?: string
  filterVal?: string
  orderBy?: string
  order?: string
}

export const objectInstances = (objectId: string, q: InstanceQueryParams = {}) => {
  const p = new URLSearchParams()
  if (q.limit != null) p.set('limit', String(q.limit))
  if (q.offset != null) p.set('offset', String(q.offset))
  if (q.filterCol) p.set('filterCol', q.filterCol)
  if (q.filterOp) p.set('filterOp', q.filterOp)
  if (q.filterVal) p.set('filterVal', q.filterVal)
  if (q.orderBy) p.set('orderBy', q.orderBy)
  if (q.order) p.set('order', q.order)
  const qs = p.toString()
  return get<InstancePage>(`${BASE}/objects/${objectId}/instances${qs ? '?' + qs : ''}`)
}

export interface InstanceNode {
  id: string
  objectId: string
  objectName: string
  label: string
  title: string
  center: boolean
}

export interface InstanceEdge {
  id: string
  relationId: string
  name: string
  fromNode: string
  toNode: string
  via: string
}

export interface InstanceGraph {
  objectId: string
  source: string
  nodes: InstanceNode[]
  edges: InstanceEdge[]
  skipped: string[]
}

export const objectInstanceGraph = (objectId: string, limit = 12) =>
  get<InstanceGraph>(`${BASE}/objects/${objectId}/instance-graph?limit=${limit}`)
// ---- 提案评论 + KB 抽取 ----

export interface ProposalComment {
  id: string
  proposalId: string
  userId: string
  userName: string
  content: string
  createdAt: string
}

export const listProposalComments = (proposalId: string) =>
  get<{ comments: ProposalComment[] }>(`${BASE}/proposals/${proposalId}/comments`)
export const addProposalComment = (proposalId: string, content: string) =>
  post<ProposalComment>(`${BASE}/proposals/${proposalId}/comments`, { content })


// 图谱两点路径追踪(限本域)
export const traceDomainPath = (domainId: string, fromId: string, toId: string) =>
  get<{ path: GraphNode[] }>(`${BASE}/domains/${domainId}/graph/path?from=${fromId}&to=${toId}`)

// ---- 治理审计 §5.6(v1.6):分级校验/可见性矩阵/决策链/缺口采纳 ----

export interface ViolationRow {
  level: 'BLOCKER' | '警告' | '提示'
  domainId: string
  domain: string
  target: string
  kind: string
  detail: string
  action: 'fix' | 'merge' | 'mask' | 'later' | 'advice'
  goTo: string
  objectId?: string
  attrId?: string
}

export interface ValidationReport {
  blockers: number
  warnings: number
  hints: number
  checkedAt: string | null
  rows: ViolationRow[]
  publishes: { at: string; passed: boolean; title: string; sub: string }[]
}

export const validationReport = () => get<ValidationReport>(`${BASE}/governance/validation-report`)

export const visibilityMatrix = () =>
  get<{ rows: { domain: string; object: string; admin: string; biz: string; agent: string; maskedN: number }[] }>(
    `${BASE}/governance/visibility-matrix`,
  )

export interface DecisionRow {
  id: string
  at: string
  kind: string
  title: string
  sub: string
  detail: Record<string, unknown>
}

export const decisions = () => get<{ decisions: DecisionRow[] }>(`${BASE}/governance/decisions`)
export const decisionReplay = (id: string) =>
  get<{ id: string; title: string; stages: [string, string][]; prov: string }>(
    `${BASE}/governance/decisions/${id}/replay`,
  )

export const adoptGap = (domainId: string, title: string, attributes: string[]) =>
  post<OntObject>(`${BASE}/governance/gaps/adopt`, { domainId, title, attributes })

// ---- 语义检索(§5.5 语义召回) ----

export interface SemanticHit {
  type: string // object|attribute|relation|metric|vocab_term|cq
  id: string
  name: string
  domainId: string
  text: string
  score: number
}

export const semanticSearch = (q: string, limit = 8) =>
  get<{ hits: SemanticHit[] }>(`${BASE}/search/semantic?q=${encodeURIComponent(q)}&limit=${limit}`)

export const cqSuggest = (question: string) =>
  get<{ suggestions: SemanticHit[] }>(`${BASE}/cq-suggest?question=${encodeURIComponent(question)}`)

export interface TraceHit {
  kind: string
  name: string
}

export const updateCQWithTrace = (id: string, b: Partial<CQ>, extraTrace: TraceHit[]) =>
  put<CQ>(`${BASE}/cqs/${id}`, { ...b, extraTrace })

// ---- 治理增强(借鉴 open_bkn):风险登记表 / 使用指南 / .bkn 导出 ----

export interface RiskType {
  id: string
  name: string
  level: string
  triggers: string
  policy: string
  status: string
  createdBy?: string
}

export const listRiskTypes = () => get<RiskType[]>(`${BASE}/risk-types`)
export const createRiskType = (b: Partial<RiskType>) => post<RiskType>(`${BASE}/risk-types`, b)
export const updateRiskType = (id: string, b: Partial<RiskType>) => put<RiskType>(`${BASE}/risk-types/${id}`, b)
export const deleteRiskType = (id: string) => del(`${BASE}/risk-types/${id}`)

export const getDomainSkill = (domainId: string, fresh = false) =>
  get<{ content: string; generated: boolean }>(`${BASE}/domains/${domainId}/skill${fresh ? '?fresh=1' : ''}`)
export const saveDomainSkill = (domainId: string, content: string) =>
  put<{ saved: boolean }>(`${BASE}/domains/${domainId}/skill`, { content })
export const exportDomainOntology = (domainId: string) =>
  getDown(`${BASE}/domains/${domainId}/export-ontology`)

// ---- 推演沙盘(参照 OntoFlow 沙盘推演模块) ----

export interface WorldKpi {
  target?: number
  op?: 'lte' | 'gte'
  name: string
  object: string
  attr: string
  agg: string // sum|count|avg
  unit?: string
}

export interface WorldConfig {
  tickMinutes: number
  samplePerObject: number
  kpis: WorldKpi[]
}

export interface EntityRisk {
  objectName: string
  entityKey: string
  label: string
  score: number
  reasons: string[]
}

export interface WorldPosture {
  status: 'normal' | 'watch' | 'alert'
  controllability: string
  health: string
  alerts: number
  summary: string
  risks: EntityRisk[]
}

export interface SimWorld {
  id: string
  domainId: string
  name: string
  status: 'active' | 'archived'
  tick: number
  simTime: string
  posture?: WorldPosture
  config?: WorldConfig
  retentionHours: number
  createdBy?: string
  updatedAt?: string
}

export interface RuleViolation {
  rule: string
  attr: string
  value: string
  op: string
  thresh: string
  tick: number
}

export interface SandboxEntity {
  id: string
  objectName: string
  entityKey: string
  label: string
  attrs: Record<string, any>
  violations: RuleViolation[]
}

export interface SimEvent {
  id: string
  tickDue: number
  kind: 'action' | 'rule'
  deadline: boolean
  payload: { actionId?: string; params?: Record<string, any>; entityKey?: string; summary?: string; hits?: number }
  status: 'pending' | 'executed' | 'cancelled'
  createdBy?: string
}

export interface SimEffect {
  id: string
  tick: number
  level: 'L1' | 'L2'
  actionId: string
  ruleId: string
  entityRefs: { object?: string; entityKey?: string; via?: string; delta?: string }
  before?: Record<string, any>
  after?: Record<string, any>
  detail?: { action?: string; rule?: string; desc?: string; error?: string; summary?: string }
}

export interface SimRule {
  id?: string
  domainId?: string
  name: string
  enabled: boolean
  priority?: number
  cooldownTicks?: number
  whenObject: string
  whenAttr: string
  whenOp: string
  whenValue: string
  thenObject: string
  thenAttr: string
  thenEffect: string
  thenValue: string
  viaRelation?: string
  delayTicks: number
  note?: string
}

export interface SimCheckpoint {
  id: string
  name: string
  tick: number
  createdAt: string
}

export interface KpiHistRow {
  tick: number
  values: Record<string, number>
}

export interface WorldState {
  world: SimWorld
  entities: SandboxEntity[]
  posture: WorldPosture
  pendingEvents: SimEvent[]
  recentEffects: SimEffect[]
  config: WorldConfig
  kpiHist: KpiHistRow[]
  tickMinutes: number
}

export interface SimApplyResult {
  actionId: string
  tick: number
  effects: Array<{ entityId?: string; refs: { object?: string; entityKey?: string }; before?: Record<string, any>; after?: Record<string, any>; detail?: Record<string, any> }>
  observation: string[]
  propagated: number
}

const SB = `${BASE}/sandbox`

export const listWorlds = () => get<SimWorld[]>(`${SB}/worlds`)
export const createWorld = (b: { domainId: string; name?: string; config?: Partial<WorldConfig> }) => post<SimWorld>(`${SB}/worlds`, b)
export const getWorldState = (id: string) => get<WorldState>(`${SB}/worlds/${id}`)
export const stepWorld = (id: string, n: number) => post<SimWorld>(`${SB}/worlds/${id}/step`, { n })
export const worldEntities = (id: string, object?: string) =>
  get<SandboxEntity[]>(`${SB}/worlds/${id}/entities${object ? `?object=${encodeURIComponent(object)}` : ''}`)
export const previewSimAction = (id: string, actionId: string, b: { params: Record<string, any>; entityKey?: string }) =>
  post<SimApplyResult>(`${SB}/worlds/${id}/preview/${actionId}`, b)
export const applySimAction = (id: string, actionId: string, b: { params: Record<string, any>; entityKey?: string }) =>
  post<SimApplyResult>(`${SB}/worlds/${id}/apply/${actionId}`, b)
export const listSimEvents = (id: string) => get<SimEvent[]>(`${SB}/worlds/${id}/events`)
export const scheduleSimEvent = (id: string, b: { actionId: string; params?: Record<string, any>; entityKey?: string; tickDue: number; deadline?: boolean }) =>
  post<SimEvent>(`${SB}/worlds/${id}/events`, b)
export const cancelSimEvent = (worldId: string, eventId: string) => del(`${SB}/events/${eventId}?worldId=${worldId}`)
export const listCheckpoints = (id: string) => get<SimCheckpoint[]>(`${SB}/worlds/${id}/checkpoints`)
export const saveCheckpoint = (id: string, name?: string) => post<SimCheckpoint>(`${SB}/worlds/${id}/checkpoints`, { name })
export const restoreCheckpoint = (id: string, cid: string) => post<SimWorld>(`${SB}/worlds/${id}/checkpoints/${cid}/restore`, {})
export const compareCheckpoints = (id: string, a: string, b: string) =>
  post<{ a: { name: string; tick: number; posture: WorldPosture }; b: { name: string; tick: number; posture: WorldPosture }; diffs: Array<Record<string, any>> }>(
    `${SB}/worlds/${id}/compare`, { a, b })
export const worldGraph = (id: string) => get<{ nodes: Array<{ id: string; name: string; entities: number; violate: number }>; edges: Array<{ id: string; name: string; from: string; to: string }>; tick: number }>(`${SB}/worlds/${id}/graph`)
export const worldPropagation = (id: string, from = 0, to = 0) =>
  get<{ nodes: Array<{ id: string; kind: string; label: string; tick?: number; change?: string }>; edges: Array<{ id: string; from: string; to: string; name: string; tick: number; level: string; desc?: string }>; fromTick: number; toTick: number }>(
    `${SB}/worlds/${id}/propagation?from=${from}&to=${to}`)
export const updateWorldKpis = (id: string, kpis: WorldKpi[]) => put<SimWorld>(`${SB}/worlds/${id}/kpis`, { kpis })
export const archiveWorld = (id: string) => post(`${SB}/worlds/${id}/archive`, {})

export const listSimRules = (domainId: string) => get<SimRule[]>(`${BASE}/domains/${domainId}/sim-rules`)
export const suggestSimRules = (domainId: string) => get<SimRule[]>(`${BASE}/domains/${domainId}/sim-rules/suggest`)
export const saveSimRule = (domainId: string, r: SimRule) => post<SimRule>(`${BASE}/domains/${domainId}/sim-rules`, r)
export const updateSimRule = (id: string, r: SimRule) => put<SimRule>(`${BASE}/sim-rules/${id}`, r)
export const deleteSimRule = (id: string) => del(`${BASE}/sim-rules/${id}`)

// ---- 孪生应用(参照 OntoFlow 孪生大屏) ----

export interface TwinWidgetBinding {
  kind: 'stat' | 'chart' | 'alarm' | 'graph' | 'scene' | 'table' | 'ring'
  object?: string
  filters?: Record<string, string>
  limit?: number
  attr?: string
  agg?: string // sum|count|avg|none
  series?: string[]
  breakdownAttr?: string // stat 分档统计(按该属性值分组计数)
  alarmAttr?: string
  alarmOp?: string
  alarmValue?: string
}

export interface TwinWidget {
  i: string
  type: 'stat' | 'chart' | 'alarm' | 'graph' | 'scene' | 'table' | 'ring'
  title: string
  x: number
  y: number
  w: number
  h: number
  binding: TwinWidgetBinding
  options?: Record<string, any>
  static?: boolean
}

export interface TwinPageCfg {
  key: string
  title: string
  widgets: TwinWidget[]
}

export interface TwinBoard {
  id: string
  domainId: string
  title: string
  description?: string
  pages: TwinPageCfg[] | any
  refreshSec: number
  status: 'draft' | 'published'
  publishedAt?: string
  createdBy?: string
  updatedAt?: string
}

export interface TwinDataReq { widgetId: string; binding: TwinWidgetBinding }
export interface TwinDataItem {
  widgetId: string
  kind: string
  source?: string
  value?: any
  breakdown?: Record<string, any>
  rows?: Array<Record<string, any>>
  columns?: string[]
  total?: number
  alerts?: number
  graph?: any
  error?: string
}

const TB = `${BASE}/twin`

export const listTwinBoards = () => get<TwinBoard[]>(`${TB}/boards`)
export const getTwinBoard = (id: string) => get<TwinBoard>(`${TB}/boards/${id}`)
export const saveTwinBoard = (b: Partial<TwinBoard> & { pages: TwinPageCfg[] }) => {
  const id = b.id ? `/${b.id}` : ''
  const fn = b.id ? put<TwinBoard> : post<TwinBoard>
  return fn(`${TB}/boards${id}`, { ...b, pages: JSON.parse(JSON.stringify(b.pages)) })
}
export const publishTwinBoard = (id: string) => post<TwinBoard>(`${TB}/boards/${id}/publish`, {})
export const revokeTwinBoard = (id: string) => post(`${TB}/boards/${id}/revoke`, {})
export const deleteTwinBoard = (id: string) => del(`${TB}/boards/${id}`)
export const listTwinTrash = () => get<TwinBoard[]>(`${TB}/trash`)
export const restoreTwinBoard = (id: string) => post<TwinBoard>(`${TB}/boards/${id}/restore`, {})
export const purgeTwinBoard = (id: string) => del(`${TB}/boards/${id}/purge`)
export const listTwinTemplates = () => get<Array<{ id: string; title: string; description: string; widgets: number }>>(`${TB}/templates`)
export const createTwinFromTemplate = (b: { templateId: string; domainId: string; title: string }) =>
  post<TwinBoard>(`${TB}/boards/from-template`, b)
export const twinBoardData = (id: string, requests: TwinDataReq[]) =>
  post<TwinDataItem[]>(`${TB}/boards/${id}/data`, { requests })
