package cubeclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

func governedTestIdentity() SecurityContext {
	return SecurityContext{
		Sub: "user-123", TenantID: 10001, Groups: []string{"analytics"},
		ModelVersionID: "version-1", ArtifactID: "artifact-1", PolicyRevision: "policy-2",
		BindingRevision: "binding-3", EffectiveHash: "hash-4",
	}
}

func governedTestContext() context.Context {
	return WithSecurityContext(context.Background(), governedTestIdentity())
}

func governedTestQuery() GovernedQuery {
	return GovernedQuery{Measures: []string{"Orders.count"}}
}

func TestGovernedLoadJWTAndWireQuery(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/cubejs-api/v1/load" || r.URL.RawQuery != "" {
			t.Errorf("unexpected endpoint: %s %s", r.Method, r.URL)
		}
		token, err := jwt.Parse(r.Header.Get("Authorization"), func(token *jwt.Token) (interface{}, error) {
			return []byte("test-secret"), nil
		}, jwt.WithValidMethods([]string{"HS256"}), jwt.WithIssuer("weknora-ontology"), jwt.WithAudience("weknora-cube"))
		if err != nil || !token.Valid {
			t.Errorf("invalid JWT: %v", err)
			return
		}
		claims := token.Claims.(jwt.MapClaims)
		want := map[string]interface{}{
			"sub": "user-123", "tenant_id": float64(10001), "model_version_id": "version-1", "artifact_id": "artifact-1",
			"policy_revision": "policy-2", "binding_revision": "binding-3", "effective_hash": "hash-4",
		}
		for key, value := range want {
			if claims[key] != value {
				t.Errorf("claim %s = %v, want %v", key, claims[key], value)
			}
		}
		if claims["exp"].(float64)-claims["iat"].(float64) != 120 {
			t.Error("governed JWT must have exactly two-minute TTL")
		}
		if !reflect.DeepEqual(claims["groups"], []interface{}{"analytics"}) {
			t.Errorf("groups = %v", claims["groups"])
		}
		var body map[string]map[string]interface{}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("request JSON: %v", err)
		}
		query := body["query"]
		if query["limit"] != float64(100) || query["ungrouped"] != true || query["offset"] != float64(25) {
			t.Errorf("unexpected query: %#v", query)
		}
		if !reflect.DeepEqual(query["order"], []interface{}{[]interface{}{"Orders.count", "desc"}, []interface{}{"Orders.status", "asc"}}) {
			t.Errorf("unexpected order: %#v", query["order"])
		}
		_, _ = io.WriteString(w, `{"data":[{"Orders.count":123456789012345678901234567890.123456789}],"sql":"secret SQL","annotation":{"secret":"hidden"}}`)
	}))
	defer server.Close()
	query := GovernedQuery{
		Measures: []string{"Orders.count"}, Dimensions: []string{"Orders.status"},
		Filters:        []GovernedFilter{{Member: "Orders.status", Operator: "equals", Values: []string{"paid"}}},
		Order:          []GovernedOrder{{Member: "Orders.count", Direction: "desc"}, {Member: "Orders.status", Direction: "asc"}},
		TimeDimensions: []GovernedTimeDimension{{Dimension: "Orders.created_at", Granularity: "day", DateRange: []string{"2026-01-01", "2026-01-31"}}},
		Ungrouped:      true, Offset: 25,
	}
	result, err := New(server.URL+"/cubejs-api/v1", "test-secret", time.Second).GovernedLoad(governedTestContext(), query)
	if err != nil {
		t.Fatal(err)
	}
	number, ok := result.Data[0]["Orders.count"].(json.Number)
	if !ok || number.String() != "123456789012345678901234567890.123456789" {
		t.Fatalf("decimal not preserved: %#v", result.Data)
	}
	encoded, _ := json.Marshal(result)
	if strings.Contains(string(encoded), "secret") || strings.Contains(string(encoded), "annotation") {
		t.Fatalf("unverified metadata exposed: %s", encoded)
	}
}

