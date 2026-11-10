package dbinspector

import (
	"context"
	"fmt"
	"net/url"

	gormsqlserver "gorm.io/driver/sqlserver"
	"gorm.io/gorm"
)

func init() { register(SQLServerAdapter{}) }

// SQLServerAdapter inspects Microsoft SQL Server via INFORMATION_SCHEMA.
type SQLServerAdapter struct{}

// Name returns the connection type this adapter serves.
func (SQLServerAdapter) Name() string { return "sqlserver" }

// DefaultPort returns the default port when the user left it blank.
func (SQLServerAdapter) DefaultPort() int { return 1433 }

// Dialector builds the GORM dialector for a stored config.
func (a SQLServerAdapter) Dialector(cfg *ConnectionConfig) (gorm.Dialector, error) {
	if cfg.Host == "" || cfg.Database == "" {
		return nil, fmt.Errorf("SQL Server 连接需要 host 和 database")
	}
	u := url.URL{
		Scheme: "sqlserver",
		Host:   fmt.Sprintf("%s:%d", cfg.Host, cfg.Port),
	}
	u.User = url.UserPassword(cfg.Username, cfg.Password)
	q := u.Query()
	q.Set("database", cfg.Database)
	u.RawQuery = q.Encode()
	return gormsqlserver.Open(u.String()), nil
}

// ListTables returns user tables (system schemas excluded).
func (a SQLServerAdapter) ListTables(ctx context.Context, db *gorm.DB) ([]TableRef, error) {
	var rows []TableRef
	err := db.WithContext(ctx).Raw(`
		SELECT TABLE_SCHEMA AS "schema", TABLE_NAME AS "name"
		FROM INFORMATION_SCHEMA.TABLES
		WHERE TABLE_TYPE = 'BASE TABLE'
		  AND TABLE_SCHEMA NOT IN ('sys', 'guest', 'INFORMATION_SCHEMA', 'db_owner', 'db_datareader', 'db_datawriter')
		ORDER BY TABLE_SCHEMA, TABLE_NAME`).Scan(&rows).Error
	return rows, err
}

// ListColumns returns the columns of one table. SQL Server needs a join for the
// full physical type, and extended properties carry the column comment.
func (a SQLServerAdapter) ListColumns(ctx context.Context, db *gorm.DB, schema, table string) ([]ColumnSchema, error) {
	var rows []struct {
		ColumnName    string `gorm:"column:COLUMN_NAME"`
		DataType      string `gorm:"column:DATA_TYPE"`
		ColumnType    string `gorm:"column:COLUMN_TYPE"`
		CharacterMax  *int64 `gorm:"column:CHARACTER_MAXIMUM_LENGTH"`
		NumericPrec   *int64 `gorm:"column:NUMERIC_PRECISION"`
		NumericScale  *int64 `gorm:"column:NUMERIC_SCALE"`
		DatetimePrec  *int64 `gorm:"column:DATETIME_PRECISION"`
		ColumnComment string `gorm:"column:COLUMN_COMMENT"`
		IsNullable    string `gorm:"column:IS_NULLABLE"`
	}
	// sys.extended_properties holds MS_Description, the documented comment
	// slot. The join is on major_id/column_id of this exact table.
	err := db.WithContext(ctx).Raw(`
		SELECT c.COLUMN_NAME, c.DATA_TYPE,
		       COALESCE(CAST(ep.value AS NVARCHAR(512)), '') AS COLUMN_COMMENT,
		       c.CHARACTER_MAXIMUM_LENGTH, c.NUMERIC_PRECISION, c.NUMERIC_SCALE,
		       c.DATETIME_PRECISION, c.IS_NULLABLE
		FROM INFORMATION_SCHEMA.COLUMNS c
		LEFT JOIN sys.extended_properties ep
		       ON ep.major_id = OBJECT_ID(QUOTENAME(c.TABLE_SCHEMA) + '.' + QUOTENAME(c.TABLE_NAME))
		      AND ep.minor_id = COLUMNPROPERTY(OBJECT_ID(QUOTENAME(c.TABLE_SCHEMA) + '.' + QUOTENAME(c.TABLE_NAME)), c.COLUMN_NAME, 'ColumnId')
		      AND ep.name = 'MS_Description'
		      AND ep.class = 1
		WHERE c.TABLE_SCHEMA = ? AND c.TABLE_NAME = ?
		ORDER BY c.ORDINAL_POSITION`, quoteIdent(schema), quoteIdent(table)).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	pkSet := map[string]bool{}
	var pks []struct {
		ColumnName string `gorm:"column:COLUMN_NAME"`
	}
	err = db.WithContext(ctx).Raw(`
		SELECT ku.COLUMN_NAME AS COLUMN_NAME
		FROM INFORMATION_SCHEMA.TABLE_CONSTRAINTS tc
		JOIN INFORMATION_SCHEMA.KEY_COLUMN_USAGE ku
		  ON tc.CONSTRAINT_NAME = ku.CONSTRAINT_NAME
		 AND tc.TABLE_SCHEMA = ku.TABLE_SCHEMA
		WHERE tc.CONSTRAINT_TYPE = 'PRIMARY KEY'
		  AND tc.TABLE_SCHEMA = ? AND tc.TABLE_NAME = ?`,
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
			ColumnType: sqlServerColumnType(r.DataType, r.CharacterMax, r.NumericPrec, r.NumericScale, r.DatetimePrec),
			Comment:    cleanComment(r.ColumnComment),
			PrimaryKey: pkSet[r.ColumnName],
			Nullable:   r.IsNullable == "YES",
		})
	}
	return out, nil
}

