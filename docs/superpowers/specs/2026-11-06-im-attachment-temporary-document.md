# IM 附件临时文档（Step 1）

日期：2026-11-06
范围：`internal/im`
关联：Web 会话的临时文档链路（`TemporaryDocumentService` + `read_file`）

## 背景

IM 附件（钉钉/飞书等）原来的处理链路是：

1. `Adapter.DownloadFile` 取回字节；
2. `prepareIMAttachments` 在内存里同步解析；
3. `applyIMAttachmentTruncation` 把解析结果截到 **500 行 / 32 KiB**；
4. 解析文本写进 `MessageAttachment.Content`，随用户消息持久化。

这条链路没有临时文档 ID/URL，因此：

- 大文件（例如 90 KB 的不规则 Excel）只有前缀进入模型，后续行丢失；
- Agent 模式的 `read_file` 只能处理 `attachment://`，没有 ID 就不会注册；
- 同一个文件在 Web 上传正常，因为 Web 走临时文档 + 按需读取。

## 设计

非图片附件在下载后立即写入会话级临时文档，复用 Web 已有能力：

- `TemporaryDocumentService.Create(session.TenantID, session.ID, ...)`
  —— 对象存储 + 异步解析 + `temporary_documents` 记录。
- `MessageAttachment.ID` / `URL` 指向该文档。

### Agent 模式

- 调 `DescribeForAgent` 生成按需清单（不等待解析，小文件解析完成后仍可内联）。
- `MessageAttachment.ContentMode = on_demand`，不再保留截断正文。
- `BuildAgentPrompt` 渲染 `attachment://<id>`；`registerAttachmentReader`
  看到用户消息里有 ID 后自动注册 `read_file`，模型按需分页读取全文。
- 跳过同步解析，避免同一文件解析两次。
- 清单不可用或解析失败时回退到原有同步解析链路。

### Quick Answer 模式

- 没有工具，无法 `read_file`，因此需要有界等待异步解析：
  默认 30s，agent 配置 `AttachmentParseWaitTimeoutSec` 优先。
- 解析完成后调 `ResolveForPrompt`，按问题选择内容（12000 token 预算）。
- 超时/失败时保留原有 500 行 / 32 KiB 截断预览作为兜底。

### 图片

保持原链路：同步 OCR/视觉解析 + data URI 直接送给视觉模型。
图片不创建临时文档（本轮对话不需要 `read_file`）。

### 知识库后台保存

`processDownloadedFileToKnowledgeBase` 不变：仍用完整字节异步保存到渠道绑定的知识库。
临时文档只服务于当轮问答，两者独立。

## 失败隔离

临时文档创建、清单生成、内容解析任一环节失败：

- 只记录 `Warn` 日志；
- 回退到原有同步解析/截断链路；
- 不改变 IM 回复成功与否。

因此 `TemporaryDocumentService` 为 nil、对象存储不可用、解析队列不可用时，行为与改动前一致。

## 边界

- 临时文档按 Web 相同的 TTL 清理；过期后历史消息里的 `attachment://` 读取会失败，
  与 Web 行为一致。
- 共享 agent 的解析器配置未做跨租户覆盖：IM 临时文档使用会话所属租户的解析配置。
- Quick Answer 仍会做一次同步解析（兜底）加一次异步解析。
- 不解决“不规则 Excel 的计算”问题；那需要第二步的代码执行/表格分析能力。
- 不改变 IM 的图片、语音、引用回复与知识库保存逻辑。

## 测试

`internal/im/attachment_document_test.go`：

- Agent 模式：完整字节写入临时文档，附件带 ID，使用 on_demand 清单，
  不再携带截断正文，且不调用 `ResolveForPrompt`。
- Quick Answer：等待解析后使用 `ResolveForPrompt` 的结果（含 ContentMode/TokenCount）。
- 临时文档创建失败：回退内联预览，附件无 ID。
- Agent 清单失败：回退同步解析。
- 既有图片 MIME/vision 测试保持通过。

验证记录（2026-11-06）：

- `go test ./internal/im/... -count=1` 全部通过。
- `go test -race ./internal/im -run 'TestPrepareIMAttachments|TestApplyIMAttachmentTruncation'` 通过。
- `go build ./...`、`go vet ./internal/im/` 通过。