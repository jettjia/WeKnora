package ontology

import (
	"bytes"
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"mime"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/go-sql-driver/mysql"
	"github.com/mattn/go-sqlite3"
	"golang.org/x/net/http/httpguts"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

const frozenActionResponseLimit = 1 << 20

// executeFrozenAction consumes only the admitted contract and short-lived runtime
// material. It deliberately never reads the action, attributes, or credentials
// from the repository and never retries a business operation.
func (e *Engine) executeFrozenAction(ctx context.Context, tenantID uint64, runID string, exec *actionExecutionContext) (out actionExecutionOutcome) {
	start := time.Now()
	defer func() {
		out.Result.RunID = runID
		out.Result.LatencyMS = int64((time.Since(start) + time.Millisecond - 1) / time.Millisecond)
	}()
	if exec == nil || exec.Contract == nil || exec.Contract.Format != actionContractFormat {
		return frozenOutcome(exec, ActionOutcomeNotStarted, false, "冻结执行契约无效")
	}
	if ctx.Err() != nil {
		return frozenOutcome(exec, ActionOutcomeNotStarted, true, "执行上下文已结束，业务动作未发出")
	}
	params := map[string]any{}
	decoder := json.NewDecoder(bytes.NewReader(exec.Contract.Params))
	decoder.UseNumber()
	if decoder.Decode(&params) != nil || params == nil {
		return frozenOutcome(exec, ActionOutcomeNotStarted, false, "冻结参数不可解析")
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF {
		return frozenOutcome(exec, ActionOutcomeNotStarted, false, "冻结参数不可解析")
	}
	switch exec.Contract.Action.Binding {
	case ActionBindingAPI:
		return e.executeFrozenAPI(ctx, exec, params)
	case ActionBindingMCP:
		return e.executeFrozenMCP(ctx, exec, params)
	case ActionBindingRules:
		return e.executeFrozenRules(ctx, tenantID, exec, params)
	default:
		return frozenOutcome(exec, ActionOutcomeNotStarted, false, "不支持的执行绑定")
	}
}

func frozenOutcome(exec *actionExecutionContext, classification string, retryable bool, detail string) actionExecutionOutcome {
	res := &RunActionResult{OK: classification == ActionOutcomeSuccess, Detail: detail}
	if exec != nil && exec.Contract != nil {
		res.ActionName = exec.Contract.Action.Name
	}
	return actionExecutionOutcome{Result: res, Outcome: classification,
		Retryable: retryable && (classification == ActionOutcomeNotStarted || classification == ActionOutcomeRolledBack)}
}

func frozenDispatchAllowed(ctx context.Context, exec *actionExecutionContext) bool {
	return ctx.Err() == nil && (exec.BeforeDispatch == nil || exec.BeforeDispatch(ctx) == nil) && ctx.Err() == nil
}

// A fresh transport prevents cross-run connection reuse. In particular, Go's
// transport must not transparently replay a business request on a stale socket.
func frozenHTTPClient(timeout time.Duration) (*http.Client, func()) {
	transport := &http.Transport{TLSClientConfig: insecureTLS(), DisableKeepAlives: true}
	return &http.Client{Timeout: timeout, Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, transport.CloseIdleConnections
}

func frozenRequestValid(req *http.Request) bool {
	for name, values := range req.Header {
		if !httpguts.ValidHeaderFieldName(name) {
			return false
		}
		for _, value := range values {
			if !httpguts.ValidHeaderFieldValue(value) {
				return false
			}
		}
	}
	return true
}

func frozenHTTPURL(raw string) (*url.URL, bool) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.Opaque != "" || u.Fragment != "" {
		return nil, false
	}
	if strings.ContainsAny(u.Host, "{}\\") {
		return nil, false
	}
	return u, true
}

// Template expansion is component-local, not a string replacement over the
// whole URL. Values cannot change the authority, add query keys or path segments,
// or introduce a literal dot-segment. Percent escapes in values are escaped again.
func frozenAPIURL(raw string, params map[string]any) (string, bool) {
	u, ok := frozenHTTPURL(raw)
	if !ok {
		return "", false
	}
	path := strings.Split(u.EscapedPath(), "/")
	for i, segment := range path {
		decoded, err := url.PathUnescape(segment)
		if err != nil {
			return "", false
		}
		expanded, valid := frozenTemplate(decoded, params)
		if !valid || expanded == "." || expanded == ".." {
			return "", false
		}
		path[i] = url.PathEscape(expanded)
	}
	u.RawPath = strings.Join(path, "/")
	u.Path, _ = url.PathUnescape(u.RawPath)
	query, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return "", false
	}
	for key, values := range query {
		if strings.ContainsAny(key, "{}") {
			return "", false
		}
		for i, value := range values {
			values[i], ok = frozenTemplate(value, params)
			if !ok {
				return "", false
			}
		}
	}
	u.RawQuery = query.Encode()
	return u.String(), true
}

func frozenTemplate(template string, params map[string]any) (string, bool) {
	var out strings.Builder
	for len(template) > 0 {
		i := strings.IndexAny(template, "{}")
		if i < 0 {
			out.WriteString(template)
			break
		}
		if template[i] != '{' {
			return "", false
		}
		out.WriteString(template[:i])
		template = template[i+1:]
		j := strings.IndexAny(template, "{}")
		if j <= 0 || template[j] != '}' {
			return "", false
		}
		value, exists := params[template[:j]]
		text, valid := frozenScalarText(value)
		if !exists || !valid || value == nil || strings.IndexFunc(text, unicode.IsControl) >= 0 {
			return "", false
		}
		out.WriteString(text)
		template = template[j+1:]
	}
	return out.String(), true
}

func (e *Engine) executeFrozenAPI(ctx context.Context, exec *actionExecutionContext, params map[string]any) actionExecutionOutcome {
	cfg := exec.Config
	target, valid := frozenAPIURL(cfg.URL, params)
	if !valid {
		return frozenOutcome(exec, ActionOutcomeNotStarted, false, "API 请求目标或模板参数无效")
	}
	method := cfg.Method
	if method == "" {
		method = http.MethodPost
	}
	switch method {
	case http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch:
	default:
		return frozenOutcome(exec, ActionOutcomeNotStarted, false, "API 请求方法不受支持")
	}
	var body []byte
	var err error
	if method != http.MethodGet {
		body, err = json.Marshal(params)
		if err != nil {
			return frozenOutcome(exec, ActionOutcomeNotStarted, false, "API 请求参数不可编码")
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, target, bytes.NewReader(body))
	if err != nil {
		return frozenOutcome(exec, ActionOutcomeNotStarted, false, "API 请求构造失败")
	}
	req.Header.Set("Content-Type", "application/json")
	// OAuth/signature modes currently fail closed in applyActionAuth. Never
	// return its error (or future token-exchange errors) to audit/tool output.
	if applyActionAuth(req, cfg) != nil || !frozenRequestValid(req) {
		return frozenOutcome(exec, ActionOutcomeNotStarted, false, "API 认证或请求头配置无效")
	}
	req.GetBody = nil // no replay even if a future auth mode sets an idempotency header
	if !frozenDispatchAllowed(ctx, exec) {
		return frozenOutcome(exec, ActionOutcomeRejected, false, "执行前校验未通过，业务动作未发出")
	}
	client, closeClient := frozenHTTPClient(15 * time.Second)
	defer closeClient()
	resp, err := client.Do(req)
	if err != nil {
		return frozenOutcome(exec, ActionOutcomeUnknown, false, "API 调用结果不确定，须人工核对；禁止自动重试")
	}
	defer resp.Body.Close()
	out := frozenOutcome(exec, ActionOutcomeUnknown, false, "API 返回非成功状态，须人工核对；禁止自动重试")
	out.Result.HTTPStatus = resp.StatusCode
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return out
	}
	payload, err := io.ReadAll(io.LimitReader(resp.Body, frozenActionResponseLimit+1))
	if err != nil || len(payload) > frozenActionResponseLimit {
		out.Result.Detail = "API 响应读取未完成，执行结果不确定；须人工核对"
		return out
	}
	mediaType, _, mediaErr := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if (mediaType == "application/json" || strings.HasSuffix(mediaType, "+json")) &&
		(mediaErr != nil || (len(payload) > 0 && !json.Valid(payload)) ||
			(len(payload) == 0 && resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusResetContent)) {
		out.Result.Detail = "API 响应不可解析，执行结果不确定；须人工核对"
		return out
	}
	out.Outcome, out.Result.OK, out.Result.Detail = ActionOutcomeSuccess, true, "API 调用成功"
	// No service-controlled body, URL, headers, or error strings leave the executor.
	out.Result.Response = fmt.Sprintf("HTTP %d；已接收 %d 字节，响应正文不回显", resp.StatusCode, len(payload))
	return out
}

// executeFrozenMCP uses runtime service credentials, never a current service or
// action lookup. Handshake failures are pre-business-dispatch; tools/call failures
// are uncertain unless a valid tool result explicitly reports isError.
func (e *Engine) executeFrozenMCP(ctx context.Context, exec *actionExecutionContext, params map[string]any) actionExecutionOutcome {
	runtime := exec.MCP
	if runtime == nil || strings.TrimSpace(exec.Config.ToolName) == "" {
		return frozenOutcome(exec, ActionOutcomeNotStarted, false, "MCP 运行配置无效")
	}
	// Streamable HTTP may return text/event-stream, but the legacy SSE
	// transport requires a separate GET/endpoint-discovery flow we do not run.
	if runtime.Transport != string(types.MCPTransportHTTPStreamable) {
		return frozenOutcome(exec, ActionOutcomeNotStarted, false, "不支持的 MCP 传输方式")
	}
	if _, valid := frozenHTTPURL(runtime.URL); !valid {
		return frozenOutcome(exec, ActionOutcomeNotStarted, false, "MCP 请求目标无效")
	}
	client, closeClient := frozenHTTPClient(45 * time.Second)
	defer closeClient()
	session := ""
	id := int64(0)
	// Return a classified failure rather than any server-controlled error text.
	rpc := func(method string, args map[string]any, notification, business bool) (json.RawMessage, *actionExecutionOutcome) {
		id++
		request := mcpRPCRequest{JSONRPC: "2.0", ID: id, Method: method, Params: args}
		if notification {
			request.ID = 0
		}
		failure := func(class string, retryable bool, detail string) (json.RawMessage, *actionExecutionOutcome) {
			out := frozenOutcome(exec, class, retryable, detail)
			return nil, &out
		}
		raw, err := json.Marshal(request)
		if err != nil {
			return failure(ActionOutcomeNotStarted, false, "MCP 请求参数不可编码")
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, runtime.URL, bytes.NewReader(raw))
		if err != nil {
			return failure(ActionOutcomeNotStarted, false, "MCP 请求构造失败")
		}
		for key, value := range runtime.Headers {
			req.Header.Set(key, value)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("MCP-Protocol-Version", mcpProtocolVersion)
		if session != "" {
			req.Header.Set("Mcp-Session-Id", session)
		}
		if !frozenRequestValid(req) {
			return failure(ActionOutcomeNotStarted, false, "MCP 请求头配置无效")
		}
		req.GetBody = nil
		if business && !frozenDispatchAllowed(ctx, exec) {
			return failure(ActionOutcomeRejected, false, "执行前校验未通过，业务动作未发出")
		}
		class, retry := ActionOutcomeNotStarted, true
		if business {
			class, retry = ActionOutcomeUnknown, false
		}
		resp, err := client.Do(req)
		if err != nil {
			return failure(class, retry, "MCP 通信未完成，未确认业务执行结果")
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return failure(class, !business && (resp.StatusCode == 429 || resp.StatusCode >= 500), "MCP 返回非成功状态")
		}
		// readRPCPayload caps reads at 1 MiB; pre-read one extra byte so a
		// truncated/oversized stream can never look like a successful payload.
		body, err := io.ReadAll(io.LimitReader(resp.Body, frozenActionResponseLimit+1))
		if err != nil || len(body) > frozenActionResponseLimit {
			return failure(class, !business, "MCP 响应读取未完成")
		}
		if notification {
			return nil, nil // a fully read 2xx acknowledgement has no RPC body
		}
		copyResp := *resp
		copyResp.Body = io.NopCloser(bytes.NewReader(body))
		payload, err := readRPCPayload(&copyResp)
		var decoded mcpRPCResponse
		if err != nil || json.Unmarshal(payload, &decoded) != nil || decoded.JSONRPC != "2.0" || decoded.ID != request.ID ||
			decoded.Error != nil || len(decoded.Result) == 0 || bytes.Equal(bytes.TrimSpace(decoded.Result), []byte("null")) {
			return failure(class, false, "MCP 响应无效或报告协议错误")
		}
		if sid := resp.Header.Get("Mcp-Session-Id"); sid != "" {
			session = sid
		}
		return decoded.Result, nil
	}
	initRaw, failed := rpc("initialize", map[string]any{
		"protocolVersion": mcpProtocolVersion, "capabilities": map[string]any{},
		"clientInfo": map[string]any{"name": "weknora-ontology-action", "version": "1.0"},
	}, false, false)
	if failed != nil {
		return *failed
	}
	var initialized struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	if json.Unmarshal(initRaw, &initialized) != nil || initialized.ProtocolVersion != mcpProtocolVersion {
		return frozenOutcome(exec, ActionOutcomeNotStarted, false, "MCP 初始化协议不受支持")
	}
	if _, failed = rpc("notifications/initialized", nil, true, false); failed != nil {
		return *failed
	}
	result, failed := rpc("tools/call", map[string]any{"name": exec.Config.ToolName, "arguments": params}, false, true)
	if failed != nil {
		return *failed
	}
	var call mcpCallResult
	if json.Unmarshal(result, &call) != nil {
		return frozenOutcome(exec, ActionOutcomeUnknown, false, "MCP 工具结果不可解析，须人工核对")
	}
	if call.IsError {
		return frozenOutcome(exec, ActionOutcomeRejected, false, "MCP 工具明确返回失败；禁止自动重试")
	}
	if call.Content == nil {
		return frozenOutcome(exec, ActionOutcomeUnknown, false, "MCP 工具结果不可解析，须人工核对")
	}
	out := frozenOutcome(exec, ActionOutcomeSuccess, false, "MCP 工具调用成功")
	out.Result.Response = fmt.Sprintf("已接收 %d 项工具内容，响应正文不回显", len(call.Content))
	return out
}

type frozenRuleCondition struct {
	condition ActionCondition
	attribute Attribute
	column    string
}

type frozenRulePlan struct {
	columns    []string
	conditions []frozenRuleCondition
	table      SnapshotTable
}

func frozenRulePlanFor(tenantID uint64, exec *actionExecutionContext, params map[string]any) (frozenRulePlan, bool) {
	plan := frozenRulePlan{}
	cfg, conn := exec.Config, exec.Connection
	schema := exec.Contract.Target.Schema
	if conn == nil || conn.Kind != "db" || len(cfg.Where) == 0 || len(cfg.Effects) == 0 ||
		!frozenIdentifier(schema) || !frozenIdentifier(cfg.Table) || conn.ID != cfg.ConnectionID || (conn.TenantID != 0 && conn.TenantID != tenantID) {
		return plan, false
	}
	var tables []SnapshotTable
	if json.Unmarshal(conn.StructureSnapshot, &tables) != nil {
		return plan, false
	}
	// The namespace is part of the frozen target. A same-named table elsewhere
	// cannot substitute for it, even when it is the connection's default schema.
	matches := []SnapshotTable{}
	for _, table := range tables {
		if table.Schema == schema && table.Name == cfg.Table {
			matches = append(matches, table)
		}
	}
	if len(matches) != 1 {
		return plan, false
	}
	plan.table = matches[0]
	live, frozen, seen := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, column := range plan.table.Columns {
		live[column.Name] = true
	}
	for _, column := range exec.Contract.Columns {
		frozen[column] = true
	}
	add := func(column string) bool {
		if !frozenIdentifier(column) || !live[column] || !frozen[column] {
			return false
		}
		if !seen[column] {
			plan.columns = append(plan.columns, column)
			seen[column] = true
		}
		return true
	}
	for _, where := range cfg.Where {
		value, exists := params[where.Param]
		if !exists || !frozenSQLScalar(value) || !add(where.Column) {
			return plan, false
		}
	}
	effects := map[string]bool{}
	for _, effect := range cfg.Effects {
		value, exists := params[effect.Param]
		if !exists || !frozenSQLScalar(value) || !add(effect.Column) || effects[effect.Column] {
			return plan, false
		}
		effects[effect.Column] = true
	}
	var conditions []ActionCondition
	if len(exec.Contract.Action.Conditions) > 0 && json.Unmarshal(exec.Contract.Action.Conditions, &conditions) != nil {
		return plan, false
	}
	attributes := map[string]Attribute{}
	for _, attribute := range exec.Contract.Attributes {
		if _, duplicate := attributes[attribute.ID]; duplicate {
			return plan, false
		}
		attributes[attribute.ID] = attribute
	}
	for _, condition := range conditions {
		attribute, exists := attributes[condition.PropertyID]
		if !exists || exec.Contract.Action.TargetObjectID == "" || attribute.ObjectID != exec.Contract.Action.TargetObjectID ||
			(attribute.TenantID != 0 && attribute.TenantID != tenantID) {
			return plan, false
		}
		parts := strings.Split(attribute.Bind, ".")
		if len(parts) != 3 || (parts[0] != conn.Name && parts[0] != conn.ID) || parts[1] != cfg.Table || !add(parts[2]) {
			return plan, false
		}
		switch condition.Op {
		case "eq", "ne", "gt", "lt", "notEmpty":
		default:
			return plan, false
		}
		plan.conditions = append(plan.conditions, frozenRuleCondition{condition: condition, attribute: attribute, column: parts[2]})
	}
	return plan, true
}

// Identifiers are always dialect-quoted as well as allowlisted. Restrict dotted
// identifiers to the separately validated schema/table components.
func frozenIdentifier(value string) bool {
	if value == "" {
		return false
	}
	for _, r := range value {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' && r != '-' && r != ' ' {
			return false
		}
	}
	return strings.TrimSpace(value) == value
}

func frozenSQLScalar(value any) bool {
	switch value.(type) {
	case nil, string, bool, json.Number:
		return true
	default:
		return false
	}
}

func frozenSQLValue(value any) any {
	if number, ok := value.(json.Number); ok {
		return number.String() // preserve integers/decimals beyond float64 precision
	}
	return value
}

func (e *Engine) executeFrozenRules(ctx context.Context, tenantID uint64, exec *actionExecutionContext, params map[string]any) actionExecutionOutcome {
	plan, valid := frozenRulePlanFor(tenantID, exec, params)
	if !valid {
		return frozenOutcome(exec, ActionOutcomeRejected, false, "规则配置、条件映射或源库结构不满足冻结契约")
	}
	var db *gorm.DB
	var closer func()
	var err error
	if e.actionRulesOpen != nil {
		db, closer, err = e.actionRulesOpen(exec.Connection)
	} else {
		// Only adapters with row locks and transactional UPDATE are admitted.
		switch exec.Connection.DBType {
		case "postgres", "mysql", "mariadb", "tidb", "oceanbase":
		default:
			return frozenOutcome(exec, ActionOutcomeNotStarted, false, "源数据库不支持安全事务执行")
		}
		db, closer, err = e.openRulesDB(ctx, exec.Connection)
	}
	if closer != nil {
		defer closer()
	}
	if err != nil || db == nil {
		return frozenOutcome(exec, ActionOutcomeNotStarted, frozenDBRetryable(err), "源数据库不可用，业务动作未发出")
	}
	dialect := db.Dialector.Name()
	if dialect != "postgres" && dialect != "mysql" && !(dialect == "sqlite" && e.actionRulesOpen != nil) {
		return frozenOutcome(exec, ActionOutcomeNotStarted, false, "源数据库不支持安全事务执行")
	}
	db = db.WithContext(ctx).Session(&gorm.Session{Logger: gormlogger.Discard})
	quote := func(identifier string) string {
		var out strings.Builder
		db.Dialector.QuoteTo(&out, identifier)
		return out.String()
	}
	// Use the identical frozen, dialect-quoted namespace for row selection,
	// locking, condition/no-op evaluation and UPDATE; never rely on search_path.
	table := quote(exec.Contract.Target.Schema) + "." + quote(exec.Config.Table)
	where, args := []string{}, []any{}
	for _, entry := range exec.Config.Where {
		value := frozenSQLValue(params[entry.Param])
		if value == nil {
			where = append(where, quote(entry.Column)+" IS NULL")
		} else {
			where = append(where, quote(entry.Column)+" = ?")
			args = append(args, value)
		}
	}
	columns := make([]string, 0, len(plan.columns))
	for _, column := range plan.columns {
		columns = append(columns, quote(column))
	}
	// SERIALIZABLE prevents predicate phantoms from widening a single-row write
	// between the locked SELECT and UPDATE. There is deliberately no tx retry.
	tx := db.Begin(&sql.TxOptions{Isolation: sql.LevelSerializable})
	if tx.Error != nil {
		return frozenOutcome(exec, ActionOutcomeNotStarted, frozenDBRetryable(tx.Error), "源数据库事务未能开始")
	}
	rollback := func(class string, retryable bool, detail string) actionExecutionOutcome {
		if tx.Rollback().Error != nil {
			return frozenOutcome(exec, ActionOutcomeUnknown, false, "源数据库回滚未确认，须人工核对；禁止自动重试")
		}
		return frozenOutcome(exec, class, retryable, detail)
	}
	selectSQL := "SELECT " + strings.Join(columns, ", ") + " FROM " + table + " WHERE " + strings.Join(where, " AND ") + " LIMIT 2"
	if dialect != "sqlite" {
		selectSQL += " FOR UPDATE"
	}
	var rows []map[string]any
	if err := tx.Raw(selectSQL, args...).Scan(&rows).Error; err != nil {
		return rollback(ActionOutcomeRolledBack, frozenDBRetryable(err), "源数据库读取失败，事务已回滚")
	}
	if len(rows) != 1 {
		return rollback(ActionOutcomeRejected, false, "行定位必须且只能命中一行，未执行更新")
	}
	if dialect == "mysql" {
		// MyISAM and other non-transactional tables cannot provide the rollback
		// guarantee. The preceding SELECT holds the table metadata lock as well.
		var engine string
		if err := tx.Raw("SELECT ENGINE FROM information_schema.TABLES WHERE TABLE_SCHEMA = ? AND TABLE_NAME = ?", exec.Contract.Target.Schema, exec.Config.Table).Scan(&engine).Error; err != nil {
			return rollback(ActionOutcomeRolledBack, frozenDBRetryable(err), "源数据库事务能力未确认，事务已回滚")
		}
		if !strings.EqualFold(engine, "InnoDB") {
			return rollback(ActionOutcomeRejected, false, "目标表不支持可靠回滚，未执行更新")
		}
	}
	row := rows[0]
	for _, condition := range plan.conditions {
		value, exists := row[condition.column]
		if !exists || !frozenConditionPasses(condition, value) {
			return rollback(ActionOutcomeRejected, false, "前置条件不满足或无法可靠评估，未执行更新")
		}
	}
	noop := true
	set, values := []string{}, []any{}
	for _, effect := range exec.Config.Effects {
		current, exists := row[effect.Column]
		if !exists {
			return rollback(ActionOutcomeRejected, false, "源数据库未返回必需列，未执行更新")
		}
		desired := params[effect.Param]
		columnType := ""
		for _, column := range plan.table.Columns {
			if column.Name == effect.Column {
				columnType = column.DataType
				break
			}
		}
		noop = noop && frozenValuesEqual(current, desired, columnType)
		set = append(set, quote(effect.Column)+" = ?")
		values = append(values, frozenSQLValue(desired))
	}
	if !frozenDispatchAllowed(ctx, exec) {
		return rollback(ActionOutcomeRejected, false, "执行前校验未通过，未执行更新")
	}
	if !noop {
		values = append(values, args...)
		updated := tx.Exec("UPDATE "+table+" SET "+strings.Join(set, ", ")+" WHERE "+strings.Join(where, " AND "), values...)
		if updated.Error != nil {
			return rollback(ActionOutcomeRolledBack, frozenDBRetryable(updated.Error), "源数据库更新失败，事务已回滚")
		}
		if updated.RowsAffected != 1 {
			return rollback(ActionOutcomeRejected, false, "源数据库未确认唯一行更新，事务已回滚")
		}
	}
	// Never attempt to reinterpret a failed COMMIT as a confirmed rollback.
	if tx.Commit().Error != nil {
		return frozenOutcome(exec, ActionOutcomeUnknown, false, "源数据库提交结果不确定，须人工核对；禁止自动重试")
	}
	out := frozenOutcome(exec, ActionOutcomeSuccess, false, "规则执行成功，已更新一行")
	out.Result.Noop = noop
	if noop {
		out.Result.Detail = "目标状态已满足，未产生变更（命中一行）"
	}
	out.Result.Response = "已确认单行事务；源数据值不回显"
	return out
}

func frozenDBRetryable(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) || errors.Is(err, driver.ErrBadConn) {
		return true
	}
	var netErr net.Error
	if errors.As(err, &netErr) && (netErr.Timeout() || netErr.Temporary()) {
		return true
	}
	var state interface{ SQLState() string }
	if errors.As(err, &state) {
		switch state.SQLState() {
		case "40001", "40P01", "55P03", "53300", "57P01", "08000", "08001", "08003", "08006":
			return true
		}
	}
	var mysqlErr *mysql.MySQLError
	if errors.As(err, &mysqlErr) {
		switch mysqlErr.Number {
		case 1040, 1205, 1213, 2006, 2013:
			return true
		}
	}
	var sqliteErr sqlite3.Error
	return errors.As(err, &sqliteErr) && (sqliteErr.Code == sqlite3.ErrBusy || sqliteErr.Code == sqlite3.ErrLocked)
}

