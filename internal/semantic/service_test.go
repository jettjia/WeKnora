package semantic

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// fakeCube serves /v1/meta responses for the publish compile-verification
// poll. The measure count per model is mutable so a test can simulate the
// schema changing between publishes. loadRows serves /v1/load for
// precondition-evaluation tests.
type fakeCube struct {
	mu       sync.Mutex
	measures map[string]int
	loadRows []map[string]interface{}
	srv      *httptest.Server
}

func newFakeCube(t *testing.T) *fakeCube {
	t.Helper()
	f := &fakeCube{measures: map[string]int{}}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/load") {
			f.mu.Lock()
			rows := f.loadRows
			f.mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"data": rows})
			return
		}
		if !strings.HasSuffix(r.URL.Path, "/meta") {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		cubes := make([]map[string]interface{}, 0, len(f.measures))
		for name, n := range f.measures {
			ms := make([]map[string]interface{}, 0, n)
			for i := 0; i < n; i++ {
				ms = append(ms, map[string]interface{}{"name": fmt.Sprintf("m%d", i), "type": "number"})
			}
			cubes = append(cubes, map[string]interface{}{"name": name, "type": "cube", "measures": ms})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"cubes": cubes})
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeCube) setMeasures(name string, n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.measures[name] = n
}

// deleteModel simulates Cube no longer exposing an unpublished model.
func (f *fakeCube) deleteModel(name string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.measures, name)
}

func (f *fakeCube) setLoadRows(rows []map[string]interface{}) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.loadRows = rows
}

// newTestEngine builds an Engine over an in-memory sqlite database with a
// fake Cube server, exercising the real publish/rollback code paths.
func newTestEngine(t *testing.T) (*Engine, *fakeCube) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(
		&CubeConnection{}, &SemanticModel{}, &SemanticModelVersion{},
		&DataGroup{}, &DataGroupMember{}, &AuditLog{}, &SemanticModelShare{},
	))

	f := newFakeCube(t)
	dir := t.TempDir()
	e, err := NewEngine(Config{
		Enabled:         true,
		APIURL:          f.srv.URL + "/v1",
		APISecret:       "test-secret",
		ModelDir:        filepath.Join(dir, "model"),
		DatasourcesFile: filepath.Join(dir, "datasources.yaml"),
		PublishTimeout:  10 * time.Second,
		HTTPTimeout:     2 * time.Second,
		MaxPreviewRows:  10,
		AuditLimit:      100,
	}, db)
	require.NoError(t, err)
	return e, f
}

// newOfflineTestEngine builds the real engine without an httptest Cube server.
// Draft/update validation never calls Cube, so this keeps those tests runnable
// in restricted environments while still using the real DB and deployer paths.
func newOfflineTestEngine(t *testing.T) *Engine {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(
		&CubeConnection{}, &SemanticModel{}, &SemanticModelVersion{},
		&DataGroup{}, &DataGroupMember{}, &AuditLog{}, &SemanticModelShare{},
	))
	dir := t.TempDir()
	e, err := NewEngine(Config{
		Enabled:         true,
		APIURL:          "http://127.0.0.1:1/v1",
		APISecret:       "offline-test-secret",
		ModelDir:        filepath.Join(dir, "model"),
		DatasourcesFile: filepath.Join(dir, "datasources.yaml"),
		PublishTimeout:  time.Second,
		HTTPTimeout:     2 * time.Second,
		MaxPreviewRows:  10,
		AuditLimit:      100,
	}, db)
	require.NoError(t, err)
	return e
}

const testDraftYAML = `cubes:
  - name: orders
    title: Orders
    sql: SELECT * FROM public.orders
    data_source: some_other_tenant_db
    measures:
      - name: count
        type: count
    dimensions:
      - name: status
        sql: status
        type: string
`

