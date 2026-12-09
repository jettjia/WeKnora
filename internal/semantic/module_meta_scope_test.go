package semantic

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

// CubeMetaForUser feeds the agent tools. It must return workspace-local model
// names, otherwise filterBoundCubes drops every bound model because Cube emits
// t<tenant>_<slug> while agents store <slug>.
func TestCubeMetaForUserMapsNamespacedCubeBackToWorkspaceSlug(t *testing.T) {
	e, fake := newTestEngine(t)
	ctx := context.Background()
	seedTenantTopology(t, e)

	group, err := e.CreateGroup(ctx, "u1", 1, &DataGroup{Name: "sales", Title: "Sales"})
	require.NoError(t, err)
	require.NoError(t, e.repo.ReplaceGroupMembers(ctx, 1, group.ID, []string{"u1"}))

	model := seedConnectionAndModel(t, e, 1, testDraftYAML, []string{"sales"}, "")
	fake.setMeasures(CubeName(1, model.Name), 1)
	_, err = e.Publish(ctx, "u1", 1, model.ID, "test")
	require.NoError(t, err)

	mu.Lock()
	old := engine
	engine = e
	mu.Unlock()
	t.Cleanup(func() {
		mu.Lock()
		engine = old
		mu.Unlock()
	})

	meta, err := CubeMetaForUser(ctx, 1, "u1")
	require.NoError(t, err)
	require.Len(t, meta.Cubes, 1)
	require.Equal(t, model.Name, meta.Cubes[0].Name)
	require.Equal(t, "orders", meta.Cubes[0].Name)
}
