package ontology

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/ontology/dbinspector"
	"github.com/stretchr/testify/require"
	gormlogger "gorm.io/gorm/logger"
)

// Exercise the public read path, not just an outer timeout goroutine. Both the
// source handler and the caller must finish when the source context is canceled.
func TestCQSourcePublishedAPICancellation(t *testing.T) {
	for _, phase := range []string{"response_headers", "response_body", "oauth_token", "oauth_body"} {
		t.Run(phase, func(t *testing.T) {
			e, r, st := publishedTestEngine(t)
			e.cfg.SecretKey = "local-source-test-key"
			started, stopped := make(chan struct{}), make(chan struct{})
			release := make(chan struct{})
			var dataCalls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				_, _ = io.Copy(io.Discard, req.Body)
				isOAuth := strings.HasPrefix(phase, "oauth")
				if isOAuth && req.URL.Path != "/token" {
					dataCalls.Add(1)
					_, _ = io.WriteString(w, `{"data":[{"title":"should-not-return"}]}`)
					return
				}
				if phase == "response_body" || phase == "oauth_body" {
					w.Header().Set("Content-Type", "application/json")
					_, _ = io.WriteString(w, `{"partial":`)
					w.(http.Flusher).Flush()
				}
				close(started)
				select {
				case <-req.Context().Done():
					close(stopped)
				case <-release:
				}
			}))
			defer srv.Close()
			// Ensure failed assertions can release the handler before srv.Close.
			defer close(release)
			conn := Connection{ID: "cq-source", TenantID: publishedTestTenant, Name: "source", Kind: ConnKindAPI, URL: srv.URL + "/data", Status: ConnOK}
			if strings.HasPrefix(phase, "oauth") {
				conn.AuthType = "oauth2"
				auth, err := json.Marshal(map[string]string{"tokenUrl": srv.URL + "/token", "clientId": "local-id", "secret": "local-secret"})
				require.NoError(t, err)
				conn.AuthEnc, err = encryptSecret(e.cfg.SecretKey, string(auth))
				require.NoError(t, err)
			}
			require.NoError(t, r.CreateConnection(context.Background(), &conn))
			st.Bindings = []PublishedBinding{{AttributeID: "title", ConnectionID: conn.ID, ConnectionName: conn.Name, TargetHash: connectionTargetHash(&conn)}}
			v := publishedTestVersion(t, r, st, "v1")
			view, err := e.LoadPublishedReadView(context.Background(), publishedTestTenant, v.ID)
			require.NoError(t, err)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			timer := time.AfterFunc(3*time.Second, cancel)
			defer timer.Stop()
			go func() {
				select {
				case <-started:
					cancel()
				case <-ctx.Done():
				}
			}()
			result, err := e.QueryPublishedView(ctx, publishedTestTenant, "reader", view, "订单", nil, 5, nil)
			require.ErrorIs(t, err, context.Canceled)
			require.Nil(t, result)
			select {
			case <-stopped:
			case <-time.After(time.Second):
				t.Fatal("source request did not observe cancellation")
			}
			require.Zero(t, dataCalls.Load(), "a canceled token request must not proceed to the API")
		})
	}
}

func TestCQSourceProbeRefusesCredentialRedirects(t *testing.T) {
	var redirected atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		redirected.Add(1)
		_, _ = io.WriteString(w, `{"access_token":"unsafe","data":[]}`)
	}))
	defer target.Close()
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"?echo=local-secret", http.StatusTemporaryRedirect)
	}))
	defer source.Close()
	for _, mode := range []string{"bearer", "apikey", "oauth2"} {
		t.Run(mode, func(t *testing.T) {
			auth := map[string]string{"token": "local-secret", "key": "local-secret", "tokenUrl": source.URL, "clientId": "local-id", "secret": "local-secret"}
			result, err := ProbeAPI(context.Background(), source.URL, mode, auth)
			require.ErrorContains(t, err, "307")
			require.NotContains(t, err.Error(), "local-secret")
			require.NotContains(t, err.Error(), source.URL)
			require.Nil(t, result)
		})
	}
	require.Zero(t, redirected.Load())
}

