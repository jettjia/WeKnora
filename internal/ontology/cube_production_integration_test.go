//go:build disposable_db

package ontology

import (
	"context"
	"encoding/json"
	"math/big"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/cubemodel"
	"github.com/Tencent/WeKnora/internal/ontology/dbinspector"
	"github.com/Tencent/WeKnora/internal/semantic/cubeclient"
	"github.com/Tencent/WeKnora/internal/testutil/disposablecube"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

// This bridge uses actual cubeMaterialFor bytes, not a policy YAML lookalike.
// It proves model/policy compile and MySQL execution only. The isolated runner
// uses a trusted test Cube auth/driver config; production HTTP admission and
// deploy/cube/runtime.js are NOT exercised and must not be claimed as proven.
func TestDisposableCubeProductionPolicy(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	material, view := productionCubeAcceptanceMaterial(t)
	files := map[string][]byte{}
	for _, file := range material.Files {
		files[file.FileName] = []byte(file.Content)
	}
	fixture := disposablecube.Start(t, files)
	db, err := fixture.Admin(ctx)
	require.NoError(t, err)
	defer db.Close()
	for _, statement := range []string{
		"CREATE TABLE records(id BIGINT PRIMARY KEY,org VARCHAR(16) NOT NULL,amount DECIMAL(18,2) NOT NULL)",
		"INSERT INTO records VALUES(1,'orgA',5.05),(2,'orgA',5.05),(3,'orgA',20.20),(4,'orgB',900.99)",
	} {
		if _, err = db.ExecContext(ctx, statement); err != nil {
			t.Fatal("synthetic production-policy setup failed (details withheld)")
		}
	}
	require.NoError(t, fixture.WaitReady(ctx))
	client, err := fixture.Client(ctx)
	require.NoError(t, err)
	sec := cubeclient.SecurityContext{Sub: "reader", TenantID: publishedTestTenant, Groups: []string{"ontology_reader"}, ModelVersionID: view.VersionID(), ArtifactID: material.Artifact.ID, PolicyRevision: material.PolicyRevision, BindingRevision: material.BindingRevision, EffectiveHash: material.EffectiveHash}
	identity := cubeclient.WithSecurityContext(ctx, sec)
	var amount, id, org, total string
	for _, m := range material.Artifact.Manifest.Models {
		if m.ObjectID != "order" {
			continue
		}
		for _, d := range m.Dimensions {
			switch d.ID {
			case "id":
				id = d.Member
			case "org":
				org = d.Member
			case "amount":
				amount = d.Member
			}
		}
		for _, v := range m.Measures {
			if v.ID == "total" {
				total = v.Member
			}
		}
	}
	require.NotEmpty(t, total)
	result, err := client.GovernedLoad(identity, cubeclient.GovernedQuery{Measures: []string{total}})
	require.NoError(t, err)
	require.Len(t, result.Data, 1)
	productionDecimal(t, result.Data[0][total], "30.30")
	rows, err := client.GovernedLoad(identity, cubeclient.GovernedQuery{Dimensions: []string{id, org, amount}, Ungrouped: true, Order: []cubeclient.GovernedOrder{{Member: id, Direction: "asc"}}})
	require.NoError(t, err)
	require.Len(t, rows.Data, 3)
	for i, want := range []string{"5.05", "5.05", "20.20"} {
		require.Equal(t, "orgA", rows.Data[i][org])
		productionDecimal(t, rows.Data[i][amount], want)
	}
	t.Log("actual cubeMaterialFor generated YAML compiled and enforced orgA RLS on real Cube/MySQL; production admission remains outside this gate")
}

// Runs without Docker when selected alone, so production material construction
// remains checkable even when the pinned image registry is unavailable.
func TestDisposableCubeProductionPolicyMaterial(t *testing.T) {
	material, _ := productionCubeAcceptanceMaterial(t)
	require.NotEmpty(t, material.Files)
	require.NotEmpty(t, material.EffectiveHash)
	require.Len(t, material.Models, 1)
}

func productionCubeAcceptanceMaterial(t *testing.T) (*cubeMaterial, *PublishedReadView) {
	t.Helper()
	_, _, view, material := productionCubeAcceptanceSetup(t, nil)
	return material, view
}

// A nil setup is metadata-only; governed acceptance freezes the actual newly
// owned container target before creating the publication.
func productionCubeAcceptanceSetup(t *testing.T, setup *disposablecube.GovernedSetup) (*Engine, *Repository, *PublishedReadView, *cubeMaterial) {
	t.Helper()
	ctx := context.Background()
	e, r, st := publishedTestEngine(t)
	e.actionIdentityResolver = func(context.Context, uint64, string) (types.TenantRole, bool, error) {
		return types.TenantRoleViewer, false, nil
	}
	require.NoError(t, r.DB().Create(&Grant{ID: newID(), TenantID: publishedTestTenant, DomainID: "sales", SubjectType: SubjectUser, SubjectID: "reader", Role: GrantViewer}).Error)
	st.Attributes = []Attribute{
		{ID: "id", TenantID: publishedTestTenant, ObjectID: "order", Name: "ID", Type: AttrInteger, Bind: "source.records.id"},
		{ID: "org", TenantID: publishedTestTenant, ObjectID: "order", Name: "Organization", Type: AttrString, Bind: "source.records.org"},
		{ID: "amount", TenantID: publishedTestTenant, ObjectID: "order", Name: "Amount", Type: AttrDecimal, Bind: "source.records.amount"},
	}
	structure, err := json.Marshal([]SnapshotTable{{Schema: "acceptance", Name: "records", Columns: []dbinspector.ColumnSchema{{Name: "id"}, {Name: "org"}, {Name: "amount"}}}})
	require.NoError(t, err)
	conn := &Connection{ID: "acceptance-source", TenantID: publishedTestTenant, Name: "source", Kind: ConnKindDB, DBType: "mysql", Host: "owned-fixture-not-a-live-endpoint.invalid", Port: 3306, Database: "acceptance", Status: ConnOK, StructureSnapshot: structure}
	if setup != nil {
		e.cfg.SecretKey = cubeSecuritySecret(t)
		conn.Host, conn.Port, conn.Database, conn.Username = setup.NetworkHost, setup.Port, setup.Database, setup.Username
		conn.PasswordEnc, err = encryptSecret(e.cfg.SecretKey, setup.Password)
		require.NoError(t, err)
	}
	require.NoError(t, r.CreateConnection(ctx, conn))
	target, err := resolveDBReadTarget(conn, st.Attributes)
	require.NoError(t, err)
	st.Bindings = nil
	for _, a := range st.Attributes {
		st.Bindings = append(st.Bindings, PublishedBinding{AttributeID: a.ID, ConnectionID: conn.ID, ConnectionName: conn.Name, TargetHash: connectionTargetHash(conn), DBReadTarget: target})
	}
	definition := normalizeCubeDefinition(CubeObjectMappingDefinition{PrimaryKeyAttributeIDs: []string{"id"}, Metrics: []CubeMetricMapping{{MetricID: "total", Aggregation: "sum", AttributeID: "amount"}}})
	mappings := []PublishedCubeObjectMapping{{ObjectID: "order", DomainID: "sales", Definition: definition}}
	spec, err := cubeSourceFromSnapshot(st, publishedTestTenant, mappings, map[string]string{conn.ID: "mysql"})
	require.NoError(t, err)
	artifact, err := cubemodel.Build(spec)
	require.NoError(t, err)
	st.Cube = &CubePublication{Format: 1, ArtifactID: artifact.ID, Spec: artifact.Manifest.Source, Mappings: mappings}
	version := publishedTestVersion(t, r, st, "disposable-cube-production")
	view, err := e.LoadPublishedReadView(ctx, publishedTestTenant, version.ID)
	require.NoError(t, err)
	raw, err := json.Marshal(CubePolicyDefinition{Format: 1, AttributeIDs: []string{"id", "org", "amount"}, MetricIDs: []string{"total"}, Filters: []CubeRowFilter{{AttributeID: "org", Operator: "equals", Values: []string{"orgA"}}}})
	require.NoError(t, err)
	require.NoError(t, r.DB().Create(&CubeReadPolicy{TenantID: publishedTestTenant, ObjectID: "order", UserID: "reader", Definition: raw}).Error)
	e.cube = &cubeRuntime{config: CubeConfig{Enabled: true, Secret: "test-only-not-runtime-secret", AdmissionKey: "test-only-not-runtime-admission"}}
	if setup != nil {
		e.cube.config.Secret, e.cube.config.AdmissionKey = setup.Secret, setup.AdmissionKey
	}
	material, err := e.cubeMaterialFor(ctx, publishedTestTenant, "reader", view)
	require.NoError(t, err)
	return e, r, view, material
}
func productionDecimal(t *testing.T, value any, want string) {
	t.Helper()
	var text string
	switch v := value.(type) {
	case json.Number:
		text = v.String()
	case string:
		text = v
	default:
		t.Fatalf("unexpected decimal type %T", value)
	}
	a, ok := new(big.Rat).SetString(text)
	b, _ := new(big.Rat).SetString(want)
	require.True(t, ok)
	require.Equal(t, 0, a.Cmp(b))
}
