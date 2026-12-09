package ontology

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
	"sync"
	"time"
)

// EngineClient speaks to the semantica engine (docker-compose.ontology.yml,
// `python -m semantica.server`). The engine is stateless and the PG data is
// authoritative: every call degrades gracefully — an offline engine never
// blocks modeling CRUD, it only removes engine-grade validation/health/trace.
type EngineClient struct {
	baseURL string
	http    *http.Client
	apiKey  string

	mu        sync.RWMutex
	offlineAt *time.Time // last failed health probe, surfaced as degradation
}

// NewEngineClient builds a client for the engine base URL (no trailing slash).
func NewEngineClient(baseURL string, timeout time.Duration) *EngineClient {
	return NewEngineClientWithAPIKey(baseURL, timeout, "")
}

// NewEngineClientWithAPIKey keeps deployment credentials in the client only.
// Redirects are refused even without a key: model payloads must not be forwarded.
func NewEngineClientWithAPIKey(baseURL string, timeout time.Duration, apiKey string) *EngineClient {
	return &EngineClient{
		baseURL: strings.TrimRight(baseURL, "/"), apiKey: apiKey,
		http: &http.Client{Timeout: timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}
}

// Degraded reports whether the engine is currently unreachable.
func (c *EngineClient) Degraded() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.offlineAt != nil
}

func (c *EngineClient) markOffline() {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	c.offlineAt = &now
}

func (c *EngineClient) markOnline() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.offlineAt = nil
}

// do performs a JSON round trip against the engine.
func (c *EngineClient) do(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		raw, err := json.Marshal(in)
		if err != nil {
			return errors.New("ontology engine: request encoding failed")
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, body)
	if err != nil {
		return errors.New("ontology engine: request invalid")
	}
	req.Header.Set("Content-Type", "application/json")
	if c.apiKey != "" {
		req.Header.Set("X-API-Key", c.apiKey)
	}
	client := *c.http
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		c.markOffline()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("ontology engine: transport unavailable")
	}
	defer resp.Body.Close()
	c.markOnline()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return &EngineProtocolError{StatusCode: resp.StatusCode}
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, engineProtocolBodyLimit+1))
	if err != nil {
		return errors.New("ontology engine: response read failed")
	}
	if len(raw) > engineProtocolBodyLimit {
		return errors.New("ontology engine: response too large")
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			return errors.New("ontology engine: response invalid")
		}
	}
	return nil
}

func truncate(b []byte, n int) string {
	if len(b) > n {
		return string(b[:n]) + "…"
	}
	return string(b)
}

// ErrEngineProtocolUnsupported identifies an engine without the isolated protocol.
var ErrEngineProtocolUnsupported = errors.New("ontology engine: isolated protocol unsupported")

// EngineProtocolError exposes only an HTTP status, never the response or request.
type EngineProtocolError struct{ StatusCode int }

func (e *EngineProtocolError) Error() string {
	return fmt.Sprintf("ontology engine: isolated protocol HTTP %d", e.StatusCode)
}

func (e *EngineProtocolError) Is(target error) bool {
	return target == ErrEngineProtocolUnsupported && (e.StatusCode == http.StatusNotFound || e.StatusCode == http.StatusNotImplemented)
}

const engineProtocolBodyLimit = 32 << 20

// doIsolated deliberately does not change legacy calls. All failure messages are
// fixed: transports and decoders may embed URLs, credentials or model content.
func (c *EngineClient) doIsolated(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		raw, err := json.Marshal(in)
		if err != nil {
			return errors.New("ontology engine: isolated request encoding failed")
		}
		if len(raw) > engineProtocolBodyLimit {
			return errors.New("ontology engine: isolated request too large")
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, body)
	if err != nil {
		return errors.New("ontology engine: isolated request invalid")
	}
	req.Header.Set("Content-Type", "application/json")
	if c.apiKey != "" {
		req.Header.Set("X-API-Key", c.apiKey)
	}
	// Do not follow redirects with unpublished workspace/model payloads.
	client := *c.http
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		c.markOffline()
		return errors.New("ontology engine: isolated transport unavailable")
	}
	defer resp.Body.Close()
	c.markOnline()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return &EngineProtocolError{StatusCode: resp.StatusCode}
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, engineProtocolBodyLimit+1))
	if err != nil {
		return errors.New("ontology engine: isolated response read failed")
	}
	if len(raw) > engineProtocolBodyLimit {
		return errors.New("ontology engine: isolated response too large")
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			return errors.New("ontology engine: isolated response invalid")
		}
	}
	return nil
}

