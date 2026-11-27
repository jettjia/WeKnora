package ontology

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	_ "github.com/duckdb/duckdb-go/v2"
)

// 语义问数供给侧(§5.5):本体映射 / 绑定取数路径 / 白名单 SQL / 追溯。
// 安全契约:SQL 全部由平台按已发布的物理绑定合成,LLM 永远不给自由 SQL;
// 只允许 SELECT、只允许绑定里出现过的 连接.表.列,行数上限硬编码。

// HitAttr is one published attribute attached to an object hit, so the model
// can answer "这个对象有哪些属性/绑定" from kg_search alone (批次B2 补强).
type HitAttr struct {
	ID       string `json:"id,omitempty"`
	Name     string `json:"name"`
	Type     string `json:"type"`
	Required bool   `json:"required"`
	Bind     string `json:"bind,omitempty"`
	Mask     string `json:"mask,omitempty"`
	// Note carries the author's unit/semantics ("MB", "秒"). Discovery must not
	// force the caller to guess a unit before it can report a metric.
	Note string `json:"note,omitempty"`
}

// HitMetric is a published metric attached to an object hit. It contains no
// expression or Cube member, so discovery cannot be mistaken for execution.
type HitMetric struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// SearchHit is one kg_search result.
type SearchHit struct {
	ObjectID    string      `json:"object_id,omitempty"`
	AttributeID string      `json:"attribute_id,omitempty"`
	MetricID    string      `json:"metric_id,omitempty"`
	ElementID   string      `json:"element_id,omitempty"`
	Kind        string      `json:"kind"` // 对象|属性|关系
	DomainID    string      `json:"domainId"`
	DomainName  string      `json:"domainName"`
	Object      string      `json:"object"`
	Name        string      `json:"name"`
	Detail      string      `json:"detail"`
	Attributes  []HitAttr   `json:"attributes,omitempty"`
	Metrics     []HitMetric `json:"metrics,omitempty"`
	Keywords    []string    `json:"keywords,omitempty"`
	// ReadVia is the coarse channel for an object hit (cube/db/api/kb/duckdb/
	// file/mixed/none). It lets kg_search tell the caller which tool to use
	// before a failed kg_query, without exposing physical bindings.
	ReadVia string `json:"readVia,omitempty"`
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
					hitAttrs = append(hitAttrs, HitAttr{Name: a.Name, Type: a.Type, Required: a.Required, Bind: a.Bind, Mask: a.Mask, Note: a.Note})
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
		attach := func(name, other string) {
			n, ok := index[name]
			if !ok {
				n = &node{name: name}
				index[name] = n
			}
			n.edges = append(n.edges, struct {
				to  string
				rel string
			}{other, rel})
		}
		attach(from, to)
		// A relation is stored in one direction but connects two objects. The
		// studio asks "how are these two connected", not "what can I reach going
		// forwards", so the edge is traversable from either end.
		if from != to {
			attach(to, from)
		}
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
	SQL      string             `json:"sql"`
	Columns  []string           `json:"columns"`
	Rows     []map[string]any   `json:"rows"`
	Elapsed  string             `json:"elapsed"`
	Source   string             `json:"source"` // 连接名 · 只读 · 下推回源
	Metadata *CubeQueryMetadata `json:"metadata,omitempty"`
	// Fields explains every output column. Cube identifies columns by published
	// business ID, so without this an agent sees rows keyed by UUIDs and can only
	// guess what each value means. It carries semantic metadata already visible
	// in the catalog, never a physical binding or SQL expression.
	Fields []QueryField `json:"fields,omitempty"`
}

// QueryField is the meaning of one output column: the stable business ID, the
// author's name and unit/semantics, and (for enum attributes) the vocabulary
// labels that bound the value. Metrics carry their aggregation and window
// instead of an expression.
type QueryField struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Object string `json:"object,omitempty"`
	Kind   string `json:"kind"` // attribute | metric
	Type   string `json:"type,omitempty"`
	Note   string `json:"note,omitempty"`
	Mask   string `json:"mask,omitempty"`
	// EnumValues lists the vocabulary labels, not a raw-value mapping. The
	// ontology does not store which label belongs to which raw code, so callers
	// must not invent that mapping.
	EnumValues  []string `json:"enumValues,omitempty"`
	Aggregation string   `json:"aggregation,omitempty"`
	Window      string   `json:"window,omitempty"`
	Granularity string   `json:"granularity,omitempty"`
}

