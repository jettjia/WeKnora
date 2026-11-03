package ontology

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	_ "github.com/duckdb/duckdb-go/v2"
	"gorm.io/gorm"

	"github.com/Tencent/WeKnora/internal/ontology/dbinspector"
)

// 语义问数供给侧(§5.5):本体映射 / 绑定取数路径 / 白名单 SQL / 追溯。
// 安全契约:SQL 全部由平台按已发布的物理绑定合成,LLM 永远不给自由 SQL;
// 只允许 SELECT、只允许绑定里出现过的 连接.表.列,行数上限硬编码。

// HitAttr is one published attribute attached to an object hit, so the model
// can answer "这个对象有哪些属性/绑定" from kg_search alone (批次B2 补强).
type HitAttr struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Required bool   `json:"required"`
	Bind     string `json:"bind,omitempty"`
	Mask     string `json:"mask,omitempty"`
}

// SearchHit is one kg_search result.
type SearchHit struct {
	Kind       string    `json:"kind"` // 对象|属性|关系
	DomainID   string    `json:"domainId"`
	DomainName string    `json:"domainName"`
	Object     string    `json:"object"`
	Name       string    `json:"name"`
	Detail     string    `json:"detail"`
	Attributes []HitAttr `json:"attributes,omitempty"`
	Keywords   []string  `json:"keywords,omitempty"`
}

// aliasEquals reports whether objectName equals any comma-separated alias part.
func aliasEquals(alias, objectName string) bool {
	for _, part := range strings.Split(alias, ",") {
		if strings.EqualFold(strings.TrimSpace(part), objectName) {
			return true
		}
	}
	return false
}

// SearchPublished searches published ontology elements by keyword (全域).
func (e *Engine) SearchPublished(ctx context.Context, tenantID uint64, keyword string) ([]SearchHit, error) {
	return e.SearchPublishedScoped(ctx, tenantID, keyword, nil)
}

