package ontology

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/Tencent/WeKnora/internal/types"
)

// newEnforcingRouter mounts the module with domain-grant enforcement ON and a
// caller the test controls, so the per-domain read gate can be exercised through
// the real HTTP surface. The route-level middleware is passed through on
// purpose: it proves only a tenant role, which is exactly the gap being tested.
func newEnforcingRouter(t *testing.T, userID string) (*gin.Engine, *Engine) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "ont.db")), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(ModuleModels()...))
	cfg := Config{Enabled: true, EngineURL: "http://127.0.0.1:1", Timeout: 0, AuditLimit: 50, EnforceDomainGrants: true}
	eng, err := NewEngine(cfg, db)
	require.NoError(t, err)
	eng.actionIdentityResolver = testActionIdentity

	r := gin.New()
	auth := func(c *gin.Context) {
		c.Set(types.TenantIDContextKey.String(), uint64(7))
		c.Set(types.UserIDContextKey.String(), userID)
		c.Next()
	}
	passthrough := func(c *gin.Context) { c.Next() }
	registerRoutes(r.Group("/api/v1", auth), NewHandler(eng), passthrough, passthrough, passthrough)
	return r, eng
}

// An export carries the whole domain: objects, attributes and their physical
// bindings. The route only requires a tenant-level viewer role, so a tenant
// viewer who was never granted the domain could download it. Every read of one
// domain's content must recheck the per-domain grant.
func TestDomainReadHandlersRequireDomainGrant(t *testing.T) {
	r, eng := newEnforcingRouter(t, "stranger")
	ctx := context.Background()

	granted, err := eng.CreateDomain(ctx, 7, "owner", &Domain{Name: "销售域", Status: StatusActive})
	require.NoError(t, err)
	obj, err := eng.CreateObject(ctx, 7, "owner", &Object{DomainID: granted.ID, Name: "订单"})
	require.NoError(t, err)
	_, err = eng.CreateAttribute(ctx, 7, "owner", &Attribute{ObjectID: obj.ID, Name: "标题", Type: AttrString, Bind: "source.records.title"})
	require.NoError(t, err)

	// Every one of these answers with content that belongs to the domain.
	for _, path := range []string{
		"/api/v1/ontology/domains/" + granted.ID + "/stats",
		"/api/v1/ontology/domains/" + granted.ID + "/grants",
		"/api/v1/ontology/domains/" + granted.ID + "/ttl",
		"/api/v1/ontology/domains/" + granted.ID + "/skill",
		"/api/v1/ontology/domains/" + granted.ID + "/objects",
		"/api/v1/ontology/domains/" + granted.ID + "/relations",
		"/api/v1/ontology/domains/" + granted.ID + "/actions",
		"/api/v1/ontology/domains/" + granted.ID + "/cqs",
		"/api/v1/ontology/domains/" + granted.ID + "/vocabularies",
		"/api/v1/ontology/objects/" + obj.ID,
		"/api/v1/ontology/domains/" + granted.ID + "/export",
		"/api/v1/ontology/domains/" + granted.ID + "/export-ontology",
	} {
		w := doRaw(r, path)
		require.Equal(t, http.StatusForbidden, w.Code, "%s must not be readable without a grant", path)
	}

	// Grant viewer on this one domain: the reads open up.
	_, err = eng.CreateGrant(ctx, 7, "owner", &Grant{
		DomainID: granted.ID, SubjectType: SubjectUser, SubjectID: "stranger", SubjectName: "stranger", Role: GrantViewer,
	})
	require.NoError(t, err)
	for _, path := range []string{
		"/api/v1/ontology/domains/" + granted.ID + "/objects",
		"/api/v1/ontology/domains/" + granted.ID + "/export",
		"/api/v1/ontology/domains/" + granted.ID + "/export-ontology",
	} {
		w := doRaw(r, path)
		require.Equal(t, http.StatusOK, w.Code, "%s must open once the grant exists", path)
	}
}