// ExecuteObjectQuery synthesizes and executes a whitelisted SELECT against the
// published object's bound physical table (Ontology2SQL 白名单,§5.5).
func (e *Engine) ExecuteObjectQuery(ctx context.Context, tenantID uint64, userID, objectName string, filters map[string]string, limit int) (*QueryResult, error) {
	return e.ExecuteObjectQueryScoped(ctx, tenantID, userID, objectName, filters, limit, nil)
}

// CountObjectQueryScoped reports the exact row count of one published object in
// the caller's authorized scope. "How many rows does object X have?" could not
// be answered before: kg_query_sql capped at 50 rows and refused COUNT, so the
// model either guessed or gave up. Every authorization, mask and connection
// recheck of ExecuteObjectQueryScoped applies here too.
func (e *Engine) CountObjectQueryScoped(ctx context.Context, tenantID uint64, userID, objectName string, filters map[string]string, domainIDs []string) (*QueryResult, error) {
	return e.resolveObjectQuery(ctx, tenantID, userID, objectName, filters, 0, domainIDs, true)
}

// ExecuteObjectQueryScoped limits object resolution to the given domains
// (nil/空 = 全域;智能体绑定节语义), and enforces the requesting user's domain
// grant on the resolved target. userID is the asker, not the agent owner:
// agent domain binding is a capability boundary, not a person's permission.
func (e *Engine) ExecuteObjectQueryScoped(ctx context.Context, tenantID uint64, userID, objectName string, filters map[string]string, limit int, domainIDs []string) (*QueryResult, error) {
	return e.resolveObjectQuery(ctx, tenantID, userID, objectName, filters, limit, domainIDs, false)
}

