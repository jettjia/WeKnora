package ontology

// TASK-3 回归:失败审批单重跑必须按行动绑定分发(api/mcp/rules),
// 不能再硬编码 runActionAPI。同时覆盖 rules 重跑命中 TASK-1 的幂等语义。

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	gormmysql "gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func failedRun(t *testing.T, eng *Engine, tenant uint64, a *Action, params map[string]any, via string) *ActionRun {
	t.Helper()
	raw, _ := json.Marshal(params)
	run := &ActionRun{ID: newID(), TenantID: tenant, ActionID: a.ID, ActionName: a.Name,
		DomainID: a.DomainID, Binding: a.Binding, Params: types.JSON(raw),
		TargetObjectID: a.TargetObjectID, Status: RunFailed, RequestVia: via,
		RequestedBy: "tester", CreatedAt: time.Now(), UpdatedAt: time.Now()}
	require.NoError(t, eng.repo.CreateRun(context.Background(), run))
	return run
}

func requireRetryAudit(t *testing.T, eng *Engine, tenant uint64, actionName, binding string) {
	t.Helper()
	var audits []AuditLog
	require.NoError(t, eng.repo.DB().WithContext(context.Background()).
		Where("tenant_id = ? AND action = ? AND target = ?", tenant, "kg.action", "action:"+actionName).
		Find(&audits).Error)
	require.NotEmpty(t, audits)
	var det map[string]any
	require.NoError(t, json.Unmarshal(audits[len(audits)-1].Detail, &det))
	require.Equal(t, true, det["retry"])
	require.Equal(t, binding, det["binding"])
}

