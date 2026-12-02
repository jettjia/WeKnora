package semantic

import (
	"regexp"
	"strings"

	cubeclient "github.com/Tencent/WeKnora/internal/semantic/cubeclient"
)

// cubeRefPattern finds identifiers in Cube SQL / YAML strings. References to
// a model/member look like "model.member" or "{model}" (Cube's templating
// form), so only identifiers followed by "." or wrapped in braces are
// rewritten. Free-standing words in SQL (e.g. table or column names) stay
// untouched.
var cubeRefPattern = regexp.MustCompile(`[A-Za-z_][A-Za-z0-9_]*`)

// rewriteCubeRefs replaces model identifiers in a Cube SQL/string expression.
// It performs a single pass so a generated name (t1_orders) cannot be
// rewritten again by another mapping entry (orders).
func rewriteCubeRefs(text string, mapping map[string]string) string {
	if len(mapping) == 0 {
		return text
	}
	matches := cubeRefPattern.FindAllStringIndex(text, -1)
	if len(matches) == 0 {
		return text
	}
	var b strings.Builder
	last := 0
	for _, loc := range matches {
		start, end := loc[0], loc[1]
		b.WriteString(text[last:start])
		token := text[start:end]
		repl, hit := mapping[token]
		prev := byte(0)
		if start > 0 {
			prev = text[start-1]
		}
		next := byte(0)
		if end < len(text) {
			next = text[end]
		}
		if hit && (next == '.' || prev == '{' || next == '}') {
			b.WriteString(repl)
		} else {
			b.WriteString(token)
		}
		last = end
	}
	b.WriteString(text[last:])
	return b.String()
}

// rewriteValue applies rewriteCubeRefs to every string inside a YAML Extra
// value (maps, slices and scalars), preserving structure and non-string keys.
func rewriteValue(v interface{}, mapping map[string]string) interface{} {
	switch tv := v.(type) {
	case string:
		return rewriteCubeRefs(tv, mapping)
	case map[string]interface{}:
		out := make(map[string]interface{}, len(tv))
		for k, val := range tv {
			out[rewriteCubeRefs(k, mapping)] = rewriteValue(val, mapping)
		}
		return out
	case []interface{}:
		out := make([]interface{}, len(tv))
		for i, val := range tv {
			out[i] = rewriteValue(val, mapping)
		}
		return out
	default:
		return v
	}
}

func rewriteMembers(items []MemberDef, mapping map[string]string) {
	for i := range items {
		items[i].SQL = rewriteCubeRefs(items[i].SQL, mapping)
		if items[i].Extra != nil {
			items[i].Extra = rewriteValue(items[i].Extra, mapping).(map[string]interface{})
		}
		items[i].Name = rewriteCubeRefs(items[i].Name, mapping)
	}
}

func rewriteJoins(items []JoinDef, mapping map[string]string) {
	for i := range items {
		items[i].SQL = rewriteCubeRefs(items[i].SQL, mapping)
		if items[i].Extra != nil {
			items[i].Extra = rewriteValue(items[i].Extra, mapping).(map[string]interface{})
		}
	}
}

func rewriteDocRefs(doc *ModelDoc, mapping map[string]string) {
	if len(doc.Cubes) > 0 {
		c := &doc.Cubes[0]
		c.SQL = rewriteCubeRefs(c.SQL, mapping)
		rewriteJoins(c.Joins, mapping)
		rewriteMembers(c.Measures, mapping)
		rewriteMembers(c.Dimensions, mapping)
		rewriteMembers(c.Segments, mapping)
		for i := range c.PreAggregations {
			if rewritten, ok := rewriteValue(c.PreAggregations[i], mapping).(map[string]interface{}); ok {
				c.PreAggregations[i] = rewritten
			}
		}
		if c.Extra != nil {
			c.Extra = rewriteValue(c.Extra, mapping).(map[string]interface{})
		}
	} else if len(doc.Views) > 0 {
		v := &doc.Views[0]
		if v.Extra != nil {
			v.Extra = rewriteValue(v.Extra, mapping).(map[string]interface{})
		}
	}
}

// NamespaceModelDoc converts a tenant-local draft YAML doc into the shape
// Cube compiles globally. The identity name and join target names become
// t<tenantID>_<slug>, and all their references inside SQL/Extra are rewritten
// in one pass. Nothing is mutated in place beyond doc; DraftYAML is not
// modified.
func NamespaceModelDoc(doc *ModelDoc, tenantID uint64) error {
	if len(doc.Cubes) == 1 {
		c := &doc.Cubes[0]
		mapping := map[string]string{c.Name: CubeName(tenantID, c.Name)}
		for i := range c.Joins {
			mapping[c.Joins[i].Name] = CubeName(tenantID, c.Joins[i].Name)
		}
		c.Name = mapping[c.Name]
		for i := range c.Joins {
			c.Joins[i].Name = mapping[c.Joins[i].Name]
		}
		rewriteDocRefs(doc, mapping)
		return nil
	} else if len(doc.Views) == 1 {
		v := &doc.Views[0]
		mapping := map[string]string{v.Name: CubeName(tenantID, v.Name)}
		v.Name = mapping[v.Name]
		rewriteDocRefs(doc, mapping)
		return nil
	}
	return invalidInput("模型 YAML 必须且只能定义一个 cube 或 view")
}

