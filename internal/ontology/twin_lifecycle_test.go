package ontology

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func twinRouterAs(t *testing.T, eng *Engine, tenant uint64, user string) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	auth := func(c *gin.Context) {
		c.Set(types.TenantIDContextKey.String(), tenant)
		c.Set(types.UserIDContextKey.String(), user)
		c.Next()
	}
	passthrough := func(c *gin.Context) { c.Next() }
	registerRoutes(r.Group("/api/v1", auth), NewHandler(eng), passthrough, passthrough, passthrough)
	return r
}

type fakeTwinArtifacts struct {
	meta *TwinArtifactMeta
	err  error
}

func (f *fakeTwinArtifacts) Verify(context.Context, uint64, string, string, string, int, string) (*TwinArtifactMeta, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.meta, nil
}

func seedTwinDomain(t *testing.T, eng *Engine, tenant uint64, user string) (*Domain, *Object) {
	t.Helper()
	ctx := context.Background()
	dom, err := eng.CreateDomain(ctx, tenant, user, &Domain{Name: "设备维保域", Status: StatusActive})
	require.NoError(t, err)
	obj, err := eng.CreateObject(ctx, tenant, user, &Object{DomainID: dom.ID, Name: "设备", Alias: "工业设备", Status: ObjectPublished})
	require.NoError(t, err)
	_, err = eng.CreateAttribute(ctx, tenant, user, &Attribute{ObjectID: obj.ID, Name: "名称", Type: AttrString})
	require.NoError(t, err)
	_, err = eng.CreateAttribute(ctx, tenant, user, &Attribute{ObjectID: obj.ID, Name: "状态", Type: AttrString})
	require.NoError(t, err)
	_, err = eng.CreateMetric(ctx, tenant, user, &Metric{ObjectID: obj.ID, Name: "device_total", Expr: "count(*)"})
	require.NoError(t, err)
	return dom, obj
}

func addTwinGrant(t *testing.T, eng *Engine, tenant uint64, domainID, subject, role string) {
	t.Helper()
	_, err := eng.CreateGrant(context.Background(), tenant, "tester", &Grant{
		DomainID: domainID, SubjectType: SubjectUser, SubjectID: subject,
		SubjectName: subject, Role: role,
	})
	require.NoError(t, err)
}

func addTwinReviewer(t *testing.T, eng *Engine, tenant uint64, domainID, reviewer string) {
	t.Helper()
	addTwinGrant(t, eng, tenant, domainID, reviewer, GrantOwner)
}

func twinTestSpec(sceneID, domainID string) map[string]any {
	return map[string]any{
		"schemaVersion": "1.0",
		"scene": map[string]any{
			"id": sceneID, "name": "设备维保运行台", "domainId": domainID, "domainName": "设备维保域",
		},
		"layout": map[string]any{"type": "grid", "columns": 12},
		"sections": []any{
			map[string]any{
				"id": "kpi", "type": "kpi-grid", "span": 12, "height": 2,
				"bindings": []any{
					map[string]any{"id": "total", "kind": "metric", "ref": "metric:device_total"},
				},
			},
			map[string]any{
				"id": "status", "type": "status-board", "span": 8, "height": 4,
				"bindings": []any{
					map[string]any{
						"id": "devices", "kind": "object_set", "object": "设备",
						"labelAttr": "名称", "statusAttr": "状态", "limit": 50,
					},
				},
			},
		},
		"dataPolicies": map[string]any{
			"refresh":           map[string]any{"mode": "interval", "intervalSeconds": 30},
			"maxRowsPerSection": 500,
			"masking":           map[string]any{"policy": "field-level", "smallCellSuppression": 5},
			"staleAfterSeconds": 120,
		},
		"permissions": map[string]any{"view": map[string]any{"mode": "domain_grant"}},
		"renderer":    map[string]any{"name": "twin-renderer", "version": "1.0.0"},
		"theme":       map[string]any{"designSystem": "industrial-dark"},
	}
}

