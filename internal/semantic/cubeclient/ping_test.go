package cubeclient

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The studio header reports Cube health from Engine.Info, which calls Ping.
// Ping must not require an authenticated securityContext: a module-level
// self-check has no subject, so probing /meta made every deployment with
// enforced auth report "Cube unavailable".
func TestPingUsesUnauthenticatedReadyz(t *testing.T) {
	var sawAuth string
	var path string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		sawAuth = r.Header.Get("Authorization")
		if r.URL.Path != "/readyz" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	c := New(srv.URL+"/cubejs-api/v1", "test-secret-key", 0)
	if err := c.Ping(context.Background()); err != nil {
		t.Fatalf("ping: %v", err)
	}
	if path != "/readyz" {
		t.Fatalf("health probe hit %q, want /readyz", path)
	}
	if sawAuth != "" {
		t.Fatalf("health probe must not send a token, got %q", sawAuth)
	}
}

func TestPingReportsNotReady(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()

	c := New(srv.URL+"/cubejs-api/v1", "test-secret-key", 0)
	err := c.Ping(context.Background())
	if err == nil || !strings.Contains(err.Error(), "not ready") {
		t.Fatalf("want not-ready error, got %v", err)
	}
}

func TestPingRespectsCancelledContext(t *testing.T) {
	c := New("http://127.0.0.1:1/cubejs-api/v1", "test-secret-key", 0)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := c.Ping(ctx); err == nil {
		t.Fatal("cancelled context must not report ready")
	}
}