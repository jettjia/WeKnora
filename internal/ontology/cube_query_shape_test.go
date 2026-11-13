package ontology

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/semantic/cubeclient"
)

// A real agent run sent kind="aggregate" with attributeIds and metricIds both
// set — it reused the detail shape — and got back "Invalid or unauthorized Cube
// business query". It read that as "the aggregate path is broken", paged detail
// rows instead, and did the arithmetic in its answer. Each malformed request
// must name the offending field and the correct call.
func TestCubeQueryShapeErrorsAreActionable(t *testing.T) {
	cases := []struct {
		name    string
		query   CubeBusinessQuery
		wantSub []string
	}{
		{
			name: "aggregate with attributeIds (the observed failure)",
			query: CubeBusinessQuery{Kind: "aggregate", ObjectID: "order",
				AttributeIDs: []string{"title"}, MetricIDs: []string{"total"}},
			wantSub: []string{"aggregate", "attributeIds", "groupByIds", "kind=detail"},
		},
		{
			name:    "aggregate without metrics",
			query:   CubeBusinessQuery{Kind: "aggregate", ObjectID: "order"},
			wantSub: []string{"metricIds", "kg_catalog"},
		},
		{
			name:    "detail with metrics",
			query:   CubeBusinessQuery{Kind: "detail", ObjectID: "order", AttributeIDs: []string{"title"}, MetricIDs: []string{"total"}},
			wantSub: []string{"detail", "metricIds", "kind=aggregate"},
		},
		{
			name:    "detail with groupByIds",
			query:   CubeBusinessQuery{Kind: "detail", ObjectID: "order", AttributeIDs: []string{"title"}, GroupByIDs: []string{"title"}},
			wantSub: []string{"detail", "groupByIds", "kind=aggregate"},
		},
		{
			name:    "detail without attributes",
			query:   CubeBusinessQuery{Kind: "detail", ObjectID: "order"},
			wantSub: []string{"detail", "attributeIds"},
		},
		{
			name:    "unknown kind",
			query:   CubeBusinessQuery{Kind: "rows", ObjectID: "order"},
			wantSub: []string{"detail", "aggregate", "rows"},
		},
		{
			name:    "over budget",
			query:   CubeBusinessQuery{Kind: "detail", ObjectID: "order", AttributeIDs: make([]string, 33)},
			wantSub: []string{"32"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := cubeQueryShapeError(tc.query)
			require.ErrorIs(t, err, ErrInvalid, "a malformed request is still a refusal")
			msg := err.Error()
			for _, want := range tc.wantSub {
				require.Contains(t, msg, want, "message must name the fix: %s", msg)
			}
			// The generic authorization phrase stays out: this path never decides
			// grants, and the wording would send the caller hunting permissions.
			require.NotContains(t, msg, "Invalid or unauthorized")
		})
	}

	// A well-formed request is not intercepted.
	require.NoError(t, cubeQueryShapeError(CubeBusinessQuery{Kind: "aggregate", ObjectID: "order", MetricIDs: []string{"total"}}))
	require.NoError(t, cubeQueryShapeError(CubeBusinessQuery{Kind: "detail", ObjectID: "order", AttributeIDs: []string{"title"}}))
}

// The shape check runs inside buildCubeQuery, before any authorization decision,
// so a malformed request gets its specific message even when the caller is fully
// authorized. A well-formed but unauthorized request keeps the opaque refusal.
func TestCubeBuildRejectsMalformedBeforeAuthorization(t *testing.T) {
	f := newCubeSecurityFixture(t)
	material := cubeSecurityMaterial(t, f)
	allowed := map[string]bool{"sales": true}

	_, err := buildCubeQuery(f.view, material, CubeBusinessQuery{
		Kind: "aggregate", ObjectID: "order", AttributeIDs: []string{"title"}, MetricIDs: []string{"total"},
	}, allowed)
	require.ErrorIs(t, err, ErrInvalid)
	require.Contains(t, err.Error(), "attributeIds")

	// Denied object: the same request shape must not reveal whether the object
	// exists or is merely ungranted.
	_, err = buildCubeQuery(f.view, material, CubeBusinessQuery{
		Kind: "aggregate", ObjectID: "does-not-exist", MetricIDs: []string{"total"},
	}, allowed)
	require.ErrorIs(t, err, ErrInvalid)
	require.Contains(t, err.Error(), "Invalid or unauthorized")
}

