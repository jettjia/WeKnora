package ontology

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
)

// Published catalog DTOs are metadata only: no SQL, physical bindings, Cube
// members or read-policy details. Everything is derived from one pinned view.
type CatalogDomain struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	ObjectCount int    `json:"objectCount"`
	// Objects lists the published object names in this domain. kg_catalog
	// leaves it empty (the model pages objects by domainId); the quick-answer
	// path fills it so a tool-less turn can answer "does object X exist"
	// truthfully instead of inferring the model from knowledge-base documents.
	Objects []string `json:"objects,omitempty"`
}

// Read channels a published object can expose to discovery. They describe how
// rows would be read, not a physical binding: no host, table or column is
// exposed by the value itself.
const (
	ReadViaCube   = "cube"   // 已发布 Cube 映射：kg_query
	ReadViaDB     = "db"     // 数据库连接：kg_query_sql（可计数）
	ReadViaAPI    = "api"    // API 连接：kg_query_sql 采样（不可计数）
	ReadViaKB     = "kb"     // 知识库挂载：kg_query_sql 读文档元数据
	ReadViaDuckDB = "duckdb" // DuckDB 连接：kg_query_sql 采样与受治理计数
	ReadViaFile   = "file"   // 文件连接：没有受治理行读取通道
	ReadViaMixed  = "mixed"  // 绑定跨多种连接：只能逐对象确认
	ReadViaNone   = "none"   // 没有可用绑定（或绑定本身不可用）
)

type CatalogObject struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Description    string `json:"description,omitempty"`
	AttributeCount int    `json:"attributeCount"`
	MetricCount    int    `json:"metricCount"`
	RelationCount  int    `json:"relationCount"`
	// ReadVia tells the caller which governed read channel this object has.
	// The catalog used to expose only counts, so an object backed by an API, a
	// knowledge base or a file looked identical to one backed by a database, and
	// the agent had to try kg_query, fail, then guess kg_query_sql. The value is
	// coarse by design ("cube", "db", "api", "kb", "duckdb", "file", "mixed",
	// "none") and never becomes a schema browser.
	ReadVia string `json:"readVia,omitempty"`
}

type CatalogAttr struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Type     string `json:"type"`
	Required bool   `json:"required"`
	Mask     string `json:"mask,omitempty"`
	// Note is the author's semantic note for the attribute, including its unit
	// ("MB", "秒"). The catalog used to drop it, so an agent asked for a total
	// capacity and an average duration had to guess the units — one real run
	// reported a 2-second duration as "2 小时" even though the model said 秒.
	// Notes are semantic metadata, not a physical binding; they do not turn this
	// catalog into a schema browser.
	Note string `json:"note,omitempty"`
	// Usable/UsableReason describe how THIS caller may use the attribute,
	// computed from the caller's own read policy (never another identity's):
	//   usable=true                      可正常用于输出/分组/筛选/排序/聚合
	//   usable=true  masked_field_output_only  仅可作为明细输出列（值已脱敏），
	//                                          不可分组/筛选/排序/聚合
	//   usable=false not_in_read_policy  不在当前身份读取策略白名单
	//   usable=false object_policy_missing  当前身份对该对象没有读取策略
	// Only cube-mapped objects carry the flags; other channels have no
	// per-attribute policy to describe.
	Usable       *bool  `json:"usable,omitempty"`
	UsableReason string `json:"usableReason,omitempty"`
	// EnumValues 是该枚举属性在领域词表里的官方标签（SKOS 概念），只声明
	// "合法取值叫什么"，不是原始码到标签的映射——原始码语义不在模型里，
	// 调用方不得据此臆造 0/1 → 标签的对应关系。
	EnumValues []string `json:"enumValues,omitempty"`
}

