package ontology

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/cubemodel"
	"github.com/Tencent/WeKnora/internal/semantic/cubeclient"
)

// CubeBusinessQuery is a closed business-level query: every reference is a
// publication-stable ID, never a Cube identifier, SQL expression or physical name.
type CubeBusinessQuery struct {
	Kind          string                  `json:"kind"`
	ObjectID      string                  `json:"objectId"`
	AttributeIDs  []string                `json:"attributeIds,omitempty"`
	MetricIDs     []string                `json:"metricIds,omitempty"`
	Filters       []CubeQueryFilter       `json:"filters,omitempty"`
	Order         []CubeQueryOrder        `json:"order,omitempty"`
	GroupByIDs    []string                `json:"groupByIds,omitempty"`
	TimeDimension *CubeQueryTimeDimension `json:"timeDimension,omitempty"`
	RelationIDs   []string                `json:"relationIds,omitempty"`
	Limit         int                     `json:"limit,omitempty"`
	Offset        int                     `json:"offset,omitempty"`
}
type CubeQueryFilter struct {
	AttributeID string   `json:"attributeId"`
	Operator    string   `json:"operator"`
	Values      []string `json:"values,omitempty"`
}
type CubeQueryOrder struct {
	MemberID  string `json:"memberId"`
	Direction string `json:"direction"`
}
type CubeQueryTimeDimension struct {
	AttributeID string   `json:"attributeId"`
	DateRange   []string `json:"dateRange,omitempty"`
	Granularity string   `json:"granularity,omitempty"`
}

// CubeQueryMetadata describes only the returned page, not a full-source count.
// Partial/unknown coverage must never be interpreted as source completeness.
// JSON 键名避免 "truncated" 这类歧义词:它表示"按行数上限还有更多行",
// 不是"数据被截断/损坏"——模型曾把 truncated:true 误读为后者。
type CubeQueryMetadata struct {
	Executor       string    `json:"executor"`
	ArtifactID     string    `json:"artifactId"`
	ModelVersionID string    `json:"modelVersionId"`
	Coverage       string    `json:"row_coverage"`
	ReturnedRows   int       `json:"returnedRows"`
	Truncated      bool      `json:"more_rows_available"`
	ObservedAt     time.Time `json:"observedAt"`
	// RowScope is present when a row-level policy narrowed the result; on an
	// empty result it explains that the empty page may be scope, not absence.
	RowScope *CubeRowScopeInfo `json:"rowScope,omitempty"`
	// Aggregation is present on aggregate queries (P0-G5 无静默零): it
	// distinguishes "0 是事实" (zero_value, matched=true) from "0 是没匹配上"
	// (no_rows / all_out_of_scope, matched=false) so a zero can never silently
	// masquerade as a business fact.
	Aggregation *AggregationMatchInfo `json:"aggregation,omitempty"`
	// PlanID identifies the declaration-layer plan (P1 §5.1): canonical hash of
	// the semantic plan — same query on the same model version always yields the
	// same id (B1), a republish does not change it (B2). Fetchable via
	// GET /ontology/plans/:planId for the three-layer explanation.
	PlanID string `json:"planId,omitempty"`
}

// AggregationMatchInfo carries the silent-zero verdict of one aggregate.
type AggregationMatchInfo struct {
	Matched bool   `json:"matched"`
	Reason  string `json:"reason"` // no_rows | all_out_of_scope | zero_value
}

type cubeQueryPlan struct {
	query cubeclient.GovernedQuery
	// business 上下文(business kind/object):无静默零判定需要知道这是聚合还是明细。
	businessKind   string
	businessObject string
	columns        []string
	outputs        map[string]string
	fields         []QueryField
	involved       map[string]bool
	// masked maps an output column (attribute ID) to its live mask; every
	// returned cell in that column is rendered with maskValue.
	masked map[string]string
}
type cubeQueryMember struct {
	objectID string
	member   string
	metric   *cubemodel.MetricSpec
	attr     *cubemodel.AttributeSpec
}

func cubeMappedObject(view *PublishedReadView, objectID string) bool {
	if view == nil || view.state == nil || view.state.Cube == nil {
		return false
	}
	for _, m := range view.state.Cube.Mappings {
		if m.ObjectID == objectID {
			return true
		}
	}
	return false
}

func cubeMetricMapped(view *PublishedReadView, objectID, metricID string) bool {
	if view == nil || view.state == nil || view.state.Cube == nil {
		return false
	}
	for _, o := range view.state.Cube.Spec.Objects {
		if o.ID != objectID {
			continue
		}
		for _, m := range o.Metrics {
			if m.ID == metricID {
				return true
			}
		}
	}
	return false
}

// QueryCubePublishedView executes only the pinned publication and rechecks all
// live authority after the load. Neither upstream error strings nor raw members
// or physical provenance are returned to the caller.
func (e *Engine) QueryCubePublishedView(ctx context.Context, tenantID uint64, userID string, view *PublishedReadView, business CubeBusinessQuery, scope []string) (*QueryResult, error) {
	return e.executeCubeBusinessQuery(ctx, tenantID, userID, view, business, scope, nil)
}

