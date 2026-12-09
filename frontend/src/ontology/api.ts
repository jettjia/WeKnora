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
  /** 投影摘要:degraded 或引擎确认代次落后时,总览页顶部横幅提示(C1 自愈) */
  projection?: {
    status: string
    errorCode?: string
    version?: string
    generation: number
    confirmedVersion?: string
    confirmedGeneration: number
  }
}

export const getOverview = () => get<Overview>(`${BASE}/overview`)

// ---- 提问遥测回收（进化#2/#3） ----
export interface QuestionLogFrequency {
  value: string
  count: number
}

export interface QuestionLogSuggestion {
  id?: string
  type: 'semantic_mismatch' | 'missing_search_term' | 'coverage_gap' | 'refusal' | 'empty_result'
  question?: string
  searchTerm?: string
  objectId?: string
  domainIds?: string[]
  errorCode?: string
  count: number
  reason: string
  action: string
  status?: 'pending' | 'in_progress' | 'accepted' | 'dismissed'
  note?: string
  handledAt?: string
  handledBy?: string
}

export interface QuestionLogHarvest {
  totalCalls: number
  topQuestions: QuestionLogFrequency[]
  topSearchTerms: QuestionLogFrequency[]
  topObjects: QuestionLogFrequency[]
  refusals: QuestionLogFrequency[]
  suggestions: QuestionLogSuggestion[]
  since: string
}

export const getQuestionLogHarvest = (days = 30) => get<QuestionLogHarvest>(`${BASE}/question-log/harvest?days=${days}`)

export const updateHarvestSuggestion = (id: string, body: { status: QuestionLogSuggestion['status']; note?: string }) =>
  post<null>(`${BASE}/question-log/suggestions/${encodeURIComponent(id)}`, body)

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

// ---- Cube: stable-ID contracts only; never forward raw Cube arguments ----
export interface CubeMetricMapping {
  metricId: string
  aggregation: 'count' | 'sum' | 'avg' | 'min' | 'max'
  attributeId: string
}
export interface CubeJoinMapping {
  relationId: string
  toObjectId: string
  fromAttributeId: string
  toAttributeId: string
  relationship: 'many_to_one' | 'one_to_many' | 'one_to_one'
}
export interface CubeMappingDefinition {
  primaryKeyAttributeIds: string[]
  metrics: CubeMetricMapping[]
  joins: CubeJoinMapping[]
}
export interface CubeMappingResponse { objectId: string; definition: CubeMappingDefinition | null }
export interface CubeRowFilter {
  attributeId: string
  operator: 'equals' | 'notEquals' | 'gt' | 'gte' | 'lt' | 'lte' | 'inDateRange'
  values: string[]
}
export interface CubePolicyDefinition {
  format: 1
  attributeIds: string[]
  metricIds: string[]
  allowAll: boolean
  filters: CubeRowFilter[]
  // Many-to-one / one-to-one Cube joins whose target row scope this policy
  // also enforces. Omitted (not empty) unless the policy enables inheritance.
  inheritRelationIds?: string[]
}
export interface CubeBusinessQuery {
  kind: 'detail' | 'aggregate'
  objectId: string
  attributeIds?: string[]
  metricIds?: string[]
  groupByIds?: string[]
  filters?: CubeRowFilter[]
  order?: { memberId: string; direction: 'asc' | 'desc' }[]
  relationIds?: string[]
  timeDimension?: { attributeId: string; dateRange?: string[]; granularity?: string }
  limit?: number
  offset?: number
}
export interface CubeCompileObservation {
  modelVersionId: string
  artifactId: string
  policyRevision: string
  bindingRevision: string
  effectiveHash: string
  status: 'static-ready' | 'compiled' | 'error'
  code: 'not_observed' | 'metadata_match' | 'artifact_store_failed' | 'metadata_unavailable' | 'metadata_failed' | 'metadata_mismatch'
  storeMode: 'publication_snapshot' | 'artifact_store'
  modelCount: number
  memberCount: number
  evidence: 'metadata_only'
  observedAt?: string
}
export const getCubePublicationStatus = (versionId: string) => get<CubeCompileObservation>(`${BASE}/versions/${encodeURIComponent(versionId)}/cube-status`)
export const verifyCubePublication = (versionId: string) => post<CubeCompileObservation>(`${BASE}/versions/${encodeURIComponent(versionId)}/cube-verify`, {})

