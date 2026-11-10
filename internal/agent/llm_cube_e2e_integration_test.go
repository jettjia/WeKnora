//go:build disposable_db

package agent_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/agent"
	agenttools "github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/ontology"
	"github.com/Tencent/WeKnora/internal/ontology/dbinspector"
	"github.com/Tencent/WeKnora/internal/testutil/disposablecube"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/utils"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

const e2eTenant = uint64(99001)

// End-to-end business answering with nothing synthetic in the data path:
// a real chat-completions model drives the real Agent loop through the real
// kg_* published tools into real governed Cube over real MySQL.
//
// The model endpoint follows the repository's existing live-model convention:
//
//	WEKNORA_E2E_BASE_URL (or OPENAI_BASE_URL)
//	WEKNORA_E2E_API_KEY  (or OPENAI_API_KEY)
//	WEKNORA_E2E_MODEL
//
// Missing configuration fails the test instead of skipping: a skipped gate is
// exactly what left this chain unproven.
//
//	go test -tags disposable_db ./internal/agent -run '^TestDisposableLLMAgentCubeTop5$' -count=1 -v
func TestDisposableLLMAgentCubeTop5(t *testing.T) {
	baseURL := firstNonEmptyEnv("WEKNORA_E2E_BASE_URL", "OPENAI_BASE_URL")
	modelName := firstNonEmptyEnv("WEKNORA_E2E_MODEL", "WEKNORA_MEMORY_EVAL_MODEL")
	if baseURL == "" || modelName == "" {
		t.Fatal("real model end-to-end requires WEKNORA_E2E_BASE_URL (or OPENAI_BASE_URL) and WEKNORA_E2E_MODEL; " +
			"see docs/superpowers/specs/2026-11-10-llm-cube-e2e.md — this gate is deliberately not skippable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Minute)
	defer cancel()

	_, here, _, ok := runtime.Caller(0)
	require.True(t, ok)
	files := map[string][]byte{}
	for _, name := range []string{"cube.js", "runtime.js", "runtime-ontology.js"} {
		data, err := os.ReadFile(filepath.Join(filepath.Dir(here), "../../deploy/cube", name))
		require.NoError(t, err)
		files[name] = data
	}

	var eng *ontology.Engine
	var setupValues disposablecube.GovernedSetup
	fixture := disposablecube.StartGoverned(t, files, func(setup disposablecube.GovernedSetup) http.Handler {
		setupValues = setup
		db, err := setup.Admin(ctx)
		require.NoError(t, err)
		defer db.Close()
		for _, statement := range salesSourceSQL {
			if _, err := db.ExecContext(ctx, statement); err != nil {
				t.Fatal("owned sales source setup failed (details withheld)")
			}
		}
		eng = newE2EEngine(t, setup)
		router := gin.New()
		router.POST("/internal/ontology/cube/admit", eng.CubeAdmission)
		return router
	})
	require.NoError(t, fixture.VerifyReaderReadOnly(ctx))
	require.NoError(t, fixture.WaitReady(ctx))
	client, err := fixture.Client(ctx)
	require.NoError(t, err)

	// Wire the in-test Cube client into the runtime and publish for real.
	require.NoError(t, eng.SetGovernedCubeLoader(client))
	ids := seedE2EBusinessModel(t, ctx, eng, setupValues)
	view := publishE2E(t, ctx, eng)

	previous := ontology.Default()
	ontology.SetDefault(eng)
	t.Cleanup(func() { ontology.SetDefault(previous) })

	runCtx := context.WithValue(ctx, types.TenantIDContextKey, e2eTenant)
	runCtx = context.WithValue(runCtx, types.UserIDContextKey, "reader")
	published := agenttools.NewKgPublishedTools(runCtx, e2eTenant, []string{ids.domain},
		&types.AgentPublishedModel{State: types.AgentPublishedReady, VersionID: view.VersionID(), VersionName: view.VersionName()})
	require.True(t, published.Available(), "the published view must load for this run")

	registry := agenttools.NewToolRegistry()
	for _, name := range []string{agenttools.ToolKgCatalog, agenttools.ToolKgSearch, agenttools.ToolKgQuery} {
		tool := published.Tool(name)
		require.NotNil(t, tool, "missing tool %s", name)
		registry.RegisterTool(tool)
	}

	// Use the same provider resolution the product uses, so vendor-specific
	// authentication (MiniMax sends X-Api-Key, some vendors a different scheme)
	// is handled by the existing provider definitions rather than by this test.
	// WEKNORA_E2E_PROVIDER selects it; empty keeps the generic compatible path.
	chatModel, err := chat.NewChat(&chat.ChatConfig{
		Source:    types.ModelSourceRemote,
		ModelName: modelName,
		BaseURL:   baseURL,
		APIKey:    firstNonEmptyEnv("WEKNORA_E2E_API_KEY", "OPENAI_API_KEY"),
		Provider:  firstNonEmptyEnv("WEKNORA_E2E_PROVIDER"),
	}, nil)
	require.NoError(t, err)
	engine := agent.NewAgentEngine(
		&types.AgentConfig{MaxIterations: 12, Temperature: 0},
		chatModel, registry, event.NewEventBus(), nil, nil, "e2e-session", "",
	)
	require.NotNil(t, engine)

	question := "用业务问数统计 2026 年 10 月已完成订单的销售额 Top5，按客户分组，给出客户名称、销售额和订单数。"
	state, err := engine.Execute(runCtx, "e2e-session", "e2e-message", question, nil)
	require.NoError(t, err)
	require.NotNil(t, state)
	t.Logf("final answer:\n%s", state.FinalAnswer)

	cubeQueries := 0
	for _, step := range state.RoundSteps {
		for _, call := range step.ToolCalls {
			if call.Name == agenttools.ToolKgQuery && call.Result != nil && call.Result.Success {
				cubeQueries++
			}
		}
	}
	require.Positive(t, cubeQueries, "the agent must call kg_query successfully against real Cube")

	for _, want := range []string{"1000.10", "800.20", "500.50", "300.00"} {
		require.Contains(t, state.FinalAnswer, want, "the answer must contain real source value %q", want)
	}
	for _, forbidden := range []string{"SELECT", "90000.0", "orgB"} {
		require.NotContains(t, state.FinalAnswer, forbidden, "answer must not leak %q", forbidden)
	}
}

var salesSourceSQL = []string{
	`CREATE TABLE customers(id VARCHAR(16) PRIMARY KEY,name VARCHAR(64) NOT NULL,org VARCHAR(16) NOT NULL)`,
	`CREATE TABLE orders(id BIGINT PRIMARY KEY,customer_id VARCHAR(16) NOT NULL,org VARCHAR(16) NOT NULL,amount DECIMAL(18,2) NOT NULL,ordered_at DATETIME(3) NOT NULL,status VARCHAR(16) NOT NULL,is_deleted INT NOT NULL)`,
	`INSERT INTO customers VALUES ('A01','Shared','orgA'),('A02','Shared','orgA'),('A03','Charlie','orgA'),('A04','Delta','orgA'),('A05','Echo','orgA'),('A06','Foxtrot','orgA'),('B01','Shared','orgB')`,
	`INSERT INTO orders VALUES
(1,'A01','orgA',600.05,'2026-10-01 00:00:00.000','completed',0),
(2,'A01','orgA',400.05,'2026-10-31 23:59:59.999','completed',0),
(3,'A02','orgA',1000.10,'2026-10-15 12:00:00.000','completed',0),
(4,'A03','orgA',800.20,'2026-10-12 12:00:00.000','completed',0),
(5,'A04','orgA',500.50,'2026-10-20 12:00:00.000','completed',0),
(6,'A05','orgA',300.00,'2026-10-22 12:00:00.000','completed',0),
(7,'A06','orgA',300.00,'2026-10-23 12:00:00.000','completed',0),
(13,'B01','orgB',90000.06,'2026-10-05 00:00:00.000','completed',0)`,
}

func newE2EEngine(t *testing.T, setup disposablecube.GovernedSetup) *ontology.Engine {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "e2e.db")), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(ontology.ModuleModels()...))
	// The authoring path resolves the caller's real identity, exactly like
	// production; these two minimal identity rows are not mocked away.
	require.NoError(t, db.Exec(`CREATE TABLE users (id TEXT PRIMARY KEY, is_active INTEGER, is_system_admin INTEGER, deleted_at DATETIME)`).Error)
	require.NoError(t, db.Exec(`CREATE TABLE tenant_members (tenant_id INTEGER, user_id TEXT, role TEXT, status TEXT, deleted_at DATETIME)`).Error)
	require.NoError(t, db.Exec(`INSERT INTO users VALUES ('owner',1,1,NULL)`).Error)
	require.NoError(t, db.Exec(`INSERT INTO users VALUES ('reader',1,0,NULL)`).Error)
	require.NoError(t, db.Exec(`INSERT INTO tenant_members VALUES (?, 'owner', 'owner', 'active', NULL)`, e2eTenant).Error)
	require.NoError(t, db.Exec(`INSERT INTO tenant_members VALUES (?, 'reader', 'viewer', 'active', NULL)`, e2eTenant).Error)
	eng, err := ontology.NewEngine(ontology.Config{
		Enabled: true, SecretKey: strings.Repeat("ab", 32),
		Cube: ontology.CubeConfig{
			Enabled: true, URL: "http://127.0.0.1:1/cubejs-api/v1",
			Secret: setup.Secret, AdmissionKey: setup.AdmissionKey,
		},
	}, db)
	require.NoError(t, err)
	return eng
}

