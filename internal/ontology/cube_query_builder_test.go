package ontology

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/cubemodel"
	"github.com/stretchr/testify/require"
)

func cubeQueryBuilderFixture(t *testing.T) (*PublishedReadView, *cubeMaterial) {
	t.Helper()
	source := cubemodel.SourceSpec{TenantID: publishedTestTenant, Datasources: []cubemodel.DatasourceSpec{{ID: "source", TargetHash: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}}, Objects: []cubemodel.ObjectSpec{
		{ID: "order", Name: "Orders", DatasourceID: "source", Schema: "public", Table: "orders", Dialect: "postgres", PrimaryKeyIDs: []string{"order-id"}, Attributes: []cubemodel.AttributeSpec{{ID: "order-id", Column: "id", Type: "string"}, {ID: "customer-ref", Column: "customer_id", Type: "string"}, {ID: "amount", Column: "amount", Type: "number"}, {ID: "date", Column: "date", Type: "time"}}, Metrics: []cubemodel.MetricSpec{{ID: "sum", Type: "sum", AttributeID: "amount"}}, Joins: []cubemodel.JoinSpec{{ID: "placed", ToObjectID: "customer", FromAttributeID: "customer-ref", ToAttributeID: "customer-id", Relationship: "many_to_one"}}},
		{ID: "customer", Name: "Customers", DatasourceID: "source", Schema: "public", Table: "customers", Dialect: "postgres", PrimaryKeyIDs: []string{"customer-id"}, Attributes: []cubemodel.AttributeSpec{{ID: "customer-id", Column: "id", Type: "string"}, {ID: "customer-name", Column: "name", Type: "string"}}},
	}}
	artifact, err := cubemodel.Build(source)
	require.NoError(t, err)
	st := &elementState{Relations: []Relation{{ID: "placed", DomainID: "sales", Status: ObjectPublished, FromObjectID: "order", ToObjectID: "customer"}}}
	view := &PublishedReadView{state: st, objects: map[string]Object{"order": {ID: "order", DomainID: "sales", Status: ObjectPublished}, "customer": {ID: "customer", DomainID: "sales", Status: ObjectPublished}}}
	material := &cubeMaterial{Artifact: artifact, Models: map[string]*cubeEffectiveModel{}}
	for _, o := range artifact.Manifest.Source.Objects {
		model := &cubeEffectiveModel{Object: o, Policy: &CubePolicyDefinition{AllowAll: true}, Attributes: map[string]Attribute{}}
		for _, a := range o.Attributes {
			model.Attributes[a.ID] = Attribute{ID: a.ID, ObjectID: o.ID}
			model.Policy.AttributeIDs = append(model.Policy.AttributeIDs, a.ID)
		}
		for _, m := range o.Metrics {
			model.Policy.MetricIDs = append(model.Policy.MetricIDs, m.ID)
		}
		for _, mapping := range artifact.Manifest.Models {
			if mapping.ObjectID == o.ID {
				model.Mapping = mapping
			}
		}
		material.Models[o.ID] = model
	}
	return view, material
}

func TestCubeQueryExplicitJoinsAndGrain(t *testing.T) {
	view, material := cubeQueryBuilderFixture(t)
	b := CubeBusinessQuery{Kind: "detail", ObjectID: "order", AttributeIDs: []string{"order-id", "customer-id", "customer-name"}, RelationIDs: []string{"placed"}}
	plan, err := buildCubeQuery(view, material, b, map[string]bool{"sales": true})
	require.NoError(t, err)
	require.True(t, plan.query.Ungrouped)
	require.Len(t, plan.involved, 2)
	require.Len(t, plan.query.Order, 2)
	b.RelationIDs = nil
	_, err = buildCubeQuery(view, material, b, map[string]bool{"sales": true})
	require.Error(t, err, "implicit joins forbidden")
	b.RelationIDs = []string{"placed"}
	b.AttributeIDs = []string{"order-id", "customer-name"}
	_, err = buildCubeQuery(view, material, b, map[string]bool{"sales": true})
	require.Error(t, err, "joined grain PK must be selected")
	b.AttributeIDs = []string{"order-id", "customer-id", "customer-name"}
	attr := material.Models["order"].Attributes["customer-ref"]
	attr.Mask = MaskHash
	material.Models["order"].Attributes["customer-ref"] = attr
	_, err = buildCubeQuery(view, material, b, map[string]bool{"sales": true})
	require.Error(t, err, "masked join keys forbidden")
	attr.Mask = ""
	material.Models["order"].Attributes["customer-ref"] = attr
	delete(material.Models, "customer")
	_, err = buildCubeQuery(view, material, b, map[string]bool{"sales": true})
	require.Error(t, err, "every joined cube needs independent policy")
}

