package ontology

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func cqVerificationFixture(t *testing.T, handler http.HandlerFunc) (*Engine, *Repository, *elementState, *Connection) {
	t.Helper()
	e, r, st := publishedTestEngine(t)
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	conn := &Connection{ID: "cq-source", TenantID: publishedTestTenant, Name: "source", Kind: ConnKindAPI, URL: srv.URL, Status: ConnOK, StructureSnapshot: types.JSON(`[{"schema":"","name":"records","columns":[{"name":"title","data_type":"string","primary_key":true}]}]`)}
	require.NoError(t, r.CreateConnection(context.Background(), conn))
	st.Bindings = []PublishedBinding{{AttributeID: "title", ConnectionID: conn.ID, ConnectionName: conn.Name, TargetHash: connectionTargetHash(conn)}}
	st.Questions[0].VerificationSpec = types.JSON(`{"format":1,"kind":"object_query","objectId":"order","filters":[],"limit":5,"assertions":[{"kind":"non_empty"},{"kind":"column_present","attributeId":"title"},{"kind":"sample_min_rows","minimum":1}]}`)
	require.NoError(t, r.CreateCQ(context.Background(), &st.Questions[0]))
	require.NoError(t, r.DB().Create(&Grant{ID: newID(), TenantID: publishedTestTenant, DomainID: "sales", SubjectType: SubjectUser, SubjectID: "tester", Role: GrantEditor}).Error)
	publishedTestVersion(t, r, st, "v1")
	return e, r, st, conn
}

