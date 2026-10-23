package ontology

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/Tencent/WeKnora/internal/types"
)

// newTestRouter builds a gin engine with the module routes mounted and a
// middleware faking the auth context (tenant 7 / user tester). RBAC
// middleware is passed through — the layer's own role checks are covered by
// service-level tests; here we exercise handler paths.
func newTestRouter(t *testing.T) (*gin.Engine, *Engine) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "ont.db")), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(ModuleModels()...))
	cfg := Config{Enabled: true, EngineURL: "http://127.0.0.1:1", Timeout: 0, AuditLimit: 50}
	eng, err := NewEngine(cfg, db)
	require.NoError(t, err)

	r := gin.New()
	auth := func(c *gin.Context) {
		c.Set(types.TenantIDContextKey.String(), uint64(7))
		c.Set(types.UserIDContextKey.String(), "tester")
		c.Next()
	}
	passthrough := func(c *gin.Context) { c.Next() }
	registerRoutes(r.Group("/api/v1", auth), NewHandler(eng), passthrough, passthrough, passthrough)
	return r, eng
}

func doJSON(r *gin.Engine, method, path string, body any) (*httptest.ResponseRecorder, map[string]any) {
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	var out map[string]any
	if w.Body.Len() > 0 {
		_ = json.Unmarshal(w.Body.Bytes(), &out)
	}
	return w, out
}

func doGET(r *gin.Engine, path string) (*httptest.ResponseRecorder, map[string]any) {
	return doJSON(r, http.MethodGet, path, nil)
}

// doGETList handles endpoints that answer with a bare JSON array.
func doGETList(r *gin.Engine, path string) (*httptest.ResponseRecorder, []map[string]any) {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	var out []map[string]any
	if w.Body.Len() > 0 {
		_ = json.Unmarshal(w.Body.Bytes(), &out)
	}
	return w, out
}

// TestHandlerUnauthorized 上下文缺租户 → 401(读路径)。
func TestHandlerUnauthorized(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "ont.db")), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(ModuleModels()...))
	eng, err := NewEngine(Config{Enabled: true, EngineURL: "http://127.0.0.1:1"}, db)
	require.NoError(t, err)
	r := gin.New()
	passthrough := func(c *gin.Context) { c.Next() }
	registerRoutes(r.Group("/api/v1"), NewHandler(eng), passthrough, passthrough, passthrough)

	for _, path := range []string{"/api/v1/ontology/domains", "/api/v1/ontology/overview"} {
		w, _ := doGET(r, path)
		require.Equal(t, http.StatusUnauthorized, w.Code, path)
	}
}

// TestHandlerDomainLifecycle 走 建域→列表→详情统计→更新→角色。
func TestHandlerDomainLifecycle(t *testing.T) {
	r, _ := newTestRouter(t)

	w, out := doJSON(r, http.MethodPost, "/api/v1/ontology/domains",
		map[string]any{"name": "供应链域", "description": "handler 测试", "status": StatusActive})
	require.Equal(t, http.StatusOK, w.Code, out)
	domID, _ := out["id"].(string)
	require.NotEmpty(t, domID)

	w, _ = doGET(r, "/api/v1/ontology/domains")
	require.Equal(t, http.StatusOK, w.Code)

	w, out = doGET(r, "/api/v1/ontology/domains/"+domID+"/stats")
	require.Equal(t, http.StatusOK, w.Code)
	require.Contains(t, out, "objects")

	w, _ = doGET(r, "/api/v1/ontology/domains/"+domID+"/role")
	require.Equal(t, http.StatusOK, w.Code)

	w, _ = doJSON(r, http.MethodPut, "/api/v1/ontology/domains/"+domID,
		map[string]any{"name": "供应链域v2", "description": "改"})
	require.Equal(t, http.StatusOK, w.Code)

	w, _ = doGET(r, "/api/v1/ontology/domains/"+domID+"/ttl")
	require.Equal(t, http.StatusOK, w.Code)
}