func TestRetryRunDispatchesByBinding(t *testing.T) {
	ctx := context.Background()
	const tenant = uint64(96)
	const user = "tester"

	t.Run("api", func(t *testing.T) {
		eng, _ := newTestEngine(t)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true}`))
		}))
		defer srv.Close()
		dom, err := eng.CreateDomain(ctx, tenant, user, &Domain{Name: "接口域"})
		require.NoError(t, err)
		a, err := eng.CreateAction(ctx, tenant, user, &Action{
			DomainID: dom.ID, Name: "接口行动", Binding: ActionBindingAPI, Status: ObjectPublished,
			BindingConfig: types.JSON(fmt.Sprintf(`{"url":%q,"method":"POST"}`, srv.URL)),
			ParamsSchema:  types.JSON(`[]`)})
		require.NoError(t, err)
		run := failedRun(t, eng, tenant, a, map[string]any{}, "rest")
		retried, err := eng.RetryRun(ctx, tenant, user, user, "admin", run.ID)
		require.NoError(t, err)
		require.Equal(t, RunSuccess, retried.Status, string(retried.Result))
		require.Contains(t, string(retried.Result), `"binding":"api"`)
		requireNotAPIBindingError(t, string(retried.Result))
		requireRetryAudit(t, eng, tenant, a.Name, "api")
	})

	t.Run("mcp", func(t *testing.T) {
		eng, repo := newTestEngineSecret(t, "retry-mcp-secret")
		var gotTool string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			var body struct {
				Method string          `json:"method"`
				Params json.RawMessage `json:"params"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			switch body.Method {
			case "initialize":
				w.Header().Set("Mcp-Session-Id", "SESS-R")
				_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2024-11-05"}}`))
			case "notifications/initialized":
				w.WriteHeader(http.StatusAccepted)
			case "tools/call":
				var p struct {
					Name string `json:"name"`
				}
				_ = json.Unmarshal(body.Params, &p)
				gotTool = p.Name
				_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"content":[{"type":"text","text":"重跑已受理"}],"isError":false}}`))
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		defer srv.Close()
		require.NoError(t, repo.DB().WithContext(ctx).Exec(
			`INSERT INTO mcp_services (id, tenant_id, name, transport_type, url, enabled, created_at, updated_at) VALUES (?,?,?,?,?,?,datetime('now'),datetime('now'))`,
			"MCP-RETRY-1", tenant, "重跑MCP", "http-streamable", srv.URL, true).Error)
		t.Cleanup(func() {
			_ = repo.DB().WithContext(ctx).Exec(`DELETE FROM mcp_services WHERE id = 'MCP-RETRY-1'`)
		})
		dom, err := eng.CreateDomain(ctx, tenant, user, &Domain{Name: "重跑MCP域"})
		require.NoError(t, err)
		a, err := eng.CreateAction(ctx, tenant, user, &Action{
			DomainID: dom.ID, Name: "MCP重跑行动", Binding: ActionBindingMCP, Status: ObjectPublished,
			BindingConfig: types.JSON(`{"serviceId":"MCP-RETRY-1","toolName":"reassign"}`),
			ParamsSchema:  types.JSON(`[]`)})
		require.NoError(t, err)
		run := failedRun(t, eng, tenant, a, map[string]any{}, "rest")
		retried, err := eng.RetryRun(ctx, tenant, user, user, "admin", run.ID)
		require.NoError(t, err)
		require.Equal(t, RunSuccess, retried.Status, string(retried.Result))
		require.Equal(t, "reassign", gotTool, "重跑必须走 MCP 工具")
		require.Contains(t, string(retried.Result), "重跑已受理")
		requireNotAPIBindingError(t, string(retried.Result))
		requireRetryAudit(t, eng, tenant, a.Name, "mcp")
	})

	t.Run("rules", func(t *testing.T) {
		probe, err := gorm.Open(gormmysql.Open("root:cube123@tcp(127.0.0.1:13306)/mysql?timeout=2s"), &gorm.Config{})
		if err != nil {
			t.Skip("本机 MySQL 不可达,跳过 rules 重跑集成测试")
		}
		sqlDB, _ := probe.DB()
		_, _ = sqlDB.Exec("DROP DATABASE IF EXISTS ontology_retry_test")
		_, _ = sqlDB.Exec("CREATE DATABASE ontology_retry_test")
		t.Cleanup(func() { _, _ = sqlDB.Exec("DROP DATABASE IF EXISTS ontology_retry_test") })
		_, _ = sqlDB.Exec("CREATE TABLE ontology_retry_test.rule_row (id VARCHAR(36) PRIMARY KEY, status VARCHAR(32))")
		_, _ = sqlDB.Exec("INSERT INTO ontology_retry_test.rule_row VALUES ('R1','旧状态')")

		eng, repo := newTestEngineSecret(t, "retry-rules-secret")
		dom, err := eng.CreateDomain(ctx, tenant, user, &Domain{Name: "重跑规则域"})
		require.NoError(t, err)
		conn := &Connection{ID: newID(), TenantID: tenant, Name: "重跑库", Kind: "db", DBType: "mysql",
			Host: "127.0.0.1", Port: 13306, Database: "ontology_retry_test", Username: "root",
			PasswordEnc: func() string {
				enc, _ := encryptSecret("retry-rules-secret", "cube123")
				return enc
			}(),
			StructureSnapshot: types.JSON(`[{"name":"rule_row","columns":[{"name":"id"},{"name":"status"}]}]`)}
		require.NoError(t, repo.CreateConnection(ctx, conn))
		obj, err := eng.CreateObject(ctx, tenant, user, &Object{DomainID: dom.ID, Name: "规则行"})
		require.NoError(t, err)
		a, err := eng.CreateAction(ctx, tenant, user, &Action{
			DomainID: dom.ID, Name: "规则重跑行动", TargetObjectID: obj.ID,
			Binding: ActionBindingRules, Status: ObjectPublished,
			BindingConfig: types.JSON(`{"connectionId":"` + conn.ID + `","table":"rule_row","effects":[{"column":"status","param":"new_status"}],"where":[{"column":"id","param":"row_id"}]}`),
			ParamsSchema:  types.JSON(`[{"name":"row_id","label":"行ID","type":"string","required":true},{"name":"new_status","label":"新状态","type":"string","required":true}]`)})
		require.NoError(t, err)

		// 首次重跑:真正执行 rules UPDATE,不再报 api 专属错误
		run := failedRun(t, eng, tenant, a, map[string]any{"row_id": "R1", "new_status": "新状态"}, "rest")
		retried, err := eng.RetryRun(ctx, tenant, user, user, "admin", run.ID)
		require.NoError(t, err)
		require.Equal(t, RunSuccess, retried.Status, string(retried.Result))
		require.Contains(t, string(retried.Result), `"binding":"rules"`)
		requireNotAPIBindingError(t, string(retried.Result))
		requireRetryAudit(t, eng, tenant, a.Name, "rules")
		var got struct {
			Status string `gorm:"column:status"`
		}
		require.NoError(t, probe.Table("ontology_retry_test.rule_row").Where("id = ?", "R1").Take(&got).Error)
		require.Equal(t, "新状态", got.Status)

		// 第二次重跑:值已是目标状态 → noop 成功
		run2 := failedRun(t, eng, tenant, a, map[string]any{"row_id": "R1", "new_status": "新状态"}, "rest")
		retried2, err := eng.RetryRun(ctx, tenant, user, user, "admin", run2.ID)
		require.NoError(t, err)
		require.Equal(t, RunSuccess, retried2.Status, string(retried2.Result))
		require.Contains(t, string(retried2.Result), `"noop":true`)
	})
}

func requireNotAPIBindingError(t *testing.T, result string) {
	t.Helper()
	for _, apiOnly := range []string{"URL 占位符", "构造请求失败", "行动缺少绑定配置", "缺少绑定配置"} {
		require.NotContains(t, result, apiOnly, "非 api 绑定重跑不应出现 api 专属错误")
	}
}