func twinTestHTML(t *testing.T, spec map[string]any) string {
	t.Helper()
	raw, err := json.Marshal(spec)
	require.NoError(t, err)
	return `<!doctype html>
<html><head><meta charset="utf-8"><title>设备维保运行台</title></head>
<body>
<script type="application/json" id="twin-spec">` + string(raw) + `</script>
<div id="app">设备维保运行台</div>
<script>document.getElementById('app').textContent = (window.__TWIN_DATA__ && window.__TWIN_DATA__.domainName) || 'no-data';</script>
</body></html>`
}

func attachFakeArtifact(t *testing.T, eng *Engine, html string) {
	t.Helper()
	eng.twinArtifacts = &fakeTwinArtifacts{meta: &TwinArtifactMeta{
		FileName: "index.html", FileType: ".html", FileSize: int64(len(html)),
		ContentHash: TwinHTMLSHA256(html), SourcePath: "/workspace/output/index.html",
	}}
}

func TestTwinLifecycle(t *testing.T) {
	ctx := context.Background()
	eng, _ := newTestEngine(t)
	const tenant = uint64(7)
	const user = "tester"
	dom, _ := seedTwinDomain(t, eng, tenant, user)
	addTwinReviewer(t, eng, tenant, dom.ID, "reviewer")

	scene, err := eng.CreateTwinScene(ctx, tenant, user, false, TwinSceneCreateInput{
		DomainID: dom.ID, Title: "设备维保运行台", Description: "设备状态和告警",
	})
	require.NoError(t, err)
	require.Equal(t, TwinSceneDraft, scene.Status)
	require.Empty(t, scene.CurrentVersionID)

	run, err := eng.StartTwinRun(ctx, tenant, user, false, scene.ID, TwinRunInput{
		SessionID: "sess-1", AgentID: "agent-1", Skills: []string{"ai-twin-scene"},
		Prompt: "生成设备维保运行台", Mode: TwinModeSpec,
	})
	require.NoError(t, err)
	require.Equal(t, TwinRunRunning, run.Status)

	// Idempotency: the same request returns the same in-flight run.
	again, err := eng.StartTwinRun(ctx, tenant, user, false, scene.ID, TwinRunInput{
		SessionID: "sess-1", AgentID: "agent-1", Skills: []string{"ai-twin-scene"},
		Prompt: "生成设备维保运行台", Mode: TwinModeSpec,
	})
	require.NoError(t, err)
	require.Equal(t, run.ID, again.ID)

	html := twinTestHTML(t, twinTestSpec(scene.ID, dom.ID))
	attachFakeArtifact(t, eng, html)
	version, err := eng.AdoptTwinArtifact(ctx, tenant, user, false, run.ID, TwinAdoptInput{
		SessionID: "sess-1", MessageID: "msg-1", ArtifactIndex: 0, HTML: html,
		AgentName: "孪生生成智能体", ModelID: "qwen-test",
	})
	require.NoError(t, err)
	require.Equal(t, 1, version.VersionNo)
	require.Equal(t, TwinVersionCandidate, version.Status)
	require.Equal(t, TwinModeSpec, version.Mode)
	require.NotEmpty(t, version.Spec)
	require.True(t, twinVersionSummary(version).SpecPresent)

	// Pulling the version through the repository must keep the HTML out of the
	// list response and expose it only to the renderer.
	versions, err := eng.ListTwinVersions(ctx, tenant, user, false, scene.ID)
	require.NoError(t, err)
	require.Len(t, versions, 1)
	require.True(t, versions[0].SpecPresent)

	// Review gate: a candidate cannot be published directly.
	_, err = eng.PublishTwinVersion(ctx, tenant, user, false, version.ID)
	require.Error(t, err)
	require.True(t, errors.Is(err, ErrTwinConflict))

	reviewed, err := eng.SubmitTwinVersion(ctx, tenant, user, false, version.ID)
	require.NoError(t, err)
	require.Equal(t, TwinVersionInReview, reviewed.Status)
	_, err = eng.ApproveTwinVersion(ctx, tenant, user, false, version.ID, "自己批自己")
	require.Error(t, err)
	require.True(t, errors.Is(err, ErrTwinForbidden))
	approved, err := eng.ApproveTwinVersion(ctx, tenant, "reviewer", false, version.ID, "口径确认")
	require.NoError(t, err)
	require.Equal(t, TwinVersionApproved, approved.Status)
	published, err := eng.PublishTwinVersion(ctx, tenant, user, false, version.ID)
	require.NoError(t, err)
	require.Equal(t, TwinVersionPublished, published.Status)

	detail, err := eng.GetTwinSceneDetail(ctx, tenant, user, false, scene.ID)
	require.NoError(t, err)
	require.Equal(t, TwinScenePublished, detail.Status)
	require.NotNil(t, detail.CurrentVersion)
	require.Equal(t, version.ID, detail.CurrentVersionID)

	rendered, err := eng.RenderTwinScene(ctx, tenant, user, false, scene.ID)
	require.NoError(t, err)
	require.Contains(t, rendered, "window.__TWIN_DATA__")
	require.Contains(t, rendered, "Content-Security-Policy")
	require.Contains(t, rendered, "设备维保域")

	data, err := eng.TwinDataForScene(ctx, tenant, user, false, scene.ID)
	require.NoError(t, err)
	require.Equal(t, scene.ID, data.SceneID)
	require.Equal(t, "设备维保域", data.DomainName)
	require.NotEmpty(t, data.KPIs)

	// A second version can be published and then rolled back to v1.
	run2, err := eng.StartTwinRun(ctx, tenant, user, false, scene.ID, TwinRunInput{
		SessionID: "sess-2", AgentID: "agent-1", Prompt: "更新告警区", Mode: TwinModeSpec,
	})
	require.NoError(t, err)
	html2 := twinTestHTML(t, twinTestSpec(scene.ID, dom.ID))
	attachFakeArtifact(t, eng, html2)
	v2, err := eng.AdoptTwinArtifact(ctx, tenant, user, false, run2.ID, TwinAdoptInput{
		SessionID: "sess-2", MessageID: "msg-2", ArtifactIndex: 0, HTML: html2,
	})
	require.NoError(t, err)
	require.Equal(t, 2, v2.VersionNo)
	_, _ = eng.SubmitTwinVersion(ctx, tenant, user, false, v2.ID)
	_, _ = eng.ApproveTwinVersion(ctx, tenant, "reviewer", false, v2.ID, "ok")
	_, err = eng.PublishTwinVersion(ctx, tenant, user, false, v2.ID)
	require.NoError(t, err)

	rolled, err := eng.RollbackTwinScene(ctx, tenant, user, false, scene.ID, TwinRollbackInput{VersionID: version.ID})
	require.NoError(t, err)
	require.Equal(t, version.ID, rolled.ID)

	detail, err = eng.GetTwinSceneDetail(ctx, tenant, user, false, scene.ID)
	require.NoError(t, err)
	require.Equal(t, version.ID, detail.CurrentVersionID)
	require.Len(t, detail.Versions, 2)

	require.NoError(t, eng.DeleteTwinScene(ctx, tenant, user, true, scene.ID))
	_, err = eng.GetTwinSceneDetail(ctx, tenant, user, true, scene.ID)
	require.ErrorIs(t, err, ErrNotFound)
}

