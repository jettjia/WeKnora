# 业务建模指南合集

WeKnora 本体业务建模的集成与使用指南。

## 文档列表

| 指南 | 读者 | 内容 |
|---|---|---|
| `ai-modeling-guide.md` | 建模者 | 用 AI 辅助建模:prompt 模板 + 常用操作模板 + few-shot 示例 |
| `api-integration-guide.md` | 集成开发者 | REST API 接入:鉴权、元数据同步、代答集成流、安全边界 |
| `agent-tools-guide.md` | 智能体配置者 | kg_* 工具族:7 个工具的输入输出、域绑定注入机制、编排模式 |
| `sandbox-guide.md` | 推演者 | 推演沙盘:隔离世界构建/施加行动/传播规则/检查点对比/AI 指挥 |
| `twin-guide.md` | 大屏搭建者 | 孪生应用:模板建屏/六类组件/拖拽布局/发布运行态/AI 助手 |

## 快速使用

**建模者**:复制 `ai-modeling-guide.md` 的系统 prompt 到 AI 工具 → 按操作模板生成建模 JSON → 验证清单检查。

**集成方**:按 `api-integration-guide.md` §2 选鉴权方式 → §3 同步元数据或 §4 嵌入问数 → §5 了解安全边界。

**智能体配置者**:按 `agent-tools-guide.md` §2 绑定知识图谱域(唯一的工具注入开关)→ §3 参考编排模式写系统提示词。

## 相关资源

- JSON Schema: `../../schemas/`(可校验建模 JSON / 生成 TS 类型)
- 示例数据集: `../demo-datasets/`(供应链决策、仓储管理两个可跑通的场景)
