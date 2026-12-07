import assert from 'node:assert/strict'
import { test } from 'node:test'
import { snapshotTableNames } from './connectionScope'
import type { Connection } from './api'

const tableMeta = (name: string, mapped: boolean): Connection['tableMeta'][number] => ({
  name,
  columns: 1,
  mapped,
  sensitive: [],
})

test('snapshotTableNames keeps unmapped snapshot tables for edit and scope selection', () => {
  const connection = {
    tableMeta: [tableMeta('bsm_user', false), tableMeta('bsm_branch', true)],
  } as Pick<Connection, 'tableMeta'>

  assert.deepEqual(snapshotTableNames(connection), ['bsm_user', 'bsm_branch'])
})

test('snapshotTableNames handles a missing connection or table metadata', () => {
  assert.deepEqual(snapshotTableNames(null), [])
  assert.deepEqual(snapshotTableNames({ tableMeta: [] }), [])
})
