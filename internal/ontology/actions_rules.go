package ontology

// 规则式行动执行(批次P1):白名单参数化 UPDATE 直写连接库。
// 安全契约:
//   - 表/列白名单来自连接结构快照,标识符经 QuoteIdent 消毒,值一律走 SQL 参数;
//   - 行定位必须由 where 列=参数 显式给出(无 where 不执行,防全表误写);
//   - 提交前评估前置条件:对 where 定位的当前行做条件核对,不满足即拒绝提交;
//   - 预览(SELECT 不更新)返回 before→after,审批人批准前可见将发生的变化。

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Tencent/WeKnora/internal/ontology/dbinspector"
	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/gorm"
)

// rulesConnConfig 解析 rules 绑定的写通道配置(密封密文 → 连接凭据)。
func (e *Engine) rulesConnConfig(ctx context.Context, tenantID uint64, a *Action) (conn *Connection, cfg ActionBindingConfig, err error) {
	sealed, err := e.repo.GetActionSealed(ctx, tenantID, a.ID)
	if err != nil {
		return nil, cfg, err
	}
	if json.Unmarshal(sealed.BindingConfig, &cfg) != nil || strings.TrimSpace(cfg.ConnectionID) == "" {
		return nil, cfg, fmt.Errorf("规则式绑定缺少目标连接配置")
	}
	conn, err = e.repo.GetConnection(ctx, tenantID, cfg.ConnectionID)
	if err != nil {
		return nil, cfg, fmt.Errorf("目标连接不存在")
	}
	if conn.Kind != "db" {
		return nil, cfg, fmt.Errorf("规则式执行仅支持数据库连接(当前 %s)", conn.Kind)
	}
	return conn, cfg, nil
}

// openRulesDB 打开目标连接的 gorm 会话(写通道;凭据解密仅在此使用)。
func (e *Engine) openRulesDB(ctx context.Context, conn *Connection) (*gorm.DB, func(), error) {
	var password string
	if conn.PasswordEnc != "" {
		if plain, err := decryptSecret(e.cfg.SecretKey, conn.PasswordEnc); err == nil {
			password = plain
		}
	}
	cfg := &dbinspector.ConnectionConfig{
		Host: conn.Host, Port: conn.Port, Database: conn.Database,
		Username: conn.Username, Password: password,
	}
	db, closer, err := dbinspector.OpenForQuery(ctx, conn.DBType, cfg)
	if err != nil {
		return nil, nil, fmt.Errorf("打开目标库失败:%w", err)
	}
	return db, closer, nil
}

// rulesTableColumns 从连接结构快照取目标表的列白名单。
// 快照枚举整个实例(跨 schema),优先取连接自身 database 的同名表,避免跨库同名冲突。
func rulesTableColumns(snap types.JSON, table, defaultSchema string) ([]string, error) {
	var tables []SnapshotTable
	if err := json.Unmarshal(snap, &tables); err != nil {
		return nil, fmt.Errorf("连接结构快照不可读")
	}
	var fallback []string
	for _, t := range tables {
		if t.Name != table {
			continue
		}
		cols := make([]string, 0, len(t.Columns))
		for _, c := range t.Columns {
			cols = append(cols, c.Name)
		}
		if t.Schema == defaultSchema {
			return cols, nil
		}
		if fallback == nil {
			fallback = cols
		}
	}
	if fallback != nil {
		return fallback, nil
	}
	return nil, fmt.Errorf("连接快照中没有表「%s」", table)
}