// TestHandlerObjectFlow 对象→属性→关系主路径。
func TestHandlerObjectFlow(t *testing.T) {
	r, _ := newTestRouter(t)
	_, dom := mustCreateDomain(t, r)

	w, out := doJSON(r, http.MethodPost, "/api/v1/ontology/objects",
		map[string]any{"domainId": dom["id"], "name": "销售订单", "alias": "订单，签约订单", "status": StatusDraft})
	require.Equal(t, http.StatusOK, w.Code, out)
	objID, _ := out["id"].(string)
	require.NotEmpty(t, objID)

	w, out = doJSON(r, http.MethodPost, "/api/v1/ontology/objects/"+objID+"/attributes",
		map[string]any{"name": "订单号", "type": AttrString, "required": true})
	require.Equal(t, http.StatusOK, w.Code, out)
	attrID, _ := out["id"].(string)
	require.NotEmpty(t, attrID)

	w, _ = doJSON(r, http.MethodPut, "/api/v1/ontology/attributes/"+attrID,
		map[string]any{"name": "订单编号", "type": AttrString})
	require.Equal(t, http.StatusOK, w.Code)

	// 第二个对象 + 关系
	_, out2 := doJSON(r, http.MethodPost, "/api/v1/ontology/objects",
		map[string]any{"domainId": dom["id"], "name": "客户"})
	obj2ID, _ := out2["id"].(string)
	require.NotEmpty(t, obj2ID)
	relRes, out3 := doJSON(r, http.MethodPost, "/api/v1/ontology/relations",
		map[string]any{"domainId": dom["id"], "name": "下单", "fromObjectId": objID, "toObjectId": obj2ID})
	require.Equal(t, http.StatusOK, relRes.Code, out3)

	w, _ = doGET(r, "/api/v1/ontology/domains/"+dom["id"].(string)+"/objects")
	require.Equal(t, http.StatusOK, w.Code)
	w, _ = doGET(r, "/api/v1/ontology/objects/"+objID)
	require.Equal(t, http.StatusOK, w.Code)
	w, _ = doGET(r, "/api/v1/ontology/domains/"+dom["id"].(string)+"/relations")
	require.Equal(t, http.StatusOK, w.Code)
}

// TestHandlerVocabularyAndCQ 词表+术语+CQ 主路径。
func TestHandlerVocabularyAndCQ(t *testing.T) {
	r, _ := newTestRouter(t)
	_, dom := mustCreateDomain(t, r)
	domID := dom["id"].(string)

	w, out := doJSON(r, http.MethodPost, "/api/v1/ontology/vocabularies",
		map[string]any{"domainId": domID, "name": "物料分类词表"})
	require.Equal(t, http.StatusOK, w.Code, out)
	vocabID, _ := out["id"].(string)
	require.NotEmpty(t, vocabID)

	w, out = doJSON(r, http.MethodPost, "/api/v1/ontology/vocabularies/"+vocabID+"/terms",
		map[string]any{"label": "原材料"})
	require.Equal(t, http.StatusOK, w.Code, out)

	w, _ = doGET(r, "/api/v1/ontology/domains/"+domID+"/vocabularies")
	require.Equal(t, http.StatusOK, w.Code)
	w, _ = doGET(r, "/api/v1/ontology/vocabularies/"+vocabID+"/terms")
	require.Equal(t, http.StatusOK, w.Code)

	// CQ:建→列表→更新(触发追溯重算)。先建带别名的对象,让更新后的追溯非空。
	for _, o := range []map[string]any{
		{"domainId": domID, "name": "销售订单", "alias": "订单，签约订单"},
		{"domainId": domID, "name": "物料需求计划", "alias": "缺口，净需求"},
		{"domainId": domID, "name": "供应商"},
	} {
		cw, cout := doJSON(r, http.MethodPost, "/api/v1/ontology/objects", o)
		require.Equal(t, http.StatusOK, cw.Code, cout)
	}
	w, out = doJSON(r, http.MethodPost, "/api/v1/ontology/cqs",
		map[string]any{"domainId": domID, "question": "接 5000 台智能温控器的订单,哪些物料存在缺口?", "priority": "P0"})
	require.Equal(t, http.StatusOK, w.Code, out)
	cqID, _ := out["id"].(string)
	require.NotEmpty(t, cqID)

	w, _ = doGET(r, "/api/v1/ontology/domains/"+domID+"/cqs")
	require.Equal(t, http.StatusOK, w.Code)

	w, out = doJSON(r, http.MethodPut, "/api/v1/ontology/cqs/"+cqID,
		map[string]any{"question": "缺口向哪家供应商补货?", "priority": "P0"})
	require.Equal(t, http.StatusOK, w.Code, out)
	trace, _ := out["trace"].([]any)
	require.NotEmpty(t, trace, "UpdateCQ 应重算出非空追溯链")
}

