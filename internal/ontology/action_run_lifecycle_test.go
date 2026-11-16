package ontology

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func newFrozenRunFixture(t *testing.T, approval bool, handler http.HandlerFunc) (*Engine, *Action, *httptest.Server) {
	t.Helper()
	e, _ := newTestEngineSecret(t, "frozen-secret")
	e.actionIdentityResolver = func(_ context.Context, _ uint64, id string) (types.TenantRole, bool, error) {
		if id == "approver" {
			return types.TenantRoleAdmin, false, nil
		}
		return types.TenantRoleContributor, false, nil
	}
	ctx := context.Background()
	d, err := e.CreateDomain(ctx, 7, "requester", &Domain{Name: "执行域", Status: StatusActive})
	require.NoError(t, err)
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	a, err := e.CreateAction(ctx, 7, "requester", &Action{DomainID: d.ID, Name: "原行动", Status: ObjectPublished,
		Binding: ActionBindingAPI, ApprovalRequired: approval, Impact: "冻结影响",
		BindingConfig: types.JSON(fmt.Sprintf(`{"source":"inline","url":%q,"method":"POST","authType":"none"}`, srv.URL)),
		ParamsSchema:  types.JSON(`[{"name":"value","type":"string","required":true}]`)})
	require.NoError(t, err)
	return e, a, srv
}

func submitFrozenRun(t *testing.T, e *Engine, a *Action) *RunActionResult {
	t.Helper()
	res, err := e.RunAction(context.Background(), 7, "requester", a.ID, map[string]any{"value": "confirmed"}, "rest")
	require.NoError(t, err)
	require.NotEmpty(t, res.RunID)
	return res
}

func TestFrozenRunContractSurvivesDefinitionEdits(t *testing.T) {
	ctx := context.Background()
	var calls atomic.Int32
	e, a, _ := newFrozenRunFixture(t, true, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var p map[string]any
		_ = json.NewDecoder(r.Body).Decode(&p)
		if p["value"] != "confirmed" {
			w.WriteHeader(400)
			return
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	res := submitFrozenRun(t, e, a)
	require.True(t, res.Pending)
	run, err := e.repo.GetRun(ctx, 7, res.RunID)
	require.NoError(t, err)
	require.Equal(t, 1, run.ContractVersion)
	require.NotEmpty(t, run.ContractHash)
	a.Name, a.Impact, a.ParamsSchema = "改名", "新影响", types.JSON(`[{"name":"other","type":"string","required":true}]`)
	require.NoError(t, e.repo.SaveAction(ctx, a))
	preview, err := e.PreviewRun(ctx, 7, "approver", run.ID)
	require.NoError(t, err)
	require.Equal(t, "冻结影响", preview["impact"])
	require.Equal(t, "frozen_contract", preview["definitionSource"])
	require.Zero(t, calls.Load())
	approved, err := e.ApproveRun(ctx, 7, "approver", "Approver", "viewer", run.ID, "ok")
	require.NoError(t, err)
	require.Equal(t, RunSuccess, approved.Status)
	require.Equal(t, "冻结影响", approved.ActionImpact)
	require.Equal(t, run.ContractHash, approved.ContractHash)
	require.EqualValues(t, 1, calls.Load())
}

func TestActionRequesterCannotApproveOwnRun(t *testing.T) {
	var calls atomic.Int32
	e, a, _ := newFrozenRunFixture(t, true, func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(200)
	})
	e.actionIdentityResolver = func(_ context.Context, _ uint64, id string) (types.TenantRole, bool, error) {
		if id == "requester" {
			return types.TenantRoleAdmin, false, nil
		}
		return types.TenantRoleContributor, false, nil
	}
	res := submitFrozenRun(t, e, a)
	_, err := e.ApproveRun(context.Background(), 7, "requester", "Requester", "owner", res.RunID, "self approval")
	require.ErrorContains(t, err, "申请人不能审批自己的行动")
	require.Zero(t, calls.Load(), "a rejected self-approval must not dispatch the action")
	run, err := e.repo.GetRun(context.Background(), 7, res.RunID)
	require.NoError(t, err)
	require.Equal(t, RunPending, run.Status)
}

func TestFrozenRunConcurrentApprovalOnlyDispatchesOnce(t *testing.T) {
	var calls atomic.Int32
	entered, release := make(chan struct{}), make(chan struct{})
	e, a, _ := newFrozenRunFixture(t, true, func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) == 1 {
			close(entered)
		}
		<-release
		w.WriteHeader(200)
	})
	res := submitFrozenRun(t, e, a)
	results := make(chan error, 2)
	go func() {
		_, err := e.ApproveRun(context.Background(), 7, "approver", "A", "admin", res.RunID, "")
		results <- err
	}()
	<-entered
	go func() {
		_, err := e.ApproveRun(context.Background(), 7, "approver", "B", "admin", res.RunID, "")
		results <- err
	}()
	require.Error(t, <-results)
	close(release)
	require.NoError(t, <-results)
	require.EqualValues(t, 1, calls.Load())
}

