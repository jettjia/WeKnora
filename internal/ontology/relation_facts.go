package ontology

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// RelationFactQuery is a single-hop foreign-key fact query between two published
// objects. Filters identify one row of the relation's from-object; the target
// rows are read through the same governed SQL path as kg_query_sql.
type RelationFactQuery struct {
	RelationID string            `json:"relationId"`
	Filters    map[string]string `json:"filters,omitempty"`
	Limit      int               `json:"limit,omitempty"`
}

// QueryRelationFacts resolves exactly one declared FK relation and returns the
// target-side rows for one source row. Multi-hop, junction, API/derived and
// non-DB relations remain unsupported and fail with an explicit explanation.
func (e *Engine) QueryRelationFacts(ctx context.Context, tenantID uint64, userID string, view *PublishedReadView, q RelationFactQuery, scope []string) (*QueryResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	start := time.Now()
	if view == nil || strings.TrimSpace(q.RelationID) == "" {
		return nil, invalidInput("关系事实查询缺少 relationId")
	}
	ids, err := e.PublishedDomainScope(ctx, tenantID, userID, view, scope)
	if err != nil {
		return nil, err
	}
	allowed := make(map[string]bool, len(ids))
	for _, id := range ids {
		allowed[id] = true
	}
	var rel *Relation
	for i := range view.state.Relations {
		if view.state.Relations[i].ID == q.RelationID {
			rel = &view.state.Relations[i]
			break
		}
	}
	if rel == nil {
		return nil, invalidInput("发布版本中没有关系「%s」", q.RelationID)
	}
	if rel.Status != ObjectPublished {
		return nil, invalidInput("关系「%s」尚未发布", rel.Name)
	}
	if !allowed[rel.DomainID] {
		return nil, forbidden("关系不在当前业务域授权范围内")
	}
	from, fromOK := view.objects[rel.FromObjectID]
	to, toOK := view.objects[rel.ToObjectID]
	if !fromOK || !toOK || !allowed[from.DomainID] || !allowed[to.DomainID] {
		return nil, forbidden("关系端点不在当前业务域授权范围内")
	}
	if rel.ViaType != "fk" {
		return nil, invalidInput("关系「%s」的类型是 %s，没有物理外键路径：它只能用于模型导航，不能查询实例事实", rel.Name, rel.ViaType)
	}
	pairs, ok := viaPairs(rel.ViaNote)
	if !ok || len(pairs) == 0 {
		return nil, invalidInput("关系「%s」缺少可解析的外键路径（需要 table.column → table.column），无法查询实例事实", rel.Name)
	}

	fromAttrs, err := e.publishedQueryAttributes(ctx, tenantID, view, from.ID)
	if err != nil {
		return nil, err
	}
	toAttrs, err := e.publishedQueryAttributes(ctx, tenantID, view, to.ID)
	if err != nil {
		return nil, err
	}
	for i := range fromAttrs {
		if fromAttrs[i].ObjectID == "" {
			fromAttrs[i].ObjectID = from.ID
		}
	}
	for i := range toAttrs {
		if toAttrs[i].ObjectID == "" {
			toAttrs[i].ObjectID = to.ID
		}
	}
	if err := e.guardPublishedStructureDrift(ctx, tenantID, view, []string{from.ID, to.ID}); err != nil {
		return nil, err
	}

	type link struct {
		source Attribute
		target Attribute
	}
	links := make([]link, 0, len(pairs))
	for _, pair := range pairs {
		source, sourceOK := attributeForColumn(fromAttrs, viaColumnName(pair[0].Column))
		target, targetOK := attributeForColumn(toAttrs, viaColumnName(pair[1].Column))
		if !sourceOK || !targetOK {
			// ViaNote may list the target side first for a relation authored in
			// the opposite direction. Match by column before rejecting.
			source, sourceOK = attributeForColumn(fromAttrs, viaColumnName(pair[1].Column))
			target, targetOK = attributeForColumn(toAttrs, viaColumnName(pair[0].Column))
		}
		if !sourceOK || !targetOK {
			return nil, invalidInput("关系「%s」的外键列无法映射到两端属性，无法查询实例事实", rel.Name)
		}
		links = append(links, link{source: source, target: target})
	}

	fromResolver := func(ctx context.Context, tenantID uint64, _ string, attrs []Attribute) (*resolvedObjectQueryConnection, error) {
		return e.publishedQueryConnectionFor(ctx, tenantID, view, from.Name, attrs)
	}
	toResolver := func(ctx context.Context, tenantID uint64, _ string, attrs []Attribute) (*resolvedObjectQueryConnection, error) {
		return e.publishedQueryConnectionFor(ctx, tenantID, view, to.Name, attrs)
	}
	fromResolved, err := fromResolver(ctx, tenantID, from.Name, fromAttrs)
	if err != nil {
		return nil, err
	}
	toResolved, err := toResolver(ctx, tenantID, to.Name, toAttrs)
	if err != nil {
		return nil, err
	}
	if fromResolved.Connection == nil || fromResolved.Connection.Kind != ConnKindDB ||
		toResolved.Connection == nil || toResolved.Connection.Kind != ConnKindDB {
		return nil, invalidInput("关系「%s」的端点不是数据库连接：关系事实查询只支持数据库外键，其他连接只能用于模型导航", rel.Name)
	}

	// Resolve one source row. Two rows means the caller's filters are ambiguous;
	// silently taking the first would produce a wrong related set.
	sourceLimit := 2
	source, err := e.executeResolvedObjectQuery(ctx, tenantID, from.Name, fromAttrs, q.Filters, sourceLimit, fromResolver)
	if err != nil {
		return nil, err
	}
	if len(source.Rows) == 0 {
		return nil, invalidInput("关系「%s」的起点对象「%s」没有匹配行，请检查过滤条件", rel.Name, from.Name)
	}
	if len(source.Rows) > 1 {
		return nil, invalidInput("关系「%s」的起点过滤匹配了多行，请缩小到一个「%s」实例后再查询", rel.Name, from.Name)
	}
	targetFilters := map[string]string{}
	for _, pair := range links {
		value, exists := source.Rows[0][bindColumnOf(pair.source.Bind)]
		if !exists || value == nil {
			return nil, invalidInput("关系「%s」的起点行缺少外键列「%s」", rel.Name, pair.source.Name)
		}
		targetFilters[pair.target.Name] = fmt.Sprint(value)
	}

	limit := q.Limit
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	result, err := e.executeResolvedObjectQuery(ctx, tenantID, to.Name, toAttrs, targetFilters, limit, toResolver)
	if err != nil {
		return nil, err
	}
	// Recheck both domains after the source read so a revoke during the call
	// discards the result instead of returning it under a stale grant.
	if _, err := e.PublishedDomainScope(ctx, tenantID, userID, view, []string{from.DomainID, to.DomainID}); err != nil {
		return nil, forbidden("查询期间关系端点业务域已删除或访问权限已撤销，结果已丢弃")
	}
	result.Fields = relationFields(view, toAttrs, result.Columns)
	result.SQL = ""
	result.Source = fmt.Sprintf("关系 %s · %s → %s", rel.Name, from.Name, to.Name)
	result.Elapsed = time.Since(start).String()
	return result, nil
}

