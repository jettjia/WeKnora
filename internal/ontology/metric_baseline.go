package ontology

import (
	"context"
	"fmt"
	"math"
	"time"

	"github.com/Tencent/WeKnora/internal/cubemodel"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/gorm"
	"strings"
)

// P0-G4 度量对账基线(工程计划 v4 §4.3)。
// 发布期:直连执行「声明口径的机械直译」(ReconcileSQL),失败=绑定失效=硬拦;
// 发布后:异步以发布者真实身份走全治理链路复查,与基线比对,不一致→该版本
// 基线标 mismatch(degraded 可见状态)+审计;执行失败≠语义漂移,只重试告警。

func semanticBaselineEnabled() bool { return envBool("ONTOLOGY_SEM_BASELINE", false) }

// computeMetricBaselines runs every mapped metric's reconcile SQL against its
// frozen physical target. Pure platform reads: no user identity, no filters —
// the value IS the declared 口径. Never throws for per-metric problems; those
// become rows with status=error and (caller-decided) blockers.
func (e *Engine) computeMetricBaselines(ctx context.Context, tenantID uint64, snap *elementState) ([]MetricBaseline, []Blocker) {
	out := []MetricBaseline{}
	blockers := []Blocker{}
	if !semanticBaselineEnabled() || snap == nil || snap.Cube == nil {
		return out, blockers
	}
	cfg := loadSemanticProfileConfig()
	timeout := cfg.Timeout
	attrByID := map[string]Attribute{}
	for _, a := range snap.Attributes {
		attrByID[a.ID] = a
	}
	for _, spec := range snap.Cube.Spec.Objects {
		if len(spec.Metrics) == 0 {
			continue
		}
		// 连接解析走绑定的连接名(与直连执行器的兜底路径一致);平台内部读,
		// 无用户身份参与。
		connName := ""
		for _, a := range spec.Attributes {
			if attr, ok := attrByID[a.ID]; ok && attr.Bind != "" {
				parts := strings.SplitN(attr.Bind, ".", 3)
				if len(parts) == 3 {
					connName = parts[0]
					break
				}
			}
		}
		if connName == "" {
			continue
		}
		conn, err := e.repo.GetConnectionByName(ctx, tenantID, connName)
		if err != nil || conn == nil || conn.Kind != ConnKindDB {
			for _, m := range spec.Metrics {
				blockers = append(blockers, Blocker{Section: "cube", Name: spec.Name, GoTo: "objects", ID: spec.ID,
					Reason: fmt.Sprintf("度量「%s」基线无法计算：绑定连接不可用", m.ID)})
			}
			continue
		}
		open := e.dbReadOpen
		if open == nil {
			open = e.openDBRead
		}
		db, cleanup, err := open(ctx, conn)
		if err != nil {
			for _, m := range spec.Metrics {
				blockers = append(blockers, Blocker{Section: "cube", Name: spec.Name, GoTo: "objects", ID: spec.ID,
					Reason: fmt.Sprintf("度量「%s」基线无法计算：数据源连接失败", m.ID)})
			}
			continue
		}
		now := time.Now().UTC()
		for _, m := range spec.Metrics {
			baseline := MetricBaseline{TenantID: tenantID, MetricID: m.ID, ComputedAt: now, Status: "ok", Meta: types.JSON("{}")}
			sql, err := cubemodel.ReconcileSQL(spec, m)
			if err != nil {
				baseline.Status, baseline.Error = "error", err.Error()
				out = append(out, baseline)
				continue
			}
			bctx, bcancel := context.WithTimeout(ctx, timeout)
			var row struct{ ReconcileValue *string }
			if err := db.WithContext(bctx).Raw(sql).Scan(&row).Error; err != nil {
				baseline.Status, baseline.Error = "error", err.Error()
				bcancel()
				out = append(out, baseline)
				continue
			}
			bcancel()
			// 驱动返回类型各异(mysql DECIMAL=[]uint8, pg=float8, count=int64):
			// 先统一掃成字符串再解析,避开 gorm 对 any 字段的 scan 限制。
			var value *float64
			if row.ReconcileValue != nil {
				if parsed, ok := reconcileFloat(*row.ReconcileValue); ok {
					value = &parsed
				}
			}
			// P0-B4 zero_scope_suspect:口径带了作用域(where/filters),聚合结果
			// 为 0/NULL 而物理表有行——最可能是口径把行全滤掉了(如值拼写错),
			// 也可能是合法空态;标「可疑」交人复核,绝不静默当 ok。
			scoped := len(spec.Where) > 0 || len(m.Filters) > 0
			if scoped && (value == nil || *value == 0) {
				if objectHasRows(ctx, db, spec, timeout) {
					zero := 0.0
					baseline.Value = &zero
					baseline.Status = "zero_scope_suspect"
					baseline.Error = "口径作用域聚合为 0/空,但物理表有行——请人工确认是合法空态还是口径错误"
					baseline.Meta = types.JSON(`{"zero_scope":true}`)
					out = append(out, baseline)
					continue
				}
				if value == nil {
					// 表本身无行:空聚合是事实,0 即真值。
					zero := 0.0
					value = &zero
				}
			}
			if value == nil {
				baseline.Status, baseline.Error = "error", fmt.Sprintf("基线值不可解析: %q", derefString(row.ReconcileValue))
				out = append(out, baseline)
				continue
			}
			baseline.Value = value
			countSQL, cerr := cubemodel.ReconcileCountSQL(spec)
			if cerr == nil {
				var cRow struct{ ReconcileValue *string }
				cctx, ccancel := context.WithTimeout(ctx, timeout)
				if err := db.WithContext(cctx).Raw(countSQL).Scan(&cRow).Error; err == nil && cRow.ReconcileValue != nil {
					if count, ok := reconcileFloat(*cRow.ReconcileValue); ok {
						baseline.RowCount = int64(count)
					}
				}
				ccancel()
			}
			if baseline.RowCount > int64(envInt("ONTOLOGY_RECONCILE_MAX_ROWS", 5000000)) {
				baseline.Status = "skipped"
				baseline.Error = "row count exceeds reconcile budget"
			}
			out = append(out, baseline)
		}
		cleanup()
	}
	return out, blockers
}

