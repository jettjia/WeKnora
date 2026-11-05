package ontology

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/ontology/dbinspector"
	"gorm.io/driver/clickhouse"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

// dbReadOpener is deliberately separate from action/write executors. Only tests
// inject it; production opens a fresh handle without probes or automatic pings.
type dbReadOpener func(context.Context, *Connection) (*gorm.DB, func(), error)

func (e *Engine) openDBRead(ctx context.Context, conn *Connection) (*gorm.DB, func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	cfg, err := e.connectionConfig(conn)
	if err != nil {
		return nil, nil, err
	}
	adapter, ok := dbinspector.Get(conn.DBType)
	if !ok {
		return nil, nil, invalidInput("连接类型不支持 SQL 下推")
	}
	if cfg.Port == 0 {
		cfg.Port = adapter.DefaultPort()
	}
	dial, err := adapter.Dialector(cfg)
	if err != nil {
		return nil, nil, err
	}
	// These driver probes otherwise use context.Background during gorm.Open.
	switch d := dial.(type) {
	case *mysql.Dialector:
		d.SkipInitializeWithVersion = true
	case *clickhouse.Dialector:
		d.SkipInitializeWithVersion = true
	}
	db, err := gorm.Open(dial, &gorm.Config{DisableAutomaticPing: true, Logger: gormlogger.Discard})
	if err != nil {
		return nil, nil, err
	}
	sqlDB, err := db.DB()
	if err != nil {
		return nil, nil, err
	}
	sqlDB.SetMaxOpenConns(100)
	sqlDB.SetMaxIdleConns(10)
	sqlDB.SetConnMaxLifetime(time.Hour)
	return db, func() { _ = sqlDB.Close() }, nil
}

