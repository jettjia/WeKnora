package database

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/logger"
	_ "github.com/jackc/pgx/v5/stdlib" // database/sql driver for the PostgreSQL preflight
	_ "github.com/mattn/go-sqlite3"    // database/sql driver for the SQLite preflight
)

// legacyAutomationSchema receives the old fork automation tables. Upstream
// migration 000128 creates public.automations/automation_runs with a different
// layout; moving the fork tables aside preserves their history without
// shadowing the upstream names.
const legacyAutomationSchema = "legacy_fork"

// archiveLegacyForkAutomationTables runs before the upstream migration
// sequence. Fork migration 000003 (since removed) created automations and
// automation_runs with a cron/query_template layout. Upstream 000128 later
// reused those names with an incompatible layout: CREATE TABLE IF NOT EXISTS
// kept the old tables, the first index on next_run_at failed, and
// schema_migrations stayed dirty at 128, blocking 129 and every later
// migration.
//
// The detection is column-based, so this is a no-op on fresh databases and on
// databases that already have the upstream layout.
func archiveLegacyForkAutomationTables(ctx context.Context, dsn string, opts MigrationOptions) error {
	if opts.SQLiteDBPath != "" || strings.HasPrefix(dsn, "sqlite3://") {
		path := opts.SQLiteDBPath
		if path == "" {
			path = strings.TrimPrefix(dsn, "sqlite3://")
		}
		return archiveLegacyAutomationTablesSQLite(ctx, path)
	}
	return archiveLegacyAutomationTablesPostgres(ctx, dsn)
}

func archiveLegacyAutomationTablesPostgres(ctx context.Context, dsn string) error {
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return fmt.Errorf("legacy automation preflight: open postgres: %w", err)
	}
	defer db.Close()

	pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := db.PingContext(pingCtx); err != nil {
		return fmt.Errorf("legacy automation preflight: connect postgres: %w", err)
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("legacy automation preflight: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	automationColumns, err := postgresColumns(ctx, tx, "automations")
	if err != nil {
		return err
	}
	runColumns, err := postgresColumns(ctx, tx, "automation_runs")
	if err != nil {
		return err
	}

	legacyAutomations := automationColumns["schedule_cron"] && !automationColumns["next_run_at"]
	legacyRuns := runColumns["trigger_type"] && !runColumns["scheduled_at"]
	if !legacyAutomations && !legacyRuns {
		return tx.Commit()
	}

	if _, err := tx.ExecContext(ctx, "CREATE SCHEMA IF NOT EXISTS "+legacyAutomationSchema); err != nil {
		return fmt.Errorf("legacy automation preflight: create %s schema: %w", legacyAutomationSchema, err)
	}
	if legacyAutomations {
		dest, err := archivePostgresTable(ctx, tx, "automations")
		if err != nil {
			return err
		}
		logger.Warnf(ctx, "[migration] archived legacy fork table automations -> %s", dest)
	}
	if legacyRuns {
		dest, err := archivePostgresTable(ctx, tx, "automation_runs")
		if err != nil {
			return err
		}
		logger.Warnf(ctx, "[migration] archived legacy fork table automation_runs -> %s", dest)
	}
	if err := resetDirtyUpstream128Postgres(ctx, tx); err != nil {
		return err
	}
	return tx.Commit()
}

func postgresColumns(ctx context.Context, tx *sql.Tx, table string) (map[string]bool, error) {
	rows, err := tx.QueryContext(ctx,
		`SELECT column_name FROM information_schema.columns
		 WHERE table_schema = 'public' AND table_name = $1`, table)
	if err != nil {
		return nil, fmt.Errorf("legacy automation preflight: read %s columns: %w", table, err)
	}
	defer func() { _ = rows.Close() }()

	columns := make(map[string]bool)
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, fmt.Errorf("legacy automation preflight: scan %s columns: %w", table, err)
		}
		columns[name] = true
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("legacy automation preflight: read %s columns: %w", table, err)
	}
	return columns, nil
}

func archivePostgresTable(ctx context.Context, tx *sql.Tx, table string) (string, error) {
	var taken bool
	if err := tx.QueryRowContext(ctx,
		`SELECT EXISTS (
			SELECT 1 FROM information_schema.tables
			WHERE table_schema = $1 AND table_name = $2
		)`, legacyAutomationSchema, table).Scan(&taken); err != nil {
		return "", fmt.Errorf("legacy automation preflight: check %s.%s: %w", legacyAutomationSchema, table, err)
	}

	dest := table
	if taken {
		dest = fmt.Sprintf("%s_legacy_%d", table, time.Now().Unix())
		if _, err := tx.ExecContext(ctx,
			fmt.Sprintf("ALTER TABLE public.%s RENAME TO %s", table, dest)); err != nil {
			return "", fmt.Errorf("legacy automation preflight: rename public.%s: %w", table, err)
		}
	}
	if _, err := tx.ExecContext(ctx,
		fmt.Sprintf("ALTER TABLE public.%s SET SCHEMA %s", dest, legacyAutomationSchema)); err != nil {
		return "", fmt.Errorf("legacy automation preflight: move public.%s to %s: %w", dest, legacyAutomationSchema, err)
	}
	return legacyAutomationSchema + "." + dest, nil
}

