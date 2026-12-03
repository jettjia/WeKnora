package dbinspector

import (
	"context"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	oracle "github.com/godoes/gorm-oracle"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// Oracle browsing must stay scoped to the session's CURRENT_SCHEMA.  Otherwise
// a shared database account would list every schema it can see, including
// unrelated business data.
func TestOracleListTablesScopesToCurrentSchema(t *testing.T) {
	sqlDB, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherRegexp))
	require.NoError(t, err)
	defer sqlDB.Close()

	mock.ExpectQuery(`select version from product_component_version`).
		WillReturnRows(
			sqlmock.NewRows([]string{"version"}).AddRow("19.3.0.0.0"))
	db, err := gorm.Open(oracle.New(oracle.Config{Conn: sqlDB}), &gorm.Config{})
	require.NoError(t, err)

	mock.ExpectQuery(`SELECT SYS_CONTEXT`).WillReturnRows(
		sqlmock.NewRows([]string{"CURRENT_SCHEMA"}).AddRow("BUSINESS"),
	)
	mock.ExpectQuery(`FROM all_tables[\s\S]*WHERE owner = :1`).
		WithArgs("BUSINESS").
		WillReturnRows(sqlmock.NewRows([]string{"schema", "name"}).
			AddRow("BUSINESS", "ORDERS").
			AddRow("BUSINESS", "CUSTOMERS"))

	tables, err := OracleAdapter{}.ListTables(context.Background(), db)
	require.NoError(t, err)
	require.Equal(t, []TableRef{
		{Schema: "BUSINESS", Name: "ORDERS"},
		{Schema: "BUSINESS", Name: "CUSTOMERS"},
	}, tables)
	require.NoError(t, mock.ExpectationsWereMet())
}

// Column introspection must resolve primary keys from Oracle's constraint
// metadata rather than assuming one ID-like column is a primary key.
func TestOracleListColumnsResolvesPrimaryKeysAndTypes(t *testing.T) {
	sqlDB, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherRegexp))
	require.NoError(t, err)
	defer sqlDB.Close()

	mock.ExpectQuery(`select version from product_component_version`).
		WillReturnRows(
			sqlmock.NewRows([]string{"version"}).AddRow("19.3.0.0.0"))
	db, err := gorm.Open(oracle.New(oracle.Config{Conn: sqlDB}), &gorm.Config{})
	require.NoError(t, err)

	mock.ExpectQuery(`FROM all_tab_columns`).
		WithArgs("BUSINESS", "ORDERS").
		WillReturnRows(sqlmock.NewRows([]string{"column_name", "data_type", "nullable"}).
			AddRow("ID", "NUMBER", "N").
			AddRow("ORDER_NO", "VARCHAR2", "Y").
			AddRow("CREATED_AT", "TIMESTAMP(6)", "Y"))
	mock.ExpectQuery(`FROM all_constraints[\s\S]*constraint_type = 'P'`).
		WithArgs("BUSINESS", "ORDERS").
		WillReturnRows(sqlmock.NewRows([]string{"column_name"}).AddRow("ID"))

	cols, err := OracleAdapter{}.ListColumns(context.Background(), db, "BUSINESS", "ORDERS")
	require.NoError(t, err)
	require.Equal(t, []ColumnSchema{
		{Name: "ID", DataType: "NUMBER", PrimaryKey: true, Nullable: false},
		{Name: "ORDER_NO", DataType: "VARCHAR2", PrimaryKey: false, Nullable: true},
		{Name: "CREATED_AT", DataType: "TIMESTAMP(6)", PrimaryKey: false, Nullable: true},
	}, cols)
	require.NoError(t, mock.ExpectationsWereMet())
}

// The adapter must build a service-name URL for Cube-compatible 12c/19c
// connections and reject incomplete configs before dialing.
func TestOracleDialectorBuildsServiceNameURL(t *testing.T) {
	adapter := OracleAdapter{}
	cfg := &ConnectionConfig{
		Host:     "oracle.invalid",
		Port:     0,
		Database: "ORCLPDB1",
		Username: "readonly",
		Password: "secret",
	}
	dialector, err := adapter.Dialector(cfg)
	require.NoError(t, err)
	oraDialector, ok := dialector.(*oracle.Dialector)
	require.True(t, ok)
	require.NotEmpty(t, oraDialector.Config.DSN)
	require.Contains(t, oraDialector.Config.DSN, "oracle.invalid:1521/ORCLPDB1")
	require.False(t, oraDialector.Config.IgnoreCase)
	require.True(t, oraDialector.Config.NamingCaseSensitive)
	require.True(t, oraDialector.Config.VarcharSizeIsCharLength)

	_, err = adapter.Dialector(&ConnectionConfig{Host: "", Database: ""})
	require.Error(t, err)
}
