package ontology

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Tencent/WeKnora/internal/ontology/dbinspector"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/mattn/go-sqlite3"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

const frozenTestTenant = uint64(88)
const frozenTestSecret = "NEVER-EMIT-RUNTIME-SECRET"

func frozenTestExec(binding string) *actionExecutionContext {
	return &actionExecutionContext{Contract: &ActionContract{Format: actionContractFormat,
		Action: Action{ID: "frozen-action", TenantID: frozenTestTenant, Name: "冻结行动", Binding: binding},
		Params: types.JSON(`{}`)}}
}

func frozenAssertOutcome(t *testing.T, out actionExecutionOutcome, want string, retryable bool) {
	t.Helper()
	require.NotNil(t, out.Result)
	require.Equal(t, want, out.Outcome, out.Result.Detail)
	require.Equal(t, retryable, out.Retryable, out.Result.Detail)
	require.Equal(t, want == ActionOutcomeSuccess, out.Result.OK)
	require.Equal(t, "run-frozen", out.Result.RunID)
	require.Greater(t, out.Result.LatencyMS, int64(0))
	raw, err := json.Marshal(out)
	require.NoError(t, err)
	require.NotContains(t, string(raw), frozenTestSecret)
	require.NotContains(t, string(raw), "http://")
}

func frozenRun(t *testing.T, e *Engine, exec *actionExecutionContext) actionExecutionOutcome {
	t.Helper()
	return e.executeFrozenAction(context.Background(), frozenTestTenant, "run-frozen", exec)
}

func TestFrozenActionAPIUsesOnlyFrozenDefinitionAndSafeSummary(t *testing.T) {
	var requestURI, key string
	var got map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestURI, key = r.RequestURI, r.Header.Get("X-API-Key")
		decoder := json.NewDecoder(r.Body)
		decoder.UseNumber()
		_ = decoder.Decode(&got)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"echo":"`+frozenTestSecret+`","url":"http://user:password@secret.invalid"}`)
	}))
	defer server.Close()
	exec := frozenTestExec(ActionBindingAPI)
	exec.Contract.Params = types.JSON(`{"id":"one/two?next=evil#fragment","q":"a&admin=true","large":9007199254740993}`)
	exec.Contract.Action.BindingConfig = types.JSON(`{"url":"http://current-definition.invalid"}`)
	exec.Connection = &Connection{URL: "http://current-connection.invalid"}
	exec.Config = ActionBindingConfig{Source: "connection", URL: server.URL + "/objects/{id}?q={q}",
		AuthType: "apikey", AuthData: map[string]string{"key": frozenTestSecret}}
	guardCalls := 0
	exec.BeforeDispatch = func(context.Context) error { guardCalls++; return nil }
	// A nil repository is intentional: even a single live-definition read panics.
	out := frozenRun(t, &Engine{}, exec)
	frozenAssertOutcome(t, out, ActionOutcomeSuccess, false)
	require.Equal(t, "/objects/one%2Ftwo%3Fnext=evil%23fragment?q=a%26admin%3Dtrue", requestURI)
	require.Equal(t, frozenTestSecret, key)
	require.Equal(t, json.Number("9007199254740993"), got["large"])
	require.Equal(t, 1, guardCalls)
	require.Contains(t, out.Result.Response, "响应正文不回显")
}

func TestFrozenActionAPIRejectsUnsafeRequestBeforeDispatch(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.WriteHeader(204)
	}))
	defer server.Close()
	for _, test := range []struct {
		name   string
		mutate func(*actionExecutionContext)
	}{
		{"missing template parameter", func(e *actionExecutionContext) { e.Config.URL += "/{missing}" }},
		{"malformed template", func(e *actionExecutionContext) { e.Config.URL += "/{id" }},
		{"host placeholder", func(e *actionExecutionContext) { e.Config.URL = "http://{id}/endpoint" }},
		{"userinfo", func(e *actionExecutionContext) { e.Config.URL = "http://user:password@localhost/" }},
		{"fragment", func(e *actionExecutionContext) { e.Config.URL += "#fragment" }},
		{"bad scheme", func(e *actionExecutionContext) { e.Config.URL = "file:///tmp/target" }},
		{"method", func(e *actionExecutionContext) { e.Config.Method = "TRACE" }},
		{"dot segment", func(e *actionExecutionContext) {
			e.Config.URL += "/{id}"
			e.Contract.Params = types.JSON(`{"id":".."}`)
		}},
		{"complex value", func(e *actionExecutionContext) { e.Config.URL += "/{id}"; e.Contract.Params = types.JSON(`{"id":{}}`) }},
		{"invalid auth header", func(e *actionExecutionContext) {
			e.Config.AuthType = "bearer"
			e.Config.AuthData = map[string]string{"token": "a\r\n" + frozenTestSecret}
		}},
		{"unsupported oauth", func(e *actionExecutionContext) {
			e.Config.AuthType = "oauth2"
			e.Config.AuthData = map[string]string{"clientSecret": frozenTestSecret, "tokenUrl": server.URL}
		}},
		{"unsupported signature", func(e *actionExecutionContext) { e.Config.AuthType = "sig" }},
		{"params array", func(e *actionExecutionContext) { e.Contract.Params = types.JSON(`[]`) }},
		{"params null", func(e *actionExecutionContext) { e.Contract.Params = types.JSON(`null`) }},
		{"trailing params", func(e *actionExecutionContext) { e.Contract.Params = types.JSON(`{} {}`) }},
	} {
		t.Run(test.name, func(t *testing.T) {
			exec := frozenTestExec(ActionBindingAPI)
			exec.Config.URL = server.URL
			test.mutate(exec)
			frozenAssertOutcome(t, frozenRun(t, &Engine{}, exec), ActionOutcomeNotStarted, false)
		})
	}
	require.Zero(t, requests.Load())
}

func TestFrozenActionAPIUnknownAfterDispatchAndNoAutomaticRetry(t *testing.T) {
	for _, test := range []struct {
		name   string
		handle http.HandlerFunc
	}{
		{"disconnect", func(w http.ResponseWriter, r *http.Request) {
			conn, _, err := w.(http.Hijacker).Hijack()
			if err == nil {
				_ = conn.Close()
			}
		}},
		{"short body", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Length", "100")
			_, _ = io.WriteString(w, "short")
		}},
		{"invalid JSON", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"secret":"`+frozenTestSecret)
		}},
		{"oversized", func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, strings.Repeat("x", frozenActionResponseLimit+1))
		}},
		{"HTTP rejection", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(401)
			_, _ = io.WriteString(w, frozenTestSecret)
		}},
		{"server error", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(500)
			_, _ = io.WriteString(w, frozenTestSecret)
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1); test.handle(w, r) }))
			defer server.Close()
			exec := frozenTestExec(ActionBindingAPI)
			exec.Config.URL = server.URL
			frozenAssertOutcome(t, frozenRun(t, &Engine{}, exec), ActionOutcomeUnknown, false)
			require.EqualValues(t, 1, calls.Load())
		})
	}
}

