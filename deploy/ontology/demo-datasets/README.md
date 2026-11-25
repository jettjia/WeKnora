# 演示数据集(一键导入 / 一键还原)

借鉴 bkn-foundry `bkn-specification/examples` 案例包,移植为 WeKnora 业务建模的可重放演示数据集。
每个数据集**完全独立**:自己的 MySQL 库、数据连接、本体域、行动、口径、词表、能力问题、知识库与智能体,互不干扰,可按需单独导入/还原。

## 数据集一览

| 数据集 | 域 / 智能体 | 决策剧本 | 特色 |
|---|---|---|---|
| **exchange-recovery** | 灾备恢复域 / 灾备恢复助手 | 客户合同邮件误删 → 时间点选择 → 恢复任务审批执行 | 9 对象/9 关系/8 口径;中风险审批闭环(源自 bkn-foundry 原包数据) |
| **supplychain-hd** | 供应链域 / 供应链决策助手 | 5000 台大单接单决策 → MRP 缺口 → 采购审批+生产直执行 | 12 对象/11 关系;BOM 展开决策链(种子为按 SKILL 生成) |
| **mock_system** | 人力运营域 / 人力运营助手 | 入职三查 → 直执行;超编扩招 → 审批 | 5 对象/4 关系;轻量快演(种子为按 SKILL 生成) |
| **warehouse-inventory** | 仓储管理域 / 仓储管理助手 | 低库存预警 → 在途查询 → 出库状态更新 | 5 对象/4 关系;轻量仓储场景(库存预警+出入库闭环) |
| **sales-ranking** | 销售分析验收域 / 销售分析助手 | 2026年10月客户销售 Top5 → 口径边界 → 文档依据 | 2 对象/1 关系;显式 Cube 映射与读取策略,带精确断言 |

## 一键导入

```bash
cd deploy/ontology/demo-datasets

# 方式一:账号密码
WEKNORA_USER=admin@x.com WEKNORA_PASSWORD=xxx python3 import_dataset.py exchange-recovery

# 方式二:已有 token
WEKNORA_TOKEN=<jwt> python3 import_dataset.py supplychain-hd
```

导入器(纯标准库,幂等可重复执行)自动完成:
1. MySQL 建库建表并装载 `seed/*.csv`(经 `docker exec cube-erp-test-mysql mysql`;`DROP+CREATE+REPLACE`,CSV 为唯一事实源);
2. 业务建模:数据连接(自动刷新结构快照)→ 域 → 对象/属性物理绑定 → 关系 → 口径卡 → 词表 → 受治理行动 → 能力问题 → **发布**(引擎自动投影);
3. 知识库 + `policies/*.md` 制度文档索引(文档按标题幂等);
4. 独立智能体(kg_domains=本域,kb=本库,模型按 type 自动解析:KnowledgeQA/Rerank)。

