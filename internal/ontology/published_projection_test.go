package ontology

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type projectionFake struct {
	mu       sync.Mutex
	current  ProjectionReceipt
	packages []ProjectionPackage
	fail     bool
	mismatch bool
	entered  chan struct{}
	release  chan struct{}
}

func (f *projectionFake) serve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	switch r.URL.Path {
	case "/api/weknora/published/capabilities":
		_ = json.NewEncoder(w).Encode(map[string]bool{publishedProjectionCapability: true})
	case "/api/weknora/published/replace":
		var pkg ProjectionPackage
		if json.NewDecoder(r.Body).Decode(&pkg) != nil {
			w.WriteHeader(400)
			return
		}
		if pkg.Generation == 1 && f.entered != nil {
			close(f.entered)
			<-f.release
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.fail {
			w.WriteHeader(503)
			return
		}
		if pkg.Generation < f.current.Generation {
			w.WriteHeader(409)
			return
		}
		receipt := ProjectionReceipt{Key: pkg.Key, Generation: pkg.Generation, VersionID: pkg.VersionID, Version: pkg.Version, SnapshotHash: pkg.SnapshotHash, PayloadHash: pkg.PayloadHash}
		if pkg.Generation == f.current.Generation && receipt != f.current {
			w.WriteHeader(409)
			return
		}
		f.current = receipt
		f.packages = append(f.packages, pkg)
		if f.mismatch {
			receipt.PayloadHash = "wrong"
		}
		_ = json.NewEncoder(w).Encode(receipt)
	case "/api/weknora/published/status":
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.current.Generation == 0 {
			w.WriteHeader(404)
			return
		}
		_ = json.NewEncoder(w).Encode(f.current)
	default:
		w.WriteHeader(404)
	}
}

func newProjectionTestEngine(t *testing.T, f *projectionFake) *Engine {
	t.Helper()
	e, _ := newTestEngine(t)
	srv := httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(srv.Close)
	e.ec = NewEngineClient(srv.URL, 5*time.Second)
	return e
}

func TestPublishedProjectionUsesReleaseNotWorkspace(t *testing.T) {
	ctx := context.Background()
	fake := &projectionFake{}
	e := newProjectionTestEngine(t, fake)
	o, a := deliveryObject(t, e)
	v1 := deliveryPublish(t, e)
	state, err := e.ProjectionStatus(ctx, 7)
	require.NoError(t, err)
	require.Equal(t, "synced", state.Status)
	require.EqualValues(t, 1, state.Generation)
	require.Equal(t, v1.ID, state.VersionID)
	o.Name = "未发布对象"
	require.NoError(t, e.repo.SaveObject(ctx, o))
	a.Name = "未发布属性"
	require.NoError(t, e.repo.SaveAttribute(ctx, a))
	require.Equal(t, 1, e.StartupReproject(ctx))
	fake.mu.Lock()
	last := fake.packages[len(fake.packages)-1]
	fake.mu.Unlock()
	raw, _ := json.Marshal(last)
	require.NotContains(t, string(raw), "未发布")
	require.Equal(t, v1.ID, last.VersionID)
	require.EqualValues(t, 1, last.Generation)
	v2 := deliveryPublish(t, e)
	require.NotEqual(t, v1.ID, v2.ID)
	rolled, err := e.Rollback(ctx, 7, "tester", v1.ID)
	require.NoError(t, err)
	state, err = e.ProjectionStatus(ctx, 7)
	require.NoError(t, err)
	require.EqualValues(t, 3, state.Generation)
	require.Equal(t, rolled.ID, state.ConfirmedVersionID)
	fake.mu.Lock()
	last = fake.packages[len(fake.packages)-1]
	fake.mu.Unlock()
	raw, _ = json.Marshal(last)
	require.NotContains(t, string(raw), "未发布")
}

func TestPublishedProjectionOldRequestCannotConfirmNewIntent(t *testing.T) {
	ctx := context.Background()
	fake := &projectionFake{entered: make(chan struct{}), release: make(chan struct{})}
	e := newProjectionTestEngine(t, fake)
	deliveryObject(t, e)
	type result struct {
		res *PublishResult
		err error
	}
	first := make(chan result, 1)
	go func() { res, err := e.Publish(ctx, 7, "tester", "first"); first <- result{res, err} }()
	<-fake.entered
	second, err := e.Publish(ctx, 7, "tester", "second")
	require.NoError(t, err)
	require.True(t, second.ProjectOK)
	close(fake.release)
	old := <-first
	require.NoError(t, old.err)
	require.False(t, old.res.ProjectOK)
	require.Equal(t, "stale", old.res.ProjectionError)
	state, err := e.ProjectionStatus(ctx, 7)
	require.NoError(t, err)
	require.EqualValues(t, 2, state.Generation)
	require.EqualValues(t, 2, state.ConfirmedGeneration)
	require.Equal(t, "synced", state.Status)
	fake.mu.Lock()
	require.EqualValues(t, 2, fake.current.Generation)
	fake.mu.Unlock()
}