const testDraftYAMLTwoMeasures = `cubes:
  - name: orders
    title: Orders
    sql: SELECT * FROM public.orders
    data_source: some_other_tenant_db
    measures:
      - name: count
        type: count
      - name: total
        sql: amount
        type: sum
    dimensions:
      - name: status
        sql: status
        type: string
`

// seedConnectionAndModel creates one connection and one model bound to it.
func seedConnectionAndModel(t *testing.T, e *Engine, tenant uint64, draftYAML string, groups []string, visibility string) *SemanticModel {
	t.Helper()
	ctx := context.Background()
	conn, err := e.CreateConnection(ctx, "u1", tenant, &ConnectionInput{
		Name: "sales_db", Title: "Sales DB", Type: "postgres",
		Host: "127.0.0.1", Port: 5432, Database: "sales", Username: "ro", Password: "pw",
	})
	require.NoError(t, err)
	m, err := e.CreateModel(ctx, "u1", tenant, &SaveModelInput{
		Name: "orders", Title: "Orders", ConnectionID: conn.ID,
		DraftYAML: draftYAML, AllowedGroups: groups, MemberVisibility: visibility,
	})
	require.NoError(t, err)
	return m
}

func TestPublishFullFlowForcesOverridesAndSnapshots(t *testing.T) {
	e, f := newTestEngine(t)
	ctx := context.Background()
	m := seedConnectionAndModel(t, e, 7, testDraftYAML, []string{"sales"}, "")

	f.setMeasures(CubeName(7, "orders"), 1)
	res, err := e.Publish(ctx, "u1", 7, m.ID, "first release")
	require.NoError(t, err)
	assert.Equal(t, 1, res.Version)
	assert.Equal(t, ModelStatusPublished, res.Status)

	// Publish re-reads the row; reload to observe persisted state.
	reloaded, err := e.GetModel(ctx, 7, m.ID)
	require.NoError(t, err)
	// data_source was force-overridden with the bound connection's namespaced
	// id (a contributor must not be able to point at another database).
	assert.Contains(t, reloaded.PublishedYAML, "data_source: t7_sales_db")
	assert.NotContains(t, reloaded.PublishedYAML, "some_other_tenant_db")
	// access_policy was injected with the default-deny rule.
	assert.Contains(t, reloaded.PublishedYAML, "access_policy")

	// The published file landed in the model directory's auto/ section.
	if _, err := os.Stat(filepath.Join(e.cfg.ModelDir, "auto", "t7_orders.yaml")); err != nil {
		t.Errorf("published model file missing: %v", err)
	}

	// A version snapshot was recorded.
	versions, err := e.ListVersions(ctx, 7, m.ID)
	require.NoError(t, err)
	require.Len(t, versions, 1)
	assert.Equal(t, 1, versions[0].Version)
	assert.Equal(t, "first release", versions[0].Note)
	assert.Equal(t, "u1", versions[0].PublishedBy)
}

func TestUnpublishWaitsUntilCubeStopsServing(t *testing.T) {
	e, f := newTestEngine(t)
	ctx := context.Background()
	m := seedConnectionAndModel(t, e, 7, testDraftYAML, nil, "")

	f.setMeasures(CubeName(7, "orders"), 1)
	_, err := e.Publish(ctx, "u1", 7, m.ID, "publish")
	require.NoError(t, err)

	// File removal alone is not enough; the old fake Cube continues to expose
	// the schema. Unpublish must fail closed rather than mark the DB draft.
	err = e.Unpublish(ctx, "u1", 7, m.ID)
	require.Error(t, err)
	// Any fail-closed error is acceptable here; the inner text depends on
	// whether the poll deadline or the wrapping context wins the race.
	assert.Contains(t, err.Error(), "unpublish not confirmed")

	reloaded, err := e.GetModel(ctx, 7, m.ID)
	require.NoError(t, err)
	assert.Equal(t, ModelStatusPublished, reloaded.Status)
	assert.NotEmpty(t, reloaded.PublishedYAML)

	f.deleteModel(CubeName(7, "orders"))
	require.NoError(t, e.Unpublish(ctx, "u1", 7, m.ID))
	reloaded, err = e.GetModel(ctx, 7, m.ID)
	require.NoError(t, err)
	assert.Equal(t, ModelStatusDraft, reloaded.Status)
	assert.Empty(t, reloaded.PublishedYAML)
	_, err = os.Stat(filepath.Join(e.cfg.ModelDir, "auto", "t7_orders.yaml"))
	assert.True(t, os.IsNotExist(err))
}

