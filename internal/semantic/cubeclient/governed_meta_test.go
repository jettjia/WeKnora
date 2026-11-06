package cubeclient

import (
	"context"
	"encoding/json"
	"errors"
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

const governedMetaFixture = `{"cubes":[{"name":"Orders","dimensions":[{"name":"Orders.id","type":"string"}],"measures":[{"name":"Orders.count","type":"number"}]}]}`

func TestGovernedMetaJWTAndSanitizedResult(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != http.MethodGet || r.URL.Path != "/cubejs-api/v1/meta" || r.URL.RawQuery != "" || r.ContentLength > 0 {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		token, err := jwt.Parse(r.Header.Get("Authorization"), func(token *jwt.Token) (interface{}, error) {
			return []byte("test-secret"), nil
		}, jwt.WithValidMethods([]string{"HS256"}), jwt.WithIssuer("weknora-ontology"), jwt.WithAudience("weknora-cube"))
		if err != nil || token == nil || !token.Valid {
			t.Errorf("invalid governed JWT: %v", err)
			return
		}
		claims := token.Claims.(jwt.MapClaims)
		for key, expected := range map[string]interface{}{
			"sub": "user-123", "tenant_id": float64(10001), "model_version_id": "version-1", "artifact_id": "artifact-1",
			"policy_revision": "policy-2", "binding_revision": "binding-3", "effective_hash": "hash-4",
		} {
			if claims[key] != expected {
				t.Errorf("claim %s mismatch", key)
			}
		}
		if claims["exp"].(float64)-claims["iat"].(float64) != 120 {
			t.Error("expected bounded governed JWT lifetime")
		}
		_, _ = io.WriteString(w, `{"cubes":[{"name":"Orders","title":"secret title","type":"cube","joins":{"sql":"secret SQL"},"meta":{"secret":"credential"},"segments":[{"name":"Orders.secret"}],"dimensions":[{"name":"Orders.id","type":"string","title":"secret title","meta":{"secret":"credential"}}],"measures":[{"name":"Orders.count","type":"number","aggType":"count","sql":"secret SQL"}]}],"sql":"secret SQL"}`)
	}))
	defer server.Close()
	result, err := New(server.URL+"/cubejs-api/v1", "test-secret", time.Second).GovernedMeta(governedTestContext())
	if err != nil {
		t.Fatal(err)
	}
	want := &GovernedMetaResponse{Cubes: []GovernedMetaCube{{Name: "Orders",
		Dimensions: []GovernedMetaMember{{Name: "Orders.id", Type: "string"}},
		Measures:   []GovernedMetaMember{{Name: "Orders.count", Type: "number"}},
	}}}
	if !reflect.DeepEqual(result, want) {
		t.Fatalf("unexpected sanitized result: %#v", result)
	}
	encoded, _ := json.Marshal(result)
	if strings.Contains(string(encoded), "secret") || strings.Contains(string(encoded), "SQL") || strings.Contains(string(encoded), "meta") {
		t.Fatalf("unsafe metadata retained: %s", encoded)
	}
	if calls.Load() != 1 {
		t.Fatalf("expected one meta request, got %d", calls.Load())
	}
}

