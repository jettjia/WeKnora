package ontology

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestDBReadPublishedObjectAmbiguityRejectsBeforeSource(t *testing.T) {
	e, r, st := publishedTestEngine(t)
	st.Objects[0].Alias = "Collision"
	st.Objects[1].Name = "Collision"
	v := publishedTestVersion(t, r, st, "collision")
	view, err := e.LoadPublishedReadView(context.Background(), publishedTestTenant, v.ID)
	require.NoError(t, err)
	_, err = e.QueryPublishedView(context.Background(), publishedTestTenant, "reader", view, "Collision", nil, 5, nil)
	require.ErrorIs(t, err, ErrInvalid)
	_, err = e.TracePublishedView(context.Background(), publishedTestTenant, view, "Collision", "customer", nil)
	require.ErrorIs(t, err, ErrInvalid)
	_, err = e.SubgraphPublishedView(context.Background(), publishedTestTenant, view, "Collision", 1, nil)
	require.ErrorIs(t, err, ErrInvalid)
	exact, ok, err := view.findObject("order", map[string]bool{"sales": true})
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, "order", exact.ID)
	scoped, ok, err := view.findObject("Collision", map[string]bool{})
	require.NoError(t, err)
	require.False(t, ok)
	require.Empty(t, scoped.ID)
}

func TestDBReadImportUsesCurrentUniqueEvidenceBeforeWrites(t *testing.T) {
	for _, tc := range []struct {
		name, structure string
		tables          []string
	}{
		{"duplicate_schema", `[{"schema":"business","name":"safe","columns":[{"name":"title"}]},{"schema":"business","name":"records","columns":[{"name":"title"}]},{"schema":"decoy","name":"records","columns":[{"name":"title"}]}]`, []string{"safe", "records"}},
		{"missing", `[{"schema":"business","name":"safe","columns":[{"name":"title"}]}]`, []string{"safe", "gone"}},
		{"invalid_schema", `[{"schema":"business ","name":"records","columns":[{"name":"title"}]}]`, []string{"records"}},
		{"duplicate_selection", `[{"schema":"business","name":"records","columns":[{"name":"title"}]}]`, []string{"records", "records"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, r := newTestEngine(t)
			ctx := context.Background()
			d, err := e.CreateDomain(ctx, 1, "tester", &Domain{Name: "import-domain"})
			require.NoError(t, err)
			c := &Connection{ID: newID(), TenantID: 1, Name: "source", Kind: ConnKindDB, DBType: "postgres", Database: "catalog", StructureSnapshot: types.JSON(tc.structure)}
			require.NoError(t, r.CreateConnection(ctx, c))
			_, err = e.AiDraft(ctx, 1, "tester", d.ID, c.ID, tc.tables)
			require.Error(t, err)
			objects, err := r.ListObjects(ctx, 1, d.ID)
			require.NoError(t, err)
			require.Empty(t, objects, "all selected tables must prevalidate before any draft write")
		})
	}
}
