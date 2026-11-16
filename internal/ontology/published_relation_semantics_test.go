package ontology

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

// seedRelationshipSemantics gives the fixture's 订单 属于 客户 relation the shape a
// real manifest declares: N:1 over a foreign key.
func seedRelationshipSemantics(st *elementState) {
	st.Relations[0].Cardinality = "N:1"
	st.Relations[0].ViaType = "fk"
	st.Relations[0].ViaNote = "演示库.orders.customer_id → 演示库.customers.id"
}

// A relation must arrive at the agent with enough semantics to use it: which
// way it points, its cardinality, and which columns actually meet.
//
// In the real publication every relation surfaced as a bare name plus two
// endpoints, so when asked how the disaster-recovery chain connects, the model
// wrote "隐含归属", "隐含关联" and invented "一个任务产生一个或多个作业". It could not
// tell 1:N from N:1 and had no join key, which makes the relation unusable for
// querying and encourages hand-waving.
func TestCatalogRelationCarriesCardinalityAndJoinShape(t *testing.T) {
	e, r, st := publishedTestEngine(t)
	seedRelationshipSemantics(st)
	v := publishedTestVersion(t, r, st, "v1")
	view, err := e.LoadPublishedReadView(context.Background(), publishedTestTenant, v.ID)
	require.NoError(t, err)

	relations := view.objectRelations("order", map[string]bool{"sales": true})
	require.NotEmpty(t, relations)
	var placed *CatalogRelation
	for i := range relations {
		if relations[i].Name == "属于" {
			placed = &relations[i]
		}
	}
	require.NotNil(t, placed, "the fixture's 订单 属于 客户 relation must be listed")
	require.Equal(t, "order", placed.FromObjectID)
	require.Equal(t, "customer", placed.ToObjectID)

	// Cardinality and join shape reach the caller; before this they were dropped
	// from the DTO and the model had to guess.
	require.Equal(t, "N:1", placed.Cardinality)
	require.Equal(t, "fk", placed.ViaType)
	require.Equal(t, "orders.customer_id → customers.id", placed.Via)
}

// The join shape names the meeting columns without republishing the physical
// schema: the connection/database prefix is deployment detail, but table.column
// is the one fact a caller needs to join across objects.
func TestRelationViaKeepsColumnsAndDropsSchema(t *testing.T) {
	note := "供应链演示库.po.supplier_number → 供应链演示库.supplier.supplier_code"
	require.Equal(t, "po.supplier_number → supplier.supplier_code", relationViaDisplay("fk", note))

	// A composite key keeps every pair, in order.
	composite := "a.b.one → a.c.one, a.b.two → a.c.two"
	require.Equal(t, "b.one → c.one, b.two → c.two", relationViaDisplay("fk", composite))

	// A declared non-physical relation has no columns to name.
	require.Empty(t, relationViaDisplay("derived", "同物料采购流转(演示关系)"))
	require.Empty(t, relationViaDisplay("fk", ""))
}

// The domain-wide listing must carry the same semantics as the per-object one;
// the two are separate code paths and only one of them was updated at first.
func TestDomainRelationListCarriesRelationshipSemantics(t *testing.T) {
	e, r, st := publishedTestEngine(t)
	seedRelationshipSemantics(st)
	v := publishedTestVersion(t, r, st, "v1")
	view, err := e.LoadPublishedReadView(context.Background(), publishedTestTenant, v.ID)
	require.NoError(t, err)

	relations := view.publishedDomainRelations("sales", map[string]bool{"sales": true})
	found := false
	for _, relation := range relations {
		if relation.ID != st.Relations[0].ID {
			continue
		}
		found = true
		require.Equal(t, "N:1", relation.Cardinality)
		require.Equal(t, "orders.customer_id → customers.id", relation.Via)
	}
	require.True(t, found, "the seeded relation must appear in the domain listing")
}

// Units belong to the model, not to the model's imagination. A real run asked
// for "恢复作业平均耗时" and reported the 2-second value as "2 小时" because the
// catalog's attribute DTO dropped Note. The same run guessed a capacity unit
// too. Notes are semantic metadata, so the catalog must carry them.
func TestCatalogAttributeCarriesUnitNote(t *testing.T) {
	e, r, st := publishedTestEngine(t)
	st.Attributes[0].Note = "MB"
	v := publishedTestVersion(t, r, st, "v1")
	view, err := e.LoadPublishedReadView(context.Background(), publishedTestTenant, v.ID)
	require.NoError(t, err)

	detail := view.catalogObjectDetail(st.Objects[0], nil)
	require.NotEmpty(t, detail.Attributes)
	require.Equal(t, "MB", detail.Attributes[0].Note,
		"the attribute note must reach the catalog so the caller does not guess units")
}

// kg_search and kg_catalog are separate DTO paths; a note added only to one
// still leaves the other guessing units. Keep both covered.
func TestSearchHitAttributesCarryUnitNote(t *testing.T) {
	e, r, st := publishedTestEngine(t)
	st.Attributes[0].Note = "秒"
	v := publishedTestVersion(t, r, st, "v1")
	view, err := e.LoadPublishedReadView(context.Background(), publishedTestTenant, v.ID)
	require.NoError(t, err)

	attrs := view.hitAttributes(st.Objects[0].ID)
	require.NotEmpty(t, attrs)
	require.Equal(t, "秒", attrs[0].Note)
}
