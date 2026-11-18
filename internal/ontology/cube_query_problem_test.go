package ontology

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/cubemodel"
)

// cubeProblemFixture extends the builder fixture with a masked, nameable
// attribute so the classification tests can assert field naming.
func cubeProblemFixture(t *testing.T) (*PublishedReadView, *cubeMaterial) {
	t.Helper()
	view, material := cubeQueryBuilderFixture(t)
	// Give the ontology-side attributes display names, and add a masked
	// remark column on the root object.
	order := material.Models["order"]
	order.Attributes["order-note"] = Attribute{ID: "order-note", ObjectID: "order", Name: "订单备注", Mask: MaskHash}
	amount := order.Attributes["amount"]
	amount.Name = "订单金额"
	order.Attributes["amount"] = amount
	date := order.Attributes["date"]
	date.Name = "下单日期"
	order.Attributes["date"] = date
	order.Object.Attributes = append(order.Object.Attributes, cubemodel.AttributeSpec{ID: "order-note", Column: "note", Type: "string"})
	// The member index is built from the mapping's dimensions crossed with the
	// object attributes, so the new column needs its mapping entry too.
	order.Mapping.Dimensions = append(order.Mapping.Dimensions, cubemodel.MemberMapping{ID: "order-note", Name: "note", Member: "orders.note"})
	// maskedOutput requires policy membership, and a masked member never
	// counts as "allowed" for anything but detail output.
	order.Policy.AttributeIDs = append(order.Policy.AttributeIDs, "order-note")
	obj := view.objects["order"]
	obj.Name = "订单"
	view.objects["order"] = obj
	return view, material
}

// The masked-sort wall is the observed "salary" failure: the model selects the
// masked column (which the planner admits as a masked detail output), then
// orders by it, and used to get only the opaque refusal. Now it gets the field
// name and a reshaping remedy — before the "output the column first" advice,
// which would just move it into the same wall one round later.
func TestBuildCubeQueryMaskedOrderProblem(t *testing.T) {
	view, material := cubeProblemFixture(t)
	b := CubeBusinessQuery{Kind: "detail", ObjectID: "order",
		AttributeIDs: []string{"order-id", "order-note"},
		Order:        []CubeQueryOrder{{MemberID: "order-note", Direction: "desc"}}}
	_, err := buildCubeQuery(view, material, b, map[string]bool{"sales": true})
	require.Error(t, err)

	p, ok := ProblemOf(err)
	require.True(t, ok)
	require.Equal(t, ProblemMaskedField, p.Class)
	require.Equal(t, "masked_field_not_sortable", p.Code)
	require.Equal(t, "订单备注", p.Field, "the masked member is caller-visible and may be named")
	require.NotEmpty(t, p.Remedy)
	require.Contains(t, p.Message, "订单备注")
	// The model can still output the masked column: the message must not read
	// as "the field is unavailable".
	require.Contains(t, p.Message, "明细")
}

// A member outside the caller's material stays opaque: the TEXT keeps the
// legacy authorization phrase ("does not exist", "wrong object" and "not
// granted" are indistinguishable by design), while the structured class/code
// and the remedy tell the model what to do instead.
func TestBuildCubeQueryUnknownMemberProblem(t *testing.T) {
	view, material := cubeProblemFixture(t)
	b := CubeBusinessQuery{Kind: "aggregate", ObjectID: "order",
		MetricIDs:  []string{"sum"},
		GroupByIDs: []string{"no-such-attribute"}}
	_, err := buildCubeQuery(view, material, b, map[string]bool{"sales": true})
	require.Error(t, err)

	p, ok := ProblemOf(err)
	require.True(t, ok)
	require.Equal(t, ProblemInvalidMember, p.Class)
	require.Equal(t, "member_unknown", p.Code)
	require.Empty(t, p.Field, "an unknown ID must not be named")
	require.Equal(t, "Invalid or unauthorized Cube business query", p.Message, "the refusal text stays opaque")
	require.Contains(t, fmt.Sprint(p.Remedy), "kg_catalog", "the remedy names the discovery tool")
}

