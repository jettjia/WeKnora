import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test, type TestContext } from 'node:test'
import { compileTemplate, parse } from '@vue/compiler-sfc'
import { fixture, flush } from '../../test-utils/vueFixture'
import * as controls from '../cubeControls'
import type { Attribute, CubeMappingDefinition, CubePolicyDefinition, ObjectDetail } from '../api'

const attr = (id: string, type = 'string', mask: Attribute['mask'] = ''): Attribute => ({ id, objectId: 'object', name: id, type, mask, bind: `source.table.${id}`, required: false, vocabId: '', note: '' })
const attrs = [attr('pk', 'integer'), attr('amount', 'decimal'), attr('name'), attr('secret', 'string', 'hash')]
const object: ObjectDetail = { id: 'object', domainId: 'domain', name: 'Object', alias: '', parentId: '', group: '', description: '', status: 'published', attributes: attrs, metrics: [{ id: 'metric', objectId: 'object', name: 'Metric', expr: 'not executed', window: '', ownerName: '' }], relations: [] }
const mapping = (): CubeMappingDefinition => ({ primaryKeyAttributeIds: ['pk'], metrics: [{ metricId: 'metric', aggregation: 'sum', attributeId: 'amount' }], joins: [] })
const policy = (): CubePolicyDefinition => ({ format: 1, attributeIds: ['pk', 'amount'], metricIds: ['metric'], allowAll: true, filters: [] })

function mount(t: TestContext, role = 'editor', overrides: Record<string, unknown> = {}) {
  const calls: { method: string; args: unknown[] }[] = []
  const api = {
    domainRole: async () => ({ role, canEdit: role !== 'viewer' }),
    getCubeObjectMapping: async (...args: unknown[]) => { calls.push({ method: 'get', args }); return { objectId: 'object', definition: mapping() } },
    getObject: async () => object,
    listVersions: async (...args: unknown[]) => { calls.push({ method: 'versions', args }); return [{ id: 'latest', version: '2.0' }, { id: 'old', version: '1.0' }] },
    getCubePublicationStatus: async (...args: unknown[]) => { calls.push({ method: 'status', args }); return { modelVersionId: 'latest', artifactId: 'artifact_1234567890123456789', status: 'static-ready', code: 'not_observed', storeMode: 'publication_snapshot', evidence: 'metadata_only' } },
    verifyCubePublication: async (...args: unknown[]) => { calls.push({ method: 'verify', args }); return { modelVersionId: 'latest', artifactId: 'artifact_1234567890123456789', status: 'compiled', code: 'metadata_match', storeMode: 'artifact_store', evidence: 'metadata_only' } },
    saveCubeObjectMapping: async (...args: unknown[]) => { calls.push({ method: 'mapping', args }); return { objectId: 'object', definition: mapping() } },
    saveCubeReadPolicy: async (...args: unknown[]) => { calls.push({ method: 'policy', args }); return {} },
    revokeCubeReadPolicy: async (...args: unknown[]) => { calls.push({ method: 'revoke', args }); return { revoked: true } },
    queryCubeDomain: async (...args: unknown[]) => { calls.push({ method: 'query', args }); return { columns: ['pk'], rows: [{ pk: 1 }], source: 'cube', elapsed: '1ms', metadata: { coverage: 'unknown', returnedRows: 1, truncated: false, modelVersionId: 'version', artifactId: 'artifact', observedAt: 'now' } } },
    ...overrides,
  }
  const h = fixture(t).component(new URL('./CubeWorkbench.vue', import.meta.url), {
    '../api': api, '../cubeControls': controls,
    'vue-i18n': { useI18n: () => ({ t: (key: string) => key }) },
    'tdesign-vue-next': { MessagePlugin: { success() {} } },
  }, { object, canEdit: role !== 'viewer' })
  return { vm: h.vm as any, calls, close: h.close }
}

test('typed mapping validator rejects expressions, missing PK, nonnumeric aggregates and invalid joins', () => {
  assert.equal(controls.cubeMappingError(mapping(), object, {}), '')
  assert.equal(controls.cubeMappingError({ ...mapping(), primaryKeyAttributeIds: [] }, object, {}), 'primaryRequired')
  for (const attributeId of ['name', 'missing', 'SUM(amount)']) {
    assert.equal(controls.cubeMappingError({ ...mapping(), metrics: [{ metricId: 'metric', aggregation: 'sum', attributeId }] }, object, {}), 'metricInvalid')
  }
  assert.equal(controls.cubeMappingError({ ...mapping(), metrics: [{ metricId: 'metric', aggregation: 'count', attributeId: 'amount' }] }, object, {}), 'metricInvalid')
  assert.equal(controls.cubeMappingError({ ...mapping(), joins: [{ relationId: 'raw', toObjectId: 'other', fromAttributeId: 'pk', toAttributeId: 'pk', relationship: 'one_to_one' }] }, object, {}), 'joinInvalid')
})

