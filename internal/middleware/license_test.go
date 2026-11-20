package middleware

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

type fakeLicenseService struct {
	allowed bool
}

func (f *fakeLicenseService) Status(ctx context.Context) types.LicenseStatus {
	return types.LicenseStatus{}
}
func (f *fakeLicenseService) Allowed() bool { return f.allowed }
func (f *fakeLicenseService) TouchHeartbeat(ctx context.Context, now time.Time) {
}
func (f *fakeLicenseService) Import(ctx context.Context, code string) (*types.LicenseStatus, error) {
	return nil, nil
}
func (f *fakeLicenseService) EnsureEnvImport(ctx context.Context) {}

func newGateRouter(svc interfaces.LicenseService) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(LicenseGate(svc))
	r.GET("/health", func(c *gin.Context) { c.JSON(200, gin.H{"status": "ok"}) })
	r.GET("/api/v1/license/status", func(c *gin.Context) { c.JSON(200, gin.H{"success": true}) })
	r.GET("/api/v1/knowledge-bases", func(c *gin.Context) { c.JSON(200, gin.H{"success": true}) })
	return r
}

func TestLicenseGateBlocksWhenUnlicensed(t *testing.T) {
	r := newGateRouter(&fakeLicenseService{allowed: false})
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/knowledge-bases", nil))
	require.Equal(t, http.StatusForbidden, w.Code)

	var body map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	errObj := body["error"].(map[string]any)
	require.EqualValues(t, int(apperrors.ErrLicenseRequired), errObj["code"])
}

func TestLicenseGateAllowlistPassesWhenLocked(t *testing.T) {
	r := newGateRouter(&fakeLicenseService{allowed: false})
	for _, path := range []string{"/health", "/api/v1/license/status"} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		require.Equal(t, http.StatusOK, w.Code, path)
	}
}

func TestLicenseGatePassesWhenLicensed(t *testing.T) {
	r := newGateRouter(&fakeLicenseService{allowed: true})
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/knowledge-bases", nil))
	require.Equal(t, http.StatusOK, w.Code)
}
