import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test, type TestContext } from 'node:test'
import { compileTemplate, parse } from '@vue/compiler-sfc'
import { fixture, flush } from '../../test-utils/vueFixture'
import { evidenceState, verificationSpecError } from '../cqVerification'
import type { Attribute, CapabilityReport, CQ, CQValidationRun, CQVerificationSpec } from '../api'

const cq: CQ = { id: 'cq', domainId: 'domain', question: 'Question', priority: 'P1', category: 'value', status: 'ok', trace: [], note: '' }
const run = (extra: Partial<CQValidationRun> = {}): CQValidationRun => ({
  id: 'run', cqId: 'cq', domainId: 'domain', objectId: 'object', specHash: 'spec-hash', dependencyHash: 'dep-hash',
  modelVersionId: 'v1', modelVersion: '1.0', status: 'passed', checks: [{ kind: 'non_empty', passed: true, code: 'passed' }],
  sampleRows: 2, sampleLimit: 10, elapsedMs: 40, requestedBy: 'editor', createdAt: '2026-11-04T00:00:00Z', applicable: true, ...extra,
})
const spec = (): CQVerificationSpec => ({ format: 1, kind: 'object_query', objectId: 'object', filters: [], limit: 10, assertions: [{ kind: 'non_empty' }] })
const attrs: Attribute[] = [
  { id: 'attr', objectId: 'object', name: 'Name', bind: 'source.table.name', type: 'string', mask: '', required: false, vocabId: '', note: '' },
  { id: 'masked', objectId: 'object', name: 'Sensitive', bind: 'source.table.secret', type: 'string', mask: 'hash', required: false, vocabId: '', note: '' },
]
const i18n = { useI18n: () => ({ t: (key: string) => key }) }
function evidence(t: TestContext, canEdit = true, apiOverrides: Record<string, unknown> = {}) {
  const calls: string[] = []
  const errors: string[] = []
  const api = {
    listCQValidationRuns: async (id: string, limit: number, offset: number) => { calls.push(`history:${id}:${limit}:${offset}`); return { items: [], total: 0 } },
    verifyCQ: async (id: string) => { calls.push(`verify:${id}`); return run() },
    ...apiOverrides,
  }
  const { vm } = fixture(t).component(new URL('./CQEvidence.vue', import.meta.url), {
    '../api': api, 'vue-i18n': i18n, 'tdesign-vue-next': { MessagePlugin: { error: (value: string) => errors.push(value) } },
  }, { cq, canEdit })
  return { vm: vm as any, calls, errors }
}

test('legacy covered CQ has no execution evidence or configured plan; mounting never executes', async t => {
  const h = evidence(t)
  await flush()
  assert.equal(h.vm.state, 'not_run')
  assert.equal(h.vm.readiness, 'not_configured')
  assert.deepEqual(h.calls, ['history:cq:1:0'])
  await h.vm.verify()
  assert.equal(h.calls.some(c => c.startsWith('verify:')), false)
})

test('verification requires explicit confirmation and editor, sends only CQ ID and blocks duplicate in-flight clicks', async t => {
  let finish!: (value: CQValidationRun) => void
  let count = 0
  const h = evidence(t, true, { verifyCQ: async (...args: unknown[]) => { count++; assert.deepEqual(args, ['cq']); return new Promise<CQValidationRun>(resolve => { finish = resolve }) } })
  await flush()
  h.vm.confirmVisible = true
  const first = h.vm.verify()
  assert.equal(h.vm.verifying, true)
  await h.vm.verify()
  assert.equal(count, 1)
  finish(run())
  await first
  assert.equal(h.vm.state, 'passed')
  assert.equal(h.vm.verifying, false)
  assert.equal(h.vm.confirmVisible, false)
  await t.test('viewer cannot execute even if confirmation state is manipulated', async sub => {
    const viewer = evidence(sub, false)
    await flush()
    viewer.vm.confirmVisible = true
    await viewer.vm.verify()
    assert.equal(viewer.calls.some(c => c.startsWith('verify:')), false)
  })
})

