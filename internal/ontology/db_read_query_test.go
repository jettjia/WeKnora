package ontology

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Tencent/WeKnora/internal/ontology/dbinspector"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/clickhouse"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/driver/sqlite"
	"gorm.io/driver/sqlserver"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

func TestDBReadSQLExactDialects(t *testing.T) {
	attrs := []Attribute{{Bind: "source.Order.select"}, {Bind: "source.Order.a$"}, {Bind: "source.Order.Z"}}
	for _, kind := range []string{"postgres", "sqlserver", "oracle", "mysql", "mariadb", "tidb", "oceanbase", "doris", "clickhouse"} {
		t.Run(kind, func(t *testing.T) {
			left, right := "`", "`"
			if kind == "postgres" || kind == "oracle" {
				left, right = "\"", "\""
			} else if kind == "sqlserver" {
				left, right = "[", "]"
			}
			q := func(s string) string { return left + s + right }
			for _, limit := range []int{-1, 0, 1, 50, 51} {
				actual, args, err := dbReadSQL(kind, &DBReadTarget{Schema: "CaseSchema", Table: "Order"}, attrs, map[string]string{"a$": "O'Reilly; DROP TABLE x", "Z": "two"}, limit)
				require.NoError(t, err)
				cap := limit
				if cap <= 0 || cap > 50 {
					cap = 50
				}
				prefix, suffix := "SELECT ", " LIMIT "+strconv.Itoa(cap)
				if kind == "sqlserver" {
					prefix, suffix = "SELECT TOP ("+strconv.Itoa(cap)+") ", ""
				}
				if kind == "oracle" {
					prefix, suffix = "SELECT ", " FETCH FIRST "+strconv.Itoa(cap)+" ROWS ONLY"
				}
				require.Equal(t, prefix+q("select")+", "+q("a$")+", "+q("Z")+" FROM "+q("CaseSchema")+"."+q("Order")+" WHERE "+q("Z")+" = ? AND "+q("a$")+" = ?"+suffix, actual)
				require.Equal(t, []any{"two", "O'Reilly; DROP TABLE x"}, args)
				require.NotContains(t, actual, "Reilly")
			}
		})
	}
	for _, identifier := range []string{"", "a-b", "x.y", "a\"b", "a]b", "a`b", "a b", "x;drop", "a{b}", "x--y", "a\u200bb"} {
		_, _, err := dbReadSQL("postgres", &DBReadTarget{Schema: identifier, Table: "Order"}, attrs, nil, 1)
		require.Error(t, err, identifier)
		_, _, err = dbReadSQL("postgres", &DBReadTarget{Schema: "public", Table: "Order"}, []Attribute{{Bind: "source.Order." + identifier}}, nil, 1)
		require.Error(t, err, identifier)
	}
	// Non-ASCII names are quoted exactly, never rewritten.
	text, _, err := dbReadSQL("postgres", &DBReadTarget{Schema: "销售", Table: "订单"}, []Attribute{{Bind: "source.订单.订单号"}}, nil, 1)
	require.NoError(t, err)
	require.Equal(t, `SELECT "订单号" FROM "销售"."订单" LIMIT 1`, text)
}

func dbReadQueryFixture(t *testing.T, dbType, schema string) (*Engine, *Repository, *Connection, []Attribute, *DBReadTarget) {
	t.Helper()
	e, r := newTestEngine(t)
	attrs := []Attribute{{ID: "title", Name: "标题", ObjectID: "order", Bind: "source.records.title"}}
	structure, err := json.Marshal([]SnapshotTable{{Schema: schema, Name: "records", Columns: []dbinspector.ColumnSchema{{Name: "title"}}}})
	require.NoError(t, err)
	conn := &Connection{ID: "read-source", TenantID: 1, Name: "source", Kind: ConnKindDB, DBType: dbType, Database: schema, Status: ConnOK, StructureSnapshot: structure}
	require.NoError(t, r.CreateConnection(context.Background(), conn))
	target, err := resolveDBReadTarget(conn, attrs)
	require.NoError(t, err)
	return e, r, conn, attrs, target
}

