package ontology

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Tencent/WeKnora/internal/semantic/cubeclient"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/driver/sqlserver"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

// "How many rows does this object have?" could not be asked before: the detail
// query caps at 50 rows and there was no COUNT form, so the model either guessed
// or refused. The count must reuse the detail query's whitelist and filters --
// a count over rows the caller cannot read would still disclose their number.
func TestDBReadCountSQLSharesWhitelistAndFilters(t *testing.T) {
	attrs := []Attribute{{Bind: "source.records.title"}, {Bind: "source.records.a$"}}
	for _, kind := range []string{"postgres", "sqlserver", "mysql", "mariadb", "tidb", "oceanbase", "doris", "clickhouse"} {
		t.Run(kind, func(t *testing.T) {
			left, right := "`", "`"
			switch kind {
			case "postgres":
				left, right = "\"", "\""
			case "sqlserver":
				left, right = "[", "]"
			}
			q := func(s string) string { return left + s + right }
			text, args, err := dbReadCountSQL(kind, &DBReadTarget{Schema: "CaseSchema", Table: "records"}, attrs, map[string]string{"title": "v"})
			require.NoError(t, err)
			require.Equal(t, "SELECT COUNT(*) AS "+q("row_count")+" FROM "+q("CaseSchema")+"."+q("records")+" WHERE "+q("title")+" = ?", text)
			require.Equal(t, []any{"v"}, args)
			require.NotContains(t, text, "LIMIT", "a count must not be capped by the detail page size")

			// A filter outside the bound allowlist is rejected on both paths.
			_, _, err = dbReadCountSQL(kind, &DBReadTarget{Schema: "CaseSchema", Table: "records"}, attrs, map[string]string{"secret": "v"})
			require.Error(t, err)
		})
	}
	// A bound column named row_count must not collide with the count label.
	text, _, err := dbReadCountSQL("postgres", &DBReadTarget{Schema: "s", Table: "records"},
		[]Attribute{{Bind: "source.records.row_count"}}, nil)
	require.NoError(t, err)
	require.Equal(t, `SELECT COUNT(*) AS "row_count" FROM "s"."records"`, text)
}

