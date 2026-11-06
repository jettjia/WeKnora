package ontology

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCubePolicyRejectsCompilerControlLiterals(t *testing.T) {
	for _, value := range []string{"line\nfeed", "carriage\rreturn", "nul\x00byte", "tab\tvalue", "separator\u2028value"} {
		policy := CubePolicyDefinition{Format: 1, AttributeIDs: []string{"id"}, MetricIDs: []string{}, Filters: []CubeRowFilter{{AttributeID: "id", Operator: "equals", Values: []string{value}}}}
		raw, err := json.Marshal(policy)
		require.NoError(t, err)
		_, err = decodeCubePolicy(raw)
		require.ErrorIs(t, err, ErrInvalid)
	}
}

func TestCubePolicyRevokeRequiresOwnerAndImmediatelyBlocks(t *testing.T) {
	f := newCubeSecurityFixture(t)
	ctx := context.Background()
	object := f.view.objects["order"]
	require.NoError(t, f.r.CreateObject(ctx, &object))
	err := f.e.RevokeCubeReadPolicy(ctx, publishedTestTenant, "reader", "order", "reader")
	require.ErrorIs(t, err, ErrForbidden)
	require.NoError(t, f.e.RevokeCubeReadPolicy(ctx, publishedTestTenant, "admin", "order", "reader"))
	material, err := f.e.cubeMaterialFor(ctx, publishedTestTenant, "reader", f.view)
	require.NoError(t, err) // Customer remains independently granted.
	require.NotContains(t, material.Models, "order")
	require.Contains(t, material.Models, "customer")
	require.NoError(t, f.e.RevokeCubeReadPolicy(ctx, publishedTestTenant, "admin", "order", "reader"))
}
