import type { Attribute, CQValidationRun, CQVerificationSpec, OntObject } from './api'

/** Client guard only; authorization, sensitive-value checks and reference validation remain server-side. */
export function verificationSpecError(spec: CQVerificationSpec | null | undefined, objects: Pick<OntObject, 'id'>[], attributes: Attribute[]): string {
  if (!spec) return ''
  if (spec.format !== 1 || spec.kind !== 'object_query') return 'invalidSpec'
  if (!objects.some(o => o.id === spec.objectId)) return 'invalidObject'
  if (!Number.isInteger(spec.limit) || spec.limit < 1 || spec.limit > 50) return 'invalidLimit'
  const attrs = attributes.filter(a => a.objectId === spec.objectId)
  if (!Array.isArray(spec.filters) || spec.filters.length > 8) return 'invalidFilters'
  for (const f of spec.filters) {
    const attr = attrs.find(a => a.id === f.attributeId)
    if (!attr?.bind || attr.mask || typeof f.value !== 'string' || f.value.length > 256 || /[\u0000-\u001f]/.test(f.value)) return 'invalidFilters'
    if (/password|passwd|secret|token|authorization|api[_ -]?key|credential/i.test(attr.name + ' ' + f.value) || /bearer\s|-----BEGIN|:\/\/[^\s/]+:[^\s/]+@/i.test(f.value)) return 'unsafeFilter'
  }
  if (!Array.isArray(spec.assertions) || !spec.assertions.length || spec.assertions.length > 16) return 'invalidAssertions'
  for (const a of spec.assertions) {
    if (a.kind === 'non_empty') continue
    if (a.kind === 'column_present' && attrs.some(attr => attr.id === a.attributeId && !!attr.bind)) continue
    if (a.kind === 'sample_min_rows' && Number.isInteger(a.minimum) && a.minimum! >= 1 && a.minimum! <= spec.limit) continue
    return 'invalidAssertions'
  }
  return ''
}

/** Never infer applicability from a historical pass or from concept coverage. */
export function evidenceState(run?: CQValidationRun): string {
  if (!run) return 'not_run'
  if (!run.applicable || run.status === 'stale') return 'stale'
  return run.status
}