func TestFrozenRunAtomicApproveRejectClaim(t *testing.T) {
	ctx := context.Background()
	var calls atomic.Int32
	e, a, _ := newFrozenRunFixture(t, true, func(w http.ResponseWriter, _ *http.Request) { calls.Add(1); w.WriteHeader(200) })
	res := submitFrozenRun(t, e, a)
	start := make(chan struct{})
	var wg sync.WaitGroup
	out := make(chan error, 2)
	wg.Add(2)
	go func() {
		defer wg.Done()
		<-start
		_, err := e.ApproveRun(ctx, 7, "approver", "A", "admin", res.RunID, "")
		out <- err
	}()
	go func() {
		defer wg.Done()
		<-start
		_, err := e.RejectRun(ctx, 7, "approver", "A", "admin", res.RunID, "")
		out <- err
	}()
	close(start)
	wg.Wait()
	close(out)
	successes := 0
	for err := range out {
		if err == nil {
			successes++
		}
	}
	require.Equal(t, 1, successes)
	run, err := e.repo.GetRun(ctx, 7, res.RunID)
	require.NoError(t, err)
	if run.Status == RunRejected {
		require.Zero(t, calls.Load())
	} else {
		require.Equal(t, RunSuccess, run.Status)
		require.EqualValues(t, 1, calls.Load())
	}
}

func TestFrozenRunPersistenceFailuresDoNotDuplicateEffects(t *testing.T) {
	for _, stage := range []string{"create", "claim", "finish"} {
		t.Run(stage, func(t *testing.T) {
			var calls atomic.Int32
			e, a, _ := newFrozenRunFixture(t, false, func(w http.ResponseWriter, _ *http.Request) { calls.Add(1); w.WriteHeader(200) })
			injected := errors.New("ledger unavailable")
			fail := func(tx *gorm.DB) {
				if tx.Statement.Table != "ontology_action_runs" {
					return
				}
				if stage == "create" {
					tx.AddError(injected)
					return
				}
				if m, ok := tx.Statement.Dest.(map[string]any); ok {
					if stage == "claim" && m["status"] == RunExecuting || stage == "finish" && m["status"] != RunExecuting {
						tx.AddError(injected)
					}
				}
			}
			if stage == "create" {
				require.NoError(t, e.repo.DB().Callback().Create().Before("gorm:create").Register("test:ledger", fail))
				t.Cleanup(func() { _ = e.repo.DB().Callback().Create().Remove("test:ledger") })
			} else {
				require.NoError(t, e.repo.DB().Callback().Update().Before("gorm:update").Register("test:ledger", fail))
				t.Cleanup(func() { _ = e.repo.DB().Callback().Update().Remove("test:ledger") })
			}
			_, err := e.RunAction(context.Background(), 7, "requester", a.ID, map[string]any{"value": "x"}, "rest")
			require.Error(t, err)
			if stage == "finish" {
				require.EqualValues(t, 1, calls.Load())
				runs, err := e.repo.ListRuns(context.Background(), 7, "", "", 20)
				require.NoError(t, err)
				require.Len(t, runs, 1)
				require.Contains(t, []string{RunExecuting, RunUnknown}, runs[0].Status)
				_, err = e.RetryRun(context.Background(), 7, "approver", "A", "admin", runs[0].ID)
				require.Error(t, err)
				require.EqualValues(t, 1, calls.Load())
			} else {
				require.Zero(t, calls.Load())
			}
		})
	}
}