func TestGovernedRequiredIdentityAndLegacyClaims(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_, _ = io.WriteString(w, `{"data":[]}`)
	}))
	defer server.Close()
	client := New(server.URL, "secret", time.Second)
	for _, field := range []string{"Sub", "TenantID", "ModelVersionID", "ArtifactID", "PolicyRevision", "BindingRevision", "EffectiveHash"} {
		t.Run(field, func(t *testing.T) {
			sec := governedTestIdentity()
			value := reflect.ValueOf(&sec).Elem().FieldByName(field)
			value.Set(reflect.Zero(value.Type()))
			if _, err := client.GovernedLoad(WithSecurityContext(context.Background(), sec), governedTestQuery()); err == nil {
				t.Fatal("missing identity accepted")
			}
		})
	}
	if calls.Load() != 0 {
		t.Fatal("invalid identity reached upstream")
	}
	for _, endpoint := range []string{"", "ftp://example.com", "http://user:password@example.com", "http://example.com?secret=x"} {
		if _, err := New(endpoint, "secret", time.Second).GovernedLoad(governedTestContext(), governedTestQuery()); err == nil {
			t.Errorf("unsafe endpoint accepted: %s", endpoint)
		}
	}
	if _, err := New(server.URL, "", time.Second).GovernedLoad(governedTestContext(), governedTestQuery()); err == nil {
		t.Fatal("empty secret accepted")
	}
	raw, err := client.sign(governedTestIdentity())
	if err != nil {
		t.Fatal(err)
	}
	token, err := jwt.Parse(raw, func(*jwt.Token) (interface{}, error) { return []byte("secret"), nil })
	if err != nil {
		t.Fatal(err)
	}
	claims := token.Claims.(jwt.MapClaims)
	for _, name := range []string{"iss", "aud", "model_version_id", "artifact_id", "policy_revision", "binding_revision", "effective_hash"} {
		if _, exists := claims[name]; exists {
			t.Errorf("legacy signing changed: %s present", name)
		}
	}
	if ttl := claims["exp"].(float64) - claims["iat"].(float64); ttl != 3600 {
		t.Errorf("legacy TTL changed: %v", ttl)
	}
}

