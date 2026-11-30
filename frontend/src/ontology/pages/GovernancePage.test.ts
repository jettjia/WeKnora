import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test, type TestContext } from 'node:test'
import { compileTemplate, parse } from '@vue/compiler-sfc'
import type { ActionRun, RunPreview } from '../api'
import { fixture, flush } from '../../test-utils/vueFixture'

const page = new URL('./GovernancePage.vue', import.meta.url)
const source = readFileSync(page, 'utf8')

function run(overrides: Partial<ActionRun> = {}): ActionRun {
  return {
    id: 'run-1', actionId: 'action-1', actionName: 'Frozen action', actionImpact: 'Frozen impact',
    riskPolicy: null, domainId: 'domain-1', binding: 'api', params: { value: 'frozen' },
    status: 'pending', requestVia: 'agent', requestedBy: 'requester', approverName: '', approveComment: '',
    executedAt: null, result: null, createdAt: '2026-11-04T00:00:00Z',
    contractVersion: 1, contractHash: 'frozen-hash', modelVersionId: 'version-1', modelVersion: 'v1',
    canApprove: true, canRetry: false, ...overrides,
  }
}
function preview(overrides: Partial<RunPreview> = {}): RunPreview {
  return {
    binding: 'api', definitionSource: 'frozen_contract', dataSource: 'none', executable: true,
    targetSummary: 'API · fixed target abc123', contractHash: 'frozen-hash', ...overrides,
  }
}
function deferred<T>() {
  let resolve!: (value: T) => void
  let reject!: (reason: Error) => void
  const promise = new Promise<T>((yes, no) => { resolve = yes; reject = no })
  return { promise, resolve, reject }
}

type State = {
  actRun: (value: ActionRun, kind: 'approve' | 'reject') => Promise<void>
  actConfirm: () => Promise<void>
  retryRun: (value: ActionRun) => Promise<void>
  actTarget: ActionRun | null
  actPreview: RunPreview | null
  actVisible: boolean
  actPreviewLoading: boolean
  actPreviewIssue: string
  actConfirmDisabled: boolean
  runBlockReason: (value: ActionRun) => string
  runTheme: (status: string) => string
}
function governance(t: TestContext, overrides: Record<string, unknown> = {}) {
  const f = fixture(t)
  const calls: [string, string][] = []
  const notices: [string, string][] = []
  const api = {
    listDomains: async () => [], validationReport: async () => null, listAudit: async () => [],
    listAlignments: async () => ({ candidates: [] }), alignmentSuggest: async () => ({ suggestions: [] }),
    listGaps: async () => ({ gaps: [] }), listMaskCandidates: async () => ({ candidates: [] }),
    visibilityMatrix: async () => ({ rows: [] }), decisions: async () => ({ decisions: [] }),
    listRiskTypes: async () => [], listActionRuns: async () => [],
    getActionRun: async (id: string) => { calls.push(['detail', id]); return run({ id }) },
    previewRun: async (id: string) => { calls.push(['preview', id]); return preview() },
    previewAction: () => { assert.fail('Run approval must never preview a workspace action') },
    approveActionRun: async (id: string) => { calls.push(['approve', id]); return run({ id, status: 'success' }) },
    rejectActionRun: async (id: string) => { calls.push(['reject', id]); return run({ id, status: 'rejected' }) },
    retryActionRun: async (id: string) => { calls.push(['retry', id]); return run({ id, status: 'success' }) },
    ...overrides,
  }
  const { vm } = f.component(page, {
    '../api': api,
    'vue-i18n': { useI18n: () => ({ t: (key: string) => key }) },
    'tdesign-vue-next': { MessagePlugin: {
      success: (text: string) => notices.push(['success', text]),
      warning: (text: string) => notices.push(['warning', text]),
      error: (text: string) => notices.push(['error', text]),
    } },
  })
  return { state: vm as State, calls, notices }
}

