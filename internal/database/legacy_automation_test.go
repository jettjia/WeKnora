package database

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// The removed fork automation migration created tables with the same names as
// upstream 000128 but a different layout. This is the exact state that left
// deployed databases dirty at 128; the preflight must archive it and let the
// upstream migration create the new tables.
func TestArchiveLegacyForkAutomationTablesSQLite(t *testing.T) {
	root := sqliteRepoRoot(t)
	chdirAndRestore(t, root)

	dbPath := filepath.Join(t.TempDir(), "legacy-automations.db")
	seed, err := sql.Open("sqlite3", dbPath)
	require.NoError(t, err)
	_, err = seed.Exec(`
CREATE TABLE automations (
    id TEXT PRIMARY KEY,
    tenant_id INTEGER NOT NULL,
    name TEXT NOT NULL,
    title TEXT NOT NULL DEFAULT '',
    description TEXT NOT NULL DEFAULT '',
    agent_id TEXT NOT NULL,
    query_template TEXT NOT NULL DEFAULT '',
    schedule_cron TEXT NOT NULL,
    schedule_tz TEXT NOT NULL DEFAULT 'Asia/Shanghai',
    enabled INTEGER NOT NULL DEFAULT 1,
    overlap_policy TEXT NOT NULL DEFAULT 'skip',
    timeout_minutes INTEGER NOT NULL DEFAULT 15,
    notify_config TEXT,
    created_by TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL DEFAULT (datetime('now')),
    updated_at TEXT NOT NULL DEFAULT (datetime('now')),
    deleted_at TEXT
);
CREATE UNIQUE INDEX uidx_automations_tenant_name
    ON automations (tenant_id, name) WHERE deleted_at IS NULL;
CREATE INDEX idx_automations_tenant ON automations (tenant_id);

CREATE TABLE automation_runs (
    id TEXT PRIMARY KEY,
    tenant_id INTEGER NOT NULL,
    automation_id TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT 'pending',
    trigger_type TEXT NOT NULL DEFAULT 'cron',
    session_id TEXT,
    output_summary TEXT NOT NULL DEFAULT '',
    error TEXT NOT NULL DEFAULT '',
    started_at TEXT,
    finished_at TEXT,
    duration_ms INTEGER NOT NULL DEFAULT 0,
    created_at TEXT NOT NULL DEFAULT (datetime('now'))
);
CREATE INDEX idx_automation_runs_automation
    ON automation_runs (automation_id, created_at DESC);
CREATE INDEX idx_automation_runs_tenant ON automation_runs (tenant_id);

INSERT INTO automations (id, tenant_id, name, agent_id, schedule_cron)
VALUES ('legacy-automation', 1, 'hourly-patrol', 'agent-1', '0 * * * *');
INSERT INTO automation_runs (id, tenant_id, automation_id, trigger_type)
VALUES ('legacy-run', 1, 'legacy-automation', 'cron');
`)
	require.NoError(t, err)
	require.NoError(t, seed.Close())

	require.NoError(t, RunMigrationsWithOptions("sqlite3://unused", MigrationOptions{SQLiteDBPath: dbPath}))

	db, err := sql.Open("sqlite3", dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	// Upstream owns the old names again, with its own layout.
	require.True(t, sqliteHasColumn(t, db, "automations", "next_run_at"))
	require.True(t, sqliteHasColumn(t, db, "automation_runs", "scheduled_at"))
	require.True(t, sqliteHasColumn(t, db, "automation_runs", "trigger_kind"))

	// The fork's rows survive under the archive names.
	var rows int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM legacy_fork_automations`).Scan(&rows))
	require.Equal(t, 1, rows)
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM legacy_fork_automation_runs`).Scan(&rows))
	require.Equal(t, 1, rows)

	// The colliding index must now belong to the upstream table.
	var indexTable string
	require.NoError(t, db.QueryRow(
		`SELECT tbl_name FROM sqlite_master WHERE type = 'index' AND name = 'idx_automation_runs_automation'`,
	).Scan(&indexTable))
	require.Equal(t, "automation_runs", indexTable)

	version, dirty := sqliteMigrationState(t, db)
	require.False(t, dirty)
	require.Equal(t, latestMigrationIn(t, filepath.Join(root, "migrations", "sqlite")), version)
}

func TestResetDirtyUpstream128SQLite(t *testing.T) {
	db, err := sql.Open("sqlite3", filepath.Join(t.TempDir(), "dirty.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	_, err = db.Exec(`CREATE TABLE schema_migrations (version INTEGER, dirty INTEGER);
		INSERT INTO schema_migrations (version, dirty) VALUES (128, 1)`)
	require.NoError(t, err)

	tx, err := db.BeginTx(context.Background(), nil)
	require.NoError(t, err)
	require.NoError(t, resetDirtyUpstream128SQLite(context.Background(), tx))
	require.NoError(t, tx.Commit())

	var version, dirty int
	require.NoError(t, db.QueryRow(`SELECT version, dirty FROM schema_migrations`).Scan(&version, &dirty))
	require.Equal(t, 127, version)
	require.Zero(t, dirty)
}

func sqliteHasColumn(t *testing.T, db *sql.DB, table, column string) bool {
	t.Helper()
	rows, err := db.Query("PRAGMA table_info(" + table + ")")
	require.NoError(t, err)
	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var cid, notNull, primaryKey int
		var name, columnType string
		var defaultValue any
		require.NoError(t, rows.Scan(&cid, &name, &columnType, &notNull, &defaultValue, &primaryKey))
		if name == column {
			return true
		}
	}
	require.NoError(t, rows.Err())
	return false
}