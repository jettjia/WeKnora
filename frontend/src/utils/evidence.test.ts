import assert from 'node:assert/strict'
import test from 'node:test'
import { buildEvidence, formatTokens } from './evidence'

const OBJECT_ID = '0b6f1c2a-1111-4aaa-8ccc-000000000001'
const ATTR_ID = '0b6f1c2a-2222-4aaa-8ccc-000000000002'
const METRIC_ID = '0b6f1c2a-3333-4aaa-8ccc-000000000003'

const catalogOutput = JSON.stringify({
  domain: { id: OBJECT_ID, name: '退款单', attributeCount: 3 },
  attributes: [
    { id: ATTR_ID, name: '退款金额', type: 'decimal', usable: true },
    { id: METRIC_ID, name: '退款额', kind: 'metric', usable: true },
  ],
})

const queryOutput = JSON.stringify({
  columns: [ATTR_ID],
  rows: [{ [ATTR_ID]: '3200' }],
  fields: [
    { id: ATTR_ID, name: '退款金额', object: '退款单', kind: 'attribute', note: '元' },
    { id: METRIC_ID, name: '退款额', kind: 'metric', aggregation: 'sum' },
  ],
  metadata: {
    executor: 'cube',
    modelVersionId: 'v-abc',
    modelSource: 'published',
    row_coverage: 'full',
    returnedRows: 1,
    more_rows_available: false,
    observedAt: '2026-11-18T10:24:00Z',
    rowScope: { applied: true, visibleScope: ['客户组织 equals orgA'] },
  },
})

const failedQueryOutput = JSON.stringify({
  error_class: 'policy',
  code: 'not_in_read_policy',
  message: '字段不在当前读取策略内',
  remedy: ['联系域管理员开通', '改用其他字段'],
  terminal: true,
})

const toolEvent = (over: Record<string, unknown>) => ({
  type: 'tool_call',
  tool_call_id: 'call-1',
  tool_name: 'kg_query',
  arguments: {},
  pending: false,
  success: true,
  output: '',
  ...over,
})

test('组装口径/步骤/引用/用量,并把参数里的 UUID 映射为业务名', () => {
  const session = {
    agentEventStream: [
      toolEvent({
        tool_call_id: 'call-catalog',
        tool_name: 'kg_catalog',
        output: catalogOutput,
        duration_ms: 12,
      }),
      toolEvent({
        tool_call_id: 'call-query',
        tool_name: 'kg_query',
        arguments: { objectId: OBJECT_ID, metricIds: [METRIC_ID] },
        output: queryOutput,
        duration_ms: 46,
      }),
      { type: 'agent_complete', total_duration_ms: 27000, usage: { prompt_tokens: 48640, completion_tokens: 900 } },
    ],
    knowledge_references: [
      { knowledge_title: '2026年售后与回款口径说明', chunk_type: 'kb' },
      { knowledge_title: '2026年售后与回款口径说明', chunk_type: 'kb' },
      { knowledge_filename: '供应链决策规范.pdf', chunk_type: 'kb' },
    ],
  }

  const ev = buildEvidence(session)
  assert.ok(ev)
  assert.ok(ev.has)

  // 口径:取最后一次带 metadata 的读取
  assert.equal(ev.caliber?.executor, 'cube')
  assert.equal(ev.caliber?.modelVersion, 'v-abc')
  assert.equal(ev.caliber?.rowCoverage, 'full')
  assert.deepEqual(ev.caliber?.rowScope, ['客户组织 equals orgA'])
  assert.ok(ev.caliber?.observedAt?.includes('2026'))

  // 步骤:参数 UUID 已映射(catalog 输出提供 id→name)
  assert.equal(ev.steps.length, 2)
  const queryStep = ev.steps[1]
  assert.equal(queryStep.tool, 'kg_query')
  assert.ok(queryStep.ok)
  assert.equal(queryStep.rowCount, 1)
  assert.deepEqual(queryStep.argsHuman, [`objectId=退款单`, `metricIds=退款额`])

  // 引用:同名去重
  assert.equal(ev.citations.length, 2)
  assert.equal(ev.citations[0].title, '2026年售后与回款口径说明')

  // 用量与总耗时
  assert.equal(ev.usage?.promptTokens, 48640)
  assert.equal(ev.usage?.completionTokens, 900)
  assert.equal(ev.totalMs, 27000)
})

test('失败步骤携带结构化错误,纯文本失败回退 message', () => {
  const structured = buildEvidence({
    agentEventStream: [toolEvent({ success: false, output: failedQueryOutput, error: '字段不在当前读取策略内' })],
  })
  assert.ok(structured)
  assert.equal(structured.steps[0].ok, false)
  assert.equal(structured.steps[0].error?.code, 'not_in_read_policy')
  assert.equal(structured.steps[0].error?.errorClass, 'policy')

  const plain = buildEvidence({
    agentEventStream: [toolEvent({ tool_name: 'web_fetch', success: false, output: 'boom', error: 'boom' })],
  })
  assert.ok(plain)
  assert.equal(plain.steps[0].error?.code, undefined)
  assert.equal(plain.steps[0].error?.message, 'boom')
})

test('纯聊天(无工具/无引用)不展示面板', () => {
  assert.equal(buildEvidence({ agentEventStream: [{ type: 'answer', content: '你好' }] }), null)
  assert.equal(buildEvidence({}), null)
  assert.equal(buildEvidence(null), null)
})

test('进行中的工具不进步骤,字段映射超长截断', () => {
  const ev = buildEvidence({
    agentEventStream: [
      toolEvent({ pending: true, output: '' }),
      toolEvent({
        arguments: { objectId: OBJECT_ID },
        output: catalogOutput,
      }),
    ],
  })
  assert.ok(ev)
  assert.equal(ev.steps.length, 1)
})

test('formatTokens 人类可读', () => {
  assert.equal(formatTokens(48640), '48.6k')
  assert.equal(formatTokens(900), '900')
  assert.equal(formatTokens(undefined), '')
})