func TestGovernedQueryValidation(t *testing.T) {
	invalid := map[string]GovernedQuery{
		"empty":               {},
		"expression":          {Measures: []string{"Orders.count; DROP TABLE users"}},
		"nested member":       {Dimensions: []string{"Orders.nested.value"}},
		"unicode":             {Dimensions: []string{"Orders.名字"}},
		"oversize identifier": {Dimensions: []string{"Orders." + strings.Repeat("x", 129)}},
		"duplicate":           {Measures: []string{"Orders.count", "Orders.count"}},
		"negative limit":      {Measures: []string{"Orders.count"}, Limit: -1},
		"excessive limit":     {Measures: []string{"Orders.count"}, Limit: 101},
		"negative offset":     {Measures: []string{"Orders.count"}, Offset: -1},
		"offset budget":       {Measures: []string{"Orders.count"}, Offset: GovernedMaxOffset + 1},
		"order injection":     {Measures: []string{"Orders.count"}, Order: []GovernedOrder{{"Orders.count", "desc NULLS LAST"}}},
		"order unselected":    {Measures: []string{"Orders.count"}, Order: []GovernedOrder{{"Orders.secret", "asc"}}},
		"duplicate order":     {Measures: []string{"Orders.count"}, Order: []GovernedOrder{{"Orders.count", "asc"}, {"Orders.count", "desc"}}},
		"bad granularity":     {TimeDimensions: []GovernedTimeDimension{{Dimension: "Orders.created_at", Granularity: "SQL()"}}},
		"relative date":       {TimeDimensions: []GovernedTimeDimension{{Dimension: "Orders.created_at", DateRange: []string{"last year"}}}},
		"reversed date":       {TimeDimensions: []GovernedTimeDimension{{Dimension: "Orders.created_at", DateRange: []string{"2026-02-01", "2026-01-01"}}}},
		"duplicate time":      {TimeDimensions: []GovernedTimeDimension{{Dimension: "Orders.created_at"}, {Dimension: "Orders.created_at"}}},
	}
	for name, query := range invalid {
		t.Run(name, func(t *testing.T) {
			if _, _, err := query.requestBody(); err == nil {
				t.Fatal("invalid query accepted")
			}
		})
	}
	for _, filter := range []GovernedFilter{
		{Member: "Orders.status", Operator: "raw", Values: []string{"SQL"}},
		{Member: "SQL()", Operator: "set"},
		{Member: "Orders.status", Operator: "equals"},
		{Member: "Orders.status", Operator: "set", Values: []string{"x"}},
		{Member: "Orders.total", Operator: "gt", Values: []string{"1", "2"}},
		{Member: "Orders.date", Operator: "inDateRange", Values: []string{"invalid", "invalid"}},
		{Member: "Orders.status", Operator: "equals", Values: []string{strings.Repeat("x", 1025)}},
		{Member: "Orders.status", Operator: "equals", Values: make([]string, 101)},
	} {
		query := governedTestQuery()
		query.Filters = []GovernedFilter{filter}
		if _, _, err := query.requestBody(); err == nil {
			t.Errorf("invalid filter accepted: %#v", filter)
		}
	}
	for _, operator := range []string{"equals", "notEquals", "contains", "gt", "gte", "lt", "lte", "inDateRange", "set", "notSet"} {
		query := governedTestQuery()
		filter := GovernedFilter{Member: "Orders.total", Operator: operator, Values: []string{"42"}}
		if operator == "set" || operator == "notSet" {
			filter.Values = nil
		} else if operator == "inDateRange" {
			filter.Values = []string{"2026-01-01T00:00:00Z", "2026-02-01T00:00:00Z"}
		}
		query.Filters = []GovernedFilter{filter}
		query.Limit, query.Offset = 100, GovernedMaxOffset
		if _, _, err := query.requestBody(); err != nil {
			t.Errorf("valid %s filter rejected: %v", operator, err)
		}
	}
	query := governedTestQuery()
	query.Dimensions = make([]string, 33)
	if _, _, err := query.requestBody(); err == nil {
		t.Error("excessive member count accepted")
	}
	query = governedTestQuery()
	query.Filters = make([]GovernedFilter, 33)
	if _, _, err := query.requestBody(); err == nil {
		t.Error("excessive filters accepted")
	}
	query = governedTestQuery()
	query.Filters = []GovernedFilter{{Member: "Orders.status", Operator: "equals", Values: make([]string, 100)}}
	for i := range query.Filters[0].Values {
		query.Filters[0].Values[i] = strings.Repeat("x", 1024)
	}
	if _, _, err := query.requestBody(); err == nil {
		t.Error("excessive request size accepted")
	}
}

func TestGovernedResponseValidationAndRedaction(t *testing.T) {
	manyRows := `{"data":[` + strings.TrimSuffix(strings.Repeat(`{},`, 101), ",") + `]}`
	cases := []struct {
		name   string
		body   string
		status int
		ok     bool
	}{
		{"empty data", `{"data":[]}`, 200, true},
		{"empty body", ``, 200, false},
		{"malformed", `{"data":[secret SQL`, 200, false},
		{"missing", `{}`, 200, false},
		{"null data", `{"data":null}`, 200, false},
		{"wrong data shape", `{"data":{}}`, 200, false},
		{"null envelope", `null`, 200, false},
		{"array envelope", `[]`, 200, false},
		{"null row", `{"data":[null]}`, 200, false},
		{"array row", `{"data":[[]]}`, 200, false},
		{"scalar row", `{"data":[1]}`, 200, false},
		{"trailing JSON", `{"data":[]} {"secret":"SQL"}`, 200, false},
		{"trailing garbage", `{"data":[]} secret SQL`, 200, false},
		{"HTTP error", `{"error":"secret SQL credentials"}`, 500, false},
		{"HTTP non JSON", `secret SQL credentials`, 403, false},
		{"upstream error", `{"error":"secret SQL credentials","data":[]}`, 200, false},
		{"object error", `{"error":{"secret":"SQL"},"data":[]}`, 200, false},
		{"many rows", manyRows, 200, false},
		{"oversize", `{"data":[],"ignored":"` + strings.Repeat("x", GovernedMaxResponseBytes) + `"}`, 200, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer server.Close()
			result, err := New(server.URL, "secret", time.Second).GovernedLoad(governedTestContext(), governedTestQuery())
			if tc.ok {
				if err != nil || result == nil || result.Data == nil {
					t.Fatalf("empty array must be valid/non-null: %#v %v", result, err)
				}
			} else {
				if err == nil || result != nil {
					t.Fatalf("invalid response accepted: %#v %v", result, err)
				}
				for _, sensitive := range []string{"secret", "SQL", "credentials", server.URL} {
					if strings.Contains(err.Error(), sensitive) {
						t.Errorf("error leaks %s: %v", sensitive, err)
					}
				}
			}
		})
	}
}

