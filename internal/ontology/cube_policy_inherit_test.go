package ontology

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/semantic/cubeclient"
	"github.com/stretchr/testify/require"
)

func TestCubePolicyDecodeInheritedRelations(t *testing.T) {
	legacy := `{"format":1,"attributeIds":["a"],"metricIds":[],"allowAll":true,"filters":[]}`
	p, err := decodeCubePolicy([]byte(legacy))
	require.NoError(t, err)
	require.Nil(t, p.InheritRelationIDs)
	encoded, err := json.Marshal(p)
	require.NoError(t, err)
	require.NotContains(t, string(encoded), "inheritRelationIds", "existing policies keep their stored shape and revision")

	withInherit := strings.Replace(legacy, `"filters":[]`, `"filters":[],"inheritRelationIds":["r2","r1"]`, 1)
	p, err = decodeCubePolicy([]byte(withInherit))
	require.NoError(t, err)
	require.Equal(t, []string{"r1", "r2"}, p.InheritRelationIDs)

	for name, raw := range map[string]string{
		"duplicate": strings.Replace(withInherit, `["r2","r1"]`, `["r1","r1"]`, 1),
		"empty id":  strings.Replace(withInherit, `["r2","r1"]`, `[""]`, 1),
		"too many":  strings.Replace(withInherit, `["r2","r1"]`, `["1","2","3","4","5","6","7","8","9"]`, 1),
		"alias":     strings.Replace(withInherit, `"inheritRelationIds"`, `"InheritRelationIds"`, 1),
	} {
		t.Run(name, func(t *testing.T) {
			_, err := decodeCubePolicy([]byte(raw))
			require.ErrorIs(t, err, ErrInvalid)
		})
	}
}

func TestCubeInheritableJoinKinds(t *testing.T) {
	joins := []CubeJoinMapping{{RelationID: "n1", Relationship: "many_to_one"}, {RelationID: "oo", Relationship: "one_to_one"}, {RelationID: "1n", Relationship: "one_to_many"}}
	require.True(t, cubeInheritableJoin(joins, "n1"))
	require.True(t, cubeInheritableJoin(joins, "oo"))
	require.False(t, cubeInheritableJoin(joins, "1n"), "a fan-out join would duplicate source rows")
	require.False(t, cubeInheritableJoin(joins, "missing"))
}

func TestCubePolicySaveInheritanceRequiresMappedJoin(t *testing.T) {
	ctx := context.Background()
	e, r, o, attrs, _ := cubeMappingFixture(t)
	require.NoError(t, r.DB().Model(&Domain{}).Where("id = ?", o.DomainID).Update("status", StatusActive).Error)
	require.NoError(t, r.DB().Create(&Grant{ID: newID(), TenantID: 7, DomainID: o.DomainID, SubjectType: SubjectUser, SubjectID: "reader", Role: GrantViewer}).Error)
	p := CubePolicyDefinition{Format: 1, AttributeIDs: []string{attrs[0].ID}, AllowAll: true, InheritRelationIDs: []string{"rel"}}
	_, err := e.SaveCubeReadPolicy(ctx, 7, "owner", o.ID, "reader", p)
	require.ErrorIs(t, err, ErrInvalid, "no saved mapping")
	e.cfg.EnforceDomainGrants = false
	_, err = e.SaveCubeObjectMapping(ctx, 7, "owner", o.ID, cubeDefinition(attrs))
	require.NoError(t, err)
	_, err = e.SaveCubeReadPolicy(ctx, 7, "owner", o.ID, "reader", p)
	require.ErrorIs(t, err, ErrInvalid, "relation is not a join of this object")
}

func TestCubeMaterialRejectsStaleInheritedRelation(t *testing.T) {
	f := newCubeSecurityFixture(t)
	cubeSecuritySetPolicy(t, f, "order", CubePolicyDefinition{Format: 1, AttributeIDs: []string{"title", "amount"}, MetricIDs: []string{"total"}, AllowAll: true, InheritRelationIDs: []string{"placed"}})
	before := cubeSecurityMaterial(t, f)
	require.Equal(t, []string{"placed"}, before.Models["order"].Policy.InheritRelationIDs)
	cubeSecuritySetPolicy(t, f, "order", CubePolicyDefinition{Format: 1, AttributeIDs: []string{"title", "amount"}, AllowAll: true, InheritRelationIDs: []string{"not-a-join"}})
	_, err := f.e.cubeMaterialFor(context.Background(), publishedTestTenant, "reader", f.view)
	require.ErrorIs(t, err, ErrInvalid)
}

func cubeInheritPlan(t *testing.T, f *cubeSecurityFixture, b CubeBusinessQuery) (*cubeQueryPlan, *cubeMaterial, error) {
	t.Helper()
	m := cubeSecurityMaterial(t, f)
	plan, err := buildCubeQuery(f.view, m, b, map[string]bool{"sales": true})
	return plan, m, err
}

// joinedKey is the path-qualified member a query reaches through the join.
func joinedKey(t *testing.T, m *cubeMaterial, relationID string) string {
	t.Helper()
	for _, model := range m.Artifact.Manifest.Models {
		for _, join := range model.Joins {
			if join.ID == relationID {
				return join.ToMember
			}
		}
	}
	t.Fatalf("missing join %s", relationID)
	return ""
}

