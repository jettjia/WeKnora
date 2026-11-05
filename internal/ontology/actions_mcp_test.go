package ontology

// MCP 受治理执行单测:假 MCP 服务器(HTTP-streamable JSON-RPC)验证
// initialize 握手 / session 透传 / tools/call 参数与结果解析。

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestMCPExecution(t *testing.T) {
	ctx := context.Background()
	eng, repo := newTestEngineSecret(t, "mcp-secret")
	const tenant = uint64(95)
	const user = "tester"

	// 假 MCP 服务器:校验 session 透传 + 工具名/参数,回文本内容
	var gotSession, gotTool string
	var gotArgs map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		var body struct {
			ID     int64           `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		switch body.Method {
		case "initialize":
			w.Header().Set("Mcp-Session-Id", "SESS-7")
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2024-11-05"}}`))
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
		case "tools/call":
			gotSession = r.Header.Get("Mcp-Session-Id")
			var p struct {
				Name      string          `json:"name"`
				Arguments json.RawMessage `json:"arguments"`
			}
			_ = json.Unmarshal(body.Params, &p)
			gotTool = p.Name
			_ = json.Unmarshal(p.Arguments, &gotArgs)
			_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": body.ID, "result": map[string]any{"content": []map[string]string{{"type": "text", "text": "改派已受理"}}, "isError": false}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	dom, err := eng.CreateDomain(ctx, tenant, user, &Domain{Name: "物流域", Status: StatusActive})
	require.NoError(t, err)
	// 真实租户 mcp_services 表插入假服务行
	require.NoError(t, repo.DB().WithContext(ctx).Exec(
		`INSERT INTO mcp_services (id, tenant_id, name, transport_type, url, enabled, created_at, updated_at) VALUES (?,?,?,?,?,?,datetime('now'),datetime('now'))`,
		"MCP-TEST-1", tenant, "假物流MCP", "http-streamable", srv.URL, true).Error)
	t.Cleanup(func() {
		_ = repo.DB().WithContext(ctx).Exec(`DELETE FROM mcp_services WHERE id = 'MCP-TEST-1'`)
	})

	act, err := eng.CreateAction(ctx, tenant, user, &Action{
		DomainID: dom.ID, Name: "改派承运商", Binding: ActionBindingMCP, Status: ObjectPublished,
		BindingConfig: types.JSON(`{"serviceId":"MCP-TEST-1","toolName":"reassign_shipment"}`),
		ParamsSchema:  types.JSON(`[{"name":"shipment_no","label":"发货单号","type":"string","required":true},{"name":"carrier","label":"新承运商","type":"string","required":true}]`),
	})
	require.NoError(t, err)

	res, err := eng.RunAction(ctx, tenant, user, act.ID,
		map[string]any{"shipment_no": "SF-77", "carrier": "京东物流"}, "agent")
	require.NoError(t, err)
	require.True(t, res.OK, res.Detail)
	require.Equal(t, "SESS-7", gotSession, "会话 ID 应透传")
	require.Equal(t, "reassign_shipment", gotTool)
	require.Equal(t, "SF-77", gotArgs["shipment_no"])
	require.NotEmpty(t, res.ContractHash)
	require.NotEmpty(t, res.RunID)

	// 直执行链路必须落审计:此前 mcp/rules 分支提前 return 绕过了统一审计块
	var audits []AuditLog
	require.NoError(t, repo.DB().WithContext(ctx).
		Where("tenant_id = ? AND action = ? AND target = ?", tenant, "kg.action", "action:改派承运商").
		Find(&audits).Error)
	require.Len(t, audits, 2, "即时执行也先落单,记录提交与结果")
	var completed *AuditLog
	for i := range audits {
		require.Equal(t, user, audits[i].UserID)
		if strings.Contains(string(audits[i].Detail), `"run":"success"`) {
			completed = &audits[i]
		}
	}
	require.NotNil(t, completed)
	require.Contains(t, string(completed.Detail), `"binding":"mcp"`)
	require.Contains(t, string(completed.Detail), `"via":"agent"`)
	require.Contains(t, string(completed.Detail), `"contractHash"`)
	require.Greater(t, res.LatencyMS, int64(0), "MCP 执行应记录耗时")

	// 未绑定工具 → 明确拒绝
	nt, err := eng.CreateAction(ctx, tenant, user, &Action{
		DomainID: dom.ID, Name: "无工具行动", Binding: ActionBindingMCP, Status: ObjectPublished,
		BindingConfig: types.JSON(`{"serviceId":"MCP-TEST-1"}`)})
	require.NoError(t, err)
	res2, err := eng.RunAction(ctx, tenant, user, nt.ID, nil, "rest")
	require.ErrorIs(t, err, ErrInvalid)
	require.Nil(t, res2)
	var invalidRuns int64
	require.NoError(t, repo.DB().Model(&ActionRun{}).Where("action_id = ?", nt.ID).Count(&invalidRuns).Error)
	require.Zero(t, invalidRuns, "不可执行契约不生成伪执行单")
}
