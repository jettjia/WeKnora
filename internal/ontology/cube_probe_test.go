package ontology

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/cubemodel"
	"github.com/Tencent/WeKnora/internal/semantic/cubeclient"
	"github.com/stretchr/testify/require"
)

type cubeProbeFake struct {
	t     *testing.T
	meta  func(context.Context) (*cubeclient.GovernedMetaResponse, error)
	calls int
}

func (f *cubeProbeFake) GovernedLoad(context.Context, cubeclient.GovernedQuery) (*cubeclient.GovernedLoadResponse, error) {
	f.t.Fatal("publication verification must never call /load")
	return nil, errors.New("forbidden load")
}
func (f *cubeProbeFake) GovernedMeta(ctx context.Context) (*cubeclient.GovernedMetaResponse, error) {
	f.calls++
	return f.meta(ctx)
}
func cubeProbeFixture(t *testing.T) (*cubeSecurityFixture, *cubeProbeFake) {
	t.Helper()
	f := newCubeSecurityFixture(t)
	require.NoError(t, f.r.DB().Model(&Grant{}).Where("subject_id = ?", "reader").Update("role", GrantEditor).Error)
	fake := &cubeProbeFake{t: t}
	fake.meta = func(ctx context.Context) (*cubeclient.GovernedMetaResponse, error) {
		m := cubeSecurityMaterial(t, f)
		sec := cubeclient.SecurityContextFromContext(ctx)
		require.Equal(t, "reader", sec.Sub)
		require.Equal(t, publishedTestTenant, sec.TenantID)
		require.Equal(t, f.view.versionID, sec.ModelVersionID)
		require.Equal(t, m.Artifact.ID, sec.ArtifactID)
		require.Equal(t, m.PolicyRevision, sec.PolicyRevision)
		require.Equal(t, m.BindingRevision, sec.BindingRevision)
		require.Equal(t, m.EffectiveHash, sec.EffectiveHash)
		return cubeProbeMeta(t, m), nil
	}
	f.e.cube.loader = fake
	return f, fake
}
func cubeProbeMeta(t *testing.T, m *cubeMaterial) *cubeclient.GovernedMetaResponse {
	t.Helper()
	shape, _, err := cubeProbeShape(m.Files)
	require.NoError(t, err)
	result := &cubeclient.GovernedMetaResponse{Cubes: []cubeclient.GovernedMetaCube{}}
	for name, model := range shape {
		cube := cubeclient.GovernedMetaCube{Name: name, Dimensions: []cubeclient.GovernedMetaMember{}, Measures: []cubeclient.GovernedMetaMember{}}
		for member, typ := range model["dimensions"] {
			cube.Dimensions = append(cube.Dimensions, cubeclient.GovernedMetaMember{Name: member, Type: typ})
		}
		for member, typ := range model["measures"] {
			cube.Measures = append(cube.Measures, cubeclient.GovernedMetaMember{Name: member, Type: typ})
		}
		result.Cubes = append(result.Cubes, cube)
	}
	return result
}
func cubeProbeAuditCount(t *testing.T, f *cubeSecurityFixture) int64 {
	t.Helper()
	var count int64
	require.NoError(t, f.r.DB().Model(&AuditLog{}).Where("action = ?", "cube.compile").Count(&count).Error)
	return count
}