// persistMetricBaselines writes the precomputed rows under the real version id.
func (e *Engine) persistMetricBaselines(ctx context.Context, tenantID uint64, versionID string, baselines []MetricBaseline) {
	for _, b := range baselines {
		b.VersionID = versionID
		if err := e.repo.UpsertMetricBaseline(ctx, b); err != nil {
			logger.Warnf(ctx, "[ontology] baseline persist metric=%s failed: %v", b.MetricID, err)
		}
	}
}

// VerifyMetricBaselines re-runs each metric through the full governed Cube path
// as the publishing user and compares against the direct-read baseline. A value
// mismatch marks the baseline row `mismatch` (the artifact's degraded signal);
// an execution failure only logs — platform breakage is not semantic drift.
func (e *Engine) VerifyMetricBaselines(ctx context.Context, tenantID uint64, versionID, userID string) {
	if !semanticBaselineEnabled() || userID == "" {
		return
	}
	view, err := e.LoadPublishedReadView(ctx, tenantID, versionID)
	if err != nil || view == nil || view.state.Cube == nil {
		return
	}
	baselines, err := e.repo.ListMetricBaselines(ctx, tenantID, versionID)
	if err != nil || len(baselines) == 0 {
		return
	}
	for _, baseline := range baselines {
		if baseline.Status != "ok" || baseline.Value == nil {
			continue
		}
		// 定位 metric 所属对象与域
		objectID, domainID, found := locateMetric(view, baseline.MetricID)
		if !found {
			continue
		}
		query := CubeBusinessQuery{Kind: "aggregate", ObjectID: objectID, MetricIDs: []string{baseline.MetricID}}
		result, err := e.QueryCubePublishedView(ctx, tenantID, userID, view, query, []string{domainID})
		if err != nil {
			// 执行失败不标 mismatch(⚑2:平台故障≠语义漂移),只留日志与重试。
			logger.Warnf(ctx, "[ontology] baseline verify metric=%s execute failed: %v", baseline.MetricID, err)
			continue
		}
		actual, ok := firstNumeric(result)
		if !ok {
			continue
		}
		if math.Abs(actual-*baseline.Value) > math.Max(math.Abs(*baseline.Value)*0.005, 0.01) {
			baseline.Status, baseline.Error = "mismatch", fmt.Sprintf("governed=%v baseline=%v", actual, *baseline.Value)
			if err := e.repo.UpsertMetricBaseline(ctx, baseline); err != nil {
				logger.Warnf(ctx, "[ontology] baseline mismatch persist failed: %v", err)
			}
			e.audit(ctx, tenantID, userID, "metric.baseline.mismatch", "metric:"+baseline.MetricID,
				map[string]any{"version": versionID, "governed": actual, "baseline": *baseline.Value})
			logger.Warnf(ctx, "[ontology] baseline MISMATCH metric=%s governed=%v baseline=%v", baseline.MetricID, actual, *baseline.Value)
		}
	}
}

