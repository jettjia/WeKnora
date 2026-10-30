package ontology

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"
)

// ---- scenes ----

func (r *Repository) CreateTwinScene(ctx context.Context, s *TwinScene) error {
	return r.db.WithContext(ctx).Create(s).Error
}

func (r *Repository) GetTwinScene(ctx context.Context, tenantID uint64, id string) (*TwinScene, error) {
	var s TwinScene
	err := tenant(r.db.WithContext(ctx), tenantID).Where("id = ?", id).First(&s).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &s, nil
}

func (r *Repository) ListTwinScenes(ctx context.Context, tenantID uint64, domainID string) ([]TwinScene, error) {
	q := tenant(r.db.WithContext(ctx), tenantID).Order("updated_at DESC, created_at DESC").Limit(200)
	if domainID != "" {
		q = q.Where("domain_id = ?", domainID)
	}
	var out []TwinScene
	return out, q.Find(&out).Error
}

func (r *Repository) UpdateTwinScene(ctx context.Context, tenantID uint64, id string, fields map[string]any) error {
	if len(fields) == 0 {
		return nil
	}
	fields["updated_at"] = time.Now()
	return tenant(r.db.WithContext(ctx), tenantID).Model(&TwinScene{}).
		Where("id = ?", id).Updates(fields).Error
}

func (r *Repository) DeleteTwinSceneCascade(ctx context.Context, tenantID uint64, id string) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for _, model := range []any{
			&TwinSceneSchedule{}, &TwinSceneShare{}, &TwinScenePermission{}, &TwinSceneReview{},
			&TwinGenerationRun{}, &TwinSceneVersion{},
		} {
			if err := tx.Where("tenant_id = ? AND scene_id = ?", tenantID, id).Delete(model).Error; err != nil {
				return err
			}
		}
		return tx.Where("tenant_id = ? AND id = ?", tenantID, id).Delete(&TwinScene{}).Error
	})
}

// ---- versions ----

func (r *Repository) CreateTwinVersion(ctx context.Context, v *TwinSceneVersion) error {
	return r.db.WithContext(ctx).Create(v).Error
}

func (r *Repository) GetTwinVersion(ctx context.Context, tenantID uint64, id string) (*TwinSceneVersion, error) {
	var v TwinSceneVersion
	err := tenant(r.db.WithContext(ctx), tenantID).Where("id = ?", id).First(&v).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &v, nil
}

func (r *Repository) GetTwinVersionByRun(ctx context.Context, tenantID uint64, runID string) (*TwinSceneVersion, error) {
	var v TwinSceneVersion
	err := tenant(r.db.WithContext(ctx), tenantID).Where("generation_run_id = ?", runID).First(&v).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &v, nil
}

func (r *Repository) ListTwinVersions(ctx context.Context, tenantID uint64, sceneID string) ([]TwinSceneVersion, error) {
	var out []TwinSceneVersion
	err := tenant(r.db.WithContext(ctx), tenantID).
		Where("scene_id = ?", sceneID).
		Order("version_no DESC").
		Find(&out).Error
	return out, err
}

func (r *Repository) ListTwinVersionSummaries(ctx context.Context, tenantID uint64, sceneID string) ([]TwinSceneVersion, error) {
	var out []TwinSceneVersion
	err := tenant(r.db.WithContext(ctx), tenantID).
		Select("id, tenant_id, scene_id, version_no, status, mode, spec_schema_version, renderer_name, renderer_version, prompt, agent_id, agent_name, model_id, skills, stats, data_as_of, artifact_file_name, artifact_size, artifact_sha256, created_by, created_at, published_at, published_by").
		Where("scene_id = ?", sceneID).
		Order("version_no DESC").
		Find(&out).Error
	return out, err
}

func (r *Repository) ListTwinVersionsByIDs(ctx context.Context, tenantID uint64, ids []string) (map[string]*TwinSceneVersion, error) {
	out := map[string]*TwinSceneVersion{}
	if len(ids) == 0 {
		return out, nil
	}
	var rows []TwinSceneVersion
	err := tenant(r.db.WithContext(ctx), tenantID).
		Select("id, tenant_id, scene_id, version_no, status, mode, spec_schema_version, renderer_name, renderer_version, prompt, agent_id, agent_name, model_id, skills, stats, data_as_of, artifact_file_name, artifact_size, artifact_sha256, created_by, created_at, published_at, published_by").
		Where("id IN ?", ids).Find(&rows).Error
	if err != nil {
		return nil, err
	}
	for i := range rows {
		out[rows[i].ID] = &rows[i]
	}
	return out, nil
}