func TestPublishCompileFailureSelfHealsAndMarksFailed(t *testing.T) {
	e, _ := newTestEngine(t)
	// Shorten the compile poll so the test does not wait out the default.
	e.cfg.PublishTimeout = 2 * time.Second
	ctx := context.Background()
	m := seedConnectionAndModel(t, e, 7, testDraftYAML, nil, "")

	// The fake Cube never reports the model as compiled: the publish must
	// fail, remove the staged file, and mark the model publish_failed.
	res, err := e.Publish(ctx, "u1", 7, m.ID, "")
	require.Error(t, err)
	require.Nil(t, res)

	reloaded, err := e.GetModel(ctx, 7, m.ID)
	require.NoError(t, err)
	assert.Equal(t, ModelStatusPublishFailed, reloaded.Status)
	assert.NotEmpty(t, reloaded.LastError)
	if _, err := os.Stat(filepath.Join(e.cfg.ModelDir, "auto", "t7_orders.yaml")); !os.IsNotExist(err) {
		t.Errorf("staged file should be removed after failed compile, stat err: %v", err)
	}
}

func TestRollbackRestoresGroupsAndVisibility(t *testing.T) {
	e, f := newTestEngine(t)
	ctx := context.Background()
	m := seedConnectionAndModel(t, e, 7, testDraftYAML, []string{"sales"}, `{"sales":["count"]}`)

	f.setMeasures(CubeName(7, "orders"), 1)
	_, err := e.Publish(ctx, "u1", 7, m.ID, "v1")
	require.NoError(t, err)

	// v2: different groups and member visibility.
	f.setMeasures(CubeName(7, "orders"), 2)
	_, err = e.UpdateModel(ctx, "u1", 7, m.ID, &SaveModelInput{
		DraftYAML:        testDraftYAMLTwoMeasures,
		AllowedGroups:    []string{"finance"},
		MemberVisibility: `{"finance":["count","total"]}`,
		ExpectedVersion:  1,
	})
	require.NoError(t, err)
	_, err = e.Publish(ctx, "u1", 7, m.ID, "v2")
	require.NoError(t, err)

	reloaded, err := e.GetModel(ctx, 7, m.ID)
	require.NoError(t, err)
	assert.Equal(t, []string{"finance"}, StringList(reloaded.AllowedGroups))

	// The fake schema goes back to v1's shape, otherwise the rollback's
	// compile verification would legitimately fail.
	f.setMeasures(CubeName(7, "orders"), 1)
	versions, err := e.ListVersions(ctx, 7, m.ID)
	require.NoError(t, err)
	require.Len(t, versions, 2)
	// Newest first: the second snapshot carries the v2 groups.
	v1 := versions[1]
	assert.Equal(t, []string{"sales"}, StringList(v1.AllowedGroups))

	res, err := e.Rollback(ctx, "u1", 7, m.ID, v1.ID)
	require.NoError(t, err)
	assert.Greater(t, res.Version, reloaded.Version)

	rolled, err := e.GetModel(ctx, 7, m.ID)
	require.NoError(t, err)
	// Groups and member-level visibility must be restored, not just the YAML.
	assert.Equal(t, []string{"sales"}, StringList(rolled.AllowedGroups))
	assert.JSONEq(t, `{"sales":["count"]}`, string(rolled.MemberVisibility))
	assert.Contains(t, rolled.PublishedYAML, "data_source: t7_sales_db")
}

