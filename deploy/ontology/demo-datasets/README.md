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
`WEKNORA_BASE_URL`(默认 http://localhost:8080);`DEMO_MYSQL_CONTAINER`(默认 cube-erp-test-mysql)。

## 一键还原

```bash
python3 import_dataset.py exchange-recovery --reset
# 删除:域(级联对象/关系/行动/口径/词表)、连接、智能体、知识库、MySQL 库
```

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
3. `python3 import_dataset.py <id>` 导入并按 questions.md 验证。

## 移植时对源包的修正

- exchange-recovery 源包 `recovery_job_verification.csv` 表头 8 列但数据行 9 列(漏 `verification_name` 列),已修复;
- 补 2 条 Pending 恢复任务(源包全为 Completed,无法演示新恢复执行);
- supplychain-hd / mock_system 源包不含种子数据(引用外部 resource),按其 SKILL.md 业务逻辑生成自洽种子。
