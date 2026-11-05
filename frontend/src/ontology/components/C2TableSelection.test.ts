import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test, type TestContext } from 'node:test'
import { compileTemplate, parse } from '@vue/compiler-sfc'
import { fixture, flush } from '../../test-utils/vueFixture'
import { canImportTables, safeColumnNames, safeTableCandidate, tableCandidates } from '../tableCandidates'
import type { PickerConnection, SnapshotTable } from '../api'
import { messages } from '../messages'
const ontologyEn = messages['en-US']
const ontologyZhCN = messages['zh-CN']

const table = (schema = 'app', name = 'records', columns = ['id']): SnapshotTable => ({
  schema, name, columns: columns.map(name => ({ name, data_type: 'text', primary_key: false, nullable: false })),
})
const connection = (extra: Partial<PickerConnection> = {}): PickerConnection => ({
  id: 'source', name: 'source', kind: 'db', dbType: 'mysql', database: 'app', status: 'ok', structure: [table()], ...extra,
})
const i18n = { useI18n: () => ({ t: (key: string) => key }) }

function picker(t: TestContext, connections: PickerConnection[], initialBind = 'source.records.id') {
  const binds: string[] = []
  const visibility: boolean[] = []
  const { vm } = fixture(t).component(new URL('./FieldPicker.vue', import.meta.url), {
    '../api': { connectionsForPicker: async () => connections }, 'vue-i18n': i18n,
  }, { visible: true, initialBind, onBind: (bind: string) => binds.push(bind), 'onUpdate:visible': (visible: boolean) => visibility.push(visible) })
  return { vm: vm as any, binds, visibility }
}

function workbench(t: TestContext, connections: PickerConnection[] | (() => Promise<PickerConnection[]>), aiDraft: (...args: unknown[]) => Promise<unknown>) {
  const { vm } = fixture(t).component(new URL('./DomainWorkbench.vue', import.meta.url), {
    '../api': {
      listDomains: async () => [{ id: 'domain', name: 'Domain' }], domainStats: async () => ({}),
      listObjects: async () => [], listRelations: async () => [], listActions: async () => [],
      listVocabularies: async () => [], listShapes: async () => [], listCQs: async () => [],
      listVersions: async () => [], listGrants: async () => [], listChanges: async () => [],
      domainGraph: async () => ({ nodes: [], edges: [] }), projectionStatus: async () => ({}),
      connectionsForPicker: typeof connections === 'function' ? connections : async () => connections, aiDraft,
    },
    'vue-i18n': i18n,
    'tdesign-vue-next': { MessagePlugin: { success() {}, warning() {}, error() {} } },
    '@/api/tenant/members': { fetchAllTenantMembers: async () => [] }, '@/stores/auth': { useAuthStore: () => ({}) },
    '../assistant/state': { setOntologyAssistantContext() {} },
  }, { domainId: 'domain', myRole: 'admin', engineMode: 'engine' })
  return vm as any
}

test('same bare names across schemas and repeated identical evidence are never resolved by first match', () => {
  for (const structure of [[table('app'), table('other')], [table(), table()]]) {
    const c = connection({ structure })
    assert.equal(safeTableCandidate(c, 'records'), undefined)
    assert.equal(canImportTables(c, ['records']), false)
    const candidates = tableCandidates(c)
    assert.equal(new Set(candidates.map(c => c.key)).size, 2)
    assert.equal(candidates.every(c => c.disabled && c.reason === 'table_ambiguous'), true)
    assert.match(candidates[0].label, /app \/ records/)
  }
})

test('DB candidates require schema evidence and MySQL aliases/ClickHouse must match configured database', () => {
  for (const dbType of ['mysql', 'mariadb', 'tidb', 'oceanbase', 'doris', 'clickhouse']) {
    for (const c of [connection({ dbType, structure: [table('')] }), connection({ dbType, database: '' })]) {
      assert.equal(tableCandidates(c)[0].reason, 'table_namespace_unconfirmed')
    }
    assert.equal(tableCandidates(connection({ dbType, structure: [table('other')] }))[0].reason, 'table_namespace_mismatch')
    assert.equal(safeTableCandidate(connection({ dbType }), 'records')?.disabled, false)
  }
  for (const dbType of ['postgres', 'sqlserver']) {
    assert.equal(safeTableCandidate(connection({ dbType, structure: [table('business')] }), 'records')?.disabled, false)
    assert.equal(tableCandidates(connection({ dbType, structure: [table('')] }))[0].disabled, true)
  }
  for (const name of ['table.name', 'table-name', 'table;drop']) {
    assert.equal(tableCandidates(connection({ structure: [table('app', name)] }))[0].disabled, true)
  }
  assert.equal(safeTableCandidate(connection({ structure: [table('app', '123_$')] }), '123_$')?.disabled, false)
})