func TestUpdateModelOptimisticLockConflict(t *testing.T) {
	e, _ := newTestEngine(t)
	ctx := context.Background()
	m := seedConnectionAndModel(t, e, 7, testDraftYAML, nil, "")

	// First save with no expected version: accepted, version becomes 1.
	_, err := e.UpdateModel(ctx, "u1", 7, m.ID, &SaveModelInput{Title: "renamed"})
	require.NoError(t, err)

	// Matching expected version: accepted, version becomes 2.
	_, err = e.UpdateModel(ctx, "u1", 7, m.ID, &SaveModelInput{
		Title: "by another user", ExpectedVersion: 1,
	})
	require.NoError(t, err)

	// Stale expected version: rejected as a conflict.
	_, err = e.UpdateModel(ctx, "u1", 7, m.ID, &SaveModelInput{
		Title: "stale write", ExpectedVersion: 1,
	})
	require.Error(t, err)
	var conflict *ConflictError
	require.True(t, errors.As(err, &conflict), "expected ConflictError, got %T: %v", err, err)
	assert.Contains(t, err.Error(), "modified by another user")
}

func TestUpdateModelJoinValidationIsClientError(t *testing.T) {
	const partnerYAML = `cubes:
  - name: partner
    title: Partners
    sql: SELECT * FROM public.partner
    data_source: sales_db
    measures:
      - name: count
        type: count
    dimensions:
      - name: id
        sql: id
        type: number
        primary_key: true
`
	const orderJoinYAML = `cubes:
  - name: orders
    title: Orders
    sql: SELECT * FROM public.orders
    data_source: sales_db
    joins:
      - name: partner
        sql: ${partner}.id = ${orders}.partner_id
        relationship: many_to_one
    measures:
      - name: count
        type: count
    dimensions:
      - name: id
        sql: id
        type: number
        primary_key: true
      - name: partner_name
        sql: ${partner}.name
        type: string
`
	e := newOfflineTestEngine(t)
	ctx := context.Background()
	seedConnectionAndModel(t, e, 7, testDraftYAML, nil, "")

	// A missing join target is a user-fixable modeling mistake, not a 500.
	_, err := e.UpdateModel(ctx, "u1", 7, "missing", &SaveModelInput{})
	require.Error(t, err)
	require.ErrorIs(t, err, ErrNotFound)

	// Create the target, then joins are accepted by draft validation.
	_, err = e.CreateModel(ctx, "u1", 7, &SaveModelInput{
		Name: "partner", Title: "Partners", DraftYAML: partnerYAML,
	})
	require.NoError(t, err)

	// We don't need the actual model ID: use ListModels and update orders.
	models, err := e.ListModels(ctx, 7)
	require.NoError(t, err)
	var orders *SemanticModel
	for _, m := range models {
		if m.Name == "orders" {
			orders = m
		}
	}
	require.NotNil(t, orders)
	_, err = e.UpdateModel(ctx, "u1", 7, orders.ID, &SaveModelInput{DraftYAML: orderJoinYAML})
	require.NoError(t, err)

	// Replacing the target with a ghost is a validation error and must map to
	// ErrInvalid (HTTP 400), not an opaque internal server error.
	ghostYAML := strings.Replace(orderJoinYAML, "name: partner\n", "name: ghost\n", 1)
	_, err = e.UpdateModel(ctx, "u1", 7, orders.ID, &SaveModelInput{DraftYAML: ghostYAML})
	require.Error(t, err)
	require.ErrorIs(t, err, ErrInvalid)
	assert.Contains(t, err.Error(), "ghost")
}

