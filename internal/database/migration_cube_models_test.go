package database

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCubeModelsMigrationPreservesLegacyAndRollsBack(t *testing.T) {
	root := sqliteRepoRoot(t)
	db := openSQLiteDB(t, filepath.Join(t.TempDir(), "cube-migration.db"))
	_, err := db.Exec(`CREATE TABLE ontology_objects (id TEXT PRIMARY KEY, tenant_id INTEGER, domain_id TEXT, name TEXT); CREATE TABLE ontology_attributes (id TEXT PRIMARY KEY, object_id TEXT, bind TEXT); CREATE TABLE ontology_competency_questions (id TEXT PRIMARY KEY, verification_spec TEXT); INSERT INTO ontology_objects VALUES ('old',7,'domain','legacy object'); INSERT INTO ontology_attributes VALUES ('id','old','source.records.id'); INSERT INTO ontology_competency_questions VALUES ('cq',NULL)`)
	require.NoError(t, err)
	up, err := os.ReadFile(filepath.Join(root, "migrations/fork-sqlite/000025_ontology_cube_models.up.sql"))
	require.NoError(t, err)
	_, err = db.Exec(string(up))
	require.NoError(t, err)
	for table, expected := range map[string][]string{
		"ontology_cube_object_mappings": {"object_id", "tenant_id", "domain_id", "definition", "created_at", "updated_at"},
		"ontology_cube_read_policies":   {"tenant_id", "object_id", "user_id", "definition", "created_at", "updated_at"},
	} {
		require.True(t, sqliteTableExists(t, db, table))
		rows, err := db.Query(`SELECT name FROM pragma_table_info(?)`, table)
		require.NoError(t, err)
		var columns []string
		for rows.Next() {
			var column string
			require.NoError(t, rows.Scan(&column))
			columns = append(columns, column)
		}
		require.NoError(t, rows.Err())
		require.NoError(t, rows.Close())
		require.ElementsMatch(t, expected, columns)
		var count int
		require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM `+table).Scan(&count))
		require.Zero(t, count, "legacy definitions must not invent Cube opt-ins or principal policies")
	}
	require.True(t, sqliteIndexExists(t, db, "idx_ontology_cube_mappings_tenant_domain"))
	mapping := `{"primaryKeyAttributeIds":["id"],"metrics":[],"joins":[]}`
	policy := `{"format":1,"attributeIds":["id"],"metricIds":[],"allowAll":true,"filters":[]}`
	_, err = db.Exec(`INSERT INTO ontology_cube_object_mappings (object_id,tenant_id,domain_id,definition) VALUES ('old',7,'domain',?)`, mapping)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO ontology_cube_object_mappings (object_id,tenant_id,domain_id,definition) VALUES ('old',7,'domain',?)`, mapping)
	require.Error(t, err, "same tenant/object cannot acquire multiple mappings")
	_, err = db.Exec(`INSERT INTO ontology_cube_object_mappings (object_id,tenant_id,domain_id,definition) VALUES ('old',8,'domain',?)`, mapping)
	require.NoError(t, err, "mapping identity includes tenant")
	_, err = db.Exec(`INSERT INTO ontology_cube_read_policies (tenant_id,object_id,user_id,definition) VALUES (7,'old','reader',?)`, policy)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO ontology_cube_read_policies (tenant_id,object_id,user_id,definition) VALUES (7,'old','reader',?)`, policy)
	require.Error(t, err, "policies require unique tenant/object/principal identity")
	_, err = db.Exec(`INSERT INTO ontology_cube_read_policies (tenant_id,object_id,user_id,definition) VALUES (7,'old','another-reader',?), (8,'old','reader',?)`, policy, policy)
	require.NoError(t, err)
	var stored, created, updated string
	require.NoError(t, db.QueryRow(`SELECT definition,created_at,updated_at FROM ontology_cube_object_mappings WHERE tenant_id=7 AND object_id='old'`).Scan(&stored, &created, &updated))
	require.JSONEq(t, mapping, stored)
	require.NotEmpty(t, created)
	require.NotEmpty(t, updated)
	down, err := os.ReadFile(filepath.Join(root, "migrations/fork-sqlite/000025_ontology_cube_models.down.sql"))
	require.NoError(t, err)
	_, err = db.Exec(string(down))
	require.NoError(t, err)
	for _, table := range []string{"ontology_cube_object_mappings", "ontology_cube_read_policies"} {
		require.False(t, sqliteTableExists(t, db, table))
	}
	var name, bind string
	var verification any
	require.NoError(t, db.QueryRow(`SELECT name FROM ontology_objects WHERE id='old'`).Scan(&name))
	require.Equal(t, "legacy object", name)
	require.NoError(t, db.QueryRow(`SELECT bind FROM ontology_attributes WHERE id='id'`).Scan(&bind))
	require.Equal(t, "source.records.id", bind)
	require.NoError(t, db.QueryRow(`SELECT verification_spec FROM ontology_competency_questions WHERE id='cq'`).Scan(&verification))
	require.Nil(t, verification)
	_, err = db.Exec(string(up))
	require.NoError(t, err, "migration must reapply after exact down")
}

func TestCubeModelsPostgresMigrationContract(t *testing.T) {
	root := sqliteRepoRoot(t)
	pg, err := os.ReadFile(filepath.Join(root, "migrations/fork/000025_ontology_cube_models.up.sql"))
	require.NoError(t, err)
	sql := string(pg)
	for _, contract := range []string{
		"CREATE TABLE ontology_cube_object_mappings", "CREATE TABLE ontology_cube_read_policies",
		"object_id VARCHAR(36) NOT NULL", "tenant_id BIGINT NOT NULL", "domain_id VARCHAR(36) NOT NULL", "user_id VARCHAR(64) NOT NULL",
		"definition JSONB NOT NULL", "created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP", "updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP",
		"PRIMARY KEY (object_id, tenant_id)", "PRIMARY KEY (tenant_id, object_id, user_id)", "ontology_cube_object_mappings(tenant_id, domain_id)",
	} {
		require.Contains(t, sql, contract)
	}
	require.Equal(t, 2, strings.Count(sql, "definition JSONB NOT NULL"))
	for _, forbidden := range []string{"INSERT INTO", "ALTER TABLE ontology_objects", "ALTER TABLE ontology_attributes", "password", "api_key", "compiled", "ready"} {
		require.NotContains(t, sql, forbidden)
	}
	pgDown, err := os.ReadFile(filepath.Join(root, "migrations/fork/000025_ontology_cube_models.down.sql"))
	require.NoError(t, err)
	sqliteDown, err := os.ReadFile(filepath.Join(root, "migrations/fork-sqlite/000025_ontology_cube_models.down.sql"))
	require.NoError(t, err)
	require.Equal(t, strings.TrimSpace(string(sqliteDown)), strings.TrimSpace(string(pgDown)))
	require.Equal(t, "DROP TABLE IF EXISTS ontology_cube_read_policies;\nDROP TABLE IF EXISTS ontology_cube_object_mappings;", strings.TrimSpace(string(pgDown)))
}
