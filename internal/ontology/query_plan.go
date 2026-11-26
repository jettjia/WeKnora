package ontology

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/cubemodel"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// P1-§5.1 语义查询计划(docs/design/ontology-platform-refactor-plan.md)。
// 每个受治理查询落一份「声明层计划」:它描述这次查询回答的是什么口径,而不是
// 执行细节。planId = sha256(canonical(plan))[:16],canonical 只含语义字段
// (v4 必修④):kind/objectId/measures(含 scope)/filters/groupByIds/objectWhere/
// rowScope/modelVersionId —— 排除 createdAt/artifactId/任何运行时字段。
// 同参数+同版本 → 同 planId:B1(同查询同计划)与 B2(重发布后计划不变)由此成立。

// SemanticPlan is the declaration-layer IR of one governed query. The struct
// field order IS the canonical order (encoding/json marshals in declaration
// order); never add runtime fields here — they would change every planId.
type SemanticPlan struct {
	Kind           string                      `json:"kind"`
	ObjectID       string                      `json:"objectId"`
	Measures       []SemanticPlanMeasure       `json:"measures,omitempty"`
	Filters        []SemanticPlanFilter        `json:"filters,omitempty"`
	GroupByIDs     []string                    `json:"groupByIds,omitempty"`
	ObjectWhere    []cubemodel.ScopeFilterSpec `json:"objectWhere,omitempty"`
	RowScope       []SemanticPlanRowScope      `json:"rowScope,omitempty"`
	ModelVersionID string                      `json:"modelVersionId"`
}

// SemanticPlanMeasure carries the metric's declared scope so two queries on the
// same metric under different 口径 hash differently.
type SemanticPlanMeasure struct {
	ID          string                      `json:"id"`
	Aggregation string                      `json:"aggregation,omitempty"`
	AttributeID string                      `json:"attributeId,omitempty"`
	Filters     []cubemodel.ScopeFilterSpec `json:"filters,omitempty"`
}

// SemanticPlanFilter mirrors the caller-supplied business filter shape.
type SemanticPlanFilter struct {
	AttributeID string   `json:"attributeId"`
	Operator    string   `json:"operator"`
	Values      []string `json:"values,omitempty"`
}

// SemanticPlanRowScope is the raw row-level policy of the involved objects for
// this caller — uncapped and sorted, unlike the display-oriented
// CubeRowScopeInfo: the plan hash must not depend on display truncation.
type SemanticPlanRowScope struct {
	ObjectID string          `json:"objectId"`
	Filters  []CubeRowFilter `json:"filters,omitempty"`
}

// QueryPlan is the stored row: plan identity is content-derived, runtime facts
// (artifact, last_seen) are columns. Same planId re-query updates last_seen
// instead of inserting a new row (B1), and refreshes artifact_id after a
// republish (B2).
type QueryPlan struct {
	TenantID   uint64     `gorm:"primaryKey;autoIncrement:false" json:"tenantId"`
	PlanID     string     `gorm:"primaryKey;type:varchar(16)" json:"planId"`
	CreatedAt  time.Time  `json:"createdAt"`
	LastSeenAt time.Time  `json:"lastSeenAt"`
	ArtifactID string     `gorm:"type:varchar(64)" json:"artifactId"`
	Plan       types.JSON `json:"plan"`
}

func (QueryPlan) TableName() string { return "ontology_query_plans" }

// SemanticPlanID hashes the canonical form (P2-1 验收修订): conjunctions are
// order-insensitive semantics, so filters/measures/groupBy/objectWhere/rowScope
// are canonical-sorted before hashing — [A=1,B=2] and [B=2,A=1] are ONE plan,
// not two. Without this, plan reuse/dedup/replay keys diverge on equivalent
// requests, and effectivePolicy (P2) would inherit the instability.
func SemanticPlanID(plan SemanticPlan) (string, error) {
	raw, err := json.Marshal(canonicalSemanticPlan(plan))
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])[:16], nil
}

// canonicalSemanticPlan returns a sorted deep copy; the receiver is untouched.
func canonicalSemanticPlan(plan SemanticPlan) SemanticPlan {
	out := plan
	out.Measures = sortMeasures(plan.Measures)
	out.Filters = sortPlanFilters(plan.Filters)
	out.GroupByIDs = sortedCopy(plan.GroupByIDs)
	out.ObjectWhere = sortScopeFilters(plan.ObjectWhere)
	out.RowScope = sortRowScopes(plan.RowScope)
	return out
}

