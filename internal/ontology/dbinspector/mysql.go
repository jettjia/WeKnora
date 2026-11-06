package dbinspector

import (
	"context"
	"fmt"

	sqlmysql "github.com/go-sql-driver/mysql"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func init() { register(MySQLAdapter{}) }

// MySQLAdapter inspects MySQL / MariaDB. The current database name doubles
// as the schema qualifier.
type MySQLAdapter struct{}

// Name returns the connection type this adapter serves.
func (MySQLAdapter) Name() string { return "mysql" }

// DefaultPort returns the default port when the user left it blank.
func (MySQLAdapter) DefaultPort() int { return 3306 }

// Dialector builds the GORM dialector for a stored config.
func (a MySQLAdapter) Dialector(cfg *ConnectionConfig) (gorm.Dialector, error) {
	if cfg.Host == "" || cfg.Database == "" {
		return nil, fmt.Errorf("MySQL 连接需要 host 和 database")
	}
	dsnCfg := sqlmysql.NewConfig()
	dsnCfg.User = cfg.Username
	dsnCfg.Passwd = cfg.Password
	dsnCfg.Net = "tcp"
	dsnCfg.Addr = fmt.Sprintf("%s:%d", cfg.Host, cfg.Port)
	dsnCfg.DBName = cfg.Database
	dsnCfg.Params = map[string]string{"charset": "utf8mb4", "parseTime": "true", "loc": "UTC"}
	for k, v := range cfg.Extra {
		if s, ok := v.(string); ok && extraKeyAllowed(k) {
			dsnCfg.Params[k] = s
		}
	}
	return mysql.New(mysql.Config{DSN: dsnCfg.FormatDSN()}), nil
}

// ListTables returns user tables from the connected database only.
func (a MySQLAdapter) ListTables(ctx context.Context, db *gorm.DB) ([]TableRef, error) {
	var rows []struct {
		TableSchema  string `gorm:"column:TABLE_SCHEMA"`
		TableName    string `gorm:"column:TABLE_NAME"`
		TableComment string `gorm:"column:TABLE_COMMENT"`
	}

	// 获取当前连接的数据库名
	var dbName string
	db.WithContext(ctx).Raw("SELECT DATABASE()").Scan(&dbName)

	err := db.WithContext(ctx).Raw(`
		SELECT TABLE_SCHEMA, TABLE_NAME, TABLE_COMMENT
		FROM information_schema.tables
		WHERE table_type = 'BASE TABLE'
		  AND table_schema = ?
		ORDER BY TABLE_SCHEMA, TABLE_NAME`, dbName).Scan(&rows).Error
	out := make([]TableRef, 0, len(rows))
	for _, r := range rows {
		out = append(out, TableRef{Schema: r.TableSchema, Name: r.TableName, Comment: cleanComment(r.TableComment)})
	}
	return out, err
}

// ListColumns returns the columns of one table.
func (a MySQLAdapter) ListColumns(ctx context.Context, db *gorm.DB, schema, table string) ([]ColumnSchema, error) {
	var rows []struct {
		ColumnName    string `gorm:"column:COLUMN_NAME"`
		DataType      string `gorm:"column:DATA_TYPE"`
		ColumnType    string `gorm:"column:COLUMN_TYPE"`
		ColumnComment string `gorm:"column:COLUMN_COMMENT"`
		IsNullable    string `gorm:"column:IS_NULLABLE"`
		ColumnKey     string `gorm:"column:COLUMN_KEY"`
	}
	err := db.WithContext(ctx).Raw(`
		SELECT COLUMN_NAME, DATA_TYPE, COLUMN_TYPE, COLUMN_COMMENT, IS_NULLABLE, COLUMN_KEY
		FROM information_schema.columns
		WHERE table_schema = ? AND table_name = ?
		ORDER BY ORDINAL_POSITION`, quoteIdent(schema), quoteIdent(table)).Scan(&rows).Error
	out := make([]ColumnSchema, 0, len(rows))
	for _, r := range rows {
		out = append(out, ColumnSchema{
			Name:       r.ColumnName,
			DataType:   r.DataType,
			ColumnType: r.ColumnType,
			Comment:    cleanComment(r.ColumnComment),
			PrimaryKey: r.ColumnKey == "PRI",
			Nullable:   r.IsNullable == "YES",
		})
	}
	return out, err
}

// ListForeignKeys returns every declared FK in the schema, grouped by
// constraint so composite keys stay one relation.
func (a MySQLAdapter) ListForeignKeys(ctx context.Context, db *gorm.DB, schema string) ([]ForeignKeySchema, error) {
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
		SELECT CONSTRAINT_NAME, TABLE_SCHEMA, TABLE_NAME, COLUMN_NAME,
		       REFERENCED_TABLE_SCHEMA, REFERENCED_TABLE_NAME, REFERENCED_COLUMN_NAME
		FROM information_schema.key_column_usage
		WHERE table_schema = ? AND referenced_table_name IS NOT NULL
		ORDER BY TABLE_NAME, CONSTRAINT_NAME, ORDINAL_POSITION`, quoteIdent(schema)).Scan(&rows).Error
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