test('policy validator requires explicit subject, grants and exactly one row scope', () => {
  const validate = (p: CubePolicyDefinition, subject = 'user') => controls.cubePolicyError(subject, p, attrs, object.metrics)
  assert.equal(validate(policy()), '')
  assert.equal(validate(policy(), ''), 'subjectRequired')
  assert.equal(validate({ ...policy(), attributeIds: [] }), 'grantsRequired')
  assert.equal(validate({ ...policy(), allowAll: false }), 'scopeRequired')
  const filter = { attributeId: 'pk', operator: 'equals' as const, values: ['1'] }
  assert.equal(validate({ ...policy(), filters: [filter] }), 'scopeRequired')
  assert.equal(validate({ ...policy(), allowAll: false, filters: [filter] }), '')
  // A masked field may be granted for backend-masked detail output...
  assert.equal(validate({ ...policy(), attributeIds: ['pk', 'amount', 'secret'] }), '')
  // ...but never as a row-scope or sort member.
  assert.equal(validate({ ...policy(), allowAll: false, filters: [{ ...filter, attributeId: 'secret' }] }), 'filterInvalid')
  assert.equal(controls.cubeQueryError({ kind: 'detail', objectId: 'object', attributeIds: ['secret'], limit: 5 }, attrs, object.metrics), 'queryInvalid')
})

test('policy validator only allows inheritance over mapped many-to-one / one-to-one joins', () => {
  const joins = [
    { relationId: 'placed', relationship: 'many_to_one' },
    { relationId: 'children', relationship: 'one_to_many' },
  ]
  const validate = (ids: string[]) => controls.cubePolicyError('user', { ...policy(), inheritRelationIds: ids }, attrs, object.metrics, joins)
  assert.equal(validate([]), '')
  assert.equal(validate(['placed']), '')
  assert.equal(validate(['children']), 'inheritInvalid', 'a fan-out join would duplicate source rows')
  assert.equal(validate(['unknown']), 'inheritInvalid')
  assert.equal(validate(['placed', 'placed']), 'inheritInvalid')
  assert.equal(validate(['1', '2', '3', '4', '5', '6', '7', '8', '9']), 'inheritInvalid')
})

test('query validator rejects masked members, wrong kinds, sort injection and out-of-budget limits', () => {
  const query = { kind: 'detail' as const, objectId: 'object', attributeIds: ['pk'], limit: 50 }
  assert.equal(controls.cubeQueryError(query, attrs, object.metrics), '')
  for (const limit of [0, 101, 1.2]) assert.equal(controls.cubeQueryError({ ...query, limit }, attrs, object.metrics), 'queryInvalid')
  assert.equal(controls.cubeQueryError({ ...query, attributeIds: ['secret'] }, attrs, object.metrics), 'queryInvalid')
  assert.equal(controls.cubeQueryError({ ...query, order: [{ memberId: 'SQL', direction: 'asc' }] }, attrs, object.metrics), 'queryInvalid')
  assert.equal(controls.cubeQueryError({ ...query, kind: 'aggregate' }, attrs, object.metrics), 'queryInvalid')
})

test('viewer mounting never fetches mapping or executes data; cannot save even via manipulated state', async t => {
  const h = mount(t, 'viewer')
  await flush()
  assert.equal(h.calls.length, 0)
  h.vm.mappingReady = true; h.vm.isOwner = true; h.vm.compileEditor = true
  h.vm.latestVersion = { id: 'latest' }
  await h.vm.saveMapping(); await h.vm.savePolicy(); await h.vm.verifyCompile(); await h.vm.loadCompileStatus(h.vm.generation)
  assert.equal(h.calls.length, 0)
  h.vm.queryAttributes = ['pk']
  await h.vm.runQuery()
  assert.equal(h.calls.length, 1)
  assert.equal(h.calls[0].method, 'query')
  const [domainId, query] = h.calls[0].args as [string, Record<string, unknown>]
  assert.equal(domainId, 'domain')
  assert.deepEqual(JSON.parse(JSON.stringify(query)), { kind: 'detail', objectId: 'object', limit: 50, attributeIds: ['pk'], order: [] })
  assert.equal(h.vm.result.metadata.coverage, 'unknown')
})