func TestDeleteGroupReferenceProtection(t *testing.T) {
	e, _ := newTestEngine(t)
	ctx := context.Background()
	g, err := e.CreateGroup(ctx, "u1", 7, &DataGroup{Name: "sales", Title: "Sales"})
	require.NoError(t, err)
	m := seedConnectionAndModel(t, e, 7, testDraftYAML, []string{"sales"}, "")

	// A group referenced by a model must not be deletable: the published
	// accessPolicy would dangle and silently revoke members.
	err = e.DeleteGroup(ctx, "u1", 7, g.ID)
	require.Error(t, err)
	var conflict *ConflictError
	require.True(t, errors.As(err, &conflict), "expected ConflictError, got %T: %v", err, err)
	assert.Contains(t, err.Error(), "仍被 1 个模型引用（orders）")

	// Clear the reference, then deletion succeeds.
	_, err = e.UpdateModel(ctx, "u1", 7, m.ID, &SaveModelInput{AllowedGroups: []string{}})
	require.NoError(t, err)
	require.NoError(t, e.DeleteGroup(ctx, "u1", 7, g.ID))

	_, err = e.repo.FindGroup(ctx, 7, g.ID)
	assert.True(t, errors.Is(err, ErrNotFound))
}

func TestAuditRecordsPublish(t *testing.T) {
	e, f := newTestEngine(t)
	ctx := context.Background()
	m := seedConnectionAndModel(t, e, 7, testDraftYAML, nil, "")
	f.setMeasures(CubeName(7, "orders"), 1)
	_, err := e.Publish(ctx, "u1", 7, m.ID, "")
	require.NoError(t, err)

	audits, err := e.ListAudits(ctx, 7, 10)
	require.NoError(t, err)
	var found bool
	for _, a := range audits {
		if a.Action == AuditModelPublish {
			found = true
			assert.Equal(t, "u1", a.UserID)
			assert.Equal(t, uint64(7), a.TenantID)
		}
	}
	assert.True(t, found, "publish audit record missing")
}

// 启动对账: 以 DB 为准重建带租户前缀的模型文件; 只清掉与带前缀部署同名
// 冲突的旧格式无前缀文件 (duplicate cube name), 其余文件不动 —
// publish_failed 模型的文件仍被其他已发布模型的 join 引用, 是必需的。
func TestReconcileDeployedFiles(t *testing.T) {
	e, _ := newTestEngine(t)
	ctx := context.Background()

	require.NoError(t, e.repo.db.Create(&SemanticModel{
		TenantID:      1,
		Name:          "orders",
		Status:        ModelStatusPublished,
		PublishedYAML: "cubes:\n  - name: orders\n",
	}).Error)
	require.NoError(t, e.repo.db.Create(&SemanticModel{
		TenantID:  1,
		Name:      "kb_stats",
		Status:    ModelStatusPublishFailed,
		DraftYAML: "cubes:\n  - name: kb_stats\n",
	}).Error)

	auto := filepath.Join(e.cfg.ModelDir, "auto")
	require.NoError(t, os.MkdirAll(auto, 0o755))
	write := func(name, content string) {
		require.NoError(t, os.WriteFile(filepath.Join(auto, name), []byte(content), 0o644))
	}
	write("orders.yaml", "cubes: [{name: orders}]")     // 旧格式遗留 — 与 t1_orders 冲突
	write("kb_stats.yaml", "cubes: [{name: kb_stats}]") // publish_failed 模型遗留 — 无冲突, 被引用
	write("ghost.yaml", "cubes: [{name: ghost}]")       // 意外文件 — 无冲突

	require.NoError(t, e.ReconcileDeployedFiles(ctx))

	b, err := os.ReadFile(filepath.Join(auto, "t1_orders.yaml"))
	require.NoError(t, err)
	assert.Equal(t, "cubes:\n    - name: t1_orders\n", string(b))

	_, err = os.Stat(filepath.Join(auto, "orders.yaml"))
	assert.True(t, os.IsNotExist(err), "colliding legacy file should be removed")
	_, err = os.Stat(filepath.Join(auto, "kb_stats.yaml"))
	assert.NoError(t, err, "publish_failed model's file is load-bearing, keep it")
	_, err = os.Stat(filepath.Join(auto, "ghost.yaml"))
	assert.NoError(t, err, "non-colliding files are left alone")
}

