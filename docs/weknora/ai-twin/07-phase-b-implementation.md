# Phase B 落地记录：企业级生命周期

> 日期：2026-10-29  
> 范围：Scene Spec 为源、Run/Version 生命周期、产物采纳、按查看者渲染、前端切换到真实 Agent/Skill。

## 1. 已落地

### 1.1 数据模型与迁移

新增 `migrations/fork/000018_twin_lifecycle.*` 与 `migrations/fork-sqlite/000018_twin_lifecycle.*`：

- `twin_scenes.current_version_id`
- `twin_scene_versions`：不可变版本、Spec、HTML、渲染器/Skill/模型溯源、产物坐标/hash、数据时间
- `twin_generation_runs`：Run 状态、session/message、幂等键、token 用量
- `twin_scene_reviews`：提交/通过/驳回记录
- `twin_scene_permissions`：场景 ACL（已启用）
- `twin_scene_schedules`：数据刷新计划（预留）

迁移在真实 ParadeDB 上从 17 升到 18；SQLite 迁移测试同步到 18。

### 1.2 后端引擎

文件：

- `internal/ontology/twin_models.go`
- `internal/ontology/twin_lifecycle.go`
- `internal/ontology/twin_repo.go`
- `internal/ontology/twin_artifact.go`
- `internal/ontology/twin_data.go`

能力：

- 场景：创建、列表（按域授权过滤）、详情、删除（级联版本/Run/评审/ACL）。
- Run：创建（幂等键）、失败/取消、失败/取消后同键重试、归属校验。
- 产物采纳：客户端提交 HTML；服务端校验 session/message/artifact 归属、扩展名、大小、SHA-256；HTML 安全检查；提取 `twin-spec` 并用 `twinspec.DecodeLenient` + 语义校验（对象/属性/关系/指标必须存在且已发布）。
- 版本：候选 → 提交评审 → 通过/驳回 → 发布 → 被替代；发布版本不可变；回滚只切当前版本指针。
- 渲染：发布场景按查看者域权限校验；服务端实时构建 `TwinData` 注入 `window.__TWIN_DATA__`；注入 CSP；不把业务数据写进版本。
- 数据：`GET /scenes/:id/data`、`GET /versions/:id/data`。
- 审计：创建/删除/Run 创建/采纳/提交/通过/驳回/发布/回滚。
- Session：新增 `twin` kind，生成会话不出现在普通聊天列表。

### 1.3 前端

- `frontend/src/ontology/api.ts`：新生命周期类型与接口。
- `frontend/src/ontology/pages/TwinPage.vue`：场景库、生成工坊、场景详情/版本/评审/发布/回滚、iframe 沙箱预览。
- `frontend/src/ontology/twin/twin-stream.ts`：驱动 `agent-chat` SSE，捕获 `message_id`/artifacts/usage。
- `frontend/src/ontology/twin/prompt.ts`：生成任务 brief，明确 Scene Spec 契约、产物路径、数据契约、安全限制。
- 真实 Skill 列表来自 `/api/v1/skills`；Agent 选择来自 `/api/v1/agents`；没有沙箱/Skill 时给出明确配置提示。
- 生成会话使用 `kind: 'twin'` 隐藏。

### 1.4 官方 Scene Skill

`examples/skills/ai-twin-scene/` 已提供可安装 Skill：

- `SKILL.md`：Agent 工作流、Scene Spec 契约、产物路径、安全限制。
- `assets/base.html`：深色工业风、响应式、自包含启动模板。
- `references/design-system.md`：设计令牌、布局、组件、可访问性。
- `references/data-contract.md`：`window.__TWIN_DATA__` 契约。
- `scripts/validate.py`：无依赖产物校验器；已对 base 模板验证通过。
- `build.py`：打包为 Skill Catalog 可上传 zip。

安装与真实生成步骤见 `08-skill-install-runbook.md`。后端新增
`TestTwinAdoptsShippedSkillTemplate`，把 starter 模板替换为真实 Spec 后走完
采纳 → 评审 → 发布 → 渲染，确保模板与服务端契约不漂移。

### 1.5 权限与评审治理

- **禁止自审**：非管理员审批时，服务端读取该版本最近的 `submit` 评审记录；
  提交人 == 审批人时返回 403。管理员可覆盖。UI 显示同样提示。
- **数据范围预览**：新增 `GET /twin/versions/:id/scope`，返回：
  - 查看模式、查看者域角色、Spec 是否存在；
  - 每个区块的绑定（对象/属性/指标/关系/过滤条件）；
  - 数据策略和掩码；
  - 版本统计/数据时间；
  - 风险提示（自定义 HTML、无 Spec、未启用掩码、场景未发布等）。