// reconcileFloat parses a numeric aggregate delivered as a string (database/sql
// normalizes DECIMAL []uint8, float8 and COUNT int64 all to *string here).
// objectHasRows runs the bounded physical-table probe behind zero_scope_suspect.
// A failed probe invents no suspicion: on error it reports false and the status
// stays as otherwise computed.
func objectHasRows(ctx context.Context, db *gorm.DB, spec cubemodel.ObjectSpec, timeout time.Duration) bool {
	probe := cubemodel.ObjectHasRowsSQL(spec)
	if probe == "" {
		return false
	}
	hctx, hcancel := context.WithTimeout(ctx, timeout)
	defer hcancel()
	var row struct{ ReconcileValue *string }
	if err := db.WithContext(hctx).Raw(probe).Scan(&row).Error; err != nil || row.ReconcileValue == nil {
		return false
	}
	n, ok := reconcileFloat(*row.ReconcileValue)
	return ok && n > 0
}

func reconcileFloat(v string) (float64, bool) {
	var f float64
	if _, err := fmt.Sscanf(strings.TrimSpace(v), "%g", &f); err == nil {
		return f, true
	}
	return 0, false
}

func derefString(s *string) string {
	if s == nil {
		return "<nil>"
	}
	return *s
}

func locateMetric(view *PublishedReadView, metricID string) (objectID, domainID string, found bool) {
	for _, spec := range view.state.Cube.Spec.Objects {
		for _, m := range spec.Metrics {
			if m.ID == metricID {
				if object, ok := view.objectByID(spec.ID); ok {
					return spec.ID, object.DomainID, true
				}
				return "", "", false
			}
		}
	}
	return "", "", false
}

// firstNumeric extracts the first numeric cell of a single-metric aggregate.
func firstNumeric(result *QueryResult) (float64, bool) {
	if result == nil {
		return 0, false
	}
	for _, row := range result.Rows {
		for _, cell := range row {
			switch v := cell.(type) {
			case float64:
				return v, true
			case int:
				return float64(v), true
			case int64:
				return float64(v), true
			case string:
				var f float64
				if _, err := fmt.Sscanf(strings.TrimSpace(v), "%g", &f); err == nil {
					return f, true
				}
			}
		}
	}
	return 0, false
}

// ---- 异步调度(与画像共用 worker 通道模式) ----

type baselineJob struct {
	tenantID  uint64
	versionID string
	userID    string
}

// RequestBaselineVerify non-blockingly schedules post-publish verification.
func (e *Engine) RequestBaselineVerify(tenantID uint64, versionID, userID string) {
	if e.baselineJobs == nil || !semanticBaselineEnabled() {
		return
	}
	select {
	case e.baselineJobs <- baselineJob{tenantID: tenantID, versionID: versionID, userID: userID}:
	default:
	}
}

// StartSemanticBaselineWorker drains baseline verification jobs.
func (e *Engine) StartSemanticBaselineWorker(ctx context.Context) {
	if !semanticBaselineEnabled() {
		return
	}
	if e.baselineJobs != nil {
		return
	}
	e.baselineJobs = make(chan baselineJob, 64)
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case job := <-e.baselineJobs:
				bctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
				e.VerifyMetricBaselines(bctx, job.tenantID, job.versionID, job.userID)
				cancel()
			}
		}
	}()
}
