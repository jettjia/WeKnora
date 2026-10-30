// AI 数字孪生 Scene Spec v1 前端类型。
//
// 这里只描述协议，不做业务校验：服务端 internal/ontology/twinspec 是唯一
// 权威校验器。前端用它生成表单、展示 diff 和调用渲染接口。
// 规范文件：internal/ontology/twinspec/scene-spec.schema.json

export const SCENE_SPEC_VERSION = '1.0' as const
export const MAX_SPEC_BYTES = 256 * 1024
export const MAX_SECTIONS = 24
export const MAX_BINDINGS_PER_SECTION = 20
export const MAX_INTERACTIONS = 50
export const MAX_SKILLS = 20

export type SectionType =
  | 'kpi-grid'
  | 'status-board'
  | 'relation-topology'
  | 'alarm-list'
  | 'instance-table'
  | 'trend-chart'
  | 'distribution-chart'
  | 'text-note'
  | 'custom-html'

export type BindingKind =
  | 'metric'
  | 'metric_series'
  | 'object_set'
  | 'object_detail'
  | 'graph'
  | 'relation_list'

export type InteractionEvent = 'select' | 'click' | 'hover' | 'load'

export type InteractionCommand =
  | 'open-object'
  | 'filter'
  | 'drilldown'
  | 'ask-ai'
  | 'switch-scene'
  | 'refresh'
  | 'open-sandbox'
  | 'request-action'

export type FilterOp =
  | 'eq'
  | 'neq'
  | 'in'
  | 'not_in'
  | 'contains'
  | 'gt'
  | 'gte'
  | 'lt'
  | 'lte'
  | 'between'

export type ThresholdOp = 'gt' | 'gte' | 'lt' | 'lte' | 'eq' | 'neq'
export type Tone = 'ok' | 'warn' | 'alarm' | 'neutral'
export type FormatType = 'number' | 'percent' | 'currency' | 'duration' | 'date' | 'text'
export type Density = 'compact' | 'comfortable' | 'spacious'
export type ViewMode = 'domain_grant' | 'scene_acl' | 'public_link'
export type SkillRole = 'component' | 'analysis' | 'data' | 'action'
export type DesignSystem =
  | 'industrial-dark'
  | 'industrial-light'
  | 'neutral-dark'
  | 'neutral-light'

export interface SceneSpec {
  schemaVersion: typeof SCENE_SPEC_VERSION
  scene: SceneSpecScene
  layout: SceneSpecLayout
  sections: SceneSpecSection[]
  interactions?: SceneSpecInteraction[]
  dataPolicies: SceneSpecDataPolicies
  permissions: SceneSpecPermissions
  renderer: SceneSpecRenderer
  skills?: SceneSpecSkill[]
  theme?: SceneSpecTheme
  metadata?: SceneSpecMetadata
}

export interface SceneSpecScene {
  id: string
  name: string
  description?: string
  domainId: string
  domainName?: string
  tags?: string[]
}

export interface SceneSpecLayout {
  type: 'grid'
  columns?: number
  rowHeight?: number
  gap?: number
  density?: Density
  responsive?: {
    minWidth?: number
    maxWidth?: number
  }
}

export interface SceneSpecSection {
  id: string
  type: SectionType
  title?: string
  span?: number
  height?: number
  order?: number
  props?: Record<string, unknown>
  bindings?: SceneSpecBinding[]
  html?: string
}

export interface SceneSpecBinding {
  id: string
  kind: BindingKind
  ref?: string
  object?: string
  labelAttr?: string
  statusAttr?: string
  groupBy?: string
  attributes?: string[]
  rootObject?: string
  relations?: string[]
  depth?: number
  window?: string
  granularity?: 'hour' | 'day' | 'week' | 'month'
  filter?: SceneSpecFilter
  limit?: number
  format?: SceneSpecFormat
  thresholds?: SceneSpecThreshold[]
}

export interface SceneSpecFilter {
  field: string
  op: FilterOp
  value?: string | number | boolean | null
  values?: Array<string | number | boolean | null>
  min?: number
  max?: number
}

export interface SceneSpecFormat {
  type: FormatType
  precision?: number
  unit?: string
}

export interface SceneSpecThreshold {
  op: ThresholdOp
  value: number
  tone: Tone
  label?: string
}

export interface SceneSpecInteraction {
  id: string
  event: InteractionEvent
  source: string
  command: InteractionCommand
  target?: {
    object?: string
    idFrom?: 'selection' | 'binding' | 'field'
    field?: string
    section?: string
  }
  prompt?: string
  actionId?: string
  sceneId?: string
}

export interface SceneSpecDataPolicies {
  refresh: {
    mode: 'manual' | 'interval'
    intervalSeconds?: number
  }
  maxRowsPerSection?: number
  masking?: {
    policy?: 'field-level' | 'none'
    smallCellSuppression?: number
  }
  staleAfterSeconds?: number
}

export interface SceneSpecPermissions {
  view: {
    mode: ViewMode
  }
  interactions?: {
    drilldown?: boolean
    askAi?: boolean
    actions?: string[]
  }
}

export interface SceneSpecRenderer {
  name: string
  version: string
}

export interface SceneSpecSkill {
  name: string
  version?: string
  role?: SkillRole
}

export interface SceneSpecTheme {
  designSystem?: DesignSystem
  brand?: {
    logo?: string
    primaryColor?: string
  }
}

export interface SceneSpecMetadata {
  createdBy?: string
  createdAt?: string
  generator?: {
    agentId?: string
    modelId?: string
    promptTemplate?: string
  }
  notes?: string
}

/** 生成器的默认渲染器；与服务端 twinspec.Normalize 保持一致。 */
export const DEFAULT_RENDERER: SceneSpecRenderer = {
  name: 'twin-renderer',
  version: '1.0.0',
}

/** 生成器的默认数据策略；与服务端 twinspec.Normalize 保持一致。 */
export const DEFAULT_DATA_POLICIES: SceneSpecDataPolicies = {
  refresh: { mode: 'interval', intervalSeconds: 60 },
  maxRowsPerSection: 500,
  masking: { policy: 'field-level', smallCellSuppression: 5 },
  staleAfterSeconds: 120,
}