func sortedCopy(in []string) []string {
	if len(in) == 0 {
		return in
	}
	out := append([]string{}, in...)
	sort.Strings(out)
	return out
}

func sortMeasures(in []SemanticPlanMeasure) []SemanticPlanMeasure {
	out := append([]SemanticPlanMeasure{}, in...)
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	for i := range out {
		out[i].Filters = sortScopeFilters(out[i].Filters)
	}
	return out
}

func sortPlanFilters(in []SemanticPlanFilter) []SemanticPlanFilter {
	out := append([]SemanticPlanFilter{}, in...)
	sort.Slice(out, func(i, j int) bool {
		if out[i].AttributeID != out[j].AttributeID {
			return out[i].AttributeID < out[j].AttributeID
		}
		if out[i].Operator != out[j].Operator {
			return out[i].Operator < out[j].Operator
		}
		return strings.Join(out[i].Values, "\x00") < strings.Join(out[j].Values, "\x00")
	})
	for i := range out {
		out[i].Values = sortedCopy(out[i].Values)
	}
	return out
}

func sortScopeFilters(in []cubemodel.ScopeFilterSpec) []cubemodel.ScopeFilterSpec {
	out := append([]cubemodel.ScopeFilterSpec{}, in...)
	sort.Slice(out, func(i, j int) bool {
		if out[i].AttributeID != out[j].AttributeID {
			return out[i].AttributeID < out[j].AttributeID
		}
		if out[i].Operator != out[j].Operator {
			return out[i].Operator < out[j].Operator
		}
		return strings.Join(out[i].Values, "\x00") < strings.Join(out[j].Values, "\x00")
	})
	for i := range out {
		out[i].Values = sortedCopy(out[i].Values)
	}
	return out
}

func sortRowScopes(in []SemanticPlanRowScope) []SemanticPlanRowScope {
	out := append([]SemanticPlanRowScope{}, in...)
	sort.Slice(out, func(i, j int) bool { return out[i].ObjectID < out[j].ObjectID })
	for i := range out {
		out[i].Filters = sortRowFilters(out[i].Filters)
	}
	return out
}

func sortRowFilters(in []CubeRowFilter) []CubeRowFilter {
	out := append([]CubeRowFilter{}, in...)
	sort.Slice(out, func(i, j int) bool {
		if out[i].AttributeID != out[j].AttributeID {
			return out[i].AttributeID < out[j].AttributeID
		}
		if out[i].Operator != out[j].Operator {
			return out[i].Operator < out[j].Operator
		}
		return strings.Join(out[i].Values, "\x00") < strings.Join(out[j].Values, "\x00")
	})
	for i := range out {
		out[i].Values = sortedCopy(out[i].Values)
	}
	return out
}

// buildSemanticPlan freezes the declaration of one governed query against a
// published view. It runs after execution succeeded, using the pre-execution
// material (post-execution material equality is already enforced).
func buildSemanticPlan(view *PublishedReadView, business CubeBusinessQuery, material *cubeMaterial, involved map[string]bool) SemanticPlan {
	plan := SemanticPlan{
		Kind:           business.Kind,
		ObjectID:       business.ObjectID,
		ModelVersionID: view.versionID,
	}
	var spec *cubemodel.ObjectSpec
	if view.state != nil && view.state.Cube != nil {
		for i := range view.state.Cube.Spec.Objects {
			if view.state.Cube.Spec.Objects[i].ID == business.ObjectID {
				spec = &view.state.Cube.Spec.Objects[i]
				break
			}
		}
	}
	if spec != nil {
		plan.ObjectWhere = spec.Where
		byID := map[string]cubemodel.MetricSpec{}
		for _, m := range spec.Metrics {
			byID[m.ID] = m
		}
		for _, id := range business.MetricIDs {
			if m, ok := byID[id]; ok {
				plan.Measures = append(plan.Measures, SemanticPlanMeasure{
					ID: m.ID, Aggregation: m.Type, AttributeID: m.AttributeID, Filters: m.Filters,
				})
			}
		}
	}
	for _, f := range business.Filters {
		plan.Filters = append(plan.Filters, SemanticPlanFilter{AttributeID: f.AttributeID, Operator: f.Operator, Values: f.Values})
	}
	plan.GroupByIDs = business.GroupByIDs
	// 行域来源(R8/§5.1 rowScope):涉及对象的行级策略,原始未截断、按对象排序。
	ids := make([]string, 0, len(involved))
	for id := range involved {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		model := material.Models[id]
		if model == nil || model.Policy == nil || model.Policy.AllowAll || len(model.Policy.Filters) == 0 {
			continue
		}
		plan.RowScope = append(plan.RowScope, SemanticPlanRowScope{ObjectID: id, Filters: model.Policy.Filters})
	}
	return plan
}

