package ontology

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/ontology/dbinspector"
)

// HTTP API 连接的探测与结构快照(§5.2 v1.5):六种认证方式在平台侧代理注入,
// 密钥不进快照、不进日志;结构 = 对采样 JSON 的字段路径(表=端点名,列=JSONPath)。

// ProbeAPIResult is one authenticated probe round.
type ProbeAPIResult struct {
	StatusCode int
	LatencyMS  int64
	Sample     any
}

// ProbeAPI issues a GET with the chosen auth injected. 认证通过 = HTTP 2xx。
// Authentication and response reads share one bounded caller context. Redirects
// are refused, including same-host redirects, so injected credentials never move
// to another endpoint. Samples over 1 MiB fail closed rather than parsing a prefix.
func ProbeAPI(ctx context.Context, rawURL, authType string, authData map[string]string) (*ProbeAPIResult, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if rawURL == "" {
		return nil, fmt.Errorf("API 连接需要 URL")
	}
	body, headers, query, err := applyAuthWithContext(ctx, authType, authData)
	if err != nil {
		return nil, err
	}
	// query 认证(API Key in query)拼到 URL
	if len(query) > 0 {
		u, err := url.Parse(rawURL)
		if err != nil {
			return nil, fmt.Errorf("API URL 无效")
		}
		params := u.Query()
		for k, v := range query {
			params.Set(k, v)
		}
		u.RawQuery = params.Encode()
		rawURL = u.String()
	}
	var reqBody io.Reader
	if body != nil {
		reqBody = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, reqBody)
	if err != nil {
		return nil, fmt.Errorf("API URL 无效")
	}
	req.Header.Set("Accept", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	start := time.Now()
	resp, err := probeClient.Do(req)
	if err != nil {
		return nil, safeProbeError(ctx, "请求失败", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		// Never include a response body: it can echo credentials or source data.
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	raw, err := readProbeBody(ctx, resp.Body)
	if err != nil {
		return nil, err
	}
	var sample any
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &sample); err != nil {
			return nil, fmt.Errorf("API 返回无效 JSON")
		}
	}
	return &ProbeAPIResult{StatusCode: resp.StatusCode, LatencyMS: time.Since(start).Milliseconds(), Sample: sample}, nil
}

var probeClient = &http.Client{
	Timeout: 20 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

// safeProbeError preserves cancellation identity without exposing URLs (which
// may carry query credentials), response bodies or arbitrary transport errors.
func safeProbeError(ctx context.Context, message string, err error) error {
	if ctx.Err() != nil {
		return fmt.Errorf("%s: %w", message, ctx.Err())
	}
	for _, cause := range []error{context.Canceled, context.DeadlineExceeded} {
		if errors.Is(err, cause) {
			return fmt.Errorf("%s: %w", message, cause)
		}
	}
	return errors.New(message)
}

func readProbeBody(ctx context.Context, body io.Reader) ([]byte, error) {
	const maxBody = 1 << 20
	raw, err := io.ReadAll(io.LimitReader(body, maxBody+1))
	if err != nil {
		return nil, safeProbeError(ctx, "读取 API 响应失败", err)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(raw) > maxBody {
		return nil, fmt.Errorf("API 响应超过 1 MiB 上限")
	}
	return raw, nil
}

// applyAuth keeps the context-free helper for existing callers; source queries
// use applyAuthWithContext so OAuth acquisition is canceled with the query.
func applyAuth(authType string, authData map[string]string) (body []byte, headers map[string]string, query map[string]string, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return applyAuthWithContext(ctx, authType, authData)
}

// applyAuthWithContext renders the six auth modes (§5.2 表:无鉴权/API Key/Bearer/Basic/OAuth2/HMAC).
func applyAuthWithContext(ctx context.Context, authType string, authData map[string]string) (body []byte, headers map[string]string, query map[string]string, err error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, nil, err
	}
	get := func(k string) string { return strings.TrimSpace(authData[k]) }
	headers = map[string]string{}
	switch strings.ToLower(authType) {
	case "", "none":
		return nil, headers, nil, nil
	case "apikey":
		key := get("key")
		if key == "" {
			return nil, nil, nil, fmt.Errorf("API Key 未填写")
		}
		param := get("param")
		if param == "" {
			param = "X-API-Key"
		}
		if get("in") == "query" {
			return nil, headers, map[string]string{param: key}, nil
		}
		headers[param] = key
		return nil, headers, nil, nil
	case "bearer":
		token := get("token")
		if token == "" {
			return nil, nil, nil, fmt.Errorf("Bearer Token 未填写")
		}
		prefix := get("prefix")
		if prefix == "" {
			prefix = "Bearer"
		}
		headers["Authorization"] = strings.TrimSpace(prefix + " " + token)
		return nil, headers, nil, nil
	case "basic":
		user, pass := get("username"), get("password")
		if user == "" {
			return nil, nil, nil, fmt.Errorf("Basic 用户名未填写")
		}
		headers["Authorization"] = "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+pass))
		return nil, headers, nil, nil
	case "oauth2":
		tokenURL, clientID, secret := get("tokenUrl"), get("clientId"), get("secret")
		if tokenURL == "" || clientID == "" || secret == "" {
			return nil, nil, nil, fmt.Errorf("OAuth2 需要 Token URL / Client ID / Secret")
		}
		form := url.Values{"grant_type": {"client_credentials"}}
		if scope := get("scope"); scope != "" {
			form.Set("scope", scope)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, strings.NewReader(form.Encode()))
		if err != nil {
			return nil, nil, nil, fmt.Errorf("OAuth2 Token URL 无效")
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.SetBasicAuth(clientID, secret)
		resp, err := probeClient.Do(req)
		if err != nil {
			return nil, nil, nil, safeProbeError(ctx, "换取 access_token 失败", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return nil, nil, nil, fmt.Errorf("OAuth2 换取 token 失败: HTTP %d", resp.StatusCode)
		}
		raw, err := readProbeBody(ctx, resp.Body)
		if err != nil {
			return nil, nil, nil, err
		}
		var tok struct {
			AccessToken string `json:"access_token"`
		}
		if json.Unmarshal(raw, &tok) != nil || tok.AccessToken == "" {
			return nil, nil, nil, fmt.Errorf("OAuth2 换取 token 失败: HTTP %d", resp.StatusCode)
		}
		headers["Authorization"] = "Bearer " + tok.AccessToken
		return nil, headers, nil, nil
	case "sig":
		ak, sk, header := get("accessKey"), get("secretKey"), get("signHeader")
		if ak == "" || sk == "" {
			return nil, nil, nil, fmt.Errorf("HMAC 需要 AccessKey ID / Secret Key")
		}
		if header == "" {
			header = "X-Signature"
		}
		ts := fmt.Sprintf("%d", time.Now().Unix())
		mac := hmac.New(sha256.New, []byte(sk))
		mac.Write([]byte(ak + ":" + ts))
		headers["X-Access-Key"] = ak
		headers["X-Timestamp"] = ts
		headers[header] = hex.EncodeToString(mac.Sum(nil))
		return nil, headers, nil, nil
	default:
		return nil, nil, nil, fmt.Errorf("不支持的认证方式: %s", authType)
	}
}

// StructureFromJSON flattens a sampled JSON document into endpoint tables with
// dot-path columns. 数组取首元素采样;嵌套对象下钻一层;路径即列。
func StructureFromJSON(sample any, endpointName string) []SnapshotTable {
	table := SnapshotTable{Name: endpointName}
	flattenInto(&table, "", sample, 0)
	if len(table.Columns) == 0 {
		table.Columns = []dbinspectorColumn{{Name: "value", DataType: "json"}}
	}
	return []SnapshotTable{table}
}

type dbinspectorColumn = dbinspector.ColumnSchema

func flattenInto(t *SnapshotTable, prefix string, v any, depth int) {
	if depth > 3 {
		return
	}
	switch val := v.(type) {
	case map[string]any:
		for k, child := range val {
			path := k
			if prefix != "" {
				path = prefix + "." + k
			}
			switch child.(type) {
			case map[string]any, []any:
				flattenInto(t, path, child, depth+1)
			default:
				t.Columns = append(t.Columns, dbinspectorColumn{Name: path, DataType: jsonTypeName(child)})
			}
		}
	case []any:
		if len(val) > 0 {
			flattenInto(t, prefix, val[0], depth+1)
		} else if prefix != "" {
			t.Columns = append(t.Columns, dbinspectorColumn{Name: prefix, DataType: "json[]"})
		}
	default:
		name := prefix
		if name == "" {
			name = "value"
		}
		t.Columns = append(t.Columns, dbinspectorColumn{Name: name, DataType: jsonTypeName(v)})
	}
}

func jsonTypeName(v any) string {
	switch v.(type) {
	case string:
		return "string"
	case float64:
		return "number"
	case bool:
		return "boolean"
	case nil:
		return "null"
	default:
		return "json"
	}
}
