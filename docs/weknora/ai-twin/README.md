# AI 数字孪生 · 企业级交付资料

本目录是 AI 数字孪生对外交付的 Phase A（方案与安全基线）资料。代码侧同步落地了 Scene Spec v1：

- 服务端类型与校验：`internal/ontology/twinspec/spec.go`
- JSON Schema：`internal/ontology/twinspec/scene-spec.schema.json`
- 前端类型：`frontend/src/ontology/twin/spec.ts`
- 测试：`internal/ontology/twinspec/spec_test.go`

## 已确认的产品方向

1. **Scene Spec 是一等公民**，HTML 只是渲染产物。发布版本不可变，运行时按查看者注入数据。
2. **AI 是编排助手**：Agent + Skill 负责生成/修改 Spec，不直接产出可发布的生产 HTML。
3. **默认受控编排**，自由 HTML 仅管理员实验模式。
4. **生成支持两种执行方式**：浏览器内 SSE（即时反馈）与后端异步 Run（关闭页面继续、自动采纳）；真实沙箱生成仍待环境配置验证。
5. **数据按查看者注入**：生成阶段不把业务数据写入 Spec/HTML；发布前以角色预览数据范围。
6. **Skill 只允许审核目录**；严格 Skill 白名单，生成 Agent 使用只读工具。
7. **v1 只承诺 L1 可视化 + L2 可分析**；L3 推演、L4 闭环放 v1.x/v2。

完整企业级方案：`../AI数字孪生-企业级产品方案-2026-10-29.md`。

## 文档索引

| 文件 | 内容 |
|---|---|
| `01-PRD.md` | 产品需求、角色、场景、范围、验收 |
| `02-scene-spec-v1.md` | Scene Spec v1 协议、区块/绑定/交互、校验规则 |
| `03-permission-model.md` | 角色、场景 ACL、数据范围、审批矩阵 |
| `04-threat-model.md` | 资产、威胁、控制、残余风险、安全验收 |
| `05-ux-wireframes.md` | 七个界面、关键流程、状态设计 |
| `06-phase-a-checklist.md` | Phase A 交付清单、出口门槛、Phase B 入口 |
| `07-phase-b-implementation.md` | Phase B 生命周期落地、验证结果、当前限制 |
| `08-skill-install-runbook.md` | `ai-twin-scene` Skill 安装、Agent 配置、真实生成排障 |

## 官方 Scene Skill

`examples/skills/ai-twin-scene/` 提供：

- `SKILL.md`：Agent 工作流与产物契约
- `assets/base.html`：深色工业风、响应式、自包含启动模板
- `references/design-system.md`：设计系统与组件规范
- `references/data-contract.md`：`window.__TWIN_DATA__` 契约
- `scripts/validate.py`：无依赖产物校验器（文件契约 + Scene Spec 区块/绑定契约）
- `build.py`：打包成可上传到 Skill Catalog 的 zip

安装和真实生成验证见 `08-skill-install-runbook.md`。

## Phase B 已落地（2026-10-29）

- Scene Spec / Version / Run / Review 数据模型与迁移 000018（PG + SQLite）。
- 产物采纳：session/message/artifact 归属 + SHA-256 校验 + HTML 安全检查 + Spec 语义校验。
- 版本状态机：候选 → 评审 → 通过 → 发布 → 被替代；回滚只切指针。
- 按查看者渲染：域权限校验 + 实时 `TwinData` 注入 + CSP；版本不存业务数据。
- 评审治理：提交人不能自审（管理员可覆盖）；评审页提供数据范围预览（绑定/掩码/风险）。
- 访问控制：场景可见范围（域内/指定成员/仅创建者）+ 用户 ACL；ACL 只收窄，不扩大数据权限。
- 分享链接：租户内能力型链接，绑定冻结版本、必须登录且仍有域数据权限；令牌只存 SHA-256、1 小时～90 天过期、可撤销、访问审计。
- 数据刷新计划：cron（最小 5 分钟）后台 worker 检查已发布场景的数据指纹与漂移；不复制业务行、不重渲染；多实例用数据库租约避免重复执行。
- 后台异步生成：`POST /twin/scenes/:id/runs/async`，`TwinAgentRunner` 在服务端创建隐藏会话、调用 AgentQA、采集沙箱产物并自动采纳；浏览器只轮询状态，关闭页面不中断。
- 前端：真实 Agent/Skill 选择、agent-chat SSE、后台生成轮询、产物采纳、版本/评审/发布/回滚、iframe 沙箱预览、分享面板与只读直达视图、刷新计划面板。
- `twin` 会话 kind：生成会话隐藏，不污染普通聊天列表。
- 验证：Go 测试、迁移测试、vue-tsc、生产构建、真实 ParadeDB API 生命周期（含 ACL/分享/计划/异步 Run），以及真实 Docker 沙箱 + `qwen3.7-plus` + `ai-twin-scene` 的后台生成 → 采纳 → 评审 → 发布 → 渲染 E2E。

## Phase A 出口门槛

- [x] PRD
- [x] Scene Spec v1（类型 + JSON Schema + 校验器 + 测试）
- [x] 前端类型
- [x] 权限模型
- [x] 威胁模型
- [x] UX 线框
- [ ] 产品/安全/架构三方签字
- [ ] 客户侧确认数据分类、部署边界、模型/Skill 治理责任人

Phase A 签字通过后进入 Phase C（L1-L2 产品形态硬化）。Phase B 已按默认决策先行落地。