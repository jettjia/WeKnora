package ontology

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestEngineClientAPIKeyAllProtocols(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		require.Equal(t, "fixture-secret", r.Header.Get("X-API-Key"))
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, "capabilities") {
			_, _ = w.Write([]byte(`{"published_projection_v1":true}`))
		} else {
			_, _ = w.Write([]byte(`{"name":"engine","capabilities":{}}`))
		}
	}))
	defer srv.Close()
	e, err := NewEngine(Config{EngineURL: srv.URL, Timeout: time.Second, EngineAPIKey: "fixture-secret"}, nil)
	require.NoError(t, err)
	_, err = e.ec.Health(context.Background())
	require.NoError(t, err)
	ready, err := e.ec.PublishedCapabilities(context.Background())
	require.NoError(t, err)
	require.True(t, ready)
	require.EqualValues(t, 2, calls.Load())
	raw, err := json.Marshal(e.cfg)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "fixture-secret")
	t.Setenv("ONTOLOGY_ENGINE_API_KEY", "loaded-dummy")
	require.Equal(t, "loaded-dummy", LoadConfig().EngineAPIKey)
}

func TestEngineClientCredentialsNeverRedirectOrEscape(t *testing.T) {
	var leaked atomic.Int32
	dst := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { leaked.Add(1) }))
	defer dst.Close()
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, dst.URL, http.StatusTemporaryRedirect)
	}))
	defer src.Close()
	for _, isolated := range []bool{false, true} {
		client := NewEngineClientWithAPIKey(src.URL, time.Second, "fixture-secret")
		var err error
		if isolated {
			_, err = client.PublishedCapabilities(context.Background())
		} else {
			_, err = client.Health(context.Background())
		}
		require.Error(t, err)
		require.NotContains(t, err.Error(), "fixture-secret")
		require.NotContains(t, err.Error(), dst.URL)
	}
	require.Zero(t, leaked.Load())
	errorServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
		_, _ = w.Write([]byte("business-canary source SQL fixture-secret"))
	}))
	defer errorServer.Close()
	client := NewEngineClientWithAPIKey(errorServer.URL, time.Second, "fixture-secret")
	_, err := client.Health(context.Background())
	require.Error(t, err)
	require.NotContains(t, err.Error(), "canary")
	require.NotContains(t, err.Error(), "fixture-secret")
	client.http.Transport = engineAuthFailTransport{}
	_, err = client.Health(context.Background())
	require.Error(t, err)
	require.NotContains(t, err.Error(), "secret")
}

type engineAuthFailTransport struct{}

func (engineAuthFailTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("secret endpoint credentials business-canary")
}