// SearchPublishedScoped narrows the search to the given domains (智能体知识图谱
// 绑定节,§8);nil/空 = 全部已发布域。
func (e *Engine) SearchPublishedScoped(ctx context.Context, tenantID uint64, keyword string, domainIDs []string) ([]SearchHit, error) {
	kw := strings.ToLower(strings.TrimSpace(keyword))
	if kw == "" {
		return nil, nil
	}
	domains, err := e.repo.ListDomains(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	if len(domainIDs) > 0 {
		domains = filterDomainsByNameOrID(domains, domainIDs)
	}
	domName := map[string]string{}
	for _, d := range domains {
		domName[d.ID] = d.Name
	}
	out := []SearchHit{}
	for _, d := range domains {
		objs, _ := e.repo.ListObjects(ctx, tenantID, d.ID)
		attrsByObject := map[string][]Attribute{}
		for _, o := range objs {
			attrsByObject[o.ID], _ = e.repo.ListAttributes(ctx, tenantID, o.ID)
			if o.Status != ObjectPublished {
				continue
			}
			if strings.Contains(strings.ToLower(o.Name), kw) || strings.Contains(strings.ToLower(o.Alias), kw) {
				hitAttrs := make([]HitAttr, 0, len(attrsByObject[o.ID]))
				for _, a := range attrsByObject[o.ID] {
					hitAttrs = append(hitAttrs, HitAttr{Name: a.Name, Type: a.Type, Required: a.Required, Bind: a.Bind, Mask: a.Mask})
				}
				out = append(out, SearchHit{Kind: "对象", DomainID: d.ID, DomainName: d.Name, Object: o.Name, Name: o.Name,
					Detail: o.Description, Attributes: hitAttrs})
			}
		}
		for _, o := range objs {
			if o.Status != ObjectPublished {
				continue
			}
			for _, a := range attrsByObject[o.ID] {
				if strings.Contains(strings.ToLower(a.Name), kw) {
					out = append(out, SearchHit{Kind: "属性", DomainID: d.ID, DomainName: d.Name, Object: o.Name, Name: o.Name + "." + a.Name, Detail: a.Bind})
				}
			}
		}
		rels, _ := e.repo.ListRelations(ctx, tenantID, d.ID)
		for _, r := range rels {
			if r.Status != ObjectPublished {
				continue
			}
			if strings.Contains(strings.ToLower(r.Name), kw) {
				out = append(out, SearchHit{Kind: "关系", DomainID: d.ID, DomainName: d.Name,
					Object: objNameOf(objs, r.FromObjectID), Name: r.Name,
					Detail: objNameOf(objs, r.FromObjectID) + " → " + objNameOf(objs, r.ToObjectID)})
			}
		}
	}
	// 语义召回合并(best-effort):嵌入模型未注入/索引不可用时静默保持纯关键词
	out = e.mergeSemanticHits(ctx, tenantID, out, keyword, domains, domainIDs)
	return out, nil
}

// filterDomainsByNameOrID 域范围过滤:绑定值允许域 ID 或域名称(智能体配置两种都可能出现)。
func filterDomainsByNameOrID(domains []Domain, want []string) []Domain {
	allow := map[string]bool{}
	for _, w := range want {
		allow[w] = true
	}
	out := domains[:0]
	for _, d := range domains {
		if allow[d.ID] || allow[d.Name] {
			out = append(out, d)
		}
	}
	return out
}

func objNameOf(objs []Object, id string) string {
	for _, o := range objs {
		if o.ID == id {
			return o.Name
		}
	}
	return id
}

// TracePath finds the shortest relation path between two published objects (BFS).
func (e *Engine) TracePath(ctx context.Context, tenantID uint64, fromName, toName string) ([][]string, error) {
	return e.TracePathScoped(ctx, tenantID, fromName, toName, nil)
}

// TracePathScoped narrows the BFS to the given domains (nil/空 = 全域)。
func (e *Engine) TracePathScoped(ctx context.Context, tenantID uint64, fromName, toName string, domainIDs []string) ([][]string, error) {
	domains, err := e.repo.ListDomains(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	if len(domainIDs) > 0 {
		domains = filterDomainsByNameOrID(domains, domainIDs)
	}
	type node struct {
		name  string
		edges []struct {
			to  string
			rel string
		}
	}
	index := map[string]*node{}
	addEdge := func(from, to, rel string) {
		n, ok := index[from]
		if !ok {
			n = &node{name: from}
			index[from] = n
		}
		n.edges = append(n.edges, struct {
			to  string
			rel string
		}{to, rel})
	}
	// 全局对象索引:跨域关系(如 销售域订单 → 物流域发货单)的端点对象不在
	// 关系所属域里,按域建索引会让 published/fromName 查不到而静默丢边
	// (端到端实测踩过:三域贯通路径 count=0)。
	nameOf := map[string]string{}
	published := map[string]bool{}
	for _, d := range domains {
		objs, _ := e.repo.ListObjects(ctx, tenantID, d.ID)
		for _, o := range objs {
			nameOf[o.ID] = o.Name
			published[o.ID] = o.Status == ObjectPublished
		}
	}
	for _, d := range domains {
		rels, _ := e.repo.ListRelations(ctx, tenantID, d.ID)
		for _, r := range rels {
			if r.Status != ObjectPublished || !published[r.FromObjectID] || !published[r.ToObjectID] {
				continue
			}
			addEdge(nameOf[r.FromObjectID], nameOf[r.ToObjectID], r.Name)
		}
	}
	// BFS
	type qItem struct {
		name string
		path []string
	}
	visited := map[string]bool{}
	queue := []qItem{{name: fromName, path: []string{fromName}}}
	var paths [][]string
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if cur.name == toName {
			paths = append(paths, cur.path)
			continue
		}
		// 上限 12 个元素 = 6 跳:三域贯通(销售→物流,7 元素)与灾备五跳链
		// (数据域→服务器→时间点→任务→作业→验证,11 元素)都要走得通。
		if visited[cur.name] || len(cur.path) > 12 {
			continue
		}
		visited[cur.name] = true
		if n := index[cur.name]; n != nil {
			for _, edge := range n.edges {
				if !visited[edge.to] {
					next := append(append([]string{}, cur.path...), edge.rel, edge.to)
					queue = append(queue, qItem{name: edge.to, path: next})
				}
			}
		}
	}
	return paths, nil
}

// QueryResult is kg_query_sql's outcome.
type QueryResult struct {
	SQL     string           `json:"sql"`
	Columns []string         `json:"columns"`
	Rows    []map[string]any `json:"rows"`
	Elapsed string           `json:"elapsed"`
	Source  string           `json:"source"` // 连接名 · 只读 · 下推回源
}

// ExecuteObjectQuery synthesizes and executes a whitelisted SELECT against the
// published object's bound physical table (Ontology2SQL 白名单,§5.5).
func (e *Engine) ExecuteObjectQuery(ctx context.Context, tenantID uint64, userID, objectName string, filters map[string]string, limit int) (*QueryResult, error) {
	return e.ExecuteObjectQueryScoped(ctx, tenantID, userID, objectName, filters, limit, nil)
}

// ExecuteObjectQueryScoped limits object resolution to the given domains
// (nil/空 = 全域;智能体绑定节语义), and enforces the requesting user's domain
// grant on the resolved target. userID is the asker, not the agent owner:
// agent domain binding is a capability boundary, not a person's permission.
func (e *Engine) ExecuteObjectQueryScoped(ctx context.Context, tenantID uint64, userID, objectName string, filters map[string]string, limit int, domainIDs []string) (*QueryResult, error) {
	domains, _ := e.repo.ListDomains(ctx, tenantID)
	if len(domainIDs) > 0 {
		// 先按提问者授权裁剪,再做对象解析:无权域里的对象直接不可见,
		// 避免用"对象是否存在"的差异做域内枚举。
		authorized, err := e.AuthorizedDomainScope(ctx, tenantID, userID, domainIDs, GrantViewer)
		if err != nil {
			return nil, err
		}
		domains = filterDomainsByNameOrID(domains, authorized)
	}
	var target *Object
	var targetDomainID string
	var attrs []Attribute
	var conn *Connection
	for _, d := range domains {
		objs, _ := e.repo.ListObjects(ctx, tenantID, d.ID)
		for i := range objs {
			o := &objs[i]
			if o.Status == ObjectPublished && (strings.EqualFold(o.Name, objectName) || aliasEquals(o.Alias, objectName)) {
				target = o
				targetDomainID = d.ID
				attrs, _ = e.repo.ListAttributes(ctx, tenantID, o.ID)
				break
			}
		}
		if target != nil {
			break
		}
	}
	if target == nil {
		return nil, fmt.Errorf(
			"本体中没有已发布的对象「%s」：请确认智能体已绑定该对象所属的业务域，且对象已发布（不是草稿）",
			objectName)
	}
	if err := e.AuthorizeDomainAccess(ctx, tenantID, userID, targetDomainID, GrantViewer); err != nil {
		return nil, err
	}
	bindCols := map[string]Attribute{} // 列名/属性名(lower) -> 绑定
	var bindParts []string             // conn.table.column
	for _, a := range attrs {
		if a.Bind == "" {
			continue
		}
		parts := strings.SplitN(a.Bind, ".", 3)
		if len(parts) != 3 {
			continue
		}
		bindParts = append(bindParts, a.Bind)
		bindCols[strings.ToLower(parts[2])] = a
		bindCols[strings.ToLower(a.Name)] = a
	}
	if len(bindCols) == 0 {
		return nil, fmt.Errorf(
			"对象「%s」没有已绑定的物理字段：无法下推 SQL，请先在业务建模中为该对象绑定数据源表字段",
			objectName)
	}
	// 脱敏列不得作为筛选条件:否则输出虽然打码,等式/like 仍能确认或还原原值。
	masked := newMaskedAttrPlan(attrs)
	if err := masked.checkFilters(filters); err != nil {
		return nil, err
	}
	// 白名单:SELECT 列与 WHERE 列必须来自绑定集合
	selectCols := bindParts
	where := []string{}
	args := []any{}
	for col, val := range filters {
		a, ok := bindCols[strings.ToLower(col)]
		if !ok {
			return nil, fmt.Errorf("列「%s」不在白名单(该对象绑定的列之外)", col)
		}
		parts := strings.SplitN(a.Bind, ".", 3)
		where = append(where, fmt.Sprintf("%s = ?", quoteIdent(parts[2])))
		args = append(args, val)
	}
	if limit <= 0 || limit > 50 {
		limit = 50
	}
	// 所有绑定必须来自同一连接.表(否则属于跨连接对齐,不能单表下推)
	tableRef := ""
	for _, bp := range bindParts {
		parts := strings.SplitN(bp, ".", 3)
		ref := parts[0] + "." + parts[1]
		if tableRef == "" {
			tableRef = ref
		} else if tableRef != ref {
			return nil, fmt.Errorf("对象「%s」的绑定跨越多表,需通过关系路径下推(暂不支持)", objectName)
		}
	}
	refParts := strings.SplitN(tableRef, ".", 2)
	connName, tableName := refParts[0], refParts[1]
	conn, err := e.repo.GetConnectionByName(ctx, tenantID, connName)
	if err != nil {
		return nil, fmt.Errorf("绑定引用的连接「%s」不存在：请检查数据连接是否已被删除或改名", connName)
	}
	// 知识库挂载连接:走 knowledges 元数据白名单下推(gorm 直查平台库)
	if conn.Kind == ConnKindKB {
		return e.KBDocumentQuery(ctx, tenantID, conn, attrs, filters, limit)
	}

	// API 连接:调用 API 并解析 JSON 响应
	if conn.Kind == ConnKindAPI {
		return e.APIQuery(ctx, tenantID, conn, attrs, filters, limit)
	}

	// DuckDB 连接:直接查询 DuckDB 文件
	if conn.Kind == ConnKindDuckDB {
		return e.DuckDBQuery(ctx, tenantID, conn, attrs, filters, limit)
	}

	_ = tableName
	// 文件连接没有 SQL 下推通道,给出可读指引而不是密码学报错。
	if conn.Kind != ConnKindDB {
		return nil, fmt.Errorf("对象「%s」绑定的是 %s 连接(%s),不支持 SQL 下推;请通过受治理行动或关系路径获取该数据", objectName, conn.Kind, conn.Name)
	}
	cfg, err := e.connectionConfig(conn)
	if err != nil {
		return nil, err
	}
	adapter, ok := dbinspector.Get(conn.DBType)
	if !ok {
		return nil, fmt.Errorf("连接类型 %s 不支持 SQL 下推", conn.DBType)
	}
	if cfg.Port == 0 {
		cfg.Port = adapter.DefaultPort()
	}
	dial, err := adapter.Dialector(cfg)
	if err != nil {
		return nil, err
	}
	colList := make([]string, 0, len(selectCols))
	for _, bp := range selectCols {
		colList = append(colList, quoteIdent(strings.SplitN(bp, ".", 3)[2]))
	}
	sqlText := fmt.Sprintf("SELECT %s FROM %s", strings.Join(colList, ", "), quoteIdent(tableName))
	if len(where) > 0 {
		sqlText += " WHERE " + strings.Join(where, " AND ")
	}
	sqlText += fmt.Sprintf(" LIMIT %d", limit)

	db, err := gorm.Open(dial, &gorm.Config{DisableAutomaticPing: true})
	if err != nil {
		return nil, fmt.Errorf("下推连接失败（数据源不可达或凭据无效）: %w", err)
	}
	sqlDB, _ := db.DB()
	if sqlDB != nil {
		sqlDB.SetMaxOpenConns(100)
		sqlDB.SetMaxIdleConns(10)
		sqlDB.SetConnMaxLifetime(time.Hour)
		defer sqlDB.Close()
	}
	start := time.Now()
	rows, err := db.Raw(sqlText, args...).Rows()
	if err != nil {
		return nil, fmt.Errorf("下推查询失败（源库执行 SQL 失败，非平台数据库故障）: %w", err)
	}
	defer rows.Close()
	cols, _ := rows.Columns()
	result := &QueryResult{
		SQL:     sqlText,
		Columns: cols,
		Rows:    []map[string]any{},
		Source:  fmt.Sprintf("%s · 只读 · 数据不出域", conn.Name),
	}
	for rows.Next() {
		values := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range values {
			ptrs[i] = &values[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		row := map[string]any{}
		for i, c := range cols {
			v := values[i]
			if b, ok := v.([]byte); ok {
				v = string(b)
			}
			row[c] = v
		}
		result.Rows = append(result.Rows, row)
	}
	masked.maskRows(result.Rows)
	result.Elapsed = time.Since(start).String()
	return result, nil
}

// APIQuery executes a query against an API connection and returns the results
// as a QueryResult. It calls the API, parses the JSON response, and extracts
// the fields based on the object's attribute bindings.
func (e *Engine) APIQuery(ctx context.Context, tenantID uint64, conn *Connection, attrs []Attribute, filters map[string]string, limit int) (*QueryResult, error) {
	// Build the API URL with query parameters
	apiURL := conn.URL
	if apiURL == "" {
		return nil, fmt.Errorf("API 连接缺少 URL")
	}
	// 筛选在内存中对原始响应执行;脱敏列必须先拒绝,否则等式筛选就是确认原值的 oracle。
	masked := newMaskedAttrPlan(attrs)
	if err := masked.checkFilters(filters); err != nil {
		return nil, err
	}

	// Parse auth data if encrypted
	var authData map[string]string
	if conn.AuthEnc != "" {
		plain, err := decryptSecret(e.cfg.SecretKey, conn.AuthEnc)
		if err != nil {
			return nil, fmt.Errorf("解密认证信息失败: %w", err)
		}
		_ = json.Unmarshal([]byte(plain), &authData)
	}

	// Call the API
	probe, err := ProbeAPI(ctx, apiURL, conn.AuthType, authData)
	if err != nil {
		return nil, fmt.Errorf("API 调用失败: %w", err)
	}

	// Parse the JSON response
	jsonData, ok := probe.Sample.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("API 返回的数据格式不正确，期望 JSON 对象")
	}

	// Extract the data array or object
	// For our mock API, the structure is: {"code": 0, "data": {...}}
	var dataToProcess any
	if dataField, ok := jsonData["data"]; ok {
		dataToProcess = dataField
	} else {
		dataToProcess = jsonData
	}

	// Build column list from attributes
	columns := []string{}
	for _, attr := range attrs {
		if attr.Bind != "" {
			// Extract the field name from the bind path (e.g., "IoT传感器平台.endpoint.equipment_id" -> "equipment_id")
			parts := strings.SplitN(attr.Bind, ".", 3)
			if len(parts) == 3 {
				columns = append(columns, parts[2])
			}
		}
	}

	// Convert data to rows
	rows := []map[string]any{}

	// Handle different data structures
	switch data := dataToProcess.(type) {
	case map[string]any:
		// Single object - convert to single row
		row := map[string]any{}
		for _, col := range columns {
			if val, ok := extractJSONField(data, col); ok {
				row[col] = val
			}
		}
		rows = append(rows, row)
	case []any:
		// Array of objects - convert to multiple rows
		for i, item := range data {
			if i >= limit {
				break
			}
			if obj, ok := item.(map[string]any); ok {
				row := map[string]any{}
				for _, col := range columns {
					if val, ok := extractJSONField(obj, col); ok {
						row[col] = val
					}
				}
				rows = append(rows, row)
			}
		}
	default:
		return nil, fmt.Errorf("不支持的数据格式")
	}

	// Apply filters
	if len(filters) > 0 {
		filteredRows := []map[string]any{}
		for _, row := range rows {
			match := true
			for col, val := range filters {
				if rowVal, ok := row[col]; ok {
					if fmt.Sprintf("%v", rowVal) != val {
						match = false
						break
					}
				} else {
					match = false
					break
				}
			}
			if match {
				filteredRows = append(filteredRows, row)
			}
		}
		rows = filteredRows
	}

	// Build SQL representation (for debugging)
	sqlText := fmt.Sprintf("GET %s", apiURL)
	if len(filters) > 0 {
		sqlText += " (filtered)"
	}

	masked.maskRows(rows)
	return &QueryResult{
		SQL:     sqlText,
		Columns: columns,
		Rows:    rows,
		Elapsed: fmt.Sprintf("%dms", probe.LatencyMS),
		Source:  fmt.Sprintf("%s · API · 实时数据", conn.Name),
	}, nil
}

// extractJSONField extracts a field value from a JSON object, supporting dot notation
func extractJSONField(obj map[string]any, field string) (any, bool) {
	parts := strings.Split(field, ".")
	var current any = obj

	for _, part := range parts {
		if m, ok := current.(map[string]any); ok {
			current, ok = m[part]
			if !ok {
				return nil, false
			}
		} else {
			return nil, false
		}
	}

	return current, true
}

// quoteIdent guards a table/column identifier (allowlist letters, digits, _, $).
func quoteIdent(s string) string {
	clean := strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '$' {
			return r
		}
		return -1
	}, s)
	if clean == "" {
		return "id"
	}
	return clean
}

