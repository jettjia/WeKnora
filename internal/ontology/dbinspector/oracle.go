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
// Oracle 12c/19c. The connection's Database field carries the service name
// (often a PDB name), not a schema.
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

// ListTables returns base tables in the connection's current schema, with
// table comments when Oracle exposes them.
func (a OracleAdapter) ListTables(ctx context.Context, db *gorm.DB) ([]TableRef, error) {
	owner, err := oracleCurrentSchema(ctx, db)
	if err != nil {
		return nil, err
	}
	var rows []struct {
		Schema  string `gorm:"column:schema"`
		Name    string `gorm:"column:name"`
		Comment string `gorm:"column:comment"`
	}
	err = db.WithContext(ctx).Raw(`
		SELECT t.owner AS "schema", t.table_name AS "name",
		       COALESCE(c.comments, '') AS "comment"
		FROM all_tables t
		LEFT JOIN all_tab_comments c
		  ON c.owner = t.owner
		 AND c.table_name = t.table_name
		 AND c.table_type = 'TABLE'
		WHERE t.owner = ?
		  AND t.secondary = 'N'
		  AND t.temporary = 'N'
		  AND t.nested = 'NO'
		ORDER BY t.table_name`, owner).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make([]TableRef, 0, len(rows))
	for _, row := range rows {
		out = append(out, TableRef{
			Schema:  row.Schema,
			Name:    row.Name,
			Comment: cleanComment(row.Comment),
		})
	}
	return out, nil
}

// ListColumns returns the columns of one table, including comments and the
// full physical type when available.
func (a OracleAdapter) ListColumns(ctx context.Context, db *gorm.DB, schema, table string) ([]ColumnSchema, error) {
	owner := strings.TrimSpace(schema)
	if owner == "" {
		var err error
		if owner, err = oracleCurrentSchema(ctx, db); err != nil {
			return nil, err
		}
	}
	var rows []struct {
		ColumnName    string  `gorm:"column:column_name"`
		DataType      string  `gorm:"column:data_type"`
		DataPrecision *int64  `gorm:"column:data_precision"`
		DataScale     *int64  `gorm:"column:data_scale"`
		CharLength    *int64  `gorm:"column:char_length"`
		CharUsed      *string `gorm:"column:char_used"`
		Comment       string  `gorm:"column:comment"`
		Nullable      string  `gorm:"column:nullable"`
	}
	err := db.WithContext(ctx).Raw(`
		SELECT c.column_name, c.data_type, c.data_precision, c.data_scale,
		       c.char_length, c.char_used,
		       COALESCE(cc.comments, '') AS comment,
		       c.nullable
		FROM all_tab_columns c
		LEFT JOIN all_col_comments cc
		  ON cc.owner = c.owner
		 AND cc.table_name = c.table_name
		 AND cc.column_name = c.column_name
		WHERE c.owner = ? AND c.table_name = ?
		ORDER BY c.column_id`, owner, strings.TrimSpace(table)).Scan(&rows).Error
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
			ColumnType: oracleColumnType(row.DataType, row.DataPrecision, row.DataScale, row.CharLength, row.CharUsed),
			Comment:    cleanComment(row.Comment),
			PrimaryKey: pkSet[row.ColumnName],
			Nullable:   row.Nullable == "Y",
		})
	}
	return out, nil
}

// ListForeignKeys returns all declared foreign-key constraints in one schema,
// preserving composite-key column order.
func (a OracleAdapter) ListForeignKeys(ctx context.Context, db *gorm.DB, schema string) ([]ForeignKeySchema, error) {
	owner := strings.TrimSpace(schema)
	if owner == "" {
		var err error
		if owner, err = oracleCurrentSchema(ctx, db); err != nil {
			return nil, err
		}
	}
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
		SELECT c.constraint_name, c.owner AS "schema", c.table_name AS "table",
		       cols.column_name AS "column",
		       ref.owner AS ref_schema, ref.table_name AS ref_table,
		       refcols.column_name AS ref_column
		FROM all_constraints c
		JOIN all_cons_columns cols
		  ON cols.owner = c.owner
		 AND cols.constraint_name = c.constraint_name
		JOIN all_constraints ref
		  ON ref.owner = c.r_owner
		 AND ref.constraint_name = c.r_constraint_name
		JOIN all_cons_columns refcols
		  ON refcols.owner = ref.owner
		 AND refcols.constraint_name = ref.constraint_name
		 AND refcols.position = cols.position
		WHERE c.owner = ?
		  AND c.constraint_type = 'R'
		ORDER BY c.table_name, c.constraint_name, cols.position`, owner).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make([]ForeignKeySchema, 0)
	index := map[string]int{}
	for _, row := range rows {
		key := row.Schema + "\x00" + row.Table + "\x00" + row.ConstraintName
		if i, ok := index[key]; ok {
			out[i].Columns = append(out[i].Columns, row.Column)
			out[i].RefColumns = append(out[i].RefColumns, row.RefColumn)
			continue
		}
		index[key] = len(out)
		out = append(out, ForeignKeySchema{
			Name:       row.ConstraintName,
			Schema:     row.Schema,
			Table:      row.Table,
			Columns:    []string{row.Column},
			RefSchema:  row.RefSchema,
			RefTable:   row.RefTable,
			RefColumns: []string{row.RefColumn},
		})
	}
	return out, nil
}

// oracleCurrentSchema resolves the session's CURRENT_SCHEMA. Metadata queries
// are deliberately owner-scoped so a shared database account does not leak
// other schemas it can read.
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

// oracleColumnType reconstructs the full physical type for the snapshot diff.
// Oracle's ALL_TAB_COLUMNS exposes length/precision separately.
func oracleColumnType(dataType string, precision, scale, charLength *int64, charUsed *string) string {
	if dataType == "" {
		return ""
	}
	switch strings.ToUpper(strings.TrimSpace(dataType)) {
	case "NUMBER":
		if precision == nil {
			return dataType
		}
		if scale == nil || *scale == 0 {
			return fmt.Sprintf("%s(%d)", dataType, *precision)
		}
		return fmt.Sprintf("%s(%d,%d)", dataType, *precision, *scale)
	case "VARCHAR2", "NVARCHAR2", "CHAR", "NCHAR":
		if charLength == nil {
			return dataType
		}
		unit := "BYTE"
		if charUsed != nil && strings.ToUpper(*charUsed) == "C" {
			unit = "CHAR"
		}
		return fmt.Sprintf("%s(%d %s)", dataType, *charLength, unit)
	default:
		return dataType
	}
}