func TestFrozenActionAPINeverFollowsRedirect(t *testing.T) {
	for _, status := range []int{301, 302, 303, 307, 308} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			var redirected atomic.Int32
			target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { redirected.Add(1) }))
			defer target.Close()
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				http.Redirect(w, r, target.URL+"?token="+frozenTestSecret, status)
			}))
			defer server.Close()
			exec := frozenTestExec(ActionBindingAPI)
			exec.Config.URL = server.URL
			exec.Config.AuthType = "bearer"
			exec.Config.AuthData = map[string]string{"token": frozenTestSecret}
			out := frozenRun(t, &Engine{}, exec)
			frozenAssertOutcome(t, out, ActionOutcomeUnknown, false)
			require.Equal(t, status, out.Result.HTTPStatus)
			require.Zero(t, redirected.Load())
		})
	}
}

func TestFrozenActionAPICancellationAfterDispatchIsUnknown(t *testing.T) {
	arrived := make(chan struct{})
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { close(arrived); <-release }))
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	exec := frozenTestExec(ActionBindingAPI)
	exec.Config.URL = server.URL
	results := make(chan actionExecutionOutcome, 1)
	go func() { results <- (&Engine{}).executeFrozenAction(ctx, frozenTestTenant, "run-frozen", exec) }()
	<-arrived
	cancel()
	out := <-results
	close(release)
	frozenAssertOutcome(t, out, ActionOutcomeUnknown, false)
}

func TestFrozenActionAPIFinalGuardBlocksDispatch(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { requests.Add(1) }))
	defer server.Close()
	exec := frozenTestExec(ActionBindingAPI)
	exec.Config.URL = server.URL
	exec.BeforeDispatch = func(context.Context) error { return errors.New("guard: " + frozenTestSecret) }
	frozenAssertOutcome(t, frozenRun(t, &Engine{}, exec), ActionOutcomeRejected, false)
	require.Zero(t, requests.Load())
}

func TestFrozenActionAllPreDispatchPathsHaveClassification(t *testing.T) {
	frozenAssertOutcome(t, frozenRun(t, &Engine{}, nil), ActionOutcomeNotStarted, false)
	frozenAssertOutcome(t, frozenRun(t, &Engine{}, &actionExecutionContext{}), ActionOutcomeNotStarted, false)
	frozenAssertOutcome(t, frozenRun(t, &Engine{}, frozenTestExec("unsupported")), ActionOutcomeNotStarted, false)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	out := (&Engine{}).executeFrozenAction(ctx, frozenTestTenant, "run-frozen", frozenTestExec(ActionBindingAPI))
	frozenAssertOutcome(t, out, ActionOutcomeNotStarted, true)
}