test('history preserves stale applicability, uses pagination and does not execute', async t => {
  const calls: unknown[][] = []
  const h = evidence(t, false, { listCQValidationRuns: async (...args: unknown[]) => { calls.push(args); return { items: [run({ applicable: false, staleReason: 'model_version_changed' })], total: 25 } } })
  await flush()
  assert.equal(h.vm.state, 'stale')
  h.vm.openHistory()
  await flush()
  await h.vm.loadHistory(20)
  assert.deepEqual(calls.at(-1), ['cq', 20, 20])
  assert.equal(h.vm.history[0].status, 'passed')
  assert.equal(h.vm.offset, 20)
  assert.equal(h.vm.total, 25)
})

test('source exceptions are never surfaced and unavailable history is not an unrun success', async t => {
  const h = evidence(t, true, {
    listCQValidationRuns: async () => { throw new Error('SECRET SQL filter=value') },
    verifyCQ: async () => { throw new Error('SECRET SQL filter=value') },
  })
  await flush()
  assert.equal(h.vm.state, 'unconfirmed')
  h.vm.confirmVisible = true
  await h.vm.verify()
  assert.deepEqual(h.errors, ['kg.c1.verifyUnavailable'])
  assert.equal(h.vm.confirmVisible, false, "a failed verification must close the confirmation dialog")
  assert.equal(h.vm.safeCode('SELECT * FROM SECRET'), '—')
  assert.equal(h.vm.safeCode('dependency_changed'), 'dependency_changed')
})

test('all observation outcomes are independent of estimated coverage and only applicable pass is green', () => {
  assert.equal(evidenceState(), 'not_run')
  for (const status of ['passed', 'assertion_failed', 'blocked', 'unsupported', 'source_error', 'stale'] as const) {
    assert.equal(evidenceState(run({ status })), status)
    assert.equal(evidenceState(run({ status, applicable: false })), 'stale')
  }
})

test('visual specification guards bounds, assertions, references and sensitive filters', () => {
  const validate = (s: CQVerificationSpec) => verificationSpecError(s, [{ id: 'object' }], attrs)
  assert.equal(verificationSpecError(undefined, [], []), '')
  assert.equal(validate(spec()), '')
  assert.equal(validate({ ...spec(), limit: 0 }), 'invalidLimit')
  assert.equal(validate({ ...spec(), limit: 51 }), 'invalidLimit')
  assert.equal(validate({ ...spec(), objectId: 'other-domain' }), 'invalidObject')
  assert.equal(validate({ ...spec(), assertions: [] }), 'invalidAssertions')
  assert.equal(validate({ ...spec(), assertions: Array(17).fill({ kind: 'non_empty' }) }), 'invalidAssertions')
  assert.equal(validate({ ...spec(), assertions: Array(16).fill({ kind: 'non_empty' }) }), '')
  assert.equal(validate({ ...spec(), assertions: [{ kind: 'sample_min_rows', minimum: 11 }] }), 'invalidAssertions')
  assert.equal(validate({ ...spec(), assertions: [{ kind: 'column_present', attributeId: 'unknown' }] }), 'invalidAssertions')
  assert.equal(validate({ ...spec(), assertions: [{ kind: 'column_present', attributeId: 'attr' }, { kind: 'sample_min_rows', minimum: 10 }] }), '')
  assert.equal(validate({ ...spec(), filters: Array(9).fill({ attributeId: 'attr', value: 'x' }) }), 'invalidFilters')
  assert.equal(validate({ ...spec(), filters: [{ attributeId: 'masked', value: 'x' }] }), 'invalidFilters')
  assert.equal(validate({ ...spec(), filters: [{ attributeId: 'attr', value: 'Bearer SECRET' }] }), 'unsafeFilter')
  assert.equal(validate({ ...spec(), filters: [{ attributeId: 'attr', value: 'x'.repeat(257) }] }), 'invalidFilters')
})