环境变量:`WEKNORA_USER/WEKNORA_PASSWORD` 或 `WEKNORA_TOKEN`;`DEMO_DB_PASSWORD`(默认 cube123);
`WEKNORA_BASE_URL`(默认 http://localhost:8080);`DEMO_MYSQL_CONTAINER`(默认 cube-erp-test-mysql);
`WEKNORA_TENANT_ID`(可选,多空间交付时指定目标空间——须为本账号成员空间)。

## 多空间交付(空间=受众,遵循 WeKnora 设计)

数据边界 = 空间边界:每个数据受众一个空间,行域**固化在对象 where**、掩码在模型里,
越权即平台 403(空间成员之外)——不在模块内维护授权矩阵。

```bash
# 0) 各受众账号自助建空间(创建者即 Owner):
#    POST /api/v1/tenants {"name": "明鸿·华东空间"}(前端:空间列表 → 新建)
# 1) 按受众的 manifest 变体导入(行域在 cube.objects.<对象>.where):
WEKNORA_TENANT_ID=10006 WEKNORA_USER='weknora-demo-sf@example.com' WEKNORA_PASSWORD='***' \
DEMO_DB_PASSWORD='weknora_ro_demo' python3 import_dataset.py odoo-erp-huadong --no-seed
WEKNORA_TENANT_ID=10007 WEKNORA_USER='weknora-demo-chi@example.com' WEKNORA_PASSWORD='***' \
DEMO_DB_PASSWORD='weknora_ro_demo' python3 import_dataset.py odoo-erp-chicago --no-seed
# 2) 验证:各空间 订单金额 = 各自行域真值(华东 54,860.50 / 芝加哥 21,000.00,
#    2026-11-24 实测一致);跨空间访问 = 平台 403。
```

- `--no-seed`:源数据在业务系统(odoo-erp 用 Postgres),不写 MySQL 种子。
- **模型按空间隔离**:每个受众空间先用自己的账号(或主账号带 `WEKNORA_TENANT_ID` 调 `/models`)入库 LLM/Embedding/Rerank 三件套,导入器才能绑定向量模型;解析引擎(MinerU 端点)也是空间级配置。
- **空间成员即受众**(导入器自动完成,无需手工):域上补一条 `viewer` 角色授权;`@current` 读取策略复制给空间全体成员(引擎逐用户查策略行,漏复制=成员治理查询 403)。**导入后新加入的成员需重跑一次导入(幂等)补发策略。**
- 新空间首发布自带"从未画像"语义警告,导入器按指纹确认后自动重发布。
- 状态文件按空间隔离(`.import-state-<租户ID>.json`),不再需要手工清理;跨环境(清库/重建)复用旧状态文件仍会导致指标被跳过,重建后请删数据集目录下的状态文件。
- 实测基线(2026-11-24 从零重放):sales-ranking 自动验收 3/3;双受众空间数值断言(华东 54,860.50 / 芝加哥 21,000.00)、成员自己空间可查、跨空间 403、minerU PDF 解析引用全部通过。

## 一键还原

```bash
python3 import_dataset.py exchange-recovery --reset
# 删除:域(级联对象/关系/行动/口径/词表)、连接、智能体、知识库、MySQL 库
```

## 自动化业务验收(真实 Agent)

`sales-ranking` 带机器可读的 `acceptance.json`,可用一个命令完成:
建模型/Agent(可选)→ 真实 agent-chat → 抓取工具调用 → 断言答案/引用 → 输出报告。

```bash
cd deploy/ontology/demo-datasets
WEKNORA_BASE_URL=http://localhost:8080 \
WEKNORA_USER=admin@example.com WEKNORA_PASSWORD=*** \
python3 run_acceptance.py sales-ranking
```

- 默认先调用 `import_dataset.py` 幂等创建/更新域、对象、属性、关系、指标、Cube 映射/读取策略、知识库和 Agent,再逐个跑 `acceptance.json` 场景。
- **MySQL 数据默认安全**:检测到演示表已存在就跳过写入;需要重建必须显式 `--reseed`;完全不碰数据用 `--no-seed`。
- 已有 Agent 可直接测:`--no-import`。只跑一题:`--scenario top5-sales`。
- 报告写到当前目录 `acceptance-report-<dataset>.json`(可用 `--json-out` 指定),包含每题答案、工具轨迹、失败原因和会话 ID。
- 默认保留 Agent、数据与会话供人工复测;`--delete-session` 只删本次会话。**runner 不会调用 `--reset`,不会 DROP 数据库。**
- 需要部署中已配置 KnowledgeQA 聊天模型;未配置时 runner 会明确报 setup error。若 WeKnora 在容器内访问 MySQL,可用 `DEMO_DB_HOST`/`DEMO_DB_PORT` 覆盖连接目标。

断言覆盖:必需/禁止工具(`cube_sql/cube_query/cube_meta` 不得出现)、`kg_query` 由 `cube` 执行、期望数字(去千分位)、排序、禁止的干扰金额、知识库引用真实 `chunk_id`。真实模型可能换行或改写措辞,因此只断言业务事实与来源,不断言整段文案。

替选题集与回归报告(P0-B1/B2):

```bash
# 固定核心题集(按能力类别组织的 13 题,含拒答/口径负例)
python3 run_acceptance.py odoo-erp --spec core-questions.json --no-import
# GraphRAG 收益对照题集(P2-B)
python3 run_acceptance.py odoo-erp --spec graphrag-eval.json --no-import
```

- 每次运行输出五维回归指标:数值正确率 / 口径正确率 / 负例捕获率 / 拒答正确率 / 耗时 p50·p95;系统失败(异常)与业务答案失败分开统计,写入报告 `regression` 字段。
- 负例题(`negative: true` + `refusal_required` / `answer_not_contains`)必须被系统捕获才算通过。
- 可选题集支持 `validator`(单条只读 SELECT,经人工审阅),配 `DEMO_MYSQL_CONTAINER`(默认取环境变量,空则自动跳过不阻塞)对源库独立复核预期值;校验不匹配记 `[校验]` 失败。

离线自检(不需要服务/凭据):

```bash
cd deploy/ontology/demo-datasets
python3 -I test_run_acceptance.py -v
```

它包含 SSE 解析、断言正负例、Cube 映射载荷契约、manifest 引用一致性,以及本地 mock 服务的端到端 runner 通过/失败用例。

**真实部署结果(2026-11-05)**:`sales-ranking` 三题 **3/3 通过**,使用真实模型、governed Cube(v1.8.18,独立 4001 端点)与 MySQL,Top5 金额/订单数/同名客户/排序与答案卡一致,文档题引用真实 chunk。前提是应用进程已配置 `ONTOLOGY_CUBE_ENABLE/ONTOLOGY_CUBE_API_URL/ONTOLOGY_CUBE_API_SECRET/CUBE_ONTOLOGY_ADMISSION_KEY`,且数据连接地址同时可被宿主应用和 Cube 容器访问。详细缺陷与环境变更见 `docs/superpowers/specs/2026-11-05-ontology-business-acceptance.md`。

## 演示

每个数据集的问答动线、备用问题、演示数据重置 SQL 见其 `questions.md`;
导完后打开业务建模即可看到独立域,智能体列表出现同名助手,直接对话即可开演。

## 演示前重置(各数据集剧本初始态)

| 数据集 | 重置 SQL |
|---|---|
| exchange-recovery | `UPDATE demo_drcase.recovery_task SET task_status='Pending', completed_at=NULL WHERE id IN (10,11);` |
| supplychain-hd | `UPDATE demo_scm.mps SET plan_status='未下达' WHERE seq_no=1; UPDATE demo_scm.pr SET bill_status='草稿' WHERE entry_id LIKE 'PR-2026-001-E%';` |
| mock_system | `UPDATE demo_hr.employee SET status=0, hire_date='2026-10-20' WHERE id='E-004'; UPDATE demo_hr.department SET approve_status='正常' WHERE department_id='D-001';` |
| warehouse-inventory | `UPDATE demo_warehouse.outbound_order SET status='pending' WHERE order_id='OB001'; UPDATE demo_warehouse.inbound_order SET status='pending', actual_date=NULL WHERE order_id='IB002';` |

## 新增一个数据集

1. 建目录 `<id>/{seed,policies}`,写 `manifest.json`(照抄任一现有数据集的结构:
   `mysql_schema / connection / domain / tables+objects / relations / metrics / vocabularies / actions / cqs / kb / agent`);
2. rules 行动的 `bindingConfig.connectionId` 填 `"@self"`(导入器替换为真实连接 ID);
3. 需要 Cube 执行时增加 `cube` 块(`objects` 主键/指标/关系映射,`policies` 成员与行范围);
4. 需要自动验收时增加 `acceptance.json`(问题 + 期望工具/数字/排序/引用);
5. `python3 import_dataset.py <id>` 导入并按 questions.md 验证;或
   `python3 run_acceptance.py <id>` 导入并自动断言。

## 移植时对源包的修正

- exchange-recovery 源包 `recovery_job_verification.csv` 表头 8 列但数据行 9 列(漏 `verification_name` 列),已修复;
- 补 2 条 Pending 恢复任务(源包全为 Completed,无法演示新恢复执行);
- supplychain-hd / mock_system 源包不含种子数据(引用外部 resource),按其 SKILL.md 业务逻辑生成自洽种子。
