package dbinspector

import (
	"context"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	oracle "github.com/godoes/gorm-oracle"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// Oracle metadata must be scoped to the session's CURRENT_SCHEMA so a shared
// database account does not leak other schemas it can read.
func TestOracleListTablesScopesToCurrentSchema(t *testing.T) {
	pool, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherRegexp))
	require.NoError(t, err)
	defer pool.Close()

	mock.ExpectQuery(`select version from product_component_version`).
		WillReturnRows(sqlmock.NewRows([]string{"version"}).AddRow("19.3.0.0.0"))
	db, err := gorm.Open(oracle.New(oracle.Config{Conn: pool}), &gorm.Config{})
	require.NoError(t, err)

	mock.ExpectQuery(`SELECT SYS_CONTEXT`).WillReturnRows(
		sqlmock.NewRows([]string{"CURRENT_SCHEMA"}).AddRow("BUSINESS"))
	mock.ExpectQuery(`FROM all_tables[\s\S]*WHERE t\.owner = :1`).
		WithArgs("BUSINESS").
		WillReturnRows(sqlmock.NewRows([]string{"schema", "name", "comment"}).
			AddRow("BUSINESS", "ORDERS", "Sales orders").
			AddRow("BUSINESS", "CUSTOMERS", ""))

	tables, err := OracleAdapter{}.ListTables(context.Background(), db)
	require.NoError(t, err)
	require.Equal(t, []TableRef{
		{Schema: "BUSINESS", Name: "ORDERS", Comment: "Sales orders"},
		{Schema: "BUSINESS", Name: "CUSTOMERS"},
	}, tables)
	require.NoError(t, mock.ExpectationsWereMet())
}

// Column metadata must include the full physical type, comments, primary keys
// and nullability for the ontology binding/snapshot workflows.
func TestOracleListColumnsResolvesMetadataAndPK(t *testing.T) {
	pool, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherRegexp))
	require.NoError(t, err)
	defer pool.Close()

	mock.ExpectQuery(`select version from product_component_version`).
		WillReturnRows(sqlmock.NewRows([]string{"version"}).AddRow("19.3.0.0.0"))
	db, err := gorm.Open(oracle.New(oracle.Config{Conn: pool}), &gorm.Config{})
	require.NoError(t, err)

	var precision int64 = 10
	var scale int64 = 2
	var length int64 = 128
	charUsed := "B"
	mock.ExpectQuery(`FROM all_tab_columns`).
		WithArgs("BUSINESS", "ORDERS").
		WillReturnRows(sqlmock.NewRows([]string{
			"column_name", "data_type", "data_precision", "data_scale", "char_length", "char_used", "comment", "nullable",
		}).
			AddRow("ID", "NUMBER", &precision, &scale, nil, nil, "Primary key", "N").
			AddRow("NAME", "VARCHAR2", nil, nil, &length, &charUsed, "Customer name", "Y"))
	mock.ExpectQuery(`FROM all_constraints[\s\S]*constraint_type = 'P'`).
		WithArgs("BUSINESS", "ORDERS").
		WillReturnRows(sqlmock.NewRows([]string{"column_name"}).AddRow("ID"))

	cols, err := OracleAdapter{}.ListColumns(context.Background(), db, "BUSINESS", "ORDERS")
	require.NoError(t, err)
	require.Equal(t, []ColumnSchema{
		{Name: "ID", DataType: "NUMBER", ColumnType: "NUMBER(10,2)", Comment: "Primary key", PrimaryKey: true, Nullable: false},
		{Name: "NAME", DataType: "VARCHAR2", ColumnType: "VARCHAR2(128 BYTE)", Comment: "Customer name", PrimaryKey: false, Nullable: true},
	}, cols)
	require.NoError(t, mock.ExpectationsWereMet())
}

// Foreign-key metadata supports the ontology module's automatic relation
// inference and composite keys must preserve column order.
func TestOracleListForeignKeysPreservesCompositeOrder(t *testing.T) {
	pool, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherRegexp))
	require.NoError(t, err)
	defer pool.Close()

	mock.ExpectQuery(`select version from product_component_version`).
		WillReturnRows(sqlmock.NewRows([]string{"version"}).AddRow("19.3.0.0.0"))
	db, err := gorm.Open(oracle.New(oracle.Config{Conn: pool}), &gorm.Config{})
	require.NoError(t, err)

	mock.ExpectQuery(`FROM all_constraints[\s\S]*c\.owner = :1`).
		WithArgs("BUSINESS").
		WillReturnRows(sqlmock.NewRows([]string{
			"constraint_name", "schema", "table", "column", "ref_schema", "ref_table", "ref_column",
		}).
			AddRow("ORDER_ITEM_FK", "BUSINESS", "ORDER_ITEMS", "ORDER_ID", "BUSINESS", "ORDERS", "ID").
			AddRow("ORDER_ITEM_FK", "BUSINESS", "ORDER_ITEMS", "LINE_NO", "BUSINESS", "ORDERS", "NO"))

	fks, err := OracleAdapter{}.ListForeignKeys(context.Background(), db, "BUSINESS")
	require.NoError(t, err)
	require.Equal(t, []ForeignKeySchema{{
		Name:       "ORDER_ITEM_FK",
		Schema:     "BUSINESS",
		Table:      "ORDER_ITEMS",
		Columns:    []string{"ORDER_ID", "LINE_NO"},
		RefSchema:  "BUSINESS",
		RefTable:   "ORDERS",
		RefColumns: []string{"ID", "NO"},
	}}, fks)
	require.NoError(t, mock.ExpectationsWereMet())
}

// The adapter must build a service-name/PDB URL and apply Oracle defaults.
func TestOracleDialectorDefaultsAndServiceName(t *testing.T) {
	cfg := &ConnectionConfig{Host: "oracle.invalid", Database: "ORCLPDB1", Username: "ro", Password: "secret"}
	dial, err := OracleAdapter{}.Dialector(cfg)
	require.NoError(t, err)
	d, ok := dial.(*oracle.Dialector)
	require.True(t, ok)
	require.Contains(t, d.Config.DSN, "oracle.invalid:1521/ORCLPDB1")
	require.True(t, d.Config.NamingCaseSensitive)
	require.True(t, d.Config.VarcharSizeIsCharLength)

	_, err = OracleAdapter{}.Dialector(&ConnectionConfig{Host: "", Database: ""})
	require.Error(t, err)
}
