package database

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"strings"
	"sync"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/golang-migrate/migrate/v4"
	_ "github.com/golang-migrate/migrate/v4/database/postgres"
	sqlite3migrate "github.com/golang-migrate/migrate/v4/database/sqlite3"
	_ "github.com/golang-migrate/migrate/v4/source/file"
)

var (
	migrationStateMu        sync.RWMutex
	currentMigrationVersion uint
	currentMigrationDirty   bool
	migrationVersionSet     bool
	currentMigrationError   string
)

// CachedMigrationVersion returns the migration version captured at startup.
// Returns (version, dirty, ok). ok is false if the version was never captured.
//
// Note: when migrations fail mid-way, the cache may still be populated via a
// best-effort m.Version() call inside RunMigrationsWithOptions so the system
// info endpoint can surface the partial state. Check CachedMigrationError() to
// distinguish a clean version reading from a recorded-after-failure one.
func CachedMigrationVersion() (uint, bool, bool) {
	migrationStateMu.RLock()
	defer migrationStateMu.RUnlock()
	return currentMigrationVersion, currentMigrationDirty, migrationVersionSet
}

// CachedMigrationError returns the error message captured when the most recent
// migration attempt failed at startup. Empty string means migrations either
// succeeded or were never run.
func CachedMigrationError() string {
	migrationStateMu.RLock()
	defer migrationStateMu.RUnlock()
	return currentMigrationError
}

// setMigrationState records the latest known migration state. Unlike the old
// sync.Once-based setter, this is intentionally idempotent-overwrite so the
// failure path (which runs after Up() errored) can replace the pre-migration
// snapshot taken from the initial m.Version() call.
func setMigrationState(version uint, dirty bool, errMsg string, versionKnown bool) {
	migrationStateMu.Lock()
	defer migrationStateMu.Unlock()
	if versionKnown {
		currentMigrationVersion = version
		currentMigrationDirty = dirty
		migrationVersionSet = true
	}
	currentMigrationError = errMsg
}

// captureMigrationFailure best-effort queries m for the current version so the
// system info endpoint can show "N (failed)" instead of vanishing the row, and
// stores the human-readable error message. Always returns the original error.
func captureMigrationFailure(m *migrate.Migrate, err error, fork bool) error {
	versionKnown := false
	var ver uint
	var dirty bool
	if m != nil {
		v, d, vErr := m.Version()
		if vErr == nil {
			versionKnown = true
			ver, dirty = v, d
		}
	}
	if !fork {
		setMigrationState(ver, dirty, err.Error(), versionKnown)
	}
	return err
}

// RunMigrations executes all pending database migrations
// This should be called during application startup
func RunMigrations(dsn string) error {
	return RunMigrationsWithOptions(dsn, MigrationOptions{AutoRecoverDirty: false})
}

// MigrationOptions configures migration behavior
type MigrationOptions struct {
	// AutoRecoverDirty when true, automatically attempts to recover from dirty state
	// by forcing to the previous version and retrying the migration
	AutoRecoverDirty bool

	// SQLiteDBPath is the raw filesystem path to the SQLite database file.
	// When set, the migrator opens the DB directly via sql.Open instead of
	// parsing a URL-based DSN, which avoids breakage when the path contains
	// spaces (e.g. macOS "Application Support").
	SQLiteDBPath string
}

// forkMigrationsTable is the bookkeeping table for the fork migration set
// (migrations/fork | migrations/fork-sqlite). A separate table keeps the
// fork's watermark from interfering with upstream's schema_migrations.
const forkMigrationsTable = "fork_schema_migrations"

// withMigrationsTable appends golang-migrate's x-migrations-table query
// parameter so a source set can keep its own bookkeeping table.
func withMigrationsTable(dsn string, table string) string {
	u, err := url.Parse(dsn)
	if err != nil {
		return dsn
	}
	q := u.Query()
	q.Set("x-migrations-table", table)
	u.RawQuery = q.Encode()
	return u.String()
}

// migrationsTableFor returns the bookkeeping table for a source set. The
// upstream set keeps golang-migrate's default table; the fork set uses its own.
func migrationsTableFor(fork bool) string {
	if fork {
		return forkMigrationsTable
	}
	return ""
}