test('mapping loads without executing; owner policy uses subjectUserId path and explicit grants', async t => {
  const editor = mount(t)
  await flush()
  assert.deepEqual(editor.calls.map(c => c.method), ['versions', 'get', 'status'])
  assert.equal(editor.calls.some(c => ['verify', 'query'].includes(c.method)), false)
  editor.vm.subjectUserId = 'subject'; editor.vm.policy = policy()
  await editor.vm.savePolicy()
  assert.equal(editor.calls.some(c => c.method === 'policy'), false)
  await editor.vm.saveMapping()
  assert.equal(editor.calls.at(-1)?.method, 'mapping')
  await t.test('owner policy save', async sub => {
    const owner = mount(sub, 'owner')
    await flush()
    owner.vm.subjectUserId = 'subject'; owner.vm.policy = policy()
    await owner.vm.savePolicy()
    const call = owner.calls.find(c => c.method === 'policy')!
    assert.equal(call.args[0], 'object'); assert.equal(call.args[1], 'subject')
    assert.equal((call.args[2] as CubePolicyDefinition).format, 1)
  })
})

test('query prevents double clicks and discards late responses after unmount', async t => {
  let finish!: (value: unknown) => void
  let count = 0
  const h = mount(t, 'viewer', { queryCubeDomain: async () => { count++; return new Promise(resolve => { finish = resolve }) } })
  await flush()
  h.vm.queryAttributes = ['pk']
  const pending = h.vm.runQuery()
  await h.vm.runQuery()
  assert.equal(count, 1)
  h.close()
  finish({ rows: [], columns: [], metadata: {} })
  await pending
  assert.equal(h.vm.result, null)
})

test('compile status uses latest publication once and only explicit verification contacts Cube metadata', async t => {
  const h = mount(t)
  await flush()
  assert.deepEqual(h.calls.find(c => c.method === 'status')?.args, ['latest'])
  assert.equal(h.vm.compileStatusText, 'kg.cube.compileStates.staticReady')
  assert.equal(h.vm.compileCodeText, 'kg.cube.compileCodes.not_observed')
  assert.equal(h.vm.compileStoreText, 'kg.cube.storeModes.publication_snapshot')
  assert.equal(h.vm.shortCompileArtifact, 'artifact_123…')
  assert.equal(h.calls.some(c => c.method === 'verify'), false)
  await h.vm.load()
  await flush()
  assert.equal(h.calls.filter(c => c.method === 'versions').length, 1)
  await h.vm.verifyCompile()
  assert.deepEqual(h.calls.find(c => c.method === 'verify')?.args, ['latest'])
  assert.equal(h.vm.compileStatusText, 'kg.cube.compileStates.compiled')
  assert.equal(h.vm.compileStoreText, 'kg.cube.storeModes.artifact_store')
  assert.equal(h.vm.result, null, 'compile observations are not query results')
  assert.equal(h.calls.some(c => c.method === 'query'), false)
})

test('compile status errors never echo raw source diagnostics and unknown codes are allowlisted', async t => {
  const h = mount(t, 'editor', { getCubePublicationStatus: async () => { throw new Error('SELECT private-canary') } })
  await flush()
  assert.equal(h.vm.compileError, true)
  assert.equal(h.vm.compileObservation, null)
  assert.equal(h.vm.error, '')
  h.vm.compileObservation = { status: 'error', code: 'metadata_mismatch', storeMode: 'artifact_store', artifactId: 'valid_artifact' }
  assert.equal(h.vm.compileStatusText, 'kg.cube.compileStates.error')
  assert.equal(h.vm.compileCodeText, 'kg.cube.compileCodes.metadata_mismatch')
  h.vm.compileObservation = { status: 'SELECT private-canary', code: 'SELECT private-canary', storeMode: 'SELECT private-canary', artifactId: 'SELECT private-canary' }
  assert.equal(h.vm.compileCodeText, 'kg.cube.compileCodes.unknown')
  assert.equal(h.vm.compileStatusText, 'kg.cube.compileStates.error')
  assert.equal(h.vm.compileStoreText, 'kg.cube.storeModes.unknown')
  assert.equal(h.vm.shortCompileArtifact, '—')
})

test('no publication disables verification and compile failures do not block business queries', async t => {
  const h = mount(t, 'editor', { listVersions: async () => [] })
  await flush()
  assert.equal(h.vm.latestVersion, null)
  await h.vm.verifyCompile()
  assert.equal(h.calls.some(c => c.method === 'verify'), false)
  h.vm.queryAttributes = ['pk']
  await h.vm.runQuery()
  assert.equal(h.calls.some(c => c.method === 'query'), true)
})