// DuckDBQuery queries data from a DuckDB connection.
func (e *Engine) DuckDBQuery(ctx context.Context, tenantID uint64, conn *Connection, attrs []Attribute, filters map[string]string, limit int) (*QueryResult, error) {
	start := time.Now()

	// Extract table name from the first attribute's bind path
	if len(attrs) == 0 {
		return nil, fmt.Errorf("对象没有绑定任何属性")
	}
	// WHERE 直接拼在 DuckDB 上,脱敏列必须先拒绝。
	masked := newMaskedAttrPlan(attrs)
	if err := masked.checkFilters(filters); err != nil {
		return nil, err
	}

	// Bind format: "connName.tableName.columnName"
	firstBind := attrs[0].Bind
	parts := strings.SplitN(firstBind, ".", 3)
	if len(parts) < 3 {
		return nil, fmt.Errorf("属性绑定格式错误: %s", firstBind)
	}
	tableName := parts[1]

	// Build column list
	columns := make([]string, 0, len(attrs))
	for _, attr := range attrs {
		bindParts := strings.SplitN(attr.Bind, ".", 3)
		if len(bindParts) == 3 {
			columns = append(columns, fmt.Sprintf("\"%s\"", sanitizeColumnName(bindParts[2])))
		}
	}

	if len(columns) == 0 {
		return nil, fmt.Errorf("没有有效的列绑定")
	}

	// Build WHERE clause from filters
	whereClauses := []string{}
	for key, value := range filters {
		whereClauses = append(whereClauses, fmt.Sprintf("\"%s\" = '%s'", sanitizeColumnName(key), strings.ReplaceAll(value, "'", "''")))
	}

	whereSQL := ""
	if len(whereClauses) > 0 {
		whereSQL = " WHERE " + strings.Join(whereClauses, " AND ")
	}

	// Build final query
	querySQL := fmt.Sprintf("SELECT %s FROM \"%s\"%s LIMIT %d",
		strings.Join(columns, ", "),
		tableName,
		whereSQL,
		limit,
	)

	// Open DuckDB
	duckdbPath := conn.Database
	if duckdbPath == "" {
		duckdbPath = "data/duckdb/weknora.db"
	}

	db, err := sql.Open("duckdb", duckdbPath)
	if err != nil {
		return nil, fmt.Errorf("打开 DuckDB 失败: %w", err)
	}
	defer db.Close()

	// Execute query
	rows, err := db.QueryContext(ctx, querySQL)
	if err != nil {
		return nil, fmt.Errorf("DuckDB 查询失败: %w", err)
	}
	defer rows.Close()

	// Get column names from result
	resultColumns, err := rows.Columns()
	if err != nil {
		return nil, fmt.Errorf("获取列名失败: %w", err)
	}

	// Scan rows
	resultRows := []map[string]any{}
	for rows.Next() {
		values := make([]any, len(resultColumns))
		valuePtrs := make([]any, len(resultColumns))
		for i := range values {
			valuePtrs[i] = &values[i]
		}

		if err := rows.Scan(valuePtrs...); err != nil {
			return nil, fmt.Errorf("扫描行数据失败: %w", err)
		}

		row := make(map[string]any)
		for i, col := range resultColumns {
			val := values[i]
			// Convert []byte to string for better readability
			if b, ok := val.([]byte); ok {
				row[col] = string(b)
			} else {
				row[col] = val
			}
		}
		resultRows = append(resultRows, row)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("遍历结果失败: %w", err)
	}

	masked.maskRows(resultRows)
	return &QueryResult{
		SQL:     querySQL,
		Columns: resultColumns,
		Rows:    resultRows,
		Elapsed: fmt.Sprintf("%.2fms", float64(time.Since(start).Microseconds())/1000.0),
		Source:  fmt.Sprintf("%s · duckdb · 下推", conn.Name),
	}, nil
}