func TestGovernedResponseBoundary(t *testing.T) {
	base := `{"data":[{}],"ignored":""}`
	exactBody := `{"data":[{}],"ignored":"` + strings.Repeat("x", GovernedMaxResponseBytes-len(base)) + `"}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, exactBody)
	}))
	defer server.Close()
	if _, err := New(server.URL, "secret", time.Second).GovernedLoad(governedTestContext(), governedTestQuery()); err != nil {
		t.Fatalf("exact 2MiB response rejected: %v", err)
	}
	rows := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"data":[`+strings.TrimSuffix(strings.Repeat(`{},`, 100), ",")+`]}`)
	}))
	defer rows.Close()
	client := New(rows.URL, "secret", time.Second)
	if result, err := client.GovernedLoad(governedTestContext(), governedTestQuery()); err != nil || len(result.Data) != 100 {
		t.Fatalf("100-row result rejected: %v", err)
	}
	query := governedTestQuery()
	query.Limit = 1
	if _, err := client.GovernedLoad(governedTestContext(), query); err == nil {
		t.Fatal("result exceeding requested row limit accepted")
	}
}

func TestGovernedRefusesAllRedirects(t *testing.T) {
	for _, status := range []int{301, 302, 303, 307, 308} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			var destinationCalls atomic.Int32
			var forwardedKey atomic.Bool
			destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				destinationCalls.Add(1)
				forwardedKey.Store(r.Header.Get("Authorization") != "")
				_, _ = io.WriteString(w, `{"data":[]}`)
			}))
			defer destination.Close()
			var sourceCalls atomic.Int32
			source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				sourceCalls.Add(1)
				if r.Header.Get("Authorization") == "" {
					t.Error("initial request lacks JWT")
				}
				http.Redirect(w, r, destination.URL+"/secret", status)
			}))
			defer source.Close()
			client := New(source.URL, "secret", time.Second)
			client.http.CheckRedirect = func(*http.Request, []*http.Request) error { return nil }
			if _, err := client.GovernedLoad(governedTestContext(), governedTestQuery()); err == nil {
				t.Fatal("redirect accepted")
			}
			if sourceCalls.Load() != 1 || destinationCalls.Load() != 0 || forwardedKey.Load() {
				t.Fatal("redirect followed or authorization forwarded")
			}
		})
	}
}

type governedTestTransport func(*http.Request) (*http.Response, error)

func (f governedTestTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestGovernedTransportErrorsAndCancellation(t *testing.T) {
	client := New("http://cube.example", "secret", time.Second)
	var calls atomic.Int32
	client.http.Transport = governedTestTransport(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		return nil, errors.New("secret SQL credentials " + r.Header.Get("Authorization"))
	})
	if _, err := client.GovernedLoad(governedTestContext(), governedTestQuery()); err == nil || err.Error() != "cube request failed" {
		t.Fatalf("transport error not sanitized: %v", err)
	}
	if calls.Load() != 1 {
		t.Fatal("transport failure retried")
	}
	ctx, cancel := context.WithCancel(governedTestContext())
	cancel()
	if _, err := client.GovernedLoad(ctx, governedTestQuery()); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation lost: %v", err)
	}
	client.http.Transport = governedTestTransport(func(r *http.Request) (*http.Response, error) {
		return nil, fmt.Errorf("secret transport: %w", context.DeadlineExceeded)
	})
	if _, err := client.GovernedLoad(governedTestContext(), governedTestQuery()); !errors.Is(err, context.DeadlineExceeded) || strings.Contains(err.Error(), "secret") {
		t.Fatalf("deadline not safely preserved: %v", err)
	}
}

