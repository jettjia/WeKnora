package service

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/ontology"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

// "All domains" used to be stored as a snapshot of domain IDs. An agent saved
// that way silently lost every domain published afterwards, and the editor
// redisplayed the binding as "selected". The mode is now persisted and resolved
// against the current publication at run time.
func TestKgModeAllFollowsLaterPublications(t *testing.T) {
	eng, ctx, object := servicePublishedFixture(t)
	servicePublish(t, eng, ctx)

	// A second domain published later must become visible without resaving.
	second, err := eng.CreateDomain(ctx, servicePublishedTenant, "admin",
		&ontology.Domain{Name: "后发布的域", Status: ontology.StatusActive})
	require.NoError(t, err)
	_, err = eng.CreateObject(ctx, servicePublishedTenant, "admin",
		&ontology.Object{DomainID: second.ID, Name: "新对象"})
	require.NoError(t, err)
	servicePublish(t, eng, ctx)

	// The stored list still names only the first domain, as a pre-fix row would.
	config := &types.AgentConfig{
		KgMode:    types.KgModeAll,
		KgDomains: []string{object.DomainID},
	}
	registry := serviceKGRegistry(t, ctx, config)
	tool, err := registry.GetTool(tools.ToolKgCatalog)
	require.NoError(t, err)
	result, err := tool.Execute(ctx, json.RawMessage(`{}`))
	require.NoError(t, err)
	require.True(t, result.Success, result.Error)

	var out map[string]any
	require.NoError(t, json.Unmarshal([]byte(result.Output), &out))
	ids := map[string]bool{}
	for _, raw := range out["domains"].([]any) {
		ids[raw.(map[string]any)["id"].(string)] = true
	}
	require.True(t, ids[second.ID], "a later publication must be visible under an all-domains binding")
	require.True(t, ids[object.DomainID])
	require.NotContains(t, out, "scopedTo", "all-domains must not be reported as narrowed")
}

// A pinned list keeps its historical meaning: only the named domains.
func TestKgModeSelectedStaysPinned(t *testing.T) {
	eng, ctx, object := servicePublishedFixture(t)
	servicePublish(t, eng, ctx)

	second, err := eng.CreateDomain(ctx, publishedServiceTenant(), "admin",
		&ontology.Domain{Name: "另一个域", Status: ontology.StatusActive})
	require.NoError(t, err)
	_, err = eng.CreateObject(ctx, publishedServiceTenant(), "admin",
		&ontology.Object{DomainID: second.ID, Name: "对象二"})
	require.NoError(t, err)
	servicePublish(t, eng, ctx)

	config := &types.AgentConfig{
		KgMode:    types.KgModeSelected,
		KgDomains: []string{object.DomainID},
	}
	registry := serviceKGRegistry(t, ctx, config)
	tool, err := registry.GetTool(tools.ToolKgCatalog)
	require.NoError(t, err)
	result, err := tool.Execute(ctx, json.RawMessage(`{}`))
	require.NoError(t, err)
	require.True(t, result.Success, result.Error)

	var out map[string]any
	require.NoError(t, json.Unmarshal([]byte(result.Output), &out))
	require.EqualValues(t, 1, out["total"], "a selected binding must not widen")
	id := out["domains"].([]any)[0].(map[string]any)["id"]
	require.Equal(t, object.DomainID, id)
}

func publishedServiceTenant() uint64 { return servicePublishedTenant }

// The expansion must never invent access when no publication exists yet.
func TestKgModeAllFallsBackToStoredList(t *testing.T) {
	eng, ctx, object := servicePublishedFixture(t)
	_ = eng // deliberately not published

	config := &types.AgentConfig{
		KgMode:    types.KgModeAll,
		KgDomains: []string{object.DomainID},
	}
	got := expandKgAllDomains(ctx, servicePublishedTenant, config)
	require.Equal(t, []string{object.DomainID}, got, "no publication means no expansion")
}

// Agents written before the mode existed keep the list as authoritative.
func TestKgModeUnsetKeepsStoredList(t *testing.T) {
	eng, ctx, object := servicePublishedFixture(t)
	servicePublish(t, eng, ctx)

	config := &types.AgentConfig{KgDomains: []string{object.DomainID}}
	got := expandKgAllDomains(ctx, servicePublishedTenant, config)
	require.Equal(t, []string{object.DomainID}, got)
	_ = context.Background()
}