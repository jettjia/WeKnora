package ontology

// SPARQL 工作台(外部评价改进项):企业客户"我要自己查"的治理入口。
// 设计:
//   - 执行仍在引擎(semantica /api/sparql,rdflib 持有投影图);Go 是治理代理——
//     只读白名单(SELECT/ASK)、LIMIT 治理、LRU 缓存、审计,而非自己解析 SPARQL
//   - 域范围纠偏:引擎是注册表式联合图(/api/sparql 无命名图参数,类 IRI 不编码域),
//     评价的 FROM <weknora:domain-xxx> 无处落地;隔离=部署级(私有化单租户),
//     查询前加 "# weknora:domain=<名>" 注释留审计痕
//   - 模板库全部为真机验证过的查询(引擎对 IRI 有 semantica.local/entity 改写:
//     rdf:type 用裸谓词、类型宾语是 entity/owl:Class 短形,谓词双形态)
//   - 前端用等宽 textarea 而非 CodeMirror(依赖最小化,演示定位)

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"
)

// SparqlResult 引擎表格结果 + 治理元数据。
type SparqlResult struct {
	Columns   []string         `json:"columns"`
	Rows      []map[string]any `json:"rows"`
	Total     int              `json:"total"`
	Truncated bool             `json:"truncated"`
	Cached    bool             `json:"cached"`
	ElapsedMs int64            `json:"elapsedMs"`
	Scope     string           `json:"scope"`
}

var sparqlForbidden = regexp.MustCompile(`(?i)\b(INSERT|DELETE|UPDATE|DROP|CLEAR|LOAD|CREATE|MOVE|COPY|ADD|CONSTRUCT|DESCRIBE|SERVICE|SILENT)\b`)
var sparqlFirstKeyword = regexp.MustCompile(`(?is)^\s*(PREFIX\s+\S*?:\s*<[^>]*>\s*)*(SELECT|ASK)\b`)
var sparqlHasLimit = regexp.MustCompile(`(?i)\bLIMIT\s+\d+\b`)

// validateSparqlQuery 只读白名单:首词必须是 SELECT/ASK(允许 PREFIX 前置),
// 全文禁写词;无 LIMIT 的 SELECT 自动追加 LIMIT 100。返回治理后的查询文本。
func validateSparqlQuery(query string) (string, error) {
	q := strings.TrimSpace(query)
	if q == "" {
		return "", fmt.Errorf("查询为空")
	}
	if !sparqlFirstKeyword.MatchString(q) {
		return "", fmt.Errorf("只允许 SELECT / ASK 查询")
	}
	if sparqlForbidden.MatchString(q) {
		return "", fmt.Errorf("查询包含被禁止的关键字(INSERT/DELETE/UPDATE/DROP/LOAD 等)")
	}
	if strings.HasPrefix(strings.ToUpper(q), "SELECT") && !sparqlHasLimit.MatchString(q) {
		q += " LIMIT 100"
	}
	return q, nil
}

// sparqlCache 固定容量 LRU + TTL(演示/调试重复查询,60s 足够)。
type sparqlCache struct {
	mu      sync.Mutex
	max     int
	ttl     time.Duration
	entries map[string]sparqlCacheEntry
	order   []string // 尾部=最近使用
}

type sparqlCacheEntry struct {
	result *SparqlResult
	at     time.Time
}

var sparqlLRU = &sparqlCache{max: 64, ttl: time.Minute, entries: map[string]sparqlCacheEntry{}}

func (c *sparqlCache) get(key string) (*SparqlResult, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[key]
	if !ok || time.Since(e.at) > c.ttl {
		return nil, false
	}
	for i, k := range c.order {
		if k == key {
			c.order = append(append(c.order[:i:i], c.order[i+1:]...), key)
			break
		}
	}
	cp := *e.result
	cp.Cached = true
	return &cp, true
}

func (c *sparqlCache) put(key string, r *SparqlResult) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.entries[key]; !ok && len(c.order) >= c.max {
		evict := c.order[0]
		c.order = c.order[1:]
		delete(c.entries, evict)
	}
	c.entries[key] = sparqlCacheEntry{result: r, at: time.Now()}
	c.order = append(c.order, key)
}