func TestCubeProbeMetadataOnlySnapshotAndStatus(t *testing.T) {
	f, fake := cubeProbeFixture(t)
	status, err := f.e.CubePublicationStatus(context.Background(), publishedTestTenant, "reader", f.view.versionID)
	require.NoError(t, err)
	require.Equal(t, "static-ready", status.Status)
	require.Nil(t, status.ObservedAt)
	require.Zero(t, fake.calls)
	result, err := f.e.VerifyCubePublication(context.Background(), publishedTestTenant, "reader", f.view.versionID)
	require.NoError(t, err)
	require.Equal(t, "compiled", result.Status)
	require.Equal(t, "metadata_match", result.Code)
	require.Equal(t, "publication_snapshot", result.StoreMode)
	require.Equal(t, "metadata_only", result.Evidence)
	require.Equal(t, 2, result.ModelCount)
	require.Equal(t, 6, result.MemberCount)
	require.NotNil(t, result.ObservedAt)
	require.Equal(t, 1, fake.calls)
	require.EqualValues(t, 1, cubeProbeAuditCount(t, f))
	f.e.cube.loader = nil
	status, err = f.e.CubePublicationStatus(context.Background(), publishedTestTenant, "reader", f.view.versionID)
	require.NoError(t, err)
	require.Equal(t, "compiled", status.Status)
	var audits []AuditLog
	require.NoError(t, f.r.DB().Where("action = ?", "cube.compile").Find(&audits).Error)
	encoded, _ := json.Marshal(audits)
	for _, secret := range []string{f.password, f.hiddenPassword, "business.invalid", "SELECT", "sql_table", "ontology_reader"} {
		require.NotContains(t, string(encoded), secret)
	}
}

func TestCubeProbeExactPublicPermittedSets(t *testing.T) {
	for _, kind := range []string{"nil", "empty", "extra model", "missing model", "missing member", "wrong type", "extra private member", "duplicate"} {
		t.Run(kind, func(t *testing.T) {
			f, fake := cubeProbeFixture(t)
			meta := cubeProbeMeta(t, cubeSecurityMaterial(t, f))
			switch kind {
			case "nil":
				meta = nil
			case "empty":
				meta.Cubes = nil
			case "extra model":
				meta.Cubes = append(meta.Cubes, cubeclient.GovernedMetaCube{Name: "private"})
			case "missing model":
				meta.Cubes = meta.Cubes[:1]
			case "missing member":
				meta.Cubes[0].Dimensions = meta.Cubes[0].Dimensions[:1]
			case "wrong type":
				meta.Cubes[0].Dimensions[0].Type = "time"
			case "extra private member":
				meta.Cubes[0].Dimensions = append(meta.Cubes[0].Dimensions, cubeclient.GovernedMetaMember{Name: meta.Cubes[0].Name + ".secret", Type: "string"})
			case "duplicate":
				meta.Cubes[1] = meta.Cubes[0]
			}
			fake.meta = func(context.Context) (*cubeclient.GovernedMetaResponse, error) { return meta, nil }
			result, err := f.e.VerifyCubePublication(context.Background(), publishedTestTenant, "reader", f.view.versionID)
			require.NoError(t, err)
			require.Equal(t, "error", result.Status)
			require.Equal(t, "metadata_mismatch", result.Code)
		})
	}
}

func TestCubeProbeMasksAndPoliciesDriveExpectedMembers(t *testing.T) {
	f, _ := cubeProbeFixture(t)
	cubeSecuritySetPolicy(t, f, "order", CubePolicyDefinition{Format: 1, AttributeIDs: []string{"title"}, MetricIDs: []string{"total", "sum-amount"}, AllowAll: true})
	result, err := f.e.VerifyCubePublication(context.Background(), publishedTestTenant, "reader", f.view.versionID)
	require.NoError(t, err)
	require.Equal(t, "compiled", result.Status)
	require.Equal(t, 4, result.MemberCount)
	cubeSecurityMask(t, f, "mask", "source.records.title", MaskHash)
	result, err = f.e.VerifyCubePublication(context.Background(), publishedTestTenant, "reader", f.view.versionID)
	require.NoError(t, err)
	require.Equal(t, "compiled", result.Status)
	// The masked key stays as an output-only dimension; its measures go.
	require.Equal(t, 3, result.MemberCount)
}

