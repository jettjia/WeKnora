package ontology

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/semantic/cubeclient"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func cubeHandlerRouter(e *Engine, tenantID uint64, userID string) *gin.Engine {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	auth := func(c *gin.Context) {
		c.Set(types.TenantIDContextKey.String(), tenantID)
		c.Set(types.UserIDContextKey.String(), userID)
		c.Next()
	}
	pass := func(c *gin.Context) { c.Next() }
	registerRoutes(router.Group("/api/v1", auth), NewHandler(e), pass, pass, pass)
	return router
}

func TestCubeFailureDiagnosticUsesSafeCodes(t *testing.T) {
	class, code := cubeFailureDiagnostic(problem(&QueryProblem{
		Class: ProblemUpstream, Code: "cube_load_failed",
		Message: "driver error password=do-not-log SELECT private_table",
	}))
	require.Equal(t, ProblemUpstream, class)
	require.Equal(t, "cube_load_failed", code)
	require.NotContains(t, code, "do-not-log")

	class, code = cubeFailureDiagnostic(errors.New("driver error password=do-not-log"))
	require.Equal(t, ProblemUpstream, class)
	require.Equal(t, "cube_unavailable", code)
	require.NotContains(t, code, "do-not-log")

	class, code = cubeFailureDiagnostic(forbidden("private authorization detail"))
	require.Equal(t, ProblemAuthorization, class)
	require.Equal(t, "cube_access_denied", code)
}

func TestCubeHandlerStrictDecode(t *testing.T) {
	good := `{"kind":"detail","objectId":"object","attributeIds":["id"],"limit":5}`
	var query CubeBusinessQuery
	require.NoError(t, decodeCubeHTTPRequest([]byte(good), &query))
	require.NoError(t, decodeCubeHTTPRequest([]byte(`{"kind":"aggregate","objectId":"object","metricIds":["m"],"timeDimension":{"attributeId":"date","dateRange":["2026-01-01","2026-01-02"],"granularity":"day"}}`), &query))
	for _, raw := range []string{
		`null`, `[]`, `{}`, good + `{}`,
		strings.Replace(good, `"limit":5`, `"limit":5,"limit":6`, 1),
		strings.Replace(good, `"limit":5`, `"Limit":5`, 1),
		strings.Replace(good, `"limit":5`, `"limit":null`, 1),
		strings.Replace(good, `"limit":5`, `"limit":"5"`, 1),
		strings.Replace(good, `"limit":5`, `"limit":1.2`, 1),
		strings.Replace(good, `"id"`, `null`, 1),
		strings.Replace(good, `"attributeIds":["id"]`, `"attributeIds":{}`, 1),
		strings.Replace(good, `"limit":5`, `"sql":"private-canary"`, 1),
		strings.Replace(good, `"limit":5`, `"securityContext":{}`, 1),
		strings.Replace(good, `"limit":5`, `"versionId":"old"`, 1),
		strings.Replace(good, `"limit":5`, `"timeDimension":null`, 1),
		strings.Replace(good, `"limit":5`, `"filters":[{"attributeId":"id","operator":"equals","values":[null]}]`, 1),
		strings.Replace(good, `"limit":5`, `"order":[{"memberId":"id","direction":"asc","direction":"desc"}]`, 1),
		strings.Replace(good, `"limit":5`, `"timeDimension":{"attributeId":"date","raw":"private-canary"}`, 1),
		strings.Repeat(" ", cubeHTTPBodyLimit) + good,
	} {
		err := decodeCubeHTTPRequest([]byte(raw), &query)
		require.ErrorIs(t, err, ErrInvalid, raw)
		require.NotContains(t, err.Error(), "private-canary")
	}
	var mapping CubeObjectMappingDefinition
	require.NoError(t, decodeCubeHTTPRequest([]byte(`{"primaryKeyAttributeIds":["id"],"metrics":[],"joins":[]}`), &mapping))
	var policy CubePolicyDefinition
	goodPolicy := `{"format":1,"attributeIds":["id"],"metricIds":[],"allowAll":true,"filters":[]}`
	require.NoError(t, decodeCubeHTTPRequest([]byte(goodPolicy), &policy))
	for _, bad := range []string{
		strings.Replace(goodPolicy, `"metricIds":[]`, `"metricIds":null`, 1),
		strings.Replace(goodPolicy, `"allowAll":true`, `"allowAll":true,"allowAll":false`, 1),
		strings.Replace(goodPolicy, `"filters":[]`, `"filters":[],"subjectUserId":"other"`, 1),
	} {
		require.Error(t, decodeCubeHTTPRequest([]byte(bad), &policy))
	}
}