test('visual object change clears cross-object filters and assertions', async t => {
  let emitted: CQVerificationSpec | null | undefined
  const { vm } = fixture(t).component(new URL('./CQSpecEditor.vue', import.meta.url), { 'vue-i18n': i18n }, {
    modelValue: { ...spec(), filters: [{ attributeId: 'attr', value: 'x' }] }, objects: [{ id: 'object' }], attributes: attrs,
    'onUpdate:modelValue': (value: CQVerificationSpec | null) => { emitted = value },
  })
  const exposed = vm as any
  assert.deepEqual(Array.from(exposed.filterAttributes, (a: Attribute) => a.id), ['attr'])
  assert.equal(exposed.error, '')
  exposed.selectObject('new-object')
  assert.equal(emitted!.objectId, 'new-object')
  assert.equal(emitted!.filters.length, 0)
  assert.equal(emitted!.assertions[0].kind, 'non_empty')
})

test('capability source and version selection remain separate; static load never executes', async t => {
  const calls: unknown[][] = []
  const report: CapabilityReport = { source: 'workspace', domainId: 'domain', items: [], checkedAt: 'now' }
  const { vm } = fixture(t).component(new URL('./CapabilityPanel.vue', import.meta.url), {
    'vue-i18n': i18n, 'tdesign-vue-next': { MessagePlugin: {} },
    '../api': { getCapabilities: async (...args: unknown[]) => { calls.push(args); return { ...report, source: args[1] } } },
  }, { domainId: 'domain' })
  const panel = vm as any
  await flush()
  // Runtime questions start from the published model; workspace reports are
  // draft-only and must be an explicit choice.
  assert.deepEqual(calls[0], ['domain', 'published', undefined])
  assert.equal(panel.items.length, 0)
  panel.source = 'published'
  panel.versionId = 'v1'
  await flush()
  assert.deepEqual(calls.at(-1), ['domain', 'published', 'v1'])
  panel.source = 'workspace'
  await flush()
  assert.deepEqual(calls.at(-1), ['domain', 'workspace', undefined])
})

test('newer history page wins overlapping requests and successful history recovers unavailable summary', async t => {
  const pending: ((value: { items: CQValidationRun[]; total: number }) => void)[] = []
  const h = evidence(t, false, { listCQValidationRuns: async (_id: string, limit: number) => {
    if (limit === 1) throw new Error('SECRET')
    return new Promise(resolve => pending.push(resolve))
  } })
  await flush()
  assert.equal(h.vm.state, 'unconfirmed')
  const first = h.vm.loadHistory(0)
  const second = h.vm.loadHistory(20)
  pending[1]({ items: [run({ id: 'new' })], total: 25 })
  await second
  pending[0]({ items: [run({ id: 'old' })], total: 25 })
  await first
  assert.equal(h.vm.history[0].id, 'new')
  assert.equal(h.vm.offset, 20)
  assert.equal(h.vm.unavailable, false)
})

test('object readiness shares the static workspace report and local dependency edits invalidate evidence', async t => {
  const { vm } = fixture(t).component(new URL('./ObjectWorkbench.vue', import.meta.url), {
    'vue-i18n': i18n, 'tdesign-vue-next': { MessagePlugin: {} }, '../assistant/state': {},
    '../api': {
      getObject: async () => ({ id: 'object', domainId: 'domain', attributes: attrs, metrics: [], relations: [] }),
      listShapes: async () => [], listCQs: async () => [], listVocabularies: async () => [], listActions: async () => [],
      updateAttribute: async () => ({}),
    },
  }, { objectId: 'object', canEdit: true, objectNames: {}, domainName: 'Domain', refreshKey: 0 })
  const object = vm as any
  await flush()
  object.capabilityReport = { source: 'workspace', items: [{ id: 'cq', kind: 'cq', readiness: 'ready' }] }
  assert.equal(object.cqReadiness('cq'), 'ready')
  object.capabilityReport.source = 'published'
  assert.equal(object.cqReadiness('cq'), undefined)
  const before = object.evidenceRefreshKey
  await object.cycleMask({ ...attrs[0] })
  assert.ok(object.evidenceRefreshKey > before)
  assert.equal(object.capabilityReport, null)
  const domain = readFileSync(new URL('./DomainWorkbench.vue', import.meta.url), 'utf8')
  assert.match(domain, /objRefresh\.value\+\+/)
  assert.match(domain, /:refresh-key="objRefresh"/)
})

