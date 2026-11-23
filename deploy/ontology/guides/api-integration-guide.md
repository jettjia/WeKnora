# 外部系统集成指南(REST API)

WeKnora 业务建模对外的集成面:JWT / API Key 两种身份,统一挂在 `/api/v1/ontology/*` 与 `/api/v1/agent-chat/*`。本文面向要把业务建模当作业务系统的"业务本体层"来调用的集成方(自研门户、低代码平台、数据中台等)。

## 1. 前置条件

| 环境变量 | 说明 |
|---|---|
| `ONTOLOGY_ENABLE` | `true` 才会挂载 `/api/v1/ontology/*`;未开启时模块整体缺席,其余部署零变化 |
| `ONTOLOGY_ENGINE_URL` | semantica 引擎地址(如 `http://weknora-semantica-engine:8000`),内网可达即可,**不需要对外发布端口** |
| `ONTOLOGY_SECRET_KEY` | 数据连接凭据的 AES-GCM 加密密钥(32 字节)。**只放环境变量/secret,不进代码库** |
| `ONTOLOGY_ENFORCE_DOMAIN_GRANTS` | 默认 `true`。`kg_*` 工具与源库下推按**提问者本人**的域授权裁剪;智能体绑定域只是能力范围,不等于人的权限。旧演示环境可设 `false` 回退 |
| `ONTOLOGY_ALLOW_INSECURE_TLS` | 默认校验出站 TLS 证书;仅内网自签源置 `true`(T1 卫生修订:安全默认已倒正) |

引擎离线时 CRUD/发布/审计不受影响(降级运行);SHACL 投影、语义搜索、图谱探索返回降级提示。集成方应把 `GET /api/v1/ontology/health` 的 `mode` 字段(`engine`/`degraded`)当作可用性信号。

## 2. 身份与鉴权

```
# 方式一:平台 JWT(用户身份,走完整 RBAC)
Authorization: Bearer <jwt>

# 方式二:API Key(系统集成身份,需具备 chat/viewer 能力)
X-API-Key: <api-key>
```

权限模型(域内角色 × 平台角色):

| 操作 | 所需权限 |
|---|---|
| 读(列表/统计/搜索/图谱) | viewer + 域授权 |
| 草稿区变更(对象/属性/关系/词表/CQ) | contributor + 域 editor |
| 发布/删除/授权/审计 | admin + 域 owner/admin |

智能体 `kg_*` 工具还有一层提问者校验:先按当前用户的域授权裁剪智能体绑定域,
再调用引擎;`ExecuteObjectQueryScoped` 与 `RunAction` 会在目标域上再校验一次。
REST 侧已覆盖图谱探索/路径、实例浏览/实例图、下推预览与 SPARQL;域列表、
语义搜索等元数据接口仍按租户 viewer 的 RBAC,不逐域隐藏。
域授权主体目前支持 user / role;group 主体没有成员解析,API 会直接拒绝
写入(返回 400),避免产生永不生效的授权记录。

## 3. 典型集成流 A:同步本体元数据

外部系统定期拉取"已发布"的语义模型(仅已发布元素可见,草稿不可见):

```bash
# 1. 域列表
curl -H "X-API-Key: $KEY" http://weknora:8080/api/v1/ontology/domains

# 2. 域内已发布对象(含绑定属性)
curl -H "X-API-Key: $KEY" \
  http://weknora:8080/api/v1/ontology/domains/$DOMAIN_ID/objects

# 3. 关系
curl -H "X-API-Key: $KEY" \
  http://weknora:8080/api/v1/ontology/domains/$DOMAIN_ID/relations

# 4. 全域语义搜索(问题 → 对象/属性/关系命中)
curl -H "X-API-Key: $KEY" \
  "http://weknora:8080/api/v1/ontology/search/semantic?q=物料缺口&limit=8"
```

增量同步可用 `GET /api/v1/ontology/changes`(变更流水)或版本快照 diff:`GET /api/v1/ontology/versions/:id/compare/:other`。

## 4. 典型集成流 B:代答(把问数嵌进自己的对话产品)

```bash
# 1. 建会话
SESSION=$(curl -s -X POST -H "X-API-Key: $KEY" -H "Content-Type: application/json" \
  -d '{"title":"外部系统代答"}' http://weknora:8080/api/v1/sessions | jq -r .data.id)

# 2. 发问(agent 模式,绑定智能体;kg_domains 可选,会话级覆盖域绑定)
curl -N -X POST -H "X-API-Key: $KEY" -H "Content-Type: application/json" \
  -d '{"query":"接 5000 台订单哪些物料缺口?","agent_id":"<agent-uuid>","agent_enabled":true}' \
  http://weknora:8080/api/v1/agent-chat/$SESSION
# → SSE 流:event: message / response_type: answer|complete

# 3. 取对话记录(消息落库,可回放审计)
curl -H "X-API-Key: $KEY" http://weknora:8080/api/v1/messages/$SESSION/load
```

要点:
- `agent_id` 对应的智能体必须已在编辑器里绑定知识图谱域(`kg_domains`);这是 kg_* 工具注入的唯一开关,**勾选工具列表无效**(能力跟随域绑定)。
- 每次工具调用都写 `ontology_audit_logs`(sql/rows/source/user),可从 `GET /api/v1/ontology/audit` 对账。

## 5. 安全边界(集成方必须知道的四条)

1. **只读链接**:数据连接是"链接不搬数据",业务数据始终在源库,查询实时下推。
2. **平台合成 SQL**:LLM/外部系统永远拿不到自由 SQL 出口;`kg_query_sql` 只按已发布对象的绑定字段合成白名单 SQL,行数上限 50。
3. **凭据不回显**:连接密码 AES-GCM 加密存储,任何 API 都不返回明文。
4. **动作需审批**:`kg_run_action` 按动作的 risk 等级走审批队列;中高风险未批准不执行。

## 6. 故障排查

| 现象 | 排查 |
|---|---|
| `/api/v1/ontology/*` 404 | `ONTOLOGY_ENABLE` 未开启或服务未重启 |
| 搜索/图谱为空 | 目标域没有已发布版本(草稿不参与检索),先 `POST /versions/publish` |
| agent 不用 kg 工具 | 智能体未绑定域;检查 agent config 的 `kg_domains` |
| `degraded` 模式 | 引擎不可达:查 `ONTOLOGY_ENGINE_URL` 连通性与引擎容器健康 |