func frozenMCPReply(w http.ResponseWriter, id int64, result string) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%d,"result":%s}`, id, result)
}

func TestFrozenActionMCPFrozenToolParamsRuntimeCredentialsAndSafeSummary(t *testing.T) {
	for _, stream := range []bool{false, true} {
		t.Run(map[bool]string{false: "streamable JSON response", true: "streamable SSE response"}[stream], func(t *testing.T) {
			var methods []string
			var tool, session, auth string
			var arguments map[string]any
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var req mcpRPCRequest
				_ = json.NewDecoder(r.Body).Decode(&req)
				methods = append(methods, req.Method)
				switch req.Method {
				case "initialize":
					w.Header().Set("Mcp-Session-Id", "frozen-session")
					frozenMCPReply(w, req.ID, `{"protocolVersion":"`+mcpProtocolVersion+`"}`)
				case "notifications/initialized":
					w.WriteHeader(202)
				case "tools/call":
					tool, _ = req.Params["name"].(string)
					arguments, _ = req.Params["arguments"].(map[string]any)
					session, auth = r.Header.Get("Mcp-Session-Id"), r.Header.Get("Authorization")
					result := `{"content":[{"type":"text","text":"` + frozenTestSecret + `"}],"isError":false}`
					if stream {
						w.Header().Set("Content-Type", "text/event-stream")
						_, _ = fmt.Fprintf(w, "data: {\"jsonrpc\":\"2.0\",\"id\":%d,\"result\":%s}\n\n", req.ID, result)
					} else {
						frozenMCPReply(w, req.ID, result)
					}
				}
			}))
			defer server.Close()
			exec := frozenTestExec(ActionBindingMCP)
			exec.Config = ActionBindingConfig{ToolName: "frozen-tool", ServiceID: "missing-from-live-repo"}
			exec.Contract.Params = types.JSON(`{"frozen":"value"}`)
			exec.Contract.Action.BindingConfig = types.JSON(`{"toolName":"new-draft-tool"}`)
			exec.MCP = &actionMCPRuntime{URL: server.URL, Transport: "http-streamable", Headers: map[string]string{"Authorization": frozenTestSecret}}
			guardCount := 0
			exec.BeforeDispatch = func(context.Context) error { guardCount++; return nil }
			frozenAssertOutcome(t, frozenRun(t, &Engine{}, exec), ActionOutcomeSuccess, false)
			require.Equal(t, []string{"initialize", "notifications/initialized", "tools/call"}, methods)
			require.Equal(t, "frozen-tool", tool)
			require.Equal(t, "frozen-session", session)
			require.Equal(t, frozenTestSecret, auth)
			require.Equal(t, "value", arguments["frozen"])
			require.Equal(t, 1, guardCount)
		})
	}
}

func TestFrozenActionMCPRejectsUnsupportedTransportBeforeHandshake(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { requests.Add(1) }))
	defer server.Close()
	for _, transport := range []string{"sse", "stdio", "streamable-http", ""} {
		t.Run(transport, func(t *testing.T) {
			exec := frozenTestExec(ActionBindingMCP)
			exec.Config.ToolName = "frozen-tool"
			exec.MCP = &actionMCPRuntime{URL: server.URL, Transport: transport}
			frozenAssertOutcome(t, frozenRun(t, &Engine{}, exec), ActionOutcomeNotStarted, false)
		})
	}
	require.Zero(t, requests.Load())
}

func TestFrozenActionMCPClassificationsAndFinalGuard(t *testing.T) {
	for _, test := range []struct {
		name       string
		failMethod string
		mode       string
		want       string
		retryable  bool
		toolCalls  int32
	}{
		{"initialize transport", "initialize", "disconnect", ActionOutcomeNotStarted, true, 0},
		{"initialize malformed", "initialize", "malformed", ActionOutcomeNotStarted, false, 0},
		{"initialize redirect", "initialize", "redirect", ActionOutcomeNotStarted, false, 0},
		{"initialized failure", "notifications/initialized", "http500", ActionOutcomeNotStarted, true, 0},
		{"initialized short body", "notifications/initialized", "short", ActionOutcomeNotStarted, true, 0},
		{"initialized redirect", "notifications/initialized", "redirect", ActionOutcomeNotStarted, false, 0},
		{"guard after handshake", "tools/call", "guard", ActionOutcomeRejected, false, 0},
		{"tool disconnect", "tools/call", "disconnect", ActionOutcomeUnknown, false, 1},
		{"tool redirect", "tools/call", "redirect", ActionOutcomeUnknown, false, 1},
		{"tool read error", "tools/call", "short", ActionOutcomeUnknown, false, 1},
		{"tool malformed envelope", "tools/call", "malformed", ActionOutcomeUnknown, false, 1},
		{"tool mismatched id", "tools/call", "wrongid", ActionOutcomeUnknown, false, 1},
		{"tool malformed result", "tools/call", "invalidresult", ActionOutcomeUnknown, false, 1},
		{"tool RPC error", "tools/call", "rpcerror", ActionOutcomeUnknown, false, 1},
		{"tool isError", "tools/call", "iserror", ActionOutcomeRejected, false, 1},
		{"tool isError without content", "tools/call", "iserror-empty", ActionOutcomeRejected, false, 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			var tools, redirects atomic.Int32
			target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { redirects.Add(1) }))
			defer target.Close()
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var req mcpRPCRequest
				_ = json.NewDecoder(r.Body).Decode(&req)
				if req.Method == "tools/call" {
					tools.Add(1)
				}
				if req.Method == test.failMethod {
					switch test.mode {
					case "disconnect":
						conn, _, err := w.(http.Hijacker).Hijack()
						if err == nil {
							_ = conn.Close()
						}
					case "http500":
						w.WriteHeader(500)
						_, _ = io.WriteString(w, frozenTestSecret)
					case "redirect":
						http.Redirect(w, r, target.URL+"?secret="+frozenTestSecret, 307)
					case "malformed":
						_, _ = io.WriteString(w, frozenTestSecret)
					case "short":
						w.Header().Set("Content-Length", "200")
						_, _ = io.WriteString(w, "short")
					case "wrongid":
						frozenMCPReply(w, req.ID+1, `{"content":[]}`)
					case "invalidresult":
						frozenMCPReply(w, req.ID, `{}`)
					case "rpcerror":
						_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%d,"error":{"code":-32603,"message":"%s"}}`, req.ID, frozenTestSecret)
					case "iserror":
						frozenMCPReply(w, req.ID, `{"content":[{"type":"text","text":"`+frozenTestSecret+`"}],"isError":true}`)
					case "iserror-empty":
						frozenMCPReply(w, req.ID, `{"isError":true}`)
					}
					return
				}
				if req.Method == "initialize" {
					frozenMCPReply(w, req.ID, `{"protocolVersion":"`+mcpProtocolVersion+`"}`)
				} else {
					w.WriteHeader(202)
				}
			}))
			defer server.Close()
			exec := frozenTestExec(ActionBindingMCP)
			exec.Config.ToolName = "frozen-tool"
			exec.MCP = &actionMCPRuntime{URL: server.URL, Transport: "http-streamable"}
			if test.mode == "guard" {
				exec.BeforeDispatch = func(context.Context) error { return errors.New(frozenTestSecret) }
			}
			frozenAssertOutcome(t, frozenRun(t, &Engine{}, exec), test.want, test.retryable)
			require.Equal(t, test.toolCalls, tools.Load())
			require.Zero(t, redirects.Load())
		})
	}
}