func frozenScalarText(value any) (string, bool) {
	switch value := value.(type) {
	case string:
		return value, true
	case []byte:
		return string(value), true
	case json.Number:
		return value.String(), true
	case bool:
		return strconv.FormatBool(value), true
	case int64:
		return strconv.FormatInt(value, 10), true
	case int:
		return strconv.Itoa(value), true
	case float64:
		return strconv.FormatFloat(value, 'g', -1, 64), true
	case time.Time:
		return value.Format(time.RFC3339Nano), true
	default:
		return "", false
	}
}

var frozenNumericPattern = regexp.MustCompile(`^-?(?:0|[1-9][0-9]*)(?:\.[0-9]+)?(?:[eE][+-]?[0-9]{1,3})?$`)

func frozenNumber(text string) (*big.Rat, bool) {
	if len(text) > 1024 || !frozenNumericPattern.MatchString(text) {
		return nil, false
	}
	return new(big.Rat).SetString(text)
}

func frozenConditionPasses(condition frozenRuleCondition, value any) bool {
	text, valid := frozenScalarText(value)
	if !valid {
		return false // SQL NULL, unsupported driver types: never silently skip
	}
	c := condition.condition
	if c.Op == "notEmpty" {
		return strings.TrimSpace(text) != ""
	}
	cmp := strings.Compare(text, c.Value)
	if c.Op == "gt" || c.Op == "lt" || condition.attribute.Type == AttrInteger || condition.attribute.Type == AttrDecimal || condition.attribute.Type == "number" {
		left, leftOK := frozenNumber(text)
		right, rightOK := frozenNumber(c.Value)
		if !leftOK || !rightOK {
			return false
		}
		cmp = left.Cmp(right)
	}
	switch c.Op {
	case "eq":
		return cmp == 0
	case "ne":
		return cmp != 0
	case "gt":
		return cmp > 0
	case "lt":
		return cmp < 0
	default:
		return false
	}
}

