package ontology

// This listener exists only in the Go test binary and requires explicit opt-in.
// It is not SSO or an engine integration fixture: projection delivery uses a
// bounded loopback HTTP fake, while handlers/services/snapshots/SQLite are real.
import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/signal"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestC3BrowserHarness(t *testing.T) {
	if os.Getenv("C3_BROWSER_HARNESS") != "1" {
		t.Skip("explicit C3_BROWSER_HARNESS=1 invocation only")
	}
	ready := os.Getenv("C3_BROWSER_READY")
	require.NotEmpty(t, ready)
	var secret [32]byte
	_, err := rand.Read(secret[:])
	require.NoError(t, err)
	token := hex.EncodeToString(secret[:])
	e, repo := newTestEngine(t)
	sqlDB, err := repo.DB().DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	e.cfg.EnforceDomainGrants = true
	e.cfg.SecretKey = "c3-dummy-encryption-key-not-a-production-secret"
	var reads atomic.Int64
	var mode atomic.Value
	mode.Store("passed")
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/records" {
			http.Error(w, "unexpected fake source path", 404)
			return
		}
		reads.Add(1)
		select {
		case <-time.After(180 * time.Millisecond):
		case <-r.Context().Done():
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch mode.Load().(string) {
		case "source_error":
			w.WriteHeader(500)
			_, _ = w.Write([]byte("C3_SECRET_SOURCE_ERROR SELECT private WHERE token=C3_AUTH_CANARY"))
		case "assertion_failed":
			_, _ = w.Write([]byte(`{"data":[]}`))
		default:
			_, _ = w.Write([]byte(`{"data":[{"title":"C3_PRIVATE_ROW_CANARY"}]}`))
		}
	}))
	defer source.Close()
	fake := &projectionFake{}
	projection := httptest.NewServer(http.HandlerFunc(fake.serve))
	defer projection.Close()
	e.ec = NewEngineClient(projection.URL, 3*time.Second)
	ctx := context.Background()
	domain, err := e.CreateDomain(ctx, 7, "editor", &Domain{Name: "C3 browser domain", Status: StatusActive})
	require.NoError(t, err)
	obj, err := e.CreateObject(ctx, 7, "editor", &Object{DomainID: domain.ID, Name: "Records"})
	require.NoError(t, err)
	attr, err := e.CreateAttribute(ctx, 7, "editor", &Attribute{ObjectID: obj.ID, Name: "Title", Type: AttrString, Bind: "source.records.title"})
	require.NoError(t, err)
	action, err := e.CreateAction(ctx, 7, "editor", &Action{
		DomainID: domain.ID, Name: "C3 action readiness", Binding: ActionBindingAPI, Status: ObjectPublished,
		BindingConfig: types.JSON(fmt.Sprintf(`{"source":"inline","url":%q,"method":"POST","authType":"none"}`, source.URL+"/action")),
		ParamsSchema:  types.JSON(`[]`),
	})
	require.NoError(t, err)
	cq, err := e.CreateCQ(ctx, 7, "editor", &CompetencyQuestion{DomainID: domain.ID, Question: "Records have titles?", Priority: "P1"})
	require.NoError(t, err)
	conn := &Connection{ID: "c3-source", TenantID: 7, Name: "source", Kind: ConnKindAPI, URL: source.URL + "/records", Status: ConnOK, StructureSnapshot: types.JSON(`[{"schema":"","name":"records","columns":[{"name":"title"}]}]`)}
	require.NoError(t, repo.CreateConnection(ctx, conn))
	// Same-schema and cross-schema duplicates, missing/mismatched namespace, and
	// unique tables are metadata only: no real database service is opened.
	dbconn := &Connection{ID: "c3-db", TenantID: 7, Name: "catalog", Kind: ConnKindDB, DBType: "mysql", Database: "main", Status: ConnOK, StructureSnapshot: types.JSON(`[{"schema":"main","name":"good","columns":[{"name":"id"}]},{"schema":"main","name":"fresh","columns":[{"name":"id"}]},{"schema":"main","name":"dupe","columns":[{"name":"id"}]},{"schema":"main","name":"dupe","columns":[{"name":"id"}]},{"schema":"other","name":"dupe","columns":[{"name":"id"}]},{"schema":"","name":"missing","columns":[{"name":"id"}]},{"schema":"other","name":"mismatch","columns":[{"name":"id"}]}]`)}
	require.NoError(t, repo.CreateConnection(ctx, dbconn))
	initialDBStructure := append(types.JSON(nil), dbconn.StructureSnapshot...)
	for _, g := range []Grant{{ID: newID(), TenantID: 7, DomainID: domain.ID, SubjectType: SubjectUser, SubjectID: "editor", Role: GrantOwner}, {ID: newID(), TenantID: 7, DomainID: domain.ID, SubjectType: SubjectUser, SubjectID: "viewer", Role: GrantViewer}} {
		require.NoError(t, repo.DB().Create(&g).Error)
	}
	gin.SetMode(gin.TestMode)
	router := gin.New()
	// Token authenticates transport only; identities have actual fixture grants,
	// and contributor middleware checks the current domain role on every write.
	auth := func(c *gin.Context) {
		host, _, err := net.SplitHostPort(c.Request.RemoteAddr)
		if err != nil || net.ParseIP(host) == nil || !net.ParseIP(host).IsLoopback() || subtle.ConstantTimeCompare([]byte(c.GetHeader("X-C3-Token")), []byte(token)) != 1 {
			c.AbortWithStatus(401)
			return
		}
		user := c.GetHeader("X-C3-Identity")
		if user != "editor" && user != "viewer" {
			c.AbortWithStatus(401)
			return
		}
		c.Set(types.TenantIDContextKey.String(), uint64(7))
		c.Set(types.UserIDContextKey.String(), user)
		caller := types.Caller{TenantID: 7, UserID: user, Role: types.TenantRoleContributor}
		c.Request = c.Request.WithContext(types.WithCaller(c.Request.Context(), caller))
		c.Next()
	}
	viewer := func(c *gin.Context) { c.Next() }
	role := func(required string) gin.HandlerFunc {
		return func(c *gin.Context) {
			if err := e.AuthorizeDomainAccess(c.Request.Context(), 7, c.GetString(types.UserIDContextKey.String()), domain.ID, required); err != nil {
				c.AbortWithStatus(403)
				return
			}
			c.Next()
		}
	}
	registerRoutes(router.Group("/api/v1", auth), NewHandler(e), viewer, role(GrantEditor), role(GrantOwner))
	controls := router.Group("/__c3", auth)
	controls.GET("/state", func(c *gin.Context) {
		var count int64
		require.NoError(t, repo.DB().Model(&CQValidationRun{}).Count(&count).Error)
		c.JSON(200, gin.H{"reads": reads.Load(), "runs": count, "domainId": domain.ID, "objectId": obj.ID, "attributeId": attr.ID, "actionId": action.ID, "cqId": cq.ID})
	})
	controls.POST("/mode/:mode", role(GrantOwner), func(c *gin.Context) {
		next := c.Param("mode")
		switch next {
		case "passed", "assertion_failed", "source_error":
			mode.Store(next)
			conn.Status = ConnOK
		case "blocked":
			conn.Status = ConnOff
		case "stale":
			require.NoError(t, repo.DB().Model(&CompetencyQuestion{}).Where("id = ?", cq.ID).Update("question", "Changed draft question").Error)
		case "metadata-original":
			dbconn.StructureSnapshot = append(types.JSON(nil), initialDBStructure...)
			require.NoError(t, repo.SaveConnection(ctx, dbconn))
		case "metadata-stale":
			dbconn.StructureSnapshot = types.JSON(`[{"schema":"main","name":"good","columns":[{"name":"id"}]}]`)
			require.NoError(t, repo.SaveConnection(ctx, dbconn))
		case "history":
			// History fixtures, never evidence of source execution. Copy only safe run
			// metadata so pagination is bounded without doing twenty real reads.
			var last CQValidationRun
			require.NoError(t, repo.DB().Order("created_at DESC").First(&last).Error)
			for i := 0; i < 22; i++ {
				row := last
				row.ID = newID()
				row.CreatedAt = time.Now().Add(time.Duration(i) * time.Millisecond)
				require.NoError(t, repo.DB().Create(&row).Error)
			}
		default:
			c.AbortWithStatus(400)
			return
		}
		require.NoError(t, repo.SaveConnection(ctx, conn))
		c.JSON(200, gin.H{"ok": true})
	})
	router.NoRoute(func(c *gin.Context) { c.JSON(404, gin.H{"error": "unknown C3 harness route"}) })
	server := httptest.NewServer(router)
	defer server.Close()
	require.True(t, strings.HasPrefix(server.URL, "http://127.0.0.1:"))
	data, _ := json.Marshal(map[string]string{"url": server.URL, "token": token, "domainId": domain.ID, "objectId": obj.ID, "attributeId": attr.ID, "cqId": cq.ID})
	require.NoError(t, os.WriteFile(ready, data, 0600))
	defer os.Remove(ready)
	fmt.Println("C3_BROWSER_READY")
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGTERM, os.Interrupt)
	defer signal.Stop(stop)
	select {
	case <-stop:
	case <-time.After(8 * time.Minute):
		t.Error("browser harness timed out")
	}
}
