const MODEL_SLUG_RE = /^[a-z][a-z0-9_]{0,62}$/

/** Cube model ids are publication slugs, not display titles. */
export function isValidModelSlug(value: string): boolean {
  return MODEL_SLUG_RE.test((value || '').trim())
}
