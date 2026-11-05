package ontology

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestWorkspaceNeverMutatesPublishedEngine(t *testing.T) {
	for _, status := range []int{200, 404, 500} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			eng, repo := newTestEngine(t)
			ctx := context.Background()
			var paths []string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				paths = append(paths, r.URL.Path)
				if r.URL.Path != "/api/weknora/workspace/validate" {
					t.Errorf("workspace used forbidden engine path %s", r.URL.Path)
					w.WriteHeader(500)
					return
				}
				var req WorkspaceValidationRequest
				require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
				require.Contains(t, req.SchemaTTL, "WorkspaceOnly")
				require.Contains(t, req.ShapesTTL, "sh:NodeShape")
				require.Empty(t, req.DataTTL)
				w.WriteHeader(status)
				if status == 200 {
					fmt.Fprint(w, `{"conforms":true,"status":"ok"}`)
				} else {
					fmt.Fprint(w, "secret engine failure")
				}
			}))
			defer srv.Close()
			eng.ec = NewEngineClient(srv.URL, time.Second)
			d, err := eng.CreateDomain(ctx, 7, "tester", &Domain{Name: "WorkspaceOnly"})
			require.NoError(t, err)
			a, err := eng.CreateObject(ctx, 7, "tester", &Object{DomainID: d.ID, Name: "Keep"})
			require.NoError(t, err)
			b, err := eng.CreateObject(ctx, 7, "tester", &Object{DomainID: d.ID, Name: "Merge"})
			require.NoError(t, err)
			_, err = eng.CreateAttribute(ctx, 7, "tester", &Attribute{ObjectID: a.ID, Name: "Required", Type: AttrString, Required: true})
			require.NoError(t, err)
			// Validation has temporary shapes even before regeneration persists them.
			response, err := eng.ValidateDomain(ctx, 7, "tester", d.ID)
			require.NoError(t, err)
			require.False(t, response.Conforms, "Go blockers must be ANDed with engine result")
			require.Equal(t, "model_only", response.ValidationMode)
			require.NotContains(t, response.Detail, "secret")
			if status == 200 {
				require.Equal(t, "engine", response.Source)
			} else {
				require.Equal(t, "builtin", response.Source)
				require.Equal(t, "degraded", response.Status)
				require.Contains(t, response.Detail, "未校验实例")
				if status == 404 {
					require.Contains(t, response.Detail, "unsupported")
				}
			}
			shapes, err := eng.RegenerateShapes(ctx, 7, "tester", d.ID, "strict")
			require.NoError(t, err)
			require.Len(t, shapes, 2)
			_, err = eng.MergeObjects(ctx, 7, "tester", a.ID, b.ID)
			require.NoError(t, err)
			_, err = repo.GetObject(ctx, 7, b.ID)
			require.ErrorIs(t, err, ErrNotFound)
			aligned, err := eng.AdoptAlignment(ctx, 7, "tester", a.ID, "https://schema.org/Thing")
			require.NoError(t, err)
			require.Contains(t, aligned.Description, "非等价公理")
			require.NotContains(t, aligned.Description, "owl:equivalentClass")
			again, err := eng.AdoptAlignment(ctx, 7, "tester", a.ID, "https://schema.org/Thing")
			require.NoError(t, err)
			require.Equal(t, aligned.Description, again.Description)
			changes, err := repo.ListChanges(ctx, 7, d.ID, "")
			require.NoError(t, err)
			require.NotEmpty(t, changes)
			audits, err := repo.ListAudits(ctx, 7, 50)
			require.NoError(t, err)
			require.NotEmpty(t, audits)
			require.Equal(t, []string{"/api/weknora/workspace/validate"}, paths)
		})
	}
}

func TestWorkspaceProjectionStrictReadFailures(t *testing.T) {
	eng, repo := newTestEngine(t)
	ctx := context.Background()
	d, err := eng.CreateDomain(ctx, 7, "tester", &Domain{Name: "Strict"})
	require.NoError(t, err)
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls++; fmt.Fprint(w, `{"conforms":true}`) }))
	defer srv.Close()
	eng.ec = NewEngineClient(srv.URL, time.Second)
	require.NoError(t, repo.DB().Migrator().DropTable(&Shape{}))
	_, err = eng.ValidateDomain(ctx, 7, "tester", d.ID)
	require.Error(t, err)
	require.Equal(t, 0, calls)
	_, err = eng.RegenerateShapes(ctx, 7, "tester", d.ID, "strict")
	require.Error(t, err)
	require.Equal(t, 0, calls)
	_, err = eng.ValidateDomain(ctx, 7, "tester", "missing")
	require.ErrorIs(t, err, ErrNotFound)
}

func TestWorkspaceModelOnlySuccessIsExplicit(t *testing.T) {
	eng, _ := newTestEngine(t)
	ctx := context.Background()
	d, err := eng.CreateDomain(ctx, 7, "tester", &Domain{Name: "Model"})
	require.NoError(t, err)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(404); fmt.Fprint(w, "secret") }))
	defer srv.Close()
	eng.ec = NewEngineClient(srv.URL, time.Second)
	result, err := eng.ValidateDomain(ctx, 7, "tester", d.ID)
	require.NoError(t, err)
	require.True(t, result.Conforms)
	require.Equal(t, "model_only", result.ValidationMode)
	require.True(t, strings.Contains(result.Message, "未校验实例"))
}