test('API, KB, file and DuckDB keep schema-less selection and existing columns', () => {
  for (const extra of [{ kind: 'api' }, { kind: 'kb' }, { kind: 'file' }, { kind: 'duckdb' }, { kind: 'db', dbType: 'duckdb' }]) {
    const c = connection({ ...extra, database: '', structure: [table('')] })
    assert.equal(safeTableCandidate(c, 'records')?.disabled, false)
    assert.equal(canImportTables(c, ['records']), true)
    assert.deepEqual(safeColumnNames(c, c.structure![0]), ['id'])
  }
  assert.deepEqual(safeColumnNames(connection(), table('app', 'records', ['id', 'id', 'title', 'bad.column'])), ['title'])
})

test('ambiguous/missing/mismatched initial bindings cannot prefill fields, confirm, or rewrite the saved mapping', async t => {
  for (const c of [connection({ structure: [table('app'), table('other')] }), connection({ structure: [table(), table()] }), connection({ structure: [table('')] }), connection({ structure: [table('other')] })]) {
    await t.test(JSON.stringify(c.structure), async sub => {
      const h = picker(sub, [c])
      await flush()
      assert.equal(h.vm.selTable, '')
      assert.equal(h.vm.selField, '')
      assert.equal(h.vm.fields.length, 0)
      assert.equal(h.vm.canConfirm, false)
      h.vm.selTable = '0'
      h.vm.selField = 'id'
      h.vm.confirm()
      assert.deepEqual(h.binds, [])
      assert.deepEqual(h.visibility, [])
    })
  }
})

test('valid initial mapping stays unchanged until explicit confirmation emits exactly three parts', async t => {
  const h = picker(t, [connection()])
  await flush()
  assert.equal(h.vm.tables[0].label, 'app / records')
  assert.equal(h.vm.selField, 'id')
  assert.equal(h.vm.canConfirm, true)
  assert.deepEqual(h.binds, [])
  h.vm.confirm()
  assert.deepEqual(h.binds, ['source.records.id'])
  assert.deepEqual(h.visibility, [false])
})

test('invalid columns, four-part bindings and duplicate connection names cannot be confirmed', async t => {
  for (const [connections, bind] of [
    [[connection()], 'source.records.missing'],
    [[connection()], 'source.app.records.id'],
    [[connection(), connection({ id: 'duplicate' })], 'source.records.id'],
    [[connection({ structure: [table('app', 'records', ['id', 'id'])] })], 'source.records.id'],
  ] as [PickerConnection[], string][]) {
    await t.test(bind, async sub => {
      const h = picker(sub, connections, bind)
      await flush()
      assert.equal(h.vm.canConfirm, false)
      h.vm.confirm()
      assert.deepEqual(h.binds, [])
    })
  }
})

test('import rejects injected disabled keys and only sends unique bare names for a valid explicit selection', async t => {
  const calls: unknown[][] = []
  let finish!: (result: unknown) => void
  const vm = workbench(t, [connection({ structure: [table('app'), table('other'), table('app', 'customers')] })], async (...args) => {
    calls.push(args)
    return new Promise(resolve => { finish = resolve })
  })
  await flush()
  await vm.openFromConn()
  assert.equal(vm.canCreateFromConn, false)
  assert.deepEqual(Array.from(vm.fromConnTables, (c: any) => c.label), ['app / records', 'other / records', 'app / customers'])
  for (const selection of [['0'], ['1'], ['unknown'], ['0', '2'], ['2', '2']]) {
    vm.pickedTables = selection
    assert.equal(vm.canCreateFromConn, false)
    await vm.createFromConn()
  }
  assert.equal(calls.length, 0)
  vm.pickedTables = ['2']
  assert.equal(vm.canCreateFromConn, true)
  const first = vm.createFromConn()
  await vm.createFromConn()
  await flush()
  assert.equal(calls.length, 1)
  assert.deepEqual(Array.from(calls[0][2] as string[]), ['customers'])
  assert.equal(vm.fromConnBusy, true)
  finish({ count: 1 })
  await first
  assert.equal(vm.fromConnBusy, false)
})

test('import blocks missing or mismatched namespace evidence before any draft request', async t => {
  for (const c of [connection({ structure: [table('')] }), connection({ database: '' }), connection({ structure: [table('other')] })]) {
    await t.test(JSON.stringify(c.structure) + c.database, async sub => {
      let calls = 0
      const vm = workbench(sub, [c], async () => { calls++; return { count: 1 } })
      await flush()
      await vm.openFromConn()
      vm.pickedTables = ['0']
      assert.equal(vm.fromConnTables[0].disabled, true)
      assert.equal(vm.canCreateFromConn, false)
      await vm.createFromConn()
      assert.equal(calls, 0)
    })
  }
})

