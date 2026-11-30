import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test, type TestContext } from 'node:test'
import { compileTemplate, parse } from '@vue/compiler-sfc'
import type { DomainView, QuestionLogHarvest, QuestionLogSuggestion } from '../api'
import { fixture, flush } from '../../test-utils/vueFixture'

function same(actual: unknown, expected: unknown) {
  assert.deepEqual(JSON.parse(JSON.stringify(actual)), expected)
}

const page = new URL('./HarvestPage.vue', import.meta.url)
const source = readFileSync(page, 'utf8')

export function harvest(overrides: Partial<QuestionLogHarvest> = {}) {
  const data: QuestionLogHarvest = {
    totalCalls: 3,
    topQuestions: [{ value: '上月订单合计', count: 2 }],
    topSearchTerms: [{ value: '订单', count: 2 }],
    topObjects: [{ value: '订单对象', count: 1 }],
    refusals: [{ value: 'object_not_readable', count: 1 }],
    suggestions: [
      {
        id: 'sug-1',
        type: 'semantic_mismatch',
        question: '上月订单合计',
        searchTerm: '订单',
        objectId: '订单对象',
        domainIds: ['domain-1'],
        count: 2,
        reason: '原问与搜索词不一致',
        action: '补对象或词表',
        status: 'pending',
      },
    ],
    since: '2026-11-27T00:00:00Z',
    ...overrides,
  }
  const domains: DomainView[] = [
    {
      id: 'domain-1', name: '销售域', iri: '', description: '', status: 'active', audience: '',
      ownerName: '', myRole: 'admin',
      stats: { objects: 1, relations: 0, actions: 0, vocabularies: 0, shapes: 0, competencyQuestions: 0, grants: 0 },
    },
    {
      id: 'domain-2', name: '供应链域', iri: '', description: '', status: 'active', audience: '',
      ownerName: '', myRole: 'admin',
      stats: { objects: 1, relations: 0, actions: 0, vocabularies: 0, shapes: 0, competencyQuestions: 0, grants: 0 },
    },
  ]
  return { data, domains }
}

type State = {
  data: QuestionLogHarvest | null
  domains: DomainView[]
  loading: boolean
  actionVisible: boolean
  cqCreating: boolean
  selectedSuggestion: QuestionLogSuggestion | null
  selectedDomainId: string
  note: string
  suggestionRows: Array<QuestionLogSuggestion & { _key: string }>
  domainOptions: Array<{ value: string; label: string }>
  typeLabel: (type: string) => string
  actionTip: (type: string) => string
  statusLabel: (status: string) => string
  statusTheme: (status: string) => string
  tagTheme: (type: string) => string
  openAction: (row: QuestionLogSuggestion & { _key: string }) => void
  jumpToDomain: (tab: string) => void
  registerCQ: () => Promise<void>
  dismissSuggestion: () => Promise<void>
  goGovernance: () => void
  load: () => Promise<void>
  loadDomains: () => Promise<void>
}

export function mountHarvest(t: TestContext, overrides: {
  api?: Record<string, unknown>
  props?: Record<string, unknown>
} = {}) {
  const f = fixture(t)
  const { data, domains } = harvest()
  const calls: Array<[string, unknown[]]> = []
  const notices: Array<[string, string]> = []
  const gotos: Array<unknown> = []
  const api = {
    getQuestionLogHarvest: async () => { calls.push(['getQuestionLogHarvest', []]); return data },
    listDomains: async () => { calls.push(['listDomains', []]); return domains },
    updateHarvestSuggestion: async (...args: [string, { status: string; note?: string }]) => {
      calls.push(['updateHarvestSuggestion', args])
      return null
    },
    createCQ: async (...args: unknown[]) => { calls.push(['createCQ', args]); return ({ id: 'new-cq' }) },
    ...overrides.api,
  }
  const { vm } = f.component(page, {
    '../api': api,
    'vue-i18n': { useI18n: () => ({ t: (key: string) => key }) },
    'tdesign-vue-next': { MessagePlugin: {
      success: (text: string) => notices.push(['success', text]),
      error: (text: string) => notices.push(['error', text]),
    } },
  }, { onGoto: (payload: unknown) => gotos.push(payload), ...overrides.props })
  return {
    state: vm as State,
    calls,
    notices,
    gotos,
    data,
    domains,
    api,
  }
}

