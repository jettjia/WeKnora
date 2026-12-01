import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test } from 'node:test'
import { compileTemplate, parse } from '@vue/compiler-sfc'
import { columnsToDimensions, cubeDimensionTypeFor, parseSourceTable, slugifyDimensionName } from './draftFields'

test('parseSourceTable reads schema-qualified and unqualified FROM targets', () => {
  assert.deepEqual(parseSourceTable('SELECT * FROM public.orders WHERE deleted_at IS NULL'), { schema: 'public', table: 'orders' })
  assert.deepEqual(parseSourceTable('select * from `sales_order`'), { schema: '', table: 'sales_order' })
  assert.equal(parseSourceTable('SELECT 1'), null)
})

test('cube type inference covers common source columns', () => {
  assert.equal(cubeDimensionTypeFor('boolean'), 'boolean')
  assert.equal(cubeDimensionTypeFor('tinyint(1)'), 'boolean')
  assert.equal(cubeDimensionTypeFor('bigint'), 'number')
  assert.equal(cubeDimensionTypeFor('decimal(12,2)'), 'number')
  assert.equal(cubeDimensionTypeFor('timestamp without time zone'), 'time')
  assert.equal(cubeDimensionTypeFor('varchar(255)'), 'string')
})

test('columnsToDimensions preserves primary keys, skips soft-delete and deduplicates names', () => {
  const rows = columnsToDimensions([
    { name: 'order_id', data_type: 'int', primary_key: true, nullable: false },
    { name: 'customer name', data_type: 'varchar', primary_key: false, nullable: true },
    { name: 'customer-name', data_type: 'varchar', primary_key: false, nullable: true },
    { name: 'deleted_at', data_type: 'timestamp', primary_key: false, nullable: true },
  ])
  assert.deepEqual(rows.map(row => row.name), ['order_id', 'customer_name', 'customer_name_3'])
  assert.equal(rows[0].primaryKey, true)
  assert.equal(rows[1].type, 'string')
  assert.equal(slugifyDimensionName(' 订单 ID '), 'id')
})

test('dimension editor exposes automatic field detection without executing queries', () => {
  const page = new URL('./ModelEditor.vue', import.meta.url)
  const source = readFileSync(page, 'utf8')
  const { descriptor } = parse(source)
  const compiled = compileTemplate({ source: descriptor.template!.content, filename: page.pathname, id: 'semantic-model-editor' })
  assert.deepEqual(compiled.errors, [])
  assert.match(source, /@click="autoParseDimensions"/)
  assert.match(source, /:loading="parsingDimensions"/)
  assert.match(source, /parseDimensionHint/)
  assert.match(source, /listColumns\(form\.value\.connection_id/)
  assert.doesNotMatch(source, /listColumns[\s\S]{0,300}(previewModel|runPreview)/)
})