func TestTwinAdoptRequiresSpecInControlledMode(t *testing.T) {
	ctx := context.Background()
	eng, _ := newTestEngine(t)
	const tenant = uint64(7)
	const user = "tester"
	dom, _ := seedTwinDomain(t, eng, tenant, user)
	scene, err := eng.CreateTwinScene(ctx, tenant, user, false, TwinSceneCreateInput{DomainID: dom.ID})
	require.NoError(t, err)
	run, err := eng.StartTwinRun(ctx, tenant, user, false, scene.ID, TwinRunInput{
		SessionID: "sess-1", AgentID: "agent-1", Prompt: "生成", Mode: TwinModeSpec,
	})
	require.NoError(t, err)
	html := `<!doctype html><html><head></head><body><div>no spec</div></body></html>`
	attachFakeArtifact(t, eng, html)
	_, err = eng.AdoptTwinArtifact(ctx, tenant, user, false, run.ID, TwinAdoptInput{
		SessionID: "sess-1", MessageID: "msg-1", ArtifactIndex: 0, HTML: html,
	})
	require.Error(t, err)
	require.True(t, errors.Is(err, ErrTwinInvalid))
}

func TestTwinHTMLValidation(t *testing.T) {
	ok := `<!doctype html><html><head><style>.a{color:red}</style></head><body><script>1+1</script></body></html>`
	require.NoError(t, ValidateTwinHTML(ok))
	for _, bad := range []string{
		`<html><body><script src="https://evil.example/x.js"></script></body></html>`,
		`<html><body><img src="https://evil.example/x.png"></body></html>`,
		`<html><body><div onclick="fetch('/x')">x</div></body></html>`,
		`<html><body><form action="/x"></form></body></html>`,
		`<html><body><iframe src="/x"></iframe></body></html>`,
		`<html><body><a href="//evil.example">x</a></body></html>`,
		`<div>only a fragment</div>`,
	} {
		require.Error(t, ValidateTwinHTML(bad), bad)
	}
	data := &TwinData{SchemaVersion: "1.0", DomainName: "测试域"}
	out := RenderTwinHTML(ok, data)
	require.Contains(t, out, TwinCSP)
	require.Contains(t, out, "window.__TWIN_DATA__")
}