type CatalogMetric struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Aggregation 来自发布版 Cube 映射（count/sum/avg/min/max），模型层事实，
	// 非猜测：模型发现阶段即可确定"销售额是 sum"而不用试查。
	Aggregation string `json:"aggregation,omitempty"`
	// Window 是模型定义的时间窗口（time_window 列），如 natural_month；空=未声明。
	Window string `json:"window,omitempty"`
	// Note 继承被聚合属性的语义注释（单位 "元"、"秒"）；指标自身不带单位定义。
	Note string `json:"note,omitempty"`
	// Usable/UsableReason mirror CatalogAttr for metrics:
	//   metric_not_in_policy / metric_not_published / metric_input_unusable /
	//   metric_type_unsupported / primary_key_not_readable / object_policy_missing
	Usable       *bool  `json:"usable,omitempty"`
	UsableReason string `json:"usableReason,omitempty"`
}

// CatalogRelation is what an agent can act on: which objects a relation joins,
// in which direction, and how the rows actually meet.
//
// Cardinality was dropped from this DTO and every one of the 28 relations in the
// real publication surfaced as a bare name plus two endpoints. Asked how the
// disaster-recovery objects connect, the model wrote "隐含归属" and "隐含关联" and
// then invented "一个任务产生一个或多个作业" — it could not tell 1:N from N:1, and it
// had no idea which columns join. A relation an agent cannot act on is a drawing,
// not an ontology edge.
//
// Via is a shape, not a binding: "字段 订单.客户ID → 客户.客户ID" for a foreign
// key, "派生" for a declared non-physical relation. It comes from ViaNote with
// table names stripped, so it says which columns meet without republishing the
// physical schema. kg_search already returns full binds for attributes; the
// catalog's "no physical bindings" promise is about not becoming a schema
// browser, and a relation's join key is the one fact an agent must have to query
// across objects at all.
type CatalogRelation struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	FromObjectID string `json:"fromObjectId"`
	FromObject   string `json:"fromObject"`
	ToObjectID   string `json:"toObjectId"`
	ToObject     string `json:"toObject"`
	Cardinality  string `json:"cardinality,omitempty"`
	ViaType      string `json:"viaType,omitempty"`
	Via          string `json:"via,omitempty"`
}

type CatalogObjectDetail struct {
	CatalogObject
	Attributes []CatalogAttr     `json:"attributes"`
	Metrics    []CatalogMetric   `json:"metrics"`
	Relations  []CatalogRelation `json:"relations"`
}

type PublishedCatalog struct {
	Domains []CatalogDomain      `json:"domains,omitempty"`
	Objects []CatalogObject      `json:"objects,omitempty"`
	Object  *CatalogObjectDetail `json:"object,omitempty"`
	// Relations is the domain-wide relation list, returned only when the caller
	// asks for it. Listing every relation used to require one kg_catalog call
	// per object (15 calls / 83s for one 12-object domain); a domain-wide read
	// answers the same question in one call.
	Relations []CatalogRelation `json:"relations,omitempty"`
	Total     int               `json:"total"`
	Counts    map[string]int    `json:"counts,omitempty"`
	// ScopedTo records the agent's ontology binding when it narrows this answer,
	// so a caller can tell "the publication has one domain" apart from "this run
	// may only see one of them". Without it the model reported the visible subset
	// as the whole system.
	ScopedTo *CatalogScope `json:"scopedTo,omitempty"`
}

// CatalogScope describes a narrowed catalog. PublishedDomains is the number of
// domains in the pinned publication; VisibleDomains is what this binding and the
// caller's grants allow. A binding that covers everything omits the field.
type CatalogScope struct {
	Binding          []string `json:"binding,omitempty"`
	PublishedDomains int      `json:"publishedDomains"`
	VisibleDomains   int      `json:"visibleDomains"`
	Complete         bool     `json:"complete"`
}

func catalogLimit(limit int) int {
	if limit <= 0 {
		return 20
	}
	if limit > 50 {
		return 50
	}
	return limit
}

