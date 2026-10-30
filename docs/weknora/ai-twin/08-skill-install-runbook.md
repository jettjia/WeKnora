# ai-twin-scene Skill 安装与真实生成 Runbook

> 目标：把 `examples/skills/ai-twin-scene` 安装到 WeKnora 沙箱，绑定孪生生成 Agent，跑通一次真实 Agent → Skill → HTML 产物 → Twin Studio 采纳。

## 0. 前置条件

- 一个可用的 WeKnora 沙箱配置（`sandbox_config_id`）。没有沙箱，Agent 无法执行 Skill。
- **可写的本地存储目录**：`LOCAL_STORAGE_BASE_DIR` 必须可写。若日志出现
  `mkdir /data/files: permission denied`，在 `.env.local` 设置
  `LOCAL_STORAGE_BASE_DIR=/path/to/writable/files` 并重启。
- 一个 smart-reasoning Agent，已绑定模型。
- 该 Agent 已配置 `kg_domains`（或 Twin Studio 运行时会按次传 `kg_domains`）。
- 目标业务域已有已发布对象/属性/关系/指标。

当前本地开发工作区没有 `sandbox_config_id` 和 Skill，Twin Studio 会明确提示“未配置沙箱/没有可执行 Skill”。

## 1. 打包 Skill

```bash
cd examples/skills/ai-twin-scene
python3 build.py
```

输出 `dist/ai-twin-scene.zip`，`SKILL.md` 在压缩包根目录。**必须上传这个 zip**；
不要手动把 `ai-twin-scene` 目录再套一层压缩，否则 `SKILL.md` 会在子目录里，
Catalog 解析不到。

本地先验证模板：

```bash
python3 scripts/validate.py assets/base.html
```

应输出 `"ok": true`；占位 `scene.id/domainId` 警告是预期的。

## 2. 注册到 Skill Catalog

路径：**设置 → Skills → Catalog → 上传**，选择 `dist/ai-twin-scene.zip`。

或使用 API：

```bash
curl -X POST "$BASE/api/v1/skills/catalog" \
  -H "Authorization: Bearer $TOKEN" \
  -H "X-Tenant-ID: $TENANT" \
  -F "file=@dist/ai-twin-scene.zip"
```

记录返回的 catalog id。

## 3. 安装到沙箱配置

在 Skill Catalog 条目上选择“安装到沙箱”，目标为 Agent 使用的 `sandbox_config_id`；或使用 API：

```bash
curl -X POST "$BASE/api/v1/skills/catalog/$CATALOG_ID/install" \
  -H "Authorization: Bearer $TOKEN" \
  -H "X-Tenant-ID: $TENANT" \
  -H "Content-Type: application/json" \
  -d '{"sandbox_config_ids":["'$SANDBOX_CONFIG_ID'"]}'
```

确认返回 installed/ready。

## 4. 配置孪生生成 Agent

在 Agent 编辑器：

- 模式：`smart-reasoning`。
- 模型：选择一个输出能力足够的模型。
- 沙箱：选择上一步的 `sandbox_config_id`。
- Skills：
  - 选择模式 `selected` 并勾选 `ai-twin-scene`，或
  - 选择模式 `all`，由 Twin Studio 按次 pin。
  - 不要选 `none` 或留空：`skill_names` 的按次 pin 在 none/unset 下会被后端忽略。
- 工具：勾选 `kg_search`、`kg_query_sql`、`kg_get_subgraph`、`kg_trace_path` 等只读工具；
  `read_file` / `write_sandbox_file` / `edit_sandbox_file` / `shell_exec` 在绑定沙箱后
  由运行时自动注册，不需要写进 `allowed_tools`。
- 域：绑定目标业务域（Twin Studio 也会按次传 `kg_domains`）。
- 不要启用 `kg_run_action`、MCP 写工具或外网工具给生成 Agent。

验证 Skill 可见：

```bash
curl "$BASE/api/v1/skills?sandbox_config_id=$SANDBOX_CONFIG_ID" \
  -H "Authorization: Bearer $TOKEN" -H "X-Tenant-ID: $TENANT"
```

应返回 `ai-twin-scene`，且 `skills_available=true`。

## 5. 在 Twin Studio 生成

1. 打开 AI 数字孪生 → 新建场景。
2. 选择业务域。
3. 选择上一步的 Agent。
4. 选中 `ai-twin-scene`（其他 Skill 可选）。
5. 写意图，模式选“受控编排（推荐）”。
6. 生成。

Twin Studio 会自动：

- 创建 `kind=twin` 会话；
- 创建场景草稿；
- 创建 Run（幂等键）；
- 发送带契约的 brief（`prompt.ts`）；
- 通过 `agent-chat` SSE 展示进度；
- 完成后读取 assistant message 的 HTML artifact；
- 调 adopt 接口做归属 + SHA-256 + Scene Spec 语义校验；
- 打开 v1 候选版本预览。

## 6. 验收检查

- 生成日志出现工具调用（`kg_*`、`read_file`/`shell_exec`）。
- `/workspace/output/index.html` 存在且被 ArtifactCollector 挂到 message。
- `scripts/validate.py` 通过（建议带 `--scene-id/--domain-id`）。
- adopt 返回 `specPresent=true`，版本状态 `candidate`。
- 预览 iframe 里显示真实域数据（不是假数据）。
- 提交评审 → 通过 → 发布。
- 重新打开场景数据时间刷新，版本 HTML 不变（数据注入而非重新生成）。

## 7. 常见失败

| 现象 | 原因 | 处理 |
|---|---|---|
| 前端提示“未配置沙箱” | Agent 没有 `sandbox_config_id` | 在 Agent 编辑器配置沙箱 |
| 前端提示“没有可执行 Skill” | 沙箱未安装/未启用 Skill | Catalog 安装 + 启用 |
| 上传 500 `mkdir /data/files: permission denied` | `LOCAL_STORAGE_BASE_DIR` 不可写 | 改为可写目录并重启服务 |
| 上传 400/Catalog 解析不到 `SKILL.md` | 手动压缩时多套了一层目录 | 用 `python3 build.py` 生成的 zip |
| 生成完成但没有 HTML 产物 | Agent 没写 `/workspace/output/index.html`，或文件名不对 | 检查 Skill 指令/工具；要求写固定路径 |
| adopt 400 “artifact content hash mismatch” | 客户端提交的 HTML 与持久化产物不一致 | 重新下载 artifact，不要手改 |
| adopt 400 “Scene Spec 校验失败” | 缺 `twin-spec`、字段不合法、对象/指标不存在 | 让 Agent 跑 `scripts/validate.py`；检查语义引用 |
| adopt 400 “artifact must be .html” | 产物扩展名不对 | 输出 `index.html` |
| 预览空白 | HTML 没读 `window.__TWIN_DATA__` | 按 `references/data-contract.md` 渲染 |
| 预览被 CSP 拦截 | 有外链/网络 API/表单/iframe | 跑 `scripts/validate.py`，内联所有资源 |
| 发布 403 | 自定义 HTML 版本仅管理员可发布 | 用 Spec 模式，或管理员操作 |

## 8. 安全边界

- Skill 在 WeKnora 沙箱执行；Twin Studio 不执行 Skill 代码。
- 生成 Agent 只读工具；不要授予业务写行动。
- 产物服务端校验归属/hash；渲染在独立 CSP + iframe sandbox 中。
- 版本只存 HTML 壳，业务数据在渲染时按查看者注入。
- 当前数据权限为域 grant + 字段掩码；行级/属性级策略需平台数据权限能力补齐。