- **前端**：场景详情新增“数据范围”面板，评审时可直接看到绑定与风险。
- **测试**：`TestTwinVersionScope`、生命周期/Handler 测试覆盖自审 403 与第二评审人通过。

### 1.6 场景可见范围与成员 ACL

- 迁移 000019：`twin_scenes.visibility`（`domain_grant|scene_acl|private`）、
  `twin_scene_permissions.subject_name`。
- 可见范围：
  - `domain_grant`：域内查看者可见（默认）；
  - `scene_acl`：仅列出的成员 + 域 owner/editor；成员仍需域查看权限；
  - `private`：仅创建者/管理员。
- ACL 只收窄场景对象可见性，**不扩大数据权限**：渲染/数据仍要求域 grant
  和字段掩码；没有域权限的成员即使被加入 ACL 也看不到数据。
- API：
  - `PUT /twin/scenes/:id/visibility`
  - `GET/POST /twin/scenes/:id/permissions`
  - `DELETE /twin/scenes/:id/permissions/:pid`
- 前端：场景详情“访问控制”面板；域内可见/指定成员/仅创建者切换；
  从空间成员列表添加查看者/编辑者；ACL 编辑者可编辑场景但仍需域查看权限。
- 测试：`TestTwinSceneACL`、Handler ACL 路由；覆盖草稿/发布、ACL 收窄、
  越权修改 403、ACL 编辑、移除后失权、private 仅创建者/管理员。

### 1.7 分享链接与数据刷新计划

迁移 `000020_twin_share_schedule`（pg + sqlite）：

- `twin_scene_shares`：token SHA-256、前缀、冻结版本、过期/撤销、访问次数、
  创建者与创建时管理员标记。
- `twin_scene_schedules` 新增：创建者、最近状态/错误、数据指纹、实体/告警数、
  耗时、漂移时间、运行次数。

分享链接：

- **租户内能力型链接**：访问者必须登录，并仍需要业务域查看权限；链接只绕过
  场景可见范围（private / scene_acl），不扩大数据权限。
- 版本冻结：默认当前发布版本；也支持指定已发布过的版本。发布新版本不会改变
  已有链接的指向。
- 令牌 32 字节随机，仅存 SHA-256；明文只在创建响应返回一次；有效期 1 小时～
  90 天，默认 7 天；过期/撤销返回 410。API 通过 `X-Twin-Share-Token` 请求头
  携带令牌，**不走 URL 路径**，避免访问日志泄露；SPA 的 `?twinShare=` 已在
  日志查询参数脱敏列表中。
- 非管理员创建的链接在访问时复核创建者当前域权限，人员离场后自动失效；
  管理员链接跳过该复核。
- 渲染/数据响应体不写入访问日志（仅记录状态、耗时、字节数），避免业务数据
  通过日志扩散。
- API：
  - `GET/POST /twin/scenes/:id/shares`
  - `DELETE /twin/shares/:sid`
  - `GET /twin/shares/:token`
  - `GET /twin/shares/:token/render`
- 前端：进入 AI 孪生页签时切换全局 dark 主题，离开恢复（与推演沙盘一致）；预览全屏使用原生 Fullscreen API，内嵌 webview 拒绝时降级为 fixed 覆盖层，iframe 真正铺满视口。
- 前端：场景详情“分享链接”面板；创建后自动复制链接；列表显示前缀/有效期/
  访问次数/状态；`?twinShare=` 直达只读视图（iframe + CSP）。未登录用户先
  登录，目标地址经 sessionStorage 保留（令牌不进入第二个 URL），登录后回到
  分享页。

数据刷新计划：

- 5 字段 cron；最小间隔 5 分钟；场景未发布时记录“跳过”。
- 后台 worker 每 30 秒领取到期计划：重算已发布场景的 `TwinData` 指纹，记录
  实体/告警数、耗时、漂移时间；**不复制业务行、不重渲染、不写源库**。
- API：
  - `GET/POST /twin/scenes/:id/schedules`
  - `PUT/DELETE /twin/schedules/:sid`
  - `POST /twin/schedules/:sid/run`（立即检查）
- 前端：场景详情“数据刷新计划”面板，支持预设/自定义 cron、启停、立即检查、
  删除，并显示指纹漂移时间与最近错误。

测试：`TestTwinSceneShare`、`TestTwinSceneShareExpiryBounds`、`TestTwinSchedule`、
`TestTwinCronNextRun`、`TestTwinShareAndScheduleHandlers`。

### 1.8 多实例调度租约与后端异步 Run

迁移 `000021_twin_worker_lease`（pg + sqlite）：

