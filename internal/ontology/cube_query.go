package ontology

import (
	"context"
	"encoding/json"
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
		return nil, invalidInput("对象「%s」在当前发布版本中没有可用的 Cube 映射，无法按业务 ID 查询：请先在业务建模中为该对象配置 Cube 映射并重新发布，或改用 kg_query_sql 直接读取已绑定的物理列", view.objectName(business.ObjectID))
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
		return nil, invalidInput("Cube governed query failed")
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
			switch value.(type) {
			case nil, string, bool, json.Number, float64, float32, int, int64, int32, uint, uint64:
			default:
				return nil, invalidInput("Cube returned an invalid cell")
			}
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
	return &QueryResult{Columns: columns, Rows: rows, Source: "cube", Elapsed: time.Since(start).String(), Metadata: &CubeQueryMetadata{Executor: "cube", ArtifactID: before.Artifact.ID, ModelVersionID: view.versionID, Coverage: coverage, ReturnedRows: len(rows), Truncated: truncated, ObservedAt: time.Now().UTC()}}, nil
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

func buildCubeQuery(view *PublishedReadView, material *cubeMaterial, b CubeBusinessQuery, allowed map[string]bool) (*cubeQueryPlan, error) {
	fail := func() (*cubeQueryPlan, error) {
		return nil, invalidInput("Invalid or unauthorized Cube business query")
	}
	if material == nil || material.Artifact == nil || (b.Kind != "detail" && b.Kind != "aggregate") || b.Limit < 0 || b.Offset < 0 || b.Offset > cubeclient.GovernedMaxOffset || len(b.RelationIDs) > 32 || len(b.Filters) > 32 || len(b.Order) > 32 || len(b.AttributeIDs)+len(b.GroupByIDs)+len(b.MetricIDs) > 32 {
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
		return fail()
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