func (r *Repository) NextTwinVersionNo(ctx context.Context, tenantID uint64, sceneID string) (int, error) {
	var maxNo int
	err := tenant(r.db.WithContext(ctx), tenantID).
		Model(&TwinSceneVersion{}).
		Where("scene_id = ?", sceneID).
		Select("COALESCE(MAX(version_no), 0)").Scan(&maxNo).Error
	return maxNo + 1, err
}

func (r *Repository) TwinVersionCounts(ctx context.Context, tenantID uint64, sceneIDs []string) (map[string]int64, error) {
	out := map[string]int64{}
	if len(sceneIDs) == 0 {
		return out, nil
	}
	var rows []struct {
		SceneID string
		Count   int64
	}
	err := tenant(r.db.WithContext(ctx), tenantID).
		Model(&TwinSceneVersion{}).
		Select("scene_id, COUNT(*) AS count").
		Where("scene_id IN ?", sceneIDs).
		Group("scene_id").Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		out[row.SceneID] = row.Count
	}
	return out, nil
}

func (r *Repository) UpdateTwinVersionStatus(ctx context.Context, tenantID uint64, id, status string, extra map[string]any) error {
	fields := map[string]any{"status": status}
	for k, v := range extra {
		fields[k] = v
	}
	return tenant(r.db.WithContext(ctx), tenantID).Model(&TwinSceneVersion{}).
		Where("id = ?", id).Updates(fields).Error
}

// ---- runs ----

func (r *Repository) CreateTwinRun(ctx context.Context, run *TwinGenerationRun) error {
	return r.db.WithContext(ctx).Create(run).Error
}

func (r *Repository) GetTwinRun(ctx context.Context, tenantID uint64, id string) (*TwinGenerationRun, error) {
	var run TwinGenerationRun
	err := tenant(r.db.WithContext(ctx), tenantID).Where("id = ?", id).First(&run).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &run, nil
}

func (r *Repository) FindTwinRunByKey(ctx context.Context, tenantID uint64, key string) (*TwinGenerationRun, error) {
	var run TwinGenerationRun
	err := tenant(r.db.WithContext(ctx), tenantID).Where("idempotency_key = ?", key).First(&run).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &run, nil
}

func (r *Repository) ListTwinRuns(ctx context.Context, tenantID uint64, sceneID string, limit int) ([]TwinGenerationRun, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	var out []TwinGenerationRun
	err := tenant(r.db.WithContext(ctx), tenantID).
		Where("scene_id = ?", sceneID).
		Order("created_at DESC").Limit(limit).Find(&out).Error
	return out, err
}

func (r *Repository) UpdateTwinRun(ctx context.Context, tenantID uint64, id string, fields map[string]any) error {
	fields["updated_at"] = time.Now()
	return tenant(r.db.WithContext(ctx), tenantID).Model(&TwinGenerationRun{}).
		Where("id = ?", id).Updates(fields).Error
}

// FailStaleTwinWorkerRuns closes worker runs that outlived their execution
// budget, typically because the process restarted mid-run. The 10-minute
// executor timeout makes anything older than the sweep threshold provably
// abandoned rather than still running.
func (r *Repository) FailStaleTwinWorkerRuns(ctx context.Context, startedBefore time.Time, message string) (int64, error) {
	now := time.Now()
	res := r.db.WithContext(ctx).Model(&TwinGenerationRun{}).
		Where("status = ? AND origin = ? AND started_at < ?", TwinRunRunning, TwinRunOriginWorker, startedBefore).
		Updates(map[string]any{
			"status": TwinRunFailed, "error": message,
			"finished_at": now, "updated_at": now,
		})
	return res.RowsAffected, res.Error
}

// ---- reviews ----

func (r *Repository) CreateTwinReview(ctx context.Context, review *TwinSceneReview) error {
	return r.db.WithContext(ctx).Create(review).Error
}