// dbReadSQL preserves identifiers exactly; it never sanitizes them into a
// different table/column. The C1 grammar remains intentionally restricted.
func dbReadSQL(dbType string, target *DBReadTarget, attrs []Attribute, filters map[string]string, limit int) (string, []any, error) {
	left, right := "", ""
	switch dbType {
	case "mysql", "mariadb", "tidb", "oceanbase", "doris", "clickhouse":
		left, right = "`", "`"
	case "postgres":
		left, right = "\"", "\""
	case "sqlserver":
		left, right = "[", "]"
	default:
		return "", nil, invalidInput("连接类型不支持 SQL 下推")
	}
	quote := func(s string) (string, error) {
		if !dbReadIdentifier(s) {
			return "", invalidInput("物理标识符不符合安全取数语法")
		}
		return left + s + right, nil
	}
	if target == nil {
		return "", nil, invalidInput("发布版本缺少固定取数目标，请重新发布")
	}
	schema, err := quote(target.Schema)
	if err != nil {
		return "", nil, err
	}
	table, err := quote(target.Table)
	if err != nil {
		return "", nil, err
	}
	columns, allowed := []string{}, map[string]bool{}
	for _, a := range attrs {
		if a.Bind == "" {
			continue
		}
		parts := strings.SplitN(a.Bind, ".", 3)
		if len(parts) != 3 || parts[1] != target.Table {
			return "", nil, invalidInput("属性物理绑定与固定取数目标不匹配")
		}
		column, err := quote(parts[2])
		if err != nil {
			return "", nil, err
		}
		if !allowed[parts[2]] {
			columns = append(columns, column)
			allowed[parts[2]] = true
		}
	}
	if len(columns) == 0 {
		return "", nil, invalidInput("对象没有可执行的物理字段")
	}
	keys := make([]string, 0, len(filters))
	for key := range filters {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	where, args := []string{}, []any{}
	for _, key := range keys {
		if !allowed[key] {
			return "", nil, invalidInput("筛选字段不在白名单")
		}
		column, err := quote(key)
		if err != nil {
			return "", nil, err
		}
		where = append(where, column+" = ?")
		args = append(args, filters[key])
	}
	if limit <= 0 || limit > 50 {
		limit = 50
	}
	prefix := "SELECT "
	if dbType == "sqlserver" {
		prefix += fmt.Sprintf("TOP (%d) ", limit)
	}
	text := prefix + strings.Join(columns, ", ") + " FROM " + schema + "." + table
	if len(where) != 0 {
		text += " WHERE " + strings.Join(where, " AND ")
	}
	if dbType != "sqlserver" {
		text += fmt.Sprintf(" LIMIT %d", limit)
	}
	return text, args, nil
}

func (e *Engine) executeDBReadQuery(ctx context.Context, tenantID uint64, resolved *resolvedObjectQueryConnection, attrs []Attribute, filters map[string]string, limit int) (*QueryResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if resolved == nil || resolved.Connection == nil {
		return nil, invalidInput("取数连接无效")
	}
	conn := *resolved.Connection
	if conn.Kind != ConnKindDB || conn.TenantID != tenantID || conn.Status == ConnOff {
		return nil, invalidInput("取数连接不可用")
	}
	// A custom/published resolver is authoritative. Never infer a missing target
	// from current metadata, even when that metadata would now be unambiguous.
	if _, err := validateDBReadTarget(&conn, resolved.DBReadTarget, attrs); err != nil {
		return nil, err
	}
	target := *resolved.DBReadTarget
	sqlText, args, err := dbReadSQL(conn.DBType, &target, attrs, filters, limit)
	if err != nil {
		return nil, err
	}
	opener := e.dbReadOpen
	if opener == nil {
		opener = e.openDBRead
	}
	start := time.Now()
	db, closer, openErr := opener(ctx, &conn)
	if closer != nil {
		defer closer()
	}
	var result *QueryResult
	queryErr := openErr
	if queryErr == nil {
		if db == nil {
			queryErr = invalidInput("取数连接不可用")
		} else {
			// Opening can itself wait. Recheck metadata before dispatching the
			// single external SELECT, without probing or retargeting the source.
			if err := e.recheckDBReadConnection(ctx, tenantID, &conn, &target, attrs); err != nil {
				return nil, err
			}
			// Even injected handles must not log raw source SQL, values or errors.
			result, queryErr = scanDBRead(ctx, db.Session(&gorm.Session{Logger: gormlogger.Discard}), sqlText, args, &conn)
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// Re-read the stable connection ID after the external call, including errors.
	// Names and credentials may rotate; endpoints/status and the exact frozen
	// namespace/columns may not. Never resolve by table name a second time.
	if err := e.recheckDBReadConnection(ctx, tenantID, &conn, &target, attrs); err != nil {
		return nil, err
	}
	if queryErr != nil {
		// Drivers may echo credentials, filter values or stored business errors.
		// Cancellation is returned above via ctx.Err; no raw source error escapes.
		return nil, invalidInput("下推查询失败（数据源不可用或源库执行失败）")
	}
	newMaskedAttrPlan(attrs).maskRows(result.Rows)
	result.Elapsed = time.Since(start).String()
	return result, nil
}

func (e *Engine) recheckDBReadConnection(ctx context.Context, tenantID uint64, conn *Connection, target *DBReadTarget, attrs []Attribute) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if e.repo == nil {
		return invalidInput("无法复核取数连接")
	}
	current, err := e.repo.GetConnection(ctx, tenantID, conn.ID)
	if err != nil {
		return err
	}
	if current == nil || current.TenantID != tenantID || current.Status == ConnOff || connectionTargetHash(current) != connectionTargetHash(conn) {
		return invalidInput("查询期间取数连接已变化，结果已丢弃")
	}
	if _, err := validateDBReadTarget(current, target, attrs); err != nil {
		return err
	}
	return ctx.Err()
}

func scanDBRead(ctx context.Context, db *gorm.DB, text string, args []any, conn *Connection) (*QueryResult, error) {
	rows, err := db.WithContext(ctx).Raw(text, args...).Rows()
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	budget, err := dbReadBudgetColumns(cols)
	if err != nil {
		return nil, err
	}
	result := &QueryResult{SQL: text, Columns: cols, Rows: []map[string]any{}, Source: fmt.Sprintf("%s · 只读 · 数据不出域", conn.Name)}
	for rows.Next() {
		if len(result.Rows) >= 50 {
			return nil, errDBReadResultBudget
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		values, ptrs := make([]any, len(cols)), make([]any, len(cols))
		for i := range values {
			ptrs[i] = &values[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		row := map[string]any{}
		rowBudget := budget + 2
		for i, col := range cols {
			// Check raw bytes before making an application-owned string copy.
			// Rejected oversized driver values are never retained in a result row.
			value := values[i]
			keyBytes, err := dbReadValueBytes(col)
			if err != nil {
				return nil, err
			}
			valueBytes, err := dbReadValueBytes(value)
			if err != nil {
				return nil, err
			}
			rowBudget += keyBytes + valueBytes + 2
			if rowBudget > dbReadMaxResultBytes {
				return nil, errDBReadResultBudget
			}
			if b, ok := value.([]byte); ok {
				value = string(b)
			}
			row[col] = value
		}
		budget = rowBudget
		result.Rows = append(result.Rows, row)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	return result, ctx.Err()
}
