package ontology

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Tencent/WeKnora/internal/logger"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func projectionKey(tenantID uint64) string { return fmt.Sprintf("weknora-published-%d", tenantID) }

func (e *Engine) projectionState(ctx context.Context, tenantID uint64) (*ProjectionState, error) {
	var st ProjectionState
	if err := firstProjection(e.repo.DB().WithContext(ctx), tenantID, &st); err != nil {
		return nil, err
	}
	return &st, nil
}

func firstProjection(db *gorm.DB, tenantID uint64, st *ProjectionState) error {
	err := db.Where("tenant_id = ?", tenantID).First(st).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ErrNotFound
	}
	return err
}

// setProjectionIntent is called inside the version transaction, never after
// its commit. The row lock/CAS serializes release order across app instances.
func (r *Repository) setProjectionIntent(ctx context.Context, v *Version) (*ProjectionState, error) {
	return r.setProjectionIntentAtOrAfter(ctx, v, 0)
}

// setProjectionIntentAtOrAfter reuses the locked durable intent to advance to a
// generation above an observed engine fence. It is still called inside a
// version transaction; the CAS keeps concurrent releases from overwriting it.
func (r *Repository) setProjectionIntentAtOrAfter(ctx context.Context, v *Version, generationFloor int64) (*ProjectionState, error) {
	initial := ProjectionState{TenantID: v.TenantID, Key: projectionKey(v.TenantID), Status: "pending"}
	if err := r.db.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&initial).Error; err != nil {
		return nil, err
	}
	var state ProjectionState
	if err := firstProjection(r.db.WithContext(ctx).Clauses(clause.Locking{Strength: "UPDATE"}), v.TenantID, &state); err != nil {
		return nil, err
	}
	generation := state.Generation + 1
	if generationFloor > generation {
		generation = generationFloor + 1
	}
	if generation <= 0 {
		return nil, invalidInput("投影序号已超出范围")
	}
	status, code, payload := "pending", "", ""
	_, hash, err := renderPublishedProjection(v)
	if err != nil {
		status, code = "degraded", "render_invalid"
	} else {
		payload = hash
	}
	updates := map[string]any{"generation": generation, "version_id": v.ID, "version": v.Version,
		"snapshot_hash": v.ContentHash, "payload_hash": payload, "status": status, "error_code": code, "sync_attempt_id": "", "updated_at": time.Now()}
	res := r.db.WithContext(ctx).Model(&ProjectionState{}).Where("tenant_id = ? AND generation = ?", v.TenantID, state.Generation).Updates(updates)
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected != 1 {
		return nil, invalidInput("投影意图已变化,请刷新重试")
	}
	state.Generation, state.VersionID, state.Version = generation, v.ID, v.Version
	state.SnapshotHash, state.PayloadHash, state.Status, state.ErrorCode = v.ContentHash, payload, status, code
	state.UpdatedAt = time.Now()
	return &state, nil
}

// ensureProjectionIntent bootstraps an older installation from its latest
// version without changing that version or filling it from the workspace.
func (e *Engine) ensureProjectionIntent(ctx context.Context, tenantID uint64) (*ProjectionState, error) {
	if st, err := e.projectionState(ctx, tenantID); err == nil {
		return st, nil
	} else if !errors.Is(err, ErrNotFound) {
		return nil, err
	}
	var state *ProjectionState
	err := e.repo.versionTransaction(ctx, func(r *Repository) error {
		var found ProjectionState
		if err := firstProjection(r.db.WithContext(ctx), tenantID, &found); err == nil {
			state = &found
			return nil
		} else if !errors.Is(err, ErrNotFound) {
			return err
		}
		latest, err := r.latestVersionMetadata(ctx, tenantID)
		if err != nil {
			return err
		}
		if latest == nil {
			return ErrNotFound
		}
		version, err := r.GetVersion(ctx, tenantID, latest.ID)
		if err != nil {
			return err
		}
		state, err = r.setProjectionIntent(ctx, version)
		return err
	})
	return state, err
}

func projectionReceipt(state *ProjectionState) ProjectionReceipt {
	return ProjectionReceipt{Key: state.Key, Generation: state.Generation, VersionID: state.VersionID,
		Version: state.Version, SnapshotHash: state.SnapshotHash, PayloadHash: state.PayloadHash}
}