// PublishedCapabilities explicitly reports old engines as unsupported, never
// falling back to /api/ontology/load or any shared registry.
func (c *EngineClient) PublishedCapabilities(ctx context.Context) (bool, error) {
	var out map[string]bool
	if err := c.doIsolated(ctx, http.MethodGet, "/api/weknora/published/capabilities", nil, &out); err != nil {
		if errors.Is(err, ErrEngineProtocolUnsupported) {
			return false, nil
		}
		return false, err
	}
	return out[publishedProjectionCapability], nil
}

func (c *EngineClient) ReplacePublished(ctx context.Context, pkg *ProjectionPackage) (*ProjectionReceipt, error) {
	var out ProjectionReceipt
	if err := c.doIsolated(ctx, http.MethodPost, "/api/weknora/published/replace", pkg, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *EngineClient) PublishedStatus(ctx context.Context, key string) (*ProjectionReceipt, error) {
	var out ProjectionReceipt
	if err := c.doIsolated(ctx, http.MethodGet, "/api/weknora/published/status?key="+url.QueryEscape(key), nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *EngineClient) QueryPublished(ctx context.Context, query *PublishedProjectionQuery) (*PublishedProjectionQueryResult, error) {
	var out PublishedProjectionQueryResult
	if err := c.doIsolated(ctx, http.MethodPost, "/api/weknora/published/query", query, &out); err != nil {
		return nil, err
	}
	if out.Rows == nil {
		out.Rows = []map[string]any{}
	}
	return &out, nil
}

// AlignEntities runs semantica.deduplication in the published engine worker.
func (c *EngineClient) AlignEntities(
	ctx context.Context, req *AlignmentEngineRequest,
) (*AlignmentEngineResponse, error) {
	var out AlignmentEngineResponse
	if err := c.doIsolated(ctx, http.MethodPost, "/api/weknora/published/align", req, &out); err != nil {
		return nil, err
	}
	if out.Candidates == nil {
		out.Candidates = []AlignmentEngineCandidateInput{}
	}
	return &out, nil
}

func (c *EngineClient) ValidateWorkspace(ctx context.Context, req *WorkspaceValidationRequest) (*ShaclValidationResponse, error) {
	var out ShaclValidationResponse
	if err := c.doIsolated(ctx, http.MethodPost, "/api/weknora/workspace/validate", req, &out); err != nil {
		return nil, err
	}
	out.ValidationMode = "model_only"
	if req != nil && strings.TrimSpace(req.DataTTL) != "" {
		out.ValidationMode = "data"
	}
	return &out, nil
}

// ---- 引擎契约（批次 0 实测校准，见 docker 镜像 semantica 0.7.0 explorer/routes）----

// EngineInfo is GET /api/info.
type EngineInfo struct {
	Name         string          `json:"name"`
	Version      string          `json:"version"`
	Status       string          `json:"status"`
	Capabilities map[string]bool `json:"capabilities"`
}

// Health probes the engine control endpoint; a single failure marks degraded.
func (c *EngineClient) Health(ctx context.Context) (*EngineInfo, error) {
	var info EngineInfo
	if err := c.do(ctx, http.MethodGet, "/api/info", nil, &info); err != nil {
		return nil, err
	}
	return &info, nil
}

// RegistryEntry is one element of GET /api/ontology/registry.
type RegistryEntry struct {
	URI        string `json:"uri"`
	Name       string `json:"name"`
	Enabled    bool   `json:"enabled"`
	Classes    int    `json:"classes"`
	Properties int    `json:"properties"`
}

// Registry lists ontologies projected into the engine.
func (c *EngineClient) Registry(ctx context.Context) ([]RegistryEntry, error) {
	var out []RegistryEntry
	if err := c.do(ctx, http.MethodGet, "/api/ontology/registry", nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// loadRequest is POST /api/ontology/load — the publish-time projection channel:
// the Go side renders the published ontology as OWL Turtle and loads it.
type loadRequest struct {
	Content     string   `json:"content"`
	Format      string   `json:"format"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Tags        []string `json:"tags"`
}

// ProjectTTL loads a Turtle rendering of the published ontology into the engine.
func (c *EngineClient) ProjectTTL(ctx context.Context, name, description, ttl string) error {
	return c.do(ctx, http.MethodPost, "/api/ontology/load", &loadRequest{
		Content:     ttl,
		Format:      "ttl",
		Name:        name,
		Description: description,
		Tags:        []string{"weknora-ontology"},
	}, nil)
}

// sparqlResponseRaw 引擎 /api/sparql 的表格响应契约(查询语义错误走 200+error 字段)。
type sparqlResponseRaw struct {
	Columns   []string         `json:"columns"`
	Rows      []map[string]any `json:"rows"`
	Total     int              `json:"total"`
	Truncated bool             `json:"truncated"`
	Error     *string          `json:"error"`
}

// Sparql 执行引擎侧 SPARQL(查询文本由调用方治理:白名单/LIMIT/审计注释已前置)。
func (c *EngineClient) Sparql(ctx context.Context, query string) (*SparqlResult, error) {
	var raw sparqlResponseRaw
	if err := c.do(ctx, http.MethodPost, "/api/sparql", &struct {
		Query string `json:"query"`
	}{query}, &raw); err != nil {
		return nil, err
	}
	if raw.Error != nil && *raw.Error != "" {
		return nil, fmt.Errorf("SPARQL 执行错误: %s", *raw.Error)
	}
	if raw.Rows == nil {
		raw.Rows = []map[string]any{}
	}
	return &SparqlResult{Columns: raw.Columns, Rows: raw.Rows, Total: raw.Total, Truncated: raw.Truncated}, nil
}

// RecordAlignment registers an alignment in the engine registry (治理审计·采纳对齐;
// 契约字段为 relation——2026-10-10 实测校准,引擎落注册表供 SPARQL/决策链消费)。
func (c *EngineClient) RecordAlignment(ctx context.Context, sourceIRI, targetIRI, relation string) error {
	return c.do(ctx, http.MethodPost, "/api/ontology/alignments", &struct {
		SourceURI string `json:"source_uri"`
		TargetURI string `json:"target_uri"`
		Relation  string `json:"relation"`
	}{sourceIRI, targetIRI, relation}, nil)
}

// EngineMerge merges duplicate class entities in the engine graph (治理审计·合并对象;
// PG 合并后重投影以 PG 为准覆盖引擎图,两侧最终一致)。
func (c *EngineClient) EngineMerge(ctx context.Context, primaryID string, duplicateIDs []string) error {
	return c.do(ctx, http.MethodPost, "/api/enrich/merge", &struct {
		PrimaryID    string   `json:"primary_id"`
		DuplicateIDs []string `json:"duplicate_ids"`
	}{primaryID, duplicateIDs}, nil)
}

// ShaclGenerateResponse is POST /api/ontology/shacl/generate.
type ShaclGenerateResponse struct {
	URI         string `json:"uri"`
	ShaclTurtle string `json:"shacl_turtle"`
	ShapeCount  int    `json:"shape_count"`
	GeneratedAt string `json:"generated_at"`
}

// GenerateSHACL asks the engine to derive SHACL shapes for a loaded ontology.
func (c *EngineClient) GenerateSHACL(ctx context.Context, uri, qualityTier string) (*ShaclGenerateResponse, error) {
	if qualityTier == "" {
		qualityTier = "strict"
	}
	var out ShaclGenerateResponse
	err := c.do(ctx, http.MethodPost, "/api/ontology/shacl/generate",
		&struct {
			URI         string `json:"uri"`
			QualityTier string `json:"quality_tier"`
		}{uri, qualityTier}, &out)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// ShaclValidationResponse is POST /api/ontology/shacl/validate.
type ShaclValidationResponse struct {
	URI            string `json:"uri"`
	ValidationMode string `json:"validationMode"` // model_only does not validate instance data
	Conforms       bool   `json:"conforms"`
	Status         string `json:"status"`
	Message        string `json:"message"`
	Source         string `json:"source,omitempty"` // engine(引擎级) | builtin(引擎离线,Go 降级)
	Detail         string `json:"detail,omitempty"` // 降级原因(仅 source=builtin 且引擎在线时)
	Results        []struct {
		Severity  string `json:"severity"`
		FocusNode string `json:"focus_node"`
		Path      string `json:"path"`
		Message   string `json:"message"`
	} `json:"results"`
}

// ValidateSHACL validates instance data against a SHACL Turtle document.
func (c *EngineClient) ValidateSHACL(ctx context.Context, uri, shaclTTL, dataTTL string) (*ShaclValidationResponse, error) {
	var out ShaclValidationResponse
	err := c.do(ctx, http.MethodPost, "/api/ontology/shacl/validate",
		&struct {
			URI         string `json:"uri"`
			ShaclTurtle string `json:"shacl_turtle"`
			DataTurtle  string `json:"data_turtle,omitempty"`
		}{uri, shaclTTL, dataTTL}, &out)
	if err != nil {
		return nil, err
	}
	return &out, nil
}
