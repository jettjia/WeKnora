package cubemodel

import "fmt"

// limitClause returns the dialect-specific row-cap clause. Oracle 12c/19c has
// no LIMIT, so its row cap uses FETCH FIRST.
func limitClause(dialect string, n int) string {
	if dialect == "oracle" {
		return fmt.Sprintf(" FETCH FIRST %d ROWS ONLY", n)
	}
	return fmt.Sprintf(" LIMIT %d", n)
}
