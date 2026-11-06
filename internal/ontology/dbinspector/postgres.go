package dbinspector

import (
	"context"
	"fmt"
	"net/url"

	gormpostgres "gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func init() { register(PostgresAdapter{}) }

// PostgresAdapter inspects PostgreSQL (and ParadeDB etc.).
type PostgresAdapter struct{}

// Name returns the connection type this adapter serves.
func (PostgresAdapter) Name() string { return "postgres" }

// DefaultPort returns the default port when the user left it blank.
func (PostgresAdapter) DefaultPort() int { return 5432 }

// Dialector builds the GORM dialector for a stored config.
func (a PostgresAdapter) Dialector(cfg *ConnectionConfig) (gorm.Dialector, error) {
	if cfg.Host == "" || cfg.Database == "" {
		return nil, fmt.Errorf("PostgreSQL 连接需要 host 和 database")
	}
	u := url.URL{Scheme: "postgres", Host: fmt.Sprintf("%s:%d", cfg.Host, cfg.Port)}
	u.User = url.UserPassword(cfg.Username, cfg.Password)
	q := u.Query()
	q.Set("dbname", cfg.Database)
	q.Set("sslmode", cfg.ExtraString("sslmode"))
	q.Set("connect_timeout", "10")
	if schema := cfg.ExtraString("search_path"); schema != "" {
		q.Set("search_path", schema)
	}
	u.RawQuery = q.Encode()
	return gormpostgres.Open(u.String()), nil
}

// ListTables returns user tables (system schemas excluded).
func (a PostgresAdapter) ListTables(ctx context.Context, db *gorm.DB) ([]TableRef, error) {
	var rows []struct {
		Schema  string `gorm:"column:schema"`
		Name    string `gorm:"column:name"`
		Comment string `gorm:"column:comment"`
	}
	err := db.WithContext(ctx).Raw(`
		SELECT t.table_schema AS "schema", t.table_name AS "name",
		       COALESCE(obj_description(c.oid, 'pg_class'), '') AS "comment"
		FROM information_schema.tables t
		JOIN pg_namespace n ON n.nspname = t.table_schema
		JOIN pg_class c ON c.relname = t.table_name AND c.relnamespace = n.oid
		WHERE t.table_type = 'BASE TABLE'
		  AND t.table_schema NOT IN ('pg_catalog', 'information_schema')
		ORDER BY t.table_schema, t.table_name`).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make([]TableRef, 0, len(rows))
	for _, r := range rows {
		out = append(out, TableRef{Schema: r.Schema, Name: r.Name, Comment: cleanComment(r.Comment)})
	}
	return out, nil
}

// ListColumns returns the columns of one table.
func (a PostgresAdapter) ListColumns(ctx context.Context, db *gorm.DB, schema, table string) ([]ColumnSchema, error) {
	var rows []struct {
		ColumnName string `gorm:"column:column_name"`
		DataType   string `gorm:"column:data_type"`
		ColumnType string `gorm:"column:column_type"`
		Comment    string `gorm:"column:comment"`
		IsNullable string `gorm:"column:is_nullable"`
	}
	err := db.WithContext(ctx).Raw(`
		SELECT c.column_name, c.data_type, c.is_nullable,
		       format_type(a.atttypid, a.atttypmod) AS column_type,
		       COALESCE(col_description(a.attrelid, a.attnum), '') AS comment
		FROM information_schema.columns c
		JOIN pg_namespace n ON n.nspname = c.table_schema
		JOIN pg_class cls ON cls.relname = c.table_name AND cls.relnamespace = n.oid
		JOIN pg_attribute a ON a.attrelid = cls.oid AND a.attname = c.column_name
		                   AND a.attnum > 0 AND NOT a.attisdropped
		WHERE c.table_schema = ? AND c.table_name = ?
		ORDER BY c.ordinal_position`, quoteIdent(schema), quoteIdent(table)).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	// primary keys live in a separate catalog query
	pkSet := map[string]bool{}
	var pks []struct {
		ColumnName string `gorm:"column:column_name"`
	}
	err = db.WithContext(ctx).Raw(`
		SELECT kcu.column_name AS column_name
		FROM information_schema.table_constraints tc
		JOIN information_schema.key_column_usage kcu
		  ON tc.constraint_name = kcu.constraint_name
		 AND tc.table_schema = kcu.table_schema
		WHERE tc.constraint_type = 'PRIMARY KEY'
		  AND tc.table_schema = ? AND tc.table_name = ?`,
		quoteIdent(schema), quoteIdent(table)).Scan(&pks).Error
	if err == nil {
		for _, p := range pks {
			pkSet[p.ColumnName] = true
		}
	}
	out := make([]ColumnSchema, 0, len(rows))
	for _, r := range rows {
		out = append(out, ColumnSchema{
			Name:       r.ColumnName,
			DataType:   r.DataType,
			ColumnType: r.ColumnType,
			Comment:    cleanComment(r.Comment),
			PrimaryKey: pkSet[r.ColumnName],
			Nullable:   r.IsNullable == "YES",
		})
	}
	return out, nil
}

// ListForeignKeys returns every declared FK in the schema, grouped by
// constraint and ordered by conkey position so composite keys stay paired.
func (a PostgresAdapter) ListForeignKeys(ctx context.Context, db *gorm.DB, schema string) ([]ForeignKeySchema, error) {
	var rows []struct {
		ConstraintName string `gorm:"column:constraint_name"`
		Schema         string `gorm:"column:schema"`
		Table          string `gorm:"column:table"`
		Column         string `gorm:"column:column"`
		RefSchema      string `gorm:"column:ref_schema"`
		RefTable       string `gorm:"column:ref_table"`
		RefColumn      string `gorm:"column:ref_column"`
	}
	err := db.WithContext(ctx).Raw(`
		SELECT con.conname AS constraint_name,
		       sn.nspname AS schema, s.relname AS table, sa.attname AS column,
		       tn.nspname AS ref_schema, t.relname AS ref_table, ta.attname AS ref_column
		FROM pg_constraint con
		JOIN pg_class s ON s.oid = con.conrelid
		JOIN pg_namespace sn ON sn.oid = s.relnamespace
		JOIN pg_class t ON t.oid = con.confrelid
		JOIN pg_namespace tn ON tn.oid = t.relnamespace
		CROSS JOIN LATERAL unnest(con.conkey, con.confkey) WITH ORDINALITY AS k(attnum, fattnum, ord)
		JOIN pg_attribute sa ON sa.attrelid = con.conrelid AND sa.attnum = k.attnum
		JOIN pg_attribute ta ON ta.attrelid = con.confrelid AND ta.attnum = k.fattnum
		WHERE con.contype = 'f' AND sn.nspname = ?
		ORDER BY s.relname, con.conname, k.ord`, quoteIdent(schema)).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make([]ForeignKeySchema, 0, len(rows))
	index := map[string]int{}
	for _, r := range rows {
		key := r.Schema + "\x00" + r.Table + "\x00" + r.ConstraintName
		if i, ok := index[key]; ok {
			out[i].Columns = append(out[i].Columns, r.Column)
			out[i].RefColumns = append(out[i].RefColumns, r.RefColumn)
			continue
		}
		index[key] = len(out)
		out = append(out, ForeignKeySchema{
			Name: r.ConstraintName, Schema: r.Schema, Table: r.Table,
			Columns: []string{r.Column}, RefSchema: r.RefSchema, RefTable: r.RefTable,
			RefColumns: []string{r.RefColumn},
		})
	}
	return out, nil
}
