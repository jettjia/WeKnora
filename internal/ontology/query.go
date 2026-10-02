package ontology

import (
	"context"
	"fmt"
	"strings"
	"time"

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
		allow := map[string]bool{}
		for _, id := range domainIDs {
			allow[id] = true
		}
		filtered := domains[:0]
		for _, d := range domains {
			if allow[d.ID] {
				filtered = append(filtered, d)
			}
		}
		domains = filtered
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
	return out, nil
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
		allow := map[string]bool{}
		for _, id := range domainIDs {
			allow[id] = true
		}
		filtered := domains[:0]
		for _, d := range domains {
			if allow[d.ID] {
				filtered = append(filtered, d)
			}
		}
		domains = filtered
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
	for _, d := range domains {
		objs, _ := e.repo.ListObjects(ctx, tenantID, d.ID)
		nameOf := map[string]string{}
		published := map[string]bool{}
		for _, o := range objs {
			nameOf[o.ID] = o.Name
			published[o.ID] = o.Status == ObjectPublished
		}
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
		if visited[cur.name] || len(cur.path) > 6 {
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
func (e *Engine) ExecuteObjectQuery(ctx context.Context, tenantID uint64, objectName string, filters map[string]string, limit int) (*QueryResult, error) {
	return e.ExecuteObjectQueryScoped(ctx, tenantID, objectName, filters, limit, nil)
}

// ExecuteObjectQueryScoped limits object resolution to the given domains
// (nil/空 = 全域;智能体绑定节语义)。
func (e *Engine) ExecuteObjectQueryScoped(ctx context.Context, tenantID uint64, objectName string, filters map[string]string, limit int, domainIDs []string) (*QueryResult, error) {
	domains, _ := e.repo.ListDomains(ctx, tenantID)
	if len(domainIDs) > 0 {
		allow := map[string]bool{}
		for _, id := range domainIDs {
			allow[id] = true
		}
		filtered := domains[:0]
		for _, d := range domains {
			if allow[d.ID] {
				filtered = append(filtered, d)
			}
		}
		domains = filtered
	}
	var target *Object
	var attrs []Attribute
	var conn *Connection
	for _, d := range domains {
		objs, _ := e.repo.ListObjects(ctx, tenantID, d.ID)
		for i := range objs {
			o := &objs[i]
			if o.Status == ObjectPublished && (strings.EqualFold(o.Name, objectName) || strings.EqualFold(o.Alias, objectName)) {
				target = o
				attrs, _ = e.repo.ListAttributes(ctx, tenantID, o.ID)
				break
			}
		}
		if target != nil {
			break
		}
	}
	if target == nil {
		return nil, fmt.Errorf("本体中没有已发布的对象「%s」", objectName)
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
		return nil, fmt.Errorf("对象「%s」没有已绑定的物理字段", objectName)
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
		return nil, fmt.Errorf("绑定引用的连接「%s」不存在", connName)
	}
	// 知识库挂载连接:走 knowledges 元数据白名单下推(gorm 直查平台库)
	if conn.Kind == ConnKindKB {
		return e.KBDocumentQuery(ctx, tenantID, conn, filters, limit)
	}
	_ = tableName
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
		return nil, fmt.Errorf("下推连接失败: %w", err)
	}
	sqlDB, _ := db.DB()
	if sqlDB != nil {
		defer sqlDB.Close()
	}
	start := time.Now()
	rows, err := db.Raw(sqlText, args...).Rows()
	if err != nil {
		return nil, fmt.Errorf("下推查询失败: %w", err)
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
	result.Elapsed = time.Since(start).String()
	return result, nil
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