// recordQueryPlan best-effort persists the plan row; a failed write must never
// fail the query it describes.
func (e *Engine) recordQueryPlan(ctx context.Context, tenantID uint64, artifactID string, plan SemanticPlan, planID string) {
	// 落库 canonical 形态:与 planId 的哈希输入同源,等价请求的存储内容也归一。
	raw, err := json.Marshal(canonicalSemanticPlan(plan))
	if err != nil {
		return
	}
	now := time.Now().UTC()
	row := QueryPlan{TenantID: tenantID, PlanID: planID, CreatedAt: now, LastSeenAt: now,
		ArtifactID: artifactID, Plan: types.JSON(raw)}
	if err := e.repo.UpsertQueryPlan(ctx, row); err != nil {
		logger.Warnf(ctx, "[ontology] query plan persist planId=%s failed: %v", planID, err)
	}
}

// ---- GC(与画像/基线同款模块内 worker 惯例;asynq 任务名留档 ontology:plan:gc) ----

// StartRetentionWorker is the daily retention sweep (P1 §5.1 + 工程债①):
// query plans by last_seen TTL, terminal action runs by created_at TTL. Both
// TTLs are hours-configurable; defaults keep 30 days.
func (e *Engine) StartRetentionWorker(ctx context.Context) {
	planTTL := time.Duration(envInt("ONTOLOGY_QUERY_PLAN_TTL_HOURS", 24*30)) * time.Hour
	runTTL := time.Duration(envInt("ONTOLOGY_ACTION_RUN_TTL_HOURS", 24*30)) * time.Hour
	// 遥测保留期(进化#2):question_log 含用户原文,不能无限留;默认 180 天,
	// 月度回收节奏下足够两轮对比,到期由同一把 GC 扫掉。
	questionTTL := time.Duration(envInt("ONTOLOGY_QUESTION_LOG_TTL_HOURS", 24*180)) * time.Hour
	go func() {
		ticker := time.NewTicker(24 * time.Hour)
		defer ticker.Stop()
		sweep := func() {
			if n, err := e.repo.DeleteExpiredQueryPlans(ctx, time.Now().Add(-planTTL)); err != nil {
				logger.Warnf(ctx, "[ontology] query plan gc failed: %v", err)
			} else if n > 0 {
				logger.Infof(ctx, "[ontology] query plan gc removed %d rows", n)
			}
			if n, err := e.repo.DeleteExpiredActionRuns(ctx, time.Now().Add(-runTTL)); err != nil {
				logger.Warnf(ctx, "[ontology] action run gc failed: %v", err)
			} else if n > 0 {
				logger.Infof(ctx, "[ontology] action run gc removed %d terminal rows", n)
			}
			if n, err := e.repo.DeleteExpiredQuestionLogs(ctx, time.Now().Add(-questionTTL)); err != nil {
				logger.Warnf(ctx, "[ontology] question log gc failed: %v", err)
			} else if n > 0 {
				logger.Infof(ctx, "[ontology] question log gc removed %d rows", n)
			}
		}
		// 启动即清一次:演示/试点环境的存量脏数据不等 24h。
		sweep()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				sweep()
			}
		}
	}()
}

// ---- 存取 ----

func (r *Repository) UpsertQueryPlan(ctx context.Context, row QueryPlan) error {
	return r.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "tenant_id"}, {Name: "plan_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"last_seen_at", "artifact_id"}),
	}).Create(&row).Error
}

