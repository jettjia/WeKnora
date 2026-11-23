package ontology

import (
	"context"
	"encoding/json"
	"time"

	"github.com/Tencent/WeKnora/internal/cubemodel"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// P0-G1 数据画像快照(docs/design/ontology-platform-refactor-plan.md §4.1)。
// 只存聚合事实,永不存行数据;掩码属性在入口处跳过,原始值不落库。
// 画像为异步产物:发布只消费新鲜画像(按 profiled_at 过滤),无新鲜画像时
// 相关门禁降级 —— 不许拿陈旧画像硬拦。调度用模块内 worker(StartTwinScheduler
// 同款先例;画像可重建、幂等,无跨重启持久化需求;评审轮已记录该取舍)。

// ColumnProfile is one attribute's aggregated profile snapshot.
type ColumnProfile struct {
	TenantID         uint64     `gorm:"primaryKey;autoIncrement:false" json:"tenantId"`
	ObjectID         string     `gorm:"primaryKey;type:varchar(36)" json:"objectId"`
	AttributeID      string     `gorm:"primaryKey;type:varchar(36)" json:"attributeId"`
	ConnectionID     string     `gorm:"type:varchar(36)" json:"connectionId"`
	SchemaName       string     `gorm:"column:schema_name;type:varchar(128)" json:"schemaName"`
	PhysicalTable    string     `gorm:"column:table_name;type:varchar(128)" json:"tableName"`
	ColumnName       string     `gorm:"type:varchar(128)" json:"columnName"`
	ProfiledAt       time.Time  `json:"profiledAt"`
	Status           string     `gorm:"type:varchar(16)" json:"status"` // ok | skipped | error
	SkipReason       string     `gorm:"type:varchar(32)" json:"skipReason,omitempty"`
	SampleRows       int64      `json:"sampleRows"`
	TotalEstimate    *int64     `json:"totalEstimate,omitempty"`
	HitRows          int64      `json:"hitRows"`
	DistinctInSample int        `json:"distinctInSample"`
	Truncated        bool       `json:"truncated"`
	TopValues        types.JSON `json:"topValues"`
	OthersCount      int64      `json:"othersCount"`
	Error            string     `json:"error,omitempty"`
}

func (ColumnProfile) TableName() string { return "ontology_column_profiles" }

// MetricBaseline is the publish-time direct-read truth of one metric's declared
// 口径 (P0-G4). status: ok | skipped | error | mismatch.
type MetricBaseline struct {
	TenantID   uint64     `gorm:"primaryKey;autoIncrement:false" json:"tenantId"`
	MetricID   string     `gorm:"primaryKey;type:varchar(36)" json:"metricId"`
	VersionID  string     `gorm:"primaryKey;type:varchar(36)" json:"versionId"`
	Value      *float64   `json:"value"`
	RowCount   int64      `json:"rowCount"`
	ComputedAt time.Time  `json:"computedAt"`
	Status     string     `gorm:"type:varchar(16)" json:"status"`
	Error      string     `json:"error,omitempty"`
	Meta       types.JSON `json:"meta,omitempty"`
}

func (MetricBaseline) TableName() string { return "ontology_metric_baselines" }

// profileValue is one TopValues entry. SQL NULL groups use the ProfileNullValue
// marker; NULL can never be a scope literal, so the marker cannot collide.
type profileValue struct {
	Value string `json:"v"`
	Count int64  `json:"c"`
}

type semanticProfileConfig struct {
	Enabled    bool
	SampleRows int
	Timeout    time.Duration
	Batch      int
	MaxAge     time.Duration
	Refresh    time.Duration
}

func loadSemanticProfileConfig() semanticProfileConfig {
	timeoutS := envInt("ONTOLOGY_SEM_PROFILE_TIMEOUT_SECONDS", 10)
	return semanticProfileConfig{
		Enabled:    envBool("ONTOLOGY_SEM_PROFILE", false),
		SampleRows: envInt("ONTOLOGY_SEM_PROFILE_SAMPLE_ROWS", 100000),
		Timeout:    time.Duration(timeoutS) * time.Second,
		Batch:      envInt("ONTOLOGY_SEM_PROFILE_BATCH", 64),
		MaxAge:     time.Duration(envInt("ONTOLOGY_SEM_PROFILE_MAX_AGE_HOURS", 72)) * time.Hour,
		Refresh:    time.Duration(envInt("ONTOLOGY_SEM_PROFILE_REFRESH_HOURS", 24)) * time.Hour,
	}
}

// ---- 画像执行 ----

// ProfileObjects profiles the given published cube-mapped objects. Each
// attribute costs at most two bounded reads (length probe for string columns +
// the single-scan GROUP BY); failures are per-attribute, never fatal. Returns
// the number of profile rows written.
func (e *Engine) ProfileObjects(ctx context.Context, tenantID uint64, objectIDs []string) (int, error) {
	cfg := loadSemanticProfileConfig()
	if !cfg.Enabled || len(objectIDs) == 0 {
		return 0, nil
	}
	view, err := e.LoadPublishedReadView(ctx, tenantID, "")
	if err != nil || view == nil || view.state.Cube == nil {
		// 没有可用的发布版本:无可画像内容,静默完成(调度器会随下个周期重试)。
		return 0, nil
	}
	specs := map[string]cubemodel.ObjectSpec{}
	for _, spec := range view.state.Cube.Spec.Objects {
		specs[spec.ID] = spec
	}
	budget := cfg.Batch
	written := 0
	for _, objectID := range objectIDs {
		if budget <= 0 {
			break
		}
		spec, ok := specs[objectID]
		if !ok {
			continue
		}
		attrs, err := e.publishedQueryAttributes(ctx, tenantID, view, objectID)
		if err != nil {
			continue
		}
		resolved, err := e.publishedQueryConnection(ctx, tenantID, view, attrs)
		if err != nil || resolved == nil || resolved.Connection == nil || resolved.Connection.Kind != ConnKindDB {
			continue
		}
		profiles, err := e.profileObjectAttributes(ctx, cfg, spec, resolved, attrs)
		if err != nil {
			continue
		}
		if len(profiles) == 0 {
			continue
		}
		if err := e.repo.UpsertColumnProfiles(ctx, tenantID, profiles); err != nil {
			continue
		}
		budget -= len(profiles)
		written += len(profiles)
	}
	return written, nil
}

// profileObjectAttributes profiles every bound attribute of one object against
// one opened connection. Masked attributes are skipped before any query (P0
// security rule), string columns get a bounded length probe first so long-text
// values can never enter TopValues.
func (e *Engine) profileObjectAttributes(ctx context.Context, cfg semanticProfileConfig, spec cubemodel.ObjectSpec, resolved *resolvedObjectQueryConnection, attrs []Attribute) ([]ColumnProfile, error) {
	open := e.dbReadOpen
	if open == nil {
		open = e.openDBRead
	}
	db, cleanup, err := open(ctx, resolved.Connection)
	if err != nil {
		return nil, err
	}
	defer cleanup()

	specAttrs := map[string]cubemodel.AttributeSpec{}
	for _, a := range spec.Attributes {
		specAttrs[a.ID] = a
	}
	whereSQL, err := cubemodel.ObjectWhereSQL(spec)
	if err != nil {
		return nil, err
	}
	hasWhere := whereSQL != ""
	var estimate *int64
	if est := cubemodel.EstimateRowsSQL(spec); est != "" {
		var row struct{ Est *int64 }
		ectx, ecancel := context.WithTimeout(ctx, cfg.Timeout)
		if err := db.WithContext(ectx).Raw(est).Scan(&row).Error; err == nil {
			estimate = row.Est
		}
		ecancel()
	}

	profiles := make([]ColumnProfile, 0, len(attrs))
	for _, attr := range attrs {
		specAttr, ok := specAttrs[attr.ID]
		if !ok || attr.Bind == "" {
			continue
		}
		profile := ColumnProfile{
			TenantID: 0, // 由调用方补
			ObjectID: spec.ID, AttributeID: attr.ID,
			ConnectionID: resolved.Connection.ID,
			SchemaName:   spec.Schema, PhysicalTable: spec.Table, ColumnName: specAttr.Column,
			ProfiledAt: time.Now().UTC(), Status: "ok",
		}
		if estimate != nil {
			estimateCopy := *estimate
			profile.TotalEstimate = &estimateCopy
		}
		// P0 安全红线:掩码列的取值绝不进入画像。
		if attr.Mask != "" {
			profile.Status, profile.SkipReason = "skipped", "masked"
			profile.TopValues = types.JSON("[]")
			profiles = append(profiles, profile)
			continue
		}
		actx, acancel := context.WithTimeout(ctx, cfg.Timeout)
		if cubeAttributeType(attr.Type) == "string" {
			maxLen, perr := e.profileProbeMaxLength(actx, db, spec, specAttr)
			if perr != nil {
				profile.Status, profile.Error = "error", perr.Error()
				profile.TopValues = types.JSON("[]")
				acancel()
				profiles = append(profiles, profile)
				continue
			}
			if maxLen > cubemodel.ProfileValueRunes {
				profile.Status, profile.SkipReason = "skipped", "long_text"
				profile.TopValues = types.JSON("[]")
				acancel()
				profiles = append(profiles, profile)
				continue
			}
		}
		sql, serr := cubemodel.ProfileScanSQL(spec, specAttr, cfg.SampleRows)
		if serr != nil {
			profile.Status, profile.Error = "error", serr.Error()
			profile.TopValues = types.JSON("[]")
			acancel()
			profiles = append(profiles, profile)
			continue
		}
		var rows []cubemodel.ProfileScanRow
		if qerr := db.WithContext(actx).Raw(sql).Scan(&rows).Error; qerr != nil {
			profile.Status, profile.Error = "error", qerr.Error()
			profile.TopValues = types.JSON("[]")
			acancel()
			profiles = append(profiles, profile)
			continue
		}
		acancel()
		var sampleRows, hitRows, others int64
		for i, row := range rows {
			sampleRows += row.Count
			if row.Hc != nil {
				hitRows += *row.Hc
			} else if !hasWhere {
				hitRows += row.Count
			}
			if i >= cubemodel.ProfileTopValues {
				others += row.Count
			}
		}
		top := make([]profileValue, 0, cubemodel.ProfileTopValues)
		for i, row := range rows {
			if i >= cubemodel.ProfileTopValues {
				break
			}
			value := cubemodel.ProfileNullValue
			if row.Value != nil {
				value = clipRunes(*row.Value, cubemodel.ProfileValueRunes)
			}
			top = append(top, profileValue{Value: value, Count: row.Count})
		}
		raw, _ := json.Marshal(top)
		profile.SampleRows = sampleRows
		profile.HitRows = hitRows
		profile.DistinctInSample = len(rows)
		profile.Truncated = len(rows) >= cubemodel.ProfileScanLimit
		profile.TopValues = types.JSON(raw)
		profile.OthersCount = others
		profiles = append(profiles, profile)
	}
	return profiles, nil
}

// profileProbeMaxLength bounds string values before they may enter TopValues.
func (e *Engine) profileProbeMaxLength(ctx context.Context, db *gorm.DB, spec cubemodel.ObjectSpec, attr cubemodel.AttributeSpec) (int, error) {
	col := quoteProfileColumn(spec.Dialect, attr.Column)
	inner := "SELECT " + col + " FROM " + profileQuotedTable(spec) + " LIMIT 1000"
	var row struct{ MaxLen *int64 }
	if err := db.WithContext(ctx).Raw("SELECT MAX(LENGTH(" + col + ")) AS max_len FROM (" + inner + ") s").Scan(&row).Error; err != nil {
		return 0, err
	}
	if row.MaxLen == nil {
		return 0, nil
	}
	return int(*row.MaxLen), nil
}

func profileQuotedTable(spec cubemodel.ObjectSpec) string {
	table := quoteProfileColumn(spec.Dialect, spec.Table)
	if spec.Schema != "" {
		table = quoteProfileColumn(spec.Dialect, spec.Schema) + "." + table
	}
	return table
}

func quoteProfileColumn(dialect, ident string) string {
	if dialect == "mysql" {
		return "`" + ident + "`"
	}
	return `"` + ident + `"`
}

// clipRunes cuts to exactly max runes (no ellipsis: profile values must stay byte-faithful samples).
func clipRunes(s string, max int) string {
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max])
}

