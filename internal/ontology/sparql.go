package ontology

// Published SPARQL is a strict domain-local, version-fenced read. Go performs
// fast rejection and LIMIT governance; the engine's Python parsed AST remains
// authoritative. No legacy union graph or workspace-model fallback is allowed.
import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"time"
)

// SparqlResult includes the exact engine receipt used for this answer.
type SparqlResult struct {
	Columns   []string          `json:"columns"`
	Rows      []map[string]any  `json:"rows"`
	Total     int               `json:"total"`
	Truncated bool              `json:"truncated"`
	Cached    bool              `json:"cached"`
	ElapsedMs int64             `json:"elapsedMs"`
	Scope     string            `json:"scope"`
	Metadata  ProjectionReceipt `json:"metadata"`
}

var sparqlForbidden = regexp.MustCompile(`(?i)\b(INSERT|DELETE|UPDATE|DROP|CLEAR|LOAD|CREATE|MOVE|COPY|ADD|CONSTRUCT|DESCRIBE|SERVICE|SILENT|FROM|GRAPH|WITH|USING)\b`)
var sparqlFirstKeyword = regexp.MustCompile(`(?is)^\s*(PREFIX\s+[^\s:]*:\s*)*(SELECT|ASK)\b`)
var sparqlTokens = regexp.MustCompile(`[{}()]|[A-Za-z_][A-Za-z_0-9]*|[0-9]+`)

// sparqlSurface masks comments, strings and IRI references before keyword
// checks. It is deliberately NOT a SPARQL parser or a substitute for engine AST
// validation; malformed syntax is rejected by the engine, never executed raw.
func sparqlSurface(q string) string {
	out := []byte(q)
	blank := func(start, end int) {
		for j := start; j < end; j++ {
			if out[j] != '\n' && out[j] != '\r' {
				out[j] = ' '
			}
		}
	}
	for i := 0; i < len(q); {
		start := i
		switch q[i] {
		case '#':
			for i < len(q) && q[i] != '\n' {
				i++
			}
			blank(start, i)
		case '\'', '"':
			quote := q[i]
			size := 1
			if i+2 < len(q) && q[i+1] == quote && q[i+2] == quote {
				size = 3
			}
			i += size
			for i < len(q) {
				if q[i] == '\\' {
					i += 2
					if i > len(q) {
						i = len(q)
					}
					continue
				}
				if q[i] == quote && (size == 1 || i+2 < len(q) && q[i+1] == quote && q[i+2] == quote) {
					i += size
					break
				}
				i++
			}
			blank(start, i)
		case '<':
			// '<' is also a comparison operator. Only mask a complete IRIREF.
			end := i + 1
			for end < len(q) && !strings.ContainsRune("<>\"{}|^`\\ \t\r\n", rune(q[end])) {
				end++
			}
			if end < len(q) && q[end] == '>' {
				i = end + 1
				blank(start, i)
			} else {
				i++
			}
		default:
			i++
		}
	}
	return string(out)
}

// Only a top-level LIMIT counts: a nested SELECT's LIMIT must not suppress the
// outer cap. Append on a fresh line so a trailing comment cannot swallow it.
func validateSparqlQuery(query string) (string, error) {
	q := strings.TrimSpace(query)
	if q == "" {
		return "", fmt.Errorf("查询为空")
	}
	surface := sparqlSurface(q)
	match := sparqlFirstKeyword.FindStringSubmatch(surface)
	if match == nil {
		return "", fmt.Errorf("只允许 SELECT / ASK 查询")
	}
	if sparqlForbidden.MatchString(surface) {
		return "", fmt.Errorf("查询包含禁止的写操作、FROM/GRAPH 或 SERVICE 关键字")
	}
	if strings.EqualFold(match[2], "SELECT") {
		depth := 0
		limited := false
		tokens := sparqlTokens.FindAllString(surface, -1)
		for i, t := range tokens {
			switch t {
			case "{", "(":
				depth++
			case "}", ")":
				depth--
			default:
				if depth == 0 && strings.EqualFold(t, "LIMIT") && i+1 < len(tokens) && tokens[i+1][0] >= '0' && tokens[i+1][0] <= '9' {
					limited = true
				}
			}
		}
		if !limited {
			q += "\nLIMIT 100"
		}
	}
	return q, nil
}

type sparqlCache struct {
	mu      sync.Mutex
	max     int
	ttl     time.Duration
	entries map[string]sparqlCacheEntry
	order   []string
}
type sparqlCacheEntry struct {
	result *SparqlResult
	at     time.Time
}