func (e *Engine) executeCubeBusinessQuery(ctx context.Context, tenantID uint64, userID string, view *PublishedReadView, business CubeBusinessQuery, scope []string, legacyOutputs map[string]string) (*QueryResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	allowed, err := e.cubeQueryDomains(ctx, tenantID, userID, view, scope)
	if err != nil {
		return nil, err
	}
	if !cubeMappedObject(view, business.ObjectID) {
		// Name the object and the fix. This used to be "Object has no published
		// Cube mapping", an English fragment an agent could only retry: the
		// device-maintenance run answered it by paging 50 rows instead of
		// telling the user which object needs a mapping.
		readVia := view.objectReadVia(business.ObjectID)
		if readVia == ReadViaFile {
			// Suggesting kg_query_sql here would be wrong: a file connection is
			// the one kind with no governed row read, so the same failed call
			// would just happen one tool later.
			return nil, problem(&QueryProblem{
				Class: ProblemChannel, Code: "file_no_row_read",
				Message:  fmt.Sprintf("对象「%s」绑定的是文件连接，没有受治理的行读取通道：kg_query 与 kg_query_sql 都无法读取其实例数据。请告知用户该对象需改为数据库/API/知识库连接并重新发布", view.objectName(business.ObjectID)),
				Field:    view.objectName(business.ObjectID),
				Terminal: true,
			})
		}
		if business.Kind == "aggregate" && (readVia == ReadViaAPI || readVia == ReadViaKB || readVia == ReadViaDuckDB) {
			return nil, problem(&QueryProblem{
				Class: ProblemChannel, Code: "channel_no_aggregate",
				Message: fmt.Sprintf("对象「%s」的读取通道是 %s，没有 Cube 映射：kg_query_sql 可以读取受治理样本，但该通道不支持 count/聚合。请告知用户无法给出精确计数", view.objectName(business.ObjectID), readVia),
				Field:   view.objectName(business.ObjectID),
			})
		}
		return nil, problem(&QueryProblem{
			Class: ProblemChannel, Code: "no_cube_mapping",
			Message: fmt.Sprintf("对象「%s」在当前发布版本中没有可用的 Cube 映射(readVia=%s)，无法按业务 ID 查询：请先在业务建模中为该对象配置 Cube 映射并重新发布，或改用 kg_query_sql 直接读取已绑定的物理列", view.objectName(business.ObjectID), readVia),
			Field:   view.objectName(business.ObjectID),
		})
	}
	if business.Kind == "aggregate" {
		for _, metricID := range business.MetricIDs {
			if cubeMetricMapped(view, business.ObjectID, metricID) {
				continue
			}
			for _, metric := range view.state.Metrics {
				if metric.ID != metricID || !strings.Contains(strings.ToLower(metric.Expr), " where ") {
					continue
				}
				return nil, problem(&QueryProblem{
					Class: ProblemMapping, Code: "conditional_metric_unsupported",
					Message: fmt.Sprintf("指标「%s」是条件指标（%s），当前 Cube measure 不支持 where 过滤：请改用 kg_query_sql 的 count=true 加 filters（仅支持常量等值过滤）；列与列比较的条件当前不可执行", metric.Name, metric.Expr),
					Field:   metric.Name,
				})
			}
		}
	}
	if attr, blocked := unmaskedPIIAttribute(view.attributes[business.ObjectID]); blocked {
		return nil, problem(&QueryProblem{
			Class: ProblemMapping, Code: "unmasked_pii",
			Message:  fmt.Sprintf("对象「%s」包含未脱敏敏感属性「%s」：请先在治理页设置掩码/哈希并重新发布后再查询；受治理问数不会返回明文敏感值", view.objectName(business.ObjectID), attr.Name),
			Field:    attr.Name,
			Terminal: true,
		})
	}
	before, err := e.cubeMaterialFor(ctx, tenantID, userID, view)
	if err != nil {
		return nil, err
	}
	plan, err := buildCubeQuery(view, before, business, allowed)
	if err != nil {
		return nil, err
	}
	involvedObjectIDs := make([]string, 0, len(plan.involved))
	for objectID := range plan.involved {
		involvedObjectIDs = append(involvedObjectIDs, objectID)
	}
	sort.Strings(involvedObjectIDs)
	if err := e.guardPublishedStructureDrift(ctx, tenantID, view, involvedObjectIDs); err != nil {
		return nil, err
	}
	if e.cube.loader == nil {
		return nil, problem(&QueryProblem{
			Class: ProblemUpstream, Code: "execution_unconfigured",
			Message:  "Cube governed execution is unavailable",
			Remedy:   []string{"请检查部署中的 Cube 配置；持续失败时向平台管理员反馈"},
			Terminal: true,
		})
	}
	sec := cubeclient.SecurityContext{Sub: userID, TenantID: tenantID, Groups: []string{"ontology_reader"}, ModelVersionID: view.versionID, ArtifactID: before.Artifact.ID, PolicyRevision: before.PolicyRevision, BindingRevision: before.BindingRevision, EffectiveHash: before.EffectiveHash}
	start := time.Now()
	loaded, loadErr := e.cube.loader.GovernedLoad(cubeclient.WithSecurityContext(ctx, sec), plan.query)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// A different surviving domain must never stand in for a deleted/revoked one.
	current, err := e.cubeQueryDomains(ctx, tenantID, userID, view, scope)
	if err != nil {
		return nil, err
	}
	for id := range plan.involved {
		if !current[view.objects[id].DomainID] {
			return nil, forbidden("Cube query authority changed; result discarded")
		}
	}
	after, err := e.cubeMaterialFor(ctx, tenantID, userID, view)
	if err != nil {
		return nil, err
	}
	if before.PolicyRevision != after.PolicyRevision || before.BindingRevision != after.BindingRevision || before.EffectiveHash != after.EffectiveHash || before.Artifact.ID != after.Artifact.ID {
		return nil, forbidden("Cube query authority changed; result discarded")
	}
	if _, err = buildCubeQuery(view, after, business, current); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if loadErr != nil {
		// Never echo the upstream error: a source driver failure can carry
		// credentials or physical table names, and a substituted GovernedCubeLoader
		// is not bound by the client's fixed wording. Classify instead, so the
		// caller can still tell a datasource fault from its own request shape —
		// the old flat "Cube governed query failed" read as a platform defect and
		// pushed a model into paging detail rows to recompute.
		reason, remedy := cubeLoadFailure(loadErr)
		return nil, problem(&QueryProblem{
			Class: ProblemUpstream, Code: "cube_load_failed",
			Message: fmt.Sprintf("Cube 执行受治理查询失败（%s）：%s；不要改用翻页或明细行自行汇总", reason, remedy),
		})
	}
	if loaded == nil || len(loaded.Data) > plan.query.Limit {
		return nil, problem(&QueryProblem{
			Class: ProblemUpstream, Code: "invalid_result",
			Message:  "Cube returned an invalid result",
			Remedy:   []string{"请重试一次；持续失败时向平台管理员反馈"},
			Terminal: true,
		})
	}
	encoded, err := json.Marshal(loaded)
	if err != nil || len(encoded) > cubeclient.GovernedMaxResponseBytes {
		return nil, problem(&QueryProblem{
			Class: ProblemUpstream, Code: "result_over_budget",
			Message:  "Cube result exceeds response budget",
			Remedy:   []string{"请减少输出列、收窄筛选或降低 limit 后重试"},
			Terminal: false,
		})
	}
	columns := append([]string{}, plan.columns...)
	if legacyOutputs != nil {
		for i, id := range columns {
			columns[i] = legacyOutputs[id]
		}
	}
	rows := make([]map[string]any, 0, len(loaded.Data))
	for _, raw := range loaded.Data {
		if raw == nil {
			return nil, invalidInput("Cube returned an invalid result")
		}
		row := make(map[string]any, len(columns))
		for key, id := range plan.outputs {
			value, exists := raw[key]
			if !exists {
				continue
			}
			normalized, ok := cubeCellValue(value)
			if !ok {
				return nil, invalidInput("Cube returned an invalid cell")
			}
			value = normalized
			if mask := plan.masked[id]; mask != "" && value != nil {
				if s, ok := value.(string); ok {
					value = maskValue(mask, s)
				} else {
					value = maskValue(mask, fmt.Sprint(value))
				}
			}
			if legacyOutputs != nil {
				id = legacyOutputs[id]
			}
			row[id] = value
		}
		rows = append(rows, row)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	truncated := len(rows) >= plan.query.Limit
	coverage := "unknown"
	if truncated || plan.query.Offset > 0 {
		coverage = "partial"
	}
	meta := &CubeQueryMetadata{Executor: "cube", ArtifactID: before.Artifact.ID, ModelVersionID: view.versionID, Coverage: coverage, ReturnedRows: len(rows), Truncated: truncated, ObservedAt: time.Now().UTC()}
	// P1 §5.1:声明层计划。执行成功才落档;pre/post material 相等已在上文强制,
	// 用 before 计算与执行所见一致。
	semanticPlan := buildSemanticPlan(view, business, before, plan.involved)
	if planID, planErr := SemanticPlanID(semanticPlan); planErr == nil {
		meta.PlanID = planID
		e.recordQueryPlan(ctx, tenantID, before.Artifact.ID, semanticPlan, planID)
	}
	if plan.businessKind == "aggregate" && len(plan.query.Measures) > 0 {
		measureIDs := map[string]bool{}
		for _, member := range plan.query.Measures {
			if id, ok := plan.outputs[member]; ok {
				if legacyOutputs != nil {
					if mapped, mappedOK := legacyOutputs[id]; mappedOK {
						id = mapped
					}
				}
				measureIDs[id] = true
			}
		}
		meta.Aggregation = aggregationMatchInfo(measureIDs, rows)
	}
	if rowScope := cubeRowScopeInfo(before, plan.involved); rowScope.Applied {
		// An empty result under a row-level policy must not read as "no such
		// data": the model would otherwise retry with different words. Name the
		// caller's own visible scope (safe: it is the policy applied FOR them).
		if len(rows) == 0 {
			rowScope.Note = "返回 0 行可能因行级范围过滤而非数据不存在：当前可见范围见 visibleScope；如需更大范围请向域管理员申请授权"
		}
		meta.RowScope = rowScope
	}
	return &QueryResult{Columns: columns, Rows: rows, Fields: plan.fields, Source: "cube", Elapsed: time.Since(start).String(), Metadata: meta}, nil
}

// aggregationMatchInfo implements P0-G5 无静默零 for aggregate queries.
// SQL 语义即判定:rows==0(分组聚合无组)或全局聚合返回唯一 NULL 测度 →
// 口径内未命中任何业务行(matched=false);单行全 0 测度 → zero_value
// (0 是事实,如 +100/-100 求和)。Gated by ONTOLOGY_SEM_NO_SILENT_ZERO.
func aggregationMatchInfo(measureIDs map[string]bool, rows []map[string]any) *AggregationMatchInfo {
	if !envBool("ONTOLOGY_SEM_NO_SILENT_ZERO", false) {
		return nil
	}
	if len(rows) == 0 {
		return &AggregationMatchInfo{Matched: false, Reason: "no_rows"}
	}
	if len(rows) != 1 {
		// 分组聚合的每一行是一个组:零值组是事实,不判静默零。
		return nil
	}
	sawMeasure, allZero, allNull := false, true, true
	for id, value := range rows[0] {
		if !measureIDs[id] {
			continue
		}
		switch n := value.(type) {
		case float64:
			sawMeasure = true
			if n != 0 {
				allZero = false
			}
			allNull = false
		case int64:
			sawMeasure = true
			if n != 0 {
				allZero = false
			}
			allNull = false
		case int:
			sawMeasure = true
			if n != 0 {
				allZero = false
			}
			allNull = false
		case nil:
			// SUM over empty input = NULL:口径内未命中;测度单元格存在。
			sawMeasure = true
		default:
			sawMeasure = true
			allZero = false
			allNull = false
		}
	}
	if !sawMeasure {
		return nil
	}
	if allNull {
		return &AggregationMatchInfo{Matched: false, Reason: "no_rows"}
	}
	if allZero {
		return &AggregationMatchInfo{Matched: true, Reason: "zero_value"}
	}
	return nil
}

// profileHintsOutOfScope reports whether fresh profiles show the object's row
// domain matched nothing (hit_rows==0 on a sampled column) — the strongest
// available hint that zeros mean "nothing in scope", not "zero is the fact".
func (e *Engine) profileHintsOutOfScope(ctx context.Context, tenantID uint64, objectID string) bool {
	cfg := loadSemanticProfileConfig()
	profiles, err := e.repo.FreshProfiles(ctx, tenantID, cfg.MaxAge)
	if err != nil {
		return false
	}
	for _, profile := range profiles[objectID] {
		if profile.SampleRows > 0 && profile.HitRows == 0 {
			return true
		}
	}
	return false
}

// CubeRowScopeInfo tells the caller which row-level policy narrowed the result.
// Values are the caller's own scope, applied FOR this caller — naming them
// leaks nothing about other scopes' data.
type CubeRowScopeInfo struct {
	Applied bool `json:"applied"`
	// VisibleScope renders the applied equals-style filters, e.g.
	// "客户组织 equals orgA". Capped to keep the payload bounded.
	VisibleScope []string `json:"visibleScope,omitempty"`
	// Note is set on an empty result, so "0 rows" is not mistaken for
	// "the data does not exist".
	Note string `json:"note,omitempty"`
}

// cubeRowScopeInfo summarizes the row-level policies of the involved objects.
func cubeRowScopeInfo(material *cubeMaterial, involved map[string]bool) *CubeRowScopeInfo {
	info := &CubeRowScopeInfo{}
	ids := make([]string, 0, len(involved))
	for id := range involved {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		model := material.Models[id]
		if model == nil || model.Policy == nil || model.Policy.AllowAll {
			continue
		}
		for _, f := range model.Policy.Filters {
			name := f.AttributeID
			if a, ok := model.Attributes[f.AttributeID]; ok && a.Name != "" {
				name = a.Name
			}
			values := f.Values
			if len(values) > 5 {
				values = append(append([]string{}, values[:5]...), "…")
			}
			if len(info.VisibleScope) < 8 {
				info.VisibleScope = append(info.VisibleScope, fmt.Sprintf("%s %s %s", name, f.Operator, strings.Join(values, "|")))
			}
			info.Applied = true
		}
	}
	return info
}

// cubeCellValue accepts the scalar shapes Cube returns and renders a JSON
// document cell as its JSON text.
//
// A MySQL JSON column comes back from Cube as a decoded object/array, not a
// string. Rejecting it made a detail query over any object with a JSON column
// fail as "Cube returned an invalid cell", which reads like an upstream fault
// and hides which column is at issue. The column is a string attribute in the
// ontology, so its JSON text is the value the caller asked for; the row's other
// cells are unaffected. The whole response is already capped by
// GovernedMaxResponseBytes, so stringifying cannot bypass the size budget.
func cubeCellValue(value any) (any, bool) {
	switch typed := value.(type) {
	case nil, string, bool, json.Number, float64, float32, int, int64, int32, uint, uint64:
		return value, true
	case map[string]any, []any:
		encoded, err := json.Marshal(typed)
		if err != nil {
			return nil, false
		}
		return string(encoded), true
	default:
		return nil, false
	}
}

func (e *Engine) cubeQueryDomains(ctx context.Context, tenantID uint64, userID string, view *PublishedReadView, scope []string) (map[string]bool, error) {
	ids, err := e.PublishedDomainScope(ctx, tenantID, userID, view, scope)
	if err != nil {
		return nil, err
	}
	allowed := map[string]bool{}
	for _, id := range ids {
		allowed[id] = true
	}
	return allowed, nil
}

// cubeQueryShapeError names the field-level reason a request is malformed, and
// says what the correct call looks like. Only request-intrinsic problems are
// described here: what the caller lacks grants or mappings for is decided later
// and must stay indistinguishable from "does not exist".
//
// This exists because the model in a real run sent kind="aggregate" with both
// attributeIds and metricIds (it reused the detail shape), got back
// "Invalid or unauthorized Cube business query", concluded the aggregate path
// was broken, and fell back to paging detail rows and doing arithmetic in the
// answer. That is exactly the ungoverned re-processing the tool text forbids,
// and it happened because the error could not be acted on.
func cubeQueryShapeError(b CubeBusinessQuery) error {
	shape := func(code, message string) error {
		return problem(&QueryProblem{Class: ProblemShape, Code: code, Message: message})
	}
	if b.Kind != "detail" && b.Kind != "aggregate" {
		return shape("invalid_kind", fmt.Sprintf("kind 必须为 detail 或 aggregate，收到 %q", b.Kind))
	}
	if b.Limit < 0 || b.Offset < 0 || b.Offset > cubeclient.GovernedMaxOffset {
		return shape("invalid_paging", fmt.Sprintf("limit 必须 >= 0，offset 必须介于 0 和 %d 之间", cubeclient.GovernedMaxOffset))
	}
	if len(b.RelationIDs) > 32 || len(b.Filters) > 32 || len(b.Order) > 32 || len(b.AttributeIDs)+len(b.GroupByIDs)+len(b.MetricIDs) > 32 {
		return shape("budget_exceeded", "relationIds/filters/order 各最多 32 项，attributeIds+groupByIds+metricIds 合计最多 32 项")
	}
	if b.Kind == "detail" {
		if len(b.MetricIDs) > 0 {
			return shape("detail_with_metrics", "detail 查询不接受 metricIds：detail 返回明细行，聚合口径请改用 kind=aggregate 并只传 metricIds")
		}
		if len(b.GroupByIDs) > 0 {
			return shape("detail_with_groupby", "detail 查询不接受 groupByIds：按维度分组请改用 kind=aggregate 并设置 groupByIds")
		}
		if len(b.AttributeIDs) == 0 {
			return shape("detail_missing_attributes", "detail 查询缺少 attributeIds：请至少选择一个已发布属性ID")
		}
		if b.TimeDimension != nil && b.TimeDimension.Granularity != "" {
			return shape("detail_time_granularity", "detail 查询不接受 timeDimension.granularity：时间粒度请改用 kind=aggregate，detail 只接受 timeDimension.dateRange")
		}
		return nil
	}
	// aggregate
	if len(b.AttributeIDs) > 0 {
		return shape("aggregate_with_attributes", fmt.Sprintf("aggregate 查询不接受 attributeIds（收到 %d 个）：聚合口径只传 metricIds；需要按某属性分组请把它放进 groupByIds，需要看明细行请改用 kind=detail", len(b.AttributeIDs)))
	}
	if len(b.MetricIDs) == 0 {
		return shape("aggregate_missing_metrics", "aggregate 查询缺少 metricIds：请从 kg_catalog 的对象指标中选至少一个已发布 metric_id")
	}
	return nil
}

// cubeLoadFailure classifies a governed-load failure into a fixed cause and a
// next step. It deliberately does not pass the upstream text through: a real
// source driver error can contain credentials or physical table names, and an
// injected loader may return anything at all.
func cubeLoadFailure(err error) (reason, remedy string) {
	if err == nil {
		return "未知错误", "请重试"
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return "查询超时或被取消", "请缩小时间范围后重试"
	}
	msg := strings.ToLower(err.Error())
	switch {
	case strings.Contains(msg, "not configured"):
		return "Cube 受治理执行未配置", "请检查部署中的 Cube 地址与密钥配置"
	case strings.Contains(msg, "http 401"), strings.Contains(msg, "http 403"):
		return "Cube 拒绝认证或授权（HTTP 401/403）", "请检查 Cube 密钥与发布物的准入配置"
	case strings.Contains(msg, "http 408"), strings.Contains(msg, "http 429"):
		return "Cube 暂时过载或限流（HTTP 408/429）", "请稍后重试"
	case strings.Contains(msg, "http 5"):
		return "Cube 服务端错误（HTTP 5xx）", "请稍后重试，持续失败时检查 Cube 服务与源库连通性"
	case strings.Contains(msg, "http "):
		return "Cube 拒绝了该查询（上游返回非 2xx）", "请先确认该查询本身合法，再检查 Cube 服务状态"
	case strings.Contains(msg, "exceeds row limit"):
		return "结果行数超过受治理上限", "请收窄筛选或改用聚合口径"
	case strings.Contains(msg, "size limit"):
		return "结果体积超过受治理上限", "请收窄筛选或改用聚合口径"
	case strings.Contains(msg, "pending"):
		return "Cube 仍在执行，未在轮询窗口内完成", "请缩小查询范围后重试"
	case strings.Contains(msg, "response"):
		return "Cube 返回的响应无法解析", "请检查该对象映射的列类型与源库返回格式"
	case strings.Contains(msg, "query failed"), strings.Contains(msg, "request failed"),
		strings.Contains(msg, "unknown column"), strings.Contains(msg, "doesn't exist"),
		strings.Contains(msg, "does not exist"), strings.Contains(msg, "no such"),
		strings.Contains(msg, "permission denied"), strings.Contains(msg, "access denied"),
		strings.Contains(msg, "syntax"):
		return "Cube 执行 SQL 失败（多为源库侧的列/表不存在、语法或权限问题）", "请核对映射列在源库中仍然存在且账号有读权限，或重新校验并发布该映射"
	default:
		return "Cube 调用失败", "请检查该对象的 Cube 映射与源库可用性"
	}
}

// cubeJoinPathError explains that the selected IDs live on several objects but
// the request did not authorize a path between them. The join graph rejects for
// many reasons (missing edge, ambiguous alternate route, ungranted endpoint), so
// this only speaks up in the common, caller-correctable case: every selected
// member is on a published object this caller may read, more than one object is
// involved, and relationIds is empty. Everything else keeps the opaque refusal.
func cubeJoinPathError(view *PublishedReadView, material *cubeMaterial, b CubeBusinessQuery, allowed map[string]bool) error {
	opaque := func() error {
		return problem(&QueryProblem{
			Class: ProblemAuthorization, Code: "object_not_readable",
			Message:  cubeOpaqueRefusal,
			Remedy:   []string{"用 kg_catalog 确认当前身份可读的对象与字段", "如确需该对象，向域管理员申请读取策略"},
			Terminal: true,
		})
	}
	if len(b.RelationIDs) > 0 || view == nil || material == nil {
		return opaque()
	}
	objects := map[string]bool{b.ObjectID: true}
	for _, id := range append(append([]string{}, b.AttributeIDs...), b.GroupByIDs...) {
		objects[memberObject(material, id)] = true
	}
	for _, f := range b.Filters {
		objects[memberObject(material, f.AttributeID)] = true
	}
	if b.TimeDimension != nil {
		objects[memberObject(material, b.TimeDimension.AttributeID)] = true
	}
	delete(objects, "")
	if len(objects) <= 1 {
		return opaque()
	}
	names := make([]string, 0, len(objects))
	for id := range objects {
		owner, exists := view.objects[id]
		// Naming an object the caller cannot read would turn this message into a
		// cross-domain existence oracle; fall back to the opaque refusal.
		if !exists || owner.Status != ObjectPublished || !allowed[owner.DomainID] {
			return opaque()
		}
		names = append(names, owner.Name)
	}
	sort.Strings(names)
	return problem(&QueryProblem{
		Class: ProblemShape, Code: "relation_path_required",
		Message: fmt.Sprintf("本次查询同时引用了 %s 的属性，但未提供 relationIds：跨对象取数必须显式声明已发布的连接路径，请先用 kg_catalog(domainId, includeRelations=true) 查该域的关系 ID 后放入 relationIds，或把查询拆成按对象分别查询", strings.Join(names, "、")),
		Remedy:  []string{"用 kg_catalog(domainId=…, includeRelations=true) 获取关系ID", "把关系ID放入 relationIds，或拆成按对象分别查询"},
	})
}

// cubeDuplicateMemberProblem rejects a publication whose Cube mapping declares
// the same business ID twice. The caller cannot fix this by reshaping the
// request; it is a mapping defect that an author must republish.
func cubeDuplicateMemberProblem() *QueryProblem {
	return &QueryProblem{
		Class: ProblemMapping, Code: "duplicate_member",
		Message:  "发布物的 Cube 映射存在重复成员定义，无法构建查询计划；请修正该对象的 Cube 映射并重新发布",
		Terminal: true,
	}
}

// cubeMemberName resolves the ontology name of a referenced member, for error
// text only. Empty when the member is not in the caller's readable material —
// in that case the problem must not name it.
func cubeMemberName(material *cubeMaterial, members map[string]cubeQueryMember, id string) string {
	m, ok := members[id]
	if !ok || material == nil {
		return ""
	}
	model := material.Models[m.objectID]
	if model == nil {
		return ""
	}
	if a, exists := model.Attributes[id]; exists {
		return a.Name
	}
	return ""
}

// cubeMemberProblem explains why a referenced member cannot be used, to the
// extent the caller already sees it. An ID outside the caller's material stays
// opaque (class invalid_member): "does not exist" and "not granted" are
// indistinguishable by design. A member the caller CAN see may be named — its
// own catalog entry (mask, usable flags) already discloses as much.
func cubeMemberProblem(view *PublishedReadView, material *cubeMaterial, members map[string]cubeQueryMember, allowed map[string]bool, id, usage string) *QueryProblem {
	// Unknown members keep the opaque refusal text — "does not exist", "wrong
	// object" and "not granted" must stay indistinguishable. The structured
	// class/code/remedy tell the model what to do without changing the text.
	unknown := &QueryProblem{
		Class: ProblemInvalidMember, Code: "member_unknown",
		Message: cubeOpaqueRefusal,
		Remedy:  []string{"用 kg_catalog(objectId=…) 获取当前身份可用的字段与指标ID", "确认该成员属于本次查询的对象或已声明的连接"},
	}
	m, ok := members[id]
	if !ok {
		return unknown
	}
	model := material.Models[m.objectID]
	if model == nil {
		// The member's object lost its read policy between material builds:
		// keep the opaque authorization refusal.
		return &QueryProblem{
			Class: ProblemAuthorization, Code: "object_not_readable",
			Message:  cubeOpaqueRefusal,
			Terminal: true,
		}
	}
	if m.metric != nil {
		return cubeMetricProblem(view, model, m.metric, usage)
	}
	a, exists := model.Attributes[id]
	if !exists {
		return unknown
	}
	// Mirrors the planner's attribute() checks; keep the order in sync.
	// 白名单先于脱敏:掩码但不在读取策略的字段,真实原因是 not_in_read_policy——
	// 若先报脱敏并声称"可作为明细输出列",模型会照文案重试明细输出再撞墙。
	if !cubeHasID(model.Policy.AttributeIDs, id) {
		return &QueryProblem{
			Class: ProblemNotInPolicy, Code: "not_in_read_policy",
			Message: fmt.Sprintf("字段「%s」不在当前身份的读取策略白名单内，不能%s；kg_catalog 中该字段 usable=false", a.Name, usage),
			Remedy:  []string{"用 kg_catalog 查看 usable=true 的字段", "如确需该字段，向域管理员申请扩展读取策略"},
			Field:   a.Name,
		}
	}
	if a.Mask != "" {
		return &QueryProblem{
			Class: ProblemMaskedField, Code: "masked_field_restricted",
			Message: fmt.Sprintf("字段「%s」已脱敏：可用于明细输出列（值以掩码返回）；不可用于%s（分组/筛选/排序/聚合/指标输入会泄露脱敏前的顺序或分布）", a.Name, usage),
			Remedy:  []string{"把它加入 attributeIds 作为明细列输出（掩码值）", "分组/筛选/排序/聚合改用其他未脱敏字段"},
			Field:   a.Name,
		}
	}
	if o, exists := view.objects[m.objectID]; !exists || o.Status != ObjectPublished || !allowed[o.DomainID] {
		return &QueryProblem{
			Class: ProblemAuthorization, Code: "object_not_readable",
			Message:  cubeOpaqueRefusal,
			Terminal: true,
		}
	}
	return &QueryProblem{
		Class: ProblemUpstream, Code: "member_unexpected",
		Message:  cubeOpaqueRefusal,
		Terminal: true,
	}
}

// cubeMetricProblem explains why a referenced metric cannot aggregate. Mirrors
// the planner's metric() rules — keep both in sync.
func cubeMetricProblem(view *PublishedReadView, model *cubeEffectiveModel, spec *cubemodel.MetricSpec, usage string) *QueryProblem {
	name := ""
	for _, m := range view.state.Metrics {
		if m.ID == spec.ID {
			name = m.Name
			break
		}
	}
	if name == "" {
		name = spec.ID
	}
	typeProblem := func(detail string) *QueryProblem {
		return &QueryProblem{
			Class: ProblemMapping, Code: "metric_type_unsupported",
			Message: fmt.Sprintf("指标「%s」无法聚合：%s；请修正该指标定义并重新发布，或改用其他指标", name, detail),
			Field:   name,
		}
	}
	if !cubeHasID(model.Policy.MetricIDs, spec.ID) {
		return &QueryProblem{
			Class: ProblemNotInPolicy, Code: "metric_not_in_policy",
			Message: fmt.Sprintf("指标「%s」不在当前身份的读取策略白名单内，不能%s；kg_catalog 中该指标 usable=false", name, usage),
			Remedy:  []string{"用 kg_catalog 查看 usable=true 的指标", "如确需该指标，向域管理员申请扩展读取策略"},
			Field:   name,
		}
	}
	switch spec.Type {
	case "count":
		if spec.AttributeID != "" {
			return typeProblem("count 指标不应绑定属性")
		}
	case "sum", "avg", "min", "max":
		input := ""
		usable := false
		for _, a := range model.Object.Attributes {
			if a.ID != spec.AttributeID {
				continue
			}
			ont, exists := model.Attributes[a.ID]
			usable = exists && ont.Mask == "" && cubeHasID(model.Policy.AttributeIDs, a.ID) && a.Type == "number"
			if exists && ont.Name != "" {
				// Only name the input when the caller can see it; an attribute
				// missing from the ontology must not be named.
				input = ont.Name
			} else if exists {
				input = a.ID
			}
		}
		if !usable {
			if input == "" {
				return typeProblem("其输入属性不可用（未发布或已不存在）")
			}
			return typeProblem(fmt.Sprintf("其输入属性「%s」不可用（不存在、已脱敏、不在读取策略内或类型不是 number）", input))
		}
	default:
		return typeProblem(fmt.Sprintf("不支持的指标类型 %q（仅支持 count/sum/avg/min/max）", spec.Type))
	}
	// Even count can reveal masked grain or require a masked join key.
	for _, pk := range model.Object.PrimaryKeyIDs {
		if a, ok := model.Attributes[pk]; !ok || a.Mask != "" || !cubeHasID(model.Policy.AttributeIDs, pk) {
			return &QueryProblem{
				Class: ProblemNotInPolicy, Code: "primary_key_not_readable",
				Message: fmt.Sprintf("指标「%s」依赖对象主键列，而主键列不可读（缺失、脱敏或不在读取策略内），无法执行聚合", name),
				Remedy:  []string{"请为该对象补齐可读主键并重新发布，或改用其他指标"},
				Field:   name,
			}
		}
	}
	if o, exists := view.objects[model.Object.ID]; !exists || o.Status != ObjectPublished {
		return &QueryProblem{
			Class: ProblemAuthorization, Code: "object_not_readable",
			Message:  cubeOpaqueRefusal,
			Terminal: true,
		}
	}
	return &QueryProblem{
		Class: ProblemUpstream, Code: "member_unexpected",
		Message:  cubeOpaqueRefusal,
		Terminal: true,
	}
}

// cubeMetricUsable reports whether the caller's own policy lets this metric
// aggregate, using the same rules the query planner enforces in buildCubeQuery's
// metric() closure (and its error explainer cubeMetricProblem). Keep all three
// in sync. reason is a catalog usableReason code, empty when usable.
func cubeMetricUsable(model *cubeEffectiveModel, metricID string) (bool, string) {
	if model == nil || model.Policy == nil {
		return false, "object_policy_missing"
	}
	if !cubeHasID(model.Policy.MetricIDs, metricID) {
		return false, "metric_not_in_policy"
	}
	var spec *cubemodel.MetricSpec
	for i := range model.Object.Metrics {
		if model.Object.Metrics[i].ID == metricID {
			spec = &model.Object.Metrics[i]
			break
		}
	}
	if spec == nil {
		return false, "metric_not_published"
	}
	switch spec.Type {
	case "count":
		if spec.AttributeID != "" {
			return false, "metric_type_unsupported"
		}
	case "sum", "avg", "min", "max":
		inputOK := false
		for _, a := range model.Object.Attributes {
			if a.ID != spec.AttributeID {
				continue
			}
			ont, exists := model.Attributes[a.ID]
			inputOK = exists && ont.Mask == "" && cubeHasID(model.Policy.AttributeIDs, a.ID) && a.Type == "number"
		}
		if !inputOK {
			return false, "metric_input_unusable"
		}
	default:
		return false, "metric_type_unsupported"
	}
	// Even count can reveal masked grain or require a masked join key.
	for _, pk := range model.Object.PrimaryKeyIDs {
		if a, ok := model.Attributes[pk]; !ok || a.Mask != "" || !cubeHasID(model.Policy.AttributeIDs, pk) {
			return false, "primary_key_not_readable"
		}
	}
	return true, ""
}

// memberObject reports which object an artifact member ID belongs to, or "".
func memberObject(material *cubeMaterial, id string) string {
	if material == nil || id == "" {
		return ""
	}
	for objectID, model := range material.Models {
		if model == nil {
			continue
		}
		for _, entry := range model.Mapping.Dimensions {
			if entry.ID == id {
				return objectID
			}
		}
		for _, entry := range model.Mapping.Measures {
			if entry.ID == id {
				return objectID
			}
		}
	}
	return ""
}

// cubeOpaqueRefusal is the single authorization-refusal message. It is
// deliberately identical for "does not exist", "not published", "not granted"
// and "wrong object", so a caller cannot probe which IDs it lacks. The typed
// QueryProblem around it adds class/code/remedy without changing the text.
const cubeOpaqueRefusal = "Invalid or unauthorized Cube business query"

func buildCubeQuery(view *PublishedReadView, material *cubeMaterial, b CubeBusinessQuery, allowed map[string]bool) (*cubeQueryPlan, error) {
	// Opaque authorization refusal: identical for "does not exist", "not
	// published" and "no grants", so a caller cannot probe which IDs it lacks.
	// Class and terminal only tell the model to stop reshaping the request and
	// explain the boundary instead of trial-and-error.
	fail := func() (*cubeQueryPlan, error) {
		return nil, problem(&QueryProblem{
			Class: ProblemAuthorization, Code: "object_not_readable",
			Message:  cubeOpaqueRefusal,
			Remedy:   []string{"用 kg_catalog 确认当前身份可读的对象与字段", "如确需该对象，向域管理员申请读取策略"},
			Terminal: true,
		})
	}
	// A request that is malformed on its own terms (shape, mutually exclusive
	// fields, over-budget lists) gets a specific message naming what to change.
	// Authorization failures below stay on the single opaque `fail` path so a
	// caller cannot probe which IDs it lacks grants on.
	if err := cubeQueryShapeError(b); err != nil {
		return nil, err
	}
	if material == nil || material.Artifact == nil {
		return nil, problem(&QueryProblem{
			Class: ProblemUpstream, Code: "material_unavailable",
			Message:  "Cube 查询素材不可用（发布物或读取策略加载失败），无法执行本次查询",
			Remedy:   []string{"请稍后重试；持续失败时向平台管理员反馈"},
			Terminal: true,
		})
	}
	limit := b.Limit
	if limit == 0 || limit > 100 {
		limit = 100
	}
	plan := &cubeQueryPlan{query: cubeclient.GovernedQuery{Ungrouped: b.Kind == "detail", Limit: limit, Offset: b.Offset},
		businessKind: b.Kind, businessObject: b.ObjectID, outputs: map[string]string{}, involved: map[string]bool{b.ObjectID: true}, masked: map[string]string{}}
	root, ok := view.objects[b.ObjectID]
	if !ok || root.Status != ObjectPublished || !allowed[root.DomainID] || material.Models[b.ObjectID] == nil {
		return fail()
	}
	// Resolve only artifact manifest identifiers; a similarly named caller value
	// cannot become a Cube member. Ambiguous IDs fail even in malformed material.
	members := map[string]cubeQueryMember{}
	for objectID, model := range material.Models {
		if model == nil || model.Policy == nil {
			continue
		}
		for _, entry := range model.Mapping.Dimensions {
			for _, a := range model.Object.Attributes {
				if a.ID == entry.ID {
					if _, exists := members[a.ID]; exists {
						return nil, cubeDuplicateMemberProblem()
					}
					copy := a
					members[a.ID] = cubeQueryMember{objectID: objectID, member: entry.Member, attr: &copy}
				}
			}
		}
		for _, entry := range model.Mapping.Measures {
			for _, m := range model.Object.Metrics {
				if m.ID == entry.ID {
					if _, exists := members[m.ID]; exists {
						return nil, cubeDuplicateMemberProblem()
					}
					copy := m
					members[m.ID] = cubeQueryMember{objectID: objectID, member: entry.Member, metric: &copy}
				}
			}
		}
	}
	// A member the request referenced cannot be used: explain why to the extent
	// the caller already sees it (its own material / catalog), never turning an
	// unknown ID into an existence oracle.
	failMember := func(id, usage string) (*cubeQueryPlan, error) {
		return nil, problem(cubeMemberProblem(view, material, members, allowed, id, usage))
	}
	var attribute func(string) (cubeQueryMember, bool)
	attribute = func(id string) (cubeQueryMember, bool) {
		m, ok := members[id]
		if !ok || m.attr == nil {
			return m, false
		}
		model := material.Models[m.objectID]
		a, exists := model.Attributes[id]
		if !exists || a.Mask != "" || !cubeHasID(model.Policy.AttributeIDs, id) {
			return m, false
		}
		o, exists := view.objects[m.objectID]
		if !exists || o.Status != ObjectPublished || !allowed[o.DomainID] {
			return m, false
		}
		plan.involved[m.objectID] = true
		return m, true
	}
	// maskedOutput admits a granted masked attribute as a detail output column
	// only; the caller records the mask and every returned cell is masked.
	maskedOutput := func(id string) (cubeQueryMember, string, bool) {
		m, ok := members[id]
		if !ok || m.attr == nil {
			return m, "", false
		}
		model := material.Models[m.objectID]
		a, exists := model.Attributes[id]
		if !exists || a.Mask == "" || !cubeHasID(model.Policy.AttributeIDs, id) {
			return m, "", false
		}
		o, exists := view.objects[m.objectID]
		if !exists || o.Status != ObjectPublished || !allowed[o.DomainID] {
			return m, "", false
		}
		plan.involved[m.objectID] = true
		return m, a.Mask, true
	}
	metric := func(id string) (cubeQueryMember, bool) {
		m, ok := members[id]
		if !ok || m.metric == nil {
			return m, false
		}
		model := material.Models[m.objectID]
		if !cubeHasID(model.Policy.MetricIDs, id) {
			return m, false
		}
		o, exists := view.objects[m.objectID]
		if !exists || o.Status != ObjectPublished || !allowed[o.DomainID] {
			return m, false
		}
		switch m.metric.Type {
		case "count":
			if m.metric.AttributeID != "" {
				return m, false
			}
		case "sum", "avg", "min", "max":
			a, ok := attribute(m.metric.AttributeID)
			if !ok || a.objectID != m.objectID || a.attr.Type != "number" {
				return m, false
			}
		default:
			return m, false
		}
		// Even count can reveal masked grain or require a masked join key.
		for _, id := range model.Object.PrimaryKeyIDs {
			if _, ok := attribute(id); !ok {
				return m, false
			}
		}
		plan.involved[m.objectID] = true
		return m, true
	}
	selected := map[string]bool{}
	add := func(id string, m cubeQueryMember) bool {
		if selected[id] {
			return false
		}
		selected[id] = true
		plan.columns = append(plan.columns, id)
		plan.outputs[m.member] = id
		return true
	}
	if b.Kind == "detail" {
		if len(b.GroupByIDs) > 0 || len(b.MetricIDs) > 0 || len(b.AttributeIDs) == 0 || (b.TimeDimension != nil && b.TimeDimension.Granularity != "") {
			return fail()
		}
		for _, id := range b.AttributeIDs {
			m, ok := attribute(id)
			mask := ""
			if !ok {
				m, mask, ok = maskedOutput(id)
			}
			if !ok {
				return failMember(id, "作为明细输出列")
			}
			if !add(id, m) {
				return nil, problem(&QueryProblem{
					Class: ProblemShape, Code: "duplicate_attribute",
					Message: "attributeIds 中存在重复的属性ID，请去重后重试",
				})
			}
			if mask != "" {
				plan.masked[id] = mask
			}
			plan.query.Dimensions = append(plan.query.Dimensions, m.member)
		}
		// A detail page is deduplicated and paginated by grain, so Cube needs
		// every primary-key dimension present. Callers (especially a model
		// choosing IDs from kg_search) routinely omit them; adding the root
		// grain here is the same authority decision the caller already made by
		// querying this object, and it makes stable paging possible instead of
		// failing with an opaque rejection. An explicitly selected key is left
		// where the caller put it, so column order stays predictable.
		for _, pk := range material.Models[b.ObjectID].Mapping.Grain.AttributeIDs {
			if selected[pk] {
				continue
			}
			m, ok := attribute(pk)
			if !ok {
				return failMember(pk, "作为主键列参与明细去重分页")
			}
			if !add(pk, m) {
				return fail()
			}
			plan.query.Dimensions = append(plan.query.Dimensions, m.member)
		}
	} else {
		if len(b.AttributeIDs) > 0 || len(b.MetricIDs) == 0 {
			return fail()
		}
		for _, id := range b.GroupByIDs {
			m, ok := attribute(id)
			if !ok {
				return failMember(id, "作为分组维度")
			}
			if !add(id, m) {
				return nil, problem(&QueryProblem{
					Class: ProblemShape, Code: "duplicate_group_by",
					Message: "groupByIds 中存在重复的属性ID，请去重后重试",
				})
			}
			plan.query.Dimensions = append(plan.query.Dimensions, m.member)
		}
		for _, id := range b.MetricIDs {
			m, ok := metric(id)
			if !ok {
				return failMember(id, "作为聚合指标")
			}
			if !add(id, m) {
				return nil, problem(&QueryProblem{
					Class: ProblemShape, Code: "duplicate_metric",
					Message: "metricIds 中存在重复的指标ID，请去重后重试",
				})
			}
			plan.query.Measures = append(plan.query.Measures, m.member)
		}
	}
	for _, f := range b.Filters {
		m, ok := attribute(f.AttributeID)
		if !ok {
			return failMember(f.AttributeID, "作为筛选条件")
		}
		if !cubeValidFilter(f) {
			return nil, problem(&QueryProblem{
				Class: ProblemShape, Code: "invalid_filter",
				Message: "筛选条件非法：operator 仅支持 equals/notEquals/contains/in（values 非空）、gt/gte/lt/lte（恰好 1 个值）、set/notSet（不带 values）、inDateRange（恰好 2 个值），且 values 最多 100 项、单项最长 1024 字符",
				Field:   cubeMemberName(material, members, f.AttributeID),
			})
		}
		operator := f.Operator
		if operator == "in" {
			// Natural-language models routinely emit SQL-style IN. Cube's
			// multi-value equals has identical any-of semantics; normalize it
			// instead of rejecting an otherwise valid, already-authorized query.
			operator = "equals"
		}
		plan.query.Filters = append(plan.query.Filters, cubeclient.GovernedFilter{Member: m.member, Operator: operator, Values: append([]string{}, f.Values...)})
	}
	if td := b.TimeDimension; td != nil {
		m, ok := attribute(td.AttributeID)
		if !ok {
			return failMember(td.AttributeID, "作为时间维度")
		}
		if m.attr.Type != "time" {
			return nil, problem(&QueryProblem{
				Class: ProblemShape, Code: "time_dimension_not_time",
				Message: fmt.Sprintf("时间维度字段的类型不是 time（实际 %s），无法按时间过滤或分组；请改用对象上类型为 time 的属性", m.attr.Type),
				Field:   cubeMemberName(material, members, td.AttributeID),
			})
		}
		if len(td.DateRange) != 0 && !cubeDateRange(td.DateRange) {
			return nil, problem(&QueryProblem{
				Class: ProblemShape, Code: "invalid_date_range",
				Message: "timeDimension.dateRange 必须恰好是两个合法日期（起、止），例如 [\"2026-10-01\",\"2026-10-31\"]",
				Field:   cubeMemberName(material, members, td.AttributeID),
			})
		}
		switch td.Granularity {
		case "", "second", "minute", "hour", "day", "week", "month", "quarter", "year":
		default:
			return nil, problem(&QueryProblem{
				Class: ProblemShape, Code: "invalid_time_granularity",
				Message: fmt.Sprintf("timeDimension.granularity 仅支持 second/minute/hour/day/week/month/quarter/year，收到 %q", td.Granularity),
			})
		}
		if td.Granularity != "" {
			if selected[td.AttributeID] {
				return nil, problem(&QueryProblem{
					Class: ProblemShape, Code: "duplicate_time_column",
					Message: "时间维度字段已在输出列中，不能同时作为分组时间粒度；请从 groupByIds/attributeIds 中去掉它",
				})
			}
			selected[td.AttributeID] = true
			plan.columns = append(plan.columns, td.AttributeID)
			plan.outputs[m.member+"."+td.Granularity] = td.AttributeID
		}
		plan.query.TimeDimensions = []cubeclient.GovernedTimeDimension{{Dimension: m.member, DateRange: append([]string{}, td.DateRange...), Granularity: td.Granularity}}
	}
	if len(plan.columns) > 32 {
		return nil, problem(&QueryProblem{
			Class: ProblemShape, Code: "output_budget_exceeded",
			Message: "输出列超过 32 个上限（attributeIds + groupByIds + 时间粒度列合计）；请精简输出列或拆分查询",
		})
	}
	plan.fields = cubeQueryFields(view, material, members, plan.columns, b.TimeDimension)
	rootSelected := false
	for id := range selected {
		if members[id].objectID == b.ObjectID {
			rootSelected = true
		}
	}
	if !rootSelected {
		return nil, problem(&QueryProblem{
			Class: ProblemShape, Code: "root_column_required",
			Message: "查询没有包含根对象的任何输出列：请至少输出根对象的一个属性（明细）或指标（聚合），或把它加入分组",
		})
	}
	inherited, ok := cubeInheritedRelations(material, b)
	if !ok {
		return fail()
	}
	joinQuery := b
	joinQuery.RelationIDs = append([]string{}, b.RelationIDs...)
	for _, id := range inherited {
		// cubeQueryJoins rejects a repeated relation ID.
		if !cubeHasID(b.RelationIDs, id) {
			joinQuery.RelationIDs = append(joinQuery.RelationIDs, id)
		}
	}
	if len(joinQuery.RelationIDs) > 32 || !cubeQueryJoins(view, material, joinQuery, allowed, plan, attribute) {
		return nil, cubeJoinPathError(view, material, b, allowed)
	}
	// An inherited relation joins its target only to apply the target's row
	// scope: a `set` filter on the target key makes Cube enforce that cube's
	// row-level policy in WHERE and drops rows whose related record is
	// missing. The edge is many-to-one, so detail rows stay unique by the root
	// grain and measures are not fanned out.
	inheritedOnly := map[string]bool{}
	for _, id := range inherited {
		join, ok := cubeJoinByID(material, id)
		if !ok {
			return fail()
		}
		key, ok := attribute(join.ToAttributeID)
		if !ok {
			return failMember(join.ToAttributeID, "作为继承行范围的连接键")
		}
		plan.query.Filters = append(plan.query.Filters, cubeclient.GovernedFilter{Member: key.member, Operator: "set"})
		// A target the caller also joined explicitly keeps the normal detail
		// grain rule; one joined only for its scope contributes no columns.
		if !cubeHasID(b.RelationIDs, id) {
			inheritedOnly[join.ToObjectID] = true
		}
	}
	for id := range plan.involved {
		model := material.Models[id]
		if model.Mapping.Grain.Kind != "primary_key" || len(model.Mapping.Grain.AttributeIDs) == 0 {
			return nil, problem(&QueryProblem{
				Class: ProblemMapping, Code: "grain_not_primary_key",
				Message:  "参与查询的对象映射缺少主键粒度（grain 非 primary_key），无法保证明细去重与稳定分页；请修正该对象的 Cube 映射并重新发布",
				Terminal: true,
			})
		}
		for _, pk := range model.Mapping.Grain.AttributeIDs {
			if _, ok := attribute(pk); !ok {
				return failMember(pk, "作为主键列")
			}
			if b.Kind == "detail" && !inheritedOnly[id] && !selected[pk] {
				return nil, problem(&QueryProblem{
					Class: ProblemShape, Code: "joined_primary_key_not_selected",
					Message: fmt.Sprintf("跨对象明细查询要求输出对象「%s」的主键列「%s」用于去重分页：请把该主键属性加入 attributeIds", view.objectName(id), cubeMemberName(material, members, pk)),
					Field:   cubeMemberName(material, members, pk),
				})
			}
		}
	}
	ordered := map[string]bool{}
	for _, o := range b.Order {
		m, exists := members[o.MemberID]
		if !exists {
			return failMember(o.MemberID, "作为排序依据")
		}
		// Sorting by a masked column would reveal the order of hidden values.
		// The check runs before the selected check on purpose: telling the model
		// to "output the column first" would only move it into the same wall one
		// round later. The masked attribute is caller-visible (it can be output
		// as a masked detail column), so naming it is safe.
		if model := material.Models[m.objectID]; model != nil {
			if a, ok := model.Attributes[o.MemberID]; ok && a.Mask != "" {
				// 白名单先于脱敏:掩码但不在读取策略的字段连明细输出都会被拒,
				// 此处不能声称"可以作为明细列输出"——那是模型重试的诱因。
				if !cubeHasID(model.Policy.AttributeIDs, o.MemberID) {
					return nil, problem(&QueryProblem{
						Class: ProblemNotInPolicy, Code: "not_in_read_policy",
						Message: fmt.Sprintf("字段「%s」不在当前身份的读取策略白名单内，不能作为排序依据；kg_catalog 中该字段 usable=false", a.Name),
						Remedy:  []string{"用 kg_catalog 查看 usable=true 的字段", "如确需该字段，向域管理员申请扩展读取策略"},
						Field:   a.Name,
					})
				}
				return nil, problem(&QueryProblem{
					Class: ProblemMaskedField, Code: "masked_field_not_sortable",
					Message: fmt.Sprintf("字段「%s」已脱敏：可用于明细输出列（值以掩码返回）；不可用于排序（会泄露脱敏前值的顺序）。排序请改用其他未脱敏字段，或不排序", a.Name),
					Remedy:  []string{"改用未脱敏字段排序", "去掉排序参数，仅输出该列的脱敏值"},
					Field:   a.Name,
				})
			}
		}
		if plan.masked[o.MemberID] != "" {
			return nil, problem(&QueryProblem{
				Class: ProblemMaskedField, Code: "masked_field_not_sortable",
				Message: "排序字段已脱敏：按它排序会泄露脱敏前值的顺序，因此不允许；请改用其他未脱敏字段排序",
			})
		}
		if !selected[o.MemberID] {
			return nil, problem(&QueryProblem{
				Class: ProblemShape, Code: "order_column_not_selected",
				Message: "排序列必须是本次查询已输出的字段：先把它加入 attributeIds（明细）或 groupByIds（聚合），再按它排序",
				Field:   cubeMemberName(material, members, o.MemberID),
			})
		}
		if ordered[o.MemberID] {
			return nil, problem(&QueryProblem{
				Class: ProblemShape, Code: "duplicate_order",
				Message: "同一字段重复出现在排序中，请去重",
				Field:   cubeMemberName(material, members, o.MemberID),
			})
		}
		if o.Direction != "asc" && o.Direction != "desc" {
			return nil, problem(&QueryProblem{
				Class: ProblemShape, Code: "invalid_order_direction",
				Message: fmt.Sprintf("排序方向仅支持 asc|desc，收到 %q", o.Direction),
				Field:   cubeMemberName(material, members, o.MemberID),
			})
		}
		ordered[o.MemberID] = true
		plan.query.Order = append(plan.query.Order, cubeclient.GovernedOrder{Member: m.member, Direction: o.Direction})
	}
	// Explicit tie-breakers make detail pages stable; aggregate group tuples are
	// unique. A scalar aggregate needs no order.
	tieIDs := append([]string{}, b.GroupByIDs...)
	if b.Kind == "detail" {
		for id := range plan.involved {
			if !inheritedOnly[id] {
				tieIDs = append(tieIDs, material.Models[id].Mapping.Grain.AttributeIDs...)
			}
		}
	}
	if b.TimeDimension != nil && b.TimeDimension.Granularity != "" {
		tieIDs = append(tieIDs, b.TimeDimension.AttributeID)
	}
	sort.Strings(tieIDs)
	for _, id := range tieIDs {
		if !ordered[id] {
			ordered[id] = true
			plan.query.Order = append(plan.query.Order, cubeclient.GovernedOrder{Member: members[id].member, Direction: "asc"})
		}
	}
	return plan, nil
}

// cubeQueryFields explains the output columns without exposing physical
// columns. Cube returns rows keyed by business ID, and an agent that only sees
// UUIDs guesses units and enum meanings; the catalog already holds the name,
// note and vocabulary labels, so carry them with the result.
func cubeQueryFields(view *PublishedReadView, material *cubeMaterial, members map[string]cubeQueryMember, columns []string, td *CubeQueryTimeDimension) []QueryField {
	out := make([]QueryField, 0, len(columns))
	for _, id := range columns {
		m, ok := members[id]
		if !ok {
			continue
		}
		model := material.Models[m.objectID]
		if model == nil {
			continue
		}
		field := QueryField{ID: id}
		if m.metric != nil {
			field.Kind = "metric"
			field.Aggregation = m.metric.Type
			for _, metric := range view.state.Metrics {
				if metric.ID == id {
					field.Name, field.Window = metric.Name, metric.Window
					break
				}
			}
			// Carry the measured attribute's type and unit note so an aggregate
			// is self-describing: "平均恢复耗时 2.0000" must say 秒 without a
			// second lookup of the source attribute.
			if a, exists := model.Attributes[m.metric.AttributeID]; exists && m.metric.AttributeID != "" {
				field.Type, field.Note, field.Mask = a.Type, a.Note, a.Mask
			}
		} else if a, exists := model.Attributes[id]; exists {
			field.Kind, field.Name, field.Type, field.Note, field.Mask = "attribute", a.Name, a.Type, a.Note, a.Mask
			if a.VocabID != "" {
				for _, term := range view.state.Terms {
					if term.VocabularyID == a.VocabID {
						field.EnumValues = append(field.EnumValues, term.Label)
					}
				}
			}
		}
		if o, exists := view.objects[m.objectID]; exists {
			field.Object = o.Name
		}
		if td != nil && td.AttributeID == id {
			field.Granularity = td.Granularity
		}
		out = append(out, field)
	}
	return out
}

func cubeHasID(ids []string, id string) bool {
	for _, v := range ids {
		if v == id {
			return true
		}
	}
	return false
}

func cubeJoinByID(material *cubeMaterial, id string) (cubemodel.JoinSpec, bool) {
	for _, o := range material.Artifact.Manifest.Source.Objects {
		for _, j := range o.Joins {
			if j.ID == id {
				return j, true
			}
		}
	}
	return cubemodel.JoinSpec{}, false
}

// cubeInheritedRelations returns the relations whose target row scope the
// query must also satisfy, following inheritance transitively from the root
// (order → customer → region). A required relation that cannot be resolved
// fails the whole query closed.
func cubeInheritedRelations(material *cubeMaterial, b CubeBusinessQuery) ([]string, bool) {
	var out []string
	seen := map[string]bool{}
	queue := []string{b.ObjectID}
	for visited := map[string]bool{}; len(queue) > 0; {
		objectID := queue[0]
		queue = queue[1:]
		if visited[objectID] {
			continue
		}
		visited[objectID] = true
		model := material.Models[objectID]
		if model == nil || model.Policy == nil {
			continue
		}
		for _, id := range model.Policy.InheritRelationIDs {
			join, ok := cubeJoinByID(material, id)
			if !ok || material.Models[join.ToObjectID] == nil {
				return nil, false
			}
			if !seen[id] {
				seen[id] = true
				out = append(out, id)
			}
			queue = append(queue, join.ToObjectID)
		}
	}
	return out, true
}
func cubeDateRange(values []string) bool {
	if len(values) != 2 {
		return false
	}
	var parsed [2]time.Time
	for i, v := range values {
		p, err := time.Parse("2006-01-02", v)
		if err != nil {
			p, err = time.Parse(time.RFC3339, v)
		}
		if err != nil {
			return false
		}
		parsed[i] = p
	}
	return !parsed[1].Before(parsed[0])
}
func cubeValidFilter(f CubeQueryFilter) bool {
	if len(f.Values) > 100 {
		return false
	}
	for _, v := range f.Values {
		if len(v) > 1024 {
			return false
		}
	}
	switch f.Operator {
	case "equals", "notEquals", "contains", "in":
		return len(f.Values) > 0
	case "gt", "gte", "lt", "lte":
		return len(f.Values) == 1
	case "set", "notSet":
		return len(f.Values) == 0
	case "inDateRange":
		return cubeDateRange(f.Values)
	default:
		return false
	}
}

// The current load API cannot encode path-qualified members. Accept a tree only
// when no additional generated join exists between its involved cubes, so Cube
// cannot substitute a different relation for the explicitly requested path.
func cubeQueryJoins(view *PublishedReadView, material *cubeMaterial, b CubeBusinessQuery, allowed map[string]bool, plan *cubeQueryPlan, attribute func(string) (cubeQueryMember, bool)) bool {
	type edge struct {
		from string
		join cubemodel.JoinSpec
	}
	joins := map[string]edge{}
	for _, model := range material.Artifact.Manifest.Source.Objects {
		for _, j := range model.Joins {
			if _, exists := joins[j.ID]; exists {
				return false
			}
			joins[j.ID] = edge{model.ID, j}
		}
	}
	requested := map[string]bool{}
	reachable := map[string]bool{b.ObjectID: true}
	for _, id := range b.RelationIDs {
		if requested[id] {
			return false
		}
		requested[id] = true
		edge, ok := joins[id]
		if !ok || material.Models[edge.from] == nil || material.Models[edge.join.ToObjectID] == nil {
			return false
		}
		visible := false
		for _, r := range view.state.Relations {
			if r.ID == id && r.FromObjectID == edge.from && r.ToObjectID == edge.join.ToObjectID && view.visibleRelation(r, allowed) {
				visible = true
			}
		}
		if !visible {
			return false
		}
		if _, ok := attribute(edge.join.FromAttributeID); !ok {
			return false
		}
		if _, ok := attribute(edge.join.ToAttributeID); !ok {
			return false
		}
	}
	for progress := true; progress; {
		progress = false
		for id := range requested {
			edge := joins[id]
			if reachable[edge.from] && !reachable[edge.join.ToObjectID] {
				reachable[edge.join.ToObjectID] = true
				progress = true
			}
		}
	}
	if len(requested) != len(reachable)-1 {
		return false
	}
	for id := range plan.involved {
		if !reachable[id] {
			return false
		}
	}
	for id := range reachable {
		plan.involved[id] = true
	}
	// Every requested edge must be a bridge in the complete generated graph,
	// including currently inaccessible cubes. Otherwise Cube's planner could
	// choose an implicit alternate route that this request did not authorize.
	for selectedID := range requested {
		selectedEdge := joins[selectedID]
		seen := map[string]bool{selectedEdge.from: true}
		for progress := true; progress; {
			progress = false
			for id, edge := range joins {
				if id == selectedID {
					continue
				}
				if seen[edge.from] && !seen[edge.join.ToObjectID] {
					seen[edge.join.ToObjectID] = true
					progress = true
				}
				if seen[edge.join.ToObjectID] && !seen[edge.from] {
					seen[edge.from] = true
					progress = true
				}
			}
		}
		if seen[selectedEdge.join.ToObjectID] {
			return false
		}
	}
	return true
}

// queryCubeObject preserves the simple kg_query_sql contract without allowing
// callers to pass expressions. All display/column aliases must resolve uniquely.
func (e *Engine) queryCubeObject(ctx context.Context, tenantID uint64, userID string, view *PublishedReadView, target Object, filters map[string]string, limit int, scope []string) (*QueryResult, error) {
	if limit <= 0 || limit > 50 {
		limit = 50
	}
	b := CubeBusinessQuery{Kind: "detail", ObjectID: target.ID, Limit: limit}
	outputs := map[string]string{}
	aliases := map[string][]string{}
	seenColumns := map[string]bool{}
	var object *cubemodel.ObjectSpec
	for _, o := range view.state.Cube.Spec.Objects {
		if o.ID == target.ID {
			copy := o
			object = &copy
		}
	}
	if object == nil {
		return nil, invalidInput("Published Cube object is invalid")
	}
	for _, a := range view.attributes[target.ID] {
		column := ""
		for _, spec := range object.Attributes {
			if spec.ID == a.ID {
				column = spec.Column
			}
		}
		if column == "" {
			continue
		}
		if seenColumns[column] {
			return nil, invalidInput("Published Cube columns are ambiguous")
		}
		seenColumns[column] = true
		b.AttributeIDs = append(b.AttributeIDs, a.ID)
		outputs[a.ID] = column
		for _, alias := range []string{a.ID, a.Name, column} {
			key := strings.ToLower(alias)
			if !cubeHasID(aliases[key], a.ID) {
				aliases[key] = append(aliases[key], a.ID)
			}
		}
	}
	keys := make([]string, 0, len(filters))
	for key := range filters {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		ids := aliases[strings.ToLower(key)]
		if len(ids) != 1 {
			return nil, invalidInput("Cube filter member is unknown or ambiguous")
		}
		b.Filters = append(b.Filters, CubeQueryFilter{AttributeID: ids[0], Operator: "equals", Values: []string{filters[key]}})
	}
	return e.executeCubeBusinessQuery(ctx, tenantID, userID, view, b, scope, outputs)
}

// countCubeObject answers a row count for a Cube-mapped object through the
// publication's own count metric. It never synthesizes source SQL for a mapped
// object: the Cube policy decides which metrics exist and who may read them.
// An object without a published count metric fails closed and names the fix,
// instead of returning a number derived from a different authority.
func (e *Engine) countCubeObject(ctx context.Context, tenantID uint64, userID string, view *PublishedReadView, target Object, filters map[string]string, scope []string) (*QueryResult, error) {
	var object *cubemodel.ObjectSpec
	for _, o := range view.state.Cube.Spec.Objects {
		if o.ID == target.ID {
			copy := o
			object = &copy
		}
	}
	if object == nil {
		return nil, invalidInput("Published Cube object is invalid")
	}
	b := CubeBusinessQuery{Kind: "aggregate", ObjectID: target.ID, Limit: 1}
	for _, m := range object.Metrics {
		if m.Type == "count" && m.AttributeID == "" {
			b.MetricIDs = append(b.MetricIDs, m.ID)
		}
	}
	if len(b.MetricIDs) == 0 {
		return nil, invalidInput("对象「%s」的发布版本没有计数指标：请在业务建模中为该对象添加 count 指标并重新发布", target.Name)
	}
	aliases := map[string][]string{}
	for _, a := range view.attributes[target.ID] {
		for _, alias := range []string{a.ID, a.Name, bindColumnOf(a.Bind)} {
			if alias == "" {
				continue
			}
			key := strings.ToLower(alias)
			if !cubeHasID(aliases[key], a.ID) {
				aliases[key] = append(aliases[key], a.ID)
			}
		}
	}
	keys := make([]string, 0, len(filters))
	for key := range filters {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		ids := aliases[strings.ToLower(key)]
		if len(ids) != 1 {
			return nil, invalidInput("Cube filter member is unknown or ambiguous")
		}
		b.Filters = append(b.Filters, CubeQueryFilter{AttributeID: ids[0], Operator: "equals", Values: []string{filters[key]}})
	}
	result, err := e.executeCubeBusinessQuery(ctx, tenantID, userID, view, b, scope, nil)
	if err != nil {
		return nil, err
	}
	// Cube's own aggregate label is a member name; expose one stable field so a
	// caller can report the number without knowing the publication's members.
	if result != nil && len(result.Columns) == 1 && len(result.Rows) == 1 {
		if value, ok := result.Rows[0][result.Columns[0]]; ok {
			result.Rows[0] = map[string]any{dbReadCountColumn: value}
			result.Columns = []string{dbReadCountColumn}
		}
	}
	return result, nil
}