test('compile verification prevents duplicate clicks and ignores late unmounted response', async t => {
  let finish!: (value: unknown) => void
  let count = 0
  const h = mount(t, 'editor', { verifyCubePublication: async () => { count++; return new Promise(resolve => { finish = resolve }) } })
  await flush()
  const pending = h.vm.verifyCompile()
  await h.vm.verifyCompile()
  assert.equal(count, 1)
  assert.equal(h.vm.verifyingCompile, true)
  h.close()
  finish({ status: 'compiled', code: 'metadata_match' })
  await pending
  assert.equal(h.vm.compileObservation, null)
})

test('policy revoke requires owner, valid subject, and explicit confirmation before DELETE', async t => {
  const h = mount(t, 'owner')
  await flush()
  for (const subject of ['', '   ']) {
    h.vm.subjectUserId = subject
    h.vm.requestRevoke()
    await h.vm.confirmRevoke()
  }
  assert.equal(h.calls.some(c => c.method === 'revoke'), false)
  h.vm.subjectUserId = 'inactive-subject'
  await h.vm.confirmRevoke()
  assert.equal(h.calls.some(c => c.method === 'revoke'), false)
  h.vm.requestRevoke()
  assert.equal(h.vm.revokeVisible, true)
  assert.equal(h.calls.some(c => c.method === 'revoke'), false)
  h.vm.result = { rows: [{ secret: 'old' }] }
  await h.vm.confirmRevoke()
  assert.deepEqual(h.calls.find(c => c.method === 'revoke')?.args, ['object', 'inactive-subject'])
  assert.equal(h.vm.revokeVisible, false)
  assert.equal(h.vm.result, null)
  assert.equal(h.vm.policyNotice, 'kg.cube.revokedNotice')
  assert.equal(h.calls.filter(c => c.method === 'status').length, 2)
  assert.equal(h.calls.some(c => ['verify', 'query'].includes(c.method)), false)
  await t.test('editor cannot revoke even via invoked handlers', async sub => {
    const editor = mount(sub)
    await flush()
    editor.vm.subjectUserId = 'subject'; editor.vm.revokeSubject = 'subject'; editor.vm.revokeVisible = true
    editor.vm.requestRevoke(); await editor.vm.confirmRevoke()
    assert.equal(editor.calls.some(c => c.method === 'revoke'), false)
  })
})

test('revoke captures the confirmed subject, prevents double clicks and discards pre-revoke query responses', async t => {
  let finishRevoke!: (value: unknown) => void
  let finishQuery!: (value: unknown) => void
  let count = 0
  const h = mount(t, 'owner', {
    revokeCubeReadPolicy: async () => { count++; return new Promise(resolve => { finishRevoke = resolve }) },
    queryCubeDomain: async () => new Promise(resolve => { finishQuery = resolve }),
  })
  await flush()
  h.vm.subjectUserId = 'first'; h.vm.requestRevoke(); h.vm.subjectUserId = 'second'
  await h.vm.confirmRevoke()
  assert.equal(count, 0)
  h.vm.requestRevoke()
  h.vm.queryAttributes = ['pk']
  const query = h.vm.runQuery()
  const revoke = h.vm.confirmRevoke()
  await h.vm.confirmRevoke()
  assert.equal(count, 1)
  finishRevoke({ revoked: true }); await revoke
  finishQuery({ rows: [{ pk: 'stale' }], columns: ['pk'], metadata: {} }); await query
  assert.equal(h.vm.result, null)
})

test('Cube template compiles and result display has no SQL/YAML/raw-query editor', () => {
  const source = readFileSync(new URL('./CubeWorkbench.vue', import.meta.url), 'utf8')
  const { descriptor } = parse(source)
  const compiled = compileTemplate({ source: descriptor.template!.content, filename: 'CubeWorkbench.vue', id: 'cube-test' })
  assert.deepEqual(compiled.errors, [])
  assert.equal(descriptor.template!.content.includes('result.sql'), false)
  assert.equal(descriptor.template!.content.includes('v-html'), false)
  assert.match(descriptor.template!.content, /kg\.cube\.resultTip/)
  assert.match(descriptor.template!.content, /canEdit && compileEditor/)
  assert.match(descriptor.template!.content, /@click="verifyCompile"/)
  assert.match(descriptor.template!.content, /<t-dialog[^>]+@confirm="confirmRevoke"/)
  assert.match(descriptor.template!.content, /@click="requestRevoke"/)
  for (const field of ['compileStatusText', 'compileCodeText', 'shortCompileArtifact', 'compileStoreText', 'kg.cube.compileTip']) assert.ok(descriptor.template!.content.includes(field))
  assert.equal(descriptor.template!.content.includes('compileObservation.code'), false)
  assert.equal(descriptor.template!.content.includes('compileObservation.effectiveHash'), false)
})
