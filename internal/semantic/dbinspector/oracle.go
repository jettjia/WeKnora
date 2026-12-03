package dbinspector

import (
	"context"
	"fmt"
	"strings"

	oracle "github.com/godoes/gorm-oracle"
	"gorm.io/gorm"
)

func init() { register(OracleAdapter{}) }

// OracleAdapter implements guided connection testing and schema browsing for
// Oracle 12c/19c.  Connection's Database field carries the service name (often a
// PDB name), matching Cube's OracleDriver's `db` field.
type OracleAdapter struct{}

// Name returns the connection type this adapter serves.
func (OracleAdapter) Name() string { return "oracle" }

// DefaultPort returns the default port when the user left it blank.
func (OracleAdapter) DefaultPort() int { return 1521 }

// Dialector builds the GORM dialector for a stored config.
func (a OracleAdapter) Dialector(cfg *ConnectionConfig) (gorm.Dialector, error) {
	if cfg == nil || cfg.Host == "" || cfg.Database == "" {
		return nil, fmt.Errorf("Oracle 连接需要 host 和服务名(PDB)")
	}
	port := cfg.Port
	if port == 0 {
		port = a.DefaultPort()
	}
	options := map[string]string{"SSL": "false"}
	if ssl := cfg.ExtraString("ssl"); ssl != "" {
		options["SSL"] = ssl
	}
	return oracle.New(oracle.Config{
		DSN:                     oracle.BuildUrl(cfg.Host, port, cfg.Database, cfg.Username, cfg.Password, options),
		IgnoreCase:              false,
		NamingCaseSensitive:     true,
		VarcharSizeIsCharLength: true,
	}), nil
}

// ListTables returns base tables visible in the connection's current schema.
func (a OracleAdapter) ListTables(ctx context.Context, db *gorm.DB) ([]TableRef, error) {
	owner, err := oracleCurrentSchema(ctx, db)
	if err != nil {
		return nil, err
	}
	var rows []TableRef
	err = db.WithContext(ctx).Raw(`
		SELECT owner AS "schema", table_name AS "name"
		FROM all_tables
		WHERE owner = ?
		ORDER BY table_name`, owner).Scan(&rows).Error
	return rows, err
}

// ListColumns returns the columns of one table.
func (a OracleAdapter) ListColumns(ctx context.Context, db *gorm.DB, schema, table string) ([]ColumnSchema, error) {
	owner := strings.TrimSpace(schema)
	if owner == "" {
		var err error
		if owner, err = oracleCurrentSchema(ctx, db); err != nil {
			return nil, err
		}
	}
	var rows []struct {
		ColumnName string `gorm:"column:column_name"`
		DataType   string `gorm:"column:data_type"`
		Nullable   string `gorm:"column:nullable"`
	}
	err := db.WithContext(ctx).Raw(`
		SELECT column_name, data_type, nullable
		FROM all_tab_columns
		WHERE owner = ? AND table_name = ?
		ORDER BY column_id`, owner, strings.TrimSpace(table)).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	pkSet := map[string]bool{}
	var pks []struct {
		ColumnName string `gorm:"column:column_name"`
	}
	err = db.WithContext(ctx).Raw(`
		SELECT acc.column_name AS column_name
		FROM all_constraints ac
		JOIN all_cons_columns acc
		  ON ac.owner = acc.owner
		 AND ac.constraint_name = acc.constraint_name
		WHERE ac.owner = ?
		  AND ac.table_name = ?
		  AND ac.constraint_type = 'P'`,
		owner, strings.TrimSpace(table)).Scan(&pks).Error
	if err == nil {
		for _, pk := range pks {
			pkSet[pk.ColumnName] = true
		}
	}
	out := make([]ColumnSchema, 0, len(rows))
	for _, row := range rows {
		out = append(out, ColumnSchema{
			Name:       row.ColumnName,
			DataType:   row.DataType,
			PrimaryKey: pkSet[row.ColumnName],
			Nullable:   row.Nullable == "Y",
		})
	}
	return out, nil
}

// oracleCurrentSchema resolves the session's current schema before querying
// metadata.  Oracle reports tables and columns in the user's schema, so this
// keeps the browsing result scoped to the selected database user instead of
// leaking other schemas the account can see.
func oracleCurrentSchema(ctx context.Context, db *gorm.DB) (string, error) {
	var owner string
	err := db.WithContext(ctx).Raw(
		`SELECT SYS_CONTEXT('USERENV', 'CURRENT_SCHEMA') FROM dual`).Scan(&owner).Error
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(owner) == "" {
		return "", fmt.Errorf("Oracle 连接未返回当前 schema")
	}
	return strings.TrimSpace(owner), nil
}