func (v *PublishedReadView) objectRelations(objectID string, allowed map[string]bool) []CatalogRelation {
	out := []CatalogRelation{}
	for _, r := range v.state.Relations {
		if r.Status != ObjectPublished || (r.FromObjectID != objectID && r.ToObjectID != objectID) {
			continue
		}
		from, fromOK := v.objects[r.FromObjectID]
		to, toOK := v.objects[r.ToObjectID]
		if !fromOK || !toOK || from.Status != ObjectPublished || to.Status != ObjectPublished {
			continue
		}
		if !allowed[from.DomainID] || !allowed[to.DomainID] {
			continue
		}
		out = append(out, catalogRelation(r, from, to))
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// catalogRelation projects one relation for discovery. Cardinality and the join
// shape travel with it: an agent that knows "N:1, 字段 订单.客户ID → 客户.客户ID"
// can pick the right join direction and filter; one that only sees two names
// invents the semantics, which is what happened in every real run before this.
func catalogRelation(r Relation, from, to Object) CatalogRelation {
	return CatalogRelation{
		ID: r.ID, Name: r.Name,
		FromObjectID: from.ID, FromObject: from.Name,
		ToObjectID: to.ID, ToObject: to.Name,
		Cardinality: r.Cardinality, ViaType: r.ViaType,
		Via: relationViaDisplay(r.ViaType, r.ViaNote),
	}
}

// relationViaDisplay renders how two objects meet, without schema or connection
// names. Both sides of an arrow keep table.column, which is what a caller needs
// to know the join key; only the schema/database prefix is trimmed because it is
// deployment detail, not model semantics.
func relationViaDisplay(viaType, viaNote string) string {
	pairs, ok := viaPairs(viaNote)
	if !ok || len(pairs) == 0 {
		if viaType == "derived" || viaType == "api" {
			return ""
		}
		return ""
	}
	parts := make([]string, 0, len(pairs))
	for _, pair := range pairs {
		parts = append(parts, compactJoinEnd(pair[0])+" → "+compactJoinEnd(pair[1]))
	}
	return strings.Join(parts, ", ")
}

// compactJoinEnd trims a bound column down to "table.column".
//
// viaPairs splits on the FIRST dot only, so "供应链演示库.po.supplier_number" arrives
// as Table="供应链演示库" and Column="po.supplier_number". Rebuilding the full path
// and keeping its last two segments handles both that and a plain
// "orders.customer_id", and it never drops the column name.
func compactJoinEnd(end viaEnd) string {
	full := strings.TrimSpace(end.Table + "." + end.Column)
	parts := strings.Split(full, ".")
	if len(parts) <= 2 {
		return full
	}
	return strings.Join(parts[len(parts)-2:], ".")
}

// objectReadVia reports the coarse governed-read channel of one published
// object. Cube wins over the physical connection because that is the tool the
// caller should use; otherwise the frozen connection kind of every bound
// attribute decides. An object whose binding is itself unusable reports none:
// promising "db" there would send the caller to a guaranteed failure.
func (v *PublishedReadView) objectReadVia(objectID string) string {
	if v.cubeMapped[objectID] {
		return ReadViaCube
	}
	kind := ""
	unknown := false
	for _, a := range v.attributes[objectID] {
		if a.Bind == "" {
			continue
		}
		b, ok := v.bindings[a.ID]
		if !ok || b.Error != "" {
			return ReadViaNone
		}
		if b.ConnectionKind == "" {
			// A snapshot published before binding kinds were frozen can still
			// expose Cube mappings, but not a trustworthy physical channel.
			unknown = true
			continue
		}
		if kind == "" {
			kind = b.ConnectionKind
			continue
		}
		if kind != b.ConnectionKind {
			return ReadViaMixed
		}
	}
	if unknown {
		return ""
	}
	switch kind {
	case ConnKindDB, ConnKindAPI, ConnKindKB, ConnKindDuckDB, ConnKindFile:
		return kind
	case "":
		return ReadViaNone
	default:
		return ReadViaNone
	}
}

func (v *PublishedReadView) catalogObject(object Object, allowed map[string]bool) CatalogObject {
	metrics := 0
	for _, m := range v.state.Metrics {
		if m.ObjectID == object.ID {
			metrics++
		}
	}
	return CatalogObject{ID: object.ID, Name: object.Name, Description: object.Description,
		AttributeCount: len(v.attributes[object.ID]), MetricCount: metrics, RelationCount: len(v.objectRelations(object.ID, allowed)),
		ReadVia: v.objectReadVia(object.ID)}
}

func (v *PublishedReadView) catalogObjectDetail(object Object, allowed map[string]bool) *CatalogObjectDetail {
	detail := &CatalogObjectDetail{CatalogObject: v.catalogObject(object, allowed), Attributes: []CatalogAttr{}, Metrics: []CatalogMetric{}, Relations: v.objectRelations(object.ID, allowed)}
	// 口径发现(A1):聚合方式来自发布版 Cube 映射,枚举标签来自领域词表——
	// 都是发布快照里的模型层事实,投影只做拼装,不猜测、不读业务行。
	type metricCaliber struct{ agg, attrID string }
	aggByMetric := map[string]metricCaliber{}
	if v.state.Cube != nil {
		for _, mapping := range v.state.Cube.Mappings {
			for _, mm := range mapping.Definition.Metrics {
				if mm.Aggregation != "" {
					aggByMetric[mm.MetricID] = metricCaliber{agg: mm.Aggregation, attrID: mm.AttributeID}
				}
			}
		}
	}
	attrsByID := map[string]Attribute{}
	for _, a := range v.attributes[object.ID] {
		attrsByID[a.ID] = a
	}
	enumByAttrName := map[string][]string{}
	for _, voc := range v.state.Vocabularies {
		var usedBy []string
		if err := json.Unmarshal(voc.UsedBy, &usedBy); err != nil {
			continue
		}
		labels := make([]string, 0)
		for _, term := range v.state.Terms {
			if term.VocabularyID == voc.ID {
				labels = append(labels, term.Label)
			}
		}
		if len(labels) == 0 {
			continue
		}
		sort.Strings(labels)
		for _, name := range usedBy {
			enumByAttrName[name] = labels
		}
	}
	for _, a := range v.attributes[object.ID] {
		attr := CatalogAttr{ID: a.ID, Name: a.Name, Type: a.Type, Required: a.Required, Mask: a.Mask, Note: a.Note}
		if a.Type == AttrEnum {
			attr.EnumValues = enumByAttrName[a.Name]
		}
		detail.Attributes = append(detail.Attributes, attr)
	}
	for _, m := range v.state.Metrics {
		if m.ObjectID == object.ID {
			metric := CatalogMetric{ID: m.ID, Name: m.Name, Window: m.Window}
			if cal, ok := aggByMetric[m.ID]; ok {
				metric.Aggregation = cal.agg
				if src, ok := attrsByID[cal.attrID]; ok {
					metric.Note = src.Note
				}
			}
			detail.Metrics = append(detail.Metrics, metric)
		}
	}
	sort.SliceStable(detail.Metrics, func(i, j int) bool {
		if detail.Metrics[i].Name != detail.Metrics[j].Name {
			return detail.Metrics[i].Name < detail.Metrics[j].Name
		}
		return detail.Metrics[i].ID < detail.Metrics[j].ID
	})
	return detail
}

// publishedDomainRelations returns every relation whose both endpoints are
// published objects in the given domain and visible to this caller. Relations
// that cross domains are excluded: they belong to the domain listing of neither
// side, and including them silently would widen an explicitly narrowed read.
func (v *PublishedReadView) publishedDomainRelations(domainID string, allowed map[string]bool) []CatalogRelation {
	out := []CatalogRelation{}
	for _, r := range v.state.Relations {
		if r.Status != ObjectPublished || r.DomainID != domainID {
			continue
		}
		from, fromOK := v.objects[r.FromObjectID]
		to, toOK := v.objects[r.ToObjectID]
		if !fromOK || !toOK || from.Status != ObjectPublished || to.Status != ObjectPublished {
			continue
		}
		if from.DomainID != domainID || to.DomainID != domainID || !allowed[from.DomainID] || !allowed[to.DomainID] {
			continue
		}
		out = append(out, catalogRelation(r, from, to))
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func (v *PublishedReadView) catalog(allowed map[string]bool, domainID, objectID string, limit, offset int, includeRelations bool) (*PublishedCatalog, error) {
	limit = catalogLimit(limit)
	if offset < 0 {
		offset = 0
	}
	if objectID != "" {
		object, ok := v.objects[objectID]
		if !ok || object.Status != ObjectPublished || !allowed[object.DomainID] {
			return nil, ErrNotFound
		}
		detail := v.catalogObjectDetail(object, allowed)
		return &PublishedCatalog{Object: detail, Total: 1, Counts: map[string]int{
			"attributes": len(detail.Attributes), "metrics": len(detail.Metrics), "relations": len(detail.Relations)}}, nil
	}
	if domainID != "" {
		if !allowed[domainID] {
			return nil, ErrNotFound
		}
		objects := make([]CatalogObject, 0, len(v.objects))
		for _, object := range v.state.Objects {
			if object.DomainID == domainID && object.Status == ObjectPublished && v.objects[object.ID].Status == ObjectPublished {
				objects = append(objects, v.catalogObject(v.objects[object.ID], allowed))
			}
		}
		sort.SliceStable(objects, func(i, j int) bool {
			if objects[i].Name != objects[j].Name {
				return objects[i].Name < objects[j].Name
			}
			return objects[i].ID < objects[j].ID
		})
		total := len(objects)
		if offset > total {
			offset = total
		}
		end := min(offset+limit, total)
		out := &PublishedCatalog{Objects: objects[offset:end], Total: total, Counts: map[string]int{"objects": total}}
		if includeRelations {
			out.Relations = v.publishedDomainRelations(domainID, allowed)
			out.Counts["relations"] = len(out.Relations)
		}
		return out, nil
	}
	domains := make([]CatalogDomain, 0, len(allowed))
	for id := range allowed {
		domain, ok := v.domains[id]
		if !ok {
			continue
		}
		count := 0
		for _, object := range v.state.Objects {
			if object.DomainID == id && object.Status == ObjectPublished {
				count++
			}
		}
		domains = append(domains, CatalogDomain{ID: domain.ID, Name: domain.Name, Description: domain.Description, ObjectCount: count})
	}
	sort.SliceStable(domains, func(i, j int) bool {
		if domains[i].Name != domains[j].Name {
			return domains[i].Name < domains[j].Name
		}
		return domains[i].ID < domains[j].ID
	})
	total := len(domains)
	if offset > total {
		offset = total
	}
	end := min(offset+limit, total)
	return &PublishedCatalog{Domains: domains[offset:end], Total: total, Counts: map[string]int{"domains": total}}, nil
}

// CatalogPublishedView returns a bounded, permission-filtered catalog of the
// pinned publication. It never falls back to the workspace or another version.
func (e *Engine) CatalogPublishedView(ctx context.Context, tenantID uint64, userID string, view *PublishedReadView, scope []string, domainID, objectID string, limit, offset int) (*PublishedCatalog, error) {
	return e.CatalogPublishedViewDetailed(ctx, tenantID, userID, view, scope, domainID, objectID, limit, offset, false)
}

// CatalogPublishedViewDetailed is CatalogPublishedView plus the optional
// domain-wide relation list, so one call can answer "list this domain's
// relations" instead of paging every object. When userID is non-empty and the
// object detail is requested, attributes/metrics carry usable flags computed
// from that caller's own read policy.
func (e *Engine) CatalogPublishedViewDetailed(ctx context.Context, tenantID uint64, userID string, view *PublishedReadView, scope []string, domainID, objectID string, limit, offset int, includeRelations bool) (*PublishedCatalog, error) {
	allowed, err := e.publishedAllowedDomains(ctx, tenantID, view, scope)
	if err != nil {
		return nil, err
	}
	catalog, err := view.catalog(allowed, domainID, objectID, limit, offset, includeRelations)
	if err != nil || catalog == nil {
		return catalog, err
	}
	if catalog.Object != nil && userID != "" {
		e.annotateCatalogUsable(ctx, tenantID, userID, view, catalog.Object)
	}
	// Only a domain listing can be misleadingly narrow; object/domain detail
	// already names its subject.
	if objectID == "" && domainID == "" {
		published := len(view.state.Domains)
		if published > len(allowed) {
			catalog.ScopedTo = &CatalogScope{
				Binding:          append([]string(nil), scope...),
				PublishedDomains: published,
				VisibleDomains:   len(allowed),
				Complete:         false,
			}
		}
	}
	return catalog, nil
}

// annotateCatalogUsable stamps each attribute/metric of one object detail with
// how THIS caller may use it, computed from the caller's own cube material
// (their policy, their masks). Only cube-mapped objects carry the flags: the
// db/api channels have no per-attribute policy to describe. A material that
// cannot be built (Cube unconfigured, no policy anywhere) leaves the catalog
// unannotated instead of failing discovery.
func (e *Engine) annotateCatalogUsable(ctx context.Context, tenantID uint64, userID string, view *PublishedReadView, detail *CatalogObjectDetail) {
	if detail == nil || view.state == nil || view.state.Cube == nil {
		return
	}
	if e.cube == nil || e.cube.config.Secret == "" || e.cube.config.AdmissionKey == "" {
		return
	}
	material, err := e.cubeMaterialFor(ctx, tenantID, userID, view)
	if err != nil {
		return
	}
	model := material.Models[detail.ID]
	no, yes := false, true
	for i := range detail.Attributes {
		a := &detail.Attributes[i]
		if model == nil {
			a.Usable, a.UsableReason = &no, "object_policy_missing"
			continue
		}
		// Mirrors the query planner's attribute()/maskedOutput() rules.
		ont, exists := model.Attributes[a.ID]
		switch {
		case !exists:
			a.Usable, a.UsableReason = &no, "not_published"
		case ont.Mask != "" && cubeHasID(model.Policy.AttributeIDs, a.ID):
			// Readable as a masked detail output column only — usable, with the
			// restriction spelled out. This matches the planner, which admits
			// masked members as detail outputs and rejects them everywhere else.
			a.Usable, a.UsableReason = &yes, "masked_field_output_only"
		case cubeHasID(model.Policy.AttributeIDs, a.ID):
			a.Usable, a.UsableReason = &yes, ""
		default:
			a.Usable, a.UsableReason = &no, "not_in_read_policy"
		}
	}
	for i := range detail.Metrics {
		m := &detail.Metrics[i]
		if model == nil {
			m.Usable, m.UsableReason = &no, "object_policy_missing"
			continue
		}
		if ok, reason := cubeMetricUsable(model, m.ID); ok {
			m.Usable, m.UsableReason = &yes, ""
		} else {
			m.Usable, m.UsableReason = &no, reason
		}
	}
}

// PublishedCatalogForCaller returns the published catalog the signed-in caller
// may view, without requiring an agent domain binding. It is metadata only
// (domains and object counts, never object rows, SQL or physical bindings) and
// rechecks the same per-domain grants as kg_catalog. The knowledge-base chat
// path uses it to answer questions about published domains truthfully; an
// empty domains list means "every domain in the publication", still intersected
// with the caller's grants.
func (e *Engine) PublishedCatalogForCaller(ctx context.Context, tenantID uint64, domains []string, limit int) (*PublishedCatalog, error) {
	view, err := e.LoadPublishedReadView(ctx, tenantID, "")
	if err != nil {
		return nil, err
	}
	scope := append([]string(nil), domains...)
	if len(scope) == 0 {
		scope = make([]string, 0, len(view.state.Domains))
		for _, d := range view.state.Domains {
			scope = append(scope, d.ID)
		}
	}
	catalog, err := e.CatalogPublishedView(ctx, tenantID, "", view, scope, "", "", limit, 0)
	if err != nil || catalog == nil {
		return catalog, err
	}
	// The tool-less path cannot page a domain's objects, so name them here.
	// This is the same metadata kg_catalog returns per domain, no data rows.
	for i := range catalog.Domains {
		catalog.Domains[i].Objects = view.publishedObjectNames(catalog.Domains[i].ID)
	}
	return catalog, nil
}

// publishedObjectNames returns the sorted published object names of one domain.
func (v *PublishedReadView) publishedObjectNames(domainID string) []string {
	names := make([]string, 0, len(v.objects))
	for _, object := range v.state.Objects {
		if object.DomainID != domainID || object.Status != ObjectPublished {
			continue
		}
		if published, ok := v.objects[object.ID]; !ok || published.Status != ObjectPublished {
			continue
		}
		names = append(names, object.Name)
	}
	sort.Strings(names)
	return names
}