func TestGovernedMetaStrictEnvelope(t *testing.T) {
	cases := map[string]string{
		"null": "null", "array": "[]", "missing": "{}", "null cubes": `{"cubes":null}`,
		"object cubes": `{"cubes":{}}`, "null cube": `{"cubes":[null]}`, "missing name": `{"cubes":[{"dimensions":[],"measures":[]}]}`,
		"null name":          `{"cubes":[{"name":null,"dimensions":[],"measures":[]}]}`,
		"invalid name":       `{"cubes":[{"name":"Orders; SQL","dimensions":[],"measures":[]}]}`,
		"missing dimensions": `{"cubes":[{"name":"Orders","measures":[]}]}`,
		"null dimensions":    `{"cubes":[{"name":"Orders","dimensions":null,"measures":[]}]}`,
		"null measures":      `{"cubes":[{"name":"Orders","dimensions":[],"measures":null}]}`,
		"duplicate envelope": `{"cubes":[],"cubes":[]}`, "trailing": `{"cubes":[]} {}`,
		"error": `{"cubes":[],"error":"secret SQL"}`, "null error": `{"cubes":[],"error":null}`,
		"continue wait": `{"error":"Continue wait"}`, "malformed": `{"cubes":[`,
		"duplicate cube field": `{"cubes":[{"name":"Orders","name":"Orders","dimensions":[],"measures":[]}]}`,
		"duplicate models":     `{"cubes":[{"name":"Orders","dimensions":[],"measures":[]},{"name":"Orders","dimensions":[],"measures":[]}]}`,
	}
	for _, member := range []string{
		"null", `{}`, `{"name":"Orders.id","type":null}`, `{"name":"Orders.id","type":1}`,
		`{"name":"Other.id","type":"string"}`, `{"name":"Orders.id","type":"secret SQL"}`,
		`{"name":"Orders.id","type":"string","type":"number"}`, `{"name":"Orders.id SQL","type":"string"}`,
	} {
		cases["member "+member] = `{"cubes":[{"name":"Orders","dimensions":[` + member + `],"measures":[]}]}`
	}
	cases["duplicate members"] = `{"cubes":[{"name":"Orders","dimensions":[{"name":"Orders.id","type":"string"},{"name":"Orders.id","type":"string"}],"measures":[]}]}`
	cases["cross-kind duplicate"] = `{"cubes":[{"name":"Orders","dimensions":[{"name":"Orders.id","type":"string"}],"measures":[{"name":"Orders.id","type":"number"}]}]}`
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, body) }))
			defer server.Close()
			result, err := New(server.URL, "secret", time.Second).GovernedMeta(governedTestContext())
			if err == nil || result != nil || strings.Contains(err.Error(), "SQL") {
				t.Fatalf("expected safe failure, result=%v error=%v", result, err)
			}
		})
	}
	for _, body := range []string{`{"cubes":[]}`, governedMetaFixture, `{"cubes":[{"name":"Orders","dimensions":[],"measures":[]}]}`} {
		if result, err := parseGovernedMeta([]byte(body)); err != nil || result == nil || result.Cubes == nil {
			t.Fatalf("valid empty or full metadata rejected: %v", err)
		}
	}
}

func TestGovernedMetaResponseBudgets(t *testing.T) {
	base := `{"cubes":[],"ignored":""}`
	for _, size := range []int{GovernedMaxResponseBytes, GovernedMaxResponseBytes + 1} {
		body := `{"cubes":[],"ignored":"` + strings.Repeat("x", size-len(base)) + `"}`
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, body) }))
		result, err := New(server.URL, "secret", time.Second).GovernedMeta(governedTestContext())
		server.Close()
		if size == GovernedMaxResponseBytes && (err != nil || result == nil) {
			t.Fatalf("exact response budget rejected: %v", err)
		}
		if size > GovernedMaxResponseBytes && (err == nil || result != nil) {
			t.Fatal("oversized response accepted")
		}
	}
	models := make([]map[string]interface{}, 257)
	for i := range models {
		models[i] = map[string]interface{}{"name": "Orders", "dimensions": []interface{}{}, "measures": []interface{}{}}
	}
	body, _ := json.Marshal(map[string]interface{}{"cubes": models})
	if _, err := parseGovernedMeta(body); err == nil {
		t.Fatal("unbounded model count accepted")
	}
}

func TestGovernedMetaConfigurationAndIdentity(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1) }))
	defer server.Close()
	for _, endpoint := range []string{"", "file:///secret", "http://user:secret@host.invalid", server.URL + "?secret=x", server.URL + "#secret"} {
		if _, err := New(endpoint, "secret", time.Second).GovernedMeta(governedTestContext()); err == nil {
			t.Errorf("invalid endpoint accepted")
		}
	}
	if _, err := New(server.URL, " ", time.Second).GovernedMeta(governedTestContext()); err == nil {
		t.Error("empty secret accepted")
	}
	if _, err := New(server.URL, "secret", time.Second).GovernedMeta(context.Background()); err == nil {
		t.Error("identity-free meta accepted")
	}
	for _, mutate := range []func(*SecurityContext){
		func(sec *SecurityContext) { sec.Sub = "" }, func(sec *SecurityContext) { sec.TenantID = 0 },
		func(sec *SecurityContext) { sec.ModelVersionID = "" }, func(sec *SecurityContext) { sec.ArtifactID = "" },
		func(sec *SecurityContext) { sec.PolicyRevision = "" }, func(sec *SecurityContext) { sec.BindingRevision = "" },
		func(sec *SecurityContext) { sec.EffectiveHash = "" },
	} {
		sec := governedTestIdentity()
		mutate(&sec)
		if _, err := New(server.URL, "secret", time.Second).GovernedMeta(WithSecurityContext(context.Background(), sec)); err == nil {
			t.Error("incomplete governed identity accepted")
		}
	}
	if calls.Load() != 0 {
		t.Fatal("invalid configuration reached upstream")
	}
}