func containsString(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

// validateRulesConfig 校验 rules 绑定:表/列必须在快照白名单内,引用参数必须已声明。
func (e *Engine) validateRulesConfig(ctx context.Context, tenantID uint64, a *Action, cfg ActionBindingConfig) error {
	conn, err := e.repo.GetConnection(ctx, tenantID, cfg.ConnectionID)
	if err != nil {
		return fmt.Errorf("目标连接不存在")
	}
	if strings.TrimSpace(cfg.Table) == "" {
		return fmt.Errorf("规则式绑定需要目标表")
	}
	cols, err := rulesTableColumns(conn.StructureSnapshot, cfg.Table, conn.Database)
	if err != nil {
		return err
	}
	declared := map[string]bool{}
	if len(a.ParamsSchema) > 0 {
		var params []map[string]any
		if json.Unmarshal(a.ParamsSchema, &params) == nil {
			for _, p := range params {
				if n, _ := p["name"].(string); n != "" {
					declared[n] = true
				}
			}
		}
	}
	check := func(label string, col, param string) error {
		if !containsString(cols, col) {
			return fmt.Errorf("表「%s」没有列「%s」(白名单校验失败)", cfg.Table, col)
		}
		if !declared[param] {
			return fmt.Errorf("%s 引用的参数「%s」未在行动参数中声明", label, param)
		}
		return nil
	}
	if len(cfg.Effects) == 0 {
		return fmt.Errorf("规则式绑定至少需要一条效果(SET 列 = 参数)")
	}
	for _, eff := range cfg.Effects {
		if err := check("效果", eff.Column, eff.Param); err != nil {
			return err
		}
	}
	if len(cfg.Where) == 0 {
		return fmt.Errorf("规则式绑定需要行定位(WHERE 列 = 参数),不允许无定位更新")
	}
	for _, w := range cfg.Where {
		if err := check("行定位", w.Column, w.Param); err != nil {
			return err
		}
	}
	return nil
}

// rulesRowSelection 前置条件评估 + 行读取共用:SELECT 效果列、定位列与前置条件引用列。
func (e *Engine) rulesSelectRow(ctx context.Context, db *gorm.DB, cfg ActionBindingConfig, params map[string]any, extraCols []string) (map[string]any, error) {
	cols := []string{}
	seen := map[string]bool{}
	ensure := func(c string) {
		if !seen[c] {
			cols = append(cols, c)
			seen[c] = true
		}
	}
	for _, eff := range cfg.Effects {
		ensure(eff.Column)
	}
	for _, w := range cfg.Where {
		ensure(w.Column)
	}
	for _, c := range extraCols {
		ensure(c)
	}
	quoted := make([]string, 0, len(cols))
	for _, c := range cols {
		quoted = append(quoted, dbinspector.QuoteIdent(c))
	}
	whereSQL, args := rulesWhereSQL(cfg, params)
	row := map[string]any{}
	if err := db.Table(cfg.Table).Select(strings.Join(quoted, ", ")).Where(whereSQL, args...).Limit(1).Take(&row).Error; err != nil {
		return nil, err
	}
	if len(row) == 0 {
		return nil, fmt.Errorf("未找到目标行(定位条件无匹配数据)")
	}
	return row, nil
}

// rulesWhereSQL 生成 WHERE 子句(标识符消毒,值走参数)。
func rulesWhereSQL(cfg ActionBindingConfig, params map[string]any) (string, []any) {
	conds := []string{}
	args := []any{}
	for _, w := range cfg.Where {
		conds = append(conds, dbinspector.QuoteIdent(w.Column)+" = ?")
		args = append(args, params[w.Param])
	}
	return strings.Join(conds, " AND "), args
}

// conditionSelectColumns 前置条件引用属性的物理列名(取 bind 末段;仅取属于当前配置表的)。
func (e *Engine) conditionSelectColumns(ctx context.Context, tenantID uint64, a *Action, cfg ActionBindingConfig) []string {
	if a.TargetObjectID == "" || len(a.Conditions) == 0 {
		return nil
	}
	attrs, err := e.repo.ListAttributes(ctx, tenantID, a.TargetObjectID)
	if err != nil {
		return nil
	}
	attrByID := map[string]Attribute{}
	for _, at := range attrs {
		attrByID[at.ID] = at
	}
	var conds []ActionCondition
	if json.Unmarshal(a.Conditions, &conds) != nil {
		return nil
	}
	out := []string{}
	for _, c := range conds {
		attr, ok := attrByID[c.PropertyID]
		if !ok || attr.Bind == "" {
			continue
		}
		parts := strings.Split(attr.Bind, ".")
		if len(parts) >= 3 && parts[len(parts)-2] == cfg.Table {
			out = append(out, parts[len(parts)-1])
		}
	}
	return out
}

// evaluateConditionsOnRow 前置条件实例评估:条件属性 → 物理列 → 与当前行值比对。
// 无法映射到当前表的条件跳过并说明(不阻塞)。
func (e *Engine) evaluateConditionsOnRow(ctx context.Context, tenantID uint64, a *Action, row map[string]any) (violations []string, skipped int, err error) {
	if a.TargetObjectID == "" || len(a.Conditions) == 0 {
		return nil, 0, nil
	}
	attrs, err := e.repo.ListAttributes(ctx, tenantID, a.TargetObjectID)
	if err != nil {
		return nil, 0, err
	}
	attrByID := map[string]Attribute{}
	for _, at := range attrs {
		attrByID[at.ID] = at
	}
	var conds []ActionCondition
	if err := json.Unmarshal(a.Conditions, &conds); err != nil {
		return nil, 0, nil
	}
	for _, c := range conds {
		attr, ok := attrByID[c.PropertyID]
		if !ok || attr.Bind == "" {
			skipped++
			continue
		}
		parts := strings.Split(attr.Bind, ".")
		column := parts[len(parts)-1]
		current, exists := row[column]
		if !exists {
			skipped++
			continue
		}
		cur := fmt.Sprintf("%v", current)
		pass := false
		switch c.Op {
		case "eq":
			pass = cur == c.Value
		case "ne":
			pass = cur != c.Value
		case "gt":
			pass = compareNumeric(cur, c.Value) > 0
		case "lt":
			pass = compareNumeric(cur, c.Value) < 0
		case "notEmpty":
			pass = strings.TrimSpace(cur) != ""
		}
		if !pass {
			violations = append(violations, fmt.Sprintf("%s 当前=%s(要求 %s)", c.PropertyName, cur, c.Op))
		}
	}
	return violations, skipped, nil
}

func compareNumeric(a, b string) int {
	var fa, fb float64
	if _, err := fmt.Sscanf(a, "%f", &fa); err != nil {
		return strings.Compare(a, b)
	}
	if _, err := fmt.Sscanf(b, "%f", &fb); err != nil {
		return strings.Compare(a, b)
	}
	switch {
	case fa > fb:
		return 1
	case fa < fb:
		return -1
	default:
		return 0
	}
}

// runActionRules 执行规则式行动:读当前行(条件评估)→ 白名单 UPDATE。
func (e *Engine) runActionRules(ctx context.Context, tenantID uint64, a *Action, params map[string]any) (*RunActionResult, error) {
	conn, cfg, err := e.rulesConnConfig(ctx, tenantID, a)
	if err != nil {
		return &RunActionResult{OK: false, ActionName: a.Name, Detail: err.Error()}, nil
	}
	db, closer, err := e.openRulesDB(ctx, conn)
	if err != nil {
		return &RunActionResult{OK: false, ActionName: a.Name, Detail: err.Error()}, nil
	}
	defer closer()

	// 先统计命中行数:MySQL 驱动默认返回 changed rows,「命中 1 行但值已等于
	// 目标状态」时 RowsAffected=0,与「一行都没命中」无法区分。两者语义完全不同:
	// 前者是幂等成功,后者是入参/并发错误(TASK-1)。
	whereSQL, wargs := rulesWhereSQL(cfg, params)
	var matched int64
	if err := db.Table(cfg.Table).Where(whereSQL, wargs...).Count(&matched).Error; err != nil {
		return &RunActionResult{OK: false, ActionName: a.Name, Detail: "统计目标行失败:" + err.Error()}, nil
	}
	if matched == 0 {
		return &RunActionResult{OK: false, ActionName: a.Name,
			Detail: "未命中目标行(定位条件无匹配数据),请检查参数或目标数据是否已被并发修改"}, nil
	}

	row, err := e.rulesSelectRow(ctx, db, cfg, params, e.conditionSelectColumns(ctx, tenantID, a, cfg))
	if err != nil {
		return &RunActionResult{OK: false, ActionName: a.Name, Detail: err.Error()}, nil
	}
	// 前置条件实例评估:不满足即拒绝执行(提交时亦会拦截,这里是执行前复核)
	if violations, skipped, err := e.evaluateConditionsOnRow(ctx, tenantID, a, row); err == nil && len(violations) > 0 {
		return &RunActionResult{OK: false, ActionName: a.Name,
			Detail: "前置条件不满足:" + strings.Join(violations, ";") + fmt.Sprintf("(无法评估的条件 %d 条)", skipped)}, nil
	}

	setSQL := []string{}
	args := []any{}
	after := map[string]any{}
	for _, eff := range cfg.Effects {
		setSQL = append(setSQL, dbinspector.QuoteIdent(eff.Column)+" = ?")
		v := params[eff.Param]
		args = append(args, v)
		after[eff.Column] = v
	}
	args = append(args, wargs...)
	res := db.Table(cfg.Table).Exec("UPDATE "+dbinspector.QuoteIdent(cfg.Table)+" SET "+strings.Join(setSQL, ", ")+" WHERE "+whereSQL, args...)
	if res.Error != nil {
		return &RunActionResult{OK: false, ActionName: a.Name, Detail: "更新失败:" + res.Error.Error()}, nil
	}
	noop := res.RowsAffected == 0
	detail := fmt.Sprintf("已更新 %d 行", res.RowsAffected)
	if noop {
		// 命中行存在但值已经是目标状态:幂等成功,不是失败。
		detail = fmt.Sprintf("目标状态已满足,未产生变更(命中 %d 行)", matched)
	}
	changed, _ := json.Marshal(map[string]any{"before": row, "after": after, "rows": res.RowsAffected, "matched": matched})
	return &RunActionResult{OK: true, Noop: noop, ActionName: a.Name, Detail: detail, Response: string(changed)}, nil
}

// PreviewAction 提交/审批前的预览:rules=before→after(SELECT 不更新);api=实际请求; mcp=工具与入参。
func (e *Engine) PreviewAction(ctx context.Context, tenantID uint64, actionID string, params map[string]any) (map[string]any, error) {
	a, err := e.repo.GetAction(ctx, tenantID, actionID)
	if err != nil {
		return nil, ErrNotFound
	}
	sealed, err := e.repo.GetActionSealed(ctx, tenantID, a.ID)
	if err != nil {
		return nil, err
	}
	var cfg ActionBindingConfig
	_ = json.Unmarshal(sealed.BindingConfig, &cfg)

	switch a.Binding {
	case ActionBindingRules:
		conn, rcfg, err := e.rulesConnConfig(ctx, tenantID, a)
		if err != nil {
			return map[string]any{"binding": "rules", "error": err.Error()}, nil
		}
		db, closer, err := e.openRulesDB(ctx, conn)
		if err != nil {
			return map[string]any{"binding": "rules", "error": err.Error()}, nil
		}
		defer closer()
		row, err := e.rulesSelectRow(ctx, db, rcfg, params, e.conditionSelectColumns(ctx, tenantID, a, rcfg))
		preview := map[string]any{"binding": "rules", "table": rcfg.Table}
		if err != nil {
			preview["error"] = err.Error()
			return preview, nil
		}
		before := map[string]any{}
		after := map[string]any{}
		for _, eff := range rcfg.Effects {
			before[eff.Column] = row[eff.Column]
			afterV := params[eff.Param]
			if afterV == nil {
				afterV = "(未提供)"
			}
			after[eff.Column] = afterV
		}
		preview["before"] = before
		preview["after"] = after
		if violations, skipped, _ := e.evaluateConditionsOnRow(ctx, tenantID, a, row); len(violations) > 0 || skipped > 0 {
			preview["conditions"] = map[string]any{"violations": violations, "skipped": skipped}
		}
		return preview, nil
	case ActionBindingAPI:
		url := cfg.URL
		for name, val := range params {
			url = strings.ReplaceAll(url, "{"+name+"}", fmt.Sprintf("%v", val))
		}
		return map[string]any{"binding": "api", "method": cfg.Method, "url": url,
			"body": params, "authType": cfg.AuthType}, nil
	case ActionBindingMCP:
		return map[string]any{"binding": "mcp", "serviceId": cfg.ServiceID, "tool": cfg.ToolName, "params": params}, nil
	default:
		return map[string]any{"binding": a.Binding, "note": "该绑定类型暂无预览"}, nil
	}
}
