//go:build disposable_db

package database

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/testutil/disposabledb"
	"github.com/golang-migrate/migrate/v4"
	"github.com/stretchr/testify/require"
)

// This explicit gate has no DSN/image/environment input and never uses the
// legacy arbitrary-DSN PostgreSQL test helper or ORM schema creation.
func TestDisposablePostgresFullMigrationGate(t *testing.T) {
	root := sqliteRepoRoot(t)
	upstreamTip := disposableMigrationTip(t, filepath.Join(root, "migrations", "versioned"))
	forkTip := disposableMigrationTip(t, filepath.Join(root, "migrations", "fork"))
	require.EqualValues(t, 134, upstreamTip, "review precise prior-state boundary if upstream tip changes")
	require.EqualValues(t, 26, forkTip, "review precise fork 23/24/25/26 rollback if fork tip changes")
	t.Logf("filesystem migration tips: upstream=%d fork=%d", upstreamTip, forkTip)
	chdirAndRestore(t, root) // RunMigrationsWithOptions intentionally uses production relative paths.

	f := disposabledb.Start(t, disposabledb.ParadeDB)
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	db, closeDB, err := f.Admin(ctx)
	require.NoError(t, err)
	defer closeDB()
	pool, err := db.DB()
	require.NoError(t, err)

	// Missing full-chain extensions are a blocked FAILURE, never a skip, skip-
	// embedding setting, hand-built subset, or AutoMigrate fallback.
	var available int
	require.NoError(t, pool.QueryRowContext(ctx, `SELECT count(*) FROM pg_available_extensions WHERE name IN ('uuid-ossp','vector','pg_trgm','pg_search')`).Scan(&available))
	require.Equal(t, 4, available, "full PostgreSQL migration gate blocked: required extension unavailable")
	var searchVersion, serverVersion, skipEmbedding string
	require.NoError(t, pool.QueryRowContext(ctx, `SELECT default_version FROM pg_available_extensions WHERE name='pg_search'`).Scan(&searchVersion))
	require.Equal(t, "0.25.11", searchVersion)
	require.NoError(t, pool.QueryRowContext(ctx, `SELECT current_setting('server_version_num'), coalesce(current_setting('app.skip_embedding',true),'')`).Scan(&serverVersion, &skipEmbedding))
	require.True(t, strings.HasPrefix(serverVersion, "17"), "approved gate requires PostgreSQL 17")
	require.NotEqual(t, "true", skipEmbedding, "embedding migrations must not be bypassed")
	var initialTables int
	require.NoError(t, pool.QueryRowContext(ctx, `SELECT count(*) FROM pg_tables WHERE schemaname='public' AND tablename IN ('schema_migrations','fork_schema_migrations','tenants','ontology_competency_questions')`).Scan(&initialTables))
	require.Zero(t, initialTables, "fixture must start without application schema/history")

	runFull := func(t *testing.T) {
		t.Helper()
		disposableMigrationCallback(t, ctx, f, func(dsn string) error {
			return RunMigrationsWithOptions(dsn, MigrationOptions{AutoRecoverDirty: false})
		})
		disposableAssertWatermarks(t, ctx, pool, upstreamTip, forkTip)
		disposableAssertPGSchema(t, ctx, pool)
	}
	t.Run("fresh_full_chain", func(t *testing.T) { runFull(t) })
	if t.Failed() {
		return
	}

	// Seed representative existing tenant/CQ data, then roll back ONLY upstream
	// 134 and fork 25+24+23 inside this newly owned database. No Force and no direct
	// watermark edits: the historical down scripts construct the prior state.
	_, err = pool.ExecContext(ctx, `INSERT INTO tenants (id,name,business) VALUES (700001,'disposable prior tenant','test'); INSERT INTO ontology_competency_questions (id,tenant_id,domain_id,question,trace,note) VALUES ('legacy-cq',700001,'legacy-domain','legacy question','["legacy-trace"]'::jsonb,'preserve legacy note')`)
	require.NoError(t, err)
	disposableMigrationCallback(t, ctx, f, func(dsn string) error {
		m, err := migrate.New("file://migrations/fork", withMigrationsTable(dsn, forkMigrationsTable))
		if err != nil {
			return err
		}
		defer m.Close()
		return m.Migrate(22) // Precisely down 26, then 25, then 24, then 23; preserve fork 22 and earlier.
	})
	disposableMigrationCallback(t, ctx, f, func(dsn string) error {
		m, err := migrate.New("file://migrations/versioned", dsn)
		if err != nil {
			return err
		}
		defer m.Close()
		return m.Migrate(133) // Precisely down upstream 134, nothing else.
	})
	disposableAssertWatermarks(t, ctx, pool, 133, 22)
	var absent bool
	require.NoError(t, pool.QueryRowContext(ctx, `SELECT to_regclass('public.ontology_projection_states') IS NULL AND to_regclass('public.ontology_cq_validation_runs') IS NULL AND to_regclass('public.ontology_cube_object_mappings') IS NULL AND to_regclass('public.ontology_cube_read_policies') IS NULL AND NOT EXISTS (SELECT 1 FROM information_schema.columns WHERE table_schema='public' AND ((table_name='ontology_competency_questions' AND column_name='verification_spec') OR (table_name='tenants' AND column_name='default_settings')))`).Scan(&absent))
	require.True(t, absent, "precise down must remove only the newly introduced features")
	disposableAssertLegacyCQ(t, ctx, pool, false)

	t.Run("prior_state_upgrade_and_fork23_24_25_26_preservation", func(t *testing.T) { runFull(t) })
	if t.Failed() {
		return
	}
	disposableAssertLegacyCQ(t, ctx, pool, true)
	var name string
	var defaults sql.NullString
	require.NoError(t, pool.QueryRowContext(ctx, `SELECT name,default_settings::text FROM tenants WHERE id=700001`).Scan(&name, &defaults))
	require.Equal(t, "disposable prior tenant", name)
	require.False(t, defaults.Valid, "upstream 134 must preserve old tenant as unconfigured")

	// Native JSONB operators and defaults exercise actual PostgreSQL storage,
	// not just schema name/type checks. Evidence remains metadata-only.
	_, err = pool.ExecContext(ctx, `UPDATE ontology_competency_questions SET verification_spec='{"version":1,"checks":[{"kind":"count"}]}'::jsonb WHERE id='legacy-cq'; INSERT INTO ontology_cq_validation_runs (id,tenant_id,domain_id,cq_id,status) VALUES ('run-1',700001,'legacy-domain','legacy-cq','passed')`)
	require.NoError(t, err)
	var version, checks int
	var evidence string
	require.NoError(t, pool.QueryRowContext(ctx, `SELECT (verification_spec->>'version')::int,jsonb_array_length(verification_spec->'checks') FROM ontology_competency_questions WHERE id='legacy-cq'`).Scan(&version, &checks))
	require.Equal(t, 1, version)
	require.Equal(t, 1, checks)
	require.NoError(t, pool.QueryRowContext(ctx, `SELECT jsonb_typeof(checks) FROM ontology_cq_validation_runs WHERE id='run-1' AND checks='[]'::jsonb AND sample_rows=0 AND sample_limit=0`).Scan(&evidence))
	require.Equal(t, "array", evidence)

	// Cube opt-ins and live policies are independent native JSONB contracts.
	_, err = pool.ExecContext(ctx, `INSERT INTO ontology_cube_object_mappings (object_id,tenant_id,domain_id,definition) VALUES ('cube-object',700001,'legacy-domain','{"primaryKeyAttributeIds":["id"],"metrics":[],"joins":[]}'::jsonb); INSERT INTO ontology_cube_read_policies (tenant_id,object_id,user_id,definition) VALUES (700001,'cube-object','reader','{"format":1,"attributeIds":["id"],"metricIds":[],"allowAll":true,"filters":[]}'::jsonb)`)
	require.NoError(t, err)
	var primaryKey, subject string
	require.NoError(t, pool.QueryRowContext(ctx, `SELECT definition->'primaryKeyAttributeIds'->>0 FROM ontology_cube_object_mappings WHERE tenant_id=700001 AND object_id='cube-object'`).Scan(&primaryKey))
	require.Equal(t, "id", primaryKey)

	// A second production startup must be a clean no-op, preserving native data.
	runFull(t)
	require.NoError(t, pool.QueryRowContext(ctx, `SELECT user_id FROM ontology_cube_read_policies WHERE tenant_id=700001 AND object_id='cube-object' AND (definition->>'allowAll')::boolean`).Scan(&subject))
	require.Equal(t, "reader", subject)
	require.NoError(t, pool.QueryRowContext(ctx, `SELECT definition->'primaryKeyAttributeIds'->>0 FROM ontology_cube_object_mappings WHERE tenant_id=700001 AND object_id='cube-object'`).Scan(&primaryKey))
	require.Equal(t, "id", primaryKey)
	require.NoError(t, pool.QueryRowContext(ctx, `SELECT (verification_spec->>'version')::int FROM ontology_competency_questions WHERE id='legacy-cq'`).Scan(&version))
	require.Equal(t, 1, version)
	t.Log("PASS full chain, clean dual tips, precise 134 and fork23/24/25/26 down/up, legacy preservation, JSONB and idempotent startup")
}