// A caller that groups by an attribute of another object gets "invalid or
// unauthorized" and cannot tell whether the ID is wrong, ungranted or merely
// on the wrong object. Naming the objects only when the caller may read them
// keeps that distinction without becoming an existence oracle.
//
// A real run hit this: it grouped orders by the customer's name attribute
// without relationIds, read the opaque refusal as a permission problem, and
// paged detail rows to aggregate by hand.
func TestCubeQueryNamesCrossObjectIDs(t *testing.T) {
	f := newCubeSecurityFixture(t)
	material := cubeSecurityMaterial(t, f)
	allowed := map[string]bool{"sales": true}

	_, err := buildCubeQuery(f.view, material, CubeBusinessQuery{
		Kind: "aggregate", ObjectID: "order", MetricIDs: []string{"total"},
		GroupByIDs: []string{"customer-name"},
	}, allowed)
	require.ErrorIs(t, err, ErrInvalid)
	msg := err.Error()
	require.Contains(t, msg, "客户", "the other object must be named: %s", msg)
	require.Contains(t, msg, "订单", "the queried object must be named: %s", msg)
	require.Contains(t, msg, "relationIds", "the fix must be named: %s", msg)
	require.Contains(t, msg, "kg_catalog", "the tool that yields relation IDs must be named: %s", msg)
	require.NotContains(t, msg, "Invalid or unauthorized")

	// A single-object request with an unknown ID stays opaque: no object is
	// named, so there is nothing to disambiguate.
	_, err = buildCubeQuery(f.view, material, CubeBusinessQuery{
		Kind: "aggregate", ObjectID: "order", MetricIDs: []string{"total"}, GroupByIDs: []string{"nope"},
	}, allowed)
	require.ErrorIs(t, err, ErrInvalid)
	require.Contains(t, err.Error(), "Invalid or unauthorized")

	// The fixture publishes a "Hidden" object with no read policy for this
	// reader. Referring to it must not surface its name: a cross-object hint
	// would otherwise become an existence oracle for ungranted objects.
	_, err = buildCubeQuery(f.view, material, CubeBusinessQuery{
		Kind: "aggregate", ObjectID: "order", MetricIDs: []string{"total"},
		GroupByIDs: []string{"hidden-id"},
	}, allowed)
	require.ErrorIs(t, err, ErrInvalid)
	require.NotContains(t, err.Error(), "Hidden", "an ungranted object must not be named")
	require.Contains(t, err.Error(), "Invalid or unauthorized")
}
func TestCubeLoadFailureIsClassifiedWithoutLeakingUpstream(t *testing.T) {
	cases := []struct {
		name    string
		upErr   error
		wantSub string
	}{
		{"auth", errString("cube request failed: HTTP 401"), "401"},
		{"server", errString("cube request failed: HTTP 502"), "5xx"},
		{"row limit", errString("cube response exceeds row limit"), "行数超过"},
		{"sql failure", errString(`Error: Unknown column 'o.amount' in 'field list'`), "SQL 失败"},
		{"unconfigured", errString("governed cube client not configured"), "未配置"},
		{"unknown", errString("password=secret SELECT physical_table"), "Cube 调用失败"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newCubeSecurityFixture(t)
			f.e.cube.loader = failingCubeLoader{err: tc.upErr}
			_, err := f.e.QueryCubePublishedView(t.Context(), publishedTestTenant, "reader", f.view,
				CubeBusinessQuery{Kind: "aggregate", ObjectID: "order", MetricIDs: []string{"total"}}, []string{"sales"})
			require.Error(t, err)
			msg := err.Error()
			require.Contains(t, msg, tc.wantSub, "the class of failure must be named: %s", msg)
			// No verbatim upstream text, credentials or physical identifiers.
			require.NotContains(t, msg, "secret")
			require.NotContains(t, msg, "password")
			require.NotContains(t, msg, "physical_table")
			require.NotContains(t, msg, "Unknown column")
			// The governed workaround stays forbidden in every class.
			require.Contains(t, msg, "不要改用翻页", "every class must forbid the workaround: %s", msg)
		})
	}
}

type failingCubeLoader struct{ err error }

func (l failingCubeLoader) GovernedLoad(context.Context, cubeclient.GovernedQuery) (*cubeclient.GovernedLoadResponse, error) {
	return nil, l.err
}

type errString string

func (e errString) Error() string { return string(e) }