// CreateModel 必须在入口拒绝重名:命中 (tenant, name) 唯一约束时返回
// ErrConflict(409 + 可读消息),而不是让唯一索引把 SQLSTATE 23505 泄成 500。
// 实战触发:空白模板硬编码 new_cube,第二个模型创建必撞。
func TestCreateModelDuplicateNameIsConflict(t *testing.T) {
	e := newOfflineTestEngine(t)
	ctx := context.Background()
	seedConnectionAndModel(t, e, 7, testDraftYAML, nil, "") // name: orders

	_, err := e.CreateModel(ctx, "u2", 7, &SaveModelInput{DraftYAML: testDraftYAML})
	require.Error(t, err)
	require.ErrorIs(t, err, ErrConflict)
	assert.Contains(t, err.Error(), "orders")
	assert.Contains(t, err.Error(), "已存在")

	// 别的租户同名不受影响(唯一索引按 tenant 隔离)。
	other, err := e.CreateModel(ctx, "u2", 8, &SaveModelInput{DraftYAML: testDraftYAML})
	require.NoError(t, err)
	assert.Equal(t, "orders", other.Name)
}

// UpdateModel 改名撞已有模型同样 409;未改名不受影响。
func TestUpdateModelRenameCollisionIsConflict(t *testing.T) {
	e := newOfflineTestEngine(t)
	ctx := context.Background()
	m1 := seedConnectionAndModel(t, e, 7, testDraftYAML, nil, "")
	seedModel(t, e, 7, `cubes:
  - name: invoices
    title: Invoices
    sql: SELECT * FROM public.invoices
    data_source: sales_db
    measures:
      - name: count
        type: count
    dimensions: []
`)

	// m1 改成 invoices → 撞。
	_, err := e.UpdateModel(ctx, "u1", 7, m1.ID, &SaveModelInput{DraftYAML: `cubes:
  - name: invoices
    title: Renamed Orders
    sql: SELECT * FROM public.orders
    data_source: sales_db
    measures:
      - name: count
        type: count
    dimensions: []
`})
	require.Error(t, err)
	require.ErrorIs(t, err, ErrConflict)

	// 未改名(仅改 title 的 YAML)不触发查重拒绝。
	_, err = e.UpdateModel(ctx, "u1", 7, m1.ID, &SaveModelInput{DraftYAML: `cubes:
  - name: orders
    title: Orders v2
    sql: SELECT * FROM public.orders
    data_source: sales_db
    measures:
      - name: count
        type: count
    dimensions: []
`})
	require.NoError(t, err)
}

// seedModel 建一个最小 cube 模型(用于制造重名目标)。
func seedModel(t *testing.T, e *Engine, tenant uint64, draftYAML string) *SemanticModel {
	t.Helper()
	m, err := e.CreateModel(context.Background(), "u1", tenant, &SaveModelInput{DraftYAML: draftYAML})
	require.NoError(t, err)
	return m
}