func disposableMigrationTip(t *testing.T, dir string) uint {
	t.Helper()
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	var tip uint64
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".up.sql") {
			continue
		}
		prefix, _, ok := strings.Cut(entry.Name(), "_")
		require.True(t, ok, "invalid migration filename")
		version, err := strconv.ParseUint(prefix, 10, 32)
		require.NoError(t, err)
		if version > tip {
			tip = version
		}
	}
	require.Positive(t, tip)
	return uint(tip)
}

// Production migration logging is captured while the private DSN is lent. Even
// failure diagnostics are scrubbed here; the fixture separately never wraps a
// callback error. Nothing logs a raw driver error or DSN on the failure path.
func disposableMigrationCallback(t *testing.T, ctx context.Context, f *disposabledb.Fixture, callback func(string) error) {
	t.Helper()
	var diagnostics string
	err := f.WithMigrationDSN(ctx, func(dsn string) error {
		var logs bytes.Buffer
		previous := logger.GetLogger(ctx).Logger.Out
		logger.SetOutput(&logs)
		defer logger.SetOutput(previous)
		err := callback(dsn)
		if err != nil {
			u, parseErr := url.Parse(dsn)
			if parseErr != nil {
				diagnostics = "private migration failed; diagnostic unavailable"
				return err
			}
			password, _ := u.User.Password()
			diagnostics = logs.String() + "\n" + err.Error()
			for _, secret := range []string{dsn, password, url.QueryEscape(password), url.PathEscape(password)} {
				if secret != "" {
					diagnostics = strings.ReplaceAll(diagnostics, secret, "[REDACTED]")
				}
			}
		}
		return err
	})
	if err != nil {
		t.Fatalf("%v\n%s", err, diagnostics)
	}
}