func TestCubeQueryInheritedRowScopeJoinsTargetWithoutColumns(t *testing.T) {
	f := newCubeSecurityFixture(t)
	cubeSecuritySetPolicy(t, f, "order", CubePolicyDefinition{Format: 1, AttributeIDs: []string{"title", "amount"}, MetricIDs: []string{"total"}, AllowAll: true, InheritRelationIDs: []string{"placed"}})
	cubeSecuritySetPolicy(t, f, "customer", CubePolicyDefinition{Format: 1, AttributeIDs: []string{"customer-id", "customer-name"}, Filters: []CubeRowFilter{{AttributeID: "customer-name", Operator: "equals", Values: []string{"orgA"}}}})

	plan, m, err := cubeInheritPlan(t, f, CubeBusinessQuery{Kind: "detail", ObjectID: "order", AttributeIDs: []string{"title", "amount"}})
	require.NoError(t, err)
	key := joinedKey(t, m, "placed")
	require.Contains(t, plan.query.Filters, cubeclient.GovernedFilter{Member: key, Operator: "set"},
		"the target member forces Cube to apply the customer row policy")
	require.Equal(t, []string{"title", "amount"}, plan.columns, "no customer column leaks into the result")
	require.True(t, plan.involved["customer"])
	for _, o := range plan.query.Order {
		require.NotEqual(t, key, o.Member, "target grain is not a tie-breaker when it is not selected")
	}

	plan, _, err = cubeInheritPlan(t, f, CubeBusinessQuery{Kind: "aggregate", ObjectID: "order", MetricIDs: []string{"total"}})
	require.NoError(t, err)
	require.Contains(t, plan.query.Filters, cubeclient.GovernedFilter{Member: key, Operator: "set"}, "aggregates are scoped too")

	// The caller may still join the same relation explicitly.
	plan, _, err = cubeInheritPlan(t, f, CubeBusinessQuery{Kind: "detail", ObjectID: "order", AttributeIDs: []string{"title", "customer-id", "customer-name"}, RelationIDs: []string{"placed"}})
	require.NoError(t, err)
	require.Contains(t, plan.query.Filters, cubeclient.GovernedFilter{Member: key, Operator: "set"})
}

func TestCubeQueryInheritedRowScopeFailsClosed(t *testing.T) {
	for name, mutate := range map[string]func(*testing.T, *cubeSecurityFixture){
		"target policy revoked": func(t *testing.T, f *cubeSecurityFixture) {
			require.NoError(t, f.r.DB().Where("object_id = ?", "customer").Delete(&CubeReadPolicy{}).Error)
		},
		"target key not granted": func(t *testing.T, f *cubeSecurityFixture) {
			cubeSecuritySetPolicy(t, f, "customer", CubePolicyDefinition{Format: 1, AttributeIDs: []string{"customer-name"}, AllowAll: true})
		},
		"target key masked": func(t *testing.T, f *cubeSecurityFixture) {
			require.NoError(t, f.r.DB().Create(&Attribute{ID: "customer-id", TenantID: publishedTestTenant, ObjectID: "customer", Bind: "source.customers.id", Mask: MaskMask}).Error)
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newCubeSecurityFixture(t)
			cubeSecuritySetPolicy(t, f, "order", CubePolicyDefinition{Format: 1, AttributeIDs: []string{"title", "amount"}, AllowAll: true, InheritRelationIDs: []string{"placed"}})
			mutate(t, f)
			m, err := f.e.cubeMaterialFor(context.Background(), publishedTestTenant, "reader", f.view)
			if err != nil {
				return // denying the whole material is also closed
			}
			_, err = buildCubeQuery(f.view, m, CubeBusinessQuery{Kind: "detail", ObjectID: "order", AttributeIDs: []string{"title", "amount"}}, map[string]bool{"sales": true})
			require.ErrorIs(t, err, ErrInvalid, "an unenforceable inherited scope must never fall back to the unscoped query")
		})
	}
}

func TestCubeQueryMaskedDetailOutputIsMaskedByBackend(t *testing.T) {
	e, r, view, fake := cubeQueryFixture(t)
	cubeQueryMaskAmount(t, e, r, view)
	result, err := e.QueryCubePublishedView(context.Background(), publishedTestTenant, "reader", view, CubeBusinessQuery{Kind: "detail", ObjectID: "order", AttributeIDs: []string{"title", "amount"}}, nil)
	require.NoError(t, err)
	require.Equal(t, 1, fake.calls)
	require.Equal(t, "value", result.Rows[0]["title"])
	require.Equal(t, maskValue(MaskHash, "value"), result.Rows[0]["amount"])
	require.NotEqual(t, "value", result.Rows[0]["amount"])

	// Numeric cells are masked too, never passed through as raw numbers.
	fake.load = func(_ context.Context, q cubeclient.GovernedQuery) (*cubeclient.GovernedLoadResponse, error) {
		row := map[string]any{}
		for i, member := range q.Dimensions {
			if i == 0 {
				row[member] = "id-1"
			} else {
				row[member] = json.Number("123.45")
			}
		}
		return &cubeclient.GovernedLoadResponse{Data: []map[string]any{row}}, nil
	}
	result, err = e.QueryCubePublishedView(context.Background(), publishedTestTenant, "reader", view, CubeBusinessQuery{Kind: "detail", ObjectID: "order", AttributeIDs: []string{"title", "amount"}}, nil)
	require.NoError(t, err)
	require.Equal(t, maskValue(MaskHash, "123.45"), result.Rows[0]["amount"])
}