func TestCubeProbeRequiresEditorAndExactVersion(t *testing.T) {
	f, fake := cubeProbeFixture(t)
	require.NoError(t, f.r.DB().Model(&Grant{}).Where("subject_id = ?", "reader").Update("role", GrantViewer).Error)
	for _, call := range []func(context.Context, uint64, string, string) (*CubeCompileObservation, error){f.e.VerifyCubePublication, f.e.CubePublicationStatus} {
		_, err := call(context.Background(), publishedTestTenant, "reader", f.view.versionID)
		require.ErrorIs(t, err, ErrForbidden)
		_, err = call(context.Background(), publishedTestTenant, "reader", "")
		require.Error(t, err)
		_, err = call(context.Background(), publishedTestTenant+1, "reader", f.view.versionID)
		require.Error(t, err)
		_, err = call(context.Background(), publishedTestTenant, "", f.view.versionID)
		require.Error(t, err)
	}
	require.Zero(t, fake.calls)
	require.Zero(t, cubeProbeAuditCount(t, f))
}

func TestCubeProbeDiscardsChangedAuthorityAndMaterial(t *testing.T) {
	for _, change := range []string{"grant", "policy", "credential", "connection", "mask"} {
		t.Run(change, func(t *testing.T) {
			f, fake := cubeProbeFixture(t)
			meta := cubeProbeMeta(t, cubeSecurityMaterial(t, f))
			fake.meta = func(context.Context) (*cubeclient.GovernedMetaResponse, error) {
				switch change {
				case "grant":
					require.NoError(t, f.r.DB().Model(&Grant{}).Where("subject_id = ?", "reader").Update("role", GrantViewer).Error)
				case "policy":
					cubeSecuritySetPolicy(t, f, "order", CubePolicyDefinition{Format: 1, AttributeIDs: []string{"title"}, AllowAll: true})
				case "credential":
					require.NoError(t, f.r.DB().Model(&Connection{}).Where("id = ?", "security-source").Update("password_enc", "changed").Error)
				case "connection":
					require.NoError(t, f.r.DB().Where("id = ?", "security-source").Delete(&Connection{}).Error)
				case "mask":
					cubeSecurityMask(t, f, "newmask", "source.records.title", MaskHash)
				}
				return meta, nil
			}
			_, err := f.e.VerifyCubePublication(context.Background(), publishedTestTenant, "reader", f.view.versionID)
			require.Error(t, err)
			require.Zero(t, cubeProbeAuditCount(t, f))
		})
	}
}

func TestCubeProbeStatusInvalidatesStaleAndOtherUserAudit(t *testing.T) {
	f, _ := cubeProbeFixture(t)
	_, err := f.e.VerifyCubePublication(context.Background(), publishedTestTenant, "reader", f.view.versionID)
	require.NoError(t, err)
	cubeSecuritySetPolicy(t, f, "order", CubePolicyDefinition{Format: 1, AttributeIDs: []string{"title"}, AllowAll: true})
	status, err := f.e.CubePublicationStatus(context.Background(), publishedTestTenant, "reader", f.view.versionID)
	require.NoError(t, err)
	require.Equal(t, "static-ready", status.Status)
	require.Nil(t, status.ObservedAt)
	require.NoError(t, f.r.DB().Model(&AuditLog{}).Where("action = ?", "cube.compile").Update("user_id", "someone-else").Error)
	status, err = f.e.CubePublicationStatus(context.Background(), publishedTestTenant, "reader", f.view.versionID)
	require.NoError(t, err)
	require.Equal(t, "static-ready", status.Status)
}

func TestCubeProbeCanonicalArtifactStoreAndDBOnlyStatus(t *testing.T) {
	f, fake := cubeProbeFixture(t)
	dir := filepath.Join(t.TempDir(), "artifacts")
	f.e.cube.config.ArtifactDir = dir
	result, err := f.e.VerifyCubePublication(context.Background(), publishedTestTenant, "reader", f.view.versionID)
	require.NoError(t, err)
	require.Equal(t, "compiled", result.Status)
	require.Equal(t, "artifact_store", result.StoreMode)
	artifact, err := cubemodel.Load(dir, result.ArtifactID)
	require.NoError(t, err)
	for _, content := range artifact.Files {
		require.NotContains(t, string(content), "ontology_reader")
		require.NotContains(t, string(content), f.password)
	}
	require.NoError(t, os.RemoveAll(dir))
	fake.meta = func(context.Context) (*cubeclient.GovernedMetaResponse, error) {
		t.Fatal("GET status contacted Cube")
		return nil, nil
	}
	status, err := f.e.CubePublicationStatus(context.Background(), publishedTestTenant, "reader", f.view.versionID)
	require.NoError(t, err)
	require.Equal(t, "compiled", status.Status)
	_, err = os.Stat(dir)
	require.True(t, os.IsNotExist(err))
}