// dirHasMigrations reports whether a file:// migrations directory contains at
// least one .up.sql file. Non-"file://" sources always report true so the
// guard can never disable an explicit source.
func dirHasMigrations(migrationsPath string) bool {
	const prefix = "file://"
	if !strings.HasPrefix(migrationsPath, prefix) {
		return true
	}
	entries, err := os.ReadDir(strings.TrimPrefix(migrationsPath, prefix))
	if err != nil {
		return false
	}
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".up.sql") {
			return true
		}
	}
	return false
}

// RunMigrationsWithOptions executes all pending database migrations with custom options.
//
// Two independent migration sequences run in order:
//  1. the upstream set (migrations/versioned | migrations/sqlite), tracked in
//     schema_migrations — kept byte-for-byte compatible with official WeKnora;
//  2. the fork set (migrations/fork | migrations/fork-sqlite), tracked in
//     fork_schema_migrations, holding the semantic modeling / automation
//     modules' schema.
//
// Separate directories and bookkeeping tables keep the fork's watermark from
// shadowing low-numbered migrations upstream adds later, so both sequences
// auto-apply on startup exactly like the official project.
func RunMigrationsWithOptions(dsn string, opts MigrationOptions) error {
	// Fork migration 000003 created automations/automation_runs with a layout
	// incompatible with upstream 000128. Archive them before the upstream
	// sequence so CREATE TABLE IF NOT EXISTS cannot keep the old tables and
	// leave the migration dirty at 128.
	if err := archiveLegacyForkAutomationTables(context.Background(), dsn, opts); err != nil {
		return err
	}
	if err := runMigrationSource(dsn, opts, false); err != nil {
		return err
	}
	return runMigrationSource(dsn, opts, true)
}