// ---- 存取 ----

func (r *Repository) UpsertColumnProfiles(ctx context.Context, tenantID uint64, profiles []ColumnProfile) error {
	for i := range profiles {
		profiles[i].TenantID = tenantID
	}
	if len(profiles) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "tenant_id"}, {Name: "object_id"}, {Name: "attribute_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"connection_id", "schema_name", "table_name", "column_name",
			"profiled_at", "status", "skip_reason", "sample_rows", "total_estimate", "hit_rows",
			"distinct_in_sample", "truncated", "top_values", "others_count", "error"}),
	}).Create(&profiles).Error
}

func (r *Repository) ListColumnProfiles(ctx context.Context, tenantID uint64) ([]ColumnProfile, error) {
	rows := []ColumnProfile{}
	err := r.db.WithContext(ctx).Where("tenant_id = ?", tenantID).Find(&rows).Error
	return rows, err
}

func (r *Repository) UpsertMetricBaseline(ctx context.Context, baseline MetricBaseline) error {
	return r.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "tenant_id"}, {Name: "metric_id"}, {Name: "version_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"value", "row_count", "computed_at", "status", "error", "meta"}),
	}).Create(&baseline).Error
}

func (r *Repository) ListMetricBaselines(ctx context.Context, tenantID uint64, versionID string) ([]MetricBaseline, error) {
	rows := []MetricBaseline{}
	q := r.db.WithContext(ctx).Where("tenant_id = ?", tenantID)
	if versionID != "" {
		q = q.Where("version_id = ?", versionID)
	}
	err := q.Find(&rows).Error
	return rows, err
}