// SubgraphNode 子图节点
type SubgraphNode struct {
	Kind       string    `json:"kind"` // 对象|属性
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	DomainID   string    `json:"domainId"`
	DomainName string    `json:"domainName"`
	Attributes []HitAttr `json:"attributes,omitempty"`
	Depth      int       `json:"depth"` // 距离中心节点的跳数
}

// SubgraphEdge 子图边
type SubgraphEdge struct {
	From     string `json:"from"`     // 节点 ID
	To       string `json:"to"`       // 节点 ID
	Relation string `json:"relation"` // 关系名称
}

// Subgraph 子图结果
type Subgraph struct {
	Center string         `json:"center"` // 中心对象名
	Nodes  []SubgraphNode `json:"nodes"`
	Edges  []SubgraphEdge `json:"edges"`
	Depth  int            `json:"depth"` // 实际展开深度
}

// GetSubgraph 以指定对象为中心，BFS 展开 N 跳内的关联对象/属性/关系
func (e *Engine) GetSubgraph(ctx context.Context, tenantID uint64, centerObject string, maxDepth int) (*Subgraph, error) {
	return e.GetSubgraphScoped(ctx, tenantID, centerObject, maxDepth, nil)
}

// GetSubgraphScoped 限定域范围的子图查询。
// 分层批量查询:每层固定 3 次 DB 往返(关系/对象/属性),查询次数与节点数无关,
// 结果顺序与旧的逐节点 BFS 保持一致(边按关系创建序、节点按发现序)。
func (e *Engine) GetSubgraphScoped(ctx context.Context, tenantID uint64, centerObject string, maxDepth int, domainIDs []string) (*Subgraph, error) {
	if maxDepth <= 0 || maxDepth > 5 {
		maxDepth = 2 // 默认 2 跳，最大 5 跳
	}

	// 查找中心对象
	domains, err := e.repo.ListDomains(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	if len(domainIDs) > 0 {
		domains = filterDomainsByNameOrID(domains, domainIDs)
	}
	if len(domains) == 0 {
		return nil, fmt.Errorf("未找到已发布的对象: %s", centerObject)
	}
	allowedDomainIDs := make([]string, 0, len(domains))
	for i := range domains {
		allowedDomainIDs = append(allowedDomainIDs, domains[i].ID)
	}
	// 一次点查替代「域×对象」全表扫描;排序保持旧扫描顺序。
	centerObj, err := e.repo.FindPublishedObjectByNameOrID(ctx, tenantID, centerObject, allowedDomainIDs)
	if err != nil {
		return nil, fmt.Errorf("未找到已发布的对象: %s", centerObject)
	}
	var centerDomain *Domain
	for i := range domains {
		if domains[i].ID == centerObj.DomainID {
			centerDomain = &domains[i]
			break
		}
	}
	if centerDomain == nil {
		return nil, fmt.Errorf("未找到已发布的对象: %s", centerObject)
	}

	hitAttrsOf := func(attrs []Attribute) []HitAttr {
		out := make([]HitAttr, 0, len(attrs))
		for _, a := range attrs {
			out = append(out, HitAttr{Name: a.Name, Type: a.Type, Required: a.Required, Bind: a.Bind, Mask: a.Mask})
		}
		return out
	}

	nodes := []SubgraphNode{}
	edges := []SubgraphEdge{}
	visited := map[string]bool{centerObj.ID: true}
	addedEdges := map[string]bool{}

	// 添加中心节点
	centerAttrs, _ := e.repo.ListAttributes(ctx, tenantID, centerObj.ID)
	nodes = append(nodes, SubgraphNode{
		Kind:       "对象",
		ID:         centerObj.ID,
		Name:       centerObj.Name,
		DomainID:   centerDomain.ID,
		DomainName: centerDomain.Name,
		Attributes: hitAttrsOf(centerAttrs),
		Depth:      0,
	})

	actualDepth := 0
	level := []*Object{centerObj}
	for depth := 0; depth < maxDepth && len(level) > 0; depth++ {
		levelIDs := make([]string, 0, len(level))
		for _, o := range level {
			levelIDs = append(levelIDs, o.ID)
		}
		// 关系始终按中心对象所在域限定(不跨域展开)。
		rels, _ := e.repo.ListRelationsByObjectIDs(ctx, tenantID, centerDomain.ID, levelIDs)

		candidates := make([]string, 0, len(rels))
		seenCandidate := map[string]bool{}
		for _, cur := range level {
			for _, rel := range rels {
				var neighborID string
				if rel.FromObjectID == cur.ID {
					neighborID = rel.ToObjectID
				} else if rel.ToObjectID == cur.ID {
					neighborID = rel.FromObjectID
				} else {
					continue
				}
				if addedEdges[rel.ID] {
					continue
				}
				addedEdges[rel.ID] = true
				edges = append(edges, SubgraphEdge{From: cur.ID, To: neighborID, Relation: rel.Name})
				if visited[neighborID] || seenCandidate[neighborID] {
					continue
				}
				seenCandidate[neighborID] = true
				candidates = append(candidates, neighborID)
			}
		}
		if len(candidates) == 0 {
			break
		}

		objs, _ := e.repo.ListObjectsByIDs(ctx, tenantID, candidates)
		objByID := make(map[string]*Object, len(objs))
		for i := range objs {
			objByID[objs[i].ID] = &objs[i]
		}
		attrs, _ := e.repo.ListAttributesByObjectIDs(ctx, tenantID, candidates)
		attrsByObj := make(map[string][]Attribute, len(candidates))
		for _, a := range attrs {
			attrsByObj[a.ObjectID] = append(attrsByObj[a.ObjectID], a)
		}

		next := make([]*Object, 0, len(candidates))
		for _, id := range candidates {
			obj := objByID[id]
			if obj == nil || obj.Status != ObjectPublished || visited[id] {
				continue
			}
			visited[id] = true
			nodes = append(nodes, SubgraphNode{
				Kind:       "对象",
				ID:         id,
				Name:       obj.Name,
				DomainID:   centerDomain.ID,
				DomainName: centerDomain.Name,
				Attributes: hitAttrsOf(attrsByObj[id]),
				Depth:      depth + 1,
			})
			next = append(next, obj)
			if depth+1 > actualDepth {
				actualDepth = depth + 1
			}
		}
		level = next
	}

	return &Subgraph{
		Center: centerObj.Name,
		Nodes:  nodes,
		Edges:  edges,
		Depth:  actualDepth,
	}, nil
}

// RAGEnhancement RAG 增强上下文
type RAGEnhancement struct {
	Question         string   `json:"question"`
	MentionedObjects []string `json:"mentionedObjects"` // 问题中涉及的对象
	MentionedAttrs   []string `json:"mentionedAttrs"`   // 问题中涉及的属性
	Suggestions      []string `json:"suggestions"`      // 查询建议
	Context          string   `json:"context"`          // 增强上下文描述
}

// EnhanceRAG 分析问题涉及的对象/属性，返回增强上下文
func (e *Engine) EnhanceRAG(ctx context.Context, tenantID uint64, question string) (*RAGEnhancement, error) {
	return e.EnhanceRAGScoped(ctx, tenantID, question, nil)
}

// EnhanceRAGScoped 限定域范围的 RAG 增强
func (e *Engine) EnhanceRAGScoped(ctx context.Context, tenantID uint64, question string, domainIDs []string) (*RAGEnhancement, error) {
	// 简单关键词提取（可后续接入 NLP）
	hits, err := e.SearchPublishedScoped(ctx, tenantID, question, domainIDs)
	if err != nil {
		return nil, err
	}

	mentionedObjects := []string{}
	mentionedAttrs := []string{}
	seen := map[string]bool{}

	for _, h := range hits {
		if h.Kind == "对象" && !seen[h.Name] {
			mentionedObjects = append(mentionedObjects, h.Name)
			seen[h.Name] = true
		}
		for _, a := range h.Attributes {
			if !seen[a.Name] {
				mentionedAttrs = append(mentionedAttrs, a.Name)
				seen[a.Name] = true
			}
		}
	}

	// 生成查询建议
	suggestions := []string{}
	if len(mentionedObjects) > 0 {
		suggestions = append(suggestions, fmt.Sprintf("使用 kg_query_sql 查询 %s 的数据", mentionedObjects[0]))
	}
	if len(mentionedObjects) >= 2 {
		suggestions = append(suggestions, fmt.Sprintf("使用 kg_trace_path 查找 %s 到 %s 的关系路径", mentionedObjects[0], mentionedObjects[1]))
	}
	if len(hits) == 0 {
		suggestions = append(suggestions, "未找到匹配的本体对象，请检查问题描述或扩大搜索范围")
	}

	// 生成上下文描述
	context := ""
	if len(mentionedObjects) > 0 {
		context = fmt.Sprintf("问题涉及 %d 个业务对象: %s", len(mentionedObjects), strings.Join(mentionedObjects, ", "))
		if len(mentionedAttrs) > 0 {
			context += fmt.Sprintf("，%d 个属性: %s", len(mentionedAttrs), strings.Join(mentionedAttrs[:min(5, len(mentionedAttrs))], ", "))
		}
	} else {
		context = "未识别到明确的本体对象，建议先使用 kg_search 探索可用对象"
	}

	return &RAGEnhancement{
		Question:         question,
		MentionedObjects: mentionedObjects,
		MentionedAttrs:   mentionedAttrs,
		Suggestions:      suggestions,
		Context:          context,
	}, nil
}
