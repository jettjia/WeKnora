package tools

import (
	"encoding/json"
	"testing"

	"github.com/Tencent/WeKnora/internal/ontology"
	"github.com/stretchr/testify/require"
)

// The catalog is scoped by the agent's ontology binding, not by what the
// publication contains. A run bound to one domain must see exactly that domain
// even when the publication carries many; a run bound to several sees all of
// them. Reading "only one domain" as a projection defect was a misdiagnosis:
// the publication held five, the agent was bound to one.
func TestKgCatalogScopesToAgentDomainBinding(t *testing.T) {
	f := newKgPublishedFixture(t, false)

	// Second domain with its own published object.
	other, err := f.eng.CreateDomain(f.ctx, kgPublishedTenant, "admin",
		&ontology.Domain{Name: "供应链域", Status: ontology.StatusActive})
	require.NoError(t, err)
	otherObject, err := f.eng.CreateObject(f.ctx, kgPublishedTenant, "admin",
		&ontology.Object{DomainID: other.ID, Name: "物料"})
	require.NoError(t, err)
	_, err = f.eng.CreateAttribute(f.ctx, kgPublishedTenant, "admin",
		&ontology.Attribute{ObjectID: otherObject.ID, Name: "编码", Type: ontology.AttrString})
	require.NoError(t, err)
	f.publish(t)

	// Bound to one domain: the catalog must not leak the other.
	single := NewKgPublishedTools(f.ctx, kgPublishedTenant, []string{f.domain.ID}, nil)
	require.True(t, single.Available())
	out := publishedToolOutput(t, single.Tool(ToolKgCatalog), f.ctx, `{}`)
	require.EqualValues(t, 1, out["total"], "a single-domain binding must return exactly one domain")
	for _, raw := range out["domains"].([]any) {
		require.Equal(t, f.domain.ID, raw.(map[string]any)["id"])
	}

	// Bound to both: the same publication yields both domains, so the binding —
	// not the projection — is what limits the answer.
	both := NewKgPublishedTools(f.ctx, kgPublishedTenant, []string{f.domain.ID, other.ID}, nil)
	require.True(t, both.Available())
	out = publishedToolOutput(t, both.Tool(ToolKgCatalog), f.ctx, `{}`)
	require.EqualValues(t, 2, out["total"], "a two-domain binding must return both domains")
	ids := map[string]bool{}
	for _, raw := range out["domains"].([]any) {
		ids[raw.(map[string]any)["id"].(string)] = true
	}
	require.True(t, ids[f.domain.ID] && ids[other.ID])
}

// Object counts per domain come from the pinned publication, independently of
// which domains the caller may read.
func TestKgCatalogObjectCountsComeFromPublication(t *testing.T) {
	f := newKgPublishedFixture(t, false)
	f.publish(t)

	run := NewKgPublishedTools(f.ctx, kgPublishedTenant, []string{f.domain.ID}, nil)
	require.True(t, run.Available())
	out := publishedToolOutput(t, run.Tool(ToolKgCatalog), f.ctx, `{}`)
	domains := out["domains"].([]any)
	require.Len(t, domains, 1)
	entry := domains[0].(map[string]any)
	// The fixture publishes 订单 and 客户.
	require.EqualValues(t, 2, entry["objectCount"])
}

// An unknown domainId is a not-found, never a silent fallback to everything.
func TestKgCatalogRejectsUnboundDomain(t *testing.T) {
	f := newKgPublishedFixture(t, false)
	f.publish(t)

	run := NewKgPublishedTools(f.ctx, kgPublishedTenant, []string{f.domain.ID}, nil)
	result, err := run.Tool(ToolKgCatalog).Execute(f.ctx, json.RawMessage(`{"domainId":"not-a-domain"}`))
	require.NoError(t, err)
	require.False(t, result.Success, "an unbound domain must not widen access")
}
// A narrowed binding must be stated in the payload, otherwise the model reports
// the visible subset as the whole system (the "only one domain exists" answers).
func TestKgCatalogReportsScopeWhenBindingIsNarrow(t *testing.T) {
	f := newKgPublishedFixture(t, false)
	other, err := f.eng.CreateDomain(f.ctx, kgPublishedTenant, "admin",
		&ontology.Domain{Name: "供应链域", Status: ontology.StatusActive})
	require.NoError(t, err)
	_, err = f.eng.CreateObject(f.ctx, kgPublishedTenant, "admin",
		&ontology.Object{DomainID: other.ID, Name: "物料"})
	require.NoError(t, err)
	f.publish(t)

	narrow := NewKgPublishedTools(f.ctx, kgPublishedTenant, []string{f.domain.ID}, nil)
	out := publishedToolOutput(t, narrow.Tool(ToolKgCatalog), f.ctx, `{}`)
	scoped, ok := out["scopedTo"].(map[string]any)
	require.True(t, ok, "a narrowed catalog must say so: %v", out)
	require.EqualValues(t, 2, scoped["publishedDomains"])
	require.EqualValues(t, 1, scoped["visibleDomains"])
	require.Equal(t, false, scoped["complete"])

	// A binding covering the whole publication carries no scope marker.
	full := NewKgPublishedTools(f.ctx, kgPublishedTenant, []string{f.domain.ID, other.ID}, nil)
	out = publishedToolOutput(t, full.Tool(ToolKgCatalog), f.ctx, `{}`)
	require.NotContains(t, out, "scopedTo", "a complete catalog must not imply a limit")
}
