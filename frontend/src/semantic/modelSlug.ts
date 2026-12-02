const MODEL_SLUG_RE = /^[a-z][a-z0-9_]{0,62}$/
const RESERVED_MODEL_SLUG_RE = /^t\d+_/

/** Cube model ids are publication slugs, not display titles. */
export function isValidModelSlug(value: string): boolean {
  return MODEL_SLUG_RE.test((value || '').trim())
}

/** Cube model IDs cannot claim the global `t<tenantID>_` namespace. */
export function isReservedModelSlug(value: string): boolean {
  return RESERVED_MODEL_SLUG_RE.test((value || '').trim())
}