func disposableAssertWatermarks(t *testing.T, ctx context.Context, db *sql.DB, upstream, fork uint) {
	t.Helper()
	for _, tc := range []struct {
		table string
		want  uint
	}{{"schema_migrations", upstream}, {"fork_schema_migrations", fork}} {
		var count, version int
		var dirty bool
		require.NoError(t, db.QueryRowContext(ctx, "SELECT count(*) FROM "+tc.table).Scan(&count))
		require.Equal(t, 1, count, tc.table)
		require.NoError(t, db.QueryRowContext(ctx, "SELECT version,dirty FROM "+tc.table).Scan(&version, &dirty))
		require.EqualValues(t, tc.want, version, tc.table)
		require.False(t, dirty, tc.table)
		t.Logf("%s=%d dirty=%t", tc.table, version, dirty)
	}
}

func disposableAssertLegacyCQ(t *testing.T, ctx context.Context, db *sql.DB, withSpec bool) {
	t.Helper()
	var question, note string
	var traceMatches bool
	var tenant int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT tenant_id,question,note,trace='["legacy-trace"]'::jsonb FROM ontology_competency_questions WHERE id='legacy-cq'`).Scan(&tenant, &question, &note, &traceMatches))
	require.Equal(t, 700001, tenant)
	require.Equal(t, "legacy question", question)
	require.Equal(t, "preserve legacy note", note)
	require.True(t, traceMatches)
	if withSpec {
		var unconfigured bool
		require.NoError(t, db.QueryRowContext(ctx, `SELECT verification_spec IS NULL FROM ontology_competency_questions WHERE id='legacy-cq'`).Scan(&unconfigured))
		require.True(t, unconfigured, "old CQ must stay unconfigured, not silently become verifiable")
	}
}

func disposableAssertPGSchema(t *testing.T, ctx context.Context, db *sql.DB) {
	t.Helper()
	for _, table := range []string{"tenants", "embeddings", "ontology_domains", "ontology_versions", "ontology_projection_states", "ontology_competency_questions", "ontology_cq_validation_runs", "ontology_action_runs", "ontology_cube_object_mappings", "ontology_cube_read_policies"} {
		var exists bool
		require.NoError(t, db.QueryRowContext(ctx, `SELECT to_regclass('public.' || $1) IS NOT NULL`, table).Scan(&exists))
		require.True(t, exists, table)
	}
	for _, tc := range [][2]string{{"tenants", "default_settings"}, {"ontology_competency_questions", "verification_spec"}, {"ontology_cq_validation_runs", "checks"}, {"ontology_action_runs", "contract"}, {"ontology_versions", "snapshot"}, {"ontology_cube_object_mappings", "definition"}, {"ontology_cube_read_policies", "definition"}} {
		var kind string
		require.NoError(t, db.QueryRowContext(ctx, `SELECT data_type FROM information_schema.columns WHERE table_schema='public' AND table_name=$1 AND column_name=$2`, tc[0], tc[1]).Scan(&kind))
		require.Equal(t, "jsonb", kind, fmt.Sprint(tc))
	}
	// fork 000026 dropped the semantic module's own action table: execution now
	// belongs to the ontology module, and the semantic studio no longer authors it.
	var semanticActions *string
	require.NoError(t, db.QueryRowContext(ctx, `SELECT to_regclass('public.semantic_actions')::text`).Scan(&semanticActions))
	require.Nil(t, semanticActions, "fork 000026 must drop semantic_actions")
	for _, index := range []string{"idx_ontology_cq_runs_history", "ontology_projection_states_pkey", "ontology_projection_states_key_key", "embeddings_search_idx", "embeddings_embedding_idx_3584", "ontology_cube_object_mappings_pkey", "ontology_cube_read_policies_pkey", "idx_ontology_cube_mappings_tenant_domain"} {
		var valid bool
		require.NoError(t, db.QueryRowContext(ctx, `SELECT i.indisvalid AND i.indisready FROM pg_index i JOIN pg_class c ON c.oid=i.indexrelid JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname='public' AND c.relname=$1`, index).Scan(&valid))
		require.True(t, valid, index)
	}
	var history string
	require.NoError(t, db.QueryRowContext(ctx, `SELECT indexdef FROM pg_indexes WHERE schemaname='public' AND indexname='idx_ontology_cq_runs_history'`).Scan(&history))
	require.Contains(t, history, "(tenant_id, domain_id, cq_id, created_at DESC, id DESC)")
	var installed int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM pg_extension WHERE extname IN ('uuid-ossp','vector','pg_trgm','pg_search')`).Scan(&installed))
	require.Equal(t, 4, installed, "full extension-backed migration chain required")
	var searchVersion string
	require.NoError(t, db.QueryRowContext(ctx, `SELECT extversion FROM pg_extension WHERE extname='pg_search'`).Scan(&searchVersion))
	require.Equal(t, "0.25.11", searchVersion)
	rows, err := db.QueryContext(ctx, `SELECT column_name FROM information_schema.columns WHERE table_schema='public' AND table_name='ontology_cq_validation_runs'`)
	require.NoError(t, err)
	defer rows.Close()
	var columns []string
	for rows.Next() {
		var column string
		require.NoError(t, rows.Scan(&column))
		columns = append(columns, column)
	}
	require.NoError(t, rows.Err())
	require.ElementsMatch(t, []string{"id", "tenant_id", "domain_id", "cq_id", "object_id", "spec_hash", "model_version_id", "model_version", "dependency_hash", "status", "error_code", "checks", "sample_rows", "sample_limit", "elapsed_ms", "requested_by", "created_at"}, columns, "CQ evidence schema must remain metadata-only")
}
