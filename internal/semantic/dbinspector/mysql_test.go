package dbinspector

import (
	"context"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"
	gormmysql "gorm.io/driver/mysql"
	"gorm.io/gorm"
)

// Four connections to four databases used to report the same table count
// because ListTables counted every schema visible to the account. The query
// must carry the connection's own database as a predicate.
func TestMySQLListTablesScopesToConnectionDatabase(t *testing.T) {
	sqlDB, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherRegexp))
	require.NoError(t, err)
	defer sqlDB.Close()

	db, err := gorm.Open(gormmysql.New(gormmysql.Config{
		Conn:                      sqlDB,
		SkipInitializeWithVersion: true,
	}), &gorm.Config{})
	require.NoError(t, err)

	mock.ExpectQuery(`SELECT DATABASE\(\)`).
		WillReturnRows(sqlmock.NewRows([]string{"db"}).AddRow("demo_scm"))
	mock.ExpectQuery(`FROM information_schema\.tables[\s\S]*table_schema = \?`).
		WithArgs("demo_scm").
		WillReturnRows(sqlmock.NewRows([]string{"TABLE_SCHEMA", "TABLE_NAME"}).
			AddRow("demo_scm", "orders"))

	tables, err := MySQLAdapter{}.ListTables(context.Background(), db)
	require.NoError(t, err)
	require.Equal(t, []TableRef{{Schema: "demo_scm", Name: "orders"}}, tables)
	require.NoError(t, mock.ExpectationsWereMet())
}
