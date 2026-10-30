package ontology

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func publishTwinTestScene(t *testing.T, eng *Engine, tenant uint64, user, reviewer, domainID, sceneID, suffix string) *TwinVersionView {
	t.Helper()
	ctx := context.Background()
	run, err := eng.StartTwinRun(ctx, tenant, user, false, sceneID, TwinRunInput{
		SessionID: "sess-" + suffix, AgentID: "agent-1", Prompt: "生成场景", Mode: TwinModeSpec,
	})
	require.NoError(t, err)
	html := twinTestHTML(t, twinTestSpec(sceneID, domainID))
	attachFakeArtifact(t, eng, html)
	version, err := eng.AdoptTwinArtifact(ctx, tenant, user, false, run.ID, TwinAdoptInput{
		SessionID: "sess-" + suffix, MessageID: "msg-" + suffix, ArtifactIndex: 0, HTML: html,
	})
	require.NoError(t, err)
	_, err = eng.SubmitTwinVersion(ctx, tenant, user, false, version.ID)
	require.NoError(t, err)
	_, err = eng.ApproveTwinVersion(ctx, tenant, reviewer, false, version.ID, "ok")
	require.NoError(t, err)
	published, err := eng.PublishTwinVersion(ctx, tenant, user, false, version.ID)
	require.NoError(t, err)
	return published
}

