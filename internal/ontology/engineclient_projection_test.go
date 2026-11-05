package ontology

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestIsolatedEngineProtocol(t *testing.T) {
	ctx := context.Background()
	receipt := ProjectionReceipt{Key: "tenant/key &secret", Generation: 3, VersionID: "v-id", Version: "v1.2.3", SnapshotHash: "snapshot", PayloadHash: "payload"}
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		switch r.URL.Path {
		case "/api/weknora/published/capabilities":
			require.Equal(t, http.MethodGet, r.Method)
			fmt.Fprint(w, `{"published_projection_v1":true}`)
		case "/api/weknora/published/replace":
			require.Equal(t, http.MethodPost, r.Method)
			var p ProjectionPackage
			require.NoError(t, json.NewDecoder(r.Body).Decode(&p))
			require.Equal(t, receipt.Key, p.Key)
			require.Equal(t, "private-schema", p.Domains[0].SchemaTTL)
			_ = json.NewEncoder(w).Encode(receipt)
		case "/api/weknora/published/status":
			require.Equal(t, http.MethodGet, r.Method)
			require.Equal(t, receipt.Key, r.URL.Query().Get("key"))
			_ = json.NewEncoder(w).Encode(receipt)
		case "/api/weknora/published/query":
			var q PublishedProjectionQuery
			require.NoError(t, json.NewDecoder(r.Body).Decode(&q))
			require.Equal(t, receipt, q.ProjectionReceipt)
			require.Equal(t, "d", q.DomainID)
			_ = json.NewEncoder(w).Encode(PublishedProjectionQueryResult{ProjectionReceipt: receipt, DomainID: "d", Columns: []string{"x"}, Rows: []map[string]any{{"x": "ok"}}, Total: 1})
		case "/api/weknora/workspace/validate":
			var q WorkspaceValidationRequest
			require.NoError(t, json.NewDecoder(r.Body).Decode(&q))
			require.Equal(t, "schema", q.SchemaTTL)
			require.Equal(t, "shapes", q.ShapesTTL)
			fmt.Fprint(w, `{"conforms":true,"validationMode":"data"}`)
		default:
			t.Errorf("forbidden legacy engine path: %s", r.URL.Path)
			w.WriteHeader(500)
		}
	}))
	defer srv.Close()
	c := NewEngineClient(srv.URL, time.Second)
	supported, err := c.PublishedCapabilities(ctx)
	require.NoError(t, err)
	require.True(t, supported)
	got, err := c.ReplacePublished(ctx, &ProjectionPackage{Key: receipt.Key, Domains: []ProjectionDomain{{SchemaTTL: "private-schema"}}})
	require.NoError(t, err)
	require.Equal(t, receipt, *got)
	got, err = c.PublishedStatus(ctx, receipt.Key)
	require.NoError(t, err)
	require.Equal(t, receipt, *got)
	result, err := c.QueryPublished(ctx, &PublishedProjectionQuery{ProjectionReceipt: receipt, DomainID: "d", Query: "SELECT ?x WHERE {}"})
	require.NoError(t, err)
	require.Equal(t, receipt, result.ProjectionReceipt)
	require.Equal(t, 1, result.Total)
	validation, err := c.ValidateWorkspace(ctx, &WorkspaceValidationRequest{SchemaTTL: "schema", ShapesTTL: "shapes"})
	require.NoError(t, err)
	require.Equal(t, "model_only", validation.ValidationMode)
	validation, err = c.ValidateWorkspace(ctx, &WorkspaceValidationRequest{SchemaTTL: "schema", ShapesTTL: "shapes", DataTTL: "data"})
	require.NoError(t, err)
	require.Equal(t, "data", validation.ValidationMode)
	require.Len(t, paths, 6)
}

func TestIsolatedEngineUnsupportedAndSafeErrors(t *testing.T) {
	for _, status := range []int{404, 501, 409, 500, 302} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			calls := 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				w.Header().Set("Location", "/legacy-secret")
				w.WriteHeader(status)
				fmt.Fprint(w, "private-engine-body api-key=secret")
			}))
			defer srv.Close()
			c := NewEngineClient(srv.URL, time.Second)
			_, err := c.ReplacePublished(context.Background(), &ProjectionPackage{Key: "private-key"})
			require.Error(t, err)
			require.NotContains(t, err.Error(), "private")
			require.NotContains(t, err.Error(), "secret")
			var protocolErr *EngineProtocolError
			require.ErrorAs(t, err, &protocolErr)
			require.Equal(t, status, protocolErr.StatusCode)
			require.Equal(t, status == 404 || status == 501, errors.Is(err, ErrEngineProtocolUnsupported))
			supported, err := c.PublishedCapabilities(context.Background())
			require.False(t, supported)
			if status == 404 || status == 501 {
				require.NoError(t, err)
			} else {
				require.Error(t, err)
			}
			require.Equal(t, 2, calls, "must not follow redirects or load fallback")
		})
	}
	for _, body := range []string{`{"private-secret":`, strings.Repeat(" ", engineProtocolBodyLimit) + `{}`} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, body) }))
		c := NewEngineClient(srv.URL, time.Second)
		_, err := c.PublishedStatus(context.Background(), "private-key")
		require.Error(t, err)
		require.NotContains(t, err.Error(), "private-secret")
		srv.Close()
	}
	requestCalls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestCalls++
		fmt.Fprint(w, `{}`)
	}))
	limited := NewEngineClient(srv.URL, time.Second)
	_, err := limited.ReplacePublished(context.Background(), &ProjectionPackage{Domains: []ProjectionDomain{{SchemaTTL: strings.Repeat("s", engineProtocolBodyLimit)}}})
	require.EqualError(t, err, "ontology engine: isolated request too large")
	require.Zero(t, requestCalls)
	srv.Close()
	c := NewEngineClient("http://private-secret.invalid", time.Second)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = c.QueryPublished(ctx, &PublishedProjectionQuery{Query: "secret-query"})
	require.Error(t, err)
	require.NotContains(t, err.Error(), "private-secret")
	require.NotContains(t, err.Error(), "secret-query")
}
