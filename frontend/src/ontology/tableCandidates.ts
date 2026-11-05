import type { PickerConnection, SnapshotTable } from './api'

export type TableCandidateReason = 'source_executor_unsupported' | 'binding_invalid' | 'table_ambiguous' | 'table_namespace_unconfirmed' | 'table_namespace_mismatch'
export interface TableCandidate {
  key: string
  name: string
  label: string
  table: SnapshotTable
  disabled: boolean
  reason?: TableCandidateReason
}

// The three-part binding cannot express a schema choice. Never discard duplicate
// evidence by filtering to the default database before resolving a bare name.
const identifier = /^[A-Za-z0-9_$]+$/
const databaseNamespaceTypes = new Set(['mysql', 'mariadb', 'tidb', 'oceanbase', 'doris', 'clickhouse'])
export function tableCandidates(connection?: PickerConnection | null): TableCandidate[] {
  if (!connection) return []
  const tables = connection.structure || []
  const counts = new Map<string, number>()
  for (const table of tables) counts.set(table.name, (counts.get(table.name) || 0) + 1)
  const dbType = connection.dbType || ''
  const database = connection.database || ''
  const strictDB = connection.kind === 'db' && dbType !== 'duckdb'
  return tables.map((table, index) => {
    const schema = table.schema || ''
    let reason: TableCandidateReason | undefined
    if ((counts.get(table.name) || 0) > 1) reason = 'table_ambiguous'
    else if (!['db', 'api', 'file', 'kb', 'duckdb'].includes(connection.kind) ||
      (strictDB && !['mysql', 'mariadb', 'tidb', 'oceanbase', 'doris', 'clickhouse', 'postgres', 'sqlserver'].includes(dbType))) reason = 'source_executor_unsupported'
    else if (strictDB && !identifier.test(table.name)) reason = 'binding_invalid'
    else if (strictDB && (!schema || (databaseNamespaceTypes.has(dbType) && !database))) reason = 'table_namespace_unconfirmed'
    else if (strictDB && !identifier.test(schema)) reason = 'binding_invalid'
    else if (strictDB && databaseNamespaceTypes.has(dbType) && schema !== database) reason = 'table_namespace_mismatch'
    return {
      key: String(index), name: table.name, label: schema ? `${schema} / ${table.name}` : table.name,
      table, disabled: !!reason, reason,
    }
  })
}

export function safeTableCandidate(connection: PickerConnection | null | undefined, name: string): TableCandidate | undefined {
  const matches = tableCandidates(connection).filter(candidate => candidate.name === name)
  return matches.length === 1 && !matches[0].disabled ? matches[0] : undefined
}

export function safeColumnNames(connection: PickerConnection | null | undefined, table: SnapshotTable | undefined): string[] {
  const names = (table?.columns || []).map(column => column.name)
  if (connection?.kind !== 'db' || connection.dbType === 'duckdb') return names
  return names.filter(name => identifier.test(name) && names.filter(other => other === name).length === 1)
}

export function canImportTables(connection: PickerConnection | null | undefined, names: string[]): boolean {
  return names.length > 0 && new Set(names).size === names.length && names.every(name => !!safeTableCandidate(connection, name))
}