// seedE2EBusinessModel authors the same monthly-sales model the acceptance
// dataset uses, through the real editor API and a real structure refresh.
type e2eIDs struct {
	domain, order, customer                             string
	sales, count                                        string
	customerID, customerName, placed, status, isDeleted string
}

func seedE2EBusinessModel(t *testing.T, ctx context.Context, eng *ontology.Engine, setup disposablecube.GovernedSetup) e2eIDs {
	t.Helper()
	domain, err := eng.CreateDomain(ctx, e2eTenant, "owner", &ontology.Domain{Name: "E2E 销售域", Status: ontology.StatusActive})
	require.NoError(t, err)
	customer, err := eng.CreateObject(ctx, e2eTenant, "owner", &ontology.Object{DomainID: domain.ID, Name: "客户"})
	require.NoError(t, err)
	order, err := eng.CreateObject(ctx, e2eTenant, "owner", &ontology.Object{DomainID: domain.ID, Name: "订单"})
	require.NoError(t, err)
	// The connection points at the fixture's MySQL through the owned bridge
	// hostname, which only the containers resolve. Structure comes from the
	// known DDL instead of a host-side refresh; Cube still reads the real table
	// through that hostname from inside the network.
	conn, err := eng.CreateConnection(ctx, e2eTenant, "owner", &ontology.ConnectionInput{
		Name: "sales", Kind: ontology.ConnKindDB, DBType: "mysql",
		Host: setup.NetworkHost, Port: setup.Port, Database: setup.Database,
		Username: setup.Username, Password: setup.Password,
	})
	require.NoError(t, err)
	snapshot, err := json.Marshal([]ontology.SnapshotTable{
		{Schema: setup.Database, Name: "customers", Columns: []dbinspector.ColumnSchema{{Name: "id", PrimaryKey: true}, {Name: "name"}, {Name: "org"}}},
		{Schema: setup.Database, Name: "orders", Columns: []dbinspector.ColumnSchema{{Name: "id", PrimaryKey: true}, {Name: "customer_id"}, {Name: "org"}, {Name: "amount"}, {Name: "ordered_at"}, {Name: "status"}, {Name: "is_deleted"}}},
	})
	require.NoError(t, err)
	require.NoError(t, eng.Repo().DB().Model(&ontology.Connection{}).
		Where("id = ?", conn.ID).Updates(map[string]any{"structure_snapshot": snapshot, "status": ontology.ConnOK}).Error)

	attrs := map[string]*ontology.Attribute{}
	for _, field := range []struct {
		key, table, column, typ string
		object                  *ontology.Object
	}{
		{"customerID", "customers", "id", ontology.AttrString, customer},
		{"customerName", "customers", "name", ontology.AttrString, customer},
		{"customerOrg", "customers", "org", ontology.AttrString, customer},
		{"orderID", "orders", "id", ontology.AttrInteger, order},
		{"orderCustomerID", "orders", "customer_id", ontology.AttrString, order},
		{"orderOrg", "orders", "org", ontology.AttrString, order},
		{"amount", "orders", "amount", ontology.AttrDecimal, order},
		{"orderedAt", "orders", "ordered_at", ontology.AttrDate, order},
		{"status", "orders", "status", ontology.AttrString, order},
		{"isDeleted", "orders", "is_deleted", ontology.AttrInteger, order},
	} {
		attrs[field.key], err = eng.CreateAttribute(ctx, e2eTenant, "owner", &ontology.Attribute{
			ObjectID: field.object.ID, Name: field.key, Type: field.typ,
			Bind: "sales." + field.table + "." + field.column,
		})
		require.NoError(t, err)
	}
	total, err := eng.CreateMetric(ctx, e2eTenant, "owner", &ontology.Metric{ObjectID: order.ID, Name: "Sales", Expr: "display only"})
	require.NoError(t, err)
	count, err := eng.CreateMetric(ctx, e2eTenant, "owner", &ontology.Metric{ObjectID: order.ID, Name: "Order count", Expr: "display only"})
	require.NoError(t, err)
	placed, err := eng.CreateRelation(ctx, e2eTenant, "owner", &ontology.Relation{
		DomainID: domain.ID, Name: "订单客户", FromObjectID: order.ID, ToObjectID: customer.ID,
		Cardinality: "N:1", ViaType: ontology.ViaForeignKey, ViaNote: "orders.customer_id → customers.id",
	})
	require.NoError(t, err)
	_, err = eng.SaveCubeObjectMapping(ctx, e2eTenant, "owner", customer.ID, ontology.CubeObjectMappingDefinition{
		PrimaryKeyAttributeIDs: []string{attrs["customerID"].ID},
	})
	require.NoError(t, err)
	_, err = eng.SaveCubeObjectMapping(ctx, e2eTenant, "owner", order.ID, ontology.CubeObjectMappingDefinition{
		PrimaryKeyAttributeIDs: []string{attrs["orderID"].ID},
		Metrics: []ontology.CubeMetricMapping{
			{MetricID: total.ID, Aggregation: "sum", AttributeID: attrs["amount"].ID},
			{MetricID: count.ID, Aggregation: "count"},
		},
		Joins: []ontology.CubeJoinMapping{{
			RelationID: placed.ID, ToObjectID: customer.ID,
			FromAttributeID: attrs["orderCustomerID"].ID, ToAttributeID: attrs["customerID"].ID,
			Relationship: "many_to_one",
		}},
	})
	require.NoError(t, err)
	_, err = eng.CreateGrant(ctx, e2eTenant, "owner", &ontology.Grant{
		DomainID: domain.ID, SubjectType: ontology.SubjectUser, SubjectID: "reader", Role: ontology.GrantViewer,
	})
	require.NoError(t, err)
	_, err = eng.SaveCubeReadPolicy(ctx, e2eTenant, "owner", order.ID, "reader", ontology.CubePolicyDefinition{
		Format: 1,
		AttributeIDs: []string{attrs["orderID"].ID, attrs["orderCustomerID"].ID, attrs["orderOrg"].ID,
			attrs["amount"].ID, attrs["orderedAt"].ID, attrs["status"].ID, attrs["isDeleted"].ID},
		MetricIDs: []string{total.ID, count.ID}, AllowAll: true, Filters: []ontology.CubeRowFilter{},
	})
	require.NoError(t, err)
	_, err = eng.SaveCubeReadPolicy(ctx, e2eTenant, "owner", customer.ID, "reader", ontology.CubePolicyDefinition{
		Format:       1,
		AttributeIDs: []string{attrs["customerID"].ID, attrs["customerName"].ID, attrs["customerOrg"].ID},
		AllowAll:     true, Filters: []ontology.CubeRowFilter{},
	})
	require.NoError(t, err)
	return e2eIDs{
		domain: domain.ID, order: order.ID, customer: customer.ID,
		sales: total.ID, count: count.ID,
		customerID: attrs["customerID"].ID, customerName: attrs["customerName"].ID,
		placed: placed.ID, status: attrs["status"].ID, isDeleted: attrs["isDeleted"].ID,
	}
}