func frozenRulesFixture(t *testing.T) (*Engine, *actionExecutionContext, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "rules.db")), &gorm.Config{Logger: gormlogger.Discard})
	require.NoError(t, err)
	pool, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = pool.Close() })
	require.NoError(t, db.Exec(`CREATE TABLE orders (id INTEGER PRIMARY KEY, status TEXT, budget NUMERIC, marker TEXT, locked TEXT CHECK (locked != 'forbidden'))`).Error)
	require.NoError(t, db.Exec(`INSERT INTO orders (id,status,budget,marker,locked) VALUES (1,'ready',10,'group','ok')`).Error)
	snapshot, err := json.Marshal([]SnapshotTable{{Schema: "main", Name: "orders", Columns: []dbinspector.ColumnSchema{
		{Name: "id", PrimaryKey: true}, {Name: "status"}, {Name: "budget"}, {Name: "marker"}, {Name: "locked"},
	}}})
	require.NoError(t, err)
	exec := frozenTestExec(ActionBindingRules)
	exec.Contract.Target.Schema = "main"
	exec.Contract.Action.TargetObjectID = "order-object"
	exec.Contract.Columns = []string{"id", "status", "budget", "marker", "locked"}
	exec.Contract.Attributes = []Attribute{{ID: "status-property", TenantID: frozenTestTenant, ObjectID: "order-object", Name: "状态", Type: AttrString, Bind: "source.orders.status"},
		{ID: "budget-property", TenantID: frozenTestTenant, ObjectID: "order-object", Type: AttrDecimal, Bind: "source.orders.budget"}}
	exec.Contract.Action.Conditions = types.JSON(`[{"propertyId":"status-property","op":"eq","value":"ready"}]`)
	exec.Contract.Params = types.JSON(`{"id":1,"status":"complete"}`)
	exec.Config = ActionBindingConfig{ConnectionID: "source-id", Table: "orders", Where: []RuleWhere{{Column: "id", Param: "id"}}, Effects: []RuleEffect{{Column: "status", Param: "status"}}}
	exec.Connection = &Connection{ID: "source-id", TenantID: frozenTestTenant, Name: "source", Kind: "db", DBType: "sqlite", Database: "main", StructureSnapshot: snapshot}
	e := &Engine{actionRulesOpen: func(conn *Connection) (*gorm.DB, func(), error) {
		require.Same(t, exec.Connection, conn)
		return db, func() {}, nil
	}}
	return e, exec, db
}

func frozenRuleStatus(t *testing.T, db *gorm.DB) string {
	t.Helper()
	var value string
	require.NoError(t, db.Raw("SELECT status FROM orders WHERE id=1").Scan(&value).Error)
	return value
}

func TestFrozenActionRulesSingleRowUsesFrozenMappingWithoutRepository(t *testing.T) {
	e, exec, db := frozenRulesFixture(t)
	exec.Contract.Action.BindingConfig = types.JSON(`{"table":"current_draft_table"}`)
	exec.Contract.Params = types.JSON(`{"id":1,"status":"value'; UPDATE orders SET status='oops' --"}`)
	out := frozenRun(t, e, exec)
	frozenAssertOutcome(t, out, ActionOutcomeSuccess, false)
	require.False(t, out.Result.Noop)
	require.Equal(t, "value'; UPDATE orders SET status='oops' --", frozenRuleStatus(t, db))
	require.NotContains(t, out.Result.Response, "value';")
}