test('all Cube capability reason codes have localized zh/en entries', () => {
  const messages = readFileSync(new URL('../messages.ts', import.meta.url), 'utf8')
  const codes = [
    'cube_connection_unavailable',
    'cube_publication_required',
    'cube_runtime_not_configured',
    'cube_policy_or_binding_blocked',
    'cube_read_policy_missing',
    'cube_mapping_invalid',
    'cube_member_policy_blocked',
    'cube_object_plan_ready',
    'cube_metric_policy_blocked',
    'cube_metric_plan_ready',
  ]
  for (const code of codes) {
    const count = (messages.match(new RegExp(`\\b${code}:`, 'g')) || []).length
    assert.ok(count >= 2, `${code} must exist in zh-CN and en-US messages`)
  }
})

test('capability reasons use translated stable codes, never raw backend text', async t => {
  const { vm } = fixture(t).component(new URL('./CapabilityPanel.vue', import.meta.url), {
    'vue-i18n': { useI18n: () => ({ t: (key: string) => key, te: (key: string) => ['kg.c1.reasons.object_read_ready','kg.c1.reasons.cube_connection_unavailable'].includes(key) }) },
    'tdesign-vue-next': { MessagePlugin: {} },
    '../api': { getCapabilities: async () => ({ source: 'workspace', domainId: 'd', items: [], checkedAt: 'now' }) },
  }, { domainId: 'd' })
  const panel = vm as any
  assert.equal(panel.reasonText('object_read_ready'), 'kg.c1.reasons.object_read_ready')
  assert.equal(panel.reasonText('cube_connection_unavailable'), 'kg.c1.reasons.cube_connection_unavailable')
  assert.equal(panel.reasonText('unknown_future_code'), 'kg.c1.reasonUnknown')
  assert.equal(panel.reasonText('SECRET raw source error'), 'kg.c1.reasonUnknown')
  const template = readFileSync(new URL('./CapabilityPanel.vue', import.meta.url), 'utf8')
  assert.doesNotMatch(template, /item\.detail/)
})

test('CQ edit cancellation preserves the original spec and a new form clears prior IDs; empty health is not 100', async t => {
  const { vm } = fixture(t).component(new URL('./DomainWorkbench.vue', import.meta.url), {
    'vue-i18n': i18n, 'tdesign-vue-next': { MessagePlugin: {} },
    '../api': {
      listDomains: async () => [], domainStats: async () => ({}), listObjects: async () => [], listRelations: async () => [], listActions: async () => [], listVocabularies: async () => [], listShapes: async () => [], listCQs: async () => [], listVersions: async () => [], listGrants: async () => [], listChanges: async () => [], projectionStatus: async () => null,
      domainGraph: async () => null, getCapabilities: async () => ({ source: 'workspace', items: [] }),
    },
    '@/api/tenant/members': {}, '@/stores/auth': { useAuthStore: () => ({}) }, '../assistant/state': { setOntologyAssistantContext() {} },
  }, { domainId: 'domain', myRole: 'editor', engineMode: 'engine' })
  const domain = vm as any
  await flush()
  const original = { ...cq, verificationSpec: spec() }
  domain.openCQ(original)
  domain.cqForm.verificationSpec.limit = 50
  assert.equal(original.verificationSpec.limit, 10)
  domain.openCQ()
  assert.equal(domain.cqForm.id, undefined)
  assert.equal(domain.cqForm.verificationSpec, null)
  assert.equal(domain.healthDims.some((d: { score: number }) => d.score === 100), false)
})

test('C1 templates compile; result template has no business data, SQL, filters or raw errors', () => {
  for (const name of ['DomainWorkbench', 'ObjectWorkbench', 'CQEvidence', 'CQSpecEditor', 'CapabilityPanel']) {
    const page = new URL(`./${name}.vue`, import.meta.url)
    const { descriptor } = parse(readFileSync(page, 'utf8'))
    const result = compileTemplate({ source: descriptor.template!.content, filename: page.pathname, id: 'c1-test' })
    assert.deepEqual(result.errors, [], name)
    if (name === 'CQEvidence') {
      assert.doesNotMatch(descriptor.template!.content, /JSON\.stringify|run\.(rows|sql|filters|result|error|detail)\b/)
      assert.match(descriptor.template!.content, /confirmPublished/)
      assert.match(descriptor.template!.content, /:disabled="verifying"/)
    }
  }
})