func TestGovernedContinueWait(t *testing.T) {
	for _, pendingForever := range []bool{false, true} {
		t.Run(fmt.Sprint(pendingForever), func(t *testing.T) {
			var calls atomic.Int32
			var firstBody, firstJWT string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				call := calls.Add(1)
				body, _ := io.ReadAll(r.Body)
				if r.URL.Path != "/load" || r.Method != http.MethodPost {
					t.Errorf("unexpected polling endpoint: %s %s", r.Method, r.URL.Path)
				}
				if call == 1 {
					firstBody, firstJWT = string(body), r.Header.Get("Authorization")
				} else if string(body) != firstBody || r.Header.Get("Authorization") != firstJWT {
					t.Error("poll mutated query/identity")
				}
				if pendingForever || call < 3 {
					_, _ = io.WriteString(w, `{"error":"Continue wait"}`)
				} else {
					_, _ = io.WriteString(w, `{"data":[]}`)
				}
			}))
			defer server.Close()
			_, err := New(server.URL, "secret", time.Second).GovernedLoad(governedTestContext(), governedTestQuery())
			if pendingForever {
				if err == nil || calls.Load() != 4 {
					t.Fatalf("poll budget not enforced: calls=%d err=%v", calls.Load(), err)
				}
			} else if err != nil || calls.Load() != 3 {
				t.Fatalf("continuation failed: calls=%d err=%v", calls.Load(), err)
			}
		})
	}
}

func TestGovernedCancelledWait(t *testing.T) {
	ctx, cancel := context.WithCancel(governedTestContext())
	defer cancel()
	var calls atomic.Int32
	client := New("http://cube.example", "secret", time.Second)
	client.http.Transport = governedTestTransport(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		cancel()
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"error":"Continue wait"}`)), Request: r}, nil
	})
	if _, err := client.GovernedLoad(ctx, governedTestQuery()); !errors.Is(err, context.Canceled) {
		t.Fatalf("wait cancellation lost: %v", err)
	}
	if calls.Load() != 1 {
		t.Fatalf("cancelled wait polled: %d", calls.Load())
	}
}

func TestGovernedWaitDeadlineHTTP(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_, _ = io.WriteString(w, `{"error":"Continue wait"}`)
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(governedTestContext(), 20*time.Millisecond)
	defer cancel()
	_, err := New(server.URL, "secret", time.Second).GovernedLoad(ctx, governedTestQuery())
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("wait deadline lost: %v", err)
	}
	if calls.Load() > 1 {
		t.Fatalf("deadline wait unexpectedly polled: %d", calls.Load())
	}
}

func TestGovernedRefusesSameOriginRedirect(t *testing.T) {
	var forwarded atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/load" {
			forwarded.Store(r.Header.Get("Authorization") != "")
			_, _ = io.WriteString(w, `{"data":[]}`)
			return
		}
		http.Redirect(w, r, "/redirected", http.StatusTemporaryRedirect)
	}))
	defer server.Close()
	_, err := New(server.URL, "secret", time.Second).GovernedLoad(governedTestContext(), governedTestQuery())
	if err == nil || forwarded.Load() {
		t.Fatalf("same-origin redirect accepted or JWT forwarded: %v", err)
	}
}

func TestLegacyErrorSemanticsUnchanged(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"error":"legacy error detail"}`)
	}))
	defer server.Close()
	_, err := New(server.URL, "secret", time.Second).Load(context.Background(), Query{"measures": []string{"Orders.count"}})
	if err == nil || err.Error() != "cube error: legacy error detail" {
		t.Fatalf("legacy error semantics changed: %v", err)
	}
}