test('問数回收页加载数据并把建议绑定到业务域', async t => {
  const h = mountHarvest(t)
  await flush()

  assert.equal(h.state.data?.totalCalls, 3)
  assert.equal(h.state.data?.topQuestions[0].value, '上月订单合计')
  assert.equal(h.state.data?.topSearchTerms[0].value, '订单')
  assert.equal(h.state.data?.topObjects[0].value, '订单对象')
  assert.equal(h.state.data?.refusals[0].value, 'object_not_readable')
  assert.equal(h.state.suggestionRows.length, 1)
  assert.equal(h.state.suggestionRows[0]._key, 'semantic_mismatch-0')
  same(h.state.domainOptions.map(x => x.label), ['销售域', '供应链域'])
  assert.equal(h.state.loading, false)
  assert.equal(h.calls.filter(([name]) => name === 'getQuestionLogHarvest').length, 1)
  assert.equal(h.calls.filter(([name]) => name === 'listDomains').length, 1)
})

test('建议弹窗会优先选中建议自带域，并允许切换业务域跳转', async t => {
  const h = mountHarvest(t)
  await flush()

  const row = h.state.suggestionRows[0]
  h.state.openAction(row)
  assert.equal(h.state.actionVisible, true)
  assert.equal(h.state.selectedSuggestion?.id, 'sug-1')
  assert.equal(h.state.note, '')
  assert.equal(h.state.selectedDomainId, 'domain-1')

  h.state.selectedDomainId = 'domain-2'
  h.state.note = '对象命名不一致'
  h.state.jumpToDomain('vocab')
  same(h.calls.at(-1), [
    'updateHarvestSuggestion',
    ['sug-1', { status: 'in_progress', note: '对象命名不一致' }],
  ])
  same(h.gotos.at(-1), { view: 'domains', domainId: 'domain-2', tab: 'vocab' })
  assert.equal(h.state.actionVisible, false)
})

test('登记能力问题前会先更新建议状态，并只进入当前业务域的 CQ 页', async t => {
  const h = mountHarvest(t)
  await flush()

  h.state.openAction(h.state.suggestionRows[0])
  h.state.note = '登记为本月核心问题'
  await h.state.registerCQ()

  const updateCall = h.calls.find(([name]) => name === 'updateHarvestSuggestion')
  assert.equal(updateCall?.[0], 'updateHarvestSuggestion')
  const cqCall = h.calls.find(([name]) => name === 'createCQ')
  assert.equal(cqCall?.[0], 'createCQ')
  const args = updateCall?.[1] as [string, { status: string; note?: string }]
  assert.equal(args[0], 'sug-1')
  assert.equal(args[1].status, 'accepted')
  assert.equal(args[1].note, '登记为本月核心问题')
  same(h.gotos.at(-1), { view: 'domains', domainId: 'domain-1', tab: 'cqs' })
  assert.equal(h.state.actionVisible, false)
})

test('忽略建议只更新状态并刷新页面，不会登记能力问题', async t => {
  const h = mountHarvest(t)
  await flush()

  h.state.openAction(h.state.suggestionRows[0])
  h.state.note = '误报，不处理'
  await h.state.dismissSuggestion()

  assert.equal(h.calls.some(([name]) => name === 'createCQ'), false)
  same(h.calls.at(-2), [
    'updateHarvestSuggestion',
    ['sug-1', { status: 'dismissed', note: '误报，不处理' }],
  ])
  assert.equal(h.state.actionVisible, false)
  assert.equal(h.gotos.length, 0)
})