export interface CubeQueryResult {
  columns: string[]
  rows: Record<string, unknown>[]
  source: string
  elapsed: string
  metadata: {
    executor: string; artifactId: string; modelVersionId: string
    coverage: 'unknown' | 'partial'; returnedRows: number; truncated: boolean; observedAt: string
  }
}
const cubeID = (id: string) => encodeURIComponent(id)
export const getCubeObjectMapping = (objectId: string) => get<CubeMappingResponse>(`${BASE}/objects/${cubeID(objectId)}/cube-mapping`)
export const saveCubeObjectMapping = (objectId: string, definition: CubeMappingDefinition) => put<CubeMappingResponse>(`${BASE}/objects/${cubeID(objectId)}/cube-mapping`, definition)
export const saveCubeReadPolicy = (objectId: string, subjectUserId: string, definition: CubePolicyDefinition) =>
  put<{ objectId: string; userId: string; definition: CubePolicyDefinition }>(`${BASE}/objects/${cubeID(objectId)}/cube-policies/${cubeID(subjectUserId)}`, definition)
export const revokeCubeReadPolicy = (objectId: string, subjectUserId: string) =>
  del<{ revoked: true }>(`${BASE}/objects/${cubeID(objectId)}/cube-policies/${cubeID(subjectUserId)}`)
export const queryCubeDomain = (domainId: string, query: CubeBusinessQuery) => post<CubeQueryResult>(`${BASE}/domains/${cubeID(domainId)}/cube-query`, query)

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
  status: 'pending' | 'approved' | 'rejected' | 'success' | 'failed' | 'executing' | 'unknown'
  contractVersion?: number
  contractHash?: string
  modelVersionId?: string
  modelVersion?: string
  contractSource?: string
  attemptId?: string
  attemptCount?: number
  outcome?: string
  retryable?: boolean
  canApprove?: boolean
  canRetry?: boolean
  executionBlockReason?: string
  requestVia: string
  requestedBy: string
  approverName: string
  approveComment: string
  executedAt: string | null
  result: Record<string, unknown> | null
  createdAt: string
}

// Run previews never expose a raw execution contract, credentials or target URL.
export interface RunPreview {
  binding?: string
  targetSummary?: string
  definitionSource?: string
  dataSource?: string
  currentData?: boolean
  modelVersionId?: string
  modelVersion?: string
  contractHash?: string
  params?: Record<string, unknown> | null
  conditions?: ActionCondition[] | null
  impact?: string
  riskPolicy?: RiskTypePolicy | null
  executable?: boolean
  blockReason?: string
  error?: string
  method?: string
  before?: Record<string, unknown>
  after?: Record<string, unknown>
}

export const getActionRun = (id: string) => get<ActionRun>(`${BASE}/action-runs/${id}`)
export const previewRun = (id: string) => get<RunPreview>(`${BASE}/action-runs/${id}/preview`)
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
  post<{ uri: string; conforms: boolean; validationMode: 'model_only' | 'data'; message?: string; source?: string; detail?: string; status?: string }>(`${BASE}/domains/${domainId}/validate`, {})

// ---- 能力问题 ----

export interface TraceHit {
  kind: string
  name: string
}

export interface CQVerificationSpec {
  format: 1
  kind: 'object_query'
  objectId: string
  filters: { attributeId: string; value: string }[]
  limit: number
  assertions: { kind: 'non_empty' | 'column_present' | 'sample_min_rows'; attributeId?: string; minimum?: number }[]
}

export type CapabilityReadiness = 'ready' | 'blocked' | 'unsupported' | 'unconfirmed' | 'not_configured'
export interface CapabilityItem {
  id: string
  kind: string
  name: string
  defined: boolean
  readiness: CapabilityReadiness
  code: string
  detail: string
  objectId?: string
  identity?: string
  /** 仅连接类 unconfirmed 条目携带:探测端点据此做一次真实握手 */
  connectionId?: string
}
export interface CapabilityReport {
  source: 'workspace' | 'published'
  domainId: string
  modelVersionId?: string
  modelVersion?: string
  items: CapabilityItem[]
  checkedAt: string
}
export interface CQValidationRun {
  id: string
  cqId: string
  domainId: string
  objectId: string
  specHash: string
  modelVersionId: string
  modelVersion: string
  dependencyHash: string
  status: 'passed' | 'assertion_failed' | 'unsupported' | 'blocked' | 'source_error' | 'stale'
  errorCode?: string
  checks: { kind: string; attributeId?: string; passed: boolean; code: string }[]
  sampleRows: number
  sampleLimit: number
  elapsedMs: number
  requestedBy: string
  createdAt: string
  applicable: boolean
  staleReason?: string
}
export const getCapabilities = (domainId: string, source: CapabilityReport['source'] = 'workspace', versionId?: string) =>
  get<CapabilityReport>(`${BASE}/domains/${encodeURIComponent(domainId)}/capabilities?${new URLSearchParams({ source, ...(source === 'published' && versionId ? { versionId } : {}) })}`)