func (r *Repository) ListTwinReviews(ctx context.Context, tenantID uint64, sceneID string) ([]TwinSceneReview, error) {
	var out []TwinSceneReview
	err := tenant(r.db.WithContext(ctx), tenantID).
		Where("scene_id = ?", sceneID).
		Order("created_at DESC").Limit(50).Find(&out).Error
	return out, err
}

// LastTwinReview returns the newest review action of a kind for a version.
func (r *Repository) LastTwinReview(ctx context.Context, tenantID uint64, versionID, action string) (*TwinSceneReview, error) {
	var review TwinSceneReview
	err := tenant(r.db.WithContext(ctx), tenantID).
		Where("version_id = ? AND action = ?", versionID, action).
		Order("created_at DESC").First(&review).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &review, nil
}

// ---- scene ACL ----

func (r *Repository) ListTwinScenePermissions(ctx context.Context, tenantID uint64, sceneID string) ([]TwinScenePermission, error) {
	var out []TwinScenePermission
	err := tenant(r.db.WithContext(ctx), tenantID).
		Where("scene_id = ?", sceneID).Order("created_at ASC").Find(&out).Error
	return out, err
}

func (r *Repository) GetTwinScenePermission(ctx context.Context, tenantID uint64, sceneID, subjectType, subjectID string) (*TwinScenePermission, error) {
	var p TwinScenePermission
	err := tenant(r.db.WithContext(ctx), tenantID).
		Where("scene_id = ? AND subject_type = ? AND subject_id = ?", sceneID, subjectType, subjectID).
		First(&p).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &p, nil
}

func (r *Repository) GetTwinScenePermissionByID(ctx context.Context, tenantID uint64, sceneID, id string) (*TwinScenePermission, error) {
	var p TwinScenePermission
	err := tenant(r.db.WithContext(ctx), tenantID).
		Where("id = ? AND scene_id = ?", id, sceneID).First(&p).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &p, nil
}

func (r *Repository) CreateTwinScenePermission(ctx context.Context, p *TwinScenePermission) error {
	return r.db.WithContext(ctx).Create(p).Error
}

func (r *Repository) SaveTwinScenePermission(ctx context.Context, p *TwinScenePermission) error {
	return r.db.WithContext(ctx).Model(&TwinScenePermission{}).
		Where("id = ?", p.ID).
		Updates(map[string]any{"role": p.Role, "subject_name": p.SubjectName}).Error
}

func (r *Repository) DeleteTwinScenePermission(ctx context.Context, tenantID uint64, sceneID, id string) error {
	return tenant(r.db.WithContext(ctx), tenantID).
		Where("id = ? AND scene_id = ?", id, sceneID).Delete(&TwinScenePermission{}).Error
}

// ---- scene shares ----

func (r *Repository) CreateTwinSceneShare(ctx context.Context, share *TwinSceneShare) error {
	return r.db.WithContext(ctx).Create(share).Error
}

func (r *Repository) GetTwinSceneShare(ctx context.Context, tenantID uint64, id string) (*TwinSceneShare, error) {
	var s TwinSceneShare
	err := tenant(r.db.WithContext(ctx), tenantID).Where("id = ?", id).First(&s).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &s, nil
}

// GetTwinSceneShareByTokenHash resolves a capability token within one tenant.
// The caller already authenticated, so the tenant boundary is known.
func (r *Repository) GetTwinSceneShareByTokenHash(ctx context.Context, tenantID uint64, hash string) (*TwinSceneShare, error) {
	var s TwinSceneShare
	err := tenant(r.db.WithContext(ctx), tenantID).Where("token_hash = ?", hash).First(&s).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &s, nil
}

func (r *Repository) ListTwinSceneShares(ctx context.Context, tenantID uint64, sceneID string) ([]TwinSceneShare, error) {
	var out []TwinSceneShare
	err := tenant(r.db.WithContext(ctx), tenantID).
		Where("scene_id = ?", sceneID).Order("created_at DESC").Find(&out).Error
	return out, err
}

func (r *Repository) RevokeTwinSceneShare(ctx context.Context, tenantID uint64, sceneID, id string, now time.Time) error {
	return tenant(r.db.WithContext(ctx), tenantID).Model(&TwinSceneShare{}).
		Where("id = ? AND scene_id = ? AND revoked_at IS NULL", id, sceneID).
		Updates(map[string]any{"revoked_at": now}).Error
}

