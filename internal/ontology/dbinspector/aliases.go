package dbinspector

import (
	"context"

	"gorm.io/gorm"
)

// 协议兼容别名(§5.2 步骤① 折叠组):MariaDB / TiDB / OceanBase / Doris 全部走
// MySQL 协议,零成本接入。注册为独立类型名,添加连接向导里即可直接选择。

func init() {
	ports := map[string]int{"mariadb": 3306, "tidb": 4000, "oceanbase": 2881, "doris": 9030}
	for alias, port := range ports {
		register(aliasAdapter{name: alias, port: port, inner: MySQLAdapter{}})
	}
}

// aliasAdapter re-uses the MySQL wire protocol under a compatibility name.
type aliasAdapter struct {
	name  string
	port  int
	inner MySQLAdapter
}

func (a aliasAdapter) Name() string     { return a.name }
func (a aliasAdapter) DefaultPort() int { return a.port }
func (a aliasAdapter) Dialector(cfg *ConnectionConfig) (gorm.Dialector, error) {
	return a.inner.Dialector(cfg)
}
func (a aliasAdapter) ListTables(ctx context.Context, db *gorm.DB) ([]TableRef, error) {
	return a.inner.ListTables(ctx, db)
}
func (a aliasAdapter) ListColumns(ctx context.Context, db *gorm.DB, schema, table string) ([]ColumnSchema, error) {
	return a.inner.ListColumns(ctx, db, schema, table)
}
func (a aliasAdapter) ListForeignKeys(ctx context.Context, db *gorm.DB, schema string) ([]ForeignKeySchema, error) {
	return a.inner.ListForeignKeys(ctx, db, schema)
}