// 探测:对连接类 unconfirmed 条目做一次真实握手(不读业务行),返回刷新后的报告。
export const probeCapabilities = (domainId: string, source: CapabilityReport['source'] = 'workspace', versionId?: string) =>
  post<{ report: CapabilityReport; probed: number }>(`${BASE}/domains/${encodeURIComponent(domainId)}/capabilities/probe?${new URLSearchParams({ source, ...(source === 'published' && versionId ? { versionId } : {}) })}`, {})
// The server chooses the latest published specification. Never submit a workspace plan here.
export const verifyCQ = (id: string) => post<CQValidationRun>(`${BASE}/cqs/${encodeURIComponent(id)}/verify`, {})
export const listCQValidationRuns = (id: string, limit = 20, offset = 0) =>
  get<{ items: CQValidationRun[]; total: number }>(`${BASE}/cqs/${encodeURIComponent(id)}/validation-runs?limit=${limit}&offset=${offset}`)

export interface CQ {
  id: string
  domainId: string
  question: string
  priority: string
  category: string
  status: 'ok' | 'part' | 'no'
  trace: TraceHit[]
  note: string
  verificationSpec?: CQVerificationSpec | null
}

// M1 验证规格批量生成（质量门：正向真实数据 + 阴性对照，双过判废）。
export interface CQGenerationOutcome {
  cqId: string
  question: string
  outcome: 'verified' | 'invalid_spec' | 'negative_control_failed' | 'data_mismatch' | 'source_error' | 'generator_error'
  reason?: string
}
export interface CQGenerationReport {
  total: number
  verified: number
  rejectedSpec: number
  doublePass: number
  dataMismatch: number
  sourceError: number
  generatorError: number
  captureRate: number
  outcomes: CQGenerationOutcome[]
}
export const generateCQVerifications = (domainId: string, cqIds?: string[]) =>
  post<CQGenerationReport>(`${BASE}/domains/${domainId}/cqs/verification/generate`, { cqIds })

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
export interface ProjectionState {
  key: string
  generation: number
  versionId: string
  version: string
  snapshotHash: string
  payloadHash: string
  confirmedGeneration: number
  confirmedVersionId: string
  status: 'synced' | 'degraded' | 'pending' | 'unsupported'
  errorCode?: string
  updatedAt: string
}
export interface PublishBlocker {
  section: string
  name: string
  reason: string
  goTo: string
  id: string
}

export interface PublishResult {
  version: string
  semverKind: string
  contentHash: string
  blockers: PublishBlocker[]
  published: boolean
  projected: boolean
  projectionStatus?: ProjectionState['status']
  projectionError?: string
  generation?: number
}
export const projectionStatus = () => get<ProjectionState>(`${BASE}/projection/status`)
export const retryProjection = () => post<ProjectionState>(`${BASE}/projection/retry`, {})
export const publishVersion = (changelog: string) =>
  post<PublishResult>(
    `${BASE}/versions/publish`, { changelog },
  )
export const rollbackVersion = (id: string) => post<Version>(`${BASE}/versions/${id}/rollback`, {})

// ---- 数据连接 ----

export interface SnapshotColumn {
  name: string
  data_type: string
  column_type?: string
  comment?: string
  primary_key: boolean
  nullable: boolean
}

export interface SnapshotForeignKey {
  name: string
  columns: string[]
  ref_schema?: string
  ref_table: string
  ref_columns: string[]
}

export interface SnapshotTable {
  schema: string
  name: string
  comment?: string
  columns: SnapshotColumn[]
  foreign_keys?: SnapshotForeignKey[]
}

export interface TablePreview {
  schema: string
  name: string
  comment?: string
}