func TestTwinSceneShare(t *testing.T) {
	ctx := context.Background()
	eng, _ := newTestEngine(t)
	const tenant = uint64(7)
	const user = "tester"
	const viewer = "viewer"
	dom, _ := seedTwinDomain(t, eng, tenant, user)
	addTwinReviewer(t, eng, tenant, dom.ID, "reviewer")
	addTwinGrant(t, eng, tenant, dom.ID, viewer, GrantViewer)
	addTwinGrant(t, eng, tenant, dom.ID, "sharer", GrantEditor)

	scene, err := eng.CreateTwinScene(ctx, tenant, user, false, TwinSceneCreateInput{
		DomainID: dom.ID, Title: "设备维保运行台",
	})
	require.NoError(t, err)

	// Sharing before publishing is a state conflict, not a silent draft link.
	_, err = eng.CreateTwinSceneShare(ctx, tenant, user, false, scene.ID, TwinShareCreateInput{})
	require.Error(t, err)
	require.True(t, errors.Is(err, ErrTwinConflict))

	v1 := publishTwinTestScene(t, eng, tenant, user, "reviewer", dom.ID, scene.ID, "v1")

	created, err := eng.CreateTwinSceneShare(ctx, tenant, user, false, scene.ID, TwinShareCreateInput{ExpiresInHours: 24})
	require.NoError(t, err)
	require.True(t, len(created.Token) > 20)
	require.Contains(t, created.Token, "tw_")
	require.Equal(t, v1.ID, created.VersionID)
	require.Equal(t, TwinShareActive, created.Status)
	require.Len(t, created.TokenPrefix, 10)

	// Only the hash is stored: looking up the raw token must miss.
	_, err = eng.repo.GetTwinSceneShareByTokenHash(ctx, tenant, created.Token)
	require.ErrorIs(t, err, ErrNotFound)
	stored, err := eng.repo.GetTwinSceneShareByTokenHash(ctx, tenant, twinShareTokenHash(created.Token))
	require.NoError(t, err)
	require.NotContains(t, stored.TokenHash, created.Token)

	// A domain viewer without any scene ACL entry can open the share.
	open, err := eng.OpenTwinShare(ctx, tenant, viewer, false, created.Token)
	require.NoError(t, err)
	require.Equal(t, scene.ID, open.Scene.ID)
	require.Equal(t, v1.ID, open.Version.ID)
	require.Equal(t, TwinScenePublished, open.Scene.Status)

	stored, err = eng.repo.GetTwinSceneShareByTokenHash(ctx, tenant, twinShareTokenHash(created.Token))
	require.NoError(t, err)
	require.EqualValues(t, 1, stored.AccessCount)
	require.NotNil(t, stored.LastAccessAt)

	rendered, err := eng.RenderTwinShare(ctx, tenant, viewer, false, created.Token)
	require.NoError(t, err)
	require.Contains(t, rendered, "window.__TWIN_DATA__")
	require.Contains(t, rendered, "设备维保域")

	// No domain grant, wrong tenant, and unknown token are all denied.
	_, err = eng.OpenTwinShare(ctx, tenant, "outsider", false, created.Token)
	require.True(t, errors.Is(err, ErrTwinForbidden))
	_, err = eng.OpenTwinShare(ctx, uint64(8), viewer, false, created.Token)
	require.ErrorIs(t, err, ErrNotFound)
	_, err = eng.OpenTwinShare(ctx, tenant, viewer, false, "tw_unknown")
	require.ErrorIs(t, err, ErrNotFound)

	// The share survives a private scene: it is an explicit capability for
	// people who already hold the domain data grant.
	_, err = eng.SetTwinSceneVisibility(ctx, tenant, user, false, scene.ID, TwinVisibilityPrivate)
	require.NoError(t, err)
	_, err = eng.OpenTwinShare(ctx, tenant, viewer, false, created.Token)
	require.NoError(t, err)
	_, err = eng.GetTwinSceneDetail(ctx, tenant, viewer, false, scene.ID)
	require.True(t, errors.Is(err, ErrTwinForbidden))

	// A viewer cannot create or list share links.
	_, err = eng.CreateTwinSceneShare(ctx, tenant, viewer, false, scene.ID, TwinShareCreateInput{})
	require.True(t, errors.Is(err, ErrTwinForbidden))
	_, err = eng.ListTwinSceneShares(ctx, tenant, viewer, false, scene.ID)
	require.True(t, errors.Is(err, ErrTwinForbidden))

	// A second published version does not move an existing pinned share.
	v2 := publishTwinTestScene(t, eng, tenant, user, "reviewer", dom.ID, scene.ID, "v2")
	open, err = eng.OpenTwinShare(ctx, tenant, viewer, false, created.Token)
	require.NoError(t, err)
	require.Equal(t, v1.ID, open.Version.ID)
	require.NotEqual(t, v2.ID, open.Version.ID)

	// Explicit pin works for older published versions.
	pinned, err := eng.CreateTwinSceneShare(ctx, tenant, user, false, scene.ID, TwinShareCreateInput{
		ExpiresInHours: 24, VersionID: v1.ID,
	})
	require.NoError(t, err)
	open, err = eng.OpenTwinShare(ctx, tenant, viewer, false, pinned.Token)
	require.NoError(t, err)
	require.Equal(t, v1.ID, open.Version.ID)

	// A candidate version cannot be shared.
	run, err := eng.StartTwinRun(ctx, tenant, user, false, scene.ID, TwinRunInput{
		SessionID: "sess-candidate", AgentID: "agent-1", Prompt: "candidate",
	})
	require.NoError(t, err)
	candidateHTML := twinTestHTML(t, twinTestSpec(scene.ID, dom.ID))
	attachFakeArtifact(t, eng, candidateHTML)
	candidate, err := eng.AdoptTwinArtifact(ctx, tenant, user, false, run.ID, TwinAdoptInput{
		SessionID: "sess-candidate", MessageID: "msg-candidate", HTML: candidateHTML,
	})
	require.NoError(t, err)
	_, err = eng.CreateTwinSceneShare(ctx, tenant, user, false, scene.ID, TwinShareCreateInput{VersionID: candidate.ID})
	require.True(t, errors.Is(err, ErrTwinConflict))

	// Expired links are gone.
	require.NoError(t, eng.repo.db.Model(&TwinSceneShare{}).
		Where("id = ?", pinned.ID).Update("expires_at", time.Now().Add(-time.Minute)).Error)
	_, err = eng.OpenTwinShare(ctx, tenant, viewer, false, pinned.Token)
	require.True(t, errors.Is(err, ErrTwinGone))

	// Revoked links are gone and cannot be revived.
	require.NoError(t, eng.RevokeTwinSceneShare(ctx, tenant, user, false, created.ID))
	_, err = eng.OpenTwinShare(ctx, tenant, viewer, false, created.Token)
	require.True(t, errors.Is(err, ErrTwinGone))

	shares, err := eng.ListTwinSceneShares(ctx, tenant, user, false, scene.ID)
	require.NoError(t, err)
	require.Len(t, shares, 2)
	statusByID := map[string]string{}
	for _, s := range shares {
		statusByID[s.ID] = s.Status
	}
	require.Equal(t, TwinShareRevoked, statusByID[created.ID])
	require.Equal(t, TwinShareExpired, statusByID[pinned.ID])

	// A non-admin's link dies when the creator loses the domain grant
	// (offboarding), while a tenant admin can still recover it.
	_, err = eng.SetTwinSceneVisibility(ctx, tenant, user, false, scene.ID, TwinVisibilityDomainGrant)
	require.NoError(t, err)
	byEditor, err := eng.CreateTwinSceneShare(ctx, tenant, "sharer", false, scene.ID, TwinShareCreateInput{ExpiresInHours: 24})
	require.NoError(t, err)
	_, err = eng.OpenTwinShare(ctx, tenant, viewer, false, byEditor.Token)
	require.NoError(t, err)
	require.NoError(t, eng.repo.db.Where(
		"tenant_id = ? AND domain_id = ? AND subject_type = ? AND subject_id = ?",
		tenant, dom.ID, SubjectUser, "sharer",
	).Delete(&Grant{}).Error)
	_, err = eng.OpenTwinShare(ctx, tenant, viewer, false, byEditor.Token)
	require.True(t, errors.Is(err, ErrTwinGone))
	_, err = eng.OpenTwinShare(ctx, tenant, "admin-user", true, byEditor.Token)
	require.NoError(t, err)
}