func TestFrozenActionRulesZeroAndMultipleRowsRejected(t *testing.T) {
	for _, multiple := range []bool{false, true} {
		t.Run(fmt.Sprint(multiple), func(t *testing.T) {
			e, exec, db := frozenRulesFixture(t)
			if multiple {
				require.NoError(t, db.Exec(`INSERT INTO orders (id,status,budget,marker,locked) VALUES (2,'ready',10,'group','ok')`).Error)
				exec.Config.Where = []RuleWhere{{Column: "marker", Param: "marker"}}
				exec.Contract.Params = types.JSON(`{"marker":"group","status":"complete"}`)
			} else {
				exec.Contract.Params = types.JSON(`{"id":0,"status":"complete"}`)
			}
			frozenAssertOutcome(t, frozenRun(t, e, exec), ActionOutcomeRejected, false)
			require.Equal(t, "ready", frozenRuleStatus(t, db))
			var changed int64
			require.NoError(t, db.Raw(`SELECT count(*) FROM orders WHERE status != 'ready'`).Scan(&changed).Error)
			require.Zero(t, changed)
		})
	}
}

func TestFrozenActionRulesNoopIsSuccessfulWithoutUpdate(t *testing.T) {
	e, exec, db := frozenRulesFixture(t)
	exec.Contract.Params = types.JSON(`{"id":1,"status":"ready"}`)
	require.NoError(t, db.Exec(`CREATE TRIGGER forbid_update BEFORE UPDATE ON orders BEGIN SELECT RAISE(ABORT, 'must not update'); END`).Error)
	guardCalls := 0
	exec.BeforeDispatch = func(context.Context) error { guardCalls++; return nil }
	out := frozenRun(t, e, exec)
	frozenAssertOutcome(t, out, ActionOutcomeSuccess, false)
	require.True(t, out.Result.Noop)
	require.Equal(t, 1, guardCalls)
	require.Equal(t, "ready", frozenRuleStatus(t, db))
}

func TestFrozenActionRulesConditionsFailClosed(t *testing.T) {
	for _, test := range []struct {
		name   string
		mutate func(*actionExecutionContext, *gorm.DB)
	}{
		{"not met", func(e *actionExecutionContext, db *gorm.DB) {
			e.Contract.Action.Conditions = types.JSON(`[{"propertyId":"status-property","op":"eq","value":"other"}]`)
		}},
		{"malformed conditions", func(e *actionExecutionContext, db *gorm.DB) {
			e.Contract.Action.Conditions = types.JSON(`{"bad":true}`)
		}},
		{"missing property", func(e *actionExecutionContext, db *gorm.DB) {
			e.Contract.Action.Conditions = types.JSON(`[{"propertyId":"missing","op":"eq","value":"ready"}]`)
		}},
		{"unknown operator", func(e *actionExecutionContext, db *gorm.DB) {
			e.Contract.Action.Conditions = types.JSON(`[{"propertyId":"status-property","op":"contains","value":"ready"}]`)
		}},
		{"unbound attribute", func(e *actionExecutionContext, db *gorm.DB) { e.Contract.Attributes[0].Bind = "" }},
		{"foreign table mapping", func(e *actionExecutionContext, db *gorm.DB) { e.Contract.Attributes[0].Bind = "source.other.status" }},
		{"foreign connection mapping", func(e *actionExecutionContext, db *gorm.DB) { e.Contract.Attributes[0].Bind = "other.orders.status" }},
		{"foreign object mapping", func(e *actionExecutionContext, db *gorm.DB) { e.Contract.Attributes[0].ObjectID = "another-object" }},
		{"numeric invalid current", func(e *actionExecutionContext, db *gorm.DB) {
			e.Contract.Action.Conditions = types.JSON(`[{"propertyId":"status-property","op":"gt","value":"1"}]`)
		}},
		{"numeric invalid requirement", func(e *actionExecutionContext, db *gorm.DB) {
			e.Contract.Action.Conditions = types.JSON(`[{"propertyId":"budget-property","op":"gt","value":"5garbage"}]`)
		}},
		{"null not empty", func(e *actionExecutionContext, db *gorm.DB) {
			require.NoError(t, db.Exec(`UPDATE orders SET budget=NULL`).Error)
			e.Contract.Action.Conditions = types.JSON(`[{"propertyId":"budget-property","op":"notEmpty"}]`)
		}},
		{"condition never skipped", func(e *actionExecutionContext, db *gorm.DB) {
			e.Contract.Action.Conditions = types.JSON(`[{"propertyId":"status-property","op":"eq","value":"ready"},{"propertyId":"missing","op":"eq","value":"ready"}]`)
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			e, exec, db := frozenRulesFixture(t)
			test.mutate(exec, db)
			frozenAssertOutcome(t, frozenRun(t, e, exec), ActionOutcomeRejected, false)
			require.Equal(t, "ready", frozenRuleStatus(t, db))
		})
	}
}

func TestFrozenActionRulesNumericConditionsDoNotUseLexicalFallback(t *testing.T) {
	e, exec, db := frozenRulesFixture(t)
	exec.Contract.Action.Conditions = types.JSON(`[{"propertyId":"budget-property","op":"gt","value":"9.99"},{"propertyId":"budget-property","op":"eq","value":"10.00"}]`)
	frozenAssertOutcome(t, frozenRun(t, e, exec), ActionOutcomeSuccess, false)
	require.Equal(t, "complete", frozenRuleStatus(t, db))
}

