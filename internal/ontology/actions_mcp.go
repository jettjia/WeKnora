package ontology

// MCP 行动受治理执行(批次P1):最小 HTTP-streamable JSON-RPC 客户端。
// 范围:仅 HTTP(S) 传输(http-streamable / sse);stdio 需进程派生,不支持。
// 凭据:MCPService.Headers 原样透传;宿主加密的 api_key 凭据体系(内部加密存储)不由本
// 模块解密——需要凭据注入的服务在批次后续接入。所有交互落行动审计。

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
)

const mcpProtocolVersion = "2024-11-05"

type mcpRPCRequest struct {
	JSONRPC string         `json:"jsonrpc"`
	ID      int64          `json:"id,omitempty"`
	Method  string         `json:"method"`
	Params  map[string]any `json:"params,omitempty"`
}

type mcpRPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type mcpRPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      int64           `json:"id"`
	Result  json.RawMessage `json:"result"`
	Error   *mcpRPCError    `json:"error"`
}

type mcpCallResult struct {
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
	IsError bool `json:"isError"`
}

// runActionMCP 通过 MCP 工具执行行动(平台代理调用,落审计)。
func (e *Engine) runActionMCP(ctx context.Context, tenantID uint64, a *Action, params map[string]any) (*RunActionResult, error) {
	sealed, err := e.repo.GetActionSealed(ctx, tenantID, a.ID)
	if err != nil {
		return nil, err
	}
	var cfg ActionBindingConfig
	if json.Unmarshal(sealed.BindingConfig, &cfg) != nil || strings.TrimSpace(cfg.ServiceID) == "" {
		return &RunActionResult{OK: false, ActionName: a.Name, Detail: "行动缺少 MCP 服务绑定"}, nil
	}
	if strings.TrimSpace(cfg.ToolName) == "" {
		return &RunActionResult{OK: false, ActionName: a.Name,
			Detail: "行动未绑定工具(在行动编辑器中通过「发现工具」选择后保存)"}, nil
	}
	var svc struct {
		Name          string     `gorm:"column:name"`
		TransportType string     `gorm:"column:transport_type"`
		URL           *string    `gorm:"column:url"`
		Headers       types.JSON `gorm:"column:headers"`
	}
	if err := e.repo.DB().WithContext(ctx).Table("mcp_services").
		Select("name, transport_type, url, headers").
		Where("tenant_id = ? AND id = ? AND deleted_at IS NULL", tenantID, cfg.ServiceID).
		Take(&svc).Error; err != nil {
		return &RunActionResult{OK: false, ActionName: a.Name, Detail: "所选 MCP 服务不存在或已停用"}, nil
	}
	if svc.URL == nil || !strings.HasPrefix(*svc.URL, "http") {
		return &RunActionResult{OK: false, ActionName: a.Name,
			Detail: "仅支持 HTTP 传输的 MCP 服务(stdio 需进程派生,暂不支持)"}, nil
	}

	client := &http.Client{Timeout: 45 * time.Second, Transport: &http.Transport{
		TLSClientConfig: insecureTLS(), // 内网自签(与行动 api 绑定一致)
	}}
	headers := map[string]string{}
	if len(svc.Headers) > 0 {
		_ = json.Unmarshal(svc.Headers, &headers)
	}

	sessionID := ""
	rpc := func(method string, rpcParams map[string]any, isNotification bool) (json.RawMessage, error) {
		reqBody := mcpRPCRequest{JSONRPC: "2.0", ID: 1, Method: method, Params: rpcParams}
		if isNotification {
			reqBody.ID = 0
		}
		raw, _ := json.Marshal(reqBody)
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, *svc.URL, bytes.NewReader(raw))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		if sessionID != "" {
			req.Header.Set("Mcp-Session-Id", sessionID)
		}
		resp, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		defer func() { _ = resp.Body.Close() }()
		if sid := resp.Header.Get("Mcp-Session-Id"); sid != "" {
			sessionID = sid
		}
		if resp.StatusCode >= 300 {
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
			return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
		}
		payload, err := readRPCPayload(resp)
		if err != nil {
			return nil, err
		}
		if isNotification {
			return nil, nil
		}
		var rpcResp mcpRPCResponse
		if err := json.Unmarshal(payload, &rpcResp); err != nil {
			return nil, fmt.Errorf("MCP 响应解析失败:%w", err)
		}
		if rpcResp.Error != nil {
			return nil, fmt.Errorf("MCP 错误 %d: %s", rpcResp.Error.Code, rpcResp.Error.Message)
		}
		return rpcResp.Result, nil
	}

	if _, err := rpc("initialize", map[string]any{
		"protocolVersion": mcpProtocolVersion,
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "weknora-ontology-action", "version": "1.0"},
	}, false); err != nil {
		return &RunActionResult{OK: false, ActionName: a.Name, Detail: "MCP 初始化失败:" + err.Error()}, nil
	}
	if _, err := rpc("notifications/initialized", nil, true); err != nil {
		return &RunActionResult{OK: false, ActionName: a.Name, Detail: "MCP 初始化通知失败:" + err.Error()}, nil
	}
	resultRaw, err := rpc("tools/call", map[string]any{
		"name":      cfg.ToolName,
		"arguments": params,
	}, false)
	if err != nil {
		return &RunActionResult{OK: false, ActionName: a.Name, Detail: "MCP 工具调用失败:" + err.Error()}, nil
	}
	var callResult mcpCallResult
	_ = json.Unmarshal(resultRaw, &callResult)
	texts := make([]string, 0, len(callResult.Content))
	for _, c := range callResult.Content {
		if c.Text != "" {
			texts = append(texts, c.Text)
		}
	}
	respText := truncateRunes(strings.Join(texts, "\n"), 500)
	res := &RunActionResult{OK: !callResult.IsError, ActionName: a.Name,
		Detail:   map[bool]string{true: "MCP 工具调用成功", false: "MCP 工具返回错误"}[!callResult.IsError],
		Response: respText}
	return res, nil
}

// readRPCPayload 兼容两种响应:application/json 直接读;text/event-stream 取最后一条 data: 行。
func readRPCPayload(resp *http.Response) ([]byte, error) {
	ct := resp.Header.Get("Content-Type")
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if strings.Contains(ct, "text/event-stream") {
		last := []byte{}
		sc := bufio.NewScanner(bytes.NewReader(body))
		sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if strings.HasPrefix(line, "data:") {
				last = []byte(strings.TrimSpace(strings.TrimPrefix(line, "data:")))
			}
		}
		if len(last) == 0 {
			return nil, fmt.Errorf("MCP 流式响应中没有数据")
		}
		return last, nil
	}
	return body, nil
}
