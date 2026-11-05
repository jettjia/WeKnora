package ontology

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestCapabilityDBReadLegacyAndFixedTarget(t *testing.T) {
	ctx := context.Background()
	e, r, d, o, conn := capabilityFixture(t)
	conn.DBType = "postgres"
	conn.Database = "catalog"
	conn.StructureSnapshot = types.JSON(`[{"schema":"business","name":"records","columns":[{"name":"title"}]}]`)
	require.NoError(t, r.SaveConnection(ctx, conn))
	attrs, err := r.ListAttributes(ctx, publishedTestTenant, o.ID)
	require.NoError(t, err)
	binding := PublishedBinding{AttributeID: attrs[0].ID, ConnectionID: conn.ID, ConnectionName: conn.Name, TargetHash: connectionTargetHash(conn)}
	view := &PublishedReadView{tenantID: publishedTestTenant, versionID: "fixed", state: &elementState{}, objects: map[string]Object{o.ID: *o}, domains: map[string]Domain{d.ID: *d}, attributes: map[string][]Attribute{o.ID: attrs}, bindings: map[string]PublishedBinding{attrs[0].ID: binding}}
	_, item, err := e.capabilityObjectDependencies(ctx, publishedTestTenant, "owner", view, o)
	require.NoError(t, err)
	require.Equal(t, "blocked", item.Readiness)
	require.Equal(t, "db_read_target_missing", item.Code)
	binding.DBReadTarget, err = resolveDBReadTarget(conn, attrs)
	require.NoError(t, err)
	view.bindings[attrs[0].ID] = binding
	before, item, err := e.capabilityObjectDependencies(ctx, publishedTestTenant, "owner", view, o)
	require.NoError(t, err)
	require.Equal(t, "ready", item.Readiness)
	conn.StructureSnapshot = types.JSON(`[{"schema":"business","name":"records","columns":[{"name":"title"}]},{"schema":"decoy","name":"records","columns":[{"name":"title"}]}]`)
	require.NoError(t, r.SaveConnection(ctx, conn))
	after, item, err := e.capabilityObjectDependencies(ctx, publishedTestTenant, "owner", view, o)
	require.NoError(t, err)
	require.Equal(t, "ready", item.Readiness, "fixed exact target must not retarget when new same-name schema appears")
	require.NotEqual(t, before, after, "structure change still invalidates CQ evidence")
	_, item, err = e.capabilityObjectDependencies(ctx, publishedTestTenant, "owner", nil, o)
	require.NoError(t, err)
	require.Equal(t, "blocked", item.Readiness)
	require.Equal(t, "table_ambiguous", item.Code, "new workspace capture cannot choose first same-name table")
	conn.StructureSnapshot = types.JSON(`[{"schema":"decoy","name":"records","columns":[{"name":"title"}]}]`)
	require.NoError(t, r.SaveConnection(ctx, conn))
	_, item, err = e.capabilityObjectDependencies(ctx, publishedTestTenant, "owner", view, o)
	require.NoError(t, err)
	require.Equal(t, "blocked", item.Readiness)
	require.Equal(t, "table_missing", item.Code)
}
