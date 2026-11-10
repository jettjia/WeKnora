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

// A masked attribute is readable only as a detail output column, and the value
// that reaches the caller is the backend's mask of the source value — Cube is
// never asked to mask, filter, sort or aggregate it.
func TestDisposableCubeMaskedDetailOutput(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	_, here, _, ok := runtime.Caller(0)
	require.True(t, ok)
	files := map[string][]byte{}
	for _, name := range []string{"cube.js", "runtime.js", "runtime-ontology.js"} {
		data, err := os.ReadFile(filepath.Join(filepath.Dir(here), "../../deploy/cube", name))
		require.NoError(t, err)
		files[name] = data
	}
	var e *Engine
	var r *Repository
	var view *PublishedReadView
	fixture := disposablecube.StartGoverned(t, files, func(setup disposablecube.GovernedSetup) http.Handler {
		db, err := setup.Admin(ctx)
		require.NoError(t, err)
		defer db.Close()
		for _, statement := range []string{
			"CREATE TABLE records(id BIGINT PRIMARY KEY,org VARCHAR(16) NOT NULL,amount DECIMAL(18,2) NOT NULL)",
			"INSERT INTO records VALUES(1,'orgA',5.05),(2,'orgA',5.05),(3,'orgA',20.20),(4,'orgB',900.99)",
		} {
			if _, err = db.ExecContext(ctx, statement); err != nil {
				t.Fatal("governed synthetic source setup failed (details withheld)")
			}
		}
		e, r, view, _ = productionCubeAcceptanceSetup(t, &setup)
		router := gin.New()
		router.POST("/internal/ontology/cube/admit", e.CubeAdmission)
		return router
	})
	require.NoError(t, fixture.VerifyReaderReadOnly(ctx))
	require.NoError(t, fixture.WaitReady(ctx))
	client, err := fixture.Client(ctx)
	require.NoError(t, err)
	e.cube.loader = client

	// amount becomes a masked output column. It is granted to the reader and is
	// not the row-scope column, so the policy stays applicable; the sum metric
	// built on it is dropped from the effective model.
	require.NoError(t, r.DB().Create(&Attribute{ID: "amount", TenantID: publishedTestTenant, ObjectID: "order", Name: "Amount", Type: AttrDecimal, Bind: "source.records.amount", Mask: MaskMask}).Error)

	result, err := e.QueryCubePublishedView(ctx, publishedTestTenant, "reader", view,
		CubeBusinessQuery{Kind: "detail", ObjectID: "order", AttributeIDs: []string{"id", "org", "amount"}}, []string{"sales"})

	require.NotEmpty(t, result.Rows)
	for _, row := range result.Rows {
		raw := fmt.Sprint(row["amount"])
		require.Equal(t, maskValue(MaskMask, raw), row["amount"],
			"every returned amount must be the backend mask of the source value")
		require.NotContains(t, raw, ".", "a mask never preserves the source decimal")
	}

	// Sorting, filtering and grouping by the masked column stay refused.
	for name, query := range map[string]CubeBusinessQuery{
		"sort":   {Kind: "detail", ObjectID: "order", AttributeIDs: []string{"id", "amount"}, Order: []CubeQueryOrder{{MemberID: "amount", Direction: "asc"}}},
		"filter": {Kind: "detail", ObjectID: "order", AttributeIDs: []string{"id"}, Filters: []CubeQueryFilter{{AttributeID: "amount", Operator: "equals", Values: []string{"5.05"}}}},
		"group":  {Kind: "aggregate", ObjectID: "order", MetricIDs: []string{"total"}, GroupByIDs: []string{"amount"}},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := e.QueryCubePublishedView(ctx, publishedTestTenant, "reader", view, query, []string{"sales"})
			require.ErrorIs(t, err, ErrInvalid)
		})
	}
}
