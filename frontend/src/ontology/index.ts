// 知识图谱·本体建模模块入口。router/index.ts 的 side-effect import 触发
// 模块级 locale 合并;路由懒加载只引入页面组件。
import { mergeLocaleMessage } from './locales'

mergeLocaleMessage()