func TestCubeQueryInOperatorNormalizesToEquals(t *testing.T) {
	view, material := cubeQueryBuilderFixture(t)
	b := CubeBusinessQuery{Kind: "detail", ObjectID: "order", AttributeIDs: []string{"order-id"},
		Filters: []CubeQueryFilter{{AttributeID: "order-id", Operator: "in", Values: []string{"1", "2"}}}}
	plan, err := buildCubeQuery(view, material, b, map[string]bool{"sales": true})
	require.NoError(t, err)
	require.Len(t, plan.query.Filters, 1)
	require.Equal(t, "equals", plan.query.Filters[0].Operator)
	require.Equal(t, []string{"1", "2"}, plan.query.Filters[0].Values)
}

func TestCubeQueryMaskedMetricInputsAndTime(t *testing.T) {
	view, material := cubeQueryBuilderFixture(t)
	b := CubeBusinessQuery{Kind: "aggregate", ObjectID: "order", MetricIDs: []string{"sum"}, TimeDimension: &CubeQueryTimeDimension{AttributeID: "date", DateRange: []string{"2026-01-01", "2026-11-05"}, Granularity: "month"}}
	plan, err := buildCubeQuery(view, material, b, map[string]bool{"sales": true})
	require.NoError(t, err)
	require.Len(t, plan.query.TimeDimensions, 1)
	require.Equal(t, "date", plan.outputs[plan.query.TimeDimensions[0].Dimension+".month"])
	b.TimeDimension.Granularity = ""
	plan, err = buildCubeQuery(view, material, b, map[string]bool{"sales": true})
	require.NoError(t, err, "date bounds without grouping are valid")
	require.Equal(t, []string{"sum"}, plan.columns)
	b.TimeDimension.Granularity = "month"
	attr := material.Models["order"].Attributes["amount"]
	attr.Mask = MaskMask
	material.Models["order"].Attributes["amount"] = attr
	_, err = buildCubeQuery(view, material, b, map[string]bool{"sales": true})
	require.Error(t, err)
	attr.Mask = ""
	material.Models["order"].Attributes["amount"] = attr
	b.TimeDimension.DateRange = []string{"today", "tomorrow"}
	_, err = buildCubeQuery(view, material, b, map[string]bool{"sales": true})
	require.Error(t, err)
	b.TimeDimension.DateRange = nil
	b.TimeDimension.Granularity = "arbitrary"
	_, err = buildCubeQuery(view, material, b, map[string]bool{"sales": true})
	require.Error(t, err)
	b.TimeDimension = nil
	pk := material.Models["order"].Attributes["order-id"]
	pk.Mask = MaskHash
	material.Models["order"].Attributes["order-id"] = pk
	_, err = buildCubeQuery(view, material, b, map[string]bool{"sales": true})
	require.Error(t, err, "masked grain forbidden even for aggregate")
}

func TestCubeQueryAmbiguousGraphRejectsAlternatePath(t *testing.T) {
	view, material := cubeQueryBuilderFixture(t)
	// A second published route cannot be encoded unambiguously by the current
	// client. Reject it even if the second endpoint is not currently authorized.
	for i := range material.Artifact.Manifest.Source.Objects {
		if material.Artifact.Manifest.Source.Objects[i].ID == "order" {
			material.Artifact.Manifest.Source.Objects[i].Joins = append(material.Artifact.Manifest.Source.Objects[i].Joins, cubemodel.JoinSpec{ID: "second", ToObjectID: "customer", FromAttributeID: "order-id", ToAttributeID: "customer-id"})
		}
	}
	b := CubeBusinessQuery{Kind: "detail", ObjectID: "order", AttributeIDs: []string{"order-id", "customer-id"}, RelationIDs: []string{"placed"}}
	_, err := buildCubeQuery(view, material, b, map[string]bool{"sales": true})
	require.Error(t, err)
}