// UnnamespaceModelDoc converts a namespaced published doc back into the
// tenant-local form used for editing / rollback. Mixed docs (namespaced
// identity + legacy join targets) are normalized, so unnamespace→namespace
// is idempotent.
func UnnamespaceModelDoc(doc *ModelDoc, tenantID uint64) error {
	if len(doc.Cubes) == 1 {
		c := &doc.Cubes[0]
		mapping := map[string]string{}
		if tenant, slug, ok := SplitCubeName(c.Name); ok && tenant == tenantID {
			mapping[c.Name] = slug
		}
		for _, j := range c.Joins {
			if tenant, slug, ok := SplitCubeName(j.Name); ok && tenant == tenantID {
				mapping[j.Name] = slug
			}
		}
		if len(mapping) == 0 {
			return nil
		}
		if slug, ok := mapping[c.Name]; ok {
			c.Name = slug
		}
		for i := range c.Joins {
			if slug, ok := mapping[c.Joins[i].Name]; ok {
				c.Joins[i].Name = slug
			}
		}
		rewriteDocRefs(doc, mapping)
		return nil
	} else if len(doc.Views) == 1 {
		v := &doc.Views[0]
		if tenant, slug, ok := SplitCubeName(v.Name); ok && tenant == tenantID {
			mapping := map[string]string{v.Name: slug}
			v.Name = slug
			rewriteDocRefs(doc, mapping)
		}
		return nil
	}
	return invalidInput("模型 YAML 必须且只能定义一个 cube 或 view")
}

// NamespaceMemberVisibility rewrites fully qualified member tenants from the
// tenant-local model prefix to the namespaced cube prefix. Unqualified
// entries (Cube's common form inside a single cube) are kept unchanged.
func NamespaceMemberVisibility(vis MemberVisibility, modelSlug, cubeName string) MemberVisibility {
	if vis == nil {
		return vis
	}
	local, namespaced := modelSlug+".", cubeName+"."
	for group, members := range vis {
		for i, name := range members {
			if strings.HasPrefix(name, local) {
				members[i] = namespaced + strings.TrimPrefix(name, local)
			}
		}
		vis[group] = members
	}
	return vis
}

// TranslatePreviewQuery rewrites fully qualified model prefixes from the
// user-facing slug to the generated Cube name. Nested and/or filters and
// order keys are covered too.
func TranslatePreviewQuery(q *PreviewQuery, mapping map[string]string) *PreviewQuery {
	if q == nil || len(mapping) == 0 {
		return q
	}
	out := *q
	out.Measures = translateMembers(q.Measures, mapping)
	out.Dimensions = translateMembers(q.Dimensions, mapping)
	if len(q.TimeDimensions) > 0 {
		out.TimeDimensions = make([]TimeDimension, len(q.TimeDimensions))
		copy(out.TimeDimensions, q.TimeDimensions)
		for i := range out.TimeDimensions {
			out.TimeDimensions[i].Dimension = translatePrefix(q.TimeDimensions[i].Dimension, mapping)
		}
	}
	if len(q.Filters) > 0 {
		out.Filters = translateFilters(q.Filters, mapping)
	}
	if len(q.Order) > 0 {
		out.Order = make(map[string]string, len(q.Order))
		for k, v := range q.Order {
			out.Order[translatePrefix(k, mapping)] = v
		}
	}
	return &out
}

func translateMembers(items []string, mapping map[string]string) []string {
	if len(items) == 0 {
		return items
	}
	out := make([]string, len(items))
	for i, item := range items {
		out[i] = translatePrefix(item, mapping)
	}
	return out
}

func translateFilters(filters []QueryFilter, mapping map[string]string) []QueryFilter {
	if len(filters) == 0 {
		return filters
	}
	out := make([]QueryFilter, len(filters))
	for i, f := range filters {
		out[i] = QueryFilter{
			Member:   translatePrefix(f.Member, mapping),
			Operator: f.Operator,
			Values:   f.Values,
		}
		if len(f.And) > 0 {
			out[i].And = translateFilters(f.And, mapping)
		}
		if len(f.Or) > 0 {
			out[i].Or = translateFilters(f.Or, mapping)
		}
	}
	return out
}

func translatePrefix(member string, mapping map[string]string) string {
	i := strings.Index(member, ".")
	if i < 1 {
		return member
	}
	prefix := member[:i]
	if cube, ok := mapping[prefix]; ok {
		return cube + member[i:]
	}
	return member
}

// MapMetaForTenant returns the /v1/meta entries the caller's workspace owns
// under their tenant-local slugs ("orders" rather than "t10001_orders") and
// rewrites their members the same way. Shared models owned by other
// workspaces keep their generated names: the tenant-local slug can repeat
// across workspaces, so un-prefixed names would be ambiguous to the caller.
func MapMetaForTenant(meta *cubeclient.MetaResponse, tenantID uint64) {
	if meta == nil {
		return
	}
	for i := range meta.Cubes {
		owner, slug, ok := SplitCubeName(meta.Cubes[i].Name)
		if !ok || owner != tenantID {
			continue
		}
		generated := meta.Cubes[i].Name
		meta.Cubes[i].Name = slug
		for _, field := range [][]cubeclient.MetaMember{
			meta.Cubes[i].Measures,
			meta.Cubes[i].Dimensions,
			meta.Cubes[i].Segments,
		} {
			for j := range field {
				field[j].Name = rewriteCubeRefs(field[j].Name, map[string]string{
					generated: slug,
				})
				if field[j].Title != "" {
					field[j].Title = rewriteCubeRefs(field[j].Title, map[string]string{
						generated: slug,
					})
				}
			}
		}
	}
}
