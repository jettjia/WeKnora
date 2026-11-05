package ontology

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"

	"github.com/gin-gonic/gin"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestHandlerCQValidationSafeErrors(t *testing.T) {
	for _, tc := range []struct {
		err    error
		status int
	}{{errors.New("scanner echoed private filter and SELECT secret"), 500}, {invalidInput("private stored input"), 400}, {forbidden("private policy details"), 403}, {ErrNotFound, 404}} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		(&Handler{}).failCQValidation(c, tc.err)
		require.Equal(t, tc.status, w.Code)
		require.NotContains(t, w.Body.String(), "private")
		require.NotContains(t, w.Body.String(), "SELECT")
	}
}

func TestHandlerCQValidationRoutesAndSpec(t *testing.T) {
	router, e := newTestRouter(t)
	ctx := context.Background()
	domain, err := e.CreateDomain(ctx, 7, "tester", &Domain{Name: "CQ test domain", Status: StatusActive})
	require.NoError(t, err)
	obj, err := e.CreateObject(ctx, 7, "tester", &Object{DomainID: domain.ID, Name: "Record"})
	require.NoError(t, err)
	attr, err := e.CreateAttribute(ctx, 7, "tester", &Attribute{ObjectID: obj.ID, Name: "state", Type: AttrString, Bind: "source.records.state"})
	require.NoError(t, err)
	spec := map[string]any{"format": 1, "kind": "object_query", "objectId": obj.ID, "limit": 5, "filters": []any{}, "assertions": []any{map[string]any{"kind": "column_present", "attributeId": attr.ID}}}
	payload := map[string]any{"domainId": domain.ID, "question": "Records contain state?", "verificationSpec": spec}
	w, out := doJSON(router, http.MethodPost, "/api/v1/ontology/cqs", payload)
	require.Equal(t, 200, w.Code, out)
	require.NotNil(t, out["verificationSpec"])
	cqID := out["id"].(string)
	w, out = doJSON(router, http.MethodPut, "/api/v1/ontology/cqs/"+cqID, map[string]any{"question": "Records?"})
	require.Equal(t, 200, w.Code, out)
	require.NotNil(t, out["verificationSpec"], "omitted update must preserve spec")
	w, out = doGET(router, "/api/v1/ontology/domains/"+domain.ID+"/capabilities?source=workspace")
	require.Equal(t, 200, w.Code, out)
	require.Equal(t, "workspace", out["source"])
	w, out = doGET(router, "/api/v1/ontology/cqs/"+cqID+"/validation-runs")
	require.Equal(t, 200, w.Code, out)
	require.EqualValues(t, 0, out["total"])
	w, out = doJSON(router, http.MethodPost, "/api/v1/ontology/cqs/"+cqID+"/verify", nil)
	require.Equal(t, 400, w.Code, out, "no published version never executes workspace")
	w, out = doJSON(router, http.MethodPut, "/api/v1/ontology/cqs/"+cqID, map[string]any{"question": "Records?", "verificationSpec": nil})
	require.Equal(t, 200, w.Code, out)
	require.Nil(t, out["verificationSpec"])
}
