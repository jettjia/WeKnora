package ontology

import (
	"context"
	"regexp"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestDBReadBudgetUTF8AndBinary(t *testing.T) {
	for _, value := range []any{strings.Repeat("界", dbReadMaxValueBytes/3+1), []byte(strings.Repeat("b", dbReadMaxValueBytes+1)), strings.Repeat("<", dbReadMaxValueBytes/6+1)} {
		_, err := dbReadValueBytes(value)
		require.ErrorIs(t, err, errDBReadResultBudget)
		require.NotContains(t, err.Error(), "bbbb")
	}
	n, err := dbReadValueBytes("中文")
	require.NoError(t, err)
	require.Equal(t, 8, n)
	n, err = dbReadValueBytes([]byte("中文"))
	require.NoError(t, err)
	require.Equal(t, 8, n)
	_, err = dbReadValueBytes(map[string]any{"unknown": "value"})
	require.ErrorIs(t, err, errDBReadResultBudget)
}

func TestDBReadBudgetRejectsWithoutPartialRows(t *testing.T) {
	for _, kind := range []string{"single", "binary", "cumulative", "rows"} {
		t.Run(kind, func(t *testing.T) {
			pool, mock, err := sqlmock.New()
			require.NoError(t, err)
			db, err := gorm.Open(postgres.New(postgres.Config{Conn: pool}), &gorm.Config{DisableAutomaticPing: true})
			require.NoError(t, err)
			mock.ExpectClose()
			t.Cleanup(func() { require.NoError(t, pool.Close()); require.NoError(t, mock.ExpectationsWereMet()) })
			rows := sqlmock.NewRows([]string{"title"})
			switch kind {
			case "single":
				rows.AddRow("safe").AddRow("business-canary" + strings.Repeat("v", dbReadMaxValueBytes))
			case "binary":
				rows.AddRow([]byte("business-canary" + strings.Repeat("v", dbReadMaxValueBytes)))
			case "cumulative":
				for i := 0; i < 12; i++ {
					rows.AddRow(strings.Repeat("x", 200<<10))
				}
			case "rows":
				for i := 0; i < 51; i++ {
					rows.AddRow("small")
				}
			}
			// Close expectations must follow the query in FIFO order.
			mock.MatchExpectationsInOrder(false)
			mock.ExpectQuery(regexp.QuoteMeta(`SELECT "title" FROM "s"."t" LIMIT 50`)).WillReturnRows(rows).RowsWillBeClosed()
			result, err := scanDBRead(context.Background(), db, `SELECT "title" FROM "s"."t" LIMIT 50`, nil, &Connection{Name: "test"})
			require.Nil(t, result)
			require.ErrorIs(t, err, errDBReadResultBudget)
			require.NotContains(t, err.Error(), "business-canary")
		})
	}
}