- `twin_scene_schedules` 新增 `locked_by` / `locked_until`，用于多实例领取租约。
- `twin_generation_runs` 新增 `origin`（`client|worker`）与 `created_is_admin`。

调度租约：

- `ClaimDueTwinSchedules` 在事务内用同一条 `UPDATE` 重复租约条件领取到期行；
  第二个实例在行锁释放后重新求值条件，影响 0 行，因而不会重复执行。
- 租约 5 分钟；worker 崩溃后到期可被其他实例接管；释放按一次性 token 进行，
  不会误清其他实例后来领取的行。
- `RunDueTwinSchedules` 领取后先推进 `next_run_at` 再探测，避免同一实例/多实例
  重复触发。
- 测试：`TestTwinScheduleLeasePreventsDoubleRun` 覆盖双实例竞争、释放后重领、
  过期租约接管。

后端异步 Run：

- 新增 `POST /twin/scenes/:id/runs/async`，创建 `origin=worker` 的 Run 后立即
  返回；浏览器只轮询 `GET /twin/runs/:id`。原 `POST /twin/scenes/:id/runs`
  + `agent-chat` SSE 路径保留。
- 执行器契约放在 `internal/types`（`TwinRunExecutor`），实现位于
  `internal/application/service/twin_agent_runner.go`，通过 dig 注入：
  - 以创建者身份重建租户/成员/用户上下文；
  - 校验智能体、智能推理模式、沙箱、Skill 选择模式（selected 时严格校验）；
  - 创建隐藏的 `twin` 会话与 user/assistant 消息；
  - 以 `RunModeUnattended` + `kg_domains` + `skill_names` 调用
    `SessionService.AgentQA`；
  - 用 `ArtifactCollector` 采集 `/workspace/output`，回读 HTML 字节；
  - ontology 侧更新 Run 的 session/message/artifact 坐标，再走原有
    `AdoptTwinArtifact`（归属/SHA-256/Spec 语义校验）。
- 崩溃恢复：模块启动时把超过执行预算（10 分钟 + 5 分钟宽限）仍为
  `running` 的 worker Run 标记为失败，避免前端永久轮询；没有自动重试/断点续跑。
- 取消：本实例持有 Run 的 cancel 函数，`POST /runs/:id/cancel` 可及时中断；
  跨实例取消仍以数据库终态为准，另一个实例的 worker 完成时无法再采纳。
- 幂等：同一用户 + 场景 + Agent + Skill + Prompt 的后台请求复用同一 Run；
  失败/取消后可重试。
- 任务可见性：`GET /twin/scenes/:id/runs` 返回最近 20 条 Run；前端场景详情
  “生成任务”面板显示状态/来源/错误/版本入口，关闭页面回来后刷新即可查看。
- 测试：`TestTwinAsyncRunAdoptsAndIsIdempotent`、
  `TestTwinAsyncRunFailureAndMissingExecutor`、`TestTwinAsyncRunHandler`、
  `TestTwinRecoverStaleWorkerRuns`。成功路径用 fake executor + fake verifier
  验证自动采纳；真实 API 冒烟验证了 worker 入口、后台失败状态与错误回传。

## 2. 验证

已通过：

```text
go test ./internal/types ./internal/ontology/...
go test ./internal/database -run 'TestSQLiteMigrationsCreateVersionedSchema|TestPostgresMigrations'
npx vue-tsc --noEmit
npm run build
```

真实 API 生命周期（本地 ParadeDB）：

1. 创建场景（设备维保域）。
2. 创建 `twin` 会话。
3. 插入一条真实持久化的 message/artifact（SHA-256 与 HTML 一致）。
4. 创建 Run。
5. 采纳产物 → v1 candidate（Spec 校验通过）。
6. 提交评审 → 通过 → 发布。
7. 渲染接口返回 12,431 字节 HTML，包含 `window.__TWIN_DATA__` 与 CSP。
8. 数据接口返回真实设备维保域数据：6 个 KPI、6 个对象。
9. 删除场景与会话，清理测试数据。

分享链接/刷新计划真实 API 冒烟（本地 ParadeDB，fork 19→20）：

1. 插入已发布场景与版本（真实 current_version_id）。
2. 创建分享链接 → 返回 token 前缀，服务端仅存 hash。
3. 列表 → 1 条；打开 → 200；渲染 → 10,430 字节，包含
   `window.__TWIN_DATA__` 与 CSP。
4. 创建 `*/15 * * * *` 计划 → 有 next_run_at。
5. 立即检查 → `lastStatus=ok`，采集 146 个实体，写入指纹。
6. 暂停 → `next_run_at` 清空；删除计划。
7. 撤销分享 → 再次打开返回 410。
8. 后台 worker 验证：把 `next_run_at` 改到过去，30 秒内自动执行，
   `lastStatus=ok`、采集 146 个实体、`next_run_at` 推进到未来。
