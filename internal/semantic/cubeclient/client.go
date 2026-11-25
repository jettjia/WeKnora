// Package cubeclient is a thin REST client for the Cube (cubejs/cube)
// semantic layer. WeKnora signs its own HS256 JWTs with CUBEJS_API_SECRET;
// the JWT payload minus iat/exp is the securityContext Cube exposes to
// contextToGroups / driverFactory / accessPolicy checks.
package cubeclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// SecurityContext is the identity embedded into every Cube request. Groups
// come from the caller's WeKnora data groups; Cube's accessPolicy decides
// which models/members/rows the identity may see.
type SecurityContext struct {
	Sub      string   `json:"sub,omitempty"`
	Groups   []string `json:"groups,omitempty"`
	TenantID uint64   `json:"tenant_id,omitempty"`
	// Governed identity fields are optional for legacy requests. GovernedLoad
	// requires a model version, artifact, policy revision, binding revision and effective hash.
	ModelVersionID  string `json:"model_version_id,omitempty"`
	ArtifactID      string `json:"artifact_id,omitempty"`
	PolicyRevision  string `json:"policy_revision,omitempty"`
	BindingRevision string `json:"binding_revision,omitempty"`
	EffectiveHash   string `json:"effective_hash,omitempty"`
}

// Client talks to the Cube REST API (base URL ending in /cubejs-api/v1).
type Client struct {
	endpoint string
	secret   string
	http     *http.Client
}

// New builds a client. endpoint example: http://cube:4000/cubejs-api/v1
func New(endpoint, secret string, timeout time.Duration) *Client {
	if timeout <= 0 {
		timeout = 120 * time.Second
	}
	return &Client{
		endpoint: strings.TrimRight(endpoint, "/"),
		secret:   secret,
		http:     &http.Client{Timeout: timeout},
	}
}

// sign issues a short-lived JWT whose payload is the securityContext.
func (c *Client) sign(secCtx SecurityContext) (string, error) {
	claims := jwt.MapClaims{
		"iat": time.Now().UTC().Unix(),
		"exp": time.Now().UTC().Add(time.Hour).Unix(),
	}
	if secCtx.Sub != "" {
		claims["sub"] = secCtx.Sub
	}
	if len(secCtx.Groups) > 0 {
		claims["groups"] = secCtx.Groups
	}
	if secCtx.TenantID != 0 {
		claims["tenant_id"] = secCtx.TenantID
	}
	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(c.secret))
}

// do performs an authenticated request and decodes the JSON response.
func (c *Client) do(ctx context.Context, _, path string, query url.Values, body any, out any) error {
	if c.endpoint == "" {
		return fmt.Errorf("cube not configured (CUBE_API_URL / CUBEJS_API_SECRET)")
	}
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rdr = bytes.NewReader(b)
	}
	u := c.endpoint + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	token, err := c.sign(SecurityContextFromContext(ctx))
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, rdr)
	if err != nil {
		return err
	}
	if body != nil {
		req.Method = http.MethodPost
	}
	req.Header.Set("Authorization", token)
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("cube request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 400 {
		// Cube returns {"error": "..."} with a human-readable message.
		var errResp struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(data, &errResp) == nil && errResp.Error != "" {
			return fmt.Errorf("cube error: %s", errResp.Error)
		}
		return fmt.Errorf("cube request failed: HTTP %d: %s", resp.StatusCode, truncate(string(data), 512))
	}
	if out != nil {
		if err := json.Unmarshal(data, out); err != nil {
			return fmt.Errorf("cube response parse failed: %w", err)
		}
	}
	return nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

// MetaCube is one entry of /v1/meta.
type MetaCube struct {
	Name        string          `json:"name"`
	Title       string          `json:"title"`
	Description string          `json:"description"`
	Type        string          `json:"type"` // "cube" or "view"
	Measures    []MetaMember    `json:"measures"`
	Dimensions  []MetaMember    `json:"dimensions"`
	Segments    []MetaMember    `json:"segments"`
	Joins       json.RawMessage `json:"joins,omitempty"`
}

