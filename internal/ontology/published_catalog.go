package ontology

import (
	"context"
	"sort"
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

type CatalogObject struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Description    string `json:"description,omitempty"`
	AttributeCount int    `json:"attributeCount"`
	MetricCount    int    `json:"metricCount"`
	RelationCount  int    `json:"relationCount"`
}

type CatalogAttr struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Type     string `json:"type"`
	Required bool   `json:"required"`
	Mask     string `json:"mask,omitempty"`
}

type CatalogMetric struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type CatalogRelation struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	FromObjectID string `json:"fromObjectId"`
	FromObject   string `json:"fromObject"`
	ToObjectID   string `json:"toObjectId"`
	ToObject     string `json:"toObject"`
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
		out = append(out, CatalogRelation{ID: r.ID, Name: r.Name, FromObjectID: from.ID, FromObject: from.Name, ToObjectID: to.ID, ToObject: to.Name})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func (v *PublishedReadView) catalogObject(object Object, allowed map[string]bool) CatalogObject {
	metrics := 0
	for _, m := range v.state.Metrics {
		if m.ObjectID == object.ID {
			metrics++
		}
	}
	return CatalogObject{ID: object.ID, Name: object.Name, Description: object.Description,
		AttributeCount: len(v.attributes[object.ID]), MetricCount: metrics, RelationCount: len(v.objectRelations(object.ID, allowed))}
}

func (v *PublishedReadView) catalogObjectDetail(object Object, allowed map[string]bool) *CatalogObjectDetail {
	detail := &CatalogObjectDetail{CatalogObject: v.catalogObject(object, allowed), Attributes: []CatalogAttr{}, Metrics: []CatalogMetric{}, Relations: v.objectRelations(object.ID, allowed)}
	for _, a := range v.attributes[object.ID] {
		detail.Attributes = append(detail.Attributes, CatalogAttr{ID: a.ID, Name: a.Name, Type: a.Type, Required: a.Required, Mask: a.Mask})
	}
	for _, m := range v.state.Metrics {
		if m.ObjectID == object.ID {
			detail.Metrics = append(detail.Metrics, CatalogMetric{ID: m.ID, Name: m.Name})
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
		out = append(out, CatalogRelation{ID: r.ID, Name: r.Name, FromObjectID: from.ID, FromObject: from.Name, ToObjectID: to.ID, ToObject: to.Name})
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
func (e *Engine) CatalogPublishedView(ctx context.Context, tenantID uint64, view *PublishedReadView, scope []string, domainID, objectID string, limit, offset int) (*PublishedCatalog, error) {
	return e.CatalogPublishedViewDetailed(ctx, tenantID, view, scope, domainID, objectID, limit, offset, false)
}

// CatalogPublishedViewDetailed is CatalogPublishedView plus the optional
// domain-wide relation list, so one call can answer "list this domain's
// relations" instead of paging every object.
func (e *Engine) CatalogPublishedViewDetailed(ctx context.Context, tenantID uint64, view *PublishedReadView, scope []string, domainID, objectID string, limit, offset int, includeRelations bool) (*PublishedCatalog, error) {
	allowed, err := e.publishedAllowedDomains(ctx, tenantID, view, scope)
	if err != nil {
		return nil, err
	}
	catalog, err := view.catalog(allowed, domainID, objectID, limit, offset, includeRelations)
	if err != nil || catalog == nil {
		return catalog, err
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
	catalog, err := e.CatalogPublishedView(ctx, tenantID, view, scope, "", "", limit, 0)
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
