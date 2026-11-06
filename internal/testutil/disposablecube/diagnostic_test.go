//go:build disposable_db

package disposablecube

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/semantic/cubeclient"
	"github.com/golang-jwt/jwt/v5"
)

// Test-only diagnostics duplicate the fixed synthetic query on the verified
// owned endpoint. Production clients continue to withhold upstream error text.
func diagnoseSyntheticQuery(t *testing.T, f *Fixture, ctx context.Context, member string) {
	t.Helper()
	if err := f.Verify(ctx); err != nil {
		return
	}
	sec := cubeclient.SecurityContextFromContext(ctx)
	now := time.Now().Unix()
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{"sub": sec.Sub, "tenant_id": sec.TenantID, "groups": sec.Groups, "iss": "weknora-ontology", "aud": "weknora-cube", "iat": now, "exp": now + 120}).SignedString([]byte(f.secret))
	if err != nil {
		return
	}
	body, _ := json.Marshal(map[string]any{"query": map[string]any{"measures": []string{member}, "limit": 100}})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://127.0.0.1:"+strconv.Itoa(f.cube.hostPort)+"/cubejs-api/v1/load", bytes.NewReader(body))
	if err != nil {
		return
	}
	req.Header.Set("Authorization", token)
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, 65536))
	if err != nil {
		return
	}
	var envelope struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(data, &envelope) != nil {
		return
	}
	for _, line := range cubeFailureLines("Error: "+envelope.Error, f.secret, f.rootPassword, f.readerPassword) {
		t.Log("owned synthetic Cube response: " + line)
	}
}
