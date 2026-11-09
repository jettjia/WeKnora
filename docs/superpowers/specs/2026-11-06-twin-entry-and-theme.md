# 数字孪生入口恢复与主题化

日期：2026-11-06
范围：`frontend/src/ontology`、`internal/ontology/twinspec`、`examples/skills/ai-twin-scene`

## 背景

发布冻结时用 `SANDBOX_TWIN_UI_ENABLED=false` 同时隐藏了“推演沙盘”和
“AI 数字孪生”入口。两个页面都按深色作战台编写，并在挂载时强制
`documentElement[theme-mode]=dark`；生成场景使用的 Skill 模板
`assets/base.html` 也是深色工业风，因此新建场景默认黑底。

本次恢复两个入口，并让沙盘与孪生都跟随 WeKnora 主题
（不提供页面内主题开关）。

## 入口

- `OntologyStudio.vue` 的 `SANDBOX_TWIN_UI_ENABLED` 改为 `true`，沙盘与孪生
  页签、`?twinShare=` 直达同时恢复。
- 保留开关本身：后续若需再次冻结，改回 `false` 即可，页面与后端路由不动。

## 工作室 / 沙盘主题

`TwinPage.vue` 根节点新增 `data-ait-theme="light|dark"`，
`SandboxPage.vue` 根节点新增 `data-sbx-theme="light|dark"`，并在
`sandbox.css` 中按作用域覆盖 Tailwind 主题变量：

- **背景色直接复用 TDesign 令牌**：页面 `--td-bg-color-page`、卡片
  `--td-bg-color-container`、次级容器/内嵌块
  `--td-bg-color-secondarycontainer`、侧栏 `--td-bg-color-sidebar`，
  描边 `--td-component-stroke` / `--td-component-border`，文字
  `--td-text-color-primary/secondary/placeholder`。
- 中性色阶 `--color-slate-50..950` 在浅色作用域映射到上述 TDesign 灰阶，
  原有 `bg-slate-800` / `text-slate-100` / `border-slate-700` 等类自动换色。
- **品牌色统一为 WeKnora 绿**：原蓝/青系（cyan/blue/indigo）在明暗两个
  主题下都收口到 `--td-brand-color`；不再使用蓝青渐变作为主按钮。
- 语义色映射到 `--td-success-color` / `--td-warning-color` /
  `--td-error-color`；图表的紫色/蓝色改用应用级
  `--app-accent-purple` / `--app-accent-blue`，与本体页保持一致。
- **按钮对齐 TDesign**：6px 圆角、扁平无渐变、无霓虹投影；主按钮品牌绿，
  浅色下中性按钮白底+描边，选中/主操作型中性按钮品牌浅底+品牌描边。
  沙盘阶段 pill 改为 TDesign 标签风格。
- 页面底色、头部、侧栏、卡片、悬停态改用 `--ait-*` / `--sbx-*` 变量，
  浅色采用“浅灰页面底 + 白色面板 + 浅灰内嵌块”的层级。
- 浅色作用域把 `shadow-xl/2xl/lg/md` 收敛为轻量卡片阴影；表单控件统一
  白底；复选框/单选框使用品牌绿。
- 沙盘的因果链 SVG 改用 `--sbx-node/-edge/-text/-faint` 与
  `--app-accent-*`，节点、连线、图例、阶段 pill 颜色一致；画布保留点阵底纹。
- 浅色作用域单独覆盖滚动条颜色。

主题解析：

- `useTheme` 新增共享 `effectiveTheme`（解析 `system` 后的 light/dark），
  TwinPage / SandboxPage 不再读取 `theme-mode` DOM 属性。
- 两个页面始终跟随 WeKnora 当前主题，页面内不提供独立主题开关。
- 两个页面都不再修改 `documentElement[theme-mode]`，离开页面无需恢复；
  全局主题与其他页面不受影响。

## 新场景默认浅色

- 后端 `twinspec.Normalize` 缺省 `theme.designSystem` 从 `industrial-dark`
  改为 `industrial-light`；显式声明 `industrial-dark` 仍然合法。
- 生成提示词（`twin/prompt.ts`）要求默认浅色工作台，并只在用户明确要求
  深色时使用 `industrial-dark`；Scene Spec 骨架补上 `theme`。
- Skill 模板的强调色同步改为 WeKnora 品牌绿（`#07c05f`），成功/警告/错误
  使用 TDesign 语义色，图表辅助色使用应用级紫色。
- Skill 模板 `examples/skills/ai-twin-scene/assets/base.html` 的 CSS tokens、
  顶栏、卡片、状态 chip、表格等改为浅色；`references/design-system.md`
  与 `SKILL.md`/`README.md` 同步。
- 已发布场景的 HTML 产物不可变，保持原样；主题只影响新生成/新采纳的版本。

## 边界

- 不做 iframe 注入式换肤：旧产物是已评审的不可变版本，强行覆盖可能破坏
  其视觉与评审结论。
- “换背景”指工作室浅/深主题，不包含背景图片/纹理选择。
- 沙盘与孪生是两个独立视觉体系：沙盘仍为深色作战台。

## 验证（2026-11-06）

- `npm run type-check` 通过。
- `npm test`：2694 通过 / 1 跳过。
- `npm run build` 通过。
- `go test ./internal/ontology/twinspec` 通过（含默认 `industrial-light` 断言）。
- `python3 -I scripts/validate.py assets/base.html`：`ok=true`，仅剩占位符提示。
- 浏览器截图核对：工作室浅色/深色两种作用域、浅色 Skill 模板均正常。

## 发布注意

`examples/skills/ai-twin-scene/dist/` 被 `.gitignore` 忽略。修改模板后需要
本地执行 `python3 build.py` 重新打包，并在 Settings > Skills > Catalog
重新上传/安装，测试沙箱才会使用新的浅色模板。