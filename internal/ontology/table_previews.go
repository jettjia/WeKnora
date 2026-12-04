package ontology

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/Tencent/WeKnora/internal/ontology/dbinspector"
)

// TablePreview is one lightweight row of the table-picker: schema, name and
// comment only. Column metadata is intentionally deferred to the selected-table
// refresh so a 100-table database doesn't turn a search box into a 1,000-query
// structure scan.
type TablePreview struct {
	Schema  string `json:"schema"`
	Name    string `json:"name"`
	Comment string `json:"comment,omitempty"`
}

// TablePreviewPage is a paged table catalog for the connection wizard.
type TablePreviewPage struct {
	Tables   []TablePreview `json:"tables"`
	Total    int            `json:"total"`
	Page     int            `json:"page"`
	PageSize int            `json:"pageSize"`
}

// TablePreviews returns a paged, searchable table catalog for a db connection.
// The heavy column scan happens only for the tables the user explicitly
// selects, so the preview stays fast on databases with thousands of tables.
func (e *Engine) TablePreviews(
	ctx context.Context,
	tenantID uint64,
	id string,
	search string,
	page,
	pageSize int,
) (*TablePreviewPage, error) {
	if page < 1 {
		page = 1
	}
	if pageSize < 1 {
		pageSize = 20
	}
	if pageSize > 100 {
		pageSize = 100
	}
	conn, err := e.repo.GetConnection(ctx, tenantID, id)
	if err != nil {
		return nil, err
	}
	if conn.Kind != ConnKindDB {
		return nil, fmt.Errorf("表目录只支持 db 类型连接")
	}
	cfg, err := e.connectionConfig(conn)
	if err != nil {
		return nil, err
	}
	tables, err := dbinspector.ListTables(ctx, conn.DBType, cfg)
	if err != nil {
		return nil, err
	}
	needle := strings.ToLower(strings.TrimSpace(search))
	filtered := make([]TablePreview, 0, len(tables))
	for _, table := range tables {
		if needle != "" {
			name := strings.ToLower(table.Name)
			comment := strings.ToLower(table.Comment)
			if !strings.Contains(name, needle) && !strings.Contains(comment, needle) {
				continue
			}
		}
		filtered = append(filtered, TablePreview{
			Schema:  table.Schema,
			Name:    table.Name,
			Comment: table.Comment,
		})
	}
	sort.Slice(filtered, func(i, j int) bool {
		return strings.ToLower(filtered[i].Name) < strings.ToLower(filtered[j].Name)
	})
	start := (page - 1) * pageSize
	if start < 0 || start >= len(filtered) {
		return &TablePreviewPage{Tables: []TablePreview{}, Total: len(filtered), Page: page, PageSize: pageSize}, nil
	}
	end := start + pageSize
	if end > len(filtered) {
		end = len(filtered)
	}
	return &TablePreviewPage{
		Tables:   filtered[start:end],
		Total:    len(filtered),
		Page:     page,
		PageSize: pageSize,
	}, nil
}
