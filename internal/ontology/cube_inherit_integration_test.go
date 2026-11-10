//go:build disposable_db

package ontology

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/testutil/disposablecube"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// Row scope must follow a declared many-to-one join. Order 15 belongs to orgA
// but to customer B01 of orgB; the order's own policy (orderOrg = orgA) cannot
// exclude it, so without inheritance it leaks into answers that never touch a
// customer member. With inheritRelationIds the customer's policy also applies.
func TestDisposableCubeInheritedRowScope(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	_, here, _, ok := runtime.Caller(0)
	require.True(t, ok)
	files := map[string][]byte{}
	for _, name := range []string{"cube.js", "runtime.js", "runtime-ontology.js"} {
		data, err := os.ReadFile(filepath.Join(filepath.Dir(here), "../../deploy/cube", name))
		require.NoError(t, err)
		files[name] = data
	}
	var business *monthlySalesFixture
	fixture := disposablecube.StartGoverned(t, files, func(setup disposablecube.GovernedSetup) http.Handler {
		db, err := setup.Admin(ctx)
		require.NoError(t, err)
		defer db.Close()
		for _, statement := range monthlySalesSourceSQL {
			if _, err := db.ExecContext(ctx, statement); err != nil {
				t.Fatal("owned inherited-scope source setup failed (details withheld)")
			}
		}
		business = newMonthlySalesFixture(t, setup)
		router := gin.New()
		router.POST("/internal/ontology/cube/admit", business.e.CubeAdmission)
		return router
	})
	require.NoError(t, fixture.VerifyReaderReadOnly(ctx))
	require.NoError(t, fixture.WaitReady(ctx))
	client, err := fixture.Client(ctx)
	require.NoError(t, err)
	business.e.cube.loader = client

	// Detail rows: every completed order in October 2026, no customer member.
	detail := CubeBusinessQuery{Kind: "detail", ObjectID: business.order.ID, AttributeIDs: []string{business.id("orderID")}, Filters: []CubeQueryFilter{{AttributeID: business.id("status"), Operator: "equals", Values: []string{"completed"}}, {AttributeID: business.id("isDeleted"), Operator: "equals", Values: []string{"0"}}}, TimeDimension: &CubeQueryTimeDimension{AttributeID: business.id("orderedAt"), DateRange: []string{"2026-10-01", "2026-10-31"}}}
	base := CubePolicyDefinition{Format: 1, AttributeIDs: []string{business.id("orderID"), business.id("orderCustomerID"), business.id("orderOrg"), business.id("amount"), business.id("orderedAt"), business.id("status"), business.id("isDeleted")}, MetricIDs: []string{business.total.ID, business.count.ID}, Filters: []CubeRowFilter{{AttributeID: business.id("orderOrg"), Operator: "equals", Values: []string{"orgA"}}}}

	run := func(inherit bool) map[string]bool {
		policy := base
		if inherit {
			policy.InheritRelationIDs = []string{business.placed.ID}
		}
		business.savePolicy(t, business.order.ID, "reader", policy)
		view := business.publish(t)
		result, err := business.e.QueryCubePublishedView(ctx, publishedTestTenant, "reader", view, detail, []string{business.domain.ID})
		require.NoError(t, err)
		ids := make(map[string]bool, len(result.Rows))
		for _, row := range result.Rows {
			// Cube's JSON carries a BIGINT as a string or a number depending on
			// the driver; the identity is the digit sequence either way.
			ids[fmt.Sprint(row[business.id("orderID")])] = true
		}
		return ids
	}

	legacy := run(false)
	require.Len(t, legacy, 8, "the order-level policy alone keeps order 15")
	inherited := run(true)
	require.Len(t, inherited, 7, "the customer's scope removes order 15")
	for _, id := range []string{"13", "14", "15"} {
		require.False(t, inherited[id], "order %s is outside the reader's scope", id)
	}
	require.True(t, inherited["1"])

	// The customer stays invisible in the answer itself: inheritance joins the
	// target for its scope only and returns no target column.
	policy := base
	policy.InheritRelationIDs = []string{business.placed.ID}
	business.savePolicy(t, business.order.ID, "reader", policy)
	view := business.publish(t)
	detail.AttributeIDs = []string{business.id("orderID"), business.id("amount")}
	result, err := business.e.QueryCubePublishedView(ctx, publishedTestTenant, "reader", view, detail, []string{business.domain.ID})
	require.NoError(t, err)
	require.Equal(t, []string{business.id("orderID"), business.id("amount")}, result.Columns)
	for _, row := range result.Rows {
		require.Len(t, row, 2, "only the caller's selected columns may be returned")
	}
}