// runMigrationSource migrates one source set. fork selects the fork-specific
// directories and bookkeeping table; the cached migration state (system info
// endpoint) only reflects the upstream set.
func runMigrationSource(dsn string, opts MigrationOptions, fork bool) error {
	ctx := context.Background()

	source := "upstream"
	if fork {
		source = "fork"
	}

	mainPath, forkPath := "file://migrations/versioned", "file://migrations/fork"
	if strings.HasPrefix(dsn, "sqlite3://") || opts.SQLiteDBPath != "" {
		mainPath, forkPath = "file://migrations/sqlite", "file://migrations/fork-sqlite"
	}
	migrationsPath := mainPath
	if fork {
		migrationsPath = forkPath
	}

	// Deployments that carry no fork migration set (plain official checkouts,
	// or a fork branch that has not added its first module migration yet) must
	// boot unchanged: skip the fork sequence when its directory has no .up.sql
	// files instead of failing migrate.Open on an empty source.
	if fork && !dirHasMigrations(migrationsPath) {
		logger.Infof(ctx, "fork migrations: %s has no migrations, skipping", migrationsPath)
		return nil
	}

	logger.Infof(ctx, "Starting %s database migration (%s)...", source, migrationsPath)

	// Only the upstream run feeds the cached state shown on the system info
	// page; the fork run reports through logs and its return value.
	recordState := func(version uint, dirty bool, errMsg string, versionKnown bool) {
		if !fork {
			setMigrationState(version, dirty, errMsg, versionKnown)
		}
	}
	fail := func(m *migrate.Migrate, err error) error {
		return captureMigrationFailure(m, err, fork)
	}

	var m *migrate.Migrate
	if opts.SQLiteDBPath != "" {
		sqlDB, err := sql.Open("sqlite3", opts.SQLiteDBPath)
		if err != nil {
			logger.Errorf(ctx, "Failed to open sqlite db for migration: %v", err)
			wrapped := fmt.Errorf("failed to open sqlite db for migration: %w", err)
			recordState(0, false, wrapped.Error(), false)
			return wrapped
		}
		driver, err := sqlite3migrate.WithInstance(sqlDB, &sqlite3migrate.Config{MigrationsTable: migrationsTableFor(fork)})
		if err != nil {
			sqlDB.Close()
			logger.Errorf(ctx, "Failed to create sqlite3 migrate driver: %v", err)
			wrapped := fmt.Errorf("failed to create sqlite3 migrate driver: %w", err)
			recordState(0, false, wrapped.Error(), false)
			return wrapped
		}
		m, err = migrate.NewWithDatabaseInstance(migrationsPath, "sqlite3", driver)
		if err != nil {
			logger.Errorf(ctx, "Failed to create migrate instance: %v", err)
			wrapped := fmt.Errorf("failed to create migrate instance: %w", err)
			recordState(0, false, wrapped.Error(), false)
			return wrapped
		}
	} else {
		var err error
		sourceDSN := dsn
		if fork {
			sourceDSN = withMigrationsTable(dsn, forkMigrationsTable)
		}
		m, err = migrate.New(migrationsPath, sourceDSN)
		if err != nil {
			logger.Errorf(ctx, "Failed to create migrate instance: %v", err)
			wrapped := fmt.Errorf("failed to create migrate instance: %w", err)
			recordState(0, false, wrapped.Error(), false)
			return wrapped
		}
	}
	defer m.Close()

	// Check current version and dirty state before migration
	oldVersion, oldDirty, versionErr := m.Version()
	if versionErr != nil && versionErr != migrate.ErrNilVersion {
		logger.Errorf(ctx, "Failed to get migration version: %v", versionErr)
		return fail(m, fmt.Errorf("failed to get migration version: %w", versionErr))
	}

	if versionErr == migrate.ErrNilVersion {
		logger.Infof(ctx, "Database has no migration history, will start from version 0")
	} else {
		logger.Infof(ctx, "Current migration version: %d, dirty: %v", oldVersion, oldDirty)
	}

	// If database is in dirty state, try to recover or return error
	if oldDirty {
		logger.Warnf(ctx, "Database is in dirty state at version %d", oldVersion)
		if opts.AutoRecoverDirty {
			logger.Infof(ctx, "AutoRecoverDirty is enabled, attempting recovery...")
			if err := recoverFromDirtyState(ctx, m, oldVersion); err != nil {
				return fail(m, err)
			}
			// Update oldVersion after recovery
			oldVersion, _, _ = m.Version()
		} else {
			// Calculate the version to force to (usually the previous version)
			forceVersion := int(oldVersion) - 1
			if oldVersion == 0 || forceVersion < 0 {
				forceVersion = 0
			}
			return fail(m, fmt.Errorf(
				"database is in dirty state at version %d. This usually means a migration failed partway through. "+
					"To fix this:\n"+
					"1. Check if the migration partially applied changes and manually fix if needed\n"+
					"2. Use the force command to set the version to the last successful migration (usually %d):\n"+
					"   ./scripts/migrate.sh force %d\n"+
					"   Or if using make: make migrate-force version=%d\n"+
					"3. After fixing, restart the application to retry the migration\n"+
					"Or enable AutoRecoverDirty option to automatically retry",
				oldVersion,
				forceVersion,
				forceVersion,
				forceVersion,
			))
		}
	}

	// Run all pending migrations
	logger.Infof(ctx, "Running pending migrations...")
	if err := m.Up(); err != nil && err != migrate.ErrNoChange {
		logger.Errorf(ctx, "Migration failed: %v", err)
		// Check if error is due to dirty state (in case it became dirty during migration)
		currentVersion, currentDirty, versionCheckErr := m.Version()
		if versionCheckErr == nil && currentDirty {
			logger.Warnf(ctx, "Migration caused dirty state at version %d", currentVersion)
			if opts.AutoRecoverDirty {
				logger.Infof(ctx, "Attempting to recover from dirty state...")
				// Try to recover and retry
				if recoverErr := recoverFromDirtyState(ctx, m, currentVersion); recoverErr != nil {
					return fail(m, recoverErr)
				}
				// Retry migration after recovery
				logger.Infof(ctx, "Retrying migration after recovery...")
				if retryErr := m.Up(); retryErr != nil && retryErr != migrate.ErrNoChange {
					logger.Errorf(ctx, "Migration failed after recovery attempt: %v", retryErr)
					return fail(m, fmt.Errorf("migration failed after recovery attempt: %w", retryErr))
				}
			} else {
				// Calculate the version to force to (usually the previous version)
				forceVersion := currentVersion - 1
				if currentVersion == 0 {
					forceVersion = 0
				}
				return fail(m, fmt.Errorf(
					"migration failed and database is now in dirty state at version %d. "+
						"To fix this:\n"+
						"1. Check if the migration partially applied changes and manually fix if needed\n"+
						"2. Use the force command to set the version to the last successful migration (usually %d):\n"+
						"   ./scripts/migrate.sh force %d\n"+
						"   Or if using make: make migrate-force version=%d\n"+
						"3. After fixing, restart the application to retry the migration\n"+
						"Or enable AutoRecoverDirty option to automatically retry",
					currentVersion,
					forceVersion,
					forceVersion,
					forceVersion,
				))
			}
		} else {
			return fail(m, fmt.Errorf("failed to run migrations: %w", err))
		}
	}

	// Get current version after migration
	version, dirty, err := m.Version()
	if err != nil && err != migrate.ErrNilVersion {
		return fail(m, fmt.Errorf("failed to get migration version: %w", err))
	}

	recordState(version, dirty, "", true)

	if oldVersion != version {
		logger.Infof(ctx, "%s migrations: database migrated from version %d to %d", source, oldVersion, version)
	} else {
		logger.Infof(ctx, "%s migrations: database is up to date (version: %d)", source, version)
	}

	if dirty {
		logger.Warnf(ctx, "%s migrations: database is in dirty state! Manual intervention may be required.", source)
	}

	return nil
}