// FreshProfiles returns ok-status profiles whose profiled_at is within maxAge,
// keyed objectID → attributeID → profile. Gates consume this and nothing else:
// stale or missing profiles degrade, they never hard-block.
func (r *Repository) FreshProfiles(ctx context.Context, tenantID uint64, maxAge time.Duration) (map[string]map[string]ColumnProfile, error) {
	rows, err := r.ListColumnProfiles(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	out := map[string]map[string]ColumnProfile{}
	cutoff := time.Now().Add(-maxAge)
	for _, row := range rows {
		if row.Status != "ok" || row.ProfiledAt.Before(cutoff) {
			continue
		}
		if out[row.ObjectID] == nil {
			out[row.ObjectID] = map[string]ColumnProfile{}
		}
		out[row.ObjectID][row.AttributeID] = row
	}
	return out, nil
}

// ---- 调度(模块内 worker,StartTwinScheduler 同款先例) ----

type profileJob struct {
	tenantID  uint64
	objectIDs []string
}

// StartSemanticProfileScheduler launches the in-module profiling worker. It
// runs an immediate full pass (profiles survive process restarts by being
// rebuilt) and then reacts to publish wake-ups plus the daily refresh tick.
func (e *Engine) StartSemanticProfileScheduler(ctx context.Context) {
	cfg := loadSemanticProfileConfig()
	if !cfg.Enabled {
		return
	}
	if e.profileJobs != nil {
		return
	}
	e.profileJobs = make(chan profileJob, 64)
	go func() {
		e.profileAllTenants(ctx)
		ticker := time.NewTicker(cfg.Refresh)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case job := <-e.profileJobs:
				pctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
				if _, err := e.ProfileObjects(pctx, job.tenantID, job.objectIDs); err != nil {
					logger.Errorf(ctx, "[ontology] profile job tenant=%d failed: %v", job.tenantID, err)
				}
				cancel()
			case <-ticker.C:
				e.profileAllTenants(ctx)
			}
		}
	}()
}