test('approval reads frozen run detail and preview, waiting before confirmation', async t => {
  const pending = deferred<RunPreview>()
  const h = governance(t, { previewRun: (id: string) => { h.calls.push(['preview', id]); return pending.promise } })
  const opened = h.state.actRun(run(), 'approve')
  assert.equal(h.state.actConfirmDisabled, true)
  assert.equal(h.state.actPreviewLoading, true)
  await h.state.actConfirm()
  assert.deepEqual(h.calls, [['detail', 'run-1'], ['preview', 'run-1']])
  pending.resolve(preview())
  await opened
  assert.equal(h.state.actConfirmDisabled, false)
  assert.equal(h.state.actTarget?.actionImpact, 'Frozen impact')
  await h.state.actConfirm()
  assert.equal(h.calls.at(-1)?.[0], 'approve')
  assert.equal(h.state.actVisible, false)
  assert.deepEqual(h.notices, [['success', 'kg.gov.runSuccess']])
})

test('legacy or blocked records fail closed but rejection stays available without preview', async t => {
  const legacy = run({ contractVersion: undefined, canApprove: undefined, canRetry: undefined })
  const h = governance(t, {
    getActionRun: async () => legacy,
    previewRun: async () => { throw new Error('preview unavailable') },
  })
  await h.state.actRun(legacy, 'approve')
  assert.equal(h.state.actVisible, false)
  assert.equal(h.state.runBlockReason(legacy), 'kg.gov.runLegacyReason')
  await h.state.actRun(legacy, 'reject')
  assert.equal(h.state.actPreviewIssue, 'kg.gov.runPreviewFailed')
  assert.equal(h.state.actConfirmDisabled, false)
  await h.state.actConfirm()
  assert.deepEqual(h.calls, [['reject', 'run-1']])
})

test('preview failures, blocked preview and refreshed permissions disable approve', async t => {
  for (const override of [
    { previewRun: async () => { throw new Error('unavailable') } },
    { previewRun: async () => preview({ executable: false, error: 'server block reason' }) },
    { previewRun: async () => preview({ blockReason: 'legacy contract' }) },
    { previewRun: async () => preview({ definitionSource: 'workspace' }) },
    { previewRun: async () => preview({ executable: undefined }) },
    { getActionRun: async () => run({ canApprove: false, executionBlockReason: 'grant revoked' }) },
  ]) {
    await t.test('blocked preview', async subtest => {
      const h = governance(subtest, override)
      await h.state.actRun(run(), 'approve')
      assert.equal(h.state.actConfirmDisabled, true)
      assert.ok(h.state.actPreviewIssue)
      await h.state.actConfirm()
      assert.equal(h.calls.some(([kind]) => kind === 'approve'), false)
    })
  }
})

test('stale previews cannot replace a reopened run preview', async t => {
  const first = deferred<RunPreview>()
  let count = 0
  const h = governance(t, { previewRun: () => ++count === 1 ? first.promise : Promise.resolve(preview({ targetSummary: 'second' })) })
  const older = h.state.actRun(run(), 'approve')
  h.state.actVisible = false
  await h.state.actRun(run(), 'approve')
  assert.equal(h.state.actPreview?.targetSummary, 'second')
  first.resolve(preview({ targetSummary: 'stale' }))
  await older
  assert.equal(h.state.actPreview?.targetSummary, 'second')
  assert.equal(h.state.actConfirmDisabled, false)
})

test('retry uses the server capability rather than approver names or status guesses', async t => {
  const h = governance(t)
  for (const row of [
    run({ status: 'failed', approverName: 'Admin', canRetry: undefined, contractVersion: undefined }),
    run({ status: 'unknown', canRetry: false }),
    run({ status: 'executing', canRetry: false }),
    run({ status: 'failed', canRetry: false, executionBlockReason: 'target changed' }),
  ]) await h.state.retryRun(row)
  assert.deepEqual(h.calls, [])
  await h.state.retryRun(run({ status: 'failed', approverName: '', canRetry: true }))
  assert.deepEqual(h.calls, [['retry', 'run-1']])
  assert.equal(h.state.runBlockReason(run({ status: 'unknown' })), 'kg.gov.runUnknownReason')
  assert.equal(h.state.runTheme('unknown'), 'danger')
  assert.equal(h.state.runTheme('executing'), 'warning')
})

test('failed or uncertain execution responses never show an executed-success toast', async t => {
  for (const status of ['failed', 'unknown', 'executing'] as const) {
    await t.test(status, async subtest => {
      const h = governance(subtest, { approveActionRun: async () => run({ status, canApprove: false }) })
      await h.state.actRun(run(), 'approve')
      await h.state.actConfirm()
      assert.equal(h.notices.some(([kind]) => kind === 'success'), false)
      assert.equal(h.notices[0]?.[1], 'kg.gov.run' + status.charAt(0).toUpperCase() + status.slice(1))
    })
  }
})