func TestCQSourceProbeBoundedReadsAndSafeErrors(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
	}{
		{"oversize", 200, `{"data":"` + strings.Repeat("x", 1<<20) + `"}`},
		{"invalid_json", 200, `{"secret":"local-secret"`},
		{"source_error", 500, "local-secret source SQL/filter error"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer srv.Close()
			result, err := ProbeAPI(context.Background(), srv.URL, "none", nil)
			require.Error(t, err)
			require.Nil(t, result)
			require.NotContains(t, err.Error(), "local-secret")
		})
	}
	_, err := ProbeAPI(context.Background(), "://local-secret", "none", nil)
	require.Error(t, err)
	require.NotContains(t, err.Error(), "local-secret")
	_, err = ProbeAPI(context.Background(), "http://127.0.0.1:1?key=local-secret", "none", nil)
	require.Error(t, err)
	require.NotContains(t, err.Error(), "local-secret")
	_, err = readProbeBody(context.Background(), failingCQReader{})
	require.Error(t, err)
	require.NotContains(t, err.Error(), "local-secret")
}

type failingCQReader struct{}

func (failingCQReader) Read([]byte) (int, error) { return 0, errors.New("local-secret") }

func TestCQSourceAPIObservedColumnsAndSample(t *testing.T) {
	for _, tc := range []struct {
		name    string
		body    string
		filters map[string]string
		columns []string
		rows    int
	}{
		{"missing", `{"data":[{"other":"value"}]}`, nil, []string{}, 1},
		{"null_is_present", `{"data":[{"title":null}]}`, nil, []string{"title"}, 1},
		{"nested", `{"data":[{"nested":{"id":7}}]}`, nil, []string{"nested.id"}, 1},
		{"filtered_empty_schema", `{"data":[{"title":"actual"}]}`, map[string]string{"title": "absent"}, []string{"title"}, 0},
		{"empty_array_no_schema", `{"data":[]}`, nil, []string{}, 0},
		{"bounded_before_filter", `{"data":[{"title":"first"},{"title":"second","nested":{"id":7}}]}`, map[string]string{"title": "second"}, []string{"title"}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, tc.body) }))
			defer srv.Close()
			e := &Engine{}
			result, err := e.APIQuery(context.Background(), 1, &Connection{Name: "api", URL: srv.URL}, []Attribute{{Name: "title", Bind: "api.endpoint.title"}, {Name: "nested", Bind: "api.endpoint.nested.id"}}, tc.filters, 1)
			require.NoError(t, err)
			require.Equal(t, tc.columns, result.Columns)
			require.Len(t, result.Rows, tc.rows)
		})
	}
}

func TestCQSourceAmbiguousFilterFailsBeforeSource(t *testing.T) {
	e := &Engine{}
	attrs := []Attribute{{Name: "first", Bind: "source.records.title"}, {Name: "TITLE", Bind: "source.records.other"}}
	called := false
	resolver := func(context.Context, uint64, string, []Attribute) (*resolvedObjectQueryConnection, error) {
		called = true
		return nil, errors.New("should not resolve")
	}
	result, err := e.executeResolvedObjectQuery(context.Background(), 1, "records", attrs, map[string]string{"title": "local-secret"}, 5, resolver)
	require.ErrorIs(t, err, ErrInvalid)
	require.Nil(t, result)
	require.False(t, called)
	require.NotContains(t, err.Error(), "local-secret")
}

