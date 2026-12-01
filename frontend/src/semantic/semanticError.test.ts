import assert from 'node:assert/strict'
import { test } from 'node:test'
import { humanizeSemanticError, semanticErrorText } from './semanticError'

test('semantic errors extract request message and explain invalid member ids', () => {
  assert.equal(
    semanticErrorText({ message: 'dimension name "SOREFERENCES" is invalid' }, 'fallback'),
    '维度标识「SOREFERENCES」不合法：只能使用小写英文字母、数字和下划线，并以小写字母开头。',
  )
  assert.equal(
    semanticErrorText({ response: { data: { error: 'cube must provide sql' } } }, 'fallback'),
    '模型缺少 SQL 查询。请填写来源表或 SELECT 语句。',
  )
})

test('unknown semantic errors remain available instead of being hidden', () => {
  assert.equal(semanticErrorText({ message: 'backend-specific detail' }, 'fallback'), 'backend-specific detail')
  assert.equal(semanticErrorText(null, 'fallback'), 'fallback')
})

test('Cube compile failures use actionable wording', () => {
  assert.match(humanizeSemanticError('model orders compile poll timeout (60s)'), /Cube 编译超时/)
  assert.match(humanizeSemanticError('Error: Duplicate datasource ID'), /数据源标识/)
})