func TestTwinHandlerLifecycle(t *testing.T) {
	r, eng := newTestRouter(t)
	const tenant = uint64(7)
	const user = "tester"
	dom, _ := seedTwinDomain(t, eng, tenant, user)
	addTwinReviewer(t, eng, tenant, dom.ID, "reviewer")
	reviewerRouter := twinRouterAs(t, eng, tenant, "reviewer")

	w, out := doJSON(r, http.MethodPost, "/api/v1/ontology/twin/scenes", map[string]any{
		"domainId": dom.ID, "title": "设备维保运行台",
	})
	require.Equal(t, http.StatusOK, w.Code, out)
	sceneID, _ := out["id"].(string)
	require.NotEmpty(t, sceneID)

	w, out = doJSON(r, http.MethodPost, "/api/v1/ontology/twin/scenes/"+sceneID+"/runs", map[string]any{
		"sessionId": "sess-1", "agentId": "agent-1", "prompt": "生成设备维保运行台",
		"skills": []string{"ai-twin-scene"}, "mode": "spec",
	})
	require.Equal(t, http.StatusOK, w.Code, out)
	runID, _ := out["id"].(string)
	require.NotEmpty(t, runID)

	html := twinTestHTML(t, twinTestSpec(sceneID, dom.ID))
	attachFakeArtifact(t, eng, html)
	w, out = doJSON(r, http.MethodPost, "/api/v1/ontology/twin/runs/"+runID+"/adopt", map[string]any{
		"sessionId": "sess-1", "messageId": "msg-1", "artifactIndex": 0, "html": html,
	})
	require.Equal(t, http.StatusOK, w.Code, out)
	versionID, _ := out["id"].(string)
	require.NotEmpty(t, versionID)
	require.Equal(t, true, out["specPresent"])

	w, out = doGET(r, "/api/v1/ontology/twin/versions/"+versionID+"/scope")
	require.Equal(t, http.StatusOK, w.Code, out)
	require.Equal(t, "domain_grant", out["viewMode"])
	require.NotEmpty(t, out["bindings"])

	w, out = doJSON(r, http.MethodPost, "/api/v1/ontology/twin/versions/"+versionID+"/submit-review", nil)
	require.Equal(t, http.StatusOK, w.Code, out)
	w, _ = doJSON(r, http.MethodPost, "/api/v1/ontology/twin/versions/"+versionID+"/approve", map[string]any{"comment": "self"})
	require.Equal(t, http.StatusForbidden, w.Code)
	w, out = doJSON(reviewerRouter, http.MethodPost, "/api/v1/ontology/twin/versions/"+versionID+"/approve", map[string]any{"comment": "ok"})
	require.Equal(t, http.StatusOK, w.Code, out)
	w, out = doJSON(r, http.MethodPost, "/api/v1/ontology/twin/versions/"+versionID+"/publish", nil)
	require.Equal(t, http.StatusOK, w.Code, out)

	w, out = doJSON(r, http.MethodPut, "/api/v1/ontology/twin/scenes/"+sceneID+"/visibility",
		map[string]any{"visibility": "scene_acl"})
	require.Equal(t, http.StatusOK, w.Code, out)
	require.Equal(t, "scene_acl", out["visibility"])
	w, out = doJSON(r, http.MethodPost, "/api/v1/ontology/twin/scenes/"+sceneID+"/permissions",
		map[string]any{"subjectId": "reviewer", "subjectName": "Reviewer", "role": "viewer"})
	require.Equal(t, http.StatusOK, w.Code, out)
	permID, _ := out["id"].(string)
	require.NotEmpty(t, permID)
	wl, perms := doGETList(r, "/api/v1/ontology/twin/scenes/"+sceneID+"/permissions")
	require.Equal(t, http.StatusOK, wl.Code)
	require.Len(t, perms, 1)
	w, out = doJSON(r, http.MethodDelete, "/api/v1/ontology/twin/scenes/"+sceneID+"/permissions/"+permID, nil)
	require.Equal(t, http.StatusOK, w.Code, out)

	w, out = doGET(r, "/api/v1/ontology/twin/scenes")
	require.Equal(t, http.StatusOK, w.Code, out)
	w, out = doGET(r, "/api/v1/ontology/twin/scenes/"+sceneID)
	require.Equal(t, http.StatusOK, w.Code, out)
	require.Equal(t, "published", out["status"])

	req := httptest.NewRequest(http.MethodGet, "/api/v1/ontology/twin/scenes/"+sceneID+"/render", nil)
	w2 := httptest.NewRecorder()
	r.ServeHTTP(w2, req)
	require.Equal(t, http.StatusOK, w2.Code)
	require.Contains(t, w2.Body.String(), "window.__TWIN_DATA__")
	require.Contains(t, w2.Body.String(), "Content-Security-Policy")

	w, out = doGET(r, "/api/v1/ontology/twin/scenes/"+sceneID+"/data")
	require.Equal(t, http.StatusOK, w.Code, out)
	require.Equal(t, sceneID, out["sceneId"])
}

