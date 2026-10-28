# AI 数字孪生(AI Twin Studio)使用指南

把已发布的业务本体转换为可交互、可导出的数字孪生大屏。每个场景 = **真实业务域的数据快照 + 声明式 Scene Spec + 自包含 HTML 产物**,不复制业务库、不执行模型生成的任意代码。

## 核心概念

| 概念 | 说明 |
|---|---|
| 业务域(Ontology Domain) | 唯一语义来源;孪生不重复建设业务模型 |
| Skill(受控能力目录) | 场景舞台/状态映射/指标卡/告警联动/关系拓扑/分布趋势/实例明细/处置建议,共 8 项,可多选 |
| Scene Spec | 生成时落库的声明式配置(schemaVersion/renderer/ontologyContext/layers/dataPolicies/state) |
| HTML 产物 | 服务端受控模板渲染,内联 CSS/JS,可下载、可新窗口打开、可 iframe 预览 |
| 数据快照 | 生成时点下推采样(≤12 实例/对象,已按属性掩码);产物标注「LIVE SNAPSHOT」与生成时间 |

## 快速开始(三步)

1. **AI 数字孪生 → 新建场景**:选一个已发布业务域(卡片显示对象/关系数、核心实体与三元组示例)
2. **勾选 Skills**:点「智能勾选推荐」按域名关键词自动选择,也可手工多选
3. **描述需求 → 生成**:填写呈现重点(如「突出告警实体与关键指标」),点击「AI+Skill 生成数字孪生 HTML 产物并入库」

生成过程日志:意图解析 → Ontology Adapter 读取对象/属性/关系 → Skill Registry 挂载 → 实例下推采样(掩码) → HTML 渲染 → 入库。完成后自动打开大屏预览并写入场景库。

## 场景库

- 卡片:业务域徽标 / 状态(草稿·运行中) / 标题 / 描述 / 实体·告警·健康度·关系 / Skills 标签
- 操作:查看大屏 · 新窗口打开 · 下载 HTML · 发布(仅草稿) · 删除
- 支持按业务域过滤与名称/描述搜索

## 大屏产物说明

- KPI 卡:实体总数、对象类型、关系类型、样本健康度(告警/预警惩罚计算)
- 等距实体舞台:按对象类型生成实体卡,状态类属性着色(正常/预警/告警/离线);点击卡片打开实例抽屉(掩码属性,≤12 条)
- 右侧:实体状态分布、异常与告警、关系拓扑、已绑定 Skills
- 页脚标注需求原文、生成时间与「实例属性已按掩码规则脱敏」

## 数据与安全边界

- **只读源库**:生成仅执行实例下推查询(SELECT),不写业务库、不调用行动执行
- **掩码**:实例属性沿用属性 `mask/hash` 规则,原始值不出服务端
- **无任意代码执行**:HTML 由固定 Go 模板渲染,LLM 不生成可执行前端代码;Skill 目录为受控注册表
- **审计**:生成/发布/删除分别记录 `twin.scene.generate/publish/delete`
- **RBAC**:读=viewer,生成=contributor,发布/删除=admin

## API

```
GET    /api/v1/ontology/twin/skills            受控 Skill 目录
GET    /api/v1/ontology/twin/scenes           场景库列表(不含 HTML)
POST   /api/v1/ontology/twin/scenes/generate  生成场景(domainId/prompt/skills)
GET    /api/v1/ontology/twin/scenes/:id       场景详情(含 HTML 产物)
POST   /api/v1/ontology/twin/scenes/:id/publish
DELETE /api/v1/ontology/twin/scenes/:id
```

## 常见问题

- **生成失败「该业务域还没有已发布对象」**:先到「本体建模」发布对象/版本。
- **实体数为 0**:对象缺少物理绑定(连接+表+字段),实例下推为空;补齐绑定后重新生成。
- **状态分布为空**:样本中没有 status/状态/state 类属性;在对象属性中补状态字段。
- **需要最新数据**:重新生成场景(当前为快照产物;后续版本将加入定时重算)。