export interface TablePreviewPage {
  tables: TablePreview[]
  total: number
  page: number
  pageSize: number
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
  addedColumns?: string[]
  removedColumns?: string[]
  affectedBindings?: StructureAffectedBinding[]
  needsFix: boolean
  summary: string
}

export interface StructureAffectedBinding {
  attributeId: string
  attributeName: string
  objectId: string
  objectName: string
  reason: 'table_removed' | 'column_removed' | 'column_type_changed'
}

export const listConnections = () => get<Connection[]>(`${BASE}/connections`)
export interface PickerConnection {
  id: string
  name: string
  kind: string
  status: string
  dbType: string
  database: string
  structure: SnapshotTable[] | null
}

export const connectionsForPicker = () =>
  get<PickerConnection[]>(`${BASE}/connections/for-picker`)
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
export const listTablePreviews = (
  id: string, search = '', page = 1, pageSize = 20
) => get<TablePreviewPage>(
  `${BASE}/connections/${encodeURIComponent(id)}/table-previews` +
  `?search=${encodeURIComponent(search)}&page=${page}&pageSize=${pageSize}`
)

export const refreshStructure = (id: string, tables?: string[]) =>
  post<{ connection: Connection; diff: StructureDiff }>(
    `${BASE}/connections/${encodeURIComponent(id)}/refresh-structure`,
    { tables: tables || [] },
    { timeout: 180000 }
  )
export interface StructureCheck {
  id: string
  tenantId: number
  connectionId: string
  checkedBy: string
  checkedAt: string
  snapshotHash: string
  status: 'ok' | 'failed'
  failureCode?: string
  diff: StructureDiff
}
export const listStructureChecks = (id: string) =>
  get<StructureCheck[]>(`${BASE}/connections/${id}/structure-checks`)
export interface StructureDriftEvent {
  id: string
  connectionId: string
  attributeId: string
  objectId: string
  sourcePath: string
  driftType: string
  status: 'active' | 'resolved'
  firstSeenAt: string
  lastSeenAt: string
  resolvedAt?: string
  resolution?: string
}
export const listStructureDrifts = (id: string) =>
  get<StructureDriftEvent[]>(`${BASE}/connections/${id}/structure-drifts`)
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

// ---- AI 起草(批次 7) ----

export const aiDraft = (domainId: string, connectionId: string, tables?: string[]) =>
  post<{ count: number }>(`${BASE}/domains/${domainId}/ai-draft`, { connectionId, tables })

export interface AutoDraftAttribute {
  column: string
  name: string
  type: string
  bind: string
  note?: string
  required: boolean
  primaryKey?: boolean
  sensitive?: boolean
  attributeId?: string
  existingAttributeId?: string
  action: 'create' | 'existing' | 'skip'
}

export interface AutoDraftObject {
  table: string
  schema?: string
  name: string
  alias?: string
  description?: string
  objectId?: string
  existingObjectId?: string
  action: 'create' | 'existing' | 'skip'
  attributes: AutoDraftAttribute[]
}

export interface AutoDraftRelation {
  name: string
  fromObject: string
  toObject: string
  fromObjectId?: string
  toObjectId?: string
  fromTable: string
  toTable: string
  cardinality: string
  viaType: string
  viaNote: string
  description?: string
  relationId?: string
  existingRelationId?: string
  action: 'create' | 'existing' | 'skip'
}

export interface AutoDraftIssue {
  level: 'blocker' | 'warning'
  code: string
  message: string
  table?: string
  column?: string
}

export interface AutoDraftCounts {
  tables: number
  objectsNew: number
  objectsExisting: number
  attributesNew: number
  attributesExisting: number
  relationsNew: number
  relationsExisting: number
  blockers: number
  warnings: number
}

export interface AutoDraftPlan {
  connectionId: string
  connectionName: string
  domainId: string
  domainName: string
  tables: string[]
  objects: AutoDraftObject[]
  relations: AutoDraftRelation[]
  candidates?: AutoDraftCandidateRelation[]
  issues: AutoDraftIssue[]
  counts: AutoDraftCounts
  planHash: string
}

export const previewAutoDraft = (domainId: string, connectionId: string, tables?: string[]) =>
  post<AutoDraftPlan>(`${BASE}/domains/${domainId}/auto-draft/preview`, { connectionId, tables })