func (e *Engine) resolveObjectQuery(ctx context.Context, tenantID uint64, userID, objectName string, filters map[string]string, limit int, domainIDs []string, count bool) (*QueryResult, error) {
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
	var target, idTarget *Object
	matches := map[string]Object{}
	for _, d := range domains {
		objs, err := e.repo.ListObjects(ctx, tenantID, d.ID)
		if err != nil {
			return nil, err
		}
		for i := range objs {
			o := objs[i]
			if o.Status != ObjectPublished {
				continue
			}
			if o.ID == objectName {
				copy := o
				idTarget = &copy
			}
			if strings.EqualFold(o.Name, objectName) || aliasEquals(o.Alias, objectName) {
				matches[o.ID] = o
			}
		}
	}
	if idTarget != nil {
		target = idTarget
	} else {
		if len(matches) > 1 {
			return nil, invalidInput("对象名称或别名存在歧义，请使用稳定对象 ID 或缩小业务域范围")
		}
		for _, o := range matches {
			copy := o
			target = &copy
		}
	}
	if target == nil {
		return nil, fmt.Errorf(
			"本体中没有已发布的对象「%s」：请确认智能体已绑定该对象所属的业务域，且对象已发布（不是草稿）",
			objectName)
	}
	targetDomainID := target.DomainID
	if err := e.AuthorizeDomainAccess(ctx, tenantID, userID, targetDomainID, GrantViewer); err != nil {
		return nil, err
	}
	attrs, err := e.repo.ListAttributes(ctx, tenantID, target.ID)
	if err != nil {
		return nil, err
	}
	// Freeze effective masks, including aliases of the same physical column.
	maskView := &PublishedReadView{attributes: map[string][]Attribute{target.ID: attrs}}
	attrs, err = e.publishedQueryAttributes(ctx, tenantID, maskView, target.ID)
	if err != nil {
		return nil, err
	}
	result, queryErr := e.runResolvedObjectQuery(ctx, tenantID, objectName, attrs, filters, limit, nil, count)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// The source can be slow. Discard rows and source errors when the exact
	// original domain disappears or its live grant is revoked. Disabled grant
	// enforcement preserves compatibility, but never makes deleted domains live.
	if _, err := e.repo.GetDomain(ctx, tenantID, targetDomainID); err != nil {
		return nil, forbidden("查询期间目标业务域已删除，结果已丢弃")
	}
	if err := e.AuthorizeDomainAccess(ctx, tenantID, userID, targetDomainID, GrantViewer); err != nil {
		return nil, err
	}
	maskView.attributes[target.ID] = attrs
	currentAttrs, err := e.publishedQueryAttributes(ctx, tenantID, maskView, target.ID)
	if err != nil {
		return nil, err
	}
	for i, a := range currentAttrs {
		before, err := publishedMaskRank(attrs[i].Mask)
		if err != nil {
			return nil, err
		}
		after, err := publishedMaskRank(a.Mask)
		if err != nil {
			return nil, err
		}
		if after > before {
			return nil, invalidInput("查询期间脱敏规则已收紧，结果已丢弃，请重试")
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return result, queryErr
}

// objectQueryConnectionResolver is the execution seam between workspace name
// resolution and immutable-publication stable-ID/target resolution. A supplied
// resolver is authoritative: the executor must never replace it by name.
type resolvedObjectQueryConnection struct {
	Connection   *Connection
	DBReadTarget *DBReadTarget
}

type objectQueryConnectionResolver func(context.Context, uint64, string, []Attribute) (*resolvedObjectQueryConnection, error)

// executeResolvedObjectQuery shares whitelist, masking, row cap and read-only
// executors after model resolution; it does not resolve objects or attributes.
func (e *Engine) executeResolvedObjectQuery(ctx context.Context, tenantID uint64, objectName string, attrs []Attribute, filters map[string]string, limit int, resolve objectQueryConnectionResolver) (*QueryResult, error) {
	return e.runResolvedObjectQuery(ctx, tenantID, objectName, attrs, filters, limit, resolve, false)
}

// executeResolvedObjectCount reports how many rows the object's bound table
// holds under the same whitelist, mask and connection checks as a detail query.
// Non-DB connections cannot express COUNT and fail closed.
func (e *Engine) executeResolvedObjectCount(ctx context.Context, tenantID uint64, objectName string, attrs []Attribute, filters map[string]string, resolve objectQueryConnectionResolver) (*QueryResult, error) {
	return e.runResolvedObjectQuery(ctx, tenantID, objectName, attrs, filters, 0, resolve, true)
}

func (e *Engine) runResolvedObjectQuery(ctx context.Context, tenantID uint64, objectName string, attrs []Attribute, filters map[string]string, limit int, resolve objectQueryConnectionResolver, count bool) (*QueryResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	bindCols := map[string]Attribute{} // 列名/属性名(lower) -> 绑定
	ambiguousFilters := map[string]bool{}
	var bindParts []string // conn.table.column
	boundAttrs := make([]Attribute, 0, len(attrs))
	for _, a := range attrs {
		if a.Bind == "" {
			continue
		}
		parts := strings.SplitN(a.Bind, ".", 3)
		if len(parts) != 3 || strings.TrimSpace(parts[0]) == "" || strings.TrimSpace(parts[1]) == "" || strings.TrimSpace(parts[2]) == "" {
			return nil, invalidInput("属性「%s」的物理绑定格式无效", a.Name)
		}
		boundAttrs = append(boundAttrs, a)
		bindParts = append(bindParts, a.Bind)
		for _, key := range []string{strings.ToLower(parts[2]), strings.ToLower(a.Name)} {
			if previous, ok := bindCols[key]; ok && previous.Bind != a.Bind {
				ambiguousFilters[key] = true
			}
			bindCols[key] = a
		}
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
	physicalFilters := make(map[string]string, len(filters))
	for col, val := range filters {
		if ambiguousFilters[strings.ToLower(col)] {
			return nil, invalidInput("筛选字段存在歧义")
		}
		a, ok := bindCols[strings.ToLower(col)]
		if !ok {
			return nil, fmt.Errorf("列「%s」不在白名单(该对象绑定的列之外)", col)
		}
		parts := strings.SplitN(a.Bind, ".", 3)
		if previous, exists := physicalFilters[parts[2]]; exists && previous != val {
			return nil, invalidInput("同一物理列的筛选条件冲突")
		}
		physicalFilters[parts[2]] = val
	}
	// An unmasked alias must not bypass another attribute's mask on the same
	// physical column, including in the direct SQL executor.
	if err := masked.checkFilters(physicalFilters); err != nil {
		return nil, err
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
	connName := refParts[0]
	var resolved *resolvedObjectQueryConnection
	var err error
	if resolve != nil {
		resolved, err = resolve(ctx, tenantID, connName, boundAttrs)
	} else {
		var conn *Connection
		conn, err = e.repo.GetConnectionByName(ctx, tenantID, connName)
		if err != nil {
			return nil, fmt.Errorf("绑定引用的连接「%s」不可用：请检查数据连接是否已被删除或改名: %w", connName, err)
		}
		resolved = &resolvedObjectQueryConnection{Connection: conn}
		if conn != nil && conn.Kind == ConnKindDB {
			resolved.DBReadTarget, err = resolveDBReadTarget(conn, boundAttrs)
		}
	}
	if err != nil {
		return nil, err
	}
	if resolved == nil || resolved.Connection == nil {
		return nil, invalidInput("取数连接无效")
	}
	conn := resolved.Connection
	if conn.TenantID != tenantID {
		return nil, invalidInput("取数连接无效")
	}
	if conn.Status == ConnOff {
		return nil, forbidden("取数连接已停用")
	}
	// 知识库挂载连接:复用现有执行器,但只输出模型白名单绑定的列。
	if conn.Kind == ConnKindKB {
		if count {
			return nil, invalidInput("对象「%s」绑定的是知识库挂载连接，不支持受治理计数", objectName)
		}
		result, err := e.KBDocumentQuery(ctx, tenantID, conn, boundAttrs, physicalFilters, limit)
		if err != nil {
			return nil, err
		}
		allowed := make(map[string]bool, len(boundAttrs))
		for _, a := range boundAttrs {
			allowed[bindColumnOf(a.Bind)] = true
		}
		columns := make([]string, 0, len(result.Columns))
		for _, col := range result.Columns {
			if allowed[col] {
				columns = append(columns, col)
			}
		}
		for _, row := range result.Rows {
			for col := range row {
				if !allowed[col] {
					delete(row, col)
				}
			}
		}
		result.Columns = columns
		return result, nil
	}

	// API 连接:调用 API 并解析 JSON 响应
	if conn.Kind == ConnKindAPI {
		if count {
			return nil, invalidInput("对象「%s」绑定的是 API 连接，API 采样不支持受治理计数", objectName)
		}
		result, err := e.APIQuery(ctx, tenantID, conn, boundAttrs, physicalFilters, limit)
		if err != nil {
			// API connections DO have a governed read path: whitelisted bound
			// fields, mask enforcement and filters. So a failure here is a
			// source problem, not a missing capability, and the model must be
			// able to say which. Attribute it to the object and forbid the
			// workarounds a bare transport error invites.
			return nil, invalidInput("对象「%s」的 API 连接(%s)查询失败：%v。这是数据源侧问题（地址/网络/认证或响应格式），不是权限或本体缺失；请检查该连接配置后重试，不要改用翻页、导出或沙箱脚本绕过", objectName, conn.Name, err)
		}
		return result, nil
	}

	// DuckDB 连接:直接查询 DuckDB 文件
	if conn.Kind == ConnKindDuckDB {
		if count {
			return e.DuckDBCount(ctx, tenantID, conn, boundAttrs, physicalFilters)
		}
		return e.DuckDBQuery(ctx, tenantID, conn, boundAttrs, physicalFilters, limit)
	}

	// Only DB reads use the frozen exact namespace and the read-specific opener.
	if conn.Kind != ConnKindDB {
		// Name the kind and what the caller can do instead. "不支持 SQL 下推"
		// alone sent an agent looking for another way to get the same rows
		// (50-row page, then a sandbox script); the answer has to be that this
		// object has no governed row read at all.
		return nil, fmt.Errorf("对象「%s」绑定的是%s连接(%s)，这类连接没有受治理的行读取通道：无法用 kg_query_sql/kg_query 查询该对象的实例数据。请告知用户该对象暂不可查（需为其绑定数据库连接并重新发布），不要改用翻页、导出或沙箱脚本绕过", objectName, connKindLabel(conn.Kind), conn.Name)
	}
	if count {
		return e.executeDBReadCount(ctx, tenantID, resolved, boundAttrs, physicalFilters)
	}
	return e.executeDBReadQuery(ctx, tenantID, resolved, boundAttrs, physicalFilters, limit)
}

// connKindLabel names a connection kind the way the UI does, so an error reads
// as "文件连接" instead of the raw code "file".
func connKindLabel(kind string) string {
	switch kind {
	case ConnKindDB:
		return "数据库"
	case ConnKindAPI:
		return "API"
	case ConnKindFile:
		return "文件"
	case ConnKindKB:
		return "知识库挂载"
	case ConnKindDuckDB:
		return "DuckDB"
	default:
		return kind
	}
}

// APIQuery executes a query against an API connection and returns the results
// as a QueryResult. It calls the API, parses the JSON response, and extracts
// the fields based on the object's attribute bindings. This is a bounded sample:
// only the first limit source entries (at most 50) are inspected, then filtered
// locally; it is not a full-source search, count or server-side pagination.
func (e *Engine) APIQuery(ctx context.Context, tenantID uint64, conn *Connection, attrs []Attribute, filters map[string]string, limit int) (*QueryResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 50 {
		limit = 50
	}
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

	// JSON has no independent result-set schema. Only advertise bound fields
	// actually observed in the bounded sample (explicit null still counts).
	// Derive this before filtering: a filtered-empty result retains its observed
	// schema, while an empty API array cannot establish that any field exists.
	observed := make(map[string]bool, len(columns))
	for _, row := range rows {
		for col := range row {
			observed[col] = true
		}
	}
	observedColumns := make([]string, 0, len(columns))
	for _, col := range columns {
		if observed[col] {
			observedColumns = append(observedColumns, col)
			delete(observed, col)
		}
	}
	columns = observedColumns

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

	if err := ctx.Err(); err != nil {
		return nil, err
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
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 50 {
		limit = 50
	}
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
	if err := ctx.Err(); err != nil {
		return nil, err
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

// DuckDBCount answers the governed row count for a CSV-imported object.
// It synthesizes COUNT(*) from the same frozen bindings and filters as the
// detail reader; a count must never describe rows the caller cannot read.
func (e *Engine) DuckDBCount(ctx context.Context, tenantID uint64, conn *Connection, attrs []Attribute, filters map[string]string) (*QueryResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if conn == nil || conn.Kind != ConnKindDuckDB || conn.TenantID != tenantID || conn.Status == ConnOff {
		return nil, invalidInput("取数连接不可用")
	}
	if len(attrs) == 0 {
		return nil, fmt.Errorf("对象没有绑定任何属性")
	}
	masked := newMaskedAttrPlan(attrs)
	if err := masked.checkFilters(filters); err != nil {
		return nil, err
	}
	bindParts := strings.SplitN(attrs[0].Bind, ".", 3)
	if len(bindParts) != 3 {
		return nil, fmt.Errorf("属性绑定格式错误: %s", attrs[0].Bind)
	}
	tableName := bindParts[1]
	for _, attr := range attrs {
		parts := strings.SplitN(attr.Bind, ".", 3)
		if len(parts) != 3 || parts[0] != bindParts[0] || parts[1] != tableName {
			return nil, fmt.Errorf("对象绑定的 DuckDB 表不一致，不支持跨表计数")
		}
	}
	whereClauses := make([]string, 0, len(filters))
	for key, value := range filters {
		whereClauses = append(whereClauses, fmt.Sprintf("\"%s\" = '%s'",
			sanitizeColumnName(key), strings.ReplaceAll(value, "'", "''")))
	}
	whereSQL := ""
	if len(whereClauses) > 0 {
		whereSQL = " WHERE " + strings.Join(whereClauses, " AND ")
	}
	querySQL := "SELECT COUNT(*) AS row_count FROM \"" + sanitizeColumnName(tableName) + "\"" + whereSQL
	duckdbPath := conn.Database
	if duckdbPath == "" {
		duckdbPath = "data/duckdb/weknora.db"
	}
	start := time.Now()
	db, err := sql.Open("duckdb", duckdbPath)
	if err != nil {
		return nil, fmt.Errorf("打开 DuckDB 失败: %w", err)
	}
	defer db.Close()
	var rowCount int64
	if err := db.QueryRowContext(ctx, querySQL).Scan(&rowCount); err != nil {
		return nil, invalidInput("DuckDB 计数失败（数据源不可用或源库执行失败）")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return &QueryResult{
		SQL:     querySQL,
		Columns: []string{"row_count"},
		Rows:    []map[string]any{{"row_count": rowCount}},
		Elapsed: fmt.Sprintf("%.2fms", float64(time.Since(start).Microseconds())/1000.0),
		Source:  fmt.Sprintf("%s · duckdb · 受治理计数", conn.Name),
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
		if err == ErrNotFound {
			return nil, fmt.Errorf("未找到已发布的对象: %s", centerObject)
		}
		return nil, err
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
			out = append(out, HitAttr{Name: a.Name, Type: a.Type, Required: a.Required, Bind: a.Bind, Mask: a.Mask, Note: a.Note})
		}
		return out
	}

	nodes := []SubgraphNode{}
	edges := []SubgraphEdge{}
	visited := map[string]bool{centerObj.ID: true}
	seenEdges := map[string]bool{}

	// 添加中心节点
	centerAttrs, err := e.repo.ListAttributes(ctx, tenantID, centerObj.ID)
	if err != nil {
		return nil, err
	}
	nodes = append(nodes, SubgraphNode{
		Kind:       "对象",
		ID:         centerObj.ID,
		Name:       centerObj.Name,
		DomainID:   centerObj.DomainID,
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
		// 关系所属域和端点所属域都必须等于中心域,不能借外域端点继续展开。
		rels, err := e.repo.ListRelationsByObjectIDs(ctx, tenantID, centerDomain.ID, levelIDs)
		if err != nil {
			return nil, err
		}

		// 暂存边以保留原 BFS 顺序;验证端点并添加节点后才输出。
		levelEdges := make([]SubgraphEdge, 0, len(rels))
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
				if seenEdges[rel.ID] {
					continue
				}
				seenEdges[rel.ID] = true
				levelEdges = append(levelEdges, SubgraphEdge{From: cur.ID, To: neighborID, Relation: rel.Name})
				if visited[neighborID] || seenCandidate[neighborID] {
					continue
				}
				seenCandidate[neighborID] = true
				candidates = append(candidates, neighborID)
			}
		}
		objs, err := e.repo.ListObjectsByIDs(ctx, tenantID, candidates)
		if err != nil {
			return nil, err
		}
		objByID := make(map[string]*Object, len(objs))
		validIDs := make([]string, 0, len(objs))
		for i := range objs {
			obj := &objs[i]
			if obj.Status != ObjectPublished || obj.DomainID != centerObj.DomainID {
				continue
			}
			objByID[obj.ID] = obj
			validIDs = append(validIDs, obj.ID)
		}
		// 只读取已确认属于中心域的有效端点属性,草稿/外域/孤儿属性不进入结果。
		attrs, err := e.repo.ListAttributesByObjectIDs(ctx, tenantID, validIDs)
		if err != nil {
			return nil, err
		}
		attrsByObj := make(map[string][]Attribute, len(validIDs))
		for _, a := range attrs {
			attrsByObj[a.ObjectID] = append(attrsByObj[a.ObjectID], a)
		}

		next := make([]*Object, 0, len(candidates))
		for _, id := range candidates {
			obj := objByID[id]
			if obj == nil || visited[id] {
				continue
			}
			visited[id] = true
			nodes = append(nodes, SubgraphNode{
				Kind:       "对象",
				ID:         id,
				Name:       obj.Name,
				DomainID:   obj.DomainID,
				DomainName: centerDomain.Name,
				Attributes: hitAttrsOf(attrsByObj[id]),
				Depth:      depth + 1,
			})
			next = append(next, obj)
			if depth+1 > actualDepth {
				actualDepth = depth + 1
			}
		}
		for _, edge := range levelEdges {
			if visited[edge.From] && visited[edge.To] {
				edges = append(edges, edge)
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
