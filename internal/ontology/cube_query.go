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
type CubeQueryMetadata struct {
	Executor       string    `json:"executor"`
	ArtifactID     string    `json:"artifactId"`
	ModelVersionID string    `json:"modelVersionId"`
	Coverage       string    `json:"coverage"`
	ReturnedRows   int       `json:"returnedRows"`
	Truncated      bool      `json:"truncated"`
	ObservedAt     time.Time `json:"observedAt"`
}

type cubeQueryPlan struct {
	query    cubeclient.GovernedQuery
	columns  []string
	outputs  map[string]string
	fields   []QueryField
	involved map[string]bool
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
			return nil, invalidInput("对象「%s」绑定的是文件连接，没有受治理的行读取通道：kg_query 与 kg_query_sql 都无法读取其实例数据。请告知用户该对象需改为数据库/API/知识库连接并重新发布", view.objectName(business.ObjectID))
		}
		if business.Kind == "aggregate" && (readVia == ReadViaAPI || readVia == ReadViaKB || readVia == ReadViaDuckDB) {
			return nil, invalidInput("对象「%s」的读取通道是 %s，没有 Cube 映射：kg_query_sql 可以读取受治理样本，但该通道不支持 count/聚合。请告知用户无法给出精确计数", view.objectName(business.ObjectID), readVia)
		}
		return nil, invalidInput("对象「%s」在当前发布版本中没有可用的 Cube 映射(readVia=%s)，无法按业务 ID 查询：请先在业务建模中为该对象配置 Cube 映射并重新发布，或改用 kg_query_sql 直接读取已绑定的物理列", view.objectName(business.ObjectID), readVia)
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
				return nil, invalidInput("指标「%s」是条件指标（%s），当前 Cube measure 不支持 where 过滤：请改用 kg_query_sql 的 count=true 加 filters（仅支持常量等值过滤）；列与列比较的条件当前不可执行", metric.Name, metric.Expr)
			}
		}
	}
	if attr, blocked := unmaskedPIIAttribute(view.attributes[business.ObjectID]); blocked {
		return nil, invalidInput("对象「%s」包含未脱敏敏感属性「%s」：请先在治理页设置掩码/哈希并重新发布后再查询；受治理问数不会返回明文敏感值", view.objectName(business.ObjectID), attr.Name)
	}
	before, err := e.cubeMaterialFor(ctx, tenantID, userID, view)
	if err != nil {
		return nil, err
	}
	plan, err := buildCubeQuery(view, before, business, allowed)
	if err != nil {
		return nil, err
	}
	if e.cube.loader == nil {
		return nil, invalidInput("Cube governed execution is unavailable")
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
		return nil, invalidInput("Cube 执行受治理查询失败（%s）：%s；不要改用翻页或明细行自行汇总", reason, remedy)
	}
	if loaded == nil || len(loaded.Data) > plan.query.Limit {
		return nil, invalidInput("Cube returned an invalid result")
	}
	encoded, err := json.Marshal(loaded)
	if err != nil || len(encoded) > cubeclient.GovernedMaxResponseBytes {
		return nil, invalidInput("Cube result exceeds response budget")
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
	return &QueryResult{Columns: columns, Rows: rows, Fields: plan.fields, Source: "cube", Elapsed: time.Since(start).String(), Metadata: &CubeQueryMetadata{Executor: "cube", ArtifactID: before.Artifact.ID, ModelVersionID: view.versionID, Coverage: coverage, ReturnedRows: len(rows), Truncated: truncated, ObservedAt: time.Now().UTC()}}, nil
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
	if b.Kind != "detail" && b.Kind != "aggregate" {
		return invalidInput("kind 必须为 detail 或 aggregate，收到 %q", b.Kind)
	}
	if b.Limit < 0 || b.Offset < 0 || b.Offset > cubeclient.GovernedMaxOffset {
		return invalidInput("limit 必须 >= 0，offset 必须介于 0 和 %d 之间", cubeclient.GovernedMaxOffset)
	}
	if len(b.RelationIDs) > 32 || len(b.Filters) > 32 || len(b.Order) > 32 || len(b.AttributeIDs)+len(b.GroupByIDs)+len(b.MetricIDs) > 32 {
		return invalidInput("relationIds/filters/order 各最多 32 项，attributeIds+groupByIds+metricIds 合计最多 32 项")
	}
	if b.Kind == "detail" {
		if len(b.MetricIDs) > 0 {
			return invalidInput("detail 查询不接受 metricIds：detail 返回明细行，聚合口径请改用 kind=aggregate 并只传 metricIds")
		}
		if len(b.GroupByIDs) > 0 {
			return invalidInput("detail 查询不接受 groupByIds：按维度分组请改用 kind=aggregate 并设置 groupByIds")
		}
		if len(b.AttributeIDs) == 0 {
			return invalidInput("detail 查询缺少 attributeIds：请至少选择一个已发布属性ID")
		}
		if b.TimeDimension != nil && b.TimeDimension.Granularity != "" {
			return invalidInput("detail 查询不接受 timeDimension.granularity：时间粒度请改用 kind=aggregate，detail 只接受 timeDimension.dateRange")
		}
		return nil
	}
	// aggregate
	if len(b.AttributeIDs) > 0 {
		return invalidInput("aggregate 查询不接受 attributeIds（收到 %d 个）：聚合口径只传 metricIds；需要按某属性分组请把它放进 groupByIds，需要看明细行请改用 kind=detail", len(b.AttributeIDs))
	}
	if len(b.MetricIDs) == 0 {
		return invalidInput("aggregate 查询缺少 metricIds：请从 kg_catalog 的对象指标中选至少一个已发布 metric_id")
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
	if len(b.RelationIDs) > 0 || view == nil || material == nil {
		return invalidInput("Invalid or unauthorized Cube business query")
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
		return invalidInput("Invalid or unauthorized Cube business query")
	}
	names := make([]string, 0, len(objects))
	for id := range objects {
		owner, exists := view.objects[id]
		// Naming an object the caller cannot read would turn this message into a
		// cross-domain existence oracle; fall back to the opaque refusal.
		if !exists || owner.Status != ObjectPublished || !allowed[owner.DomainID] {
			return invalidInput("Invalid or unauthorized Cube business query")
		}
		names = append(names, owner.Name)
	}
	sort.Strings(names)
	return invalidInput("本次查询同时引用了 %s 的属性，但未提供 relationIds：跨对象取数必须显式声明已发布的连接路径，请先用 kg_catalog(domainId, includeRelations=true) 查该域的关系 ID 后放入 relationIds，或把查询拆成按对象分别查询", strings.Join(names, "、"))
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

func buildCubeQuery(view *PublishedReadView, material *cubeMaterial, b CubeBusinessQuery, allowed map[string]bool) (*cubeQueryPlan, error) {
	fail := func() (*cubeQueryPlan, error) {
		return nil, invalidInput("Invalid or unauthorized Cube business query")
	}
	// A request that is malformed on its own terms (shape, mutually exclusive
	// fields, over-budget lists) gets a specific message naming what to change.
	// Authorization failures below stay on the single opaque `fail` path so a
	// caller cannot probe which IDs it lacks grants on.
	if err := cubeQueryShapeError(b); err != nil {
		return nil, err
	}
	if material == nil || material.Artifact == nil {
		return fail()
	}
	limit := b.Limit
	if limit == 0 || limit > 100 {
		limit = 100
	}
	plan := &cubeQueryPlan{query: cubeclient.GovernedQuery{Ungrouped: b.Kind == "detail", Limit: limit, Offset: b.Offset}, outputs: map[string]string{}, involved: map[string]bool{b.ObjectID: true}, masked: map[string]string{}}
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
						return fail()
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
						return fail()
					}
					copy := m
					members[m.ID] = cubeQueryMember{objectID: objectID, member: entry.Member, metric: &copy}
				}
			}
		}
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
			if !ok || !add(id, m) {
				return fail()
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
			if !ok || !add(pk, m) {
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
			if !ok || !add(id, m) {
				return fail()
			}
			plan.query.Dimensions = append(plan.query.Dimensions, m.member)
		}
		for _, id := range b.MetricIDs {
			m, ok := metric(id)
			if !ok || !add(id, m) {
				return fail()
			}
			plan.query.Measures = append(plan.query.Measures, m.member)
		}
	}
	for _, f := range b.Filters {
		m, ok := attribute(f.AttributeID)
		if !ok || !cubeValidFilter(f) {
			return fail()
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
		if !ok || m.attr.Type != "time" || (len(td.DateRange) != 0 && !cubeDateRange(td.DateRange)) {
			return fail()
		}
		switch td.Granularity {
		case "", "second", "minute", "hour", "day", "week", "month", "quarter", "year":
		default:
			return fail()
		}
		if td.Granularity != "" {
			if selected[td.AttributeID] {
				return fail()
			}
			selected[td.AttributeID] = true
			plan.columns = append(plan.columns, td.AttributeID)
			plan.outputs[m.member+"."+td.Granularity] = td.AttributeID
		}
		plan.query.TimeDimensions = []cubeclient.GovernedTimeDimension{{Dimension: m.member, DateRange: append([]string{}, td.DateRange...), Granularity: td.Granularity}}
	}
	if len(plan.columns) > 32 {
		return fail()
	}
	plan.fields = cubeQueryFields(view, material, members, plan.columns, b.TimeDimension)
	rootSelected := false
	for id := range selected {
		if members[id].objectID == b.ObjectID {
			rootSelected = true
		}
	}
	if !rootSelected {
		return fail()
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
			return fail()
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
			return fail()
		}
		for _, pk := range model.Mapping.Grain.AttributeIDs {
			if _, ok := attribute(pk); !ok || (b.Kind == "detail" && !inheritedOnly[id] && !selected[pk]) {
				return fail()
			}
		}
	}
	ordered := map[string]bool{}
	for _, o := range b.Order {
		m, exists := members[o.MemberID]
		// Sorting by a masked column would reveal the order of hidden values.
		if !exists || !selected[o.MemberID] || plan.masked[o.MemberID] != "" || ordered[o.MemberID] || (o.Direction != "asc" && o.Direction != "desc") {
			return fail()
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
