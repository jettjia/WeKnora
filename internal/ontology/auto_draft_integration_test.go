//go:build disposable_db

package ontology

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/ontology/dbinspector"
	"github.com/Tencent/WeKnora/internal/testutil/disposabledb"
)

// TestDisposableAutoDraftMetadata runs the real MySQL/PostgreSQL adapters
// against disposable schemas with table/column comments and a declared FK,
// then feeds the inspected snapshot into the deterministic planner.
func TestDisposableAutoDraftMetadata(t *testing.T) {
	for _, kind := range []disposabledb.Kind{disposabledb.Postgres, disposabledb.MySQL} {
		t.Run(string(kind), func(t *testing.T) {
			f := disposabledb.Start(t, kind)
			ctx := context.Background()
			admin, closeAdmin, err := f.Admin(ctx)
			require.NoError(t, err)
			defer closeAdmin()
			exec := func(q string, args ...any) {
				t.Helper()
				require.NoError(t, admin.Exec(q, args...).Error)
			}
			password := f.ReaderPassword()
			if kind == disposabledb.Postgres {
				exec(`CREATE SCHEMA acceptance`)
				exec(`CREATE TABLE acceptance.customers (id BIGINT PRIMARY KEY, name VARCHAR(128))`)
				exec(`COMMENT ON TABLE acceptance.customers IS '客户主数据'`)
				exec(`COMMENT ON COLUMN acceptance.customers.name IS '客户名称'`)
				exec(`CREATE TABLE acceptance.orders (id BIGINT PRIMARY KEY, customer_id BIGINT NOT NULL, amount NUMERIC(10,2))`)
				exec(`COMMENT ON COLUMN acceptance.orders.customer_id IS '客户ID'`)
				exec(`ALTER TABLE acceptance.orders ADD CONSTRAINT fk_orders_customer FOREIGN KEY (customer_id) REFERENCES acceptance.customers(id)`)
				exec(`CREATE USER acceptance_reader PASSWORD '` + password + `'`)
				exec(`GRANT USAGE ON SCHEMA acceptance TO acceptance_reader`)
				exec(`GRANT SELECT ON ALL TABLES IN SCHEMA acceptance TO acceptance_reader`)
			} else {
				exec(`CREATE TABLE acceptance.customers (id BIGINT PRIMARY KEY, name VARCHAR(128) COMMENT '客户名称') COMMENT='客户主数据'`)
				exec(`CREATE TABLE acceptance.orders (id BIGINT PRIMARY KEY, customer_id BIGINT NOT NULL COMMENT '客户ID', amount DECIMAL(10,2), CONSTRAINT fk_orders_customer FOREIGN KEY (customer_id) REFERENCES acceptance.customers(id))`)
				exec(`CREATE USER 'acceptance_reader'@'%' IDENTIFIED BY '` + password + `'`)
				exec(`GRANT SELECT ON acceptance.* TO 'acceptance_reader'@'%'`)
			}

			cfg, err := f.ReaderConfig(ctx)
			require.NoError(t, err)
			tables, err := dbinspector.ListTables(ctx, string(kind), cfg)
			require.NoError(t, err)
			var customers, orders *dbinspector.TableRef
			for i := range tables {
				switch tables[i].Name {
				case "customers":
					customers = &tables[i]
				case "orders":
					orders = &tables[i]
				}
			}
			require.NotNil(t, customers)
			require.NotNil(t, orders)
			require.Equal(t, "客户主数据", customers.Comment)

			cols, err := dbinspector.ListColumns(ctx, string(kind), cfg, customers.Schema, customers.Name)
			require.NoError(t, err)
			require.Len(t, cols, 2)
			require.Equal(t, "客户名称", cols[1].Comment)
			require.NotEmpty(t, cols[1].ColumnType)

			fks, err := dbinspector.ListForeignKeys(ctx, string(kind), cfg, orders.Schema)
			require.NoError(t, err)
			require.Len(t, fks, 1)
			require.Equal(t, "fk_orders_customer", fks[0].Name)
			require.Equal(t, []string{"customer_id"}, fks[0].Columns)
			require.Equal(t, "customers", fks[0].RefTable)

			orderCols, err := dbinspector.ListColumns(ctx, string(kind), cfg, orders.Schema, orders.Name)
			require.NoError(t, err)
			snapshot := []SnapshotTable{
				{Schema: customers.Schema, Name: customers.Name, Comment: customers.Comment, Columns: cols},
				{Schema: orders.Schema, Name: orders.Name, Columns: orderCols, ForeignKeys: fks},
			}
			conn := &Connection{
				ID: "auto-draft-integration", Name: "source", Kind: ConnKindDB,
				DBType: string(kind), Database: cfg.Database,
			}
			plan, err := buildAutoDraftPlan(&Domain{ID: "dom", Name: "验收域"}, conn, snapshot, nil,
				autoDraftExisting{attrs: map[string][]Attribute{}})
			require.NoError(t, err)
			require.Len(t, plan.Objects, 2)
			require.Len(t, plan.Relations, 1)
			require.Equal(t, "orders.customer_id → customers.id", plan.Relations[0].ViaNote)
			for _, obj := range plan.Objects {
				if obj.Table == "customers" {
					require.Equal(t, "客户主数据", obj.Description)
				}
			}

			// Full path: real structure refresh → preview → transactional apply.
			e, r := newTestEngine(t)
			e.cfg.SecretKey = "synthetic-disposable-key"
			enc, err := encryptSecret(e.cfg.SecretKey, cfg.Password)
			require.NoError(t, err)
			connRow := &Connection{
				ID: newID(), TenantID: 7, Name: "source", Kind: ConnKindDB, DBType: string(kind),
				Host: cfg.Host, Port: cfg.Port, Database: cfg.Database, Username: cfg.Username,
				PasswordEnc: enc, Status: ConnOK,
			}
			require.NoError(t, r.CreateConnection(ctx, connRow))
			_, diff, err := e.RefreshStructure(ctx, 7, "tester", connRow.ID)
			require.NoError(t, err)
			require.GreaterOrEqual(t, diff.Total, 2)
			domain, err := e.CreateDomain(ctx, 7, "tester", &Domain{Name: "自动草稿真实库", Status: StatusActive})
			require.NoError(t, err)
			preview, err := e.PreviewAutoDraft(ctx, 7, "tester", domain.ID, AutoDraftRequest{ConnectionID: connRow.ID})
			require.NoError(t, err)
			require.Equal(t, 2, preview.Counts.ObjectsNew)
			require.Equal(t, 1, preview.Counts.RelationsNew)
			applied, err := e.ApplyAutoDraft(ctx, 7, "tester", domain.ID, AutoDraftRequest{
				ConnectionID: connRow.ID, PlanHash: preview.PlanHash,
			})
			require.NoError(t, err)
			require.Equal(t, 2, applied.Counts.ObjectsNew)
			objects, err := r.ListObjects(ctx, 7, domain.ID)
			require.NoError(t, err)
			require.Len(t, objects, 2)
			relations, err := r.ListRelations(ctx, 7, domain.ID)
			require.NoError(t, err)
			require.Len(t, relations, 1)
		})
	}
}
