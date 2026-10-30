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

// ListTables returns user tables (system schemas excluded).
func (a MySQLAdapter) ListTables(ctx context.Context, db *gorm.DB) ([]TableRef, error) {
	var rows []struct {
		TableSchema string `gorm:"column:TABLE_SCHEMA"`
		TableName   string `gorm:"column:TABLE_NAME"`
	}
	// Scope to the connection's own database. Without this predicate the
	// inspector counts every schema the account can see, so four connections
	// to four databases all report the same total (and the mapped ratio uses
	// the wrong denominator).
	var current string
	if err := db.WithContext(ctx).Raw("SELECT DATABASE()").Scan(&current).Error; err != nil {
		return nil, err
	}
	if current == "" {
		return nil, fmt.Errorf("MySQL 连接缺少 database，无法确定 schema")
	}
	err := db.WithContext(ctx).Raw(`
		SELECT TABLE_SCHEMA, TABLE_NAME
		FROM information_schema.tables
		WHERE table_type = 'BASE TABLE'
		  AND table_schema = ?
		ORDER BY TABLE_SCHEMA, TABLE_NAME`, current).Scan(&rows).Error
	out := make([]TableRef, 0, len(rows))
	for _, r := range rows {
		out = append(out, TableRef{Schema: r.TableSchema, Name: r.TableName})
	}
	return out, err
}

// ListColumns returns the columns of one table.
func (a MySQLAdapter) ListColumns(ctx context.Context, db *gorm.DB, schema, table string) ([]ColumnSchema, error) {
	var rows []struct {
		ColumnName string `gorm:"column:COLUMN_NAME"`
		DataType   string `gorm:"column:DATA_TYPE"`
		IsNullable string `gorm:"column:IS_NULLABLE"`
		ColumnKey  string `gorm:"column:COLUMN_KEY"`
	}
	err := db.WithContext(ctx).Raw(`
		SELECT COLUMN_NAME, DATA_TYPE, IS_NULLABLE, COLUMN_KEY
		FROM information_schema.columns
		WHERE table_schema = ? AND table_name = ?
		ORDER BY ORDINAL_POSITION`, quoteIdent(schema), quoteIdent(table)).Scan(&rows).Error
	out := make([]ColumnSchema, 0, len(rows))
	for _, r := range rows {
		out = append(out, ColumnSchema{
			Name:       r.ColumnName,
			DataType:   r.DataType,
			PrimaryKey: r.ColumnKey == "PRI",
			Nullable:   r.IsNullable == "YES",
		})
	}
	return out, err
}