// A member the caller CAN see but that is outside its own read policy is named
// with the policy reason — the catalog already shows the same fact.
func TestBuildCubeQueryNotInPolicyProblems(t *testing.T) {
	view, material := cubeProblemFixture(t)
	order := material.Models["order"]

	// Attribute not in the read policy, used as a group-by dimension.
	order.Policy.AttributeIDs = []string{"order-id"} // drop amount/date/order-note/customer-ref
	b := CubeBusinessQuery{Kind: "aggregate", ObjectID: "order",
		MetricIDs:  []string{"sum"},
		GroupByIDs: []string{"date"}}
	_, err := buildCubeQuery(view, material, b, map[string]bool{"sales": true})
	require.Error(t, err)
	p, ok := ProblemOf(err)
	require.True(t, ok)
	require.Equal(t, ProblemNotInPolicy, p.Class)
	require.Equal(t, "not_in_read_policy", p.Code)
	require.Equal(t, "下单日期", p.Field, "the attribute name is visible in this caller's catalog")
	require.Contains(t, p.Message, "kg_catalog")

	// Metric not in the read policy.
	order.Policy.AttributeIDs = []string{"order-id", "amount", "date", "customer-ref", "order-note"}
	order.Policy.MetricIDs = nil
	b2 := CubeBusinessQuery{Kind: "aggregate", ObjectID: "order", MetricIDs: []string{"sum"}}
	_, err = buildCubeQuery(view, material, b2, map[string]bool{"sales": true})
	require.Error(t, err)
	p, ok = ProblemOf(err)
	require.True(t, ok)
	require.Equal(t, ProblemNotInPolicy, p.Class)
	require.Equal(t, "metric_not_in_policy", p.Code)
}

// The opaque authorization refusal keeps its exact legacy message (no new
// existence oracle) but now carries class + terminal so the model stops
// reshaping and explains the boundary instead.
func TestBuildCubeQueryOpaqueAuthorizationProblem(t *testing.T) {
	view, material := cubeProblemFixture(t)
	b := CubeBusinessQuery{Kind: "detail", ObjectID: "order", AttributeIDs: []string{"order-id"}}
	_, err := buildCubeQuery(view, material, b, map[string]bool{"other-domain": true})
	require.Error(t, err)

	p, ok := ProblemOf(err)
	require.True(t, ok)
	require.Equal(t, ProblemAuthorization, p.Class)
	require.Equal(t, "object_not_readable", p.Code)
	require.True(t, p.Terminal, "the model must stop trial-and-error here")
	require.Empty(t, p.Field, "authorization refusals name nothing")
	require.Equal(t, "Invalid or unauthorized Cube business query", p.Message)
	require.ErrorIs(t, err, ErrInvalid)
}

// A joined object's primary key must be part of a detail output; the message
// names the object and the key so the model can fix the request in one step.
func TestBuildCubeQueryJoinedPrimaryKeyProblem(t *testing.T) {
	view, material := cubeProblemFixture(t)
	material.Models["customer"].Attributes["customer-id"] = Attribute{ID: "customer-id", ObjectID: "customer", Name: "客户ID"}
	b := CubeBusinessQuery{Kind: "detail", ObjectID: "order",
		AttributeIDs: []string{"order-id", "customer-name"},
		RelationIDs:  []string{"placed"}}
	_, err := buildCubeQuery(view, material, b, map[string]bool{"sales": true})
	require.Error(t, err)
	p, ok := ProblemOf(err)
	require.True(t, ok)
	require.Equal(t, ProblemShape, p.Class)
	require.Equal(t, "joined_primary_key_not_selected", p.Code)
	require.Contains(t, p.Message, "客户ID")
}

// Duplicate IDs in one list are a shape problem, not an authorization refusal.
func TestBuildCubeQueryDuplicateAttributeProblem(t *testing.T) {
	view, material := cubeProblemFixture(t)
	b := CubeBusinessQuery{Kind: "detail", ObjectID: "order",
		AttributeIDs: []string{"order-id", "order-id"}}
	_, err := buildCubeQuery(view, material, b, map[string]bool{"sales": true})
	require.Error(t, err)
	p, ok := ProblemOf(err)
	require.True(t, ok)
	require.Equal(t, ProblemShape, p.Class)
	require.Equal(t, "duplicate_attribute", p.Code)
}

func TestCubeRowScopeInfo(t *testing.T) {
	material := &cubeMaterial{Models: map[string]*cubeEffectiveModel{}}
	// No policies → not applied.
	info := cubeRowScopeInfo(material, map[string]bool{"order": true})
	require.False(t, info.Applied)

	// AllowAll policies contribute nothing.
	material.Models["order"] = &cubeEffectiveModel{Policy: &CubePolicyDefinition{AllowAll: true}}
	info = cubeRowScopeInfo(material, map[string]bool{"order": true})
	require.False(t, info.Applied)

	// Equals-style row scope is rendered with attribute names; the caller's own
	// scope values are safe to name.
	material.Models["order"].Attributes = map[string]Attribute{"order-org": {ID: "order-org", Name: "退货组织"}}
	material.Models["order"].Policy = &CubePolicyDefinition{Filters: []CubeRowFilter{{AttributeID: "order-org", Operator: "equals", Values: []string{"orgA"}}}}
	info = cubeRowScopeInfo(material, map[string]bool{"order": true})
	require.True(t, info.Applied)
	require.Equal(t, []string{"退货组织 equals orgA"}, info.VisibleScope)
}