// resetDirtyUpstream128Postgres clears the exact state produced by the legacy
// table collision. The 128 migration is CREATE ... IF NOT EXISTS throughout, so
// re-running it after the conflicting tables are gone is safe.
func resetDirtyUpstream128Postgres(ctx context.Context, tx *sql.Tx) error {
	var exists bool
	if err := tx.QueryRowContext(ctx,
		`SELECT to_regclass('public.schema_migrations') IS NOT NULL`).Scan(&exists); err != nil {
		return fmt.Errorf("legacy automation preflight: check schema_migrations: %w", err)
	}
	if !exists {
		return nil
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE schema_migrations SET version = 127, dirty = false
		 WHERE version = 128 AND dirty = true`); err != nil {
		return fmt.Errorf("legacy automation preflight: reset dirty 128: %w", err)
	}
	return nil
}

func archiveLegacyAutomationTablesSQLite(ctx context.Context, path string) error {
	// Tests use "unused" when SQLiteDBPath is supplied separately; never create
	// a stray database for a placeholder DSN.
	if path == "" || path == "unused" {
		return nil
	}

	db, err := sql.Open("sqlite3", path)
	if err != nil {
		return fmt.Errorf("legacy automation preflight: open sqlite: %w", err)
	}
	defer db.Close()

	if err := db.PingContext(ctx); err != nil {
		return fmt.Errorf("legacy automation preflight: connect sqlite: %w", err)
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("legacy automation preflight: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	automationColumns, err := sqliteColumns(ctx, tx, "automations")
	if err != nil {
		return err
	}
	runColumns, err := sqliteColumns(ctx, tx, "automation_runs")
	if err != nil {
		return err
	}

	legacyAutomations := automationColumns["schedule_cron"] && !automationColumns["next_run_at"]
	legacyRuns := runColumns["trigger_type"] && !runColumns["scheduled_at"]
	if !legacyAutomations && !legacyRuns {
		return tx.Commit()
	}

	if legacyAutomations {
		dest, err := archiveSQLiteTable(ctx, tx, "automations")
		if err != nil {
			return err
		}
		logger.Warnf(ctx, "[migration] archived legacy fork table automations -> %s", dest)
	}
	if legacyRuns {
		dest, err := archiveSQLiteTable(ctx, tx, "automation_runs")
		if err != nil {
			return err
		}
		// The old index name collides with 000045's index. It belongs to the
		// archived table now, so drop it and let the migration create it on the
		// upstream table.
		if _, err := tx.ExecContext(ctx, "DROP INDEX IF EXISTS idx_automation_runs_automation"); err != nil {
			return fmt.Errorf("legacy automation preflight: drop legacy automation_runs index: %w", err)
		}
		logger.Warnf(ctx, "[migration] archived legacy fork table automation_runs -> %s", dest)
	}
	if err := resetDirtyUpstream128SQLite(ctx, tx); err != nil {
		return err
	}
	return tx.Commit()
}

func sqliteColumns(ctx context.Context, tx *sql.Tx, table string) (map[string]bool, error) {
	rows, err := tx.QueryContext(ctx, "PRAGMA table_info("+table+")")
	if err != nil {
		return nil, fmt.Errorf("legacy automation preflight: read %s columns: %w", table, err)
	}
	defer func() { _ = rows.Close() }()

	columns := make(map[string]bool)
	for rows.Next() {
		var cid, notNull, primaryKey int
		var name, columnType string
		var defaultValue any
		if err := rows.Scan(&cid, &name, &columnType, &notNull, &defaultValue, &primaryKey); err != nil {
			return nil, fmt.Errorf("legacy automation preflight: scan %s columns: %w", table, err)
		}
		columns[name] = true
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("legacy automation preflight: read %s columns: %w", table, err)
	}
	return columns, nil
}

func archiveSQLiteTable(ctx context.Context, tx *sql.Tx, table string) (string, error) {
	dest := "legacy_fork_" + table
	var taken int
	if err := tx.QueryRowContext(ctx,
		`SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = ?`, dest).Scan(&taken); err != nil {
		return "", fmt.Errorf("legacy automation preflight: check %s: %w", dest, err)
	}
	if taken > 0 {
		dest = fmt.Sprintf("%s_%d", dest, time.Now().Unix())
	}
	if _, err := tx.ExecContext(ctx,
		fmt.Sprintf("ALTER TABLE %s RENAME TO %s", table, dest)); err != nil {
		return "", fmt.Errorf("legacy automation preflight: rename %s: %w", table, err)
	}
	return dest, nil
}

func resetDirtyUpstream128SQLite(ctx context.Context, tx *sql.Tx) error {
	var exists int
	if err := tx.QueryRowContext(ctx,
		`SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = 'schema_migrations'`).Scan(&exists); err != nil {
		return fmt.Errorf("legacy automation preflight: check schema_migrations: %w", err)
	}
	if exists == 0 {
		return nil
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE schema_migrations SET version = 127, dirty = 0
		 WHERE version = 128 AND dirty = 1`); err != nil {
		return fmt.Errorf("legacy automation preflight: reset dirty 128: %w", err)
	}
	return nil
}