// recoverFromDirtyState attempts to recover from a dirty migration state
// by forcing to the previous version and allowing the migration to be retried
func recoverFromDirtyState(ctx context.Context, m *migrate.Migrate, dirtyVersion uint) error {
	// Special case: if dirty at version 0 (init migration), we cannot go back further
	// The only option is to force to version 0 and retry, but this requires the migration to be idempotent
	if dirtyVersion == 0 {
		logger.Warnf(ctx, "Database is in dirty state at version 0 (init migration). "+
			"This is the initial migration, cannot rollback further. "+
			"Will attempt to clear dirty flag and retry. "+
			"Note: This only works if the init migration uses IF NOT EXISTS clauses.")

		// Force to version -1 (no version) to allow re-running version 0
		// This effectively tells migrate that no migrations have been applied
		if err := m.Force(-1); err != nil {
			return fmt.Errorf(
				"failed to recover from dirty state at version 0. "+
					"Manual intervention required:\n"+
					"1. Check what was partially created in the database\n"+
					"2. Either drop all created objects and retry, or\n"+
					"3. Manually complete the migration and run: ./scripts/migrate.sh force 0\n"+
					"Error: %w", err)
		}

		logger.Infof(ctx, "Cleared migration state, will retry from version 0")
		return nil
	}

	forceVersion := int(dirtyVersion) - 1

	logger.Warnf(ctx, "Database is in dirty state at version %d, attempting auto-recovery by forcing to version %d",
		dirtyVersion, forceVersion)

	// Force to previous version to clear dirty state
	if err := m.Force(forceVersion); err != nil {
		return fmt.Errorf("failed to force migration version during recovery: %w", err)
	}

	logger.Infof(ctx, "Successfully forced migration to version %d, migration will be retried", forceVersion)
	return nil
}

// GetMigrationVersion returns the current migration version
func GetMigrationVersion() (uint, bool, error) {
	dbURL := fmt.Sprintf(
		"postgres://%s:%s@%s:%s/%s?sslmode=disable",
		os.Getenv("DB_USER"),
		os.Getenv("DB_PASSWORD"),
		os.Getenv("DB_HOST"),
		os.Getenv("DB_PORT"),
		os.Getenv("DB_NAME"),
	)

	migrationsPath := "file://migrations/versioned"

	m, err := migrate.New(migrationsPath, dbURL)
	if err != nil {
		return 0, false, fmt.Errorf("failed to create migrate instance: %w", err)
	}
	defer m.Close()

	version, dirty, err := m.Version()
	if err != nil {
		return 0, false, err
	}

	return version, dirty, nil
}