// TestHandlerPublishAndGovernance 发布→版本→快照→校验报告→已发布搜索。
func TestHandlerPublishAndGovernance(t *testing.T) {
	r, eng := newTestRouter(t)
	_, dom := mustCreateDomain(t, r)
	domID := dom["id"].(string)

	// 一个必填已绑定的对象,保证发布门禁可过
	_, out := doJSON(r, http.MethodPost, "/api/v1/ontology/objects",
		map[string]any{"domainId": domID, "name": "物料"})
	objID := out["id"].(string)
	doJSON(r, http.MethodPost, "/api/v1/ontology/objects/"+objID+"/attributes",
		map[string]any{"name": "物料编码", "type": AttrString, "required": false})

	w, out := doJSON(r, http.MethodPost, "/api/v1/ontology/versions/publish",
		map[string]any{"changelog": "v1.0"})
	require.Equal(t, http.StatusOK, w.Code, out)
	require.Equal(t, true, out["published"], out)
	require.NotEmpty(t, out["version"], out)

	// 版本列表拿版本行 ID,再取快照/对比
	w, _ = doGET(r, "/api/v1/ontology/versions")
	require.Equal(t, http.StatusOK, w.Code)
	_, rows := doGETList(r, "/api/v1/ontology/versions")
	require.NotEmpty(t, rows)
	verID, _ := rows[0]["id"].(string)
	require.NotEmpty(t, verID)

	w, _ = doGET(r, "/api/v1/ontology/versions")
	require.Equal(t, http.StatusOK, w.Code)
	w, _ = doGET(r, "/api/v1/ontology/versions/"+verID+"/snapshot")
	require.Equal(t, http.StatusOK, w.Code)
	w, _ = doGET(r, "/api/v1/ontology/versions/"+verID+"/compare/"+verID)
	require.Equal(t, http.StatusOK, w.Code)

	w, _ = doGET(r, "/api/v1/ontology/domains/"+domID+"/shapes")
	require.Equal(t, http.StatusOK, w.Code)
	w, _ = doPOST(r, "/api/v1/ontology/domains/"+domID+"/shapes/regenerate")
	require.Equal(t, http.StatusOK, w.Code)
	w, _ = doGET(r, "/api/v1/ontology/governance/validation-report")
	require.Equal(t, http.StatusOK, w.Code)

	// 语义搜索:测试环境无 embedding 模型 → 报错路径(非 2xx/5xx 崩溃都可),
	// 只验证端点接得住请求不 panic。
	w, _ = doGET(r, "/api/v1/ontology/search/semantic?q=%E7%89%A9%E6%96%99%E7%BC%96%E7%A0%81")
	require.Contains(t, []int{http.StatusOK, http.StatusInternalServerError}, w.Code)

	// 图谱(引擎离线应降级为本地快照图,不 500)
	w, _ = doGET(r, "/api/v1/ontology/domains/"+domID+"/graph")
	require.Equal(t, http.StatusOK, w.Code)

	// 审计列表
	w, _ = doGET(r, "/api/v1/ontology/audit")
	require.Equal(t, http.StatusOK, w.Code)

	// 引擎下线时 Status 仍可用(降级态)
	st := eng.Status(context.Background())
	require.False(t, st.Reachable)
	require.Equal(t, "degraded", st.Mode)
}

// TestHandlerNotFound 未知 ID → 404。
func TestHandlerNotFound(t *testing.T) {
	r, _ := newTestRouter(t)
	w, _ := doGET(r, "/api/v1/ontology/objects/does-not-exist")
	require.Equal(t, http.StatusNotFound, w.Code)
}

func mustCreateDomain(t *testing.T, r *gin.Engine) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	w, out := doJSON(r, http.MethodPost, "/api/v1/ontology/domains", map[string]any{"name": "供应链域", "status": StatusActive})
	require.Equal(t, http.StatusOK, w.Code)
	require.NotEmpty(t, out["id"])
	return w, out
}

func doPOST(r *gin.Engine, path string) (*httptest.ResponseRecorder, map[string]any) {
	return doJSON(r, http.MethodPost, path, map[string]any{})
}
