package ontology

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestCQDBReadPublishedTargetAndEvidence(t *testing.T) {
	ctx := context.Background()
	e, r, st := publishedTestEngine(t)
	require.NoError(t, r.DB().Create(&Grant{ID: newID(), TenantID: publishedTestTenant, DomainID: "sales", SubjectType: SubjectUser, SubjectID: "tester", Role: GrantEditor}).Error)
	conn := &Connection{ID: "cq-pg", TenantID: publishedTestTenant, Name: "source", Kind: ConnKindDB, DBType: "postgres", Database: "catalog", Status: ConnOK, StructureSnapshot: types.JSON(`[{"schema":"business","name":"records","columns":[{"name":"title"}]}]`)}
	require.NoError(t, r.CreateConnection(ctx, conn))
	target, err := resolveDBReadTarget(conn, st.Attributes)
	require.NoError(t, err)
	st.Bindings = []PublishedBinding{{AttributeID: "title", ConnectionID: conn.ID, ConnectionName: conn.Name, TargetHash: connectionTargetHash(conn), DBReadTarget: target}}
	st.Questions[0].VerificationSpec = types.JSON(`{"format":1,"kind":"object_query","objectId":"order","limit":3,"assertions":[{"kind":"non_empty"},{"kind":"column_present","attributeId":"title"}]}`)
	require.NoError(t, r.CreateCQ(ctx, &st.Questions[0]))
	v1 := publishedTestVersion(t, r, st, "db-v1")
	pool, mock, err := sqlmock.New()
	require.NoError(t, err)
	db, err := gorm.Open(postgres.New(postgres.Config{Conn: pool}), &gorm.Config{DisableAutomaticPing: true})
	require.NoError(t, err)
	opens := 0
	e.dbReadOpen = func(context.Context, *Connection) (*gorm.DB, func(), error) {
		opens++
		return db, func() { require.NoError(t, pool.Close()) }, nil
	}
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT "title" FROM "business"."records" LIMIT 3`)).WillReturnRows(sqlmock.NewRows([]string{"title"}).AddRow("do-not-store"))
	mock.ExpectClose()
	run, err := e.VerifyCQ(ctx, publishedTestTenant, "tester", st.Questions[0].ID)
	require.NoError(t, err)
	require.Equal(t, "passed", run.Status)
	require.True(t, run.Applicable)
	require.Equal(t, v1.ID, run.ModelVersionID)
	require.Equal(t, 1, opens)
	require.NoError(t, mock.ExpectationsWereMet())
	history, err := e.ListCQValidationRuns(ctx, publishedTestTenant, "tester", st.Questions[0].ID, 20, 0)
	require.NoError(t, err)
	require.True(t, history.Items[0].Applicable)
	oversizedPool, oversizedMock, err := sqlmock.New()
	require.NoError(t, err)
	oversizedDB, err := gorm.Open(postgres.New(postgres.Config{Conn: oversizedPool}), &gorm.Config{DisableAutomaticPing: true})
	require.NoError(t, err)
	e.dbReadOpen = func(context.Context, *Connection) (*gorm.DB, func(), error) {
		opens++
		return oversizedDB, func() { require.NoError(t, oversizedPool.Close()) }, nil
	}
	oversizedMock.ExpectQuery(regexp.QuoteMeta(`SELECT "title" FROM "business"."records" LIMIT 3`)).WillReturnRows(sqlmock.NewRows([]string{"title"}).AddRow("source-budget-canary" + strings.Repeat("x", dbReadMaxValueBytes))).RowsWillBeClosed()
	oversizedMock.ExpectClose()
	budgetRun, err := e.VerifyCQ(ctx, publishedTestTenant, "tester", st.Questions[0].ID)
	require.NoError(t, err)
	require.Equal(t, "source_error", budgetRun.Status)
	require.Zero(t, budgetRun.SampleRows)
	safeRun, err := json.Marshal(budgetRun)
	require.NoError(t, err)
	require.NotContains(t, string(safeRun), "source-budget-canary")
	require.NoError(t, oversizedMock.ExpectationsWereMet())
	// Exact published target stays executable after a decoy appears, while old
	// verification is only an observation of its prior structure dependencies.
	conn.StructureSnapshot = types.JSON(`[{"schema":"business","name":"records","columns":[{"name":"title"}]},{"schema":"decoy","name":"records","columns":[{"name":"title"}]}]`)
	require.NoError(t, r.SaveConnection(ctx, conn))
	history, err = e.ListCQValidationRuns(ctx, publishedTestTenant, "tester", st.Questions[0].ID, 20, 0)
	require.NoError(t, err)
	require.False(t, history.Items[0].Applicable)
	require.Equal(t, "dependencies_changed", history.Items[0].StaleReason)
	// A legacy DB publication cannot acquire a contract from current metadata.
	st.Bindings[0].DBReadTarget = nil
	publishedTestVersion(t, r, st, "db-legacy")
	blocked, err := e.VerifyCQ(ctx, publishedTestTenant, "tester", st.Questions[0].ID)
	require.NoError(t, err)
	require.Equal(t, "blocked", blocked.Status)
	require.Equal(t, "db_read_target_missing", blocked.ErrorCode)
	require.Equal(t, 2, opens)
}
