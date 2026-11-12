package ontology

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

// includeRelations answers "list this domain's relations" in one read. Both
// endpoints must be published objects of that same domain: a relation that
// points outside the requested domain would widen a deliberately narrow query.
func TestPublishedDomainRelationsStayInsideDomainAndPublication(t *testing.T) {
	e, r, st := publishedTestEngine(t)
	// A second domain, plus three relations that must not appear:
	//  - one owned by the other domain,
	//  - one in the requested domain pointing outside it,
	//  - one draft relation inside the requested domain.
	st.Domains = append(st.Domains, Domain{ID: "outside", TenantID: publishedTestTenant, Name: "外部域", Status: StatusActive})
	st.Objects = append(st.Objects, Object{ID: "outsider", TenantID: publishedTestTenant, DomainID: "outside", Name: "外部对象", Status: ObjectPublished})
	st.Relations = append(st.Relations,
		Relation{ID: "rel-outside", TenantID: publishedTestTenant, DomainID: "outside", Name: "外部关系", FromObjectID: "outsider", ToObjectID: "outsider", Status: ObjectPublished},
		Relation{ID: "rel-cross", TenantID: publishedTestTenant, DomainID: "sales", Name: "跨域关系", FromObjectID: "order", ToObjectID: "outsider", Status: ObjectPublished},
		Relation{ID: "rel-draft", TenantID: publishedTestTenant, DomainID: "sales", Name: "草稿关系", FromObjectID: "order", ToObjectID: "customer", Status: ObjectDraft},
	)
	v := publishedTestVersion(t, r, st, "relations-v1")
	view, err := e.LoadPublishedReadView(context.Background(), publishedTestTenant, v.ID)
	require.NoError(t, err)

	allowed := map[string]bool{}
	for _, d := range st.Domains {
		allowed[d.ID] = true
	}
	relations := view.publishedDomainRelations("sales", allowed)
	names := map[string]bool{}
	for _, relation := range relations {
		names[relation.Name] = true
	}
	require.True(t, names[st.Relations[0].Name], "the published intra-domain relation must be listed")
	require.False(t, names["外部关系"], "another domain's relation must not be listed")
	require.False(t, names["跨域关系"], "a relation leaving the domain must not be listed")
	require.False(t, names["草稿关系"], "an unpublished relation must not be listed")
}