export const applyAutoDraft = (domainId: string, connectionId: string, planHash: string, tables?: string[]) =>
  post<AutoDraftPlan>(`${BASE}/domains/${domainId}/auto-draft/apply`, { connectionId, tables, planHash })

// 命名约定候选关系（*_id 推断）：只进预览，采纳走独立端点
export interface AutoDraftCandidateRelation {
  sourceTable: string
  sourceColumn: string
  sourceColumnNote?: string
  targetTable: string
  targetColumn: string
  fromObject: string
  toObject: string
  cardinality: string
  reason?: string
}

export const applyAutoDraftCandidates = (domainId: string, connectionId: string, planHash: string, picks: AutoDraftCandidateRelation[], tables?: string[]) =>
  post<{ created: number }>(`${BASE}/domains/${domainId}/auto-draft/candidates/apply`, { connectionId, tables, planHash, picks })

// ---- 治理审计(§5.6):对齐合并/知识缺口/脱敏候选(批次收尾) ----

export interface AlignmentCandidate {
  candidateId?: string
  domainId: string
  domainName: string
  kind: string // 重名 | 包含 | 同源绑定 | 语义
  keepId: string
  keepName: string
  mergeId: string
  mergeName: string
  reason: string
  sharedAttrs: number
  similarity?: number
  confidence?: number
  reasons?: string[]
  source?: string
  status?: string
}