func TestFrozenActionRulesStructureAndFrozenColumnDriftRejected(t *testing.T) {
	for _, test := range []struct {
		name   string
		mutate func(*actionExecutionContext)
	}{
		{"missing table", func(e *actionExecutionContext) { e.Connection.StructureSnapshot = types.JSON(`[]`) }},
		{"missing frozen schema", func(e *actionExecutionContext) { e.Contract.Target.Schema = "" }},
		{"invalid frozen schema", func(e *actionExecutionContext) { e.Contract.Target.Schema = "main; DROP TABLE orders" }},
		{"missing live schema", func(e *actionExecutionContext) {
			e.Connection.StructureSnapshot = types.JSON(strings.ReplaceAll(string(e.Connection.StructureSnapshot), `"main"`, `""`))
		}},
		{"changed live schema", func(e *actionExecutionContext) {
			e.Connection.StructureSnapshot = types.JSON(strings.ReplaceAll(string(e.Connection.StructureSnapshot), `"main"`, `"other"`))
		}},
		{"duplicate frozen namespace", func(e *actionExecutionContext) {
			var tables []SnapshotTable
			require.NoError(t, json.Unmarshal(e.Connection.StructureSnapshot, &tables))
			raw, err := json.Marshal(append(tables, tables[0]))
			require.NoError(t, err)
			e.Connection.StructureSnapshot = types.JSON(raw)
		}},
		{"missing live effect", func(e *actionExecutionContext) {
			e.Connection.StructureSnapshot = types.JSON(`[{"schema":"main","name":"orders","columns":[{"name":"id"}]}]`)
		}},
		{"missing frozen effect", func(e *actionExecutionContext) { e.Contract.Columns = []string{"id", "budget"} }},
		{"missing frozen where", func(e *actionExecutionContext) { e.Contract.Columns = []string{"status", "budget"} }},
		{"missing frozen condition", func(e *actionExecutionContext) {
			e.Contract.Columns = []string{"id", "status"}
			e.Contract.Action.Conditions = types.JSON(`[{"propertyId":"budget-property","op":"gt","value":"0"}]`)
		}},
		{"empty frozen columns", func(e *actionExecutionContext) { e.Contract.Columns = nil }},
		{"missing live condition", func(e *actionExecutionContext) {
			e.Connection.StructureSnapshot = types.JSON(`[{"schema":"main","name":"orders","columns":[{"name":"id"},{"name":"status"}]}]`)
			e.Contract.Action.Conditions = types.JSON(`[{"propertyId":"budget-property","op":"gt","value":"0"}]`)
		}},
		{"empty where", func(e *actionExecutionContext) { e.Config.Where = nil }},
		{"missing param", func(e *actionExecutionContext) { e.Contract.Params = types.JSON(`{"id":1}`) }},
		{"non scalar param", func(e *actionExecutionContext) { e.Contract.Params = types.JSON(`{"id":1,"status":["bad"]}`) }},
		{"injected table", func(e *actionExecutionContext) { e.Config.Table = "orders; DROP TABLE orders" }},
		{"ambiguous schemas", func(e *actionExecutionContext) {
			e.Connection.StructureSnapshot = types.JSON(`[{"schema":"a","name":"orders"},{"schema":"b","name":"orders"}]`)
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			e, exec, db := frozenRulesFixture(t)
			test.mutate(exec)
			opened := false
			e.actionRulesOpen = func(*Connection) (*gorm.DB, func(), error) { opened = true; return db, nil, nil }
			frozenAssertOutcome(t, frozenRun(t, e, exec), ActionOutcomeRejected, false)
			require.False(t, opened)
			require.Equal(t, "ready", frozenRuleStatus(t, db))
		})
	}
}

// These wrappers still execute against the scratch SQLite database, but inject
// failures exactly at transaction boundaries; no external DSN or sqlmock is used.
type frozenFaultPool struct {
	*sql.DB
	beginErr, readErr, writeErr, commitErr, rollbackErr error
	writeThenFail, commitThenFail                       bool
	begins, commits, rollbacks, writes                  int
	isolation                                           sql.IsolationLevel
	selectSQL                                           string
}

func (p *frozenFaultPool) BeginTx(ctx context.Context, opts *sql.TxOptions) (gorm.ConnPool, error) {
	p.begins++
	p.isolation = opts.Isolation
	if p.beginErr != nil {
		return nil, p.beginErr
	}
	tx, err := p.DB.BeginTx(ctx, opts)
	if err != nil {
		return nil, err
	}
	return &frozenFaultTx{Tx: tx, pool: p}, nil
}

type frozenFaultTx struct {
	*sql.Tx
	pool *frozenFaultPool
}

func (tx *frozenFaultTx) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	tx.pool.selectSQL = query
	if tx.pool.readErr != nil {
		return nil, tx.pool.readErr
	}
	return tx.Tx.QueryContext(ctx, query, args...)
}

func (tx *frozenFaultTx) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	tx.pool.writes++
	if tx.pool.writeErr != nil {
		if tx.pool.writeThenFail {
			if _, err := tx.Tx.ExecContext(ctx, query, args...); err != nil {
				return nil, err
			}
		}
		return nil, tx.pool.writeErr
	}
	return tx.Tx.ExecContext(ctx, query, args...)
}