func TestTwinSceneShareExpiryBounds(t *testing.T) {
	ctx := context.Background()
	eng, _ := newTestEngine(t)
	const tenant = uint64(7)
	const user = "tester"
	dom, _ := seedTwinDomain(t, eng, tenant, user)
	addTwinReviewer(t, eng, tenant, dom.ID, "reviewer")
	scene, err := eng.CreateTwinScene(ctx, tenant, user, false, TwinSceneCreateInput{DomainID: dom.ID})
	require.NoError(t, err)
	publishTwinTestScene(t, eng, tenant, user, "reviewer", dom.ID, scene.ID, "v1")

	for _, hours := range []int{-1, 2161} {
		_, err = eng.CreateTwinSceneShare(ctx, tenant, user, false, scene.ID, TwinShareCreateInput{ExpiresInHours: hours})
		require.True(t, errors.Is(err, ErrTwinInvalid), "hours=%d", hours)
	}
}

func TestTwinSchedule(t *testing.T) {
	ctx := context.Background()
	eng, _ := newTestEngine(t)
	const tenant = uint64(7)
	const user = "tester"
	const viewer = "viewer"
	dom, _ := seedTwinDomain(t, eng, tenant, user)
	addTwinReviewer(t, eng, tenant, dom.ID, "reviewer")
	addTwinGrant(t, eng, tenant, dom.ID, viewer, GrantViewer)
	scene, err := eng.CreateTwinScene(ctx, tenant, user, false, TwinSceneCreateInput{
		DomainID: dom.ID, Title: "设备维保运行台",
	})
	require.NoError(t, err)
	publishTwinTestScene(t, eng, tenant, user, "reviewer", dom.ID, scene.ID, "v1")

	// Unpublished scene: the probe records "skipped" instead of failing.
	draft, err := eng.CreateTwinScene(ctx, tenant, user, false, TwinSceneCreateInput{DomainID: dom.ID, Title: "草稿"})
	require.NoError(t, err)
	draftSchedule, err := eng.CreateTwinSchedule(ctx, tenant, user, false, draft.ID, TwinScheduleInput{Cron: "*/15 * * * *"})
	require.NoError(t, err)
	draftSchedule, err = eng.RunTwinScheduleNow(ctx, tenant, user, false, draftSchedule.ID)
	require.NoError(t, err)
	require.Equal(t, TwinScheduleSkipped, draftSchedule.LastStatus)

	// Too-frequent and malformed expressions are rejected.
	for _, expr := range []string{"* * * * *", "*/2 * * * *", "not a cron", ""} {
		_, err = eng.CreateTwinSchedule(ctx, tenant, user, false, scene.ID, TwinScheduleInput{Cron: expr})
		require.True(t, errors.Is(err, ErrTwinInvalid), "expr=%q", expr)
	}

	schedule, err := eng.CreateTwinSchedule(ctx, tenant, user, false, scene.ID, TwinScheduleInput{Cron: "*/15 * * * *"})
	require.NoError(t, err)
	require.True(t, schedule.Enabled)
	require.NotNil(t, schedule.NextRunAt)
	require.Equal(t, TwinScheduleNever, schedule.LastStatus)

	// A viewer can list but cannot mutate.
	listed, err := eng.ListTwinSchedules(ctx, tenant, viewer, false, scene.ID)
	require.NoError(t, err)
	require.Len(t, listed, 1)
	_, err = eng.CreateTwinSchedule(ctx, tenant, viewer, false, scene.ID, TwinScheduleInput{Cron: "0 * * * *"})
	require.True(t, errors.Is(err, ErrTwinForbidden))
	_, err = eng.UpdateTwinSchedule(ctx, tenant, viewer, false, schedule.ID, TwinScheduleInput{Enabled: boolPtr(false)})
	require.True(t, errors.Is(err, ErrTwinForbidden))

	// Immediate probe: OK, fingerprint and counts stored, no rows copied.
	ran, err := eng.RunTwinScheduleNow(ctx, tenant, user, false, schedule.ID)
	require.NoError(t, err)
	require.Equal(t, TwinScheduleOK, ran.LastStatus)
	require.NotEmpty(t, ran.LastDataHash)
	require.EqualValues(t, 1, ran.RunCount)
	require.NotNil(t, ran.LastRunAt)
	require.GreaterOrEqual(t, ran.LastEntities, 0)
	require.Nil(t, ran.LastChangeAt)

	// Simulated drift: a different previous fingerprint marks the change time.
	require.NoError(t, eng.repo.db.Model(&TwinSceneSchedule{}).
		Where("id = ?", schedule.ID).Update("last_data_hash", "previous-hash").Error)
	schedule, err = eng.repo.GetTwinSchedule(ctx, tenant, schedule.ID)
	require.NoError(t, err)
	ran, err = eng.RunTwinScheduleNow(ctx, tenant, user, false, schedule.ID)
	require.NoError(t, err)
	require.NotNil(t, ran.LastChangeAt)
	require.EqualValues(t, 2, ran.RunCount)

	// Disable clears the next run; enabling recomputes it.
	disabled, err := eng.UpdateTwinSchedule(ctx, tenant, user, false, schedule.ID, TwinScheduleInput{Enabled: boolPtr(false)})
	require.NoError(t, err)
	require.False(t, disabled.Enabled)
	require.Nil(t, disabled.NextRunAt)

	enabled, err := eng.UpdateTwinSchedule(ctx, tenant, user, false, schedule.ID, TwinScheduleInput{
		Enabled: boolPtr(true), Cron: "0 * * * *",
	})
	require.NoError(t, err)
	require.True(t, enabled.Enabled)
	require.Equal(t, "0 * * * *", enabled.Cron)
	require.NotNil(t, enabled.NextRunAt)

	// The worker claims due rows and advances next_run_at.
	require.NoError(t, eng.repo.db.Model(&TwinSceneSchedule{}).
		Where("id = ?", schedule.ID).Update("next_run_at", time.Now().Add(-time.Minute)).Error)
	require.GreaterOrEqual(t, eng.RunDueTwinSchedules(ctx), 1)
	due, err := eng.repo.GetTwinSchedule(ctx, tenant, schedule.ID)
	require.NoError(t, err)
	require.True(t, due.NextRunAt.After(time.Now()))
	require.Equal(t, TwinScheduleOK, due.LastStatus)

	require.NoError(t, eng.DeleteTwinSchedule(ctx, tenant, user, false, schedule.ID))
	_, err = eng.repo.GetTwinSchedule(ctx, tenant, schedule.ID)
	require.ErrorIs(t, err, ErrNotFound)
}