// viaColumnName keeps only the physical column. parseViaPair splits on the
// first dot, so a three-part note arrives as Column="orders.order_id".
func viaColumnName(column string) string {
	parts := strings.Split(column, ".")
	return parts[len(parts)-1]
}

func attributeForColumn(attrs []Attribute, column string) (Attribute, bool) {
	var found Attribute
	count := 0
	for _, attr := range attrs {
		if bindColumnOf(attr.Bind) != column {
			continue
		}
		found = attr
		count++
	}
	return found, count == 1
}

func relationFields(view *PublishedReadView, attrs []Attribute, columns []string) []QueryField {
	byColumn := map[string]Attribute{}
	for _, attr := range attrs {
		byColumn[bindColumnOf(attr.Bind)] = attr
	}
	fields := make([]QueryField, 0, len(columns))
	for _, column := range columns {
		attr, ok := byColumn[column]
		if !ok {
			continue
		}
		field := QueryField{ID: attr.ID, Name: attr.Name, Object: view.objects[attr.ObjectID].Name,
			Kind: "attribute", Type: attr.Type, Note: attr.Note, Mask: attr.Mask}
		if attr.VocabID != "" {
			for _, term := range view.state.Terms {
				if term.VocabularyID == attr.VocabID {
					field.EnumValues = append(field.EnumValues, term.Label)
				}
			}
		}
		fields = append(fields, field)
	}
	return fields
}