// A local TCP peer intentionally never sends a MySQL handshake. This catches
// gorm.Open's otherwise uncancellable SELECT VERSION initialization probe.
func TestCQSourceSQLConnectionCancellation(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer listener.Close()
	accepted, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		close(accepted)
		_, _ = io.Copy(io.Discard, conn)
		close(stopped)
	}()
	addr := listener.Addr().(*net.TCPAddr)
	e, repo := newTestEngine(t)
	e.cfg.SecretKey = "local-source-key"
	password, err := encryptSecret(e.cfg.SecretKey, "local-password")
	require.NoError(t, err)
	structure, err := json.Marshal([]SnapshotTable{{Schema: "local", Name: "records", Columns: []dbinspector.ColumnSchema{{Name: "title"}}}})
	require.NoError(t, err)
	conn := &Connection{ID: "cq-db-source", TenantID: 1, Name: "source", Kind: ConnKindDB, DBType: "mysql", Host: "127.0.0.1", Port: addr.Port, Database: "local", PasswordEnc: password, Status: ConnOK, StructureSnapshot: structure}
	require.NoError(t, repo.CreateConnection(context.Background(), conn))
	target, err := resolveDBReadTarget(conn, []Attribute{{Name: "title", Bind: "source.records.title"}})
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	defer cancel()
	start := time.Now()
	result, err := e.executeResolvedObjectQuery(ctx, 1, "records", []Attribute{{Name: "title", Bind: "source.records.title"}}, nil, 1,
		func(context.Context, uint64, string, []Attribute) (*resolvedObjectQueryConnection, error) {
			return &resolvedObjectQueryConnection{Connection: conn, DBReadTarget: target}, nil
		})
	require.Error(t, err)
	require.Nil(t, result)
	require.ErrorIs(t, ctx.Err(), context.DeadlineExceeded)
	require.Less(t, time.Since(start), 2*time.Second)
	select {
	case <-accepted:
	default:
		t.Fatal("source was never reached")
	}
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("source connection survived query deadline")
	}
}

func TestCQSourceDuckDBAndKBCancellation(t *testing.T) {
	t.Run("duckdb", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "source.duckdb")
		db, err := sql.Open("duckdb", path)
		require.NoError(t, err)
		_, err = db.Exec(`CREATE VIEW records AS SELECT SUM(i) AS title FROM range(1000000000000) t(i)`)
		require.NoError(t, err)
		_, err = db.Exec(`CREATE TABLE empty_records (title VARCHAR)`)
		require.NoError(t, err)
		require.NoError(t, db.Close())
		empty, err := (&Engine{}).DuckDBQuery(context.Background(), 1, &Connection{Name: "source", Database: path}, []Attribute{{Bind: "source.empty_records.title"}}, nil, 1)
		require.NoError(t, err)
		require.Empty(t, empty.Rows)
		require.Equal(t, []string{"title"}, empty.Columns, "SQL result schema survives empty rows")
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		result, err := (&Engine{}).DuckDBQuery(ctx, 1, &Connection{Name: "source", Database: path}, []Attribute{{Bind: "source.records.title"}}, nil, 1)
		require.Error(t, err)
		require.Nil(t, result)
		require.ErrorIs(t, ctx.Err(), context.DeadlineExceeded)
	})
	t.Run("kb", func(t *testing.T) {
		e, r := newTestEngine(t)
		require.NoError(t, r.DB().Exec(`CREATE TABLE knowledges (tenant_id INTEGER, knowledge_base_id TEXT, title TEXT, type TEXT, file_name TEXT, created_at DATETIME, deleted_at DATETIME)`).Error)
		empty, err := e.KBDocumentQuery(context.Background(), 1, &Connection{Name: "kb", Database: "kb"}, nil, nil, 1)
		require.NoError(t, err)
		require.Empty(t, empty.Rows)
		require.Equal(t, []string{"title", "type", "file_name", "created_at"}, empty.Columns)
		require.NoError(t, r.DB().Exec(`DROP TABLE knowledges`).Error)
		require.NoError(t, r.DB().Exec(`CREATE VIEW knowledges AS WITH RECURSIVE n(x) AS (VALUES(1) UNION ALL SELECT x+1 FROM n WHERE x<1000000000) SELECT 1 AS tenant_id, 'kb' AS knowledge_base_id, CAST(SUM(x) AS TEXT) AS title, '' AS type, '' AS file_name, NULL AS created_at, NULL AS deleted_at FROM n`).Error)
		var logs bytes.Buffer
		logger := gormlogger.New(log.New(&logs, "", 0), gormlogger.Config{LogLevel: gormlogger.Info})
		original := r.DB().Config.Logger
		r.DB().Config.Logger = logger
		defer func() { r.DB().Config.Logger = original }()
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		result, err := e.KBDocumentQuery(ctx, 1, &Connection{Name: "kb", Database: "kb"}, nil, map[string]string{"title": "local-secret"}, 1)
		require.Error(t, err)
		require.Nil(t, result)
		require.ErrorIs(t, ctx.Err(), context.DeadlineExceeded)
		require.Same(t, logger, r.DB().Config.Logger, "source read must not mutate repository logging")
		require.Empty(t, logs.String(), "source values and errors must not be traced")
	})
}