test('raw namespace and DB type literals are never normalized into safe candidates', () => {
  for (const c of [
    connection({ structure: [table(' app ')] }), connection({ database: ' app ', structure: [table(' app ')] }),
    connection({ database: ' app ' }), connection({ dbType: ' MYSQL ' }), connection({ dbType: 'MySQL' }),
    connection({ kind: ' db ' }),
  ]) assert.equal(tableCandidates(c)[0].disabled, true)
})

test('reopening import refreshes metadata and stale unique selections cannot make a partial draft call', async t => {
  let connections = [connection({ structure: [table(), table('app', 'customers')] })]
  const calls: unknown[][] = []
  const vm = workbench(t, async () => connections, async (...args) => { calls.push(args); return { count: 1 } })
  await flush()
  await vm.openFromConn()
  vm.pickedTables = ['0', '1']
  connections = [connection({ structure: [table(), table('app', 'customers'), table('other')] })]
  await vm.createFromConn()
  assert.deepEqual(calls, [])
  assert.equal(vm.pickedTables.length, 0)
  vm.fromConnVisible = false
  await flush()
  connections = [connection({ structure: [table('')] })]
  await vm.openFromConn()
  assert.equal(vm.fromConnTables.length, 1)
  assert.equal(vm.fromConnTables[0].disabled, true)
  assert.equal(vm.canCreateFromConn, false)
})

test('newest import metadata request wins and closing during pre-submit refresh cancels import', async t => {
  const pending: ((connections: PickerConnection[]) => void)[] = []
  const calls: unknown[][] = []
  const vm = workbench(t, () => new Promise(resolve => pending.push(resolve)), async (...args) => { calls.push(args); return { count: 1 } })
  await flush()
  const first = vm.openFromConn()
  const second = vm.openFromConn()
  pending[1]([connection({ structure: [table('other')] })])
  await second
  pending[0]([connection()])
  await first
  assert.equal(vm.fromConnTables[0].disabled, true)
  const third = vm.openFromConn()
  pending[2]([connection()])
  await third
  vm.pickedTables = ['0']
  const submit = vm.createFromConn()
  assert.equal(vm.fromConnBusy, true)
  vm.fromConnVisible = false
  await flush()
  pending[3]([connection()])
  await submit
  assert.deepEqual(calls, [])
  assert.equal(vm.fromConnBusy, false)
})

test('loading metadata cannot confirm or emit a previous selection', async t => {
  let finish!: (connections: PickerConnection[]) => void
  const binds: string[] = []
  const { vm } = fixture(t).component(new URL('./FieldPicker.vue', import.meta.url), {
    '../api': { connectionsForPicker: () => new Promise<PickerConnection[]>(resolve => { finish = resolve }) }, 'vue-i18n': i18n,
  }, { visible: true, initialBind: 'source.records.id', onBind: (value: string) => binds.push(value) })
  const picker = vm as any
  assert.equal(picker.loading, true)
  picker.confirm()
  assert.deepEqual(binds, [])
  finish([connection()])
  await flush()
  assert.equal(picker.loading, false)
  assert.equal(picker.canConfirm, true)
  assert.deepEqual(binds, [])
})

test('picker and import disabled state and schema labels compile without changing rules picker', () => {
  for (const filename of ['FieldPicker.vue', 'DomainWorkbench.vue']) {
    const file = new URL(filename, import.meta.url)
    const { descriptor } = parse(readFileSync(file, 'utf8'))
    assert.deepEqual(compileTemplate({ source: descriptor.template!.content, filename: file.pathname, id: 'c2-test' }).errors, [])
    assert.match(descriptor.template!.content, /:disabled="tb.disabled(?: \|\| fromConnBusy)?"/)
    assert.match(descriptor.template!.content, /tb.label/)
  }
})

test('C2 reason codes are translated in both locales with explicit legacy republish guidance', () => {
  const codes = ['db_read_target_missing', 'db_read_target_invalid', 'db_read_schema_missing', 'db_read_table_ambiguous', 'db_read_table_missing', 'db_read_column_missing', 'db_read_namespace_mismatch', 'db_read_source_unsupported', 'column_ambiguous']
  for (const locale of [ontologyEn, ontologyZhCN]) {
    for (const code of codes) assert.equal(typeof (locale.kg.c1.reasons as Record<string, string>)[code], 'string')
  }
  assert.match(ontologyEn.kg.c1.reasons.db_read_target_missing, /republish/)
  assert.match(ontologyZhCN.kg.c1.reasons.db_read_target_missing, /重新发布/)
})