func TestPublishedProjectionReceiptAndRetry(t *testing.T) {
	ctx := context.Background()
	fake := &projectionFake{mismatch: true}
	e := newProjectionTestEngine(t, fake)
	deliveryObject(t, e)
	res, err := e.Publish(ctx, 7, "tester", "wrong receipt")
	require.NoError(t, err)
	require.True(t, res.Published)
	require.False(t, res.ProjectOK)
	require.Equal(t, "receipt_mismatch", res.ProjectionError)
	fake.mu.Lock()
	fake.mismatch = false
	fake.mu.Unlock()
	state, err := e.RetryProjection(ctx, 7)
	require.NoError(t, err)
	require.Equal(t, "synced", state.Status)
	require.EqualValues(t, 1, state.Generation)
	// Explicit restart loses only derived engine data, not the current PG intent.
	fake.mu.Lock()
	fake.current = ProjectionReceipt{}
	fake.mu.Unlock()
	require.Equal(t, 1, e.StartupReproject(ctx))
	state, err = e.ProjectionStatus(ctx, 7)
	require.NoError(t, err)
	require.EqualValues(t, 1, state.Generation)
}

func TestPublishedProjectionTransactionFailureSendsNothing(t *testing.T) {
	ctx := context.Background()
	fake := &projectionFake{}
	e := newProjectionTestEngine(t, fake)
	o, _ := deliveryObject(t, e)
	injected := errors.New("projection ledger failure")
	require.NoError(t, e.repo.DB().Callback().Update().Before("gorm:update").Register("test:projection_intent", func(tx *gorm.DB) {
		if tx.Statement.Table == "ontology_projection_states" {
			tx.AddError(injected)
		}
	}))
	t.Cleanup(func() { _ = e.repo.DB().Callback().Update().Remove("test:projection_intent") })
	_, err := e.Publish(ctx, 7, "tester", "fails")
	require.ErrorIs(t, err, injected)
	var versions int64
	require.NoError(t, e.repo.DB().Model(&Version{}).Count(&versions).Error)
	require.Zero(t, versions)
	got, err := e.repo.GetObject(ctx, 7, o.ID)
	require.NoError(t, err)
	require.Equal(t, ObjectDraft, got.Status)
	fake.mu.Lock()
	require.Empty(t, fake.packages)
	fake.mu.Unlock()
	_, err = e.ProjectionStatus(ctx, 7)
	require.ErrorIs(t, err, ErrNotFound)
}

func TestPublishedProjectionSameGenerationLateFailureCannotDowngrade(t *testing.T) {
	ctx := context.Background()
	fake := &projectionFake{}
	e := newProjectionTestEngine(t, fake)
	deliveryObject(t, e)
	deliveryPublish(t, e)
	var sequence int
	var mu sync.Mutex
	entered, release := make(chan struct{}), make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/weknora/published/replace" {
			mu.Lock()
			sequence++
			n := sequence
			mu.Unlock()
			if n == 1 {
				close(entered)
				<-release
				w.WriteHeader(503)
				return
			}
		}
		fake.serve(w, r)
	}))
	defer srv.Close()
	e.ec = NewEngineClient(srv.URL, 5*time.Second)
	type completion struct {
		state *ProjectionState
		err   error
	}
	first := make(chan completion, 1)
	go func() { st, err := e.RetryProjection(ctx, 7); first <- completion{st, err} }()
	<-entered
	newer, err := e.RetryProjection(ctx, 7)
	require.NoError(t, err)
	require.Equal(t, "synced", newer.Status)
	close(release)
	older := <-first
	require.NoError(t, older.err)
	require.Equal(t, "synced", older.state.Status)
	// A genuinely newer attempt may still report an observed outage.
	fake.mu.Lock()
	fake.fail = true
	fake.mu.Unlock()
	outage, err := e.RetryProjection(ctx, 7)
	require.NoError(t, err)
	require.Equal(t, "degraded", outage.Status)
}

func TestPublishedProjectionLostStoreBeforeReceiptNotConfirmed(t *testing.T) {
	ctx := context.Background()
	fake := &projectionFake{}
	e := newProjectionTestEngine(t, fake)
	deliveryObject(t, e)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/weknora/published/status" {
			w.WriteHeader(404)
			return
		}
		fake.serve(w, r)
	}))
	defer srv.Close()
	e.ec = NewEngineClient(srv.URL, time.Second)
	res, err := e.Publish(ctx, 7, "tester", "lost derived store")
	require.NoError(t, err)
	require.False(t, res.ProjectOK)
	require.Equal(t, "receipt_mismatch", res.ProjectionError)
}

func TestPublishedProjectionOldEngineNeverUsesMergeLoad(t *testing.T) {
	var mu sync.Mutex
	paths := []string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.URL.Path)
		mu.Unlock()
		w.WriteHeader(404)
	}))
	defer srv.Close()
	e, _ := newTestEngine(t)
	e.ec = NewEngineClient(srv.URL, time.Second)
	deliveryObject(t, e)
	res, err := e.Publish(context.Background(), 7, "tester", "legacy engine")
	require.NoError(t, err)
	require.True(t, res.Published)
	require.False(t, res.ProjectOK)
	require.Equal(t, "unsupported", res.ProjectionStatus)
	mu.Lock()
	defer mu.Unlock()
	for _, path := range paths {
		require.False(t, strings.Contains(path, "/ontology/load"))
	}
}