func TestDBReadSQLMockBoundParametersAndClosure(t *testing.T) {
	for _, kind := range []string{"postgres", "sqlserver", "mysql", "mariadb", "tidb", "oceanbase", "doris", "clickhouse"} {
		t.Run(kind, func(t *testing.T) {
			e, _, conn, attrs, target := dbReadQueryFixture(t, kind, "CaseSchema")
			pool, mock, err := sqlmock.New()
			require.NoError(t, err)
			var dial gorm.Dialector
			sqlText, args, err := dbReadSQL(kind, target, attrs, map[string]string{"title": "local-secret"}, 3)
			require.NoError(t, err)
			wire := sqlText
			switch kind {
			case "postgres":
				dial = postgres.New(postgres.Config{Conn: pool})
				wire = strings.ReplaceAll(wire, "?", "$1")
			case "sqlserver":
				dial = sqlserver.New(sqlserver.Config{Conn: pool})
				wire = strings.ReplaceAll(wire, "?", "@p1")
			case "clickhouse":
				dial = clickhouse.New(clickhouse.Config{Conn: pool, SkipInitializeWithVersion: true})
			default:
				dial = mysql.New(mysql.Config{Conn: pool, SkipInitializeWithVersion: true})
			}
			var logs bytes.Buffer
			db, err := gorm.Open(dial, &gorm.Config{DisableAutomaticPing: true, Logger: gormlogger.New(log.New(&logs, "", 0), gormlogger.Config{LogLevel: gormlogger.Info})})
			require.NoError(t, err)
			logs.Reset() // Driver callback registration is not a source SQL operation.
			calls, closes := 0, 0
			e.dbReadOpen = func(ctx context.Context, got *Connection) (*gorm.DB, func(), error) {
				calls++
				require.Equal(t, conn.ID, got.ID)
				return db, func() { closes++; require.NoError(t, pool.Close()) }, nil
			}
			rows := sqlmock.NewRows([]string{"title"}).AddRow([]byte("actual"))
			mock.ExpectQuery(regexp.QuoteMeta(wire)).WithArgs(args[0]).WillReturnRows(rows).RowsWillBeClosed()
			mock.ExpectClose()
			result, err := e.executeResolvedObjectQuery(context.Background(), 1, "records", attrs, map[string]string{"标题": "local-secret"}, 3, nil)
			require.NoError(t, err)
			require.Equal(t, sqlText, result.SQL)
			require.Equal(t, []map[string]any{{"title": "actual"}}, result.Rows)
			require.Equal(t, 1, calls)
			require.Equal(t, 1, closes)
			require.Empty(t, logs.String(), "source logging must be silent")
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

func dbReadSQLiteSource(t *testing.T, e *Engine) (*gorm.DB, *int) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: gormlogger.Discard})
	require.NoError(t, err)
	pool, err := db.DB()
	require.NoError(t, err)
	pool.SetMaxOpenConns(1)
	require.NoError(t, db.Exec(`ATTACH DATABASE ':memory:' AS other`).Error)
	require.NoError(t, db.Exec(`CREATE TABLE main.records (title TEXT)`).Error)
	require.NoError(t, db.Exec(`INSERT INTO main.records VALUES ('wrong')`).Error)
	require.NoError(t, db.Exec(`CREATE TABLE other.records (title TEXT)`).Error)
	require.NoError(t, db.Exec(`INSERT INTO other.records VALUES ('expected')`).Error)
	calls := new(int)
	e.dbReadOpen = func(context.Context, *Connection) (*gorm.DB, func(), error) {
		*calls++
		return db, func() { require.NoError(t, pool.Close()) }, nil
	}
	return db, calls
}

func TestDBReadSQLiteFrozenNamespaceAndPostflight(t *testing.T) {
	for _, change := range []string{"none", "new_same_name", "rename", "credentials", "endpoint", "disabled", "missing_table", "missing_column", "duplicate_column", "move_table"} {
		t.Run(change, func(t *testing.T) {
			e, r, conn, attrs, target := dbReadQueryFixture(t, "postgres", "other")
			db, calls := dbReadSQLiteSource(t, e)
			require.NoError(t, db.Callback().Row().Before("gorm:row").Register("test_live_change", func(*gorm.DB) {
				updates := map[string]any{}
				switch change {
				case "endpoint":
					updates["host"] = "different"
				case "disabled":
					updates["status"] = ConnOff
				case "rename":
					updates["name"] = "renamed"
				case "credentials":
					updates["password_enc"] = "rotated"
				case "new_same_name", "missing_table", "missing_column", "duplicate_column", "move_table":
					tables := []SnapshotTable{{Schema: "other", Name: "records", Columns: []dbinspector.ColumnSchema{{Name: "title"}}}}
					switch change {
					case "new_same_name":
						tables = append(tables, SnapshotTable{Schema: "main", Name: "records", Columns: tables[0].Columns})
					case "missing_table":
						tables[0].Name = "replacement"
					case "missing_column":
						tables[0].Columns[0].Name = "replacement"
					case "duplicate_column":
						tables[0].Columns = append(tables[0].Columns, tables[0].Columns[0])
					case "move_table":
						tables[0].Schema = "main"
					}
					raw, err := json.Marshal(tables)
					require.NoError(t, err)
					updates["structure_snapshot"] = string(raw)
				}
				if len(updates) > 0 {
					require.NoError(t, r.DB().Model(&Connection{}).Where("id = ?", conn.ID).Updates(updates).Error)
				}
			}))
			result, err := e.executeResolvedObjectQuery(context.Background(), 1, "records", attrs, nil, 1, nil)
			require.Equal(t, 1, *calls)
			switch change {
			case "none", "new_same_name", "rename", "credentials":
				require.NoError(t, err)
				require.Equal(t, "expected", result.Rows[0]["title"])
				require.Contains(t, result.SQL, `"other"."records"`)
			default:
				require.Error(t, err)
				require.Nil(t, result)
			}
			// The initial resolved pair itself remains immutable.
			require.Equal(t, "other", target.Schema)
		})
	}
}

func TestDBReadPreflightAndCancellationNoExtraCall(t *testing.T) {
	for _, scenario := range []string{"missing_target", "invalid_target", "column_missing", "canceled_before", "cancel_query", "query_error", "opener_error"} {
		t.Run(scenario, func(t *testing.T) {
			e, r, conn, attrs, target := dbReadQueryFixture(t, "postgres", "other")
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			calls, closes := 0, 0
			pool, mock, err := sqlmock.New()
			require.NoError(t, err)
			db, err := gorm.Open(postgres.New(postgres.Config{Conn: pool}), &gorm.Config{DisableAutomaticPing: true, Logger: gormlogger.Discard})
			require.NoError(t, err)
			t.Cleanup(func() { _ = pool.Close() })
			var logs bytes.Buffer
			db.Config.Logger = gormlogger.New(log.New(&logs, "", 0), gormlogger.Config{LogLevel: gormlogger.Info})
			e.dbReadOpen = func(context.Context, *Connection) (*gorm.DB, func(), error) {
				calls++
				if scenario == "opener_error" {
					return nil, func() { closes++ }, errors.New("local-secret")
				}
				return db, func() { closes++ }, nil
			}
			switch scenario {
			case "missing_target":
				target = nil
			case "invalid_target":
				target.Schema = "main"
			case "column_missing":
				attrs[0].Bind = "source.records.absent"
			case "canceled_before":
				cancel()
			case "cancel_query":
				mock.ExpectQuery(`SELECT`).WillDelayFor(time.Second).WillReturnRows(sqlmock.NewRows([]string{"title"}))
				timer := time.AfterFunc(50*time.Millisecond, cancel)
				defer timer.Stop()
			case "query_error":
				mock.ExpectQuery(`SELECT`).WillReturnError(errors.New("local-secret SQL value"))
			}
			result, err := e.executeResolvedObjectQuery(ctx, 1, "records", attrs, nil, 1, func(context.Context, uint64, string, []Attribute) (*resolvedObjectQueryConnection, error) {
				return &resolvedObjectQueryConnection{Connection: conn, DBReadTarget: target}, nil
			})
			require.Error(t, err)
			require.Nil(t, result)
			require.NotContains(t, err.Error(), "local-secret")
			if strings.HasPrefix(scenario, "cancel") {
				require.ErrorIs(t, err, context.Canceled)
			}
			expected := 0
			if scenario == "cancel_query" || scenario == "query_error" || scenario == "opener_error" {
				expected = 1
			}
			require.Equal(t, expected, calls)
			require.Equal(t, expected, closes)
			require.Empty(t, logs.String())
			require.NoError(t, mock.ExpectationsWereMet())
			_ = r
		})
	}
}

func TestDBReadOpenerDriftStopsBeforeDispatch(t *testing.T) {
	for _, change := range []string{"disabled", "schema", "endpoint", "cancel"} {
		t.Run(change, func(t *testing.T) {
			e, r, conn, attrs, _ := dbReadQueryFixture(t, "postgres", "other")
			pool, mock, err := sqlmock.New()
			require.NoError(t, err)
			db, err := gorm.Open(postgres.New(postgres.Config{Conn: pool}), &gorm.Config{DisableAutomaticPing: true, Logger: gormlogger.Discard})
			require.NoError(t, err)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			calls, closes := 0, 0
			e.dbReadOpen = func(context.Context, *Connection) (*gorm.DB, func(), error) {
				calls++
				updates := map[string]any{}
				switch change {
				case "disabled":
					updates["status"] = ConnOff
				case "endpoint":
					updates["host"] = "changed"
				case "cancel":
					cancel()
				case "schema":
					raw, err := json.Marshal([]SnapshotTable{{Schema: "main", Name: "records", Columns: []dbinspector.ColumnSchema{{Name: "title"}}}})
					require.NoError(t, err)
					updates["structure_snapshot"] = string(raw)
				}
				if len(updates) > 0 {
					require.NoError(t, r.DB().Model(&Connection{}).Where("id = ?", conn.ID).Updates(updates).Error)
				}
				return db, func() { closes++; require.NoError(t, pool.Close()) }, nil
			}
			queries := 0
			require.NoError(t, db.Callback().Row().Before("gorm:row").Register("test_no_dispatch", func(*gorm.DB) { queries++ }))
			mock.ExpectClose()
			result, err := e.executeResolvedObjectQuery(ctx, 1, "records", attrs, nil, 1, nil)
			require.Error(t, err)
			require.Nil(t, result)
			if change == "cancel" {
				require.ErrorIs(t, err, context.Canceled)
			}
			require.Zero(t, queries)
			require.Equal(t, 1, calls)
			require.Equal(t, 1, closes)
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

func TestDBReadWorkspacePostSourceControls(t *testing.T) {
	for _, change := range []string{"none", "grant_revoked", "domain_deleted", "domain_deleted_compat", "mask_tightened", "alias_mask_tightened"} {
		t.Run(change, func(t *testing.T) {
			e, r, _, attrs, _ := dbReadQueryFixture(t, "postgres", "other")
			e.cfg.EnforceDomainGrants = change != "domain_deleted_compat"
			domain := Domain{ID: "sales", TenantID: 1, Name: "sales", Status: StatusActive}
			object := Object{ID: "order", TenantID: 1, DomainID: domain.ID, Name: "records", Status: ObjectPublished}
			attrs[0].TenantID = 1
			require.NoError(t, r.DB().Create(&domain).Error)
			require.NoError(t, r.DB().Create(&object).Error)
			require.NoError(t, r.DB().Create(&attrs[0]).Error)
			grant := Grant{ID: "read-grant", TenantID: 1, DomainID: domain.ID, SubjectType: SubjectUser, SubjectID: "reader", Role: GrantViewer}
			require.NoError(t, r.DB().Create(&grant).Error)
			db, calls := dbReadSQLiteSource(t, e)
			require.NoError(t, db.Callback().Row().Before("gorm:row").Register("test_workspace_live_change", func(*gorm.DB) {
				switch change {
				case "grant_revoked":
					require.NoError(t, r.DB().Where("id = ?", grant.ID).Delete(&Grant{}).Error)
				case "domain_deleted", "domain_deleted_compat":
					require.NoError(t, r.DB().Where("id = ?", domain.ID).Delete(&Domain{}).Error)
				case "mask_tightened":
					require.NoError(t, r.DB().Model(&Attribute{}).Where("id = ?", attrs[0].ID).Update("mask", MaskMask).Error)
				case "alias_mask_tightened":
					alias := attrs[0]
					alias.ID = "new-alias"
					alias.Name = "other-name"
					alias.Mask = MaskMask
					require.NoError(t, r.DB().Create(&alias).Error)
				}
			}))
			result, err := e.ExecuteObjectQueryScoped(context.Background(), 1, "reader", "records", nil, 1, []string{domain.ID})
			require.Equal(t, 1, *calls)
			if change == "none" {
				require.NoError(t, err)
				require.Equal(t, "expected", result.Rows[0]["title"])
			} else {
				require.Error(t, err)
				require.Nil(t, result)
			}
		})
	}
}

func TestDBReadWorkspaceAmbiguousObjectFailsBeforeSource(t *testing.T) {
	e, r, _, attrs, _ := dbReadQueryFixture(t, "postgres", "other")
	domain := Domain{ID: "sales", TenantID: 1, Name: "sales", Status: StatusActive}
	require.NoError(t, r.DB().Create(&domain).Error)
	for _, id := range []string{"order", "second"} {
		obj := Object{ID: id, TenantID: 1, DomainID: domain.ID, Name: "records", Alias: "same", Status: ObjectPublished}
		require.NoError(t, r.DB().Create(&obj).Error)
	}
	attrs[0].TenantID = 1
	require.NoError(t, r.DB().Create(&attrs[0]).Error)
	for _, name := range []string{"records", "same"} {
		result, err := e.ExecuteObjectQueryScoped(context.Background(), 1, "reader", name, nil, 1, nil)
		require.ErrorIs(t, err, ErrInvalid)
		require.Nil(t, result)
	}
	_, calls := dbReadSQLiteSource(t, e)
	result, err := e.ExecuteObjectQueryScoped(context.Background(), 1, "reader", "order", nil, 1, nil)
	require.NoError(t, err)
	require.Equal(t, "expected", result.Rows[0]["title"])
	require.Equal(t, 1, *calls)
}

func TestDBReadPublishedLegacyFailsClosed(t *testing.T) {
	e, r, st := publishedTestEngine(t)
	_, _, source, attrs, target := dbReadQueryFixture(t, "postgres", "other")
	conn := *source
	conn.TenantID = publishedTestTenant
	require.NoError(t, r.CreateConnection(context.Background(), &conn))
	attrs[0].TenantID = publishedTestTenant
	st.Attributes = attrs
	for _, legacy := range []bool{true, false} {
		binding := PublishedBinding{AttributeID: attrs[0].ID, ConnectionID: conn.ID, ConnectionName: conn.Name, TargetHash: connectionTargetHash(&conn)}
		if !legacy {
			binding.DBReadTarget = target
		}
		st.Bindings = []PublishedBinding{binding}
		v := publishedTestVersion(t, r, st, "v1")
		view, err := e.LoadPublishedReadView(context.Background(), publishedTestTenant, v.ID)
		require.NoError(t, err)
		if legacy {
			calls := 0
			e.dbReadOpen = func(context.Context, *Connection) (*gorm.DB, func(), error) {
				calls++
				return nil, nil, errors.New("must not open")
			}
			result, err := e.QueryPublishedView(context.Background(), publishedTestTenant, "reader", view, "订单", nil, 1, nil)
			require.ErrorContains(t, err, "重新发布")
			require.Nil(t, result)
			require.Zero(t, calls)
		} else {
			_, calls := dbReadSQLiteSource(t, e)
			result, err := e.QueryPublishedView(context.Background(), publishedTestTenant, "reader", view, "订单", nil, 1, nil)
			require.NoError(t, err)
			require.Equal(t, "expected", result.Rows[0]["title"])
			require.Equal(t, 1, *calls)
		}
	}
}