test('duplicate clicks cannot send a second approval', async t => {
  const response = deferred<ActionRun>()
  let approvals = 0
  const h = governance(t, { approveActionRun: () => { approvals++; return response.promise } })
  await h.state.actRun(run(), 'approve')
  const first = h.state.actConfirm()
  await h.state.actConfirm()
  assert.equal(approvals, 1)
  response.resolve(run({ status: 'success' }))
  await first
  await flush()
})

test('template uses disabled gates, safe targets and explicit frozen/live provenance', () => {
  const { descriptor } = parse(source)
  const compiled = compileTemplate({ source: descriptor.template!.content, filename: page.pathname, id: 'governance-runs-test' })
  assert.deepEqual(compiled.errors, [])
  assert.match(source, /:confirm-btn="\{ disabled: actConfirmDisabled, loading: !!actingRun \}"/)
  assert.match(source, /:disabled="row\.canApprove !== true/)
  assert.match(source, /:disabled="row\.canRetry !== true/)
  assert.match(source, /actPreview\.targetSummary/)
  assert.match(source, /actPreview\.dataSource === 'live'/)
  assert.match(source, /actPreview\.currentData === true/)
  assert.match(source, /actPreview\.definitionSource === 'frozen_contract'/)
  assert.doesNotMatch(source, /api\.previewAction|actPreview\.(url|body|authData|contract)\b/)
  const objectWorkbench = readFileSync(new URL('../components/ObjectWorkbench.vue', import.meta.url), 'utf8')
  assert.match(objectWorkbench, /executing: t\('kg\.gov\.runExecuting'\)/)
  assert.match(objectWorkbench, /unknown: t\('kg\.gov\.runUnknown'\)/)
})

test('OntologyStudio exposes a single semantic nav target and the publish wizard closes deterministically', () => {
  const studio = readFileSync(new URL('../OntologyStudio.vue', import.meta.url), 'utf8')
  assert.match(studio, /:aria-label="t\(item\.label\) \+ \('experimental' in item && item\.experimental \? ' ' \+ t\('kg\.nav\.experimentalTag'\) : ''\)"/)
  assert.match(studio, /<span v-if="'experimental' in item && item\.experimental" class="kg-nav__exp" aria-hidden="true">/)
  const workbench = readFileSync(new URL('../components/DomainWorkbench.vue', import.meta.url), 'utf8')
  assert.match(workbench, /@close="closePub"/)
  assert.match(workbench, /function closePub\(\)/)
  assert.match(workbench, /pubVisible\.value = false/)
  assert.match(workbench, /pubStep\.value = 1/)
  assert.match(workbench, /@click="closePub"/)
  assert.match(workbench, /publishEmptyBlocked/)
  assert.match(workbench, /pubCanEnterNextStep/)
  assert.match(workbench, /:disabled="!pubCanEnterNextStep"/)
  assert.match(workbench, /runPublishValidation/)
  assert.match(workbench, /publishRetryValidation/)
  assert.match(workbench, /publishBlockers/)
  assert.match(workbench, /publishBlockedDetail/)
  assert.match(workbench, /gotoPublishBlocker/)
  assert.match(workbench, /publishBlockerReason/)
  assert.match(workbench, /function dedupePendingChanges/)
})

test('OntologyStudio keeps the platform navigation shell visible on its route', () => {
  const platformSource = readFileSync(new URL('../../views/platform/index.vue', import.meta.url), 'utf8')
  assert.doesNotMatch(platformSource, /main--ontology-focus/)
  assert.doesNotMatch(platformSource, /isOntologyStudio/)
})

test('run read APIs address run IDs, not action IDs or posted client parameters', t => {
  const f = fixture(t)
  const calls: string[] = []
  const api = f.evaluate(readFileSync(new URL('../api.ts', import.meta.url), 'utf8'), {
    '@/utils/request': { get: (path: string) => { calls.push(path); return Promise.resolve({}) } },
  })
  api.getActionRun('run-123')
  api.previewRun('run-123')
  assert.deepEqual(calls, ['/api/v1/ontology/action-runs/run-123', '/api/v1/ontology/action-runs/run-123/preview'])
})
