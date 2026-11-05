package ontology

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func publishedSparqlFixture(t *testing.T) (*Engine, *Repository, ProjectionState) {
	t.Helper()
	e, r := newTestEngineEnforce(t, true)
	require.NoError(t, r.DB().AutoMigrate(&ProjectionState{}))
	state := ProjectionState{TenantID: publishedTestTenant, Key: "b3-" + newID(), Generation: 4, VersionID: "v1", Version: "v1.0.0", SnapshotHash: "snap2_snapshot", PayloadHash: "payload", ConfirmedGeneration: 4, ConfirmedVersionID: "v1", Status: "synced"}
	require.NoError(t, r.DB().Create(&state).Error)
	// No workspace objects/attributes or Version rows: the only formal model
	// source is the already confirmed engine package, not a workspace repair.
	require.NoError(t, r.DB().Create(&Domain{ID: "sales", TenantID: publishedTestTenant, Name: "草稿域", Status: StatusDraft}).Error)
	require.NoError(t, r.DB().Create(&Grant{ID: newID(), TenantID: publishedTestTenant, DomainID: "sales", SubjectType: SubjectUser, SubjectID: "reader", Role: GrantViewer}).Error)
	return e, r, state
}
func publishedSparqlServer(t *testing.T, e *Engine, handler func(PublishedProjectionQuery) *PublishedProjectionQueryResult) *atomic.Int32 {
	t.Helper()
	calls := new(atomic.Int32)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != http.MethodPost || r.URL.Path != "/api/weknora/published/query" {
			t.Errorf("unexpected legacy endpoint %s %s", r.Method, r.URL.Path)
			w.WriteHeader(500)
			return
		}
		var req PublishedProjectionQuery
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			w.WriteHeader(400)
			return
		}
		result := handler(req)
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(result); err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(s.Close)
	e.ec = NewEngineClient(s.URL, 5*time.Second)
	return calls
}
func publishedSparqlReply(req PublishedProjectionQuery) *PublishedProjectionQueryResult {
	return &PublishedProjectionQueryResult{ProjectionReceipt: req.ProjectionReceipt, DomainID: req.DomainID, Columns: []string{"label"}, Rows: []map[string]any{{"label": "v1", "nested": map[string]any{"items": []any{map[string]any{"label": "v1"}}}}}, Total: 1}
}

func TestPublishedSparqlExactRequestAndCacheIsolation(t *testing.T) {
	e, r, state := publishedSparqlFixture(t)
	query := "PREFIX rdfs: <http://www.w3.org/2000/01/rdf-schema#> SELECT ?s WHERE { ?s ?p ?o }"
	governed, err := validateSparqlQuery(query)
	require.NoError(t, err)
	calls := publishedSparqlServer(t, e, func(req PublishedProjectionQuery) *PublishedProjectionQueryResult {
		require.Equal(t, PublishedProjectionQuery{ProjectionReceipt: sparqlReceipt(&state), DomainID: "sales", Query: governed}, req)
		return publishedSparqlReply(req)
	})
	ctx := context.Background()
	first, err := e.DomainSparqlQuery(ctx, publishedTestTenant, "reader", "sales", query)
	require.NoError(t, err)
	require.False(t, first.Cached)
	require.Equal(t, sparqlReceipt(&state), first.Metadata)
	first.Columns[0] = "mutated"
	first.Rows[0]["nested"].(map[string]any)["items"].([]any)[0].(map[string]any)["label"] = "mutated"
	hit, err := e.DomainSparqlQuery(ctx, publishedTestTenant, "reader", "sales", query)
	require.NoError(t, err)
	require.True(t, hit.Cached)
	require.Equal(t, "label", hit.Columns[0])
	require.Equal(t, "v1", hit.Rows[0]["nested"].(map[string]any)["items"].([]any)[0].(map[string]any)["label"])
	hit.Rows[0]["label"] = "mutated"
	again, err := e.DomainSparqlQuery(ctx, publishedTestTenant, "reader", "sales", query)
	require.NoError(t, err)
	require.Equal(t, "v1", again.Rows[0]["label"])
	require.EqualValues(t, 1, calls.Load())
	// Unauthorized user cannot consume a cache entry populated by reader.
	_, err = e.DomainSparqlQuery(ctx, publishedTestTenant, "stranger", "sales", query)
	require.ErrorIs(t, err, ErrForbidden)
	require.NoError(t, r.DB().Where("tenant_id = ? AND subject_id = ?", publishedTestTenant, "reader").Delete(&Grant{}).Error)
	_, err = e.DomainSparqlQuery(ctx, publishedTestTenant, "reader", "sales", query)
	require.ErrorIs(t, err, ErrForbidden)
	require.EqualValues(t, 1, calls.Load())
	// Domain deletion wins even over an authorized, populated cache entry.
	require.NoError(t, r.DB().Create(&Grant{ID: newID(), TenantID: publishedTestTenant, DomainID: "sales", SubjectType: SubjectUser, SubjectID: "reader", Role: GrantViewer}).Error)
	require.NoError(t, r.DB().Delete(&Domain{}, "id = ?", "sales").Error)
	_, err = e.DomainSparqlQuery(ctx, publishedTestTenant, "reader", "sales", query)
	require.ErrorIs(t, err, ErrNotFound)
	require.EqualValues(t, 1, calls.Load())
}