func publishE2E(t *testing.T, ctx context.Context, eng *ontology.Engine) *ontology.PublishedReadView {
	t.Helper()
	result, err := eng.Publish(ctx, e2eTenant, "owner", "e2e llm+cube acceptance")
	require.NoError(t, err)
	require.True(t, result.Published, "publish blockers: %v", result.Blockers)
	view, err := eng.LoadPublishedReadView(ctx, e2eTenant, "")
	require.NoError(t, err)
	return view
}

func firstNonEmptyEnv(keys ...string) string {
	for _, key := range keys {
		if value := strings.TrimSpace(os.Getenv(key)); value != "" {
			return value
		}
	}
	return ""
}

var _ = dbinspector.ColumnSchema{}
var _ = types.ToolResult{}

// Wiring self-check for the real-model gate above.
//
// This test drives the SAME real path — real Agent loop, real kg_* published
// tools, real governed Cube, real MySQL — but replaces only the model protocol
// with a local scripted SSE endpoint. It exists so the plumbing can be verified
// without a model account, and it explicitly does NOT count as the real-model
// acceptance: the scripted replies are not a model's reasoning. The gate itself
// is TestDisposableLLMAgentCubeTop5, which refuses to run without an endpoint.
func TestDisposableScriptedModelAgentCubeWiring(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
	defer cancel()
	_, here, _, ok := runtime.Caller(0)
	require.True(t, ok)
	files := map[string][]byte{}
	for _, name := range []string{"cube.js", "runtime.js", "runtime-ontology.js"} {
		data, err := os.ReadFile(filepath.Join(filepath.Dir(here), "../../deploy/cube", name))
		require.NoError(t, err)
		files[name] = data
	}

	var eng *ontology.Engine
	var setupValues disposablecube.GovernedSetup
	fixture := disposablecube.StartGoverned(t, files, func(setup disposablecube.GovernedSetup) http.Handler {
		setupValues = setup
		db, err := setup.Admin(ctx)
		require.NoError(t, err)
		defer db.Close()
		for _, statement := range salesSourceSQL {
			if _, err := db.ExecContext(ctx, statement); err != nil {
				t.Fatal("owned sales source setup failed (details withheld)")
			}
		}
		eng = newE2EEngine(t, setup)
		router := gin.New()
		router.POST("/internal/ontology/cube/admit", eng.CubeAdmission)
		return router
	})
	require.NoError(t, fixture.VerifyReaderReadOnly(ctx))
	require.NoError(t, fixture.WaitReady(ctx))
	client, err := fixture.Client(ctx)
	require.NoError(t, err)
	require.NoError(t, eng.SetGovernedCubeLoader(client))

	ids := seedE2EBusinessModel(t, ctx, eng, setupValues)
	view := publishE2E(t, ctx, eng)
	previous := ontology.Default()
	ontology.SetDefault(eng)
	t.Cleanup(func() { ontology.SetDefault(previous) })

	runCtx := context.WithValue(ctx, types.TenantIDContextKey, e2eTenant)
	runCtx = context.WithValue(runCtx, types.UserIDContextKey, "reader")
	published := agenttools.NewKgPublishedTools(runCtx, e2eTenant, []string{ids.domain},
		&types.AgentPublishedModel{State: types.AgentPublishedReady, VersionID: view.VersionID(), VersionName: view.VersionName()})
	require.True(t, published.Available())
	registry := agenttools.NewToolRegistry()
	for _, name := range []string{agenttools.ToolKgSearch, agenttools.ToolKgQuery} {
		registry.RegisterTool(published.Tool(name))
	}

	queryArgs, err := json.Marshal(map[string]any{
		"kind":        "aggregate",
		"objectId":    ids.order,
		"metricIds":   []string{ids.sales, ids.count},
		"groupByIds":  []string{ids.customerID, ids.customerName},
		"relationIds": []string{ids.placed},
		"filters": []map[string]any{
			{"attributeId": ids.status, "operator": "equals", "values": []string{"completed"}},
			{"attributeId": ids.isDeleted, "operator": "equals", "values": []string{"0"}},
		},
		"limit": 5,
	})
	require.NoError(t, err)
	searchArgs, err := json.Marshal(map[string]any{"query": "订单"})
	require.NoError(t, err)
	script := &scriptedModel{steps: []scriptedStep{
		{call: scriptedCall{name: agenttools.ToolKgSearch, arguments: string(searchArgs)}},
		{call: scriptedCall{name: agenttools.ToolKgQuery, arguments: string(queryArgs)}},
		{answer: "按 2026-10 已完成订单统计：A02 Shared 1000.10（1 单）；A01 Shared 1000.10（2 单）；A03 Charlie 800.20（1 单）。"},
	}}

	// The product's endpoint guard rejects loopback and private targets, which is
	// correct in production. Use its documented private-deployment escape hatch
	// for this scripted endpoint instead of weakening the guard in code.
	t.Setenv("SSRF_WHITELIST", "127.0.0.1")
	t.Setenv("SSRF_WHITELIST_EXTRA", "")
	utils.ResetSSRFWhitelistForTest()
	t.Cleanup(utils.ResetSSRFWhitelistForTest)
	server := httptest.NewServer(script)
	t.Cleanup(server.Close)

	chatModel, err := chat.NewChat(&chat.ChatConfig{
		Source: types.ModelSourceRemote, ModelName: "scripted", BaseURL: server.URL, APIKey: "unused",
	}, nil)
	require.NoError(t, err)
	engine := agent.NewAgentEngine(&types.AgentConfig{MaxIterations: 8, Temperature: 0},
		chatModel, registry, event.NewEventBus(), nil, nil, "wiring-session", "")
	require.NotNil(t, engine)

	state, err := engine.Execute(runCtx, "wiring-session", "wiring-message", "统计 Top5", nil)
	require.NoError(t, err)
	require.NotNil(t, state)
	t.Logf("wiring answer:\n%s", state.FinalAnswer)

	var results []*types.ToolResult
	for _, step := range state.RoundSteps {
		for _, call := range step.ToolCalls {
			if call.Name == agenttools.ToolKgQuery {
				results = append(results, call.Result)
			}
		}
	}
	require.Len(t, results, 1, "kg_query must run exactly once")
	require.True(t, results[0].Success, "real governed Cube query must succeed: %s", results[0].Error)
	// The tool result carries the structured rows; assert on the decoded value
	// rather than on one particular JSON quoting level.
	encoded, err := json.Marshal(results[0].Data)
	require.NoError(t, err)
	var outer struct {
		JSON string `json:"json"`
	}
	require.NoError(t, json.Unmarshal(encoded, &outer))
	var payload struct {
		Source   string `json:"source"`
		Metadata struct {
			Executor string `json:"executor"`
		} `json:"metadata"`
		Rows []map[string]any `json:"rows"`
	}
	require.NoError(t, json.Unmarshal([]byte(outer.JSON), &payload))
	require.Equal(t, "cube", payload.Source)
	require.Equal(t, "cube", payload.Metadata.Executor, "execution must be governed Cube")
	require.NotEmpty(t, payload.Rows)
	values := map[string]bool{}
	for _, row := range payload.Rows {
		for _, value := range row {
			values[fmt.Sprint(value)] = true
		}
	}
	for _, want := range []string{"1000.10", "800.20", "500.50", "300.00", "Shared", "Charlie"} {
		require.True(t, values[want], "real Cube value %q must reach the agent; got %v", want, values)
	}
}