// TestTwinAdoptsShippedSkillTemplate exercises the actual ai-twin-scene starter
// template: replace its placeholder spec with a real one, adopt it through the
// lifecycle, publish and render. This keeps the shipped skill compatible with
// the server contract.
func TestTwinAdoptsShippedSkillTemplate(t *testing.T) {
	ctx := context.Background()
	eng, _ := newTestEngine(t)
	const tenant = uint64(7)
	const user = "tester"
	dom, _ := seedTwinDomain(t, eng, tenant, user)
	addTwinReviewer(t, eng, tenant, dom.ID, "reviewer")
	scene, err := eng.CreateTwinScene(ctx, tenant, user, false, TwinSceneCreateInput{
		DomainID: dom.ID, Title: "设备维保运行台",
	})
	require.NoError(t, err)

	template, err := os.ReadFile("../../examples/skills/ai-twin-scene/assets/base.html")
	require.NoError(t, err)
	specRaw, err := json.Marshal(twinTestSpec(scene.ID, dom.ID))
	require.NoError(t, err)
	specBlock := regexp.MustCompile(`(?is)<script[^>]*\bid\s*=\s*["']twin-spec["'][^>]*>.*?</script>`)
	html := specBlock.ReplaceAllString(string(template),
		`<script type="application/json" id="twin-spec">`+string(specRaw)+`</script>`)
	require.NoError(t, ValidateTwinHTML(html))

	run, err := eng.StartTwinRun(ctx, tenant, user, false, scene.ID, TwinRunInput{
		SessionID: "sess-skill", AgentID: "agent-skill", Prompt: "生成设备维保运行台", Mode: TwinModeSpec,
	})
	require.NoError(t, err)
	attachFakeArtifact(t, eng, html)
	version, err := eng.AdoptTwinArtifact(ctx, tenant, user, false, run.ID, TwinAdoptInput{
		SessionID: "sess-skill", MessageID: "msg-skill", ArtifactIndex: 0, HTML: html,
	})
	require.NoError(t, err)
	_, err = eng.SubmitTwinVersion(ctx, tenant, user, false, version.ID)
	require.NoError(t, err)
	_, err = eng.ApproveTwinVersion(ctx, tenant, "reviewer", false, version.ID, "template ok")
	require.NoError(t, err)
	_, err = eng.PublishTwinVersion(ctx, tenant, user, false, version.ID)
	require.NoError(t, err)

	rendered, err := eng.RenderTwinScene(ctx, tenant, user, false, scene.ID)
	require.NoError(t, err)
	require.Contains(t, rendered, "window.__TWIN_DATA__")
	require.Contains(t, rendered, "设备维保域")
	require.Contains(t, rendered, "对象状态")
}