// SparqlTemplate 预定义模板(真机验证过的查询;{{class}} 为类名占位)。
type SparqlTemplate struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Query string `json:"query"`
}

const sparqlEntity = "http://semantica.local/entity/"
const sparqlProp = "http://semantica.local/prop/"

// SparqlTemplates 模板库(引擎图实测形状:类型谓词走裸 rdf:type,宾语为 entity/owl:Class 短形)。
func SparqlTemplates() []SparqlTemplate {
	rdfType := "http://www.w3.org/1999/02/22-rdf-syntax-ns#type"
	return []SparqlTemplate{
		{
			ID: "classes", Label: "全部类及说明",
			Query: fmt.Sprintf(`SELECT ?cls ?label ?comment WHERE {
  ?cls <%s> <%sowl:Class> ;
       <%srdfs:label> ?label .
  OPTIONAL { ?cls <%srdfs:comment> ?comment }
} ORDER BY ?label LIMIT 200`, rdfType, sparqlEntity, sparqlProp, sparqlProp),
		},
		{
			ID: "props", Label: "全部属性及其域/值域",
			Query: fmt.Sprintf(`SELECT ?prop ?label ?d ?r WHERE {
  { ?prop <%s> <%sowl:ObjectProperty> } UNION { ?prop <%s> <%sowl:DatatypeProperty> }
  ?prop <%srdfs:label> ?label .
  OPTIONAL { ?prop <%srdfs:domain> ?d }
  OPTIONAL { ?prop <%srdfs:range> ?r }
} ORDER BY ?label LIMIT 200`, rdfType, sparqlEntity, rdfType, sparqlEntity, sparqlProp, sparqlProp, sparqlProp),
		},
		{
			ID: "class-props", Label: "指定类的属性({{class}} 填类名,如 恢复任务)",
			Query: fmt.Sprintf(`SELECT ?prop ?label ?range WHERE {
  ?cls <%srdfs:label> "{{class}}" .
  ?prop <%srdfs:domain> ?cls ;
        <%srdfs:label> ?label .
  OPTIONAL { ?prop <%srdfs:range> ?range }
} LIMIT 100`, sparqlProp, sparqlProp, sparqlProp, sparqlProp),
		},
		{
			ID: "terms", Label: "词表术语(SKOS)",
			Query: fmt.Sprintf(`SELECT ?term ?label WHERE {
  ?term <%srdf:type> <%shttp://www.w3.org/2004/02/skos/core#Concept> ;
        <%sskos:prefLabel> ?label .
} ORDER BY ?label LIMIT 200`, sparqlProp, sparqlEntity, sparqlProp),
		},
		{
			ID: "stats", Label: "图统计(三元组/实体数)",
			Query: `SELECT (COUNT(*) AS ?triples) (COUNT(DISTINCT ?s) AS ?entities) WHERE { ?s ?p ?o }`,
		},
	}
}

// DomainSparqlQuery 治理代理执行:白名单 → 缓存 → 引擎 → 审计。
func (e *Engine) DomainSparqlQuery(ctx context.Context, tenantID uint64, userID, domainID, query string) (*SparqlResult, error) {
	d, err := e.repo.GetDomain(ctx, tenantID, domainID)
	if err != nil {
		return nil, err
	}
	validated, err := validateSparqlQuery(query)
	if err != nil {
		return nil, err
	}
	validated = fmt.Sprintf("# weknora:domain=%s\n%s", d.Name, validated)
	if hit, ok := sparqlLRU.get(validated); ok {
		hit.Scope = "引擎联合图(部署级隔离) · 缓存命中"
		return hit, nil
	}
	start := time.Now()
	res, err := e.ec.Sparql(ctx, validated)
	if err != nil {
		return nil, err
	}
	elapsed := time.Since(start).Milliseconds()
	res.ElapsedMs = elapsed
	res.Scope = "引擎联合图(部署级隔离) · 只读 SELECT/ASK"
	sparqlLRU.put(validated, res)
	e.audit(ctx, tenantID, userID, "sparql.query", "domain:"+d.Name,
		map[string]any{"rows": res.Total, "ms": elapsed, "q": truncRunes(validated, 160)})
	return res, nil
}