func TestCQVerificationActualReadAndSafeEvidence(t *testing.T) {
	calls := 0
	e, r, st, conn := cqVerificationFixture(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"title":"private-business-value"}]}`))
	})
	run, err := e.VerifyCQ(context.Background(), publishedTestTenant, "tester", st.Questions[0].ID)
	require.NoError(t, err)
	require.Equal(t, "passed", run.Status)
	require.True(t, run.Applicable)
	require.Equal(t, 1, calls)
	require.Equal(t, 1, run.SampleRows)
	raw, err := json.Marshal(run)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "private-business-value")
	require.NotContains(t, string(raw), conn.URL)
	require.NotContains(t, string(raw), "SELECT")
	var stored CQValidationRun
	require.NoError(t, r.DB().First(&stored, "id = ?", run.ID).Error)
	require.Equal(t, run.SpecHash, stored.SpecHash)
	history, err := e.ListCQValidationRuns(context.Background(), publishedTestTenant, "tester", st.Questions[0].ID, 20, 0)
	require.NoError(t, err)
	require.EqualValues(t, 1, history.Total)
	require.True(t, history.Items[0].Applicable)
	conn.AuthType = "none"
	require.NoError(t, r.SaveConnection(context.Background(), conn))
	history, err = e.ListCQValidationRuns(context.Background(), publishedTestTenant, "tester", st.Questions[0].ID, 20, 0)
	require.NoError(t, err)
	require.True(t, history.Items[0].Applicable)
	publishedTestVersion(t, r, st, "v2")
	history, err = e.ListCQValidationRuns(context.Background(), publishedTestTenant, "tester", st.Questions[0].ID, 20, 0)
	require.NoError(t, err)
	require.False(t, history.Items[0].Applicable)
	require.Equal(t, "model_changed", history.Items[0].StaleReason)
}

func TestCQVerificationEmptyAndSourceErrorAreDifferent(t *testing.T) {
	for _, tc := range []struct {
		name, body, status string
		httpStatus         int
	}{{"empty", `{"data":[]}`, "assertion_failed", 200}, {"source", `sensitive upstream SQL token`, "source_error", 500}} {
		t.Run(tc.name, func(t *testing.T) {
			e, _, st, _ := cqVerificationFixture(t, func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.httpStatus)
				_, _ = w.Write([]byte(tc.body))
			})
			run, err := e.VerifyCQ(context.Background(), publishedTestTenant, "tester", st.Questions[0].ID)
			require.NoError(t, err)
			require.Equal(t, tc.status, run.Status)
			raw, _ := json.Marshal(run)
			require.NotContains(t, string(raw), "sensitive upstream")
		})
	}
}

func TestCQVerificationUsesPublishedSpecAndStalesWorkspaceEvidence(t *testing.T) {
	e, r, st, _ := cqVerificationFixture(t, func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(`{"data":[{"title":"row"}]}`)) })
	draft := st.Questions[0]
	draft.VerificationSpec = types.JSON(strings.Replace(string(draft.VerificationSpec), `"minimum":1`, `"minimum":5`, 1))
	require.NoError(t, r.SaveCQ(context.Background(), &draft))
	run, err := e.VerifyCQ(context.Background(), publishedTestTenant, "tester", draft.ID)
	require.NoError(t, err)
	require.Equal(t, "passed", run.Status)
	require.False(t, run.Applicable)
	require.Equal(t, "spec_changed", run.StaleReason)
}

func TestCQVerificationChangesDuringReadCannotPass(t *testing.T) {
	for _, change := range []string{"publish", "structure", "mask", "revoke", "off", "target", "question"} {
		t.Run(change, func(t *testing.T) {
			entered, release := make(chan struct{}), make(chan struct{})
			e, r, st, conn := cqVerificationFixture(t, func(w http.ResponseWriter, r *http.Request) {
				close(entered)
				<-release
				_, _ = w.Write([]byte(`{"data":[{"title":"private-row"}]}`))
			})
			type completed struct {
				run *CQValidationRun
				err error
			}
			done := make(chan completed, 1)
			go func() {
				run, err := e.VerifyCQ(context.Background(), publishedTestTenant, "tester", st.Questions[0].ID)
				done <- completed{run, err}
			}()
			select {
			case <-entered:
			case <-time.After(5 * time.Second):
				t.Fatal("source not reached")
			}
			switch change {
			case "question":
				require.NoError(t, r.DB().Model(&CompetencyQuestion{}).Where("id = ?", st.Questions[0].ID).Update("question", "完全不同的新问题").Error)
			case "publish":
				publishedTestVersion(t, r, st, "v2")
			case "structure":
				conn.StructureSnapshot = types.JSON(`[]`)
				require.NoError(t, r.SaveConnection(context.Background(), conn))
			case "mask":
				a := st.Attributes[0]
				a.Mask = MaskMask
				require.NoError(t, r.DB().Create(&a).Error)
			case "revoke":
				require.NoError(t, r.DB().Where("tenant_id = ? AND domain_id = ?", publishedTestTenant, "sales").Delete(&Grant{}).Error)
			case "off":
				conn.Status = ConnOff
				require.NoError(t, r.SaveConnection(context.Background(), conn))
			case "target":
				conn.URL += "/changed"
				require.NoError(t, r.SaveConnection(context.Background(), conn))
			}
			close(release)
			result := <-done
			if change == "revoke" {
				require.Error(t, result.err)
				require.Nil(t, result.run)
			} else {
				require.NoError(t, result.err)
				require.Equal(t, "stale", result.run.Status)
				require.False(t, result.run.Applicable)
			}
		})
	}
}

func TestCQVerificationBlockedObservationIsFresh(t *testing.T) {
	e, r, st, conn := cqVerificationFixture(t, func(w http.ResponseWriter, r *http.Request) { t.Error("blocked verification must not read source") })
	conn.Status = ConnOff
	require.NoError(t, r.SaveConnection(context.Background(), conn))
	run, err := e.VerifyCQ(context.Background(), publishedTestTenant, "tester", st.Questions[0].ID)
	require.NoError(t, err)
	require.Equal(t, "blocked", run.Status)
	require.True(t, run.Applicable)
	require.Empty(t, run.StaleReason)
}

func TestCQVerificationQuestionChangeInvalidatesEvidence(t *testing.T) {
	e, r, st, _ := cqVerificationFixture(t, func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(`{"data":[{"title":"row"}]}`)) })
	run, err := e.VerifyCQ(context.Background(), publishedTestTenant, "tester", st.Questions[0].ID)
	require.NoError(t, err)
	require.True(t, run.Applicable)
	require.NoError(t, r.DB().Model(&CompetencyQuestion{}).Where("id = ?", st.Questions[0].ID).Update("question", "另一个问题").Error)
	history, err := e.ListCQValidationRuns(context.Background(), publishedTestTenant, "tester", st.Questions[0].ID, 20, 0)
	require.NoError(t, err)
	require.False(t, history.Items[0].Applicable)
	require.Equal(t, "spec_changed", history.Items[0].StaleReason)
}

func TestCQVerificationCurrentSensitiveClassificationBlocksFilters(t *testing.T) {
	e, r, st, _ := cqVerificationFixture(t, func(w http.ResponseWriter, r *http.Request) { t.Error("sensitive filter must not reach source") })
	st.Questions[0].VerificationSpec = types.JSON(strings.Replace(string(st.Questions[0].VerificationSpec), `"filters":[]`, `"filters":[{"attributeId":"title","value":"ordinary"}]`, 1))
	require.NoError(t, r.SaveCQ(context.Background(), &st.Questions[0]))
	publishedTestVersion(t, r, st, "v2")
	attr := st.Attributes[0]
	attr.Name = "phone"
	require.NoError(t, r.DB().Create(&attr).Error)
	run, err := e.VerifyCQ(context.Background(), publishedTestTenant, "tester", st.Questions[0].ID)
	require.NoError(t, err)
	require.Equal(t, "blocked", run.Status)
	require.Equal(t, "current_security_policy", run.ErrorCode)
}

func TestCQVerificationCancellationStopsSource(t *testing.T) {
	entered, stopped := make(chan struct{}), make(chan struct{})
	e, _, st, _ := cqVerificationFixture(t, func(w http.ResponseWriter, r *http.Request) { close(entered); <-r.Context().Done(); close(stopped) })
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	type completed struct {
		run *CQValidationRun
		err error
	}
	done := make(chan completed, 1)
	go func() {
		run, err := e.VerifyCQ(ctx, publishedTestTenant, "tester", st.Questions[0].ID)
		done <- completed{run, err}
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("source not started")
	}
	cancel()
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("source context not cancelled")
	}
	result := <-done
	require.NoError(t, result.err)
	require.Equal(t, "source_error", result.run.Status)
	require.Equal(t, "source_cancelled", result.run.ErrorCode)
}

func TestCQVerificationViewerCannotExecuteAndRevocationHidesHistory(t *testing.T) {
	e, r, st, _ := cqVerificationFixture(t, func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(`{"data":[{"title":"row"}]}`)) })
	_, err := e.VerifyCQ(context.Background(), publishedTestTenant, "tester", st.Questions[0].ID)
	require.NoError(t, err)
	require.NoError(t, r.DB().Model(&Grant{}).Where("subject_id = ?", "tester").Update("role", GrantViewer).Error)
	_, err = e.VerifyCQ(context.Background(), publishedTestTenant, "tester", st.Questions[0].ID)
	require.ErrorIs(t, err, ErrForbidden)
	_, err = e.ListCQValidationRuns(context.Background(), publishedTestTenant, "tester", st.Questions[0].ID, 20, 0)
	require.NoError(t, err)
	require.NoError(t, r.DB().Where("subject_id = ?", "tester").Delete(&Grant{}).Error)
	_, err = e.ListCQValidationRuns(context.Background(), publishedTestTenant, "tester", st.Questions[0].ID, 20, 0)
	require.ErrorIs(t, err, ErrForbidden)
}