// respondError 分类兜底:裸错误里"用户可行动"的特征(表不存在/连接失败/
// 被发布模型占用)必须 400 透出,不再 500;未知错误保持 500(内部细节不泄)。
func TestRespondErrorClassifiesActionableClientErrors(t *testing.T) {
	cases := []struct {
		name   string
		err    error
		status int
	}{
		{"table-not-found", fmt.Errorf("table .a not found in the connected database"), http.StatusBadRequest},
		{"connect-failed", fmt.Errorf("连接失败: dial tcp 127.0.0.1:5432: connection refused"), http.StatusBadRequest},
		{"used-by-published", fmt.Errorf("connection is used by a published model; unpublish first"), http.StatusBadRequest},
		{"unsupported-type", fmt.Errorf("type snowflake does not support guided connection testing"), http.StatusBadRequest},
		{"conflict", &ConflictError{Msg: "taken"}, http.StatusConflict},
		{"invalid", invalidInput("bad slug"), http.StatusBadRequest},
		{"not-found", ErrNotFound, http.StatusNotFound},
		{"internal-stays-500", fmt.Errorf("dial tcp: some internal pool leak"), http.StatusInternalServerError},
	}
	h := &Handler{}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodGet, "/", nil)
			h.respondError(c, tc.err)
			assert.Equal(t, tc.status, w.Code, "err: %v", tc.err)

			var body struct {
				Success bool `json:"success"`
				Error   struct {
					Code    int    `json:"code"`
					Message string `json:"message"`
				} `json:"error"`
			}
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
			assert.False(t, body.Success, "semantic errors must use the platform success:false envelope")
			assert.NotZero(t, body.Error.Code)
			assert.NotEmpty(t, body.Error.Message)
			assert.NotContains(t, body.Error.Message, "semantic: invalid input", "internal sentinel must not leak")
		})
	}
}

// ListTables/DraftCube 的连接类错误必须包成 ErrInvalid(400 可行动),
// 而非 500(2026-11-30 实战:table .a not found / 连接失败都报了
// internal server error)。用不可达的假凭据触发连接失败路径。
func TestDraftCubeConnectionFailureIsInvalid(t *testing.T) {
	e := newOfflineTestEngine(t)
	ctx := context.Background()
	_, err := e.CreateConnection(ctx, "u1", 7, &ConnectionInput{
		Name: "sales_db", Title: "Sales DB", Type: "postgres",
		Host: "127.0.0.1", Port: 15439, Database: "sales", Username: "ro", Password: "pw", // 无人监听的端口
	})
	require.NoError(t, err)
	conns, err := e.repo.ListConnections(ctx, 7)
	require.NoError(t, err)

	_, err = e.ListTables(ctx, 7, conns[0].ID)
	require.Error(t, err)
	require.ErrorIs(t, err, ErrInvalid, "连接失败必须是 400 可行动错误,不是 500")
}

// Snapshots written before datasource ids were tenant-namespaced carry the
// bare slug. ReconcileDeployedFiles must rewrite both the DB snapshot and the
// deployed file so the next Cube compile does not hit "Duplicate datasource
// ID" when another tenant owns the same slug.
func TestReconcileMigratesLegacyDataSourceIDs(t *testing.T) {
	e, _ := newTestEngine(t)
	ctx := context.Background()
	m := seedConnectionAndModel(t, e, 7, testDraftYAML, nil, "")

	legacyDatasources := `datasources:
  - id: sales_db
    title: Sales DB
    type: postgres
    host: 127.0.0.1
    port: 5432
    database: sales
    user: ro
    password: pw
`
	require.NoError(t, os.WriteFile(e.cfg.DatasourcesFile, []byte(legacyDatasources), 0o600))

	legacy := strings.Replace(testDraftYAML, "some_other_tenant_db", "sales_db", 1)
	m.Status = ModelStatusPublished
	m.PublishedYAML = legacy
	require.NoError(t, e.repo.SaveModel(ctx, m))

	require.NoError(t, e.ReconcileDeployedFiles(ctx))

	reloaded, err := e.GetModel(ctx, 7, m.ID)
	require.NoError(t, err)
	assert.Contains(t, reloaded.PublishedYAML, "data_source: t7_sales_db")
	assert.NotContains(t, reloaded.PublishedYAML, "data_source: sales_db")

	path := filepath.Join(e.cfg.ModelDir, "auto", "t7_orders.yaml")
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Contains(t, string(data), "data_source: t7_sales_db")

	datasources, err := os.ReadFile(e.cfg.DatasourcesFile)
	require.NoError(t, err)
	assert.Contains(t, string(datasources), "id: t7_sales_db")
	assert.NotContains(t, string(datasources), "id: sales_db")
}