func TestDBReadCountExecutesAgainstSource(t *testing.T) {
	for _, kind := range []string{"postgres", "mysql", "sqlserver"} {
		t.Run(kind, func(t *testing.T) {
			e, _, _, attrs, target := dbReadQueryFixture(t, kind, "CaseSchema")
			pool, mock, err := sqlmock.New()
			require.NoError(t, err)
			sqlText, args, err := dbReadCountSQL(kind, target, attrs, map[string]string{"title": "local-secret"})
			require.NoError(t, err)
			wire := sqlText
			var dial gorm.Dialector
			switch kind {
			case "postgres":
				dial = postgres.New(postgres.Config{Conn: pool})
				wire = strings.ReplaceAll(wire, "?", "$1")
			case "sqlserver":
				dial = sqlserver.New(sqlserver.Config{Conn: pool})
				wire = strings.ReplaceAll(wire, "?", "@p1")
			default:
				dial = mysql.New(mysql.Config{Conn: pool, SkipInitializeWithVersion: true})
			}
			db, err := gorm.Open(dial, &gorm.Config{DisableAutomaticPing: true, Logger: gormlogger.Discard})
			require.NoError(t, err)
			e.dbReadOpen = func(context.Context, *Connection) (*gorm.DB, func(), error) {
				return db, func() { require.NoError(t, pool.Close()) }, nil
			}
			mock.ExpectQuery(regexp.QuoteMeta(wire)).WithArgs(args[0]).
				WillReturnRows(sqlmock.NewRows([]string{"row_count"}).AddRow(int64(7))).RowsWillBeClosed()
			mock.ExpectClose()
			result, err := e.executeResolvedObjectCount(context.Background(), 1, "records", attrs, map[string]string{"标题": "local-secret"}, nil)
			require.NoError(t, err)
			require.Equal(t, []string{"row_count"}, result.Columns)
			require.Equal(t, []map[string]any{{"row_count": int64(7)}}, result.Rows)
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

func TestDuckDBCountExecutesAgainstSource(t *testing.T) {
	e, r, _ := publishedTestEngine(t)
	path := filepath.Join(t.TempDir(), "count.duckdb")
	db, err := sql.Open("duckdb", path)
	require.NoError(t, err)
	_, err = db.Exec(`CREATE TABLE records (title VARCHAR, device VARCHAR)`)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO records VALUES ('ok', 'EQ-005'), ('ok', 'EQ-005'), ('other', 'EQ-006')`)
	require.NoError(t, err)
	require.NoError(t, db.Close())

	conn := &Connection{ID: "duck-count-source", TenantID: publishedTestTenant, Name: "duck-source", Kind: ConnKindDuckDB, Database: path, Status: ConnOK}
	require.NoError(t, r.CreateConnection(context.Background(), conn))
	attrs := []Attribute{
		{ID: "duck-title", TenantID: publishedTestTenant, ObjectID: "records", Name: "标题", Bind: "duck-source.records.title"},
		{ID: "duck-device", TenantID: publishedTestTenant, ObjectID: "records", Name: "设备编号", Bind: "duck-source.records.device"},
	}
	result, err := e.executeResolvedObjectCount(context.Background(), publishedTestTenant, "故障记录", attrs,
		map[string]string{"设备编号": "EQ-005"}, nil)
	require.NoError(t, err)
	require.Equal(t, []string{"row_count"}, result.Columns)
	require.Equal(t, []map[string]any{{"row_count": int64(2)}}, result.Rows)
	require.Contains(t, result.Source, "受治理计数")
	require.Contains(t, result.SQL, `WHERE "device" = 'EQ-005'`)
}

// The count must never be served from a connection type that cannot express it.
func TestDBReadCountRefusesNonSQLConnections(t *testing.T) {
	e, r, _ := publishedTestEngine(t)
	for _, kind := range []string{ConnKindKB, ConnKindAPI} {
		t.Run(kind, func(t *testing.T) {
			conn := &Connection{ID: "non-sql-" + kind, TenantID: publishedTestTenant, Name: "src" + kind, Kind: kind, Status: ConnOK}
			require.NoError(t, r.CreateConnection(context.Background(), conn))
			attrs := []Attribute{{ID: "a-" + kind, TenantID: publishedTestTenant, ObjectID: "order", Name: "标题", Bind: conn.Name + ".records.title"}}
			_, err := e.executeResolvedObjectCount(context.Background(), publishedTestTenant, "订单", attrs, nil, nil)
			require.Error(t, err, "a %s connection cannot answer a row count", kind)
		})
	}
}

// A Cube-mapped object counts through its published count metric. Synthesizing
// source SQL there would bypass the publication's own query contract.
func TestCubeCountUsesPublishedMetric(t *testing.T) {
	e, _, view, fake := cubeQueryFixture(t)
	var seen cubeclient.GovernedQuery
	original := fake.load
	fake.load = func(ctx context.Context, q cubeclient.GovernedQuery) (*cubeclient.GovernedLoadResponse, error) {
		seen = q
		return original(ctx, q)
	}
	result, err := e.CountPublishedView(context.Background(), publishedTestTenant, "reader", view, "订单", nil, nil)
	require.NoError(t, err)
	require.Equal(t, []string{"row_count"}, result.Columns)
	require.Len(t, result.Rows, 1)
	require.Equal(t, json.Number("3"), result.Rows[0]["row_count"])
	require.False(t, seen.Ungrouped, "a count is an aggregate, not a detail page")
	require.NotEmpty(t, seen.Measures)
	require.Empty(t, result.SQL, "a Cube count never emits source SQL")
}