func (r *Repository) TouchTwinSceneShare(ctx context.Context, tenantID uint64, id string, now time.Time) error {
	return tenant(r.db.WithContext(ctx), tenantID).Model(&TwinSceneShare{}).
		Where("id = ?", id).
		Updates(map[string]any{
			"last_access_at": now,
			"access_count":   gorm.Expr("access_count + 1"),
		}).Error
}

// ---- schedules ----

func (r *Repository) CreateTwinSchedule(ctx context.Context, s *TwinSceneSchedule) error {
	return r.db.WithContext(ctx).Create(s).Error
}

func (r *Repository) GetTwinSchedule(ctx context.Context, tenantID uint64, id string) (*TwinSceneSchedule, error) {
	var s TwinSceneSchedule
	err := tenant(r.db.WithContext(ctx), tenantID).Where("id = ?", id).First(&s).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &s, nil
}

func (r *Repository) ListTwinSchedules(ctx context.Context, tenantID uint64, sceneID string) ([]TwinSceneSchedule, error) {
	var out []TwinSceneSchedule
	err := tenant(r.db.WithContext(ctx), tenantID).
		Where("scene_id = ?", sceneID).Order("created_at ASC").Find(&out).Error
	return out, err
}

func (r *Repository) UpdateTwinSchedule(ctx context.Context, tenantID uint64, id string, fields map[string]any) error {
	if len(fields) == 0 {
		return nil
	}
	fields["updated_at"] = time.Now()
	return tenant(r.db.WithContext(ctx), tenantID).Model(&TwinSceneSchedule{}).
		Where("id = ?", id).Updates(fields).Error
}

func (r *Repository) DeleteTwinSchedule(ctx context.Context, tenantID uint64, id string) error {
	return tenant(r.db.WithContext(ctx), tenantID).Where("id = ?", id).Delete(&TwinSceneSchedule{}).Error
}

// TwinScheduleClaim is one worker's leased batch. The token is unique per
// claim, so releasing never clears rows another instance took over after this
// lease expired.
type TwinScheduleClaim struct {
	Token string
	Rows  []TwinSceneSchedule
}

// ClaimDueTwinSchedules leases one batch of due rows. The UPDATE repeats the
// lease predicate so two instances racing on the same row cannot both claim
// it: the loser re-evaluates the WHERE clause after the row lock is released
// and affects zero rows. SQLite serializes writers; Postgres row locks
// serialize the update. No FOR UPDATE is needed because only the UPDATE result
// is trusted.
func (r *Repository) ClaimDueTwinSchedules(ctx context.Context, now time.Time, lease time.Duration, limit int) (*TwinScheduleClaim, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	if lease <= 0 {
		lease = 5 * time.Minute
	}
	// The claim token is a fresh UUID, not workerID+UUID: the lease column is
	// varchar(64) and the combined form would overflow on PostgreSQL.
	token := newID()
	claim := &TwinScheduleClaim{Token: token}
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		due := tx.Model(&TwinSceneSchedule{}).Select("id").
			Where("enabled = ? AND next_run_at IS NOT NULL AND next_run_at <= ?", true, now).
			Where("(locked_by = '' OR locked_until IS NULL OR locked_until < ?)", now).
			Order("next_run_at ASC").Limit(limit)
		res := tx.Model(&TwinSceneSchedule{}).
			Where("id IN (?)", due).
			Where("(locked_by = '' OR locked_until IS NULL OR locked_until < ?)", now).
			Updates(map[string]any{
				"locked_by": token, "locked_until": now.Add(lease), "updated_at": now,
			})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return nil
		}
		return tx.Where("locked_by = ?", token).Order("next_run_at ASC").Find(&claim.Rows).Error
	})
	if err != nil {
		return nil, err
	}
	return claim, nil
}

// ReleaseTwinSchedules clears the lease owned by token. Rows that another
// instance reclaimed after expiry are untouched.
func (r *Repository) ReleaseTwinSchedules(ctx context.Context, token string) error {
	if token == "" {
		return nil
	}
	return r.db.WithContext(ctx).Model(&TwinSceneSchedule{}).
		Where("locked_by = ?", token).
		Updates(map[string]any{"locked_by": "", "locked_until": nil}).Error
}
