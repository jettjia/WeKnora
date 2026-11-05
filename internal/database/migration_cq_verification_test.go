package database

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCQVerificationMigrationPreservesLegacyAndRollsBack(t *testing.T) {
	root := sqliteRepoRoot(t)
	db := openSQLiteDB(t, filepath.Join(t.TempDir(), "cq-migration.db"))
	_, err := db.Exec(`CREATE TABLE ontology_competency_questions (id VARCHAR(36) PRIMARY KEY, tenant_id INTEGER, question TEXT); INSERT INTO ontology_competency_questions VALUES ('old', 7, 'legacy question')`)
	require.NoError(t, err)
	up, err := os.ReadFile(filepath.Join(root, "migrations", "fork-sqlite", "000024_cq_verification.up.sql"))
	require.NoError(t, err)
	_, err = db.Exec(string(up))
	require.NoError(t, err)
	require.True(t, sqliteColumnExists(t, db, "ontology_competency_questions", "verification_spec"))
	require.True(t, sqliteIndexExists(t, db, "idx_ontology_cq_runs_history"))
	var question string
	var spec any
	require.NoError(t, db.QueryRow(`SELECT question, verification_spec FROM ontology_competency_questions WHERE id='old'`).Scan(&question, &spec))
	require.Equal(t, "legacy question", question)
	require.Nil(t, spec, "old questions must remain unconfigured")
	_, err = db.Exec(`INSERT INTO ontology_cq_validation_runs (id,tenant_id,domain_id,cq_id,status) VALUES ('run',7,'domain','old','passed')`)
	require.NoError(t, err)
	var columns []string
	rows, err := db.Query(`PRAGMA table_info(ontology_cq_validation_runs)`)
	require.NoError(t, err)
	for rows.Next() {
		var cid, notNull, pk int
		var name, kind string
		var defaultValue any
		require.NoError(t, rows.Scan(&cid, &name, &kind, &notNull, &defaultValue, &pk))
		columns = append(columns, name)
	}
	require.NoError(t, rows.Err())
	require.NoError(t, rows.Close())
	require.ElementsMatch(t, []string{"id", "tenant_id", "domain_id", "cq_id", "object_id", "spec_hash", "model_version_id", "model_version", "dependency_hash", "status", "error_code", "checks", "sample_rows", "sample_limit", "elapsed_ms", "requested_by", "created_at"}, columns, "metadata-only evidence must not gain business rows/SQL/filter columns")
	pg, err := os.ReadFile(filepath.Join(root, "migrations", "fork", "000024_cq_verification.up.sql"))
	require.NoError(t, err)
	for _, column := range columns {
		require.Contains(t, string(pg), column)
	}
	require.Contains(t, string(pg), "verification_spec JSONB")
	down, err := os.ReadFile(filepath.Join(root, "migrations", "fork-sqlite", "000024_cq_verification.down.sql"))
	require.NoError(t, err)
	_, err = db.Exec(string(down))
	require.NoError(t, err)
	require.False(t, sqliteTableExists(t, db, "ontology_cq_validation_runs"))
	require.False(t, sqliteColumnExists(t, db, "ontology_competency_questions", "verification_spec"))
	require.NoError(t, db.QueryRow(`SELECT question FROM ontology_competency_questions WHERE id='old'`).Scan(&question))
	require.Equal(t, "legacy question", question)
	pgDown, err := os.ReadFile(filepath.Join(root, "migrations", "fork", "000024_cq_verification.down.sql"))
	require.NoError(t, err)
	require.Equal(t, strings.TrimSpace(string(down)), strings.TrimSpace(string(pgDown)))
}
