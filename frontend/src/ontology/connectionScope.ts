import type { Connection } from './api'

/** Tables already present in the connection's structure snapshot. */
export function snapshotTableNames(connection: Pick<Connection, 'tableMeta'> | null | undefined): string[] {
  return (connection?.tableMeta || []).map((table) => table.name)
}