func (tx *frozenFaultTx) Commit() error {
	tx.pool.commits++
	if tx.pool.commitErr != nil {
		if tx.pool.commitThenFail {
			_ = tx.Tx.Commit()
		} else {
			_ = tx.Tx.Rollback()
		}
		return tx.pool.commitErr
	}
	return tx.Tx.Commit()
}

func (tx *frozenFaultTx) Rollback() error {
	tx.pool.rollbacks++
	err := tx.Tx.Rollback()
	if tx.pool.rollbackErr != nil {
		return tx.pool.rollbackErr
	}
	return err
}

func frozenAttachFaults(t *testing.T, e *Engine, db *gorm.DB, pool *frozenFaultPool) {
	t.Helper()
	var err error
	pool.DB, err = db.DB()
	require.NoError(t, err)
	copyDB := db.Session(&gorm.Session{NewDB: true, Initialized: true})
	copyDB.ConnPool, copyDB.Statement.ConnPool = pool, pool
	e.actionRulesOpen = func(*Connection) (*gorm.DB, func(), error) { return copyDB, nil, nil }
}

func TestFrozenActionRulesTransactionFailureClassifications(t *testing.T) {
	busy := sqlite3.Error{Code: sqlite3.ErrBusy}
	for _, test := range []struct {
		name      string
		faults    frozenFaultPool
		want      string
		retry     bool
		changed   bool
		rollbacks int
	}{
		{"begin failure", frozenFaultPool{beginErr: busy}, ActionOutcomeNotStarted, true, false, 0},
		{"transient read failure", frozenFaultPool{readErr: busy}, ActionOutcomeRolledBack, true, false, 1},
		{"permanent read failure", frozenFaultPool{readErr: errors.New(frozenTestSecret)}, ActionOutcomeRolledBack, false, false, 1},
		{"write failure rolled back", frozenFaultPool{writeErr: busy, writeThenFail: true}, ActionOutcomeRolledBack, true, false, 1},
		{"permanent write failure", frozenFaultPool{writeErr: errors.New(frozenTestSecret)}, ActionOutcomeRolledBack, false, false, 1},
		{"rollback not confirmed", frozenFaultPool{writeErr: busy, writeThenFail: true, rollbackErr: errors.New(frozenTestSecret)}, ActionOutcomeUnknown, false, false, 1},
		{"commit uncertainty", frozenFaultPool{commitErr: errors.New(frozenTestSecret)}, ActionOutcomeUnknown, false, false, 0},
		{"commit applied acknowledgement lost", frozenFaultPool{commitErr: errors.New(frozenTestSecret), commitThenFail: true}, ActionOutcomeUnknown, false, true, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			e, exec, db := frozenRulesFixture(t)
			pool := test.faults
			frozenAttachFaults(t, e, db, &pool)
			frozenAssertOutcome(t, frozenRun(t, e, exec), test.want, test.retry)
			require.Equal(t, 1, pool.begins, "no automatic retries")
			require.Equal(t, sql.LevelSerializable, pool.isolation)
			require.Equal(t, test.rollbacks, pool.rollbacks)
			if test.changed {
				require.Equal(t, "complete", frozenRuleStatus(t, db))
			} else {
				require.Equal(t, "ready", frozenRuleStatus(t, db))
			}
			if pool.beginErr == nil {
				require.Contains(t, pool.selectSQL, "LIMIT 2")
				require.NotContains(t, pool.selectSQL, "FOR UPDATE", "SQLite uses its transaction locks")
			}
		})
	}
}

func TestFrozenActionRulesRealConstraintErrorRollsBackAllEffects(t *testing.T) {
	e, exec, db := frozenRulesFixture(t)
	exec.Config.Effects = append(exec.Config.Effects, RuleEffect{Column: "locked", Param: "locked"})
	exec.Contract.Params = types.JSON(`{"id":1,"status":"complete","locked":"forbidden"}`)
	frozenAssertOutcome(t, frozenRun(t, e, exec), ActionOutcomeRolledBack, false)
	require.Equal(t, "ready", frozenRuleStatus(t, db))
}

func TestFrozenActionRulesFinalGuardRunsInsideTransaction(t *testing.T) {
	e, exec, db := frozenRulesFixture(t)
	pool := &frozenFaultPool{}
	frozenAttachFaults(t, e, db, pool)
	exec.BeforeDispatch = func(context.Context) error {
		require.Equal(t, 1, pool.begins)
		require.Contains(t, pool.selectSQL, "SELECT")
		require.Zero(t, pool.writes)
		require.Zero(t, pool.commits)
		return errors.New(frozenTestSecret)
	}
	frozenAssertOutcome(t, frozenRun(t, e, exec), ActionOutcomeRejected, false)
	require.Equal(t, 1, pool.rollbacks)
	require.Zero(t, pool.writes)
	require.Equal(t, "ready", frozenRuleStatus(t, db))
}