func sameProjectionState(a, b *ProjectionState) bool {
	return a != nil && b != nil && projectionReceipt(a) == projectionReceipt(b) && a.Status == b.Status &&
		a.ConfirmedGeneration == b.ConfirmedGeneration && a.ConfirmedVersionID == b.ConfirmedVersionID
}

func (e *Engine) updateProjectionSync(ctx context.Context, state *ProjectionState, status, code string, confirmed bool) (*ProjectionState, error) {
	updates := map[string]any{"status": status, "error_code": code, "updated_at": time.Now()}
	if confirmed {
		updates["confirmed_generation"], updates["confirmed_version_id"] = state.Generation, state.VersionID
	}
	// The sync context belongs to the caller and may expire while the engine
	// call is in flight. Recording the outcome on a detached, bounded context
	// keeps a timed-out startup attempt from leaving the durable state at
	// "pending" until someone clicks retry.
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	res := e.repo.DB().WithContext(writeCtx).Model(&ProjectionState{}).
		Where("tenant_id = ? AND generation = ? AND version_id = ? AND payload_hash = ? AND sync_attempt_id = ?", state.TenantID, state.Generation, state.VersionID, state.PayloadHash, state.SyncAttemptID).Updates(updates)
	if res.Error != nil {
		return nil, res.Error
	}
	// A late receipt/failure must not overwrite the new desired generation.
	return e.projectionState(writeCtx, state.TenantID)
}

// finishProjectionSync records the attempt outcome and arms the auto-retry
// ladder when the outcome is degraded (projection_retry_auto.go). synced and
// unsupported need no retry: unsupported is a deployment-shape fact that
// retries cannot change.
func (e *Engine) finishProjectionSync(ctx context.Context, state *ProjectionState, status, code string, confirmed bool) (*ProjectionState, error) {
	next, err := e.updateProjectionSync(ctx, state, status, code, confirmed)
	if status == "degraded" {
		e.scheduleProjectionRetry(state.TenantID)
	}
	return next, err
}

// syncProjection sends exactly this desired release. A newer release may win
// concurrently; both the engine and the local confirmation are fenced.
func (e *Engine) syncProjection(ctx context.Context, state *ProjectionState) (*ProjectionState, error) {
	// Do not mutate a caller-owned state pointer during concurrent retries.
	copyState := *state
	state = &copyState
	current, err := e.projectionState(ctx, state.TenantID)
	if err != nil {
		return nil, err
	}
	if projectionReceipt(current) != projectionReceipt(state) {
		return current, nil
	}
	state.SyncAttemptID = newID()
	claim := e.repo.DB().WithContext(ctx).Model(&ProjectionState{}).
		Where("tenant_id = ? AND generation = ? AND version_id = ? AND payload_hash = ?", state.TenantID, state.Generation, state.VersionID, state.PayloadHash).
		Update("sync_attempt_id", state.SyncAttemptID)
	if claim.Error != nil {
		return nil, claim.Error
	}
	if claim.RowsAffected != 1 {
		return e.projectionState(ctx, state.TenantID)
	}
	if state.PayloadHash == "" {
		return e.finishProjectionSync(ctx, state, "degraded", "render_invalid", false)
	}
	supported, err := e.ec.PublishedCapabilities(ctx)
	if err != nil {
		return e.finishProjectionSync(ctx, state, "degraded", "unavailable", false)
	}
	if !supported {
		return e.updateProjectionSync(ctx, state, "unsupported", "unsupported", false)
	}
	version, err := e.repo.GetVersion(ctx, state.TenantID, state.VersionID)
	if err != nil {
		return e.finishProjectionSync(ctx, state, "degraded", "render_invalid", false)
	}
	domains, hash, err := renderPublishedProjection(version)
	if err != nil || hash != state.PayloadHash || version.ContentHash != state.SnapshotHash {
		return e.finishProjectionSync(ctx, state, "degraded", "render_invalid", false)
	}
	pkg := &ProjectionPackage{Key: state.Key, Generation: state.Generation, VersionID: state.VersionID, Version: state.Version,
		SnapshotHash: state.SnapshotHash, PayloadHash: state.PayloadHash, Domains: domains}
	receipt, err := e.ec.ReplacePublished(ctx, pkg)
	if err != nil {
		code := "unavailable"
		if errors.Is(err, ErrEngineProtocolUnsupported) {
			code = "unsupported"
		}
		var protocol *EngineProtocolError
		if errors.As(err, &protocol) && protocol.StatusCode == 409 {
			code = "conflict"
		}
		status := "degraded"
		if code == "unsupported" {
			status = "unsupported"
		}
		return e.finishProjectionSync(ctx, state, status, code, false)
	}
	if receipt == nil || *receipt != projectionReceipt(state) {
		return e.finishProjectionSync(ctx, state, "degraded", "receipt_mismatch", false)
	}
	// Confirm the durable store still holds this receipt, not merely a delayed
	// response from a process whose projection store has since disappeared.
	stored, err := e.ec.PublishedStatus(ctx, state.Key)
	if err != nil || stored == nil || *stored != projectionReceipt(state) {
		return e.finishProjectionSync(ctx, state, "degraded", "receipt_mismatch", false)
	}
	return e.updateProjectionSync(ctx, state, "synced", "", true)
}

