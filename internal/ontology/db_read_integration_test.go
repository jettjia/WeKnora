//go:build disposable_db

package ontology

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/ontology/dbinspector"
	"github.com/Tencent/WeKnora/internal/testutil/disposabledb"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// Explicit acceptance only: go test -tags=disposable_db ./internal/ontology -run '^TestDisposable' -v -count=1
// No environment variables, external DSNs, .env, existing services or compose.
func TestDisposableDBReadAcceptance(t *testing.T) {
	for _, kind := range []disposabledb.Kind{disposabledb.Postgres, disposabledb.MySQL, disposabledb.ClickHouse} {
		t.Run(string(kind), func(t *testing.T) {
			f := disposabledb.Start(t, kind)
			ctx := context.Background()
			admin, close, err := f.Admin(ctx)
			require.NoError(t, err)
			defer close()
			schema := "acceptance"
			quote := "`"
			if kind == disposabledb.Postgres {
				schema = "Business"
				quote = `"`
			}
			table := quote + schema + quote + "." + quote + "Order" + quote
			column := quote + "select" + quote
			exec := func(q string, args ...any) { t.Helper(); require.NoError(t, admin.Exec(q, args...).Error) }
			value := "synthetic O'Reilly; DROP TABLE canary"
			password := f.ReaderPassword() // random generated safe hex, never logged
			switch kind {
			case disposabledb.Postgres:
				exec(`CREATE SCHEMA "Business"`)
				exec(`CREATE TABLE "Business"."Order" ("select" TEXT)`)
				exec(`CREATE TABLE public."Order" ("select" TEXT)`)
				exec(`INSERT INTO public."Order" VALUES ('WRONG-SCHEMA-SENTINEL')`)
				exec(fmt.Sprintf(`CREATE USER acceptance_reader PASSWORD '%s'`, password))
				exec(`GRANT USAGE ON SCHEMA "Business", public TO acceptance_reader`)
				exec(`GRANT SELECT ON ALL TABLES IN SCHEMA "Business", public TO acceptance_reader`)
				exec(`ALTER ROLE acceptance_reader SET search_path = public`)
			case disposabledb.MySQL:
				exec("CREATE TABLE " + table + " (" + column + " TEXT)")
				exec(fmt.Sprintf("CREATE USER 'acceptance_reader'@'%%' IDENTIFIED BY '%s'", password))
				exec("GRANT SELECT ON acceptance.* TO 'acceptance_reader'@'%'")
			case disposabledb.ClickHouse:
				exec("CREATE TABLE " + table + " (" + column + " String) ENGINE=Memory")
				exec(fmt.Sprintf("CREATE USER acceptance_reader IDENTIFIED WITH sha256_password BY '%s'", password))
				exec("GRANT SELECT ON acceptance.* TO acceptance_reader")
			}
			for i := 0; i < 60; i++ {
				exec("INSERT INTO "+table+" ("+column+") VALUES (?)", value)
			}
			cfg, err := f.ReaderConfig(ctx)
			require.NoError(t, err)
			tables, err := dbinspector.ListTables(ctx, string(kind), cfg)
			require.NoError(t, err)
			require.Contains(t, tables, dbinspector.TableRef{Schema: schema, Name: "Order"})
			cols, err := dbinspector.ListColumns(ctx, string(kind), cfg, schema, "Order")
			require.NoError(t, err)
			require.NotEmpty(t, cols)
			require.Equal(t, "select", cols[0].Name)
			reader, readerClose, err := f.OpenReader(ctx)
			require.NoError(t, err)
			require.Error(t, reader.Exec("INSERT INTO "+table+" ("+column+") VALUES ('reader-must-not-write')").Error)
			readerClose()

			e, r, st := publishedTestEngine(t)
			e.cfg.SecretKey = "synthetic-disposable-key"
			enc, err := encryptSecret(e.cfg.SecretKey, cfg.Password)
			require.NoError(t, err)
			snapshot, err := json.Marshal([]SnapshotTable{{Schema: schema, Name: "Order", Columns: cols}})
			require.NoError(t, err)
			conn := &Connection{ID: "owned-source", TenantID: publishedTestTenant, Name: "source", Kind: ConnKindDB, DBType: string(kind), Host: cfg.Host, Port: cfg.Port, Database: cfg.Database, Username: cfg.Username, PasswordEnc: enc, Status: ConnOK, StructureSnapshot: snapshot}
			require.NoError(t, r.CreateConnection(ctx, conn))
			st.Attributes[0].Bind = "source.Order.select"
			target, err := resolveDBReadTarget(conn, st.Attributes)
			require.NoError(t, err)
			st.Bindings = []PublishedBinding{{AttributeID: "title", ConnectionID: conn.ID, ConnectionName: conn.Name, TargetHash: connectionTargetHash(conn), DBReadTarget: target}}
			st.Questions[0].VerificationSpec = types.JSON(`{"format":1,"kind":"object_query","objectId":"order","limit":3,"assertions":[{"kind":"non_empty"},{"kind":"column_present","attributeId":"title"}]}`)
			require.NoError(t, r.CreateCQ(ctx, &st.Questions[0]))
			grant := Grant{ID: newID(), TenantID: publishedTestTenant, DomainID: "sales", SubjectType: SubjectUser, SubjectID: "tester", Role: GrantEditor}
			require.NoError(t, r.DB().Create(&grant).Error)
			opens, closes := 0, 0
			e.dbReadOpen = func(ctx context.Context, c *Connection) (*gorm.DB, func(), error) {
				// Gate before real GORM initialization, not a post-connection assertion.
				if err := f.Verify(ctx); err != nil {
					return nil, nil, err
				}
				require.Equal(t, conn.ID, c.ID)
				opens++
				db, closer, err := e.openDBRead(ctx, c)
				return db, func() {
					closes++
					if closer != nil {
						closer()
					}
				}, err
			}
			v := publishedTestVersion(t, r, st, "owned-v1")
			view, err := e.LoadPublishedReadView(ctx, publishedTestTenant, v.ID)
			require.NoError(t, err)
			result, err := e.QueryPublishedView(ctx, publishedTestTenant, "tester", view, "订单", map[string]string{"标题": value}, 100, nil)
			require.NoError(t, err)
			require.Len(t, result.Rows, 50)
			for _, row := range result.Rows {
				require.Equal(t, value, row["select"])
			}
			require.NotContains(t, result.SQL, "Reilly")
			// A governed count answers "how many rows" without a capped page, and
			// honours the same equality filter as the detail query.
			count, err := e.CountPublishedView(ctx, publishedTestTenant, "tester", view, "订单", nil, nil)
			require.NoError(t, err)
			require.Equal(t, []string{"row_count"}, count.Columns)
			require.Len(t, count.Rows, 1)
			rowCount := count.Rows[0]["row_count"]
			// The synthetic fixture inserted exactly 60 rows before this point.
			require.Contains(t, []any{int64(60), float64(60), "60", []byte("60")}, rowCount)
			// Every inserted row shares one value, so that filter keeps all rows.
			same, err := e.CountPublishedView(ctx, publishedTestTenant, "tester", view, "订单", map[string]string{"标题": value}, nil)
			require.NoError(t, err)
			require.Equal(t, []any{rowCount}, []any{same.Rows[0]["row_count"]}, "a matching filter keeps every row")
			// A non-matching filter counts zero: the predicate really reached the source.
			none, err := e.CountPublishedView(ctx, publishedTestTenant, "tester", view, "订单", map[string]string{"标题": "no such value"}, nil)
			require.NoError(t, err)
			require.Contains(t, []any{int64(0), float64(0), "0", []byte("0")}, none.Rows[0]["row_count"])
			// A filter outside the bound allowlist is refused exactly as a detail
			// query refuses it: a count must not become a schema oracle.
			_, err = e.CountPublishedView(ctx, publishedTestTenant, "tester", view, "订单", map[string]string{"not_bound": "x"}, nil)
			require.Error(t, err)
			run, err := e.VerifyCQ(ctx, publishedTestTenant, "tester", st.Questions[0].ID)
			require.NoError(t, err)
			require.Equal(t, "passed", run.Status)
			history, err := e.ListCQValidationRuns(ctx, publishedTestTenant, "tester", st.Questions[0].ID, 20, 0)
			require.NoError(t, err)
			require.NotEmpty(t, history.Items)
			evidence, err := json.Marshal(history)
			require.NoError(t, err)
			require.NotContains(t, string(evidence), value)
			require.NotContains(t, string(evidence), "SELECT")

			// A newly discovered same-name table must not retarget a frozen publication.
			conn.StructureSnapshot = append([]byte(nil), snapshot...)
			extra := []SnapshotTable{{Schema: schema, Name: "Order", Columns: cols}, {Schema: "decoy", Name: "Order", Columns: cols}}
			conn.StructureSnapshot, err = json.Marshal(extra)
			require.NoError(t, err)
			require.NoError(t, r.SaveConnection(ctx, conn))
			result, err = e.QueryPublishedView(ctx, publishedTestTenant, "tester", view, "订单", nil, 1, nil)
			require.NoError(t, err)
			require.Equal(t, value, result.Rows[0]["select"])
			conn.StructureSnapshot = snapshot
			require.NoError(t, r.SaveConnection(ctx, conn))
			// Masking belongs to the immutable publication and must protect actual
			// driver values before they leave the read path.
			st.Attributes[0].Mask = MaskMask
			unmaskedSpec := st.Questions[0].VerificationSpec
			st.Questions[0].VerificationSpec = nil // masked properties are not valid CQ assertion inputs
			maskedVersion := publishedTestVersion(t, r, st, "owned-masked")
			maskedView, err := e.LoadPublishedReadView(ctx, publishedTestTenant, maskedVersion.ID)
			require.NoError(t, err)
			maskedResult, err := e.QueryPublishedView(ctx, publishedTestTenant, "tester", maskedView, "订单", nil, 1, nil)
			require.NoError(t, err)
			maskedJSON, err := json.Marshal(maskedResult.Rows)
			require.NoError(t, err)
			require.NotContains(t, string(maskedJSON), value)
			st.Attributes[0].Mask = ""
			st.Questions[0].VerificationSpec = unmaskedSpec
			// Missing frozen columns fail before creating another source handle.
			missing, err := json.Marshal([]SnapshotTable{{Schema: schema, Name: "Order", Columns: []dbinspector.ColumnSchema{{Name: "replacement"}}}})
			require.NoError(t, err)
			conn.StructureSnapshot = missing
			require.NoError(t, r.SaveConnection(ctx, conn))
			beforeMissing := opens
			missingResult, err := e.QueryPublishedView(ctx, publishedTestTenant, "tester", view, "订单", nil, 1, nil)
			require.Error(t, err)
			require.Nil(t, missingResult)
			require.Equal(t, beforeMissing, opens)
			conn.StructureSnapshot = snapshot
			require.NoError(t, r.SaveConnection(ctx, conn))
			// Snapshot without a target contract cannot borrow current metadata.
			st.Bindings[0].DBReadTarget = nil
			legacy := publishedTestVersion(t, r, st, "owned-legacy")
			legacyView, err := e.LoadPublishedReadView(ctx, publishedTestTenant, legacy.ID)
			require.NoError(t, err)
			before := opens
			result, err = e.QueryPublishedView(ctx, publishedTestTenant, "tester", legacyView, "订单", nil, 1, nil)
			require.Error(t, err)
			require.Nil(t, result)
			require.Equal(t, before, opens)

			// Permission tightening while the real source SELECT is in flight discards
			// the result. The callback mutates only the synthetic SQLite model store.
			e.dbReadOpen = func(ctx context.Context, c *Connection) (*gorm.DB, func(), error) {
				require.NoError(t, f.Verify(ctx))
				opens++
				db, closer, err := e.openDBRead(ctx, c)
				if err != nil {
					return nil, closer, err
				}
				require.NoError(t, db.Callback().Row().Before("gorm:row").Register("revoke_owned_test", func(*gorm.DB) { require.NoError(t, r.DB().Delete(&grant).Error) }))
				return db, func() { closes++; closer() }, nil
			}
			e.cfg.EnforceDomainGrants = true
			result, err = e.QueryPublishedView(ctx, publishedTestTenant, "tester", view, "订单", nil, 1, []string{"sales"})
			require.Error(t, err)
			require.Nil(t, result)
			e.cfg.EnforceDomainGrants = false
			require.Equal(t, opens, closes)

			t.Run("reader_context_cancellation", func(t *testing.T) {
				// Bounded single sleep on the new instance, never stress an existing DB.
				reader, done, err := f.OpenReader(ctx)
				require.NoError(t, err)
				defer done()
				slow := "SELECT pg_sleep(3)"
				if kind == disposabledb.MySQL {
					slow = "SELECT SLEEP(3)"
				}
				if kind == disposabledb.ClickHouse {
					slow = "SELECT sleep(3)"
				}
				cancelCtx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
				defer cancel()
				started := time.Now()
				rows, err := reader.WithContext(cancelCtx).Raw(slow).Rows()
				if rows != nil {
					_ = rows.Close()
				}
				require.Error(t, err)
				require.Less(t, time.Since(started), 2*time.Second)
				// A fresh owned reader remains usable after cancellation and closing.
				next, nextClose, err := f.OpenReader(ctx)
				require.NoError(t, err)
				defer nextClose()
				var one int
				require.NoError(t, next.Raw("SELECT 1").Scan(&one).Error)
				require.Equal(t, 1, one)
			})

			// Oversized synthetic source values fail safely, never return partial rows.
			exec("INSERT INTO "+table+" ("+column+") VALUES (?)", strings.Repeat("界", 100000))
			e.dbReadOpen = func(ctx context.Context, c *Connection) (*gorm.DB, func(), error) {
				if err := f.Verify(ctx); err != nil {
					return nil, nil, err
				}
				return e.openDBRead(ctx, c)
			}
			result, err = e.QueryPublishedView(ctx, publishedTestTenant, "tester", view, "订单", map[string]string{"标题": strings.Repeat("界", 100000)}, 1, nil)
			require.Error(t, err)
			require.Nil(t, result)
			require.NotContains(t, err.Error(), "界")
		})
	}
}
