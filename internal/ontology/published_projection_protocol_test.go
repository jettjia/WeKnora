package ontology

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type projectionTestAuthTransport struct{ base http.RoundTripper }

func (t projectionTestAuthTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	copy := req.Clone(req.Context())
	copy.Header = req.Header.Clone()
	copy.Header.Set("X-API-Key", "test-key")
	return t.base.RoundTrip(copy)
}

func isolatedProtocolURL(endpoint string) error {
	u, err := url.Parse(endpoint)
	if err != nil {
		return fmt.Errorf("invalid isolated protocol endpoint")
	}
	ip := net.ParseIP(u.Hostname())
	if ip == nil || !ip.IsLoopback() || u.Scheme != "http" || u.User != nil || u.Opaque != "" || u.Path != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.RawFragment != "" || u.Port() == "" {
		return fmt.Errorf("isolated protocol endpoint requires numeric loopback, explicit port and no URL extras")
	}
	return nil
}

func TestIsolatedProtocolURL(t *testing.T) {
	for _, endpoint := range []string{"http://127.0.0.1:18001", "http://[::1]:18001"} {
		require.NoError(t, isolatedProtocolURL(endpoint))
	}
	for _, endpoint := range []string{"", "http://localhost:18001", "http://127.0.0.1", "https://127.0.0.1:1", "http://user@127.0.0.1:1", "http://127.0.0.1:1/", "http://127.0.0.1:1?", "http://127.0.0.1:1?a=b", "http://127.0.0.1:1#secret", "http://192.0.2.1:1"} {
		require.Error(t, isolatedProtocolURL(endpoint), endpoint)
	}
}

// Opt-in integration with the isolated fake or actual-wheel engine subprocess.
// Only loopback is accepted; never point this test at a deployed engine.
func TestPublishedProjectionPythonProtocol(t *testing.T) {
	endpoint := os.Getenv("ONTOLOGY_TEST_PUBLISHED_PROTOCOL_URL")
	if endpoint == "" {
		if os.Getenv("ONTOLOGY_TEST_PUBLISHED_PROTOCOL_REQUIRED") == "true" {
			t.Fatal("explicit protocol acceptance requires a freshly provisioned endpoint")
		}
		t.Skip("requires the isolated local Python protocol test server")
	}
	require.NoError(t, isolatedProtocolURL(endpoint))
	e, _ := newTestEngine(t)
	e.ec = NewEngineClientWithAPIKey(endpoint, 10*time.Second, "test-key")
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	t.Cleanup(transport.CloseIdleConnections)
	e.ec.http.Transport = transport
	ctx := context.Background()
	d, err := e.CreateDomain(ctx, 7, "tester", &Domain{Name: "协议域中文" + newID(), Status: StatusActive})
	require.NoError(t, err)
	o, err := e.CreateObject(ctx, 7, "tester", &Object{DomainID: d.ID, Name: "初始对象<中文>\u2028\u2029"})
	require.NoError(t, err)
	v1 := deliveryPublish(t, e)
	state, err := e.ProjectionStatus(ctx, 7)
	require.NoError(t, err)
	require.Equal(t, "synced", state.Status, state.ErrorCode)
	result, err := e.DomainSparqlQuery(ctx, 7, "tester", d.ID, `SELECT ?label WHERE { ?s <http://www.w3.org/2000/01/rdf-schema#label> ?label } ORDER BY ?label`)
	require.NoError(t, err)
	require.Contains(t, resultText(result), "初始对象")
	o.Name = "只在工作区"
	require.NoError(t, e.repo.SaveObject(ctx, o))
	result, err = e.DomainSparqlQuery(ctx, 7, "tester", d.ID, `SELECT ?label WHERE { ?s <http://www.w3.org/2000/01/rdf-schema#label> ?label } ORDER BY ?label`)
	require.NoError(t, err)
	require.NotContains(t, resultText(result), "只在工作区")
	v2 := deliveryPublish(t, e)
	require.NotEqual(t, v1.ID, v2.ID)
	result, err = e.DomainSparqlQuery(ctx, 7, "tester", d.ID, `SELECT ?label WHERE { ?s <http://www.w3.org/2000/01/rdf-schema#label> ?label } ORDER BY ?label`)
	require.NoError(t, err)
	require.Contains(t, resultText(result), "只在工作区")
	require.NotContains(t, resultText(result), "初始对象")
	_, err = e.Rollback(ctx, 7, "tester", v1.ID)
	require.NoError(t, err)
	result, err = e.DomainSparqlQuery(ctx, 7, "tester", d.ID, `SELECT ?label WHERE { ?s <http://www.w3.org/2000/01/rdf-schema#label> ?label } ORDER BY ?label`)
	require.NoError(t, err)
	require.Contains(t, resultText(result), "初始对象")
	require.NotContains(t, resultText(result), "只在工作区")
	require.NoError(t, e.repo.DeleteObject(ctx, 7, o.ID))
	deliveryPublish(t, e)
	result, err = e.DomainSparqlQuery(ctx, 7, "tester", d.ID, `SELECT ?label WHERE { ?s <http://www.w3.org/2000/01/rdf-schema#label> ?label } ORDER BY ?label`)
	require.NoError(t, err)
	require.NotContains(t, resultText(result), "初始对象")
	state, err = e.ProjectionStatus(ctx, 7)
	require.NoError(t, err)
	require.EqualValues(t, 4, state.ConfirmedGeneration)
}

func resultText(result *SparqlResult) string {
	var out strings.Builder
	for _, row := range result.Rows {
		for _, value := range row {
			if text, ok := value.(string); ok {
				out.WriteString(text)
			}
		}
	}
	return out.String()
}