func TestFrozenRunRequesterRevokeNotApproverBypass(t *testing.T) {
	var calls atomic.Int32
	e, a, _ := newFrozenRunFixture(t, true, func(w http.ResponseWriter, _ *http.Request) { calls.Add(1) })
	res := submitFrozenRun(t, e, a)
	require.NoError(t, e.repo.DB().Where("domain_id = ? AND subject_id = ?", a.DomainID, "requester").Delete(&Grant{}).Error)
	_, err := e.ApproveRun(context.Background(), 7, "approver", "A", "admin", res.RunID, "")
	require.Error(t, err)
	require.Zero(t, calls.Load())
}

func TestFrozenRunLegacyCannotExecuteButCanReject(t *testing.T) {
	e, a, _ := newFrozenRunFixture(t, true, func(w http.ResponseWriter, _ *http.Request) { t.Error("legacy run dispatched") })
	ctx := context.Background()
	legacy := &ActionRun{ID: newID(), TenantID: 7, ActionID: a.ID, ActionName: a.Name, DomainID: a.DomainID, Binding: a.Binding, Params: types.JSON(`{}`), Status: RunPending, RequestedBy: "requester"}
	require.NoError(t, e.repo.CreateRun(ctx, legacy))
	_, err := e.ApproveRun(ctx, 7, "approver", "A", "admin", legacy.ID, "")
	require.ErrorIs(t, err, ErrInvalid)
	view, err := e.GetRunView(ctx, 7, "approver", legacy.ID)
	require.NoError(t, err)
	require.False(t, view.CanApprove)
	require.NotEmpty(t, view.ExecutionBlockReason)
	got, err := e.RejectRun(ctx, 7, "approver", "A", "admin", legacy.ID, "重提")
	require.NoError(t, err)
	require.Equal(t, RunRejected, got.Status)
}

func TestFrozenRunConcurrentRetryOnlyDispatchesOnce(t *testing.T) {
	ctx := context.Background()
	var calls atomic.Int32
	entered, release := make(chan struct{}), make(chan struct{})
	e, a, _ := newFrozenRunFixture(t, true, func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) == 1 {
			close(entered)
		}
		<-release
		w.WriteHeader(http.StatusOK)
	})
	res := submitFrozenRun(t, e, a)
	// Simulate a prior attempt proven not to have dispatched a write.
	require.NoError(t, e.repo.DB().Model(&ActionRun{}).Where("id = ?", res.RunID).
		Updates(map[string]any{"status": RunFailed, "outcome": ActionOutcomeNotStarted, "retryable": true}).Error)
	results := make(chan error, 2)
	go func() { _, err := e.RetryRun(ctx, 7, "approver", "A", "admin", res.RunID); results <- err }()
	<-entered
	go func() { _, err := e.RetryRun(ctx, 7, "approver", "B", "admin", res.RunID); results <- err }()
	require.Error(t, <-results)
	close(release)
	require.NoError(t, <-results)
	require.EqualValues(t, 1, calls.Load())
}

func TestFrozenRunUnknownCannotRetry(t *testing.T) {
	ctx := context.Background()
	var calls atomic.Int32
	e, a, _ := newFrozenRunFixture(t, false, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		conn, _, err := w.(http.Hijacker).Hijack()
		if err == nil {
			_ = conn.Close()
		}
	})
	res := submitFrozenRun(t, e, a)
	require.Equal(t, RunUnknown, res.Status)
	require.False(t, res.Retryable)
	_, err := e.RetryRun(ctx, 7, "approver", "A", "admin", res.RunID)
	require.ErrorIs(t, err, ErrInvalid)
	require.EqualValues(t, 1, calls.Load())
}

func TestActionRunContractSQLiteMigration(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "migration.db")), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.Exec(`CREATE TABLE ontology_action_runs (id TEXT PRIMARY KEY,status TEXT); INSERT INTO ontology_action_runs VALUES ('old','pending')`).Error)
	path := filepath.Join("..", "..", "migrations", "fork-sqlite", "000022_action_run_contract.up.sql")
	content, err := os.ReadFile(path)
	require.NoError(t, err)
	for _, statement := range strings.Split(string(content), ";") {
		if strings.TrimSpace(statement) != "" {
			require.NoError(t, db.Exec(statement).Error)
		}
	}
	var old struct {
		ContractVersion int
		Contract        *string
		Retryable       bool
	}
	require.NoError(t, db.Table("ontology_action_runs").Where("id = ?", "old").Take(&old).Error)
	require.Zero(t, old.ContractVersion)
	require.Nil(t, old.Contract)
	require.False(t, old.Retryable)
}
