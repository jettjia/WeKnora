package ontology

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"syscall"
	"testing"

	"github.com/stretchr/testify/require"
)

// "API 调用失败: 请求失败" gave the model nothing to act on: it guessed between
// DNS, refusal, TLS and timeout, then told the user to check "network, auth,
// endpoint or whether the service started". Each cause is a different operator
// action, so classify it — while still never leaking the URL or credentials.
func TestProbeAPIErrorNamesTheFailingStage(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{"dns", &net.DNSError{Err: "no such host", Name: "internal.invalid"}, "域名无法解析"},
		{"refused", fmt.Errorf("dial tcp: %w", syscall.ECONNREFUSED), "连接被拒绝"},
		{"reset", fmt.Errorf("read: %w", syscall.ECONNRESET), "连接被重置"},
		{"unreachable", fmt.Errorf("dial: %w", syscall.EHOSTUNREACH), "网络不可达"},
		{"timeout", timeoutError{}, "连接超时"},
		{"cert", x509.UnknownAuthorityError{}, "TLS 证书校验失败"},
		{"unknown", errors.New("opaque"), "连接失败"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.Contains(t, transportFailureReason(tc.err), tc.want)
		})
	}
	// The raw error text must not survive into the reason: it can embed the URL.
	secret := errors.New("GET http://user:pw@internal.invalid/x failed")
	reason := transportFailureReason(secret)
	require.NotContains(t, reason, "user")
	require.NotContains(t, reason, "pw")
	require.NotContains(t, reason, "internal.invalid")
}

type timeoutError struct{}

func (timeoutError) Error() string   { return "i/o timeout" }
func (timeoutError) Timeout() bool   { return true }
func (timeoutError) Temporary() bool { return true }

// An unreachable API must never be paraphrased as a permission or ontology
// problem, and the message has to name the object plus the forbidden workaround.
func TestAPIQueryFailureNamesObjectAndForbidsWorkaround(t *testing.T) {
	e, r, st := publishedTestEngine(t)
	// Port 1 on loopback refuses immediately; no external traffic.
	require.NoError(t, r.CreateConnection(context.Background(), &Connection{
		ID: "api-source", TenantID: publishedTestTenant, Name: "传感器平台",
		Kind: ConnKindAPI, URL: "http://127.0.0.1:1/endpoint", Status: ConnOK,
	}))
	st.Attributes[0].Bind = "传感器平台.endpoint.value"
	st.Bindings = []PublishedBinding{{AttributeID: "title", ConnectionID: "api-source", ConnectionName: "传感器平台", TargetHash: connectionTargetHash(&Connection{ID: "api-source"})}}
	v := publishedTestVersion(t, r, st, "api-v1")
	view, err := e.LoadPublishedReadView(context.Background(), publishedTestTenant, v.ID)
	require.NoError(t, err)
	require.NotNil(t, view)

	_, err = e.APIQuery(context.Background(), publishedTestTenant,
		&Connection{Name: "传感器平台", Kind: ConnKindAPI, URL: "http://127.0.0.1:1/endpoint"},
		[]Attribute{{ID: "a", Name: "读数", Bind: "传感器平台.endpoint.value"}}, nil, 10)
	require.Error(t, err)
	require.Contains(t, err.Error(), "连接被拒绝", "the reason must classify the failure")
	require.NotContains(t, err.Error(), "请求失败:", "the old opaque message must be gone")
}

// The wrapped error keeps the object name and the workaround ban.
func TestAPIQueryWrappedErrorIsActionable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	e, r, st := publishedTestEngine(t)
	source := &Connection{
		ID: "api-source", TenantID: publishedTestTenant, Name: "传感器平台",
		Kind: ConnKindAPI, URL: srv.URL, Status: ConnOK,
	}
	require.NoError(t, r.CreateConnection(context.Background(), source))
	st.Attributes[0].Bind = "传感器平台.endpoint.value"
	// The published target hash must describe this exact connection, or the run
	// stops at the "target changed" gate before ever calling the API.
	st.Bindings = []PublishedBinding{{AttributeID: "title", ConnectionID: source.ID, ConnectionName: source.Name, TargetHash: connectionTargetHash(source)}}
	v := publishedTestVersion(t, r, st, "api-v2")
	view, err := e.LoadPublishedReadView(context.Background(), publishedTestTenant, v.ID)
	require.NoError(t, err)

	_, err = e.QueryPublishedView(context.Background(), publishedTestTenant, "reader", view, "订单", nil, 5, nil)
	require.Error(t, err)
	message := err.Error()
	require.Contains(t, message, "订单", "the error must name the object")
	require.Contains(t, message, "传感器平台", "the error must name the connection")
	require.Contains(t, message, "HTTP 500", "the error must carry the status")
	require.Contains(t, message, "不要改用翻页、导出或沙箱脚本绕过", "the error must forbid the bypass")
	require.Contains(t, message, "不是权限或本体缺失", "the error must not be read as a permission problem")
}

// HTTP status codes reach the caller; response bodies never do.
func TestProbeAPIReportsStatusWithoutBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte("secret-token-should-not-leak"))
	}))
	defer srv.Close()
	_, err := ProbeAPI(context.Background(), srv.URL, "none", nil)
	require.Error(t, err)
	require.Contains(t, err.Error(), "HTTP 401")
	require.NotContains(t, err.Error(), "secret-token")
	require.False(t, strings.Contains(err.Error(), "http://"), "the URL must not be echoed")
}