export interface EntityAlignment {
  id: string
  tenantId: number
  domainId: string
  domainName: string
  keepObjectId: string
  mergeObjectId: string
  keepObjectName: string
  mergeObjectName: string
  similarity: number
  confidence: number
  reasons: string[]
  status: 'candidate' | 'adopted' | 'rejected'
  adoptedBy?: string
  adoptedAt?: string
  rejectedBy?: string
  rejectedAt?: string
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
export const adoptEntityAlignment = (alignmentId: string) =>
  post<OntObject>(`${BASE}/governance/entity-alignments/${alignmentId}/adopt`, {})
export const rejectEntityAlignment = (alignmentId: string) =>
  post<EntityAlignment>(`${BASE}/governance/entity-alignments/${alignmentId}/reject`, {})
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
// ---- KB 抽取 ----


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
  createdAt?: string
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
export const createForkWorld = async (fromAuditId: string, name?: string) => {
  const r = await post<SandboxForkResult>(`${SB}/worlds`, { fromAuditId, name })
  return r?.world ? r : ({ world: r as unknown as SimWorld, action: undefined, forked: false })
}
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
  post<{ a: { name: string; tick: number; posture: WorldPosture }; b: { name: string; tick: number; posture: WorldPosture }; diffs: Array<Record<string, any>>; kpi?: Array<{ name: string; target?: number; from?: number; to?: number; delta?: number }> }>(
    `${SB}/worlds/${id}/compare`, { a, b })
export const worldGraph = (id: string) => get<{ nodes: Array<{ id: string; name: string; entities: number; violate: number }>; edges: Array<{ id: string; name: string; from: string; to: string }>; tick: number }>(`${SB}/worlds/${id}/graph`)
export const worldPropagation = (id: string, from = 0, to = 0) =>
  get<{ nodes: Array<{ id: string; kind: string; label: string; tick?: number; change?: string }>; edges: Array<{ id: string; from: string; to: string; name: string; tick: number; level: string; desc?: string }>; fromTick: number; toTick: number }>(
    `${SB}/worlds/${id}/propagation?from=${from}&to=${to}`)
export const updateWorldKpis = (id: string, kpis: WorldKpi[]) => put<SimWorld>(`${SB}/worlds/${id}/kpis`, { kpis })
export const archiveWorld = (id: string) => post(`${SB}/worlds/${id}/archive`, {})

// ---- 沙盘体验层:场景预设 / 假设注入 / 决策分叉 / 推演报告 ----
export interface SandboxScenarioStep {
  kind: string
  actionId?: string
  actionName?: string
  tickDue: number
  deadline?: boolean
  summary: string
}
export interface SandboxScenario {
  key: string
  title: string
  description: string
  ready: boolean
  missing?: string[]
  plan?: SandboxScenarioStep[]
  suggestedRule?: string
}
export const listSandboxScenarios = (domainId: string) => get<SandboxScenario[]>(`${BASE}/domains/${domainId}/sandbox-scenarios`)
export const applySandboxScenario = (domainId: string, key: string) =>
  post<{ world: SimWorld; applied: string[] }>(`${SB}/worlds/scenario`, { domainId, key })
export const applyHypothesis = (id: string, entityId: string, changes: Record<string, any>) =>
  post<SimApplyResult>(`${SB}/worlds/${id}/entities/${entityId}/hypothesis`, { changes })
export interface SandboxForkResult { world: SimWorld; action?: Action; forked?: boolean }
export const downloadSandboxReport = async (w: SimWorld) => {
  const blob = await getDown(`${SB}/worlds/${w.id}/report`)
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = `sandbox-report-${w.name || w.id}.md`
  a.click()
  URL.revokeObjectURL(url)
}

export const listSimRules = (domainId: string) => get<SimRule[]>(`${BASE}/domains/${domainId}/sim-rules`)
export const suggestSimRules = (domainId: string) => get<SimRule[]>(`${BASE}/domains/${domainId}/sim-rules/suggest`)
export const saveSimRule = (domainId: string, r: SimRule) => post<SimRule>(`${BASE}/domains/${domainId}/sim-rules`, r)
export const updateSimRule = (id: string, r: SimRule) => put<SimRule>(`${BASE}/sim-rules/${id}`, r)
export const deleteSimRule = (id: string) => del(`${BASE}/sim-rules/${id}`)

// ---- AI 数字孪生(AI Twin Studio):Scene Spec 为源,Version/Run 生命周期 ----

export interface TwinDataStats {
  entities: number
  objects: number
  relations: number
  alarms: number
  warns: number
  health: number
}

export interface TwinVersionSummary {
  id: string
  sceneId: string
  versionNo: number
  status: 'candidate' | 'in_review' | 'approved' | 'published' | 'rejected' | 'superseded'
  mode: 'spec' | 'html'
  rendererName: string
  rendererVersion: string
  prompt: string
  agentId: string
  agentName: string
  modelId: string
  skills?: string[]
  stats?: TwinDataStats
  dataAsOf?: string
  artifactFileName: string
  artifactSize: number
  artifactSha256: string
  specPresent: boolean
  createdBy: string
  createdAt: string
  publishedAt?: string
  publishedBy: string
}

export interface TwinVersionDetail extends TwinVersionSummary {
  spec?: Record<string, any>
  specSchemaVersion: string
  dataScope?: Record<string, any>
  generationRunId: string
  artifactSessionId: string
  artifactMessageId: string
  artifactIndex: number
  artifactHandle: string
  htmlSha256: string
}

export interface TwinScopeBinding {
  sectionId: string
  sectionType: string
  title?: string
  kind: string
  object?: string
  attributes?: string[]
  labelAttr?: string
  statusAttr?: string
  metric?: string
  window?: string
  relations?: string[]
  filter?: string
}

export interface TwinScopeView {
  versionId: string
  sceneId: string
  domainId: string
  domainName: string
  viewerRole: string
  viewMode: 'domain_grant' | 'scene_acl' | 'public_link' | string
  specPresent: boolean
  bindings: TwinScopeBinding[]
  dataPolicies?: Record<string, any>
  masking?: Record<string, any>
  stats?: TwinDataStats
  dataAsOf?: string
  warnings?: string[]
}

export interface TwinSceneSummary {
  id: string
  domainId: string
  domainName: string
  title: string
  description: string
  status: 'draft' | 'in_review' | 'approved' | 'published' | 'archived'
  visibility: 'domain_grant' | 'scene_acl' | 'private'
  currentVersionId: string
  createdBy: string
  createdAt: string
  updatedAt: string
  currentVersion?: TwinVersionSummary
  versionCount: number
  canEdit: boolean
  canReview: boolean
  canPublish: boolean
}

export interface TwinReview {
  id: string
  sceneId: string
  versionId: string
  action: 'submit' | 'approve' | 'reject'
  comment: string
  reviewerId: string
  createdAt: string
}

export interface TwinScenePermission {
  id: string
  sceneId: string
  subjectType: 'user' | string
  subjectId: string
  subjectName: string
  role: 'viewer' | 'editor' | string
  createdAt: string
}

export interface TwinSceneDetail extends TwinSceneSummary {
  versions: TwinVersionSummary[]
  reviews?: TwinReview[]
}

export interface TwinSceneShare {
  id: string
  sceneId: string
  versionId: string
  tokenPrefix: string
  status: 'active' | 'expired' | 'revoked'
  expiresAt: string
  revokedAt?: string
  lastAccessAt?: string
  accessCount: number
  createdBy: string
  createdAt: string
}

/** The raw token is returned exactly once at creation. */
export interface TwinSceneShareCreated extends TwinSceneShare {
  token: string
}

export interface TwinShareOpen {
  share: TwinSceneShare
  scene: TwinSceneSummary
  version: TwinVersionSummary
}

export interface TwinSceneSchedule {
  id: string
  sceneId: string
  cron: string
  refreshMode: 'data' | string
  enabled: boolean
  createdBy: string
  lastRunAt?: string
  nextRunAt?: string
  lastStatus: 'never' | 'ok' | 'error' | 'skipped'
  lastError?: string
  lastDataHash?: string
  lastEntities: number
  lastAlarms: number
  lastDurationMs: number
  lastChangeAt?: string
  runCount: number
  createdAt: string
  updatedAt: string
}

export interface TwinGenerationRun {
  id: string
  sceneId: string
  domainId: string
  agentId: string
  sessionId: string
  messageId: string
  mode: 'spec' | 'html'
  prompt: string
  skills?: string[]
  status: 'running' | 'adopted' | 'failed' | 'cancelled'
  origin?: 'client' | 'worker'
  error: string
  usage?: Record<string, any>
  artifactIndex: number
  startedAt: string
  finishedAt?: string
  createdBy: string
  createdAt: string
  updatedAt: string
  version?: TwinVersionSummary
}

export interface TwinDataObject {
  name: string
  alias?: string
  count: number
  alarmCount: number
  warnCount: number
  statusCounts?: Record<string, number>
  tone: string
  columns?: string[]
  rows?: Array<Record<string, any>>
}

export interface TwinData {
  schemaVersion: string
  sceneId: string
  sceneTitle: string
  domainId: string
  domainName: string
  generatedAt: string
  dataAsOf: string
  degraded?: boolean
  error?: string
  stats: TwinDataStats
  kpis: Array<{ id: string; label: string; value: number; unit?: string; tone?: string }>
  objects: TwinDataObject[]
  relations: Array<{ name: string; from: string; to: string }>
  statusBars: Array<{ status: string; count: number }>
}

const TB = `${BASE}/twin`

export const listTwinScenes = (domainId?: string) =>
  get<TwinSceneSummary[]>(`${TB}/scenes${domainId ? `?domainId=${encodeURIComponent(domainId)}` : ''}`)
export const createTwinScene = (b: { domainId: string; title?: string; description?: string }) =>
  post<TwinSceneSummary>(`${TB}/scenes`, b)
export const getTwinScene = (id: string) => get<TwinSceneDetail>(`${TB}/scenes/${id}`)
export const deleteTwinScene = (id: string) => del(`${TB}/scenes/${id}`)
export const setTwinSceneVisibility = (id: string, visibility: 'domain_grant' | 'scene_acl' | 'private') =>
  put<TwinSceneSummary>(`${TB}/scenes/${id}/visibility`, { visibility })
export const listTwinScenePermissions = (id: string) =>
  get<TwinScenePermission[]>(`${TB}/scenes/${id}/permissions`)
export const grantTwinScenePermission = (
  id: string,
  b: { subjectId: string; subjectName?: string; role: 'viewer' | 'editor' },
) => post<TwinScenePermission>(`${TB}/scenes/${id}/permissions`, { subjectType: 'user', ...b })
export const revokeTwinScenePermission = (id: string, permissionId: string) =>
  del(`${TB}/scenes/${id}/permissions/${permissionId}`)

export const listTwinSceneShares = (sceneId: string) =>
  get<TwinSceneShare[]>(`${TB}/scenes/${sceneId}/shares`)
export const createTwinSceneShare = (
  sceneId: string,
  b: { expiresInHours?: number; versionId?: string } = {},
) => post<TwinSceneShareCreated>(`${TB}/scenes/${sceneId}/shares`, b)
export const revokeTwinSceneShare = (shareId: string) => del(`${TB}/shares/${shareId}`)
/** The capability travels in a header; paths are written to access logs. */
const TWIN_SHARE_HEADER = 'X-Twin-Share-Token'
export const openTwinShare = (token: string) =>
  get<TwinShareOpen>(`${TB}/shares/open`, { headers: { [TWIN_SHARE_HEADER]: token } })
export async function getTwinShareHTML(token: string): Promise<string> {
  const blob = await getDown(`${TB}/shares/render`, { headers: { [TWIN_SHARE_HEADER]: token } })
  return blob.text()
}

export const listTwinSchedules = (sceneId: string) =>
  get<TwinSceneSchedule[]>(`${TB}/scenes/${sceneId}/schedules`)
export const createTwinSchedule = (
  sceneId: string,
  b: { cron: string; refreshMode?: 'data'; enabled?: boolean },
) => post<TwinSceneSchedule>(`${TB}/scenes/${sceneId}/schedules`, b)
export const updateTwinSchedule = (
  id: string,
  b: { cron?: string; refreshMode?: 'data'; enabled?: boolean },
) => put<TwinSceneSchedule>(`${TB}/schedules/${id}`, b)
export const deleteTwinSchedule = (id: string) => del(`${TB}/schedules/${id}`)
export const runTwinScheduleNow = (id: string) =>
  post<TwinSceneSchedule>(`${TB}/schedules/${id}/run`, {})

export const startTwinRun = (
  sceneId: string,
  b: { sessionId: string; agentId: string; skills: string[]; prompt: string; mode?: 'spec' | 'html' },
) => post<TwinGenerationRun>(`${TB}/scenes/${sceneId}/runs`, b)
/** Backend-executed run: no browser session, poll getTwinRun for status. */
export const startTwinRunAsync = (
  sceneId: string,
  b: { agentId: string; skills: string[]; prompt: string; mode?: 'spec' | 'html' },
) => post<TwinGenerationRun>(`${TB}/scenes/${sceneId}/runs/async`, b)
export const getTwinRun = (id: string) => get<TwinGenerationRun>(`${TB}/runs/${id}`)
export const listTwinRuns = (sceneId: string) =>
  get<TwinGenerationRun[]>(`${TB}/scenes/${sceneId}/runs`)
export const adoptTwinArtifact = (
  runId: string,
  b: {
    sessionId: string
    messageId: string
    artifactIndex: number
    html: string
    agentName?: string
    modelId?: string
    modelParams?: Record<string, any>
    usage?: Record<string, any>
  },
) => post<TwinVersionDetail>(`${TB}/runs/${runId}/adopt`, b)
export const failTwinRun = (runId: string, error: string) =>
  post<TwinGenerationRun>(`${TB}/runs/${runId}/fail`, { error })
export const cancelTwinRun = (runId: string) => post<TwinGenerationRun>(`${TB}/runs/${runId}/cancel`, {})

export const listTwinVersions = (sceneId: string) => get<TwinVersionSummary[]>(`${TB}/scenes/${sceneId}/versions`)
export const getTwinVersion = (id: string) => get<TwinVersionDetail>(`${TB}/versions/${id}`)
export const getTwinVersionScope = (id: string) => get<TwinScopeView>(`${TB}/versions/${id}/scope`)
export const submitTwinVersion = (id: string) => post<TwinVersionDetail>(`${TB}/versions/${id}/submit-review`, {})
export const approveTwinVersion = (id: string, comment = '') =>
  post<TwinVersionDetail>(`${TB}/versions/${id}/approve`, { comment })
export const rejectTwinVersion = (id: string, comment = '') =>
  post<TwinVersionDetail>(`${TB}/versions/${id}/reject`, { comment })
export const publishTwinVersion = (id: string) => post<TwinVersionDetail>(`${TB}/versions/${id}/publish`, {})
export const rollbackTwinScene = (sceneId: string, versionId: string) =>
  post<TwinVersionDetail>(`${TB}/scenes/${sceneId}/rollback`, { versionId })

/** Fetch rendered HTML through the authenticated API. The iframe uses srcdoc. */
export async function getTwinSceneHTML(sceneId: string): Promise<string> {
  const blob = await getDown(`${TB}/scenes/${sceneId}/render`)
  return blob.text()
}
export async function getTwinVersionHTML(versionId: string): Promise<string> {
  const blob = await getDown(`${TB}/versions/${versionId}/render`)
  return blob.text()
}
export const getTwinSceneData = (sceneId: string) => get<TwinData>(`${TB}/scenes/${sceneId}/data`)
export const getTwinVersionData = (versionId: string) => get<TwinData>(`${TB}/versions/${versionId}/data`)
