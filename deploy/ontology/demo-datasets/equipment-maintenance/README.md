# 智能设备维保决策系统 — 演示数据集

## 场景概述

制造业设备维保全流程演示，整合四种数据源：

| 数据源 | 内容 | 用途 |
|-------|------|------|
| **数据库** (MySQL) | 设备台账、维保记录、备件库存、工单 | 结构化业务数据 |
| **API** (IoT传感器) | 设备实时振动/温度/电流/运行状态 | 实时监控数据 |
| **CSV** (文件上传) | 42条历史故障记录 | 故障分析数据 |
| **知识库** | 设备维保管理规范 | 决策依据 |

**Action**：创建维保工单（写入 work_order 表）

## 数据规模

- 40 台设备台账（CNC机床/冲压/焊接/装配/检测），其中 15 台接入实时传感器数据
- 60 条维保记录
- 40 种备件
- 42 条故障记录
- 5 条现有工单
- 17 条维保规范条款

## 快速开始

### 1. 启动 Mock 传感器 API
```bash
cd deploy/ontology/demo-datasets/equipment-maintenance/mock-sensor-api
python3 main.py &
# 或 Docker:
docker build -t weknora-sensor-api . && docker run -d -p 18778:18778 --name WeKnora-sensor-api weknora-sensor-api
```

### 2. 启动完整验收（可选，会重建演示表）

```bash
python3 run_acceptance.py equipment-maintenance --spec acceptance-full.json \
  --user <admin-email> --pass <password> --reseed \
  --mysql-container cube-erp-test-mysql --mysql-password cube123
```

该命令执行 3 个 Cube 直连指标对账 + 10 个真实 Agent 场景，覆盖 MySQL/Cube、CSV/DuckDB、IoT API、知识库与 Action 写入。`--reseed` 会先恢复 work_order 基线，避免上一轮 Action 工单影响待处理工单数基线。

### 3. 一键导入数据集
```bash
cd WeKnora
python3 deploy/ontology/demo-datasets/import_dataset.py equipment-maintenance \
  --user <admin-email> --pass <password>
```

### 4. 验证
- 前端：业务建模 → 连接管理 → 应看到"设备维保演示库"和"IoT传感器平台"
- 知识库：应看到"设备维保管理规范"
- 智能体：应看到"设备维保助手"

## 测试问题

见 `questions.md`，包含四个层次的测试：
1. 数据查询（单数据源）
2. 跨数据源分析（本体关系）
3. 决策场景（Action 执行）
4. 知识库合规检查

## 目录结构

```
equipment-maintenance/
├── manifest.json              # 场景定义（对象/关系/行动/口径/词表）
├── questions.md               # 测试问题集
├── README.md                  # 本文件
├── policies/
│   └── 设备维保管理规范.md      # 知识库文档
├── seed/
│   ├── equipment.csv          # 设备台账
│   ├── maintenance_log.csv    # 维保记录
│   ├── spare_part.csv         # 备件库存
│   ├── work_order.csv         # 工单（Action写入目标）
│   └── failure_record.csv     # 故障记录（CSV数据源）
└── mock-sensor-api/
    ├── main.py                # Mock IoT 传感器 API
    └── Dockerfile
```