// MetaMember is one measure/dimension/segment in the meta response.
type MetaMember struct {
	Name        string `json:"name"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Type        string `json:"type"`
	// AggType is the aggregation of a measure (sum/count/avg/...).
	AggType string `json:"aggType,omitempty"`
	// Meta carries model-level custom metadata.
	Meta map[string]interface{} `json:"meta,omitempty"`
}

// MetaResponse is the /v1/meta envelope.
type MetaResponse struct {
	Cubes []MetaCube `json:"cubes"`
}

// Meta fetches the compiled model metadata under the caller's identity.
func (c *Client) Meta(ctx context.Context) (*MetaResponse, error) {
	var out MetaResponse
	if err := c.do(ctx, http.MethodGet, "/meta", nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Query is the Cube query JSON (measures/dimensions/timeDimensions/filters/...).
type Query map[string]interface{}

// LoadResponse is the /v1/load envelope.
type LoadResponse struct {
	Data       []map[string]interface{} `json:"data"`
	Annotation json.RawMessage          `json:"annotation,omitempty"`
	Error      string                   `json:"error,omitempty"`
	// GeneratedSQL is the SQL that Cube generated for this query
	// (populated by a follow-up /v1/sql dry-run; not part of /v1/load response).
	GeneratedSQL []string `json:"generated_sql,omitempty"`
}

// Load executes a query and returns its rows. The securityContext embedded
// in the JWT decides visibility: accessPolicy denials surface as empty
// results for the affected members — see service.WarnDenied for the
// explicit-denial hint used by the studio and agent tools.
func (c *Client) Load(ctx context.Context, q Query) (*LoadResponse, error) {
	var out LoadResponse
	if err := c.do(ctx, http.MethodPost, "/load", nil, map[string]interface{}{"query": q}, &out); err != nil {
		return nil, err
	}
	if out.Error != "" {
		return nil, fmt.Errorf("cube error: %s", out.Error)
	}
	return &out, nil
}

// SQLResponse is the /v1/sql envelope (dry-run: generated SQL, never executed).
type SQLResponse struct {
	SQL   []string          `json:"sql"`
	Order map[string]string `json:"order,omitempty"`
	Error string            `json:"error,omitempty"`
}

// SQL dry-runs a query and returns the generated SQL without executing it.
func (c *Client) SQL(ctx context.Context, q Query) (*SQLResponse, error) {
	var out SQLResponse
	if err := c.do(ctx, http.MethodPost, "/sql", nil, map[string]interface{}{"query": q}, &out); err != nil {
		return nil, err
	}
	if out.Error != "" {
		return nil, fmt.Errorf("cube error: %s", out.Error)
	}
	return &out, nil
}

// Ping verifies endpoint reachability (config self-check).
//
// It uses Cube's unauthenticated /readyz probe instead of an authenticated
// /meta call. Health is a transport question: /meta requires a securityContext
// with a subject, which a module-level self-check legitimately does not have —
// signing an empty identity there produced a token no runtime could accept, so
// the studio always reported "Cube unavailable" whenever auth was enforced.
func (c *Client) Ping(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	endpoint, err := url.Parse(c.endpoint)
	if err != nil || endpoint.Host == "" || (endpoint.Scheme != "http" && endpoint.Scheme != "https") ||
		endpoint.User != nil || endpoint.RawQuery != "" || endpoint.Fragment != "" || c.http == nil {
		return errors.New("cube client not configured")
	}
	// endpoint is .../cubejs-api/v1; the health probe lives at the server root.
	healthURL := endpoint.Scheme + "://" + endpoint.Host + strings.TrimSuffix(endpoint.Path, "/cubejs-api/v1") + "/readyz"
	client := *c.http
	client.CheckRedirect = func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, healthURL, nil)
	if err != nil {
		return errors.New("cube request failed")
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("cube request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("cube not ready: status %d", resp.StatusCode)
	}
	return nil
}

// WaitUntilCompiledVerify polls /v1/meta until the model appears AND the
// verify callback returns true. The callback receives each /v1/meta response,
// allowing the caller to compare fingerprints against the expected NEW
// definition without making duplicate Meta calls.
func (c *Client) WaitUntilCompiledVerify(
	ctx context.Context,
	modelName string,
	verify func(meta *MetaResponse) bool,
	timeout time.Duration,
) error {
	deadline := time.Now().Add(timeout)
	for {
		meta, err := c.Meta(ctx)
		if err == nil && verify(meta) {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("model %s compile poll timeout (%s); "+
				"the model may have failed to update, check Cube logs", modelName, timeout)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

// WaitUntilRemoved polls /v1/meta until the model disappears. Unpublish is a
// governance operation: the DB status must not move to draft while Cube can
// still compile and serve the old model.
func (c *Client) WaitUntilRemoved(ctx context.Context, modelName string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		meta, err := c.Meta(ctx)
		found := false
		if err == nil {
			for _, cube := range meta.Cubes {
				if cube.Name == modelName {
					found = true
					break
				}
			}
		}
		if err == nil && !found {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("model %s unpublish poll timeout (%s); Cube still serves a stale schema", modelName, timeout)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

// ---- securityContext plumbing through request context ----

type secCtxKeyType struct{}

// WithSecurityContext stores the caller identity for this request.
func WithSecurityContext(ctx context.Context, sec SecurityContext) context.Context {
	return context.WithValue(ctx, secCtxKeyType{}, sec)
}

// SecurityContextFromContext extracts the caller identity (zero value if
// absent — Cube then applies its default-deny accessPolicy).
func SecurityContextFromContext(ctx context.Context) SecurityContext {
	if v, ok := ctx.Value(secCtxKeyType{}).(SecurityContext); ok {
		return v
	}
	return SecurityContext{}
}