var sparqlLRU = &sparqlCache{max: 64, ttl: time.Minute, entries: map[string]sparqlCacheEntry{}}

// Engine cells are JSON values. Reflection also preserves concrete nested map/
// slice types in internal callers/tests instead of silently converting numbers.
func cloneSparqlValue(v reflect.Value) reflect.Value {
	if !v.IsValid() {
		return v
	}
	switch v.Kind() {
	case reflect.Interface:
		if v.IsNil() {
			return reflect.Zero(v.Type())
		}
		out := reflect.New(v.Type()).Elem()
		out.Set(cloneSparqlValue(v.Elem()))
		return out
	case reflect.Map:
		if v.IsNil() {
			return reflect.Zero(v.Type())
		}
		out := reflect.MakeMapWithSize(v.Type(), v.Len())
		it := v.MapRange()
		for it.Next() {
			out.SetMapIndex(it.Key(), cloneSparqlValue(it.Value()))
		}
		return out
	case reflect.Slice:
		if v.IsNil() {
			return reflect.Zero(v.Type())
		}
		out := reflect.MakeSlice(v.Type(), v.Len(), v.Len())
		for i := 0; i < v.Len(); i++ {
			out.Index(i).Set(cloneSparqlValue(v.Index(i)))
		}
		return out
	case reflect.Array:
		out := reflect.New(v.Type()).Elem()
		for i := 0; i < v.Len(); i++ {
			out.Index(i).Set(cloneSparqlValue(v.Index(i)))
		}
		return out
	default:
		return v
	}
}
func cloneSparqlResult(r *SparqlResult) *SparqlResult {
	cp := *r
	cp.Columns = append([]string(nil), r.Columns...)
	cp.Rows = cloneSparqlValue(reflect.ValueOf(r.Rows)).Interface().([]map[string]any)
	return &cp
}
func (c *sparqlCache) removeOrder(key string) {
	for i, k := range c.order {
		if k == key {
			c.order = append(c.order[:i], c.order[i+1:]...)
			return
		}
	}
}
func (c *sparqlCache) get(key string) (*SparqlResult, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[key]
	if !ok {
		return nil, false
	}
	if time.Since(e.at) > c.ttl {
		delete(c.entries, key)
		c.removeOrder(key)
		return nil, false
	}
	c.removeOrder(key)
	c.order = append(c.order, key)
	cp := cloneSparqlResult(e.result)
	cp.Cached = true
	return cp, true
}
func (c *sparqlCache) put(key string, r *SparqlResult) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.max <= 0 || r == nil {
		return
	}
	c.removeOrder(key)
	if _, ok := c.entries[key]; !ok && len(c.order) >= c.max {
		evict := c.order[0]
		c.order = c.order[1:]
		delete(c.entries, evict)
	}
	c.entries[key] = sparqlCacheEntry{result: cloneSparqlResult(r), at: time.Now()}
	c.order = append(c.order, key)
}

type SparqlTemplate struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Query string `json:"query"`
}

const sparqlStandardPrefixes = `PREFIX rdf: <http://www.w3.org/1999/02/22-rdf-syntax-ns#>
PREFIX rdfs: <http://www.w3.org/2000/01/rdf-schema#>
PREFIX owl: <http://www.w3.org/2002/07/owl#>
PREFIX skos: <http://www.w3.org/2004/02/skos/core#>
`

func SparqlTemplates() []SparqlTemplate {
	return []SparqlTemplate{
		{ID: "props", Label: "全部属性及其域/值域", Query: sparqlStandardPrefixes + `SELECT ?prop ?label ?d ?r WHERE {
  { ?prop a owl:ObjectProperty } UNION { ?prop a owl:DatatypeProperty }
  ?prop rdfs:label ?label .
  OPTIONAL { ?prop rdfs:domain ?d }
  OPTIONAL { ?prop rdfs:range ?r }
} ORDER BY ?label LIMIT 200`},
		{ID: "class-props", Label: "指定类的属性({{class}} 填类名)", Query: sparqlStandardPrefixes + `SELECT ?prop ?label ?range WHERE {
  ?cls a owl:Class ; rdfs:label "{{class}}" .
  ?prop rdfs:domain ?cls ; rdfs:label ?label .
  OPTIONAL { ?prop rdfs:range ?range }
} LIMIT 100`},
		{ID: "terms", Label: "词表术语(SKOS)", Query: sparqlStandardPrefixes + `SELECT ?term ?label WHERE {
  ?term a skos:Concept ; skos:prefLabel ?label .
} ORDER BY ?label LIMIT 200`},
		{ID: "stats", Label: "图统计(三元组/实体数)", Query: `SELECT (COUNT(*) AS ?triples) (COUNT(DISTINCT ?s) AS ?entities) WHERE { ?s ?p ?o }`},
	}
}

