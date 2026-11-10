package dbinspector

import (
	"context"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"
	gormmysql "gorm.io/driver/mysql"
	gormpostgres "gorm.io/driver/postgres"
	gormsqlserver "gorm.io/driver/sqlserver"
	"gorm.io/gorm"
)

func mysqlMockDB(t *testing.T) (*gorm.DB, sqlmock.Sqlmock) {
	t.Helper()
	sqlDB, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherRegexp))
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	db, err := gorm.Open(gormmysql.New(gormmysql.Config{
		Conn: sqlDB, SkipInitializeWithVersion: true,
	}), &gorm.Config{})
	require.NoError(t, err)
	return db, mock
}

func postgresMockDB(t *testing.T) (*gorm.DB, sqlmock.Sqlmock) {
	t.Helper()
	sqlDB, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherRegexp))
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	db, err := gorm.Open(gormpostgres.New(gormpostgres.Config{
		Conn: sqlDB, PreferSimpleProtocol: true,
	}), &gorm.Config{})
	require.NoError(t, err)
	return db, mock
}

func TestMySQLListColumnsCarriesCommentAndFullType(t *testing.T) {
	db, mock := mysqlMockDB(t)
	mock.ExpectQuery(`COLUMN_COMMENT[\s\S]*FROM information_schema\.columns`).
		WithArgs("demo", "orders").
		WillReturnRows(sqlmock.NewRows([]string{"COLUMN_NAME", "DATA_TYPE", "COLUMN_TYPE", "COLUMN_COMMENT", "IS_NULLABLE", "COLUMN_KEY"}).
			AddRow("id", "bigint", "bigint", "", "NO", "PRI").
			AddRow("amount", "decimal", "decimal(10,2)", "订单金额", "YES", "").
			AddRow("note", "varchar", "varchar(64)", "  多行\n注释  ", "YES", ""))

	cols, err := MySQLAdapter{}.ListColumns(context.Background(), db, "demo", "orders")
	require.NoError(t, err)
	require.Len(t, cols, 3)
	require.Equal(t, ColumnSchema{Name: "id", DataType: "bigint", ColumnType: "bigint", PrimaryKey: true}, cols[0])
	require.Equal(t, "decimal(10,2)", cols[1].ColumnType)
	require.Equal(t, "订单金额", cols[1].Comment)
	require.Equal(t, "多行 注释", cols[2].Comment)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestMySQLListForeignKeysGroupsCompositeConstraints(t *testing.T) {
	db, mock := mysqlMockDB(t)
	mock.ExpectQuery(`FROM information_schema\.key_column_usage[\s\S]*referenced_table_name IS NOT NULL`).
		WithArgs("demo").
		WillReturnRows(sqlmock.NewRows([]string{
			"CONSTRAINT_NAME", "TABLE_SCHEMA", "TABLE_NAME", "COLUMN_NAME",
			"REFERENCED_TABLE_SCHEMA", "REFERENCED_TABLE_NAME", "REFERENCED_COLUMN_NAME",
		}).
			AddRow("fk_order_customer", "demo", "orders", "customer_id", "demo", "customers", "id").
			AddRow("fk_order_tenant", "demo", "orders", "tenant_id", "demo", "tenants", "id").
			AddRow("fk_order_tenant", "demo", "orders", "region_id", "demo", "tenants", "region_id"))

	fks, err := MySQLAdapter{}.ListForeignKeys(context.Background(), db, "demo")
	require.NoError(t, err)
	require.Len(t, fks, 2)
	require.Equal(t, []string{"customer_id"}, fks[0].Columns)
	require.Equal(t, []string{"tenant_id", "region_id"}, fks[1].Columns)
	require.Equal(t, []string{"id", "region_id"}, fks[1].RefColumns)
	require.Equal(t, "tenants", fks[1].RefTable)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestPostgresListColumnsCarriesCommentAndFullType(t *testing.T) {
	db, mock := postgresMockDB(t)
	mock.ExpectQuery(`format_type[\s\S]*col_description`).
		WithArgs("demo", "orders").
		WillReturnRows(sqlmock.NewRows([]string{"column_name", "data_type", "column_type", "comment", "is_nullable"}).
			AddRow("amount", "numeric", "numeric(10,2)", "订单金额", "YES").
			AddRow("ordered_at", "timestamp without time zone", "timestamp without time zone", "", "NO"))
	mock.ExpectQuery(`constraint_type = 'PRIMARY KEY'`).
		WithArgs("demo", "orders").
		WillReturnRows(sqlmock.NewRows([]string{"column_name"}).AddRow("id"))

	cols, err := PostgresAdapter{}.ListColumns(context.Background(), db, "demo", "orders")
	require.NoError(t, err)
	require.Len(t, cols, 2)
	require.Equal(t, "numeric(10,2)", cols[0].ColumnType)
	require.Equal(t, "订单金额", cols[0].Comment)
	require.Equal(t, "timestamp without time zone", cols[1].ColumnType)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestPostgresListForeignKeysGroupsCompositeConstraints(t *testing.T) {
	db, mock := postgresMockDB(t)
	mock.ExpectQuery(`FROM pg_constraint con[\s\S]*contype = 'f'`).
		WithArgs("demo").
		WillReturnRows(sqlmock.NewRows([]string{
			"constraint_name", "schema", "table", "column", "ref_schema", "ref_table", "ref_column",
		}).
			AddRow("fk_order_tenant", "demo", "orders", "tenant_id", "demo", "tenants", "id").
			AddRow("fk_order_tenant", "demo", "orders", "region_id", "demo", "tenants", "region_id"))

	fks, err := PostgresAdapter{}.ListForeignKeys(context.Background(), db, "demo")
	require.NoError(t, err)
	require.Len(t, fks, 1)
	require.Equal(t, []string{"tenant_id", "region_id"}, fks[0].Columns)
	require.Equal(t, []string{"id", "region_id"}, fks[0].RefColumns)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestCommentTruncationAndCollapse(t *testing.T) {
	long := make([]rune, maxCommentRunes+20)
	for i := range long {
		long[i] = '中'
	}
	got := cleanComment("  a\n\n b  " + string(long))
	require.Equal(t, "a b "+string(long[:maxCommentRunes-4]), got)
}

func sqlServerMockDB(t *testing.T) (*gorm.DB, sqlmock.Sqlmock) {
	t.Helper()
	sqlDB, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherRegexp))
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	db, err := gorm.Open(gormsqlserver.New(gormsqlserver.Config{Conn: sqlDB}), &gorm.Config{})
	require.NoError(t, err)
	return db, mock
}

func TestSQLServerListColumnsCarriesCommentAndFullType(t *testing.T) {
	db, mock := sqlServerMockDB(t)
	mock.ExpectQuery(`sys\.extended_properties[\s\S]*MS_Description`).
		WithArgs("dbo", "orders").
		WillReturnRows(sqlmock.NewRows([]string{
			"COLUMN_NAME", "DATA_TYPE", "COLUMN_COMMENT", "CHARACTER_MAXIMUM_LENGTH",
			"NUMERIC_PRECISION", "NUMERIC_SCALE", "DATETIME_PRECISION", "IS_NULLABLE",
		}).
			AddRow("id", "bigint", "", nil, int64(19), int64(0), nil, "NO").
			AddRow("name", "nvarchar", "订单名称", int64(64), nil, nil, nil, "NO").
			AddRow("body", "nvarchar", "", int64(-1), nil, nil, nil, "YES").
			AddRow("amount", "decimal", "金额", nil, int64(10), int64(2), nil, "YES").
			AddRow("created", "datetime2", "", nil, nil, nil, int64(3), "YES"))
	mock.ExpectQuery(`TABLE_CONSTRAINTS[\s\S]*PRIMARY KEY`).
		WithArgs("dbo", "orders").
		WillReturnRows(sqlmock.NewRows([]string{"COLUMN_NAME"}).AddRow("id"))

	cols, err := SQLServerAdapter{}.ListColumns(context.Background(), db, "dbo", "orders")
	require.NoError(t, err)
	require.Len(t, cols, 5)
	require.Equal(t, ColumnSchema{Name: "id", DataType: "bigint", ColumnType: "bigint", PrimaryKey: true}, cols[0])
	require.Equal(t, "nvarchar(64)", cols[1].ColumnType)
	require.Equal(t, "订单名称", cols[1].Comment)
	require.Equal(t, "nvarchar(max)", cols[2].ColumnType)
	require.Equal(t, "decimal(10,2)", cols[3].ColumnType)
	require.Equal(t, "金额", cols[3].Comment)
	require.Equal(t, "datetime2(3)", cols[4].ColumnType)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestSQLServerListForeignKeysGroupsCompositeConstraints(t *testing.T) {
	db, mock := sqlServerMockDB(t)
	mock.ExpectQuery(`sys\.foreign_keys[\s\S]*foreign_key_columns[\s\S]*constraint_column_id`).
		WithArgs("dbo").
		WillReturnRows(sqlmock.NewRows([]string{
			"CONSTRAINT_NAME", "TABLE_SCHEMA", "TABLE_NAME", "COLUMN_NAME",
			"REFERENCED_TABLE_SCHEMA", "REFERENCED_TABLE_NAME", "REFERENCED_COLUMN_NAME",
		}).
			AddRow("fk_line_customer", "dbo", "order_lines", "customer_id", "dbo", "customers", "id").
			AddRow("fk_line_customer", "dbo", "order_lines", "region", "dbo", "customers", "region"))
	fks, err := SQLServerAdapter{}.ListForeignKeys(context.Background(), db, "dbo")
	require.NoError(t, err)
	require.Len(t, fks, 1, "composite constraint stays one relation")
	require.Equal(t, []string{"customer_id", "region"}, fks[0].Columns)
	require.Equal(t, []string{"id", "region"}, fks[0].RefColumns)
	require.NoError(t, mock.ExpectationsWereMet())
}