// sqlServerColumnType renders the full physical type from INFORMATION_SCHEMA
// parts. SQL Server reports no COLUMN_TYPE, so size/precision must be rebuilt
// exactly as the DDL declares it (varchar(64), decimal(10,2), datetime2(3)).
func sqlServerColumnType(dataType string, charMax, precision, scale, datetimePrec *int64) string {
	switch dataType {
	case "char", "varchar", "nchar", "nvarchar", "binary", "varbinary":
		switch {
		case charMax == nil:
			return dataType
		case *charMax < 0: // MAX
			return dataType + "(max)"
		default:
			return fmt.Sprintf("%s(%d)", dataType, *charMax)
		}
	case "decimal", "numeric":
		if precision == nil || scale == nil {
			return dataType
		}
		return fmt.Sprintf("%s(%d,%d)", dataType, *precision, *scale)
	case "datetime2", "datetimeoffset", "time":
		if datetimePrec == nil {
			return dataType
		}
		return fmt.Sprintf("%s(%d)", dataType, *datetimePrec)
	default:
		return dataType
	}
}

// ListForeignKeys returns every declared FK in the schema, grouped by
// constraint and ordered by key position so composite keys stay paired.
func (a SQLServerAdapter) ListForeignKeys(ctx context.Context, db *gorm.DB, schema string) ([]ForeignKeySchema, error) {
	var rows []struct {
		ConstraintName string `gorm:"column:CONSTRAINT_NAME"`
		TableSchema    string `gorm:"column:TABLE_SCHEMA"`
		TableName      string `gorm:"column:TABLE_NAME"`
		ColumnName     string `gorm:"column:COLUMN_NAME"`
		RefSchema      string `gorm:"column:REFERENCED_TABLE_SCHEMA"`
		RefTable       string `gorm:"column:REFERENCED_TABLE_NAME"`
		RefColumn      string `gorm:"column:REFERENCED_COLUMN_NAME"`
	}
	err := db.WithContext(ctx).Raw(`
		SELECT fk.name AS CONSTRAINT_NAME,
		       OBJECT_SCHEMA_NAME(fk.parent_object_id) AS TABLE_SCHEMA,
		       OBJECT_NAME(fk.parent_object_id) AS TABLE_NAME,
		       COL_NAME(fkc.parent_object_id, fkc.parent_column_id) AS COLUMN_NAME,
		       OBJECT_SCHEMA_NAME(fk.referenced_object_id) AS REFERENCED_TABLE_SCHEMA,
		       OBJECT_NAME(fk.referenced_object_id) AS REFERENCED_TABLE_NAME,
		       COL_NAME(fkc.referenced_object_id, fkc.referenced_column_id) AS REFERENCED_COLUMN_NAME
		FROM sys.foreign_keys fk
		JOIN sys.foreign_key_columns fkc ON fkc.constraint_object_id = fk.object_id
		WHERE OBJECT_SCHEMA_NAME(fk.parent_object_id) = ?
		ORDER BY TABLE_NAME, CONSTRAINT_NAME, fkc.constraint_column_id`, quoteIdent(schema)).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make([]ForeignKeySchema, 0, len(rows))
	index := map[string]int{}
	for _, r := range rows {
		key := r.TableSchema + "\x00" + r.TableName + "\x00" + r.ConstraintName
		if i, ok := index[key]; ok {
			out[i].Columns = append(out[i].Columns, r.ColumnName)
			out[i].RefColumns = append(out[i].RefColumns, r.RefColumn)
			continue
		}
		index[key] = len(out)
		out = append(out, ForeignKeySchema{
			Name: r.ConstraintName, Schema: r.TableSchema, Table: r.TableName,
			Columns: []string{r.ColumnName}, RefSchema: r.RefSchema, RefTable: r.RefTable,
			RefColumns: []string{r.RefColumn},
		})
	}
	return out, nil
}