func TestCubeHandlerAuthoringGatesAndShape(t *testing.T) {
	e, r, object, attrs, _ := cubeMappingFixture(t)
	e.cfg.EnforceDomainGrants = false
	require.NoError(t, r.DB().Model(&Domain{}).Where("id = ?", object.DomainID).Update("status", StatusActive).Error)
	for user, role := range map[string]string{"editor": GrantEditor, "viewer": GrantViewer} {
		require.NoError(t, r.DB().Create(&Grant{ID: newID(), TenantID: 7, DomainID: object.DomainID, SubjectType: SubjectUser, SubjectID: user, Role: role}).Error)
	}
	path := "/api/v1/ontology/objects/" + object.ID
	definition := cubeDefinition(attrs)
	policy := CubePolicyDefinition{Format: 1, AttributeIDs: []string{attrs[0].ID}, MetricIDs: []string{}, AllowAll: true, Filters: []CubeRowFilter{}}
	for user, status := range map[string]int{"owner": 200, "editor": 200, "viewer": 403, "stranger": 403, "": 401} {
		t.Run(user+"-mapping", func(t *testing.T) {
			router := cubeHandlerRouter(e, 7, user)
			w, out := doGET(router, path+"/cube-mapping")
			require.Equal(t, status, w.Code, out)
			if status != 200 {
				require.NotContains(t, out, "definition")
			}
			w, out = doJSON(router, http.MethodPut, path+"/cube-mapping", definition)
			require.Equal(t, status, w.Code, out)
		})
	}
	for user, status := range map[string]int{"owner": 200, "editor": 403, "viewer": 403} {
		w, out := doJSON(cubeHandlerRouter(e, 7, user), http.MethodPut, path+"/cube-policies/viewer", policy)
		require.Equal(t, status, w.Code, out)
	}
	w, out := doGET(cubeHandlerRouter(e, 8, "owner"), path+"/cube-mapping")
	require.Equal(t, 404, w.Code, out)
}

func TestCubeHandlerQueryScopePinnedAndSanitized(t *testing.T) {
	e, r, view, fake := cubeQueryFixture(t)
	e.cfg.EnforceDomainGrants = false
	router := cubeHandlerRouter(e, publishedTestTenant, "reader")
	body := map[string]any{"kind": "detail", "objectId": "order", "attributeIds": []string{"title"}, "limit": 5}
	path := "/api/v1/ontology/domains/sales/cube-query"
	w, out := doJSON(router, http.MethodPost, path, body)
	require.Equal(t, 200, w.Code, out)
	require.NotContains(t, out, "sql")
	require.Equal(t, view.VersionID(), out["metadata"].(map[string]any)["modelVersionId"])
	require.NotContains(t, w.Body.String(), "never-return")
	require.NotContains(t, w.Body.String(), "rogue.member")
	require.Equal(t, 1, fake.calls)
	// Granting another requested domain cannot make this object's domain match.
	require.NoError(t, r.DB().Create(&Domain{ID: "other", TenantID: publishedTestTenant, Name: "Other", Status: StatusActive}).Error)
	require.NoError(t, r.DB().Create(&Grant{ID: newID(), TenantID: publishedTestTenant, DomainID: "other", SubjectType: SubjectUser, SubjectID: "reader", Role: GrantViewer}).Error)
	w, out = doJSON(router, http.MethodPost, "/api/v1/ontology/domains/other/cube-query", body)
	require.Equal(t, 400, w.Code, out)
	require.Equal(t, 1, fake.calls)
	w, out = doJSON(router, http.MethodPost, path+"?versionId=old", body)
	require.Equal(t, 400, w.Code, out)
	fake.load = func(context.Context, cubeclient.GovernedQuery) (*cubeclient.GovernedLoadResponse, error) {
		return nil, errors.New("SELECT private-canary password=private-canary")
	}
	w, out = doJSON(router, http.MethodPost, path, body)
	require.Equal(t, 400, w.Code, out)
	require.NotContains(t, w.Body.String(), "private-canary")
	// Mandatory route gate remains active with legacy enforcement disabled.
	require.NoError(t, r.DB().Where("domain_id = ? AND subject_id = ?", "sales", "reader").Delete(&Grant{}).Error)
	w, out = doJSON(router, http.MethodPost, path, body)
	require.Equal(t, 403, w.Code, out)
	require.Equal(t, 2, fake.calls)
}

func TestCubeHandlerStrictRESTAndSafeErrors(t *testing.T) {
	for _, tc := range []struct {
		err    error
		status int
	}{{errors.New("scanner private-canary SELECT password"), 500}, {invalidInput("private-canary"), 400}, {forbidden("private-canary"), 403}, {ErrNotFound, 404}} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		(&Handler{}).failCube(c, tc.err)
		require.Equal(t, tc.status, w.Code)
		require.NotContains(t, w.Body.String(), "private-canary")
	}
	e, _, _, fake := cubeQueryFixture(t)
	router := cubeHandlerRouter(e, publishedTestTenant, "reader")
	for _, body := range []string{
		`{"kind":"detail","objectId":"order","objectId":"other","attributeIds":["title"]}`,
		`{"kind":"detail","objectId":"order","attributeIds":["title"],"sql":"private-canary"}`,
		`{"kind":"detail","objectId":"order","attributeIds":[null]}`,
	} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/v1/ontology/domains/sales/cube-query", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(w, req)
		require.Equal(t, 400, w.Code)
		var out map[string]any
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &out))
		require.Equal(t, false, out["success"])
		require.Equal(t, map[string]any{
			"code":    float64(apperrors.ErrValidation),
			"message": "invalid_cube_request",
			"details": nil,
		}, out["error"])
	}
	require.Zero(t, fake.calls)
}
