package ontology

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

// The knowledge-base chat path has no agent domain binding, so it asks the
// engine for the caller's published catalog directly. The answer must still be
// bounded by the same per-domain grants as kg_catalog: metadata only, never
// "the whole workspace" when the caller can see part of it.
func TestPublishedCatalogForCallerScopesToGrants(t *testing.T) {
	e, r, st := publishedTestEngine(t)
	e.cfg.EnforceDomainGrants = true
	st.Domains = append(st.Domains, Domain{ID: "hr", TenantID: publishedTestTenant, Name: "人力域", Status: StatusActive})
	st.Objects = append(st.Objects, Object{ID: "employee", TenantID: publishedTestTenant, DomainID: "hr", Name: "员工", Status: ObjectPublished})
	require.NoError(t, r.DB().Create(&st.Domains[1]).Error)
	publishedTestVersion(t, r, st, "catalog-v1")

	base := context.Background()
	adminCtx := types.WithCaller(base, types.Caller{TenantID: publishedTestTenant, UserID: "admin", Role: types.TenantRoleAdmin})
	all, err := e.PublishedCatalogForCaller(adminCtx, publishedTestTenant, nil, 50)
	require.NoError(t, err)
	require.Len(t, all.Domains, 2)
	require.Equal(t, 2, all.Total)
	require.Nil(t, all.ScopedTo, "an unrestricted caller must not be told the view is narrowed")
	byName := map[string]int{}
	for _, d := range all.Domains {
		byName[d.Name] = d.ObjectCount
	}
	require.Equal(t, 2, byName["销售域"])
	require.Equal(t, 1, byName["人力域"])

	viewerCtx := types.WithCaller(base, types.Caller{TenantID: publishedTestTenant, UserID: "viewer", Role: types.TenantRoleViewer})
	_, err = e.PublishedCatalogForCaller(viewerCtx, publishedTestTenant, nil, 50)
	require.ErrorIs(t, err, ErrForbidden, "no grant means no catalog at all")

	_, err = e.CreateGrant(base, publishedTestTenant, "admin", &Grant{
		DomainID: "sales", SubjectType: SubjectUser, SubjectID: "viewer", SubjectName: "viewer", Role: GrantViewer,
	})
	require.NoError(t, err)

	narrow, err := e.PublishedCatalogForCaller(viewerCtx, publishedTestTenant, nil, 50)
	require.NoError(t, err)
	require.Len(t, narrow.Domains, 1)
	require.Equal(t, "销售域", narrow.Domains[0].Name)
	require.NotNil(t, narrow.ScopedTo)
	require.EqualValues(t, 2, narrow.ScopedTo.PublishedDomains)
	require.EqualValues(t, 1, narrow.ScopedTo.VisibleDomains)

	// An @mentioned domain still narrows what the turn may cite.
	scoped, err := e.PublishedCatalogForCaller(viewerCtx, publishedTestTenant, []string{"hr"}, 50)
	require.ErrorIs(t, err, ErrForbidden, "an ungranted mentioned domain cannot be read")
	scoped, err = e.PublishedCatalogForCaller(viewerCtx, publishedTestTenant, []string{"sales"}, 50)
	require.NoError(t, err)
	require.Len(t, scoped.Domains, 1)
}