// RequestSemanticProfiles non-blockingly schedules profiling for the given
// objects after publish. Drop-on-full is safe: the daily tick re-covers.
func (e *Engine) RequestSemanticProfiles(tenantID uint64, objectIDs []string) {
	if e.profileJobs == nil || len(objectIDs) == 0 {
		return
	}
	select {
	case e.profileJobs <- profileJob{tenantID: tenantID, objectIDs: append([]string{}, objectIDs...)}:
	default:
	}
}

func (e *Engine) profileAllTenants(ctx context.Context) {
	var tenantIDs []uint64
	if err := e.repo.DB().WithContext(ctx).Model(&Object{}).
		Where("status = ?", ObjectPublished).Distinct().Pluck("tenant_id", &tenantIDs).Error; err != nil {
		return
	}
	for _, tenantID := range tenantIDs {
		mappings, err := e.repo.ListCubeObjectMappings(ctx, tenantID, "")
		if err != nil {
			continue
		}
		objectIDs := make([]string, 0, len(mappings))
		for _, m := range mappings {
			objectIDs = append(objectIDs, m.ObjectID)
		}
		pctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		if _, err := e.ProfileObjects(pctx, tenantID, objectIDs); err != nil {
			logger.Errorf(ctx, "[ontology] profile pass tenant=%d failed: %v", tenantID, err)
		}
		cancel()
	}
}
