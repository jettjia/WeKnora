import assert from 'node:assert/strict'
import { test } from 'node:test'

import { messages } from './messages.ts'

// 模块 5 语言包键位必须完全对齐(与上游 localeKeyAudit 同纪律);
// ja/ru/ko 暂复用 zh 文案,键位一致保证切换语言不缺键。
function flatten(obj: Record<string, unknown>, prefix = ''): string[] {
  return Object.entries(obj).flatMap(([k, v]) =>
    typeof v === 'object' && v !== null ? flatten(v as Record<string, unknown>, `${prefix}${k}.`) : [`${prefix}${k}`],
  )
}

test('ontology locale bundles keep key parity across all five locales', () => {
  const locales = Object.keys(messages)
  assert.deepEqual(locales.sort(), ['en-US', 'ja-JP', 'ko-KR', 'ru-RU', 'zh-CN'])
  const reference = flatten(messages['zh-CN']).sort()
  assert.ok(reference.length > 50, 'bundle should carry a real key set')
  for (const locale of locales) {
    assert.deepEqual(flatten(messages[locale as keyof typeof messages]).sort(), reference, locale)
  }
})

test('menu key merges under menu.knowledgeGraph', () => {
  for (const bundle of Object.values(messages)) {
    assert.equal(typeof (bundle as Record<string, any>).menu.knowledgeGraph, 'string')
  }
})
