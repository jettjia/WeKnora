# 明鸿制造经营分析 — 真实 Odoo ERP 演示场景

以**本地真实 Odoo 18 ERP**（销售/开票/生产/库存）为数据源，演示 WeKnora
「本体建模 × Cube 治理读取」全链路：业务问答数值与 SQL 直查**逐条对账**，
治理戏份（行范围/掩码/撤权/默认拒绝）单独演示。

与其他 demo-datasets 场景的区别：**数据不是 seed CSV 建的假库**，
而是真实 ERP 产品的真实 schema（1914 个声明外键、真实列注释、真实业务语义）。

## 数据源布局

| 项 | 值 |
|---|---|
| Odoo Web | http://localhost:8069 （admin / admin） |
| PG 直连（对账） | 宿主 `127.0.0.1:15432`；容器固定 IP `172.31.50.10:5432` |
| 数据库/账号 | `odoo` / `weknora_ro`（密码 `weknora_ro_demo`；SELECT 全库 + UPDATE 仅限 sale_order.state 行动写通道） |
| compose 项目 | `~/ai/bkn/odoo-erp`（独立项目，不碰 WeKnora dev 栈） |

## 快速开始（三步）

```bash
cd /path/to/WeKnora

# 1. 起源库 + 只读账号 + XML-RPC 数据补强（幂等,可重复跑）
bash deploy/ontology/demo-datasets/odoo-erp/prepare_odoo.sh

# 2. 一键导入 WeKnora（连接→域→对象→Cube映射→策略→词表→CQ→知识库→智能体→发布）
#    --no-seed: 数据在 Odoo 里,不走 MySQL seed
DEMO_DB_PASSWORD=weknora_ro_demo \
python3 deploy/ontology/demo-datasets/import_dataset.py odoo-erp \
  --no-seed --user <WeKnora管理员邮箱> --pass <密码>

# 3. 自动化验收（真模型 agent 逐题对账,全过退出码 0）
python3 deploy/ontology/demo-datasets/run_acceptance.py odoo-erp \
  --user <WeKnora管理员邮箱> --pass <密码>
```

前置条件：WeKnora dev 栈在跑（`make dev-frontend dev-app dev-engine`），
且已配置 KnowledgeQA 类型聊天模型（智能体取第一个可用模型）。

## 演示动线（给客户/评审看）

1. **建模中心**：业务建模 → 「明鸿制造经营域」— 看 8 对象 / 7 关系 / 5 指标，
   点开「销售订单行」的 Cube 映射（主键/指标/join）与读取策略（行范围/授权名单）。
2. **对话问答**：和「明鸿经营分析助手」问 `questions.md` 的 S1-S7，
   强调：数值来自已发布本体 + Cube 准入链（`"executor":"cube"`），
   与 psql 直查逐条一致；S7 同一个答案里既有合同引用又有治理数值。
3. **治理戏份**（G1-G5，见 questions.md 表格）：两个行范围不同的用户同一问题不同答案、
   撤权即拒、掩码列、无授权默认拒绝。
4. **行动（问答即办事）**：问"把草稿订单 S00001 确认了"或「业务建模 → 行动」里对
   「确认销售订单」做 预览(before/after) → 发起 → 由审批员
   （weknora-demo-approver@example.com / Demo#APP-2026，申请人不能自审批）在治理审计审批 →
   Odoo 侧 `select state from sale_order where name='S00001'` 见证 draft→sale。
   写通道=数据连接凭据，PG 仅授予 sale_order 单表 UPDATE（越权写入在数据库层被拒）。
5. **词表与 CQ**：业务建模 → 词表看「销售经营术语/客户与合同术语」两本；能力问题 3 条
   可在 CQ 页签做批量验证。
6. **沙盘推演**：智能体已勾选 9 个 sim_* 工具 + 3 条沙盘规则（setup_governance.py 写入，
   WhenAttr 用物理列名）。问"如果取消 Windy City Retail 的订单会怎样"应走
   sim_create_world → inject → step → compare 真实推演，基线口径只用已确认(state=sale)。

## 对账基准（2026-11-20 补强后,psql 直查）

| 口径 | 值 |
|---|---|
| 已确认签单（全部，未税） | 75860.50 = 公司1 54860.50 + 公司2 21000.00 |
| 客户 Top5 | Gemini 23963 / Great Lakes 16000 / Camden=Harbor View 各 10000（并列）/ Delta 7200 |
| posted 客户发票含税合计 | 138700.00（8 张） |
| 2026-09 签单 | 3000.00（S00027，时间边界） |
| 在产制造单 | 2 张 / 4 件 |

> 数据补强会随时间漂移（新增订单等）；对账基准请以当场
> `docker exec odoo-erp-db psql -U odoo -d odoo -c "…"` 直查为准，
> acceptance.json 的预期数字若失配，先重跑对账 SQL 再更新。

## 目录结构

```
odoo-erp/
├── manifest.json       # 场景定义：postgres 连接 / 8对象 / 7关系 / 5指标 / cube映射+策略 / kb / agent / cqs
├── acceptance.json     # 自动验收题集（7 题,tools/executor/数值/顺序断言）
├── questions.md        # 演示问题集（S1-S7 自动 + G1-G5 治理 + 行动演示手工）
├── prepare_odoo.sh     # 起容器 + 最小权限账号 + XML-RPC 补强
├── enrich_odoo.py      # Odoo XML-RPC 数据补强（幂等,绝不直改表）
├── setup_governance.py # 行范围演示用户/策略 + 行动审批员（申请人不能自审批）
├── policies/           # 知识库文档（合同×2 + 统计口径）
└── README.md
```

## 设计要点（为什么这么考）

- **等额并列**（Camden = Harbor View = 10000）考排序确定性。
- **双公司**考行范围策略与 `inheritRelationIds` 关系继承。
- **9 月边界单**考时间过滤。
- **合同文档 + 治理数值**考 KnowledgeRefs 融合（WeKnora 差异化：RAG 与治理取数同答）。
- **只读账号 weknora_ro** 考"源账号最小权限"交付要求。

## 故障排查

- **连接测试失败**：确认 `docker ps` 里有 `odoo-erp-db`（healthy）；
  WeKnora 后端在宿主上直连 `172.31.50.10:5432`（docker 网桥路由）。
- **Cube 查询拒绝**：先看「发布」是否成功、当前用户是否有该对象读取策略（无策略=拒绝，这是设计）。
- **验收 runner 超时**：确认 KnowledgeQA 模型已配置且 GPUStack 模型可用。
- **重复执行 import**：全程按名字幂等；`--reset` 仅还原 WeKnora 侧，不动 Odoo 数据。