func TestPublishedSparqlCacheKeysFenceEveryDimension(t *testing.T) {
	e, r, state := publishedSparqlFixture(t)
	calls := publishedSparqlServer(t, e, func(req PublishedProjectionQuery) *PublishedProjectionQueryResult { return publishedSparqlReply(req) })
	ctx := context.Background()
	query := "SELECT ?s WHERE { ?s ?p ?o }"
	run := func(tenant uint64, domain, q string) {
		t.Helper()
		res, err := e.DomainSparqlQuery(ctx, tenant, "reader", domain, q)
		require.NoError(t, err)
		require.False(t, res.Cached)
	}
	run(publishedTestTenant, "sales", query)
	for _, updates := range []map[string]any{
		{"generation": 5, "confirmed_generation": 5},
		{"version_id": "v2", "confirmed_version_id": "v2"},
		{"payload_hash": "payload2"},
		{"key": state.Key + "-new"},
	} {
		require.NoError(t, r.DB().Model(&ProjectionState{}).Where("tenant_id = ?", publishedTestTenant).Updates(updates).Error)
		run(publishedTestTenant, "sales", query)
	}
	run(publishedTestTenant, "sales", query+" LIMIT 3")
	require.NoError(t, r.DB().Create(&Domain{ID: "second", TenantID: publishedTestTenant, Name: "域二"}).Error)
	require.NoError(t, r.DB().Create(&Grant{ID: newID(), TenantID: publishedTestTenant, DomainID: "second", SubjectType: SubjectUser, SubjectID: "reader", Role: GrantViewer}).Error)
	run(publishedTestTenant, "second", query)
	other := state
	other.TenantID++
	other.Key += "-tenant"
	require.NoError(t, r.DB().Create(&other).Error)
	require.NoError(t, r.DB().Create(&Domain{ID: "third", TenantID: other.TenantID, Name: "域三"}).Error)
	require.NoError(t, r.DB().Create(&Grant{ID: newID(), TenantID: other.TenantID, DomainID: "third", SubjectType: SubjectUser, SubjectID: "reader", Role: GrantViewer}).Error)
	run(other.TenantID, "third", query)
	require.EqualValues(t, 8, calls.Load())
	// A cached result from the desired generation must not bypass pending state.
	require.NoError(t, r.DB().Model(&ProjectionState{}).Where("tenant_id = ?", publishedTestTenant).Update("status", "pending").Error)
	_, err := e.DomainSparqlQuery(ctx, publishedTestTenant, "reader", "sales", query)
	require.Error(t, err)
	require.EqualValues(t, 8, calls.Load())
}