// A version holds every domain, so the gate is "can see at least one domain in
// this version". An account with no grants must not download the whole model,
// and a diff must not be readable either.
func TestVersionReadsRequireSomeDomainGrant(t *testing.T) {
	r, eng := newEnforcingRouter(t, "stranger")
	ctx := context.Background()
	domain, err := eng.CreateDomain(ctx, 7, "owner", &Domain{Name: "销售域", Status: StatusActive})
	require.NoError(t, err)
	obj, err := eng.CreateObject(ctx, 7, "owner", &Object{DomainID: domain.ID, Name: "订单"})
	require.NoError(t, err)
	_, err = eng.CreateAttribute(ctx, 7, "owner", &Attribute{ObjectID: obj.ID, Name: "标题", Type: AttrString})
	require.NoError(t, err)
	version := testVersionForTenant(t, eng.repo, 7, &elementState{
		Domains:    []Domain{*domain},
		Objects:    []Object{*obj},
		Attributes: []Attribute{{ID: "a1", TenantID: 7, ObjectID: obj.ID, Name: "标题", Type: AttrString}},
	}, "v1")

	for _, path := range []string{
		"/api/v1/ontology/versions/" + version.ID + "/snapshot",
		"/api/v1/ontology/versions/" + version.ID + "/compare/" + version.ID,
	} {
		w := doRaw(r, path)
		require.Equal(t, http.StatusForbidden, w.Code, "%s must not leak a whole publication", path)
	}

	_, err = eng.CreateGrant(ctx, 7, "owner", &Grant{
		DomainID: domain.ID, SubjectType: SubjectUser, SubjectID: "stranger", SubjectName: "stranger", Role: GrantViewer,
	})
	require.NoError(t, err)
	w := doRaw(r, "/api/v1/ontology/versions/"+version.ID+"/snapshot")
	require.Equal(t, http.StatusOK, w.Code, "a viewer with one domain may download the publication it belongs to")
}

// testVersionForTenant stores a version for an arbitrary tenant. The shared
// publishedTestVersion fixture is pinned to publishedTestTenant, and a version
// committed under the wrong tenant reads as "not found", which would make an
// authorization test pass for the wrong reason.
func testVersionForTenant(t *testing.T, r *Repository, tenantID uint64, st *elementState, name string) *Version {
	t.Helper()
	raw, err := json.Marshal(st)
	require.NoError(t, err)
	hash, err := snapshotContentHash(raw)
	require.NoError(t, err)
	v := &Version{ID: newID(), TenantID: tenantID, Version: name, Kind: VersionRelease, Snapshot: types.JSON(raw), ContentHash: hash, PublishedAt: time.Now()}
	require.NoError(t, r.CreateVersion(context.Background(), v))
	return v
}

func doRaw(r *gin.Engine, path string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, bytes.NewReader(nil))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

// The gate must be inert when enforcement is disabled, which is how existing
// deployments and the older handler tests run.
func TestDomainReadGateRespectsEnforcementSwitch(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "ont.db")), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(ModuleModels()...))
	eng, err := NewEngine(Config{Enabled: true, EngineURL: "http://127.0.0.1:1", EnforceDomainGrants: false}, db)
	require.NoError(t, err)
	eng.actionIdentityResolver = testActionIdentity
	domain, err := eng.CreateDomain(context.Background(), 7, "owner", &Domain{Name: "销售域", Status: StatusActive})
	require.NoError(t, err)

	r := gin.New()
	auth := func(c *gin.Context) {
		c.Set(types.TenantIDContextKey.String(), uint64(7))
		c.Set(types.UserIDContextKey.String(), "stranger")
		c.Next()
	}
	passthrough := func(c *gin.Context) { c.Next() }
	registerRoutes(r.Group("/api/v1", auth), NewHandler(eng), passthrough, passthrough, passthrough)

	w := doRaw(r, "/api/v1/ontology/domains/"+domain.ID+"/objects")
	require.Equal(t, http.StatusOK, w.Code, "enforcement off keeps the previous behaviour")
	_ = json.Marshal
}