func (e *Engine) ProjectionStatus(ctx context.Context, tenantID uint64) (*ProjectionState, error) {
	return e.projectionState(ctx, tenantID)
}

// realignProjectionIntent recovers from a durable desired-generation that has
// fallen behind the engine fence. The engine is a rebuildable derived store,
// but its status receipt is the only live authority for its fence. A conflict
// retry therefore reads that receipt and advances the same release to a fresh
// generation above it, instead of replaying a permanently rejected number.
func (e *Engine) realignProjectionIntent(ctx context.Context, state *ProjectionState) (*ProjectionState, bool, error) {
	if state.Status != "degraded" || state.ErrorCode != "conflict" {
		return state, false, nil
	}
	remote, err := e.ec.PublishedStatus(ctx, state.Key)
	if err != nil || remote == nil || remote.Key != state.Key || remote.Generation <= 0 || remote.Generation < state.Generation {
		// Keep the original conflict for normal retry handling/status reporting.
		return state, false, nil
	}
	version, err := e.repo.GetVersion(ctx, state.TenantID, state.VersionID)
	if err != nil {
		return nil, true, err
	}
	var next *ProjectionState
	err = e.repo.versionTransaction(ctx, func(r *Repository) error {
		var txErr error
		next, txErr = r.setProjectionIntentAtOrAfter(ctx, version, remote.Generation)
		return txErr
	})
	if err != nil {
		return nil, true, err
	}
	return next, true, nil
}

func (e *Engine) RetryProjection(ctx context.Context, tenantID uint64) (*ProjectionState, error) {
	state, err := e.ensureProjectionIntent(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	state, _, err = e.realignProjectionIntent(ctx, state)
	if err != nil {
		return nil, err
	}
	// A degraded state with no payload hash can never recover through
	// syncProjection: it short-circuits on the empty hash. That is exactly the
	// state a renderer fix leaves behind (the release failed before a hash was
	// ever computed), so a retry must recompute the intent instead of replaying
	// it. Recomputing bumps the generation, which keeps the engine fence intact.
	if state.PayloadHash == "" && state.Status != "synced" {
		version, verr := e.repo.GetVersion(ctx, tenantID, state.VersionID)
		if verr != nil {
			return nil, verr
		}
		return e.repo.setProjectionIntent(ctx, version)
	}
	return e.syncProjection(ctx, state)
}

// pushToEngine remains an internal compatibility seam, but never renders a
// mutable workspace and never invokes the legacy merge-loading endpoint.
func (e *Engine) pushToEngine(ctx context.Context, tenantID uint64) error {
	state, err := e.RetryProjection(ctx, tenantID)
	if err != nil {
		return err
	}
	if state.Status != "synced" || state.Generation != state.ConfirmedGeneration || state.VersionID != state.ConfirmedVersionID {
		return fmt.Errorf("正式投影未确认同步: %s", state.ErrorCode)
	}
	return nil
}

// StartupReproject rebuilds only the current durable release intent. The
// engine may have lost derived state; its generation fence is never reset here.
func (e *Engine) StartupReproject(ctx context.Context) int {
	var ids []uint64
	if err := e.repo.DB().WithContext(ctx).Model(&Version{}).Distinct().Pluck("tenant_id", &ids).Error; err != nil {
		return 0
	}
	count := 0
	for _, id := range ids {
		state, err := e.RetryProjection(ctx, id)
		if err != nil {
			logger.Warnf(ctx, "[ontology] startup published projection unavailable")
			continue
		}
		if state.Status == "synced" && state.Generation == state.ConfirmedGeneration {
			count++
		}
	}
	return count
}