func TestTwinVersionScope(t *testing.T) {
	ctx := context.Background()
	eng, _ := newTestEngine(t)
	const tenant = uint64(7)
	const user = "tester"
	dom, _ := seedTwinDomain(t, eng, tenant, user)
	addTwinReviewer(t, eng, tenant, dom.ID, "reviewer")
	scene, err := eng.CreateTwinScene(ctx, tenant, user, false, TwinSceneCreateInput{DomainID: dom.ID})
	require.NoError(t, err)

	run, err := eng.StartTwinRun(ctx, tenant, user, false, scene.ID, TwinRunInput{
		SessionID: "sess-scope", AgentID: "agent-1", Prompt: "scope", Mode: TwinModeSpec,
	})
	require.NoError(t, err)
	html := twinTestHTML(t, twinTestSpec(scene.ID, dom.ID))
	attachFakeArtifact(t, eng, html)
	version, err := eng.AdoptTwinArtifact(ctx, tenant, user, false, run.ID, TwinAdoptInput{
		SessionID: "sess-scope", MessageID: "msg-scope", ArtifactIndex: 0, HTML: html,
	})
	require.NoError(t, err)

	scope, err := eng.TwinVersionScope(ctx, tenant, user, false, version.ID)
	require.NoError(t, err)
	require.Equal(t, "domain_grant", scope.ViewMode)
	require.True(t, scope.SpecPresent)
	require.Equal(t, GrantOwner, scope.ViewerRole)
	require.NotEmpty(t, scope.Bindings)
	require.Equal(t, "kpi-grid", scope.Bindings[0].SectionType)
	require.Equal(t, "metric:device_total", scope.Bindings[0].Metric)
	require.NotEmpty(t, scope.Warnings)

	// A custom HTML version has no controlled spec and must say so.
	run2, err := eng.StartTwinRun(ctx, tenant, user, false, scene.ID, TwinRunInput{
		SessionID: "sess-html", AgentID: "agent-1", Prompt: "html", Mode: TwinModeHTML,
	})
	require.NoError(t, err)
	custom := `<!doctype html><html><body><div id="app">custom</div></body></html>`
	attachFakeArtifact(t, eng, custom)
	v2, err := eng.AdoptTwinArtifact(ctx, tenant, user, false, run2.ID, TwinAdoptInput{
		SessionID: "sess-html", MessageID: "msg-html", ArtifactIndex: 0, HTML: custom,
	})
	require.NoError(t, err)
	scope2, err := eng.TwinVersionScope(ctx, tenant, user, false, v2.ID)
	require.NoError(t, err)
	require.False(t, scope2.SpecPresent)
	require.Contains(t, scope2.Warnings, "自定义 HTML 版本：没有受控 Scene Spec，发布需管理员审批")
}

