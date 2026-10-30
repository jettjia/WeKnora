# Phase A 交付清单与出口门槛

> Phase A 目标：把“产品形态、Scene Spec、权限、安全、UX”定稿，避免 Phase B 返工。

## 1. 交付物

| # | 交付物 | 位置 | 状态 |
|---|---|---|---|
| A1 | 企业级产品方案 | `docs/weknora/AI数字孪生-企业级产品方案-2026-10-29.md` | 已产出 |
| A2 | PRD | `docs/weknora/ai-twin/01-PRD.md` | 已产出 |
| A3 | Scene Spec v1 文档 | `docs/weknora/ai-twin/02-scene-spec-v1.md` | 已产出 |
| A4 | Scene Spec v1 服务端类型/校验 | `internal/ontology/twinspec/spec.go` | 已产出，测试通过 |
| A5 | Scene Spec JSON Schema | `internal/ontology/twinspec/scene-spec.schema.json` | 已产出 |
| A6 | Scene Spec 前端类型 | `frontend/src/ontology/twin/spec.ts` | 已产出 |
| A7 | 权限模型 | `docs/weknora/ai-twin/03-permission-model.md` | 已产出 |
| A8 | 威胁模型 | `docs/weknora/ai-twin/04-threat-model.md` | 已产出 |
| A9 | UX 线框 | `docs/weknora/ai-twin/05-ux-wireframes.md` | 已产出 |

## 2. 已确认默认值

1. 默认受控编排（Spec + Renderer）；自由 HTML 仅管理员实验模式。
2. 发布审批可配置；敏感域默认双人。
3. 场景权限 = 域授权 + 可选场景 ACL/分享链接。
4. 生成会话隐藏为 `twin` 会话，场景内提供“查看生成过程”。
5. Skill 仅允许审核目录，严格白名单。
6. v1 只做 L1-L2。

## 3. Phase A 出口门槛

- [x] Scene Spec v1 可解析、可校验、有测试。
- [x] 前端类型与服务端协议一致。
- [ ] 产品负责人确认 PRD 范围与角色。
- [ ] 安全负责人确认威胁模型与残余风险。
- [ ] 架构负责人确认 Spec-first/控制面/数据面边界。
- [ ] 客户确认数据分类、域授权模型、审批责任人、部署边界。

未完成签字前，不进入 Phase B 的对外承诺/客户演示。

## 4. Phase B 入口任务（下一阶段）

1. 迁移：`twin_scenes` / `twin_scene_versions` / `twin_generation_runs` / reviews / permissions / schedules。
2. 后端：Run 状态机、幂等、重试、取消、配额；Artifact 读取与 hash 校验。
3. 数据：`Twin Data Service` 按查看者取数、掩码、小样本抑制、缓存隔离。
4. Viewer：独立域、CSP、iframe sandbox、注入 `__TWIN_DATA__`。
5. 安全：生成 Agent 只读工具白名单、严格 Skill 白名单、审计。
6. 测试：单元/Handler/安全/端到端；安全评审。

## 5. 风险与待确认

- 客户是否接受“v1 只做 L1-L2、L3/L4 分期”。
- 是否存在可用的本地模型/私有化模型满足 Spec 生成。
- 是否有已审核的 Scene Renderer Skill/组件库；没有则需先建设。
- 数据分类与属性级权限是否已有平台能力；没有则需在 Phase B 补。
- Viewer 独立域是否允许（DNS/证书/网关）。
- 分享链接/Kiosk 是否在 v1 范围。
- 审计保留期与导出格式。

## 6. 验收记录

| 日期 | 参与人 | 结论 | 备注 |
|---|---|---|---|
| 待填 | 产品/安全/架构 | 待签字 | |

## 7. Phase B 实施状态（2026-10-29）

已在 Phase A 默认决策上先行落地企业级生命周期，详见 `07-phase-b-implementation.md`。

- [x] 迁移 000018/000019/000020/000021（版本/Run/评审/ACL/可见范围/分享/计划/租约）
- [x] 场景/Run/版本/采纳/发布/回滚/渲染 API
- [x] 产物归属 + SHA-256 + HTML 安全 + Spec 语义校验
- [x] 按查看者数据注入 + CSP + iframe 沙箱
- [x] 前端真实 Agent/Skill、SSE、产物采纳、版本/评审
- [x] 禁止非管理员自审 + 数据范围预览
- [x] 场景可见范围（域内/指定成员/仅创建者）+ 用户 ACL
- [x] 租户内分享链接（冻结版本/过期/撤销/审计）+ 只读直达视图
- [x] 数据刷新计划（cron 校验/后台 worker/数据指纹/漂移时间）
- [x] 多实例调度租约（原子领取/释放/过期接管）
- [x] 后端异步生成 Run（TwinAgentRunner + AgentQA + 产物采集 + 自动采纳 + 取消）
- [x] Go 测试、迁移测试、vue-tsc、生产构建
- [x] 真实 ParadeDB API 生命周期验证（含 ACL/分享/计划/异步失败回传）
- [x] 真实沙箱 + Skill 后台生成验证（Docker 沙箱，2026-10-29）
- [x] Skill 上传/安装、Agent 配置、生成、采纳、评审、发布、渲染 E2E
- [x] Scene Spec 区块契约收紧（labelAttr/statusAttr/groupBy，Skill validator 与服务端一致）
- [x] 启动时清理超预算的 stale worker Run
- [ ] 异步 Run 自动重试/断点续跑、跨实例取消广播
- [ ] 多业务域黄金场景集、视觉/a11y/性能回归
- [ ] 匿名分享/Kiosk、强制双人/多级审批、DLP、按角色预览