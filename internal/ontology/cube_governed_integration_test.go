//go:build disposable_db

package ontology

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/semantic/cubeclient"
	"github.com/Tencent/WeKnora/internal/testutil/disposablecube"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// This gate runs unchanged deployment hooks against the real backend admission
// handler and a new MySQL reader. SQLite holds synthetic ontology metadata only.
func TestDisposableCubeGovernedAdmission(t *testing.T) {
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
	var material *cubeMaterial
	var admitted, denied atomic.Int64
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
		e, r, view, material = productionCubeAcceptanceSetup(t, &setup)
		e.dbReadOpen = func(context.Context, *Connection) (*gorm.DB, func(), error) {
			return nil, nil, errors.New("direct database opener forbidden in governed acceptance")
		}
		router := gin.New()
		router.POST("/internal/ontology/cube/admit", func(c *gin.Context) {
			e.CubeAdmission(c)
			if c.Writer.Status() == http.StatusOK {
				admitted.Add(1)
			} else {
				denied.Add(1)
			}
		})
		return router
	})
	require.NoError(t, fixture.VerifyReaderReadOnly(ctx))
	readyCtx, readyCancel := context.WithTimeout(ctx, 45*time.Second)
	defer readyCancel()
	require.NoError(t, fixture.WaitReady(readyCtx))
	client, err := fixture.Client(ctx)
	require.NoError(t, err)
	e.cube.loader = client
	identity := func(m *cubeMaterial) context.Context {
		return cubeclient.WithSecurityContext(ctx, cubeclient.SecurityContext{Sub: "reader", TenantID: publishedTestTenant, Groups: []string{"ontology_reader"}, ModelVersionID: view.VersionID(), ArtifactID: m.Artifact.ID, PolicyRevision: m.PolicyRevision, BindingRevision: m.BindingRevision, EffectiveHash: m.EffectiveHash})
	}
	var total string
	for _, model := range material.Artifact.Manifest.Models {
		for _, measure := range model.Measures {
			if model.ObjectID == "order" && measure.ID == "total" {
				total = measure.Member
			}
		}
	}
	require.NotEmpty(t, total)
	query := cubeclient.GovernedQuery{Measures: []string{total}}
	oldIdentity := identity(material)
	for i := 0; i < 2; i++ {
		result, err := client.GovernedLoad(oldIdentity, query)
		require.NoError(t, err)
		require.Len(t, result.Data, 1)
		productionDecimal(t, result.Data[0][total], "30.30")
	}
	rows, err := e.QueryCubePublishedView(ctx, publishedTestTenant, "reader", view, CubeBusinessQuery{Kind: "detail", ObjectID: "order", AttributeIDs: []string{"id", "org", "amount"}, Order: []CubeQueryOrder{{MemberID: "id", Direction: "asc"}}}, []string{"sales"})
	require.NoError(t, err)
	require.Len(t, rows.Rows, 3)
	for i, want := range []string{"5.05", "5.05", "20.20"} {
		require.Equal(t, "orgA", rows.Rows[i]["org"])
		productionDecimal(t, rows.Rows[i]["amount"], want)
	}
	require.Greater(t, admitted.Load(), int64(0))
	before := admitted.Load()
	raw, err := json.Marshal(CubePolicyDefinition{Format: 1, AttributeIDs: []string{"id", "org", "amount"}, MetricIDs: []string{"total"}, Filters: []CubeRowFilter{{AttributeID: "org", Operator: "equals", Values: []string{"orgB"}}}})
	require.NoError(t, err)
	require.NoError(t, r.DB().Model(&CubeReadPolicy{}).Where("tenant_id = ? AND object_id = ? AND user_id = ?", publishedTestTenant, "order", "reader").Update("definition", raw).Error)
	_, err = client.GovernedLoad(oldIdentity, query)
	require.Error(t, err, "old revision must fail even with warmed caches")
	require.Greater(t, denied.Load(), int64(0))
	current, err := e.cubeMaterialFor(ctx, publishedTestTenant, "reader", view)
	require.NoError(t, err)
	require.NotEqual(t, material.PolicyRevision, current.PolicyRevision)
	result, err := client.GovernedLoad(identity(current), query)
	require.NoError(t, err)
	require.Len(t, result.Data, 1)
	productionDecimal(t, result.Data[0][total], "900.99")
	require.Greater(t, admitted.Load(), before)
	require.NoError(t, r.DB().Where("tenant_id = ? AND domain_id = ? AND subject_type = ? AND subject_id = ?", publishedTestTenant, "sales", SubjectUser, "reader").Delete(&Grant{}).Error)
	_, err = client.GovernedLoad(identity(current), query)
	require.Error(t, err, "revoked reader must fail despite warmed caches")
	t.Logf("real production admission/repository/driver/business-detail path accepted; admissions=%d denials=%d; warmed-cache revisions and current grant enforced", admitted.Load(), denied.Load())
}