func TestFrozenActionRulesNumericNoopDoesNotSkipTextChanges(t *testing.T) {
	e, exec, db := frozenRulesFixture(t)
	require.NoError(t, db.Exec(`UPDATE orders SET status='01'`).Error)
	exec.Contract.Action.Conditions = nil
	exec.Contract.Params = types.JSON(`{"id":1,"status":1}`)
	out := frozenRun(t, e, exec)
	frozenAssertOutcome(t, out, ActionOutcomeSuccess, false)
	require.False(t, out.Result.Noop)
	require.Equal(t, "1", frozenRuleStatus(t, db))

	exec.Config.Effects = []RuleEffect{{Column: "budget", Param: "budget"}}
	exec.Contract.Params = types.JSON(`{"id":1,"budget":"10.00"}`)
	out = frozenRun(t, e, exec)
	frozenAssertOutcome(t, out, ActionOutcomeSuccess, false)
	require.True(t, out.Result.Noop)
}

func TestFrozenActionRulesOnlyUsesFrozenNamespace(t *testing.T) {
	for _, schema := range []string{"main", "other"} {
		for _, scenario := range []string{"update", "noop", "condition rejected", "multiple rows"} {
			t.Run(schema+"/"+scenario, func(t *testing.T) {
				e, exec, db := frozenRulesFixture(t)
				pool, err := db.DB()
				require.NoError(t, err)
				pool.SetMaxOpenConns(1) // SQLite ATTACH namespaces belong to a connection.
				require.NoError(t, db.Exec(`ATTACH DATABASE ':memory:' AS other`).Error)
				require.NoError(t, db.Exec(`CREATE TABLE other.orders AS SELECT * FROM main.orders`).Error)
				exec.Contract.Target.Schema = schema
				otherSchema := map[string]string{"main": "other", "other": "main"}[schema]
				// Both namespaces expose the identical table and column names; the
				// default connection database intentionally remains main.
				var tables []SnapshotTable
				require.NoError(t, json.Unmarshal(exec.Connection.StructureSnapshot, &tables))
				otherTable := tables[0]
				otherTable.Schema = "other"
				raw, err := json.Marshal(append(tables, otherTable))
				require.NoError(t, err)
				exec.Connection.StructureSnapshot = types.JSON(raw)
				want, finalStatus, otherStatus := ActionOutcomeSuccess, "complete", "sentinel"
				require.NoError(t, db.Exec("UPDATE "+otherSchema+".orders SET status = ?", otherStatus).Error)
				switch scenario {
				case "noop":
					finalStatus = "ready"
					exec.Contract.Params = types.JSON(`{"id":1,"status":"ready"}`)
				case "condition rejected":
					want, finalStatus, otherStatus = ActionOutcomeRejected, "blocked", "ready"
					require.NoError(t, db.Exec("UPDATE "+schema+".orders SET status = ?", finalStatus).Error)
					require.NoError(t, db.Exec("UPDATE "+otherSchema+".orders SET status = ?", otherStatus).Error)
				case "multiple rows":
					want, finalStatus = ActionOutcomeRejected, "ready"
					require.NoError(t, db.Exec("INSERT INTO "+schema+".orders (id,status,budget,marker,locked) VALUES (2,'ready',10,'group','ok')").Error)
					exec.Config.Where = []RuleWhere{{Column: "marker", Param: "marker"}}
					exec.Contract.Params = types.JSON(`{"marker":"group","status":"complete"}`)
				}
				out := frozenRun(t, e, exec)
				frozenAssertOutcome(t, out, want, false)
				require.Equal(t, scenario == "noop", out.Result.Noop)
				var got string
				require.NoError(t, db.Raw("SELECT status FROM "+schema+".orders WHERE id=1").Scan(&got).Error)
				require.Equal(t, finalStatus, got)
				require.NoError(t, db.Raw("SELECT status FROM "+otherSchema+".orders WHERE id=1").Scan(&got).Error)
				require.Equal(t, otherStatus, got, "same-named table outside the frozen namespace must stay untouched")
			})
		}
	}
}

func TestFrozenActionRulesLiveSnapshotCannotRetargetSchema(t *testing.T) {
	e, exec, db := frozenRulesFixture(t)
	pool, err := db.DB()
	require.NoError(t, err)
	pool.SetMaxOpenConns(1)
	require.NoError(t, db.Exec(`ATTACH DATABASE ':memory:' AS other`).Error)
	require.NoError(t, db.Exec(`CREATE TABLE other.orders AS SELECT * FROM main.orders`).Error)
	exec.Connection.StructureSnapshot = types.JSON(strings.ReplaceAll(string(exec.Connection.StructureSnapshot), `"main"`, `"other"`))
	frozenAssertOutcome(t, frozenRun(t, e, exec), ActionOutcomeRejected, false)
	require.Equal(t, "ready", frozenRuleStatus(t, db))
	var otherStatus string
	require.NoError(t, db.Raw(`SELECT status FROM other.orders WHERE id=1`).Scan(&otherStatus).Error)
	require.Equal(t, "ready", otherStatus)
}

func TestFrozenActionRulesDatabaseOpenFailureIsSafe(t *testing.T) {
	e, exec, _ := frozenRulesFixture(t)
	closed := 0
	e.actionRulesOpen = func(*Connection) (*gorm.DB, func(), error) {
		return nil, func() { closed++ }, fmt.Errorf("%s: %w", frozenTestSecret, driver.ErrBadConn)
	}
	frozenAssertOutcome(t, frozenRun(t, e, exec), ActionOutcomeNotStarted, true)
	require.Equal(t, 1, closed)
}
