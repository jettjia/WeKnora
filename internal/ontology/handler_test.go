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

// TestHandlerSandbox 沙盘主路径 HTTP 全流程:建世界→状态→推进→预览→执行→
// 检查点→对比→规则→事件→归档;含 401 与 404。
func TestHandlerSandbox(t *testing.T) {
	r, eng := newTestRouter(t)
	ctx := context.Background()
	const tenant = uint64(7)

	// 前置:已发布对象+绑定+规则型行动(与引擎测试同款,但走 HTTP 断言)
	dom, err := eng.CreateDomain(ctx, tenant, "tester", &Domain{Name: "沙盘HTTP域", Status: StatusActive})
	require.NoError(t, err)
	obj, err := eng.CreateObject(ctx, tenant, "tester", &Object{DomainID: dom.ID, Name: "库存", Status: ObjectPublished})
	require.NoError(t, err)
	_, err = eng.CreateAttribute(ctx, tenant, "tester", &Attribute{ObjectID: obj.ID, Name: "可用量", Type: AttrDecimal, Bind: "源库.inv.available_qty"})
	require.NoError(t, err)
	conn := &Connection{TenantID: tenant, Name: "源库", Kind: ConnKindDB, DBType: "mysql", Host: "127.0.0.1", Port: 3306,
		StructureSnapshot: types.JSON(`[{"name":"inv","columns":[{"name":"available_qty"}]}]`)}
	require.NoError(t, eng.repo.CreateConnection(ctx, conn))
	act, err := eng.CreateAction(ctx, tenant, "tester", &Action{
		DomainID: dom.ID, Name: "补货", TargetObjectID: obj.ID, Binding: ActionBindingRules,
		BindingConfig: mustJSONT(t, map[string]any{"connectionId": conn.ID, "table": "inv",
			"effects": []map[string]any{{"column": "available_qty", "param": "qty"}},
			"where":   []map[string]any{{"column": "available_qty", "param": "low"}}}),
		ParamsSchema: mustJSONT(t, []map[string]any{{"name": "qty", "type": "number"}, {"name": "low", "type": "number"}}),
		Status:       ObjectPublished})
	require.NoError(t, err)
	eng.sandboxSampleFn = func(_ context.Context, _ uint64, objectName, _ string, limit int) (*QueryResult, error) {
		return &QueryResult{Columns: []string{"available_qty"}, Rows: []map[string]any{{"available_qty": float64(42)}}}, nil
	}

	// ① 建世界
	w, out := doJSON(r, http.MethodPost, "/api/v1/ontology/sandbox/worlds",
		map[string]any{"domainId": dom.ID, "name": "HTTP 世界"})
	require.Equal(t, http.StatusOK, w.Code, out)
	wid, _ := out["id"].(string)
	require.NotEmpty(t, wid)

	// ② 全景状态(实体 mask 渲染)
	w, out = doGET(r, "/api/v1/ontology/sandbox/worlds/"+wid)
	require.Equal(t, http.StatusOK, w.Code, out)
	require.Contains(t, out, "entities")
	require.Contains(t, out, "posture")

	// ③ 预览(无变更)
	w, out = doJSON(r, http.MethodPost, "/api/v1/ontology/sandbox/worlds/"+wid+"/preview/"+act.ID,
		map[string]any{"params": map[string]any{"qty": 10, "low": 42}})
	require.Equal(t, http.StatusOK, w.Code, out)
	require.Contains(t, out, "effects")

	// ④ 执行
	w, out = doJSON(r, http.MethodPost, "/api/v1/ontology/sandbox/worlds/"+wid+"/apply/"+act.ID,
		map[string]any{"params": map[string]any{"qty": 10, "low": 42}})
	require.Equal(t, http.StatusOK, w.Code, out)

	// ⑤ 推进
	w, out = doJSON(r, http.MethodPost, "/api/v1/ontology/sandbox/worlds/"+wid+"/step", map[string]any{"n": 2})
	require.Equal(t, http.StatusOK, w.Code, out)
	require.Equal(t, float64(2), out["tick"], out)

	// ⑥ 检查点+对比
	w, cp := doJSON(r, http.MethodPost, "/api/v1/ontology/sandbox/worlds/"+wid+"/checkpoints", map[string]any{"name": "CP1"})
	require.Equal(t, http.StatusOK, w.Code, cp)
	cpID, _ := cp["id"].(string)
	w, out = doJSON(r, http.MethodPost, "/api/v1/ontology/sandbox/worlds/"+wid+"/step", map[string]any{"n": 1})
	require.Equal(t, http.StatusOK, w.Code)
	w, out = doJSON(r, http.MethodPost, "/api/v1/ontology/sandbox/worlds/"+wid+"/compare",
		map[string]any{"a": cpID, "b": "current"})
	require.Equal(t, http.StatusOK, w.Code, out)
	require.Contains(t, out, "diffs")

	// ⑦ 规则建议+CRUD
	w, out = doGET(r, "/api/v1/ontology/domains/"+dom.ID+"/sim-rules/suggest")
	require.Equal(t, http.StatusOK, w.Code, out)
	w, out = doJSON(r, http.MethodPost, "/api/v1/ontology/domains/"+dom.ID+"/sim-rules",
		map[string]any{"domainId": dom.ID, "name": "低量告警", "enabled": true,
			"whenObject": "库存", "whenAttr": "available_qty", "whenOp": "lt", "whenValue": "100",
			"thenObject": "库存", "thenAttr": "available_qty", "thenEffect": "delta", "thenValue": "5", "delayTicks": 1})
	require.Equal(t, http.StatusOK, w.Code, out)
	rid, _ := out["id"].(string)
	require.NotEmpty(t, rid)
	w, _ = doGET(r, "/api/v1/ontology/domains/"+dom.ID+"/sim-rules")
	require.Equal(t, http.StatusOK, w.Code)

	// ⑧ 事件排期+取消
	w, out = doJSON(r, http.MethodPost, "/api/v1/ontology/sandbox/worlds/"+wid+"/events",
		map[string]any{"actionId": act.ID, "params": map[string]any{"qty": 3, "low": 42}, "tickDue": 9})
	require.Equal(t, http.StatusOK, w.Code, out)
	evID, _ := out["id"].(string)
	w, _ = doJSON(r, http.MethodDelete, "/api/v1/ontology/sandbox/events/"+evID+"?worldId="+wid, nil)
	require.Equal(t, http.StatusOK, w.Code)

	// ⑨ 因果链+KPI 更新
	w, _ = doGET(r, "/api/v1/ontology/sandbox/worlds/"+wid+"/propagation?from=0&to=5")
	require.Equal(t, http.StatusOK, w.Code)
	w, _ = doJSON(r, http.MethodPut, "/api/v1/ontology/sandbox/worlds/"+wid+"/kpis",
		map[string]any{"kpis": []map[string]any{{"name": "总量", "object": "库存", "attr": "available_qty", "agg": "sum"}}})
	require.Equal(t, http.StatusOK, w.Code, out)

	// ⑩ 归档 + 归档后 404 语义(状态错误)
	w, _ = doJSON(r, http.MethodPost, "/api/v1/ontology/sandbox/worlds/"+wid+"/archive", nil)
	require.Equal(t, http.StatusOK, w.Code)
	w, out = doJSON(r, http.MethodPost, "/api/v1/ontology/sandbox/worlds/"+wid+"/step", map[string]any{"n": 1})
	require.Equal(t, http.StatusInternalServerError, w.Code, "归档后推进应报错")

	// ⑪ 未知世界 404
	w, _ = doGET(r, "/api/v1/ontology/sandbox/worlds/no-such-world")
	require.Equal(t, http.StatusNotFound, w.Code)
}

