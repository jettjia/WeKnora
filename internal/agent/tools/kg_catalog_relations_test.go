package tools

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

// Listing a domain's relations used to require one kg_catalog call per object:
// the 12-object supply-chain domain cost 15 calls / 83s, and the long list still
// rendered incompletely. includeRelations answers it in one call.
func TestKgCatalogListsDomainRelationsInOneCall(t *testing.T) {
	f := newKgPublishedFixture(t, false)
	f.publish(t)

	run := NewKgPublishedTools(f.ctx, kgPublishedTenant, []string{f.domain.ID}, nil)
	require.True(t, run.Available())

	// Without the flag the response stays a paged object list.
	out := publishedToolOutput(t, run.Tool(ToolKgCatalog), f.ctx, `{"domainId":"`+f.domain.ID+`"}`)
	require.NotContains(t, out, "relations", "relation listing is opt-in, not a payload regression")
	require.NotEmpty(t, out["objects"])

	out = publishedToolOutput(t, run.Tool(ToolKgCatalog), f.ctx,
		`{"domainId":"`+f.domain.ID+`","includeRelations":true}`)
	relations, ok := out["relations"].([]any)
	require.True(t, ok, "includeRelations must return a relation list: %v", out)
	require.NotEmpty(t, relations, "the fixture publishes a relation")
	require.EqualValues(t, len(relations), out["counts"].(map[string]any)["relations"])

	// Only published relations with both endpoints in the bound domain appear.
	for _, raw := range relations {
		relation := raw.(map[string]any)
		require.Equal(t, "订单", relation["fromObject"])
		require.Equal(t, "客户", relation["toObject"])
		require.NotEmpty(t, relation["id"])
	}
}

// An unknown domain still fails closed with includeRelations set.
func TestKgCatalogDomainRelationsRejectsUnboundDomain(t *testing.T) {
	f := newKgPublishedFixture(t, false)
	f.publish(t)

	run := NewKgPublishedTools(f.ctx, kgPublishedTenant, []string{f.domain.ID}, nil)
	result, err := run.Tool(ToolKgCatalog).Execute(f.ctx,
		json.RawMessage(`{"domainId":"not-a-domain","includeRelations":true}`))
	require.NoError(t, err)
	require.False(t, result.Success, "includeRelations must not widen an unknown domain")
}