func TestTwinSceneACL(t *testing.T) {
	ctx := context.Background()
	eng, _ := newTestEngine(t)
	const tenant = uint64(7)
	const user = "tester"
	const viewerUser = "viewer-user"
	dom, _ := seedTwinDomain(t, eng, tenant, user)
	addTwinReviewer(t, eng, tenant, dom.ID, "reviewer")
	addTwinGrant(t, eng, tenant, dom.ID, viewerUser, GrantViewer)

	scene, err := eng.CreateTwinScene(ctx, tenant, user, false, TwinSceneCreateInput{DomainID: dom.ID})
	require.NoError(t, err)
	// Draft: a domain viewer must not see it; the creator must.
	require.False(t, eng.twinCanViewScene(ctx, tenant, viewerUser, false, scene))
	require.True(t, eng.twinCanViewScene(ctx, tenant, user, false, scene))

	run, err := eng.StartTwinRun(ctx, tenant, user, false, scene.ID, TwinRunInput{
		SessionID: "sess-acl", AgentID: "agent-1", Prompt: "acl", Mode: TwinModeSpec,
	})
	require.NoError(t, err)
	html := twinTestHTML(t, twinTestSpec(scene.ID, dom.ID))
	attachFakeArtifact(t, eng, html)
	version, err := eng.AdoptTwinArtifact(ctx, tenant, user, false, run.ID, TwinAdoptInput{
		SessionID: "sess-acl", MessageID: "msg-acl", ArtifactIndex: 0, HTML: html,
	})
	require.NoError(t, err)
	_, err = eng.SubmitTwinVersion(ctx, tenant, user, false, version.ID)
	require.NoError(t, err)
	_, err = eng.ApproveTwinVersion(ctx, tenant, "reviewer", false, version.ID, "ok")
	require.NoError(t, err)
	_, err = eng.PublishTwinVersion(ctx, tenant, user, false, version.ID)
	require.NoError(t, err)

	// Published + domain_grant: a domain viewer can open it.
	scene, err = eng.repo.GetTwinScene(ctx, tenant, scene.ID)
	require.NoError(t, err)
	require.True(t, eng.twinCanViewScene(ctx, tenant, viewerUser, false, scene))
	require.NoError(t, func() error { _, err := eng.TwinDataForScene(ctx, tenant, viewerUser, false, scene.ID); return err }())

	// A viewer cannot change visibility or manage members.
	_, err = eng.SetTwinSceneVisibility(ctx, tenant, viewerUser, false, scene.ID, TwinVisibilitySceneACL)
	require.ErrorIs(t, err, ErrTwinForbidden)
	_, err = eng.GrantTwinScenePermission(ctx, tenant, viewerUser, false, scene.ID, TwinPermissionInput{SubjectID: viewerUser, Role: TwinACLViewer})
	require.ErrorIs(t, err, ErrTwinForbidden)

	// scene_acl narrows the scene to listed members.
	_, err = eng.SetTwinSceneVisibility(ctx, tenant, user, false, scene.ID, TwinVisibilitySceneACL)
	require.NoError(t, err)
	scene, _ = eng.repo.GetTwinScene(ctx, tenant, scene.ID)
	require.False(t, eng.twinCanViewScene(ctx, tenant, viewerUser, false, scene))
	_, err = eng.TwinDataForScene(ctx, tenant, viewerUser, false, scene.ID)
	require.ErrorIs(t, err, ErrTwinForbidden)

	perm, err := eng.GrantTwinScenePermission(ctx, tenant, user, false, scene.ID, TwinPermissionInput{
		SubjectID: viewerUser, SubjectName: "Viewer User", Role: TwinACLViewer,
	})
	require.NoError(t, err)
	require.NotEmpty(t, perm.ID)
	require.True(t, eng.twinCanViewScene(ctx, tenant, viewerUser, false, scene))
	_, err = eng.TwinDataForScene(ctx, tenant, viewerUser, false, scene.ID)
	require.NoError(t, err)

	perms, err := eng.ListTwinScenePermissions(ctx, tenant, user, false, scene.ID)
	require.NoError(t, err)
	require.Len(t, perms, 1)

	// editor ACL can also edit the scene (but still needs the domain viewer grant).
	_, err = eng.GrantTwinScenePermission(ctx, tenant, user, false, scene.ID, TwinPermissionInput{
		SubjectID: viewerUser, SubjectName: "Viewer User", Role: TwinACLEditor,
	})
	require.NoError(t, err)
	require.True(t, eng.twinCanEditScene(ctx, tenant, viewerUser, false, scene))

	require.NoError(t, eng.RevokeTwinScenePermission(ctx, tenant, user, false, scene.ID, perm.ID))
	require.False(t, eng.twinCanViewScene(ctx, tenant, viewerUser, false, scene))

	// private: only creator/admin, even with a domain grant.
	_, err = eng.SetTwinSceneVisibility(ctx, tenant, user, false, scene.ID, TwinVisibilityPrivate)
	require.NoError(t, err)
	scene, _ = eng.repo.GetTwinScene(ctx, tenant, scene.ID)
	require.False(t, eng.twinCanViewScene(ctx, tenant, viewerUser, false, scene))
	require.True(t, eng.twinCanViewScene(ctx, tenant, user, false, scene))
}
