import type { Attribute, CubeBusinessQuery, CubeMappingDefinition, CubePolicyDefinition, Metric, ObjectDetail, Relation } from './api'

type CubeJoinMappingLike = { relationId: string; relationship: string }

export const cubeNumeric = (a: Attribute) => ['integer', 'decimal', 'number'].includes(a.type)
export const cubeBindable = (a: Attribute) => !!a.bind && ['string', 'enum', 'integer', 'decimal', 'number', 'boolean', 'date', 'datetime', 'time'].includes(a.type)
const unique = (ids: string[]) => new Set(ids).size === ids.length

// These are UI checks, not authorization. The server revalidates live grants,
// bindings, published membership and every selected field before execution.
export function cubeMappingError(d: CubeMappingDefinition, object: ObjectDetail, targets: Record<string, ObjectDetail>): string {
  const attrs = new Map(object.attributes.filter(cubeBindable).map(a => [a.id, a]))
  if (!d.primaryKeyAttributeIds.length || d.primaryKeyAttributeIds.length > 8 ||
    !unique(d.primaryKeyAttributeIds) || d.primaryKeyAttributeIds.some(id => !attrs.has(id))) return 'primaryRequired'
  if (d.metrics.length > 128 || !unique(d.metrics.map(m => m.metricId)) || d.metrics.some(m =>
    !object.metrics.some(x => x.id === m.metricId) || !['count', 'sum', 'avg', 'min', 'max'].includes(m.aggregation) ||
    (m.aggregation === 'count' ? m.attributeId !== '' : !attrs.has(m.attributeId) || !cubeNumeric(attrs.get(m.attributeId)!)))) return 'metricInvalid'
  if (d.joins.length > 32 || !unique(d.joins.map(j => j.relationId)) || !unique(d.joins.map(j => j.toObjectId))) return 'joinInvalid'
  for (const j of d.joins) {
    const relation = object.relations.find((r: Relation) => r.id === j.relationId && r.fromObjectId === object.id && r.toObjectId === j.toObjectId)
    const target = targets[j.toObjectId]
    const from = attrs.get(j.fromAttributeId)
    const to = target?.attributes.find(a => a.id === j.toAttributeId && cubeBindable(a))
    const family = (a: Attribute) => cubeNumeric(a) ? 'number' : ['date', 'datetime', 'time'].includes(a.type) ? 'time' : a.type === 'enum' ? 'string' : a.type
    if (!relation || !target || target.domainId !== object.domainId || target.id === object.id || !from || !to || family(from) !== family(to) ||
      !['many_to_one', 'one_to_many', 'one_to_one'].includes(j.relationship) ||
      (j.relationship !== 'many_to_one' && (d.primaryKeyAttributeIds.length !== 1 || j.fromAttributeId !== d.primaryKeyAttributeIds[0]))) return 'joinInvalid'
  }
  return ''
}

// Output-only members: granted masked attributes that may appear solely as
// detail columns. Filters, grouping, sorting and keys are checked against
// `allowed`, which excludes them.
export function cubePolicyError(subjectUserId: string, p: CubePolicyDefinition, attrs: Attribute[], metrics: Metric[], joins: CubeJoinMappingLike[] = []): string {
  if (!subjectUserId.trim() || subjectUserId.trim() !== subjectUserId || subjectUserId.length > 64) return 'subjectRequired'
  const allowed = new Set(attrs.filter(a => !a.mask).map(a => a.id))
  const inheritable = new Set(joins.filter(j => j.relationship === 'many_to_one' || j.relationship === 'one_to_one').map(j => j.relationId))
  const inherit = p.inheritRelationIds || []
  if (inherit.length > 8 || !unique(inherit) || inherit.some(id => !inheritable.has(id))) return 'inheritInvalid'
  // Grants accept masked attributes (detail output only); everything needing
  // the plain value — filters, grouping, sorting — is checked against `allowed`.
  const grantable = new Set(attrs.map(a => a.id))
  if (p.format !== 1 || !p.attributeIds.length || p.attributeIds.length > 256 || p.metricIds.length > 128 || !unique([...p.attributeIds, ...p.metricIds]) ||
    p.attributeIds.some(id => !grantable.has(id)) || p.metricIds.some(id => !metrics.some(m => m.id === id))) return 'grantsRequired'
  if (p.filters.length > 32 || p.allowAll === (p.filters.length > 0)) return 'scopeRequired'
  for (const f of p.filters) {
    if (!allowed.has(f.attributeId) || !['equals', 'notEquals', 'gt', 'gte', 'lt', 'lte', 'inDateRange'].includes(f.operator) ||
      !f.values.length || f.values.length > 50 || f.values.some(v => !v.trim() || v.length > 1024) ||
      (f.operator === 'inDateRange' && (f.values.length !== 2 || f.values.some(v => !Number.isFinite(Date.parse(v))) || f.values[0] > f.values[1]))) return 'filterInvalid'
  }
  return ''
}

export function cubeQueryError(q: CubeBusinessQuery, attrs: Attribute[], metrics: Metric[]): string {
  if (!q.objectId || !Number.isInteger(q.limit) || q.limit! < 1 || q.limit! > 100) return 'queryInvalid'
  const ids = [...(q.attributeIds || []), ...(q.groupByIds || []), ...(q.metricIds || [])]
  const attrIDs = new Set(attrs.filter(a => !a.mask).map(a => a.id))
  if (!ids.length || ids.length > 32 || !unique(ids) || [...(q.attributeIds || []), ...(q.groupByIds || [])].some(id => !attrIDs.has(id)) ||
    (q.metricIds || []).some(id => !metrics.some(m => m.id === id)) ||
    (q.kind === 'detail' ? !(q.attributeIds?.length) || !!q.metricIds?.length || !!q.groupByIds?.length : q.kind !== 'aggregate' || !q.metricIds?.length || !!q.attributeIds?.length) ||
    (q.order || []).some(o => !ids.includes(o.memberId) || !['asc', 'desc'].includes(o.direction))) return 'queryInvalid'
  return ''
}