func sparqlProjectionReady(s *ProjectionState) bool {
	return s != nil && s.Status == "synced" && s.Generation > 0 && s.Generation == s.ConfirmedGeneration && s.VersionID != "" && s.VersionID == s.ConfirmedVersionID && s.Key != "" && s.SnapshotHash != "" && s.PayloadHash != ""
}
func sparqlReceipt(s *ProjectionState) ProjectionReceipt {
	return ProjectionReceipt{Key: s.Key, Generation: s.Generation, VersionID: s.VersionID, Version: s.Version, SnapshotHash: s.SnapshotHash, PayloadHash: s.PayloadHash}
}
func (e *Engine) recheckSparqlFence(ctx context.Context, tenantID uint64, userID, domainID string, before ProjectionState) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, err := e.repo.GetDomain(ctx, tenantID, domainID); err != nil {
		return err
	}
	if err := e.AuthorizeDomainAccess(ctx, tenantID, userID, domainID, GrantViewer); err != nil {
		return err
	}
	after, err := e.projectionState(ctx, tenantID)
	if err != nil {
		return err
	}
	if !sparqlProjectionReady(after) || *after != before {
		return invalidInput("正式投影已变化，请重试")
	}
	return nil
}

// DomainSparqlQuery never widens domainID via scope or queries workspace
// definitions. Both cache hits and fresh replies cross the live authorization /
// deletion / exact desired-state fence immediately before returning.
func (e *Engine) DomainSparqlQuery(ctx context.Context, tenantID uint64, userID, domainID, query string) (*SparqlResult, error) {
	d, err := e.repo.GetDomain(ctx, tenantID, domainID)
	if err != nil {
		return nil, err
	}
	if err = e.AuthorizeDomainAccess(ctx, tenantID, userID, d.ID, GrantViewer); err != nil {
		return nil, err
	}
	validated, err := validateSparqlQuery(query)
	if err != nil {
		// A malformed or forbidden query is caller input, never a server fault.
		return nil, invalidInput("%s", err.Error())
	}
	state, err := e.projectionState(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	if !sparqlProjectionReady(state) {
		return nil, invalidInput("正式投影未同步，SPARQL 暂不可用")
	}
	before := *state
	receipt := sparqlReceipt(&before)
	raw, _ := json.Marshal([]any{tenantID, receipt.Key, receipt.Generation, receipt.VersionID, receipt.Version, receipt.SnapshotHash, receipt.PayloadHash, d.ID, validated})
	key := string(raw)
	if hit, ok := sparqlLRU.get(key); ok {
		if err = e.recheckSparqlFence(ctx, tenantID, userID, d.ID, before); err != nil {
			return nil, err
		}
		return hit, nil
	}
	if e.ec == nil {
		return nil, invalidInput("正式投影引擎不可用")
	}
	start := time.Now()
	reply, err := e.ec.QueryPublished(ctx, &PublishedProjectionQuery{ProjectionReceipt: receipt, DomainID: d.ID, Query: validated})
	if err != nil {
		return nil, err
	}
	if reply == nil || reply.ProjectionReceipt != receipt || reply.DomainID != d.ID {
		return nil, invalidInput("正式投影查询回执不匹配")
	}
	res := &SparqlResult{Columns: reply.Columns, Rows: reply.Rows, Total: reply.Total, Truncated: reply.Truncated, ElapsedMs: time.Since(start).Milliseconds(), Scope: "正式发布投影 · 当前业务域 · 只读 SELECT/ASK", Metadata: receipt}
	if res.Rows == nil {
		res.Rows = []map[string]any{}
	}
	if err = e.recheckSparqlFence(ctx, tenantID, userID, d.ID, before); err != nil {
		return nil, err
	}
	sparqlLRU.put(key, res)
	e.audit(ctx, tenantID, userID, "sparql.query", "domain:"+d.ID, map[string]any{"rows": res.Total, "ms": res.ElapsedMs, "q": truncRunes(validated, 160), "versionId": receipt.VersionID, "generation": receipt.Generation, "payloadHash": receipt.PayloadHash})
	return res, nil
}