func TestTwinCronNextRun(t *testing.T) {
	from := time.Date(2026, 10, 29, 8, 7, 0, 0, time.Local)
	next, err := twinNextRun("*/15 * * * *", from)
	require.NoError(t, err)
	require.Equal(t, time.Date(2026, 10, 29, 8, 15, 0, 0, time.Local), next)

	next, err = twinNextRun("0 9 * * *", from)
	require.NoError(t, err)
	require.Equal(t, time.Date(2026, 10, 29, 9, 0, 0, 0, time.Local), next)
}

func boolPtr(v bool) *bool { return &v }

// twinGETShare calls the share endpoints with the capability in a header, not
// in the path, so access logs never contain the token.
func twinGETShare(r *gin.Engine, path, token string) (*httptest.ResponseRecorder, map[string]any) {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Header.Set(TwinShareTokenHeader, token)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	var out map[string]any
	if w.Body.Len() > 0 {
		_ = json.Unmarshal(w.Body.Bytes(), &out)
	}
	return w, out
}

func TestTwinShareAndScheduleHandlers(t *testing.T) {
	ctx := context.Background()
	eng, _ := newTestEngine(t)
	const tenant = uint64(7)
	const user = "tester"
	const viewer = "viewer"
	dom, _ := seedTwinDomain(t, eng, tenant, user)
	addTwinReviewer(t, eng, tenant, dom.ID, "reviewer")
	addTwinGrant(t, eng, tenant, dom.ID, viewer, GrantViewer)
	scene, err := eng.CreateTwinScene(ctx, tenant, user, false, TwinSceneCreateInput{DomainID: dom.ID, Title: "设备维保运行台"})
	require.NoError(t, err)
	publishTwinTestScene(t, eng, tenant, user, "reviewer", dom.ID, scene.ID, "v1")

	ownerRouter := twinRouterAs(t, eng, tenant, user)
	viewerRouter := twinRouterAs(t, eng, tenant, viewer)

	// Share create → viewer open/render → revoke.
	w, _ := doJSON(ownerRouter, http.MethodPost, "/api/v1/ontology/twin/scenes/"+scene.ID+"/shares",
		map[string]any{"expiresInHours": 24})
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var created TwinSceneShareCreated
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &created))
	require.NotEmpty(t, created.Token)

	w, _ = twinGETShare(viewerRouter, "/api/v1/ontology/twin/shares/open", created.Token)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	w, _ = twinGETShare(viewerRouter, "/api/v1/ontology/twin/shares/render", created.Token)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), "__TWIN_DATA__")

	w, _ = doGET(ownerRouter, "/api/v1/ontology/twin/scenes/"+scene.ID+"/shares")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	w, _ = doJSON(ownerRouter, http.MethodDelete, "/api/v1/ontology/twin/shares/"+created.ID, nil)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	w, _ = twinGETShare(viewerRouter, "/api/v1/ontology/twin/shares/open", created.Token)
	require.Equal(t, http.StatusGone, w.Code, w.Body.String())

	// Schedule CRUD + immediate probe.
	w, _ = doJSON(ownerRouter, http.MethodPost, "/api/v1/ontology/twin/scenes/"+scene.ID+"/schedules",
		map[string]any{"cron": "*/15 * * * *"})
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var schedule TwinSceneSchedule
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &schedule))
	require.NotEmpty(t, schedule.ID)

	w, _ = doGET(viewerRouter, "/api/v1/ontology/twin/scenes/"+scene.ID+"/schedules")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	w, _ = doJSON(ownerRouter, http.MethodPost, "/api/v1/ontology/twin/schedules/"+schedule.ID+"/run", nil)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &schedule))
	require.Equal(t, TwinScheduleOK, schedule.LastStatus)
	require.NotEmpty(t, schedule.LastDataHash)

	w, _ = doJSON(ownerRouter, http.MethodPut, "/api/v1/ontology/twin/schedules/"+schedule.ID,
		map[string]any{"enabled": false})
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &schedule))
	require.False(t, schedule.Enabled)

	w, _ = doJSON(viewerRouter, http.MethodPut, "/api/v1/ontology/twin/schedules/"+schedule.ID,
		map[string]any{"enabled": true})
	require.Equal(t, http.StatusForbidden, w.Code, w.Body.String())

	w, _ = doJSON(ownerRouter, http.MethodDelete, "/api/v1/ontology/twin/schedules/"+schedule.ID, nil)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
}