func TestGovernedMetaRedirectHTTPAndTransportErrors(t *testing.T) {
	for _, status := range []int{201, 204, 301, 302, 303, 307, 308, 400, 500} {
		var destination atomic.Int32
		target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { destination.Add(1) }))
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Location", target.URL)
			w.WriteHeader(status)
			_, _ = io.WriteString(w, `{"error":"secret SQL credentials"}`)
		}))
		client := New(server.URL, "secret", time.Second)
		_, err := client.GovernedMeta(governedTestContext())
		if err == nil || strings.Contains(err.Error(), "secret") || destination.Load() != 0 || client.http.CheckRedirect != nil {
			t.Errorf("unsafe status/redirect handling for %d: %v", status, err)
		}
		server.Close()
		target.Close()
	}
	client := New("http://fixture.invalid", "secret", time.Second)
	client.http.Transport = governedTestTransport(func(r *http.Request) (*http.Response, error) {
		if deadline, ok := r.Context().Deadline(); !ok || time.Until(deadline) > governedMetaTimeout {
			t.Error("request missing bounded deadline")
		}
		return nil, errors.New("secret URL and credentials")
	})
	if _, err := client.GovernedMeta(governedTestContext()); err == nil || err.Error() != "cube request failed" {
		t.Fatalf("transport error not sanitized: %v", err)
	}
	ctx, cancel := context.WithCancel(governedTestContext())
	cancel()
	if _, err := client.GovernedMeta(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation not retained: %v", err)
	}
}

type governedMetaBrokenBody struct{ closed bool }

func (body *governedMetaBrokenBody) Read([]byte) (int, error) {
	return 0, errors.New("secret upstream body read failure")
}
func (body *governedMetaBrokenBody) Close() error { body.closed = true; return nil }

func TestGovernedMetaBodyFailureAndDeclaredSize(t *testing.T) {
	for _, declaredSize := range []int64{-1, GovernedMaxResponseBytes + 1} {
		body := &governedMetaBrokenBody{}
		client := New("http://fixture.invalid", "secret", time.Second)
		client.http.Transport = governedTestTransport(func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Body: body, ContentLength: declaredSize, Header: make(http.Header)}, nil
		})
		if _, err := client.GovernedMeta(governedTestContext()); err == nil || strings.Contains(err.Error(), "secret") || !body.closed {
			t.Fatalf("unsafe read/size error or body leak: %v", err)
		}
	}
}

func TestGovernedMetaSameOriginRedirectAndNoPolling(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Location", "/load")
		w.WriteHeader(http.StatusTemporaryRedirect)
	}))
	defer server.Close()
	if _, err := New(server.URL, "secret", time.Second).GovernedMeta(governedTestContext()); err == nil || calls.Load() != 1 {
		t.Fatalf("same-origin redirect followed: %v (%d requests)", err, calls.Load())
	}
	var waits atomic.Int32
	pending := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		waits.Add(1)
		_, _ = io.WriteString(w, `{"error":"Continue wait"}`)
	}))
	defer pending.Close()
	if _, err := New(pending.URL, "secret", time.Second).GovernedMeta(governedTestContext()); err == nil || waits.Load() != 1 {
		t.Fatalf("metadata pending unexpectedly polled: %v (%d requests)", err, waits.Load())
	}
}

func TestGovernedMetaDeadline(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	defer server.Close()
	ctx, cancel := context.WithTimeout(governedTestContext(), 20*time.Millisecond)
	defer cancel()
	if _, err := New(server.URL, "secret", time.Second).GovernedMeta(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("deadline not retained: %v", err)
	}
}
