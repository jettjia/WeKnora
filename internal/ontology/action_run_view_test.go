package ontology

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestActionRunListUsesSameReadScopeAsDetail(t *testing.T) {
	ctx := context.Background()
	e, a, _ := newFrozenRunFixture(t, true, func(http.ResponseWriter, *http.Request) { t.Error("read must not execute") })
	res := submitFrozenRun(t, e, a)
	_, err := e.GetRunView(ctx, 7, "stranger", res.RunID)
	require.ErrorIs(t, err, ErrForbidden)
	list, err := e.ListRunsForUser(ctx, 7, "stranger", "", "")
	require.NoError(t, err)
	require.Empty(t, list)
	list, err = e.ListRunsForUser(ctx, 7, "approver", "", "")
	require.NoError(t, err)
	require.Len(t, list, 1)
}

func TestActionRunResponseDoesNotExposeRawSensitiveValues(t *testing.T) {
	ctx := context.Background()
	e, a, _ := newFrozenRunFixture(t, true, func(http.ResponseWriter, *http.Request) { t.Error("preview must not execute") })
	o, err := e.CreateObject(ctx, 7, "requester", &Object{DomainID: a.DomainID, Name: "联系记录", Status: ObjectPublished})
	require.NoError(t, err)
	_, err = e.CreateAttribute(ctx, 7, "requester", &Attribute{ObjectID: o.ID, Name: "phone", Type: AttrString, Mask: MaskMask})
	require.NoError(t, err)
	a.TargetObjectID = o.ID
	a.ParamsSchema = types.JSON(`[{"name":"phone","type":"string","required":true},{"name":"public","type":"string","required":true}]`)
	require.NoError(t, e.repo.SaveAction(ctx, a))
	res, err := e.RunAction(ctx, 7, "requester", a.ID, map[string]any{"phone": "private-value-123", "public": "visible"}, "rest")
	require.NoError(t, err)
	stored, err := e.repo.GetRun(ctx, 7, res.RunID)
	require.NoError(t, err)
	require.Contains(t, string(stored.Params), "private-value-123")
	// Even raw repository records must not serialize executable bytes.
	raw, err := json.Marshal(stored)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "private-value-123")
	view, err := e.GetRunView(ctx, 7, "approver", res.RunID)
	require.NoError(t, err)
	raw, err = json.Marshal(view)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "private-value-123")
	require.Contains(t, string(raw), "visible")
	preview, err := e.PreviewRun(ctx, 7, "approver", res.RunID)
	require.NoError(t, err)
	raw, err = json.Marshal(preview)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "private-value-123")
	// Rendering must never mutate the persisted execution parameter bytes.
	stored, err = e.repo.GetRun(ctx, 7, res.RunID)
	require.NoError(t, err)
	require.Contains(t, string(stored.Params), "private-value-123")
}

func TestActionRunRejectsCredentialParametersBeforePersistence(t *testing.T) {
	ctx := context.Background()
	e, a, _ := newFrozenRunFixture(t, true, func(http.ResponseWriter, *http.Request) { t.Error("credential must not dispatch") })
	a.ParamsSchema = types.JSON(`[{"name":"payload","type":"object","required":true}]`)
	require.NoError(t, e.repo.SaveAction(ctx, a))
	_, err := e.RunAction(ctx, 7, "requester", a.ID, map[string]any{"payload": map[string]any{"api_token": "do-not-freeze"}}, "rest")
	require.ErrorIs(t, err, ErrInvalid)
	var count int64
	require.NoError(t, e.repo.DB().Model(&ActionRun{}).Count(&count).Error)
	require.Zero(t, count)
}

func TestHandlerActionRunFrozenDetailAndPreview(t *testing.T) {
	router, e := newTestRouter(t)
	ctx := context.Background()
	d, err := e.CreateDomain(ctx, 7, "tester", &Domain{Name: "审批域", Status: StatusActive})
	require.NoError(t, err)
	a, err := e.CreateAction(ctx, 7, "tester", &Action{DomainID: d.ID, Name: "行动", Status: ObjectPublished, Binding: ActionBindingAPI, ApprovalRequired: true, Impact: "冻结影响", BindingConfig: types.JSON(`{"source":"inline","url":"http://example.invalid/action","method":"POST","authType":"none"}`), ParamsSchema: types.JSON(`[{"name":"public","type":"string"}]`)})
	require.NoError(t, err)
	res, err := e.RunAction(ctx, 7, "tester", a.ID, map[string]any{"public": "shown"}, "rest")
	require.NoError(t, err)
	a.Impact = "新影响"
	require.NoError(t, e.repo.SaveAction(ctx, a))
	w, body := doGET(router, "/api/v1/ontology/action-runs/"+res.RunID)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Equal(t, "冻结影响", body["actionImpact"])
	require.Equal(t, true, body["canApprove"])
	w, body = doGET(router, "/api/v1/ontology/action-runs/"+res.RunID+"/preview")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Equal(t, "frozen_contract", body["definitionSource"])
	require.Equal(t, "none", body["dataSource"])
	require.Equal(t, "冻结影响", body["impact"])
	require.NotContains(t, w.Body.String(), "example.invalid")
	legacy := &ActionRun{ID: newID(), TenantID: 7, ActionID: a.ID, DomainID: d.ID, Status: RunPending, Params: types.JSON(`{"token":"legacy-secret"}`), Result: types.JSON(`{"response":"legacy-secret"}`)}
	require.NoError(t, e.repo.CreateRun(ctx, legacy))
	w, body = doGET(router, "/api/v1/ontology/action-runs/"+legacy.ID+"/preview")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Equal(t, false, body["executable"])
	require.NotContains(t, w.Body.String(), "legacy-secret")
	w, _ = doGET(router, "/api/v1/ontology/action-runs/"+legacy.ID)
	require.NotContains(t, w.Body.String(), "legacy-secret")
}