test('状态和建议类型使用明确的中文标签与语义色', async t => {
  const h = mountHarvest(t)
  await flush()

  assert.equal(h.state.typeLabel('semantic_mismatch'), 'kg.harvest.types.semanticMismatch')
  assert.equal(h.state.typeLabel('missing_search_term'), 'kg.harvest.types.missingSearchTerm')
  assert.equal(h.state.typeLabel('coverage_gap'), 'kg.harvest.types.coverageGap')
  assert.equal(h.state.typeLabel('refusal'), 'kg.harvest.types.refusal')
  assert.equal(h.state.typeLabel('empty_result'), 'kg.harvest.types.emptyResult')

  assert.equal(h.state.statusLabel('pending'), 'kg.harvest.statusLabels.pending')
  assert.equal(h.state.statusLabel('in_progress'), 'kg.harvest.statusLabels.inProgress')
  assert.equal(h.state.statusLabel('accepted'), 'kg.harvest.statusLabels.accepted')
  assert.equal(h.state.statusLabel('dismissed'), 'kg.harvest.statusLabels.dismissed')

  assert.equal(h.state.statusTheme('pending'), 'primary')
  assert.equal(h.state.statusTheme('in_progress'), 'warning')
  assert.equal(h.state.statusTheme('accepted'), 'success')
  assert.equal(h.state.statusTheme('dismissed'), 'default')

  assert.equal(h.state.tagTheme('semantic_mismatch'), 'warning')
  assert.equal(h.state.tagTheme('refusal'), 'danger')
  assert.equal(h.state.tagTheme('coverage_gap'), 'primary')
  assert.equal(h.state.tagTheme('empty_result'), 'primary')
})

test('建议弹窗的提示文案覆盖所有建议类型', async t => {
  const h = mountHarvest(t)
  await flush()

  assert.equal(h.state.actionTip('semantic_mismatch'), 'kg.harvest.tips.semanticMismatch')
  assert.equal(h.state.actionTip('missing_search_term'), 'kg.harvest.tips.missingSearchTerm')
  assert.equal(h.state.actionTip('coverage_gap'), 'kg.harvest.tips.coverageGap')
  assert.equal(h.state.actionTip('refusal'), 'kg.harvest.tips.refusal')
  assert.equal(h.state.actionTip('empty_result'), 'kg.harvest.tips.emptyResult')
})

test('boundary: 无建议时不允许跳转或登记能力问题', async t => {
  const h = mountHarvest(t, { api: { getQuestionLogHarvest: async () => ({
    totalCalls: 0, topQuestions: [], topSearchTerms: [], topObjects: [], refusals: [], suggestions: [], since: '2026-11-27T00:00:00Z',
  }) } })
  await flush()
  assert.equal(h.state.suggestionRows.length, 0)
  assert.equal(h.state.actionVisible, false)
  h.state.jumpToDomain('objects')
  assert.equal(h.calls.some(([name]) => name === 'updateHarvestSuggestion'), false)
  assert.equal(h.gotos.length, 0)
})

test('Template 层保留问数回收页关键交互和安全边界', () => {
  const { descriptor } = parse(source)
  const compiled = compileTemplate({
    source: descriptor.template!.content,
    filename: page.pathname,
    id: 'ontology-harvest-page-test',
  })
  assert.deepEqual(compiled.errors, [])

  assert.match(source, /<t-dialog\s+v-model:visible="actionVisible"/)
  assert.match(source, /:data="suggestionRows"/)
  assert.match(source, /row-key="_key"/)
  assert.match(source, /:columns="suggestionColumns"/)
  assert.match(source, /<template #status="\{ row \}"/)
  assert.match(source, /<template #operation="\{ row \}"/)
  assert.match(source, /harvest-action__diagnosis/)
  assert.match(source, /selectedSuggestion\.reason/)
  assert.match(source, /selectedSuggestion\.action/)
  assert.match(source, /selectedSuggestion\.objectId/)
  assert.match(source, /selectedSuggestion\.type === 'refusal'/)
  assert.match(source, /@click="goGovernance"/)
  assert.match(source, /@click="dismissSuggestion"/)
  assert.match(source, /@click="registerCQ"/)
  assert.match(source, /@click="jumpToDomain\('objects'\)"/)
  assert.match(source, /@click="jumpToDomain\('vocab'\)"/)
  assert.match(source, /@click="load"/)
  assert.match(source, /:options="domainOptions"/)
  assert.doesNotMatch(source, /@click="switchView\('domains'\)"/)
})
