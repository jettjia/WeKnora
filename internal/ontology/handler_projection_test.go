package ontology

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestProjectionHandlerTenantMetadataAndErrors(t *testing.T) {
	r, eng := newTestRouter(t)
	require.NoError(t, eng.repo.DB().AutoMigrate(&ProjectionState{}))
	state := ProjectionState{TenantID: 7, Key: "release-7", Generation: 4, VersionID: "v4", Version: "v1.3.0", SnapshotHash: "snapshot", PayloadHash: "payload", ConfirmedGeneration: 3, Status: "degraded", ErrorCode: "unavailable"}
	require.NoError(t, eng.repo.DB().Create(&state).Error)
	require.NoError(t, eng.repo.DB().Create(&ProjectionState{TenantID: 8, Key: "other-tenant-private", Status: "synced"}).Error)
	w, out := doGET(r, "/api/v1/ontology/projection/status?key=other-tenant-private")
	require.Equal(t, 200, w.Code)
	require.Equal(t, "release-7", out["key"])
	require.Equal(t, float64(4), out["generation"])
	require.Equal(t, "unavailable", out["errorCode"])
	require.NotContains(t, w.Body.String(), "other-tenant-private")
	require.NotContains(t, out, "tenantId")
	require.NotContains(t, out, "domains")
	require.NoError(t, eng.repo.DB().Where("tenant_id = ?", 7).Delete(&ProjectionState{}).Error)
	w, _ = doGET(r, "/api/v1/ontology/projection/status")
	require.Equal(t, 404, w.Code)
	require.NoError(t, eng.repo.DB().Migrator().DropTable(&ProjectionState{}))
	w, out = doGET(r, "/api/v1/ontology/projection/status")
	require.Equal(t, 500, w.Code)
	require.Equal(t, false, out["success"])
	require.Equal(t, map[string]any{
		"code":    float64(apperrors.ErrInternalServer),
		"message": "projection_status_unavailable",
		"details": nil,
	}, out["error"])
	require.NotContains(t, w.Body.String(), "SQL")
}

func TestProjectionHandlerRetryReturnsUnsupportedState(t *testing.T) {
	r, eng := newTestRouter(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/api/weknora/published/capabilities", r.URL.Path)
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprint(w, "private-engine-secret")
	}))
	defer srv.Close()
	eng.ec = NewEngineClient(srv.URL, time.Second)
	_, err := eng.CreateDomain(context.Background(), 7, "tester", &Domain{Name: "Release"})
	require.NoError(t, err)
	published, err := eng.Publish(context.Background(), 7, "tester", "release")
	require.NoError(t, err)
	require.True(t, published.Published)
	w, out := doPOST(r, "/api/v1/ontology/projection/retry")
	require.Equal(t, 200, w.Code)
	require.Equal(t, "unsupported", out["status"])
	require.Equal(t, "unsupported", out["errorCode"])
	require.NotContains(t, w.Body.String(), "private-engine-secret")
}

func TestProjectionRoutesViewerReadAdminRetryAndUnauthorized(t *testing.T) {
	_, eng := newTestRouter(t)
	require.NoError(t, eng.repo.DB().AutoMigrate(&ProjectionState{}))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `{"published_projection_v1":false}`) }))
	defer srv.Close()
	eng.ec = NewEngineClient(srv.URL, time.Second)
	pass := func(c *gin.Context) { c.Next() }
	adminCalls := 0
	admin := func(c *gin.Context) { adminCalls++; c.AbortWithStatus(http.StatusForbidden) }
	r := gin.New()
	registerRoutes(r.Group("/api/v1", func(c *gin.Context) { c.Set(types.TenantIDContextKey.String(), uint64(7)); c.Next() }), NewHandler(eng), pass, pass, admin)
	w, _ := doGET(r, "/api/v1/ontology/projection/status")
	require.Equal(t, 404, w.Code)
	require.Equal(t, 0, adminCalls)
	w, _ = doPOST(r, "/api/v1/ontology/projection/retry")
	require.Equal(t, 403, w.Code)
	require.Equal(t, 1, adminCalls)
	anonymous := gin.New()
	registerRoutes(anonymous.Group("/api/v1"), NewHandler(eng), pass, pass, pass)
	w, _ = doGET(anonymous, "/api/v1/ontology/projection/status")
	require.Equal(t, 401, w.Code)
	w, _ = doPOST(anonymous, "/api/v1/ontology/projection/retry")
	require.Equal(t, 401, w.Code)
}