func TestCubeProbeSanitizedFailureStoreFailureAndCancellation(t *testing.T) {
	f, fake := cubeProbeFixture(t)
	fake.meta = func(context.Context) (*cubeclient.GovernedMetaResponse, error) {
		return nil, errors.New("SECRET SQL business.invalid")
	}
	result, err := f.e.VerifyCubePublication(context.Background(), publishedTestTenant, "reader", f.view.versionID)
	require.NoError(t, err)
	require.Equal(t, "metadata_failed", result.Code)
	encoded, _ := json.Marshal(result)
	require.NotContains(t, string(encoded), "SECRET")
	require.NotContains(t, string(encoded), "business.invalid")
	file := filepath.Join(t.TempDir(), "file")
	require.NoError(t, os.WriteFile(file, []byte("not a directory"), 0600))
	f.e.cube.config.ArtifactDir = file
	result, err = f.e.VerifyCubePublication(context.Background(), publishedTestTenant, "reader", f.view.versionID)
	require.NoError(t, err)
	require.Equal(t, "artifact_store_failed", result.Code)
	require.Equal(t, 1, fake.calls)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = f.e.VerifyCubePublication(ctx, publishedTestTenant, "reader", f.view.versionID)
	require.ErrorIs(t, err, context.Canceled)
}

func TestCubeProbeShapeUsesOnlyExplicitPublicModelsAndMembers(t *testing.T) {
	files := []cubeEffectiveFile{{FileName: "fixture.yml", Content: `cubes:
  - name: visible
    public: true
    dimensions:
      - name: id
        type: string
        public: true
      - name: private_id
        type: string
        public: false
    measures:
      - name: total
        type: count
        public: true
      - name: hidden_sum
        type: sum
        public: false
`}, {FileName: "private.yml", Content: "cubes:\n  - name: private_model\n    public: false\n"}}
	shape, count, err := cubeProbeShape(files)
	require.NoError(t, err)
	require.Equal(t, 2, count)
	require.Equal(t, cubeProbeExpected{"visible": {"dimensions": {"visible.id": "string"}, "measures": {"visible.total": "number"}}}, shape)
	require.True(t, cubeProbeMatches(shape, &cubeclient.GovernedMetaResponse{Cubes: []cubeclient.GovernedMetaCube{{Name: "visible", Dimensions: []cubeclient.GovernedMetaMember{{Name: "visible.id", Type: "string"}}, Measures: []cubeclient.GovernedMetaMember{{Name: "visible.total", Type: "number"}}}}}))
	for _, content := range []string{"invalid: [", "cubes: []", "cubes: [null]", "cubes:\n - public: true\n", "cubes:\n - name: hidden\n   public: false\n"} {
		_, _, err := cubeProbeShape([]cubeEffectiveFile{{Content: content}})
		require.Error(t, err)
	}
}

func TestCubeProbeHTTPRoutesAndSafeStatus(t *testing.T) {
	f, _ := cubeProbeFixture(t)
	router := cubeHandlerRouter(f.e, publishedTestTenant, "reader")
	for _, request := range []struct{ method, path string }{{http.MethodPost, "cube-verify"}, {http.MethodGet, "cube-status"}} {
		response := httptest.NewRecorder()
		router.ServeHTTP(response, httptest.NewRequest(request.method, "/api/v1/ontology/versions/"+f.view.versionID+"/"+request.path, nil))
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		require.True(t, strings.Contains(response.Body.String(), `"evidence":"metadata_only"`))
		require.NotContains(t, response.Body.String(), f.password)
	}
}