type scriptedCall struct{ name, arguments string }
type scriptedStep struct {
	call   scriptedCall
	answer string
}

// scriptedModel is a minimal OpenAI chat-completions SSE server. It is a
// transport stand-in only: it never reasons, so anything it "proves" is about
// the harness and the data path, never about model behaviour.
type scriptedModel struct {
	mu    sync.Mutex
	steps []scriptedStep
	next  int
}

func (s *scriptedModel) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	step := s.steps[min(s.next, len(s.steps)-1)]
	s.next++
	s.mu.Unlock()
	w.Header().Set("Content-Type", "text/event-stream")
	w.WriteHeader(http.StatusOK)
	flusher, _ := w.(http.Flusher)
	emit := func(payload any) {
		raw, _ := json.Marshal(payload)
		_, _ = fmt.Fprintf(w, "data: %s\n\n", raw)
		if flusher != nil {
			flusher.Flush()
		}
	}
	base := map[string]any{"id": "chatcmpl-scripted", "object": "chat.completion.chunk", "created": 0, "model": "scripted"}
	withDelta := func(delta map[string]any, finish string) {
		chunk := map[string]any{"choices": []any{map[string]any{"index": 0, "delta": delta}}}
		if finish != "" {
			chunk["choices"] = []any{map[string]any{"index": 0, "delta": delta, "finish_reason": finish}}
		}
		for k, v := range base {
			chunk[k] = v
		}
		emit(chunk)
	}
	if step.call.name != "" {
		withDelta(map[string]any{"tool_calls": []any{map[string]any{
			"index": 0, "id": "call_1", "type": "function",
			"function": map[string]any{"name": step.call.name, "arguments": step.call.arguments},
		}}}, "")
		withDelta(map[string]any{}, "tool_calls")
	} else {
		withDelta(map[string]any{"content": step.answer}, "")
		withDelta(map[string]any{}, "stop")
	}
	_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
	if flusher != nil {
		flusher.Flush()
	}
}
