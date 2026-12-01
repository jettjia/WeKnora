import type { ColumnInfo } from './api'

export interface SourceTableRef {
  schema: string
  table: string
}

export interface DerivedDimension {
  name: string
  sql: string
  type: string
  title: string
  description: string
  primaryKey: boolean
}

const SOURCE_TABLE_RE = /\bfrom\s+([`"\[]?[\w$-]+[`"\]]?)\s*(?:\.\s*([`"\[]?[\w$-]+[`"\]]?))?/i

function unquoteIdentifier(value: string | undefined): string {
  return (value || '').replace(/[`"\[\]]/g, '').trim()
}

/** Extract the first source table from a simple Cube SQL expression. */
export function parseSourceTable(sql: string): SourceTableRef | null {
  const match = SOURCE_TABLE_RE.exec(sql || '')
  if (!match) return null
  const first = unquoteIdentifier(match[1])
  const second = unquoteIdentifier(match[2])
  if (!first) return null
  return second
    ? { schema: first, table: second }
    : { schema: '', table: first }
}

/** Mirror the backend's Cube type inference for generated dimensions. */
export function cubeDimensionTypeFor(dataType: string): string {
  const value = (dataType || '').toLowerCase()
  if (value.includes('bool') || value === 'tinyint(1)') return 'boolean'
  if (/(int|decimal|numeric|float|double|real|number)/.test(value)) return 'number'
  if (/(date|time)/.test(value)) return 'time'
  return 'string'
}

export function slugifyDimensionName(value: string): string {
  return (value || '')
    .toLowerCase()
    .trim()
    .replace(/[^a-z0-9]+/g, '_')
    .replace(/^_+|_+$/g, '')
}

export function columnsToDimensions(columns: ColumnInfo[]): DerivedDimension[] {
  const seen = new Set<string>()
  const rows: DerivedDimension[] = []
  for (const [index, column] of (columns || []).entries()) {
    const sourceName = (column.name || '').trim()
    if (!sourceName || sourceName === 'deleted_at') continue
    let name = slugifyDimensionName(sourceName) || `column_${index + 1}`
    while (seen.has(name)) name = `${name}_${index + 1}`
    seen.add(name)
    rows.push({
      name,
      sql: sourceName,
      type: cubeDimensionTypeFor(column.data_type),
      title: sourceName,
      description: '',
      primaryKey: column.primary_key === true,
    })
  }
  return rows
}
