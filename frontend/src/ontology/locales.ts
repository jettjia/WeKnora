// 知识图谱模块的 i18n 注册：import '@/ontology' 副作用即合并 locale,
// 不触碰上游 locale 文件(fork 纪律:上游冲突面最小化)。
import i18n from '@/i18n'
import { messages } from './messages'

export function mergeLocaleMessage() {
  for (const [locale, bundle] of Object.entries(messages)) {
    i18n.global.mergeLocaleMessage(locale, bundle as Record<string, unknown>)
  }
}

// 也导出菜单键,便于类型检查与测试对齐
export const MENU_KEY = 'menu.knowledgeGraph'
