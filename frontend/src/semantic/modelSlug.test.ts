import assert from 'node:assert/strict'
import { test } from 'node:test'
import { isReservedModelSlug, isValidModelSlug } from './modelSlug'

test('model slugs reject Chinese and unsafe publication ids', () => {
  assert.equal(isValidModelSlug('sales_order'), true)
  assert.equal(isValidModelSlug('a1'), true)
  assert.equal(isValidModelSlug('订单'), false)
  assert.equal(isValidModelSlug('SalesOrder'), false)
  assert.equal(isValidModelSlug('1_sales'), false)
  assert.equal(isValidModelSlug('sales-order'), false)
  assert.equal(isValidModelSlug(''), false)
})

test('model slugs reserve the global tenant namespace prefix', () => {
  assert.equal(isReservedModelSlug('t1_orders'), true)
  assert.equal(isReservedModelSlug('t100001_orders'), true)
  assert.equal(isReservedModelSlug('t_orders'), false)
  assert.equal(isReservedModelSlug('orders'), false)
})

import { readFileSync } from 'node:fs'
import { compileTemplate, parse } from '@vue/compiler-sfc'

test('create dialog separates Chinese display title from English model slug', () => {
  const page = new URL('./ModelsTab.vue', import.meta.url)
  const source = readFileSync(page, 'utf8')
  const { descriptor } = parse(source)
  const compiled = compileTemplate({ source: descriptor.template!.content, filename: page.pathname, id: 'semantic-models-tab' })
  assert.deepEqual(compiled.errors, [])
  assert.match(source, /createForm\.title/)
  assert.match(source, /createNameInvalid/)
  assert.match(source, /isValidModelSlug/)
  assert.match(source, /createFailed/)
  assert.match(source, /createNameDuplicate/)
  assert.match(source, /createNameReserved/)
  assert.match(source, /models\.value\.some\(model => model\.name === wanted\)/)
  assert.match(source, /@published="reloadAfterPublish"/)
  assert.match(source, /async function reloadAfterPublish/)
  assert.match(source, /m\.status === 'publish_failed' && m\.last_error/)
  assert.match(source, /m\.last_error/)
})

test('dimension editor explains primary-key trade-offs and exposes real save errors', () => {
  const page = new URL('./ModelEditor.vue', import.meta.url)
  const source = readFileSync(page, 'utf8')
  const { descriptor } = parse(source)
  const compiled = compileTemplate({ source: descriptor.template!.content, filename: page.pathname, id: 'semantic-model-editor' })
  assert.deepEqual(compiled.errors, [])
  assert.match(source, /noPrimaryKeyWarn/)
  assert.match(source, /primaryKeyHint/)
  assert.match(source, /saveFailed/)
  assert.match(source, /memberNameInvalid/)
  assert.match(source, /isValidModelSlug\(row\.name\)/)
  assert.match(source, /modelNameError/)
  assert.match(source, /MessagePlugin\.error\(message\)/)
  assert.match(source, /e\?\.message \|\| t\('semantic\.operationFailed'\)/)
})