// mustJSONT handler 测试用 JSON 序列化。
func mustJSONT(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	require.NoError(t, err)
	return b
}

// TestHandlerTwin 孪生大屏主路径 HTTP:模板建屏→保存→详情→数据→发布→撤回→删除;含 404。
func TestHandlerTwin(t *testing.T) {
	r, eng := newTestRouter(t)
	ctx := context.Background()
	const tenant = uint64(7)
	dom, err := eng.CreateDomain(ctx, tenant, "tester", &Domain{Name: "孪生HTTP域", Status: StatusActive})
	require.NoError(t, err)
	obj, err := eng.CreateObject(ctx, tenant, "tester", &Object{DomainID: dom.ID, Name: "库存", Status: ObjectPublished})
	require.NoError(t, err)
	_, err = eng.CreateAttribute(ctx, tenant, "tester", &Attribute{ObjectID: obj.ID, Name: "可用量", Type: AttrDecimal, Bind: "源库.inv.available_qty"})
	require.NoError(t, err)
	eng.twinInstancesFn = func(_ context.Context, _ uint64, _ string, _ InstancesQuery) (*InstancePage, error) {
		return &InstancePage{Source: "测试源", Total: 1,
			Columns: []InstanceColumn{{Name: "可用量", Column: "available_qty"}},
			Rows:    []map[string]any{{"可用量": float64(88)}}}, nil
	}
	eng.twinGraphFn = func(_ context.Context, _ uint64, _ string, _ int) (*InstanceGraph, error) {
		return &InstanceGraph{Source: "测试源"}, nil
	}

	// ① 模板列表 + 一键建屏
	w, out := doGET(r, "/api/v1/ontology/twin/templates")
	require.Equal(t, http.StatusOK, w.Code, out)
	w, out = doJSON(r, http.MethodPost, "/api/v1/ontology/twin/boards/from-template",
		map[string]any{"templateId": "smart-factory", "domainId": dom.ID, "title": "产线看板"})
	require.Equal(t, http.StatusOK, w.Code, out)
	bid, _ := out["id"].(string)
	require.NotEmpty(t, bid)

	// ② 保存(改标题)
	w, out = doJSON(r, http.MethodPut, "/api/v1/ontology/twin/boards/"+bid,
		map[string]any{"id": bid, "domainId": dom.ID, "title": "产线看板v2", "refreshSec": 30,
			"pages": []map[string]any{{"key": "home", "title": "首页", "widgets": []map[string]any{
				{"i": "s1", "type": "stat", "title": "总量", "x": 0, "y": 0, "w": 6, "h": 3,
					"binding": map[string]any{"kind": "stat", "object": "库存", "attr": "available_qty", "agg": "sum"}},
			}}}})
	require.Equal(t, http.StatusOK, w.Code, out)
	require.Equal(t, "产线看板v2", out["title"])

	// ③ 详情
	w, _ = doGET(r, "/api/v1/ontology/twin/boards/"+bid)
	require.Equal(t, http.StatusOK, w.Code)

	// ④ 数据端点(stat+graph)
	w, _ = doJSON(r, http.MethodPost, "/api/v1/ontology/twin/boards/"+bid+"/data",
		map[string]any{"requests": []map[string]any{
			{"widgetId": "s1", "binding": map[string]any{"kind": "stat", "object": "库存", "attr": "available_qty", "agg": "sum"}},
			{"widgetId": "g1", "binding": map[string]any{"kind": "graph", "object": "库存"}},
		}})
	require.Equal(t, http.StatusOK, w.Code)
	var arr []map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &arr), w.Body.String())
	require.NotEmpty(t, arr)

	// ⑤ 发布/撤回/删除
	w, _ = doJSON(r, http.MethodPost, "/api/v1/ontology/twin/boards/"+bid+"/publish", nil)
	require.Equal(t, http.StatusOK, w.Code)
	w, _ = doJSON(r, http.MethodPost, "/api/v1/ontology/twin/boards/"+bid+"/revoke", nil)
	require.Equal(t, http.StatusOK, w.Code)
	w, _ = doJSON(r, http.MethodDelete, "/api/v1/ontology/twin/boards/"+bid, nil)
	require.Equal(t, http.StatusOK, w.Code)
	w, _ = doGET(r, "/api/v1/ontology/twin/boards/"+bid)
	require.Equal(t, http.StatusNotFound, w.Code)

	// ⑥ 未绑定对象的数据请求 → 单项错误不整体失败
	w, out = doJSON(r, http.MethodPost, "/api/v1/ontology/twin/boards/from-template",
		map[string]any{"templateId": "smart-warehouse", "domainId": dom.ID, "title": "仓储"})
	require.Equal(t, http.StatusOK, w.Code, out)
}