func TestPublishedSparqlRejectsEveryMismatchedReceipt(t *testing.T) {
	for _, field := range []string{"key", "generation", "versionId", "version", "snapshotHash", "payloadHash", "domainId"} {
		t.Run(field, func(t *testing.T) {
			e, _, _ := publishedSparqlFixture(t)
			calls := publishedSparqlServer(t, e, func(req PublishedProjectionQuery) *PublishedProjectionQueryResult {
				reply := publishedSparqlReply(req)
				switch field {
				case "key":
					reply.Key = "other"
				case "generation":
					reply.Generation--
				case "versionId":
					reply.VersionID = "old"
				case "version":
					reply.Version = "old"
				case "snapshotHash":
					reply.SnapshotHash = "other"
				case "payloadHash":
					reply.PayloadHash = "other"
				case "domainId":
					reply.DomainID = "other"
				}
				return reply
			})
			res, err := e.DomainSparqlQuery(context.Background(), publishedTestTenant, "reader", "sales", "SELECT ?s WHERE { ?s ?p ?o }")
			require.Error(t, err)
			require.Nil(t, res)
			require.EqualValues(t, 1, calls.Load())
		})
	}
}

func TestPublishedSparqlRejectsChangesDuringEngineCall(t *testing.T) {
	for _, mutation := range []string{"new-intent", "revoke", "delete-domain", "confirmed", "payload", "timestamp"} {
		t.Run(mutation, func(t *testing.T) {
			e, r, _ := publishedSparqlFixture(t)
			calls := publishedSparqlServer(t, e, func(req PublishedProjectionQuery) *PublishedProjectionQueryResult {
				var err error
				switch mutation {
				case "new-intent":
					err = r.DB().Model(&ProjectionState{}).Where("tenant_id = ?", publishedTestTenant).Updates(map[string]any{"generation": 5, "status": "pending", "version_id": "v2"}).Error
				case "revoke":
					err = r.DB().Where("tenant_id = ?", publishedTestTenant).Delete(&Grant{}).Error
				case "delete-domain":
					err = r.DB().Delete(&Domain{}, "id = ?", "sales").Error
				case "confirmed":
					err = r.DB().Model(&ProjectionState{}).Where("tenant_id = ?", publishedTestTenant).Update("confirmed_generation", 3).Error
				case "payload":
					err = r.DB().Model(&ProjectionState{}).Where("tenant_id = ?", publishedTestTenant).Update("payload_hash", "new").Error
				case "timestamp":
					err = r.DB().Model(&ProjectionState{}).Where("tenant_id = ?", publishedTestTenant).Update("updated_at", time.Now().Add(time.Second)).Error
				}
				require.NoError(t, err)
				return publishedSparqlReply(req)
			})
			res, err := e.DomainSparqlQuery(context.Background(), publishedTestTenant, "reader", "sales", "SELECT ?s WHERE { ?s ?p ?o }")
			require.Error(t, err)
			require.Nil(t, res)
			require.EqualValues(t, 1, calls.Load())
		})
	}
}

func TestPublishedSparqlMissingAndUnconfirmedNeverFallback(t *testing.T) {
	for _, status := range []string{"missing", "pending", "degraded", "unsupported", "old-generation", "old-version"} {
		t.Run(status, func(t *testing.T) {
			e, r, _ := publishedSparqlFixture(t)
			switch status {
			case "missing":
				require.NoError(t, r.DB().Where("tenant_id = ?", publishedTestTenant).Delete(&ProjectionState{}).Error)
			case "old-generation":
				require.NoError(t, r.DB().Model(&ProjectionState{}).Where("tenant_id = ?", publishedTestTenant).Update("confirmed_generation", 3).Error)
			case "old-version":
				require.NoError(t, r.DB().Model(&ProjectionState{}).Where("tenant_id = ?", publishedTestTenant).Update("confirmed_version_id", "v0").Error)
			default:
				require.NoError(t, r.DB().Model(&ProjectionState{}).Where("tenant_id = ?", publishedTestTenant).Update("status", status).Error)
			}
			calls := publishedSparqlServer(t, e, func(req PublishedProjectionQuery) *PublishedProjectionQueryResult { return publishedSparqlReply(req) })
			res, err := e.DomainSparqlQuery(context.Background(), publishedTestTenant, "reader", "sales", "SELECT ?s WHERE { ?s ?p ?o }")
			require.Error(t, err)
			require.Nil(t, res)
			require.Zero(t, calls.Load())
			if status == "missing" {
				require.ErrorIs(t, err, ErrNotFound)
			}
		})
	}
}