func frozenValuesEqual(current, desired any, columnType string) bool {
	if current == nil || desired == nil {
		return current == nil && desired == nil
	}
	left, leftOK := frozenScalarText(current)
	right, rightOK := frozenScalarText(desired)
	if !leftOK || !rightOK {
		return false
	}
	if left == right {
		return true
	}
	// A numeric parameter must not make text "01" equal to text "1". Driver
	// numeric types, or a numeric snapshot type (MySQL returns []byte for DECIMAL),
	// are required before comparing numeric representations as a no-op.
	numeric := false
	switch current.(type) {
	case int64, int, float64:
		numeric = true
	}
	switch strings.ToLower(strings.TrimSpace(strings.SplitN(columnType, "(", 2)[0])) {
	case "smallint", "integer", "int", "bigint", "tinyint", "mediumint", "decimal", "numeric", "real", "float", "double", "double precision":
		numeric = true
	}
	if numeric {
		a, aOK := frozenNumber(left)
		b, bOK := frozenNumber(right)
		if aOK && bOK {
			return a.Cmp(b) == 0
		}
	}
	if boolean, ok := desired.(bool); ok && (numeric || strings.EqualFold(columnType, "boolean") || strings.EqualFold(columnType, "bool")) {
		return (boolean && left == "1") || (!boolean && left == "0")
	}
	return false
}
