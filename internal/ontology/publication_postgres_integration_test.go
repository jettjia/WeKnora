//go:build disposable_db

package ontology

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/testutil/disposabledb"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestDisposablePostgresFork2324AndPublicationLocks(t *testing.T) {
	f := disposabledb.Start(t, disposabledb.Postgres)
	ctx := context.Background()
	db, adminClose, err := f.Admin(ctx)
	require.NoError(t, err)
	defer adminClose()
	second, secondClose, err := f.Admin(ctx)
	require.NoError(t, err)
	defer secondClose()
	// Run real isolated fork SQL, not AutoMigrate. This deliberately does not
	// represent the full application migration chain (vector/pg_search required).
	_, file, _, _ := runtime.Caller(0)
	root := filepath.Join(filepath.Dir(file), "..", "..", "migrations", "fork")
	apply := func(name string) {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join(root, name))
		require.NoError(t, err)
		require.NoError(t, db.Exec(string(raw)).Error)
	}
	apply("000005_ontology_core.up.sql")
	apply("000006_ontology_connections.up.sql")
	require.NoError(t, db.Exec(`INSERT INTO ontology_competency_questions(id, tenant_id, question) VALUES ('old-cq', 701, 'preserved')`).Error)
	apply("000023_published_projection.up.sql")
	apply("000024_cq_verification.up.sql")
	var old string
	require.NoError(t, db.Raw(`SELECT question FROM ontology_competency_questions WHERE id='old-cq'`).Scan(&old).Error)
	require.Equal(t, "preserved", old)
	var typ string
	require.NoError(t, db.Raw(`SELECT data_type FROM information_schema.columns WHERE table_name='ontology_competency_questions' AND column_name='verification_spec'`).Scan(&typ).Error)
	require.Equal(t, "jsonb", typ)
	require.NoError(t, db.Exec(`INSERT INTO ontology_projection_states(tenant_id,key) VALUES (701,'weknora-published-701')`).Error)
	var state ProjectionState
	require.NoError(t, db.First(&state, "tenant_id = ?", 701).Error)
	require.Zero(t, state.Generation)
	require.Equal(t, "pending", state.Status)
	require.NoError(t, db.Exec(`INSERT INTO ontology_cq_validation_runs(id,tenant_id,domain_id,cq_id,status) VALUES ('synthetic-run',701,'sales','old-cq','passed')`).Error)
	var checks string
	require.NoError(t, db.Raw(`SELECT checks::text FROM ontology_cq_validation_runs WHERE id='synthetic-run'`).Scan(&checks).Error)
	require.Equal(t, "[]", checks)
	var indexes int64
	require.NoError(t, db.Raw(`SELECT count(*) FROM pg_indexes WHERE indexname='idx_ontology_cq_runs_history'`).Scan(&indexes).Error)
	require.EqualValues(t, 1, indexes)
	apply("000024_cq_verification.down.sql")
	apply("000023_published_projection.down.sql")
	require.NoError(t, db.Raw(`SELECT question FROM ontology_competency_questions WHERE id='old-cq'`).Scan(&old).Error)
	require.Equal(t, "preserved", old)
	apply("000023_published_projection.up.sql")
	apply("000024_cq_verification.up.sql")
	t.Log("isolated fork5/6 prerequisites + genuine fork23/24 SQL up/down/up passed; full application migration chain NOT run")

	r := NewRepository(db)
	other := NewRepository(second)
	t.Run("real_publish_commit_then_rollback_and_zero_precommit_calls", func(t *testing.T) {
		var calls atomic.Int64
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			calls.Add(1)
			// An external observer must see the committed version already.
			var count int64
			if err := second.Model(&Version{}).Where("tenant_id = ?", 702).Count(&count).Error; err != nil || count == 0 {
				t.Error("engine called before release commit")
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"capabilities":{}}`))
		}))
		defer srv.Close()
		e, err := NewEngine(Config{Enabled: true, EngineURL: srv.URL, Timeout: time.Second}, db)
		require.NoError(t, err)
		// A real Publish is rejected at the production lock seam, before HTTP.
		tx := second.Begin()
		require.NoError(t, tx.Error)
		require.NoError(t, tx.Exec(`LOCK TABLE ontology_objects IN ROW EXCLUSIVE MODE`).Error)
		_, err = e.Publish(ctx, 702, "tester", "locked")
		require.Error(t, err)
		require.Zero(t, calls.Load())
		require.NoError(t, tx.Rollback().Error)
		res, err := e.Publish(ctx, 702, "tester", "synthetic real PG release")
		require.NoError(t, err)
		require.True(t, res.Published)
		v, err := r.latestVersionMetadata(ctx, 702)
		require.NoError(t, err)
		require.NotNil(t, v)
		stored, err := r.GetVersion(ctx, 702, v.ID)
		require.NoError(t, err)
		require.Len(t, stored.ContentHash, 30)
		rolled, err := e.Rollback(ctx, 702, "tester", stored.ID)
		require.NoError(t, err)
		require.NotEqual(t, stored.ID, rolled.ID)
		require.Positive(t, calls.Load())
	})
	t.Run("NOWAIT_conflict_and_plain_read", func(t *testing.T) {
		tx := second.Begin()
		require.NoError(t, tx.Error)
		defer tx.Rollback()
		require.NoError(t, tx.Exec(`LOCK TABLE ontology_objects IN ROW EXCLUSIVE MODE`).Error)
		called := false
		start := time.Now()
		err := r.versionTransaction(ctx, func(*Repository) error { called = true; return nil })
		require.ErrorContains(t, err, "模型正在变更或发布")
		require.False(t, called)
		require.Less(t, time.Since(start), time.Second)
		var count int64
		require.NoError(t, db.Model(&CompetencyQuestion{}).Count(&count).Error)
		require.EqualValues(t, 1, count)
		require.NoError(t, tx.Rollback().Error)
		require.NoError(t, r.versionTransaction(ctx, func(*Repository) error { return nil }))
	})
	t.Run("failed_transaction_has_no_partial_version", func(t *testing.T) {
		expected := errors.New("synthetic rollback")
		err := r.versionTransaction(ctx, func(tr *Repository) error {
			require.NoError(t, tr.DB().Create(&Version{ID: "rollback-version", TenantID: 701, Version: "test"}).Error)
			return expected
		})
		require.ErrorIs(t, err, expected)
		var count int64
		require.NoError(t, second.Model(&Version{}).Where("id = ?", "rollback-version").Count(&count).Error)
		require.Zero(t, count)
	})
	t.Run("context_cancel_releases_all_publication_locks", func(t *testing.T) {
		cctx, cancel := context.WithCancel(ctx)
		acquired := make(chan struct{})
		done := make(chan error, 1)
		go func() {
			done <- r.versionTransaction(cctx, func(*Repository) error { close(acquired); <-cctx.Done(); return cctx.Err() })
		}()
		<-acquired
		err := other.versionTransaction(ctx, func(*Repository) error { return nil })
		require.Error(t, err)
		cancel()
		require.ErrorIs(t, <-done, context.Canceled)
		require.Eventually(t, func() bool { return other.versionTransaction(ctx, func(*Repository) error { return nil }) == nil }, 2*time.Second, 20*time.Millisecond)
	})
	t.Run("projection_generation_and_late_receipt_guard", func(t *testing.T) {
		st := publishedTestState()
		raw, err := json.Marshal(st)
		require.NoError(t, err)
		hash, err := snapshotContentHash(raw)
		require.NoError(t, err)
		v := &Version{ID: "generation-one", TenantID: 701, Version: "v1", ContentHash: hash, Snapshot: types.JSON(raw)}
		var first, latest *ProjectionState
		require.NoError(t, r.versionTransaction(ctx, func(tr *Repository) error { var err error; first, err = tr.setProjectionIntent(ctx, v); return err }))
		v.ID = "generation-two"
		v.Version = "v2"
		require.NoError(t, other.versionTransaction(ctx, func(tr *Repository) error { var err error; latest, err = tr.setProjectionIntent(ctx, v); return err }))
		require.Equal(t, first.Generation+1, latest.Generation)
		e := &Engine{repo: r}
		after, err := e.updateProjectionSync(ctx, first, "ready", "", true)
		require.NoError(t, err)
		require.Equal(t, latest.Generation, after.Generation)
		require.Equal(t, latest.VersionID, after.VersionID)
		require.Zero(t, after.ConfirmedGeneration)
	})
}