func (r *Repository) GetQueryPlan(ctx context.Context, tenantID uint64, planID string) (*QueryPlan, error) {
	var row QueryPlan
	if err := r.db.WithContext(ctx).
		Where("tenant_id = ? AND plan_id = ?", tenantID, planID).
		First(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &row, nil
}

func (r *Repository) DeleteExpiredQueryPlans(ctx context.Context, cutoff time.Time) (int64, error) {
	res := r.db.WithContext(ctx).
		Where("last_seen_at < ?", cutoff).
		Delete(&QueryPlan{})
	return res.RowsAffected, res.Error
}

// ---- 三层解释(§5.1:声明口径 → 物理 member → 行域来源) ----

// explainQueryPlan resolves the stored plan against the CURRENT published view,
// best-effort: a plan always explains by its own declaration; the physical layer
// degrades to "不再包含" when the current view moved on. It never fails the
// endpoint — explanation is a read-side convenience, not a gate.
func (e *Engine) explainQueryPlan(ctx context.Context, tenantID uint64, row *QueryPlan) gin.H {
	var plan SemanticPlan
	_ = json.Unmarshal(row.Plan, &plan)

	declaration := gin.H{
		"kind":           plan.Kind,
		"objectId":       plan.ObjectID,
		"measures":       plan.Measures,
		"filters":        plan.Filters,
		"groupByIds":     plan.GroupByIDs,
		"objectWhere":    plan.ObjectWhere,
		"modelVersionId": plan.ModelVersionID,
	}
	out := gin.H{"declaration": declaration}

	view, err := e.LoadPublishedReadView(ctx, tenantID, "")
	if err != nil || view == nil || view.state == nil {
		out["physical"] = gin.H{"note": "当前发布版本不可用，仅提供声明层解释"}
		return out
	}
	objectName := view.objectName(plan.ObjectID)
	spec := cubeSpecOf(view, plan.ObjectID)
	metricName := map[string]string{}
	for _, m := range view.state.Metrics {
		metricName[m.ID] = m.Name
	}
	// 第二层:声明元素在当前发布版本中的物理落点(列/度量是否仍在)。
	measures := make([]gin.H, 0, len(plan.Measures))
	for _, m := range plan.Measures {
		entry := gin.H{"id": m.ID, "name": metricName[m.ID], "aggregation": m.Aggregation}
		if spec == nil {
			entry["published"] = false
		} else {
			found := false
			for _, sm := range spec.Metrics {
				if sm.ID == m.ID {
					found = true
					if attr, ok := specAttrOf(spec, m.AttributeID); ok {
						entry["column"] = attr.Column
					}
					entry["filters"] = sm.Filters
				}
			}
			entry["published"] = found
		}
		measures = append(measures, entry)
	}
	out["physical"] = gin.H{
		"object":   gin.H{"id": plan.ObjectID, "name": objectName, "published": spec != nil},
		"measures": measures,
	}
	// 第三层:行域来源 = 对象 where(声明)+ 该调用者的行级策略(计划落档时的事实)。
	rowScope := gin.H{"objectWhere": plan.ObjectWhere, "policies": plan.RowScope}
	if spec != nil {
		current := spec.Where
		rowScope["objectWhereCurrent"] = current
	}
	out["rowScope"] = rowScope
	return out
}

func cubeSpecOf(view *PublishedReadView, objectID string) *cubemodel.ObjectSpec {
	if view == nil || view.state == nil || view.state.Cube == nil {
		return nil
	}
	for i := range view.state.Cube.Spec.Objects {
		if view.state.Cube.Spec.Objects[i].ID == objectID {
			return &view.state.Cube.Spec.Objects[i]
		}
	}
	return nil
}

func specAttrOf(spec *cubemodel.ObjectSpec, attributeID string) (cubemodel.AttributeSpec, bool) {
	for _, a := range spec.Attributes {
		if a.ID == attributeID {
			return a, true
		}
	}
	return cubemodel.AttributeSpec{}, false
}

// ---- 行动运行保留(工程债①:演示前脏数据) ----

// DeleteExpiredActionRuns sweeps TERMINAL action runs older than the cutoff.
// Non-terminal runs (pending/approved/executing) are never swept by age alone:
// an un-approved or in-flight action record is a governance fact, not garbage.
func (r *Repository) DeleteExpiredActionRuns(ctx context.Context, cutoff time.Time) (int64, error) {
	res := r.db.WithContext(ctx).
		Where("created_at < ? AND status IN ?", cutoff, []string{RunRejected, RunSuccess, RunFailed, RunUnknown}).
		Delete(&ActionRun{})
	return res.RowsAffected, res.Error
}

// DeleteExpiredQuestionLogs sweeps telemetry rows past the retention TTL.
// question_log carries raw user text — retention is a privacy obligation,
// not just storage hygiene (进化#2).
func (r *Repository) DeleteExpiredQuestionLogs(ctx context.Context, cutoff time.Time) (int64, error) {
	res := r.db.WithContext(ctx).Where("created_at < ?", cutoff).Delete(&QuestionLog{})
	return res.RowsAffected, res.Error
}