9. 审计核对：`twin.share.create/access/revoke`、`twin.schedule.create/update/run/delete`
   均落库（访问审计只记录令牌前缀）。
10. 删除场景并 SQL 兜底清理。

多实例与异步 Run（本地 ParadeDB，fork 20→21）：

1. 迁移 21 成功；`twin_scene_schedules.locked_by/locked_until` 与
   `twin_generation_runs.origin/created_is_admin` 就绪。
2. 创建场景后调用 `POST /twin/scenes/:id/runs/async`：
   - 返回 200，Run `origin=worker`、状态 `running`；
   - 后台执行器按创建者身份解析智能体，未配置智能体时 Run 在 1 秒内变为
     `failed`，错误为“智能体 missing-agent 在当前空间不可用”。
3. 删除场景清理。
4. 双实例租约由 SQLite 单测覆盖（双 Engine 共享库、释放/过期重领）。

真实 Agent + Skill 后台生成 E2E（Docker 沙箱，2026-10-29）：

1. 修复本地存储权限后，上传 `build.py` 生成的 `ai-twin-scene.zip`；Catalog
   注册成功并安装到 Docker 沙箱，状态 `ready`。
2. 配置 smart-reasoning Agent：`qwen3.7-plus` + Docker 沙箱 +
   `selected`/`ai-twin-scene` + `kg_*` 只读工具。
3. 后台 Run 执行：Agent 读取 `SKILL.md`、`references/design-system.md`、
   `references/data-contract.md`，用 `kg_*` 核对对象/关系，写入
   `/workspace/output/index.html`（v1 22,975 字节）。
4. 首次运行因 `distribution-chart` 缺 `groupBy` 被服务端拒绝。补充
   `scripts/validate.py` 的区块/绑定校验、`SKILL.md` 区块契约和
   `references/data-contract.md` 后重装 Skill，重跑成功。
5. 再按收紧后的契约生成 v2（22,887 字节）：alarm-list 带
   `labelAttr`+`statusAttr`，状态板使用设备名称，告警明细显示真实告警；
   v1 被替代，当前发布 v2。`specPresent=true`，提交 → 通过 → 发布。
6. 渲染约 3.2–3.8 万字节 HTML，包含 `window.__TWIN_DATA__` 与 CSP；真实数据为
   146 实体、6 对象、3 关系、2 告警、健康分 99。
7. 服务端同步收紧：`status-board`/`alarm-list` 现在要求
   `labelAttr`+`statusAttr`；Skill validator 与 `02-scene-spec-v1.md` 保持一致。

## 3. 当前限制（下一阶段）

- **生成质量门禁**：真实 Agent+Skill 已跑通，但目前是单次样本；需要黄金场景集、结构/视觉/a11y/性能回归和失败自动重试，避免模型偶发漏字段。
- **异步 Run 无自动重试/断点续跑**：进程重启会把超过预算的 `running` Run 标记失败；重试需重新发起。跨实例取消只保证“不再采纳”，不能中断另一个实例正在执行的 Agent。
- **严格 Skill 白名单**：按次 `skill_names` 是 pin，不是 allowlist；后台执行器已在入口按智能体的 `selected` 列表严格校验，但核心仍建议增加 `strict_skill_scope`。
- **分享链接范围**：当前只支持租户内登录用户；匿名公开链接、Kiosk、最大查看次数、IP/域名限制未做。
- **定时刷新范围**：只做数据指纹/漂移检查，不缓存数据、不自动重渲染、不推送告警；租约已支持多实例，但没有独立的调度队列/优先级。
- **数据权限粒度**：已实现域 grant + 字段 mask；行级权限、属性级 grant、小样本抑制的完整策略仍依赖平台数据权限能力。
- **发布审批**：已禁止非管理员自审，但仍是单评审人；强制双人/多级审批、DLP、按角色预览未做。
- **前端 UI E2E**：本环境没有 playwright；已做类型检查、生产构建和后端真实 API 端到端。

## 4. 下一步建议

1. 用 2–3 个业务域各跑一次真实后台生成，建立黄金场景集，校准 Skill 契约与视觉/结构回归。
2. 异步 Run 增加自动重试/断点续跑与运行租约；跨实例取消改为 Redis/事件广播。
3. 分享链接升级：匿名公开链接（仅公开数据范围）、Kiosk、最大查看次数、域名/水印。
4. 刷新计划升级：失败告警、数据变化通知、按角色预览。
5. 补双人审批、DLP、审计导出。
6. 建黄金场景集与视觉回归。