# 发布前独立测试矩阵（v0.9.0-rc1）

> 2026-11-24 · 第二测试方（AI）视角。原则：不信任文档陈述，逐条机械验证；
> 测"生产配置下的真实行为与故障恢复"，不复跑 happy path。
> 用法：每行有可执行命令；状态列三值 ✅过 / ❌发现 / ⏸待凭据。

## A. 配置一致性（发布阻塞级）

| # | 测试 | 命令 | 状态 |
|---|---|---|---|
| A1 | 全仓库构建 | `go build ./...` | ✅ |
| A2 | 开关三方对齐：代码 vs .env.example vs 部署 .env | `scripts/env-audit.sh [deployed.env]` | ✅ 已修复(2026-11-24):21 个开关补入 .env.example(本体×Cube 治理节+SEM 闸门节)+6 个生产开关( LICENSE/LLM 超时等);审计固化 `scripts/env-audit.sh`(全 internal 扫描+白名单),可入发布检查单。审计脚本自身曾带 pipefail+grep -q 竞态(匹配成功误报 MISSING),已修 |
| A3 | 闸门启用断言进巡检 | check.sh 增加"SEM_* 实际启用"检查 | ✅ 转为配置时断言:SEM 闸门是 app 进程 env,cron 侧 check.sh 读不到;由 `scripts/env-audit.sh` 保证"已记载",实际启用品由部署 .env 与 env-audit 部署侧参数核对 |

## B. 监控与故障链（runbook 实战链的主动重放）

| # | 测试 | 命令 | 状态 |
|---|---|---|---|
| B1 | healthz 三依赖探针 | `curl :8080/api/v1/ontology/healthz` | ✅ |
| B2 | check.sh cron 巡检 | `deploy/ontology/ops/check.sh` | ✅ 三项 OK;第 4 项金丝雀已加(2026-11-24) |
| B3 | 源库故障盲区：停 odoo-erp-db → healthz/check.sh | `docker stop odoo-erp-db && curl healthz` | ❌ 已定性并升级(2026-11-24 复测):healthz 盲 + **热查询静默返回缓存旧值(200 无信号)/冷查询挂死超时**——比"发现慢"更严重,是数据新鲜度风险。缓解见 runbook §2.8:金丝雀轮换探针 + cron 直连源库健康行 + SEM_BASELINE 对账 |
| B4 | cube 重启 400 自愈窗口可观测性 | `docker restart WeKnora-cube` + 观测 | ❌ healthz 盲区已由 check.sh 金丝雀覆盖(重启后金丝雀查询会 400/超时→红) |
| B5 | 治理查询 400→自愈端到端 | 凭据已交付(见 D 组):重启 cube 后立刻打 cube-query 记录恢复耗时 | ⏸ 执行中 |

## C. 端到端功能重放

| # | 测试 | 命令 | 状态 |
|---|---|---|---|
| C1 | odoo-erp 12 场景全量重放（含 P95） | `WEKNORA_USER=… WEKNORA_PASSWORD=… python3 deploy/ontology/demo-datasets/run_acceptance.py odoo-erp --json-out …` | ⏸ 待凭据 |
| C2 | 指标对账七指标（直查 Cube vs 基线，容差 max(0.5%,0.01)） | `SEM_DOMAIN=… make verify-metrics` | ⏸ 待凭据 |
| C3 | 备份→恢复→计数核对重放 | `backup.sh && restore.sh`（一次性库）+ 行数断言 | ⏸ 建议演练窗执行 |

## D. 治理/安全负向（生产配置下实测）

| # | 测试 | 状态 |
|---|---|---|
| D1 | 撤权后立刻查询被拒（TOCTOU） | ⏸ 单测已覆盖；生产配置实测待凭据 |
| D2 | mask/hash 属性进 filter/sort/主键被拒 | ⏸ 同上 |
| D3 | 无读取策略对象 kg_query 拒绝 | ⏸ 同上 |
| D4 | 跨域 viewer 读他域对象 403（f94432a72 回归） | ⏸ 同上 |
| D5 | SEM_GATE 关闭时 G2a 硬拦确实放行（文档准确性） | ⏸ 同上 |

## E. 单元/回归（已由全量套件覆盖）

| # | 测试 | 状态 |
|---|---|---|
| E1 | `go test ./internal/ontology/... ./internal/cubemodel/... ./internal/agent/... ./internal/database -count=1` | ✅ 全绿（11-24） |

## 发现清单（按严重度）

1. **A2（阻塞发布）**：✅ 已修复。21+6 个开关补入 .env.example（含最危险的 ONTOLOGY_CUBE_ENABLE 与 CUBE_ENABLE 双开关说明、CUBE_ONTOLOGY_ADMISSION_KEY、SEM 闸门全家）；`scripts/env-audit.sh` 固化为发布检查单项（`RESULT: OK` 为过）。注意 WEKNORA_USER/PASSWORD/TOKEN/BASE_URL 为 CLI/验收约定（demo README），已在审计白名单注明。
2. **B3/B4（高）**：✅ 缓解已落地 + 定性升级。check.sh 第 4 项端到端金丝雀（`WEKNORA_CANARY_USER/PASSWORD[/TENANT/DOMAIN]` 可选启用，按时间轮换带指标对象防缓存掩盖）；runbook §2.8 记录源库停机双失败模式（热查询静默陈旧/冷查询挂死）与直连监控要求。**残余风险**：缓存命中时金丝雀仍可能绿——源库存活靠 cron 直连行，不靠金丝雀。
3. **C2 附带（低）**：✅ 已修复。`internal/ontology/semantic_cli_test.go` 在 CI 上下文（CI/GITHUB_ACTIONS/WEKNORA_CI 任一设置）缺凭据改 `t.Fatalf`，本地开发保留 Skip。
