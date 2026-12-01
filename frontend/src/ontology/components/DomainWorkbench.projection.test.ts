import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test, type TestContext } from 'node:test'
import { compileTemplate, parse } from '@vue/compiler-sfc'
import { fixture, flush } from '../../test-utils/vueFixture'
import type { ProjectionState } from '../api'

const page = new URL('./DomainWorkbench.vue', import.meta.url)
const state = (status: ProjectionState['status']): ProjectionState => ({
  key: 'release', generation: 3, versionId: 'v3', version: 'v1.2.0', snapshotHash: 'snapshot', payloadHash: 'payload',
  confirmedGeneration: status === 'synced' ? 3 : 2, confirmedVersionId: 'v2', status,
  errorCode: 'SECRET-never-render', updatedAt: '2026-11-04T00:00:00Z',
})
function workbench(t: TestContext, status: ProjectionState['status'], failStatus = false, blocked = false) {
  const notices: [string, string][] = []
  const api = {
    listDomains: async () => [{ id: 'domain', name: 'Domain' }], domainStats: async () => ({}),
    listObjects: async () => [], listRelations: async () => [], listActions: async () => [],
    listVocabularies: async () => [], listShapes: async () => [], listCQs: async () => [],
    listVersions: async () => [{ id: 'v3', version: 'v1.2.0' }], listGrants: async () => [], listChanges: async () => [],
    projectionStatus: async () => { if (failStatus) throw new Error('SECRET'); return state(status) },
    retryProjection: async () => state('synced'),
    domainGraph: async () => ({ nodes: [], edges: [] }),
    publishVersion: async () => {
      if (blocked) {
        return {
          version: 'v2.0.0', projected: false, projectionStatus: status, projectionError: '',
          published: false, blockers: [
            { section: '对象', name: '订单', reason: '必填属性「客户」尚未绑定物理字段', goTo: 'objects', id: 'object-1' },
          ],
        }
      }
      return { version: 'v1.2.0', projected: status === 'synced', projectionStatus: status, projectionError: 'SECRET' }
    },
    validateDomain: async () => ({ conforms: true, source: 'builtin', validationMode: 'model_only' }),
  }
  const { vm } = fixture(t).component(page, {
    '../api': api,
    'vue-i18n': { useI18n: () => ({ t: (key: string, values?: Record<string, unknown>) => key + (values ? JSON.stringify(values) : '') }) },
    'tdesign-vue-next': { MessagePlugin: {
      success: (text: string) => notices.push(['success', text]),
      warning: (text: string) => notices.push(['warning', text]),
      error: (text: string) => notices.push(['error', text]),
    } },
    '@/api/tenant/members': { fetchAllTenantMembers: async () => [] },
    '@/stores/auth': { useAuthStore: () => ({}) },
    '../assistant/state': { setOntologyAssistantContext() {} },
  }, { domainId: 'domain', myRole: 'admin', engineMode: 'engine' })
  return { vm: vm as {
    projectionLabel: string
    projectionMeta: string
    currentVersion: string
    canRetryProjection: boolean
    publishing: boolean
    pubVisible: boolean
    publishBlockers: Array<{ id: string; reason: string; goTo: string }>
    publishError: string
    retryProjection(): Promise<void>
    publish(): Promise<void>
    validate(): Promise<void>
    gotoPublishBlocker(blocker: { goTo: string }): void
    ttlText: string
  }, notices }
}

test('publish keeps database release success distinct from projection synchronization', async t => {
  for (const status of ['synced', 'degraded', 'unsupported', 'pending'] as const) {
    await t.test(status, async sub => {
      const h = workbench(sub, status)
      await flush()
      await h.vm.publish()
      assert.equal(h.notices[0][0], status === 'synced' ? 'success' : 'warning')
      assert.equal(h.vm.publishing, false)
      assert.match(h.notices[0][1], new RegExp(status === 'synced' ? 'publishOK' : status === 'unsupported' ? 'publishUnsupported' : 'publishDegraded'))
      assert.match(h.vm.projectionMeta, /v1.2.0/)
      assert.match(h.vm.projectionMeta, /"g":3/)
      assert.equal(h.notices[0][1].includes('SECRET'), false)
      assert.equal(h.vm.projectionLabel.includes('SECRET'), false)
    })
  }
})

test('publish blockers stay visible in the wizard and can be located safely', async t => {
  const h = workbench(t, 'synced', false, true)
  await flush()
  h.vm.pubVisible = true
  await h.vm.publish()
  assert.equal(h.vm.pubVisible, true)
  assert.equal(h.vm.publishBlockers.length, 1)
  assert.equal(h.vm.publishBlockers[0].reason, '必填属性「客户」尚未绑定物理字段')
  assert.equal(h.vm.publishBlockers[0].goTo, 'objects')
  assert.equal(h.vm.publishError, 'kg.dw.publishBlockedDetail{"n":1}')
  assert.equal(h.notices[0][0], 'warning')
  h.vm.gotoPublishBlocker(h.vm.publishBlockers[0])
  assert.equal(h.vm.pubVisible, false)
})

test('missing projection metadata cannot claim sync or prevent workspace loading', async t => {
  const h = workbench(t, 'synced', true)
  await flush()
  assert.equal(h.vm.currentVersion, 'v1.2.0')
  assert.equal(h.vm.projectionLabel, 'kg.dw.projectionUnknown')
  await h.vm.validate()
  assert.match(h.vm.ttlText, /validationModelOnly/)
})

test('degraded projection can be retried from the version header', async t => {
  const h = workbench(t, 'degraded')
  await flush()
  assert.equal(h.vm.canRetryProjection, true)
  await h.vm.retryProjection()
  assert.deepEqual(h.notices.at(-1), ['success', 'kg.dw.projectionRetryOK'])
  assert.equal(h.vm.projectionLabel, 'kg.dw.projectionSynced')
  assert.equal(h.vm.canRetryProjection, false)
})

test('version status template compiles and renders no raw projection errors', () => {
  const source = readFileSync(page, 'utf8')
  const { descriptor } = parse(source)
  const compiled = compileTemplate({ source: descriptor.template!.content, filename: page.pathname, id: 'projection-test' })
  assert.deepEqual(compiled.errors, [])
  assert.match(descriptor.template!.content, /projectionLabel/)
  assert.match(descriptor.template!.content, /projectionMeta/)
  assert.doesNotMatch(descriptor.template!.content, /projection\??\.(errorCode|projectionError)/)
})
