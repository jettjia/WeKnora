package dbinspector

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	gormclickhouse "gorm.io/driver/clickhouse"
	"gorm.io/gorm"
)

func init() { register(ClickHouseAdapter{}) }

// ClickHouseAdapter inspects ClickHouse via system.tables/system.columns.
type ClickHouseAdapter struct{}

// Name returns the connection type this adapter serves.
func (ClickHouseAdapter) Name() string { return "clickhouse" }

// DefaultPort is the native clickhouse:// protocol port, not HTTP's 8123.
// Previously saved explicit ports remain unchanged; HTTP endpoints must be
// reconfigured explicitly for the native listener rather than auto-probed.
func (ClickHouseAdapter) DefaultPort() int { return 9000 }

// Dialector builds the GORM dialector for a stored config.
func (a ClickHouseAdapter) Dialector(cfg *ConnectionConfig) (gorm.Dialector, error) {
	if cfg.Host == "" || cfg.Database == "" {
		return nil, fmt.Errorf("ClickHouse 连接需要 host 和 database")
	}
	port := cfg.Port
	if port == 0 {
		port = a.DefaultPort()
	}
	u := url.URL{
		Scheme: "clickhouse",
		Host:   fmt.Sprintf("%s:%d", cfg.Host, port),
	}
	u.User = url.UserPassword(cfg.Username, cfg.Password)
	q := u.Query()
	q.Set("database", cfg.Database)
	q.Set("dial_timeout", "10s")
	q.Set("read_timeout", "30s")
	if cfg.ExtraString("secure") == "true" {
		q.Set("secure", "true")
	}
	if v := cfg.ExtraString("skip_verify"); v != "" {
		q.Set("skip_verify", v)
	}
	u.RawQuery = q.Encode()
	return gormclickhouse.Open(u.String()), nil
}

// ListTables returns user tables (system schemas excluded).
func (a ClickHouseAdapter) ListTables(ctx context.Context, db *gorm.DB) ([]TableRef, error) {
	var rows []struct {
		Schema  string `gorm:"column:schema"`
		Name    string `gorm:"column:name"`
		Comment string `gorm:"column:comment"`
	}
	err := db.WithContext(ctx).Raw(`
		SELECT database AS "schema", name AS "name", comment
		FROM system.tables
		WHERE database NOT IN ('system', 'INFORMATION_SCHEMA', 'information_schema')
		  AND engine NOT LIKE '%View%'
		ORDER BY database, name`).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make([]TableRef, 0, len(rows))
	for _, r := range rows {
		out = append(out, TableRef{Schema: r.Schema, Name: r.Name, Comment: cleanComment(r.Comment)})
	}
	return out, nil
}

// ListColumns returns the columns of one table.
func (a ClickHouseAdapter) ListColumns(ctx context.Context, db *gorm.DB, schema, table string) ([]ColumnSchema, error) {
	var rows []struct {
		Name           string `gorm:"column:name"`
		Type           string `gorm:"column:type"`
		Comment        string `gorm:"column:comment"`
		IsInPrimaryKey bool   `gorm:"column:is_in_primary_key"`
	}
	err := db.WithContext(ctx).Raw(`
		SELECT name, type, comment, is_in_primary_key
		FROM system.columns
		WHERE database = ? AND table = ?
		ORDER BY position`, quoteIdent(schema), quoteIdent(table)).Scan(&rows).Error
	out := make([]ColumnSchema, 0, len(rows))
	for _, r := range rows {
		// ClickHouse types look like Nullable(String) / LowCardinality(String)
		base := r.Type
		for {
			inner, ok := unwrapWrapper(base)
			if !ok {
				break
			}
			base = inner
		}
		nullable := strings.Contains(r.Type, "Nullable(")
		out = append(out, ColumnSchema{
			Name:       r.Name,
			DataType:   base,
			ColumnType: r.Type,
			Comment:    cleanComment(r.Comment),
			PrimaryKey: r.IsInPrimaryKey,
			Nullable:   nullable,
		})
	}
	return out, err
}

// unwrapWrapper strips one Wrapper(...) layer (case-sensitive as CH types are).
func unwrapWrapper(t string) (string, bool) {
	open := strings.Index(t, "(")
	if open <= 0 || !strings.HasSuffix(t, ")") {
		return "", false
	}
	switch t[:open] {
	case "Nullable", "LowCardinality", "DateTime64":
		return t[open+1 : len(t)-1], true
	default:
		return "", false
	}
}
