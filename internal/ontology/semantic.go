package ontology

// 本体语义索引(§5.5 语义召回批次A):要素文本(名称+描述+绑定)的向量索引。
// 设计:
//   - 嵌入模型由应用层注入(SetEmbedderResolver,复用知识库已配置的嵌入模型);
//     模块不反向依赖应用层,未注入/不可用时语义检索报错、调用方降级关键词
//   - 惰性重建:要素表 MAX(updated_at) > 索引 MAX(built_at) 才全量重嵌,
//     无需挂要素 CRUD 钩子
//   - 只索引已发布对象及其属性/口径、已发布关系;词表术语与能力问题无发布态,始终索引
//   - 向量存储双形态(fork 000014):PostgreSQL 为 pgvector vector 列(HNSW 表达式索引,
//     SQL 侧 top-K),SQLite 为 JSON 文本;两者统一走 "[v1,v2,...]" 字面量(同时是合法
//     pgvector 输入与 JSON),查询在 PG 上先试向量下推,任何异常回退 Go 侧暴力余弦

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"
)

// ---- 嵌入模型注入(应用层 → 本模块) ----

// TextEmbedder 本模块的最小嵌入接口(与 internal/models/embedding.Embedder 结构兼容)。
type TextEmbedder interface {
	Embed(ctx context.Context, text string) ([]float32, error)
	BatchEmbed(ctx context.Context, texts []string) ([][]float32, error)
}

var (
	embedderMu       sync.RWMutex
	embedderResolver func(ctx context.Context, tenantID uint64) (TextEmbedder, error)
)

// SetEmbedderResolver 由应用层注入租户级嵌入模型解析器。
func SetEmbedderResolver(fn func(ctx context.Context, tenantID uint64) (TextEmbedder, error)) {
	embedderMu.Lock()
	defer embedderMu.Unlock()
	embedderResolver = fn
}

func embedderFor(ctx context.Context, tenantID uint64) (TextEmbedder, error) {
	embedderMu.RLock()
	defer embedderMu.RUnlock()
	if embedderResolver == nil {
		return nil, fmt.Errorf("嵌入模型未注入,语义检索不可用")
	}
	return embedderResolver(ctx, tenantID)
}

// ---- 语义搜索 ----

// SemanticHit 跨要素类型的语义命中。
type SemanticHit struct {
	Type     string  `json:"type"` // object|attribute|relation|metric|vocab_term|cq
	ID       string  `json:"id"`
	Name     string  `json:"name"`
	DomainID string  `json:"domainId"`
	Text     string  `json:"text"`
	Score    float64 `json:"score"`
}

// scanMaxTime 跨库取 MAX(时间列):pg 返回 time,sqlite 聚合后返回字符串,统一解析。
func scanMaxTime(db *gorm.DB) time.Time {
	var s sql.NullString
	if err := db.Scan(&s).Error; err != nil || !s.Valid || s.String == "" {
		return time.Time{}
	}
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02 15:04:05.999999999-07:00", "2006-01-02 15:04:05.999999999"} {
		if t, err := time.Parse(layout, s.String); err == nil {
			return t
		}
	}
	return time.Time{}
}

// semanticStamp 要素侧最新更新时间(陈旧判据)。
func (e *Engine) semanticStamp(ctx context.Context, tenantID uint64) time.Time {
	var max time.Time
	for _, table := range []string{"ontology_objects", "ontology_attributes", "ontology_relations",
		"ontology_object_metrics", "ontology_vocabularies", "ontology_vocabulary_terms", "ontology_competency_questions"} {
		if ts := scanMaxTime(e.repo.DB().WithContext(ctx).Table(table).Where("tenant_id = ?", tenantID).
			Select("MAX(updated_at)")); ts.After(max) {
			max = ts
		}
	}
	return max
}

// EnsureSemanticIndex 惰性重建:索引过期才重嵌(幂等,可每次搜索前调用)。
func (e *Engine) EnsureSemanticIndex(ctx context.Context, tenantID uint64) error {
	stamp := e.semanticStamp(ctx, tenantID)
	built := scanMaxTime(e.repo.DB().WithContext(ctx).Model(&OntologyEmbedding{}).Where("tenant_id = ?", tenantID).
		Select("MAX(built_at)"))
	if !built.Before(stamp) && !built.IsZero() {
		return nil // 索引新鲜
	}
	return e.rebuildSemanticIndex(ctx, tenantID)
}

// semanticElement 重建时的内存条目。
type semanticElement struct {
	Type      string
	ID        string
	DomainID  string
	Name      string
	Text      string
	UpdatedAt time.Time
}

// rebuildSemanticIndex 全量重建:装配要素文本 → 批量嵌入 → 事务替换索引。
func (e *Engine) rebuildSemanticIndex(ctx context.Context, tenantID uint64) error {
	emb, err := embedderFor(ctx, tenantID)
	if err != nil {
		return err
	}
	domains, _ := e.repo.ListDomains(ctx, tenantID)
	els := []semanticElement{}
	for _, d := range domains {
		objs, _ := e.repo.ListObjects(ctx, tenantID, d.ID)
		pubByID := map[string]bool{}
		nameByID := map[string]string{}
		for _, o := range objs {
			nameByID[o.ID] = o.Name
			if o.Status != ObjectPublished {
				continue
			}
			pubByID[o.ID] = true
			text := fmt.Sprintf("对象 %s：%s", o.Name, truncRunes(o.Description, 120))
			if o.Alias != "" {
				text += fmt.Sprintf("（别名 %s）", o.Alias)
			}
			els = append(els, semanticElement{"object", o.ID, d.ID, o.Name, text, o.UpdatedAt})
		}
		for _, o := range objs {
			if !pubByID[o.ID] {
				continue
			}
			attrs, _ := e.repo.ListAttributes(ctx, tenantID, o.ID)
			for _, a := range attrs {
				els = append(els, semanticElement{"attribute", a.ID, d.ID, a.Name,
					fmt.Sprintf("%s 的属性 %s：%s（绑定 %s）", o.Name, a.Name, truncRunes(a.Note, 80), a.Bind), a.UpdatedAt})
			}
			metrics, _ := e.repo.ListMetrics(ctx, tenantID, o.ID)
			for _, m := range metrics {
				els = append(els, semanticElement{"metric", m.ID, d.ID, m.Name,
					fmt.Sprintf("%s 的口径 %s：%s", o.Name, m.Name, truncRunes(m.Expr, 100)), m.UpdatedAt})
			}
		}
		rels, _ := e.repo.ListRelations(ctx, tenantID, d.ID)
		for _, r := range rels {
			if r.Status != ObjectPublished {
				continue
			}
			els = append(els, semanticElement{"relation", r.ID, d.ID, r.Name,
				fmt.Sprintf("关系 %s：%s → %s", r.Name, nameByID[r.FromObjectID], nameByID[r.ToObjectID]), r.UpdatedAt})
		}
		vocabs, _ := e.repo.ListVocabularies(ctx, tenantID, d.ID)
		for i := range vocabs {
			terms, _ := e.repo.ListTerms(ctx, tenantID, vocabs[i].ID)
			for _, t := range terms {
				els = append(els, semanticElement{"vocab_term", t.ID, d.ID, t.Label,
					fmt.Sprintf("词表 %s 的术语 %s", vocabs[i].Name, t.Label), t.UpdatedAt})
			}
		}
		cqs, _ := e.repo.ListCQs(ctx, tenantID, d.ID)
		for _, c := range cqs {
			els = append(els, semanticElement{"cq", c.ID, d.ID, truncRunes(c.Question, 60),
				fmt.Sprintf("能力问题：%s", c.Question), c.UpdatedAt})
		}
	}
	now := time.Now()
	if len(els) == 0 {
		return e.repo.DB().WithContext(ctx).Where("tenant_id = ?", tenantID).Delete(&OntologyEmbedding{}).Error
	}
	texts := make([]string, len(els))
	for i, el := range els {
		texts[i] = el.Text
	}
	// 批量嵌入(供应商有 batch 上限,如 DashScope ≤20;按 16 条分批)
	vectors := make([][]float32, 0, len(els))
	for start := 0; start < len(texts); start += 16 {
		end := start + 16
		if end > len(texts) {
			end = len(texts)
		}
		part, err := emb.BatchEmbed(ctx, texts[start:end])
		if err != nil {
			return err
		}
		vectors = append(vectors, part...)
	}
	if len(vectors) != len(els) {
		return fmt.Errorf("嵌入返回数量不匹配: %d vs %d", len(vectors), len(els))
	}
	return e.repo.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("tenant_id = ?", tenantID).Delete(&OntologyEmbedding{}).Error; err != nil {
			return err
		}
		for i, el := range els {
			raw, err := json.Marshal(vectors[i]) // "[v1,v2,...]":pgvector 字面量与 JSON 双合法
			if err != nil {
				return err
			}
			// PG:CAST 文本→vector;SQLite 不能用 CAST(未知类型名按 NUMERIC 亲和性会把文本毁成 0),
			// 直接存文本,行保持可 json.Unmarshal 的回退形态
			vecPh := "?"
			if tx.Dialector.Name() == "postgres" {
				vecPh = "CAST(? AS vector)"
			}
			if err := tx.Exec(
				fmt.Sprintf(`INSERT INTO ontology_embeddings
				 (tenant_id, element_type, element_id, domain_id, name, text, vector, model, built_at)
				 VALUES (?, ?, ?, ?, ?, ?, %s, ?, ?)`, vecPh),
				tenantID, el.Type, el.ID, el.DomainID, el.Name, el.Text, string(raw), "", now,
			).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

// semanticMinScore drops weak vector matches. Embedding models differ, but
// unrelated text clusters well below 0.45 while real ontology terms score in
// the 0.55-0.7 range; without a floor a nonsense query still returned the
// nearest eight rows as if they were matches.
const semanticMinScore = 0.45

// SemanticSearch 语义搜索:问句嵌入 → top-k。
// PG 上优先向量下推(fork 000014:vector 列 + HNSW 表达式索引);SQLite 或下推异常
// (维度不匹配/索引缺失等)自动回退 Go 侧暴力余弦。未注入嵌入模型时返回错误,
// 调用方降级关键词检索。
func (e *Engine) SemanticSearch(ctx context.Context, tenantID uint64, query string, limit int) ([]SemanticHit, error) {
	q := strings.TrimSpace(query)
	if q == "" {
		return nil, nil
	}
	if limit <= 0 || limit > 50 {
		limit = 8
	}
	if err := e.EnsureSemanticIndex(ctx, tenantID); err != nil {
		return nil, err
	}
	emb, err := embedderFor(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	qv, err := emb.Embed(ctx, q)
	if err != nil {
		return nil, err
	}
	if e.repo.DB().Dialector.Name() == "postgres" {
		if hits, err := e.semanticSearchPG(ctx, tenantID, qv, limit); err == nil {
			return hits, nil
		}
		// 下推失败(维度不匹配/类型异常等)→ 回退暴力路径
	}
	return e.semanticSearchScan(ctx, tenantID, qv, limit)
}

// filterSemanticHits keeps the strongest hit per element and drops weak
// matches. Controlled vocabulary terms are deduped by label: the same concept
// can live in several domain vocabularies and the global picker showed it
// three times with no way to tell them apart. Competency questions are deduped
// by their text for the same reason — the same question can be registered
// repeatedly (this workspace held eight copies of one), and an ID key left the
// picker showing one sentence many times. Other element types stay keyed by ID
// so attributes that share a generic name (e.g. "名称") are not lost.
func filterSemanticHits(hits []SemanticHit, limit int) []SemanticHit {
	out := make([]SemanticHit, 0, limit)
	seen := make(map[string]bool, len(hits))
	for _, h := range hits {
		if h.Score < semanticMinScore {
			continue
		}
		key := h.Type + "|" + h.ID
		switch h.Type {
		case "vocab_term":
			key = h.Type + "|" + h.Name
		case "cq":
			key = h.Type + "|" + strings.ToLower(strings.Join(strings.Fields(h.Name), " "))
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, h)
		if len(out) >= limit {
			break
		}
	}
	return out
}

// semanticSearchPG SQL 向量下推:维度统一且与问句一致时,一条语句完成过滤+top-K。
// 表达式维度与索引(fork 000014 HNSW)保持一致,命中同一索引。
func (e *Engine) semanticSearchPG(ctx context.Context, tenantID uint64, qv []float32, limit int) ([]SemanticHit, error) {
	if len(qv) == 0 {
		return nil, fmt.Errorf("空查询向量")
	}
	db := e.repo.DB().WithContext(ctx)
	var dims []int
	if err := db.Raw(`SELECT DISTINCT vector_dims(vector) FROM ontology_embeddings
		WHERE tenant_id = ? AND vector IS NOT NULL`, tenantID).Scan(&dims).Error; err != nil {
		return nil, err
	}
	if len(dims) != 1 || dims[0] != len(qv) {
		return nil, fmt.Errorf("维度不统一(索引维度 %v,查询维度 %d),回退暴力检索", dims, len(qv))
	}
	dim := dims[0]
	rows := []struct {
		ElementType string
		ElementID   string
		DomainID    string
		Name        string
		Text        string
		Dist        float64
	}{}
	// vector::vector(dim) 与 HNSW 表达式索引同形;CAST(? AS vector(dim)) 顺带校验查询维度
	sql := fmt.Sprintf(`SELECT element_type, element_id, domain_id, name, text,
		(vector::vector(%d)) <=> (CAST(? AS vector(%d))) AS dist
		FROM ontology_embeddings
		WHERE tenant_id = ? AND vector IS NOT NULL
		ORDER BY dist LIMIT ?`, dim, dim)
	if err := db.Raw(sql, marshalVectorLiteral(qv), tenantID, limit).Scan(&rows).Error; err != nil {
		return nil, err
	}
	hits := make([]SemanticHit, 0, len(rows))
	for _, r := range rows {
		hits = append(hits, SemanticHit{Type: r.ElementType, ID: r.ElementID, Name: r.Name,
			DomainID: r.DomainID, Text: r.Text, Score: 1 - r.Dist})
	}
	return hits, nil
}

// semanticSearchScan 回退路径:全量载入,JSON 解析后 Go 侧余弦(要素量级数百,代价可忽略)。
func (e *Engine) semanticSearchScan(ctx context.Context, tenantID uint64, qv []float32, limit int) ([]SemanticHit, error) {
	rows := []OntologyEmbedding{}
	if err := e.repo.DB().WithContext(ctx).Where("tenant_id = ?", tenantID).Find(&rows).Error; err != nil {
		return nil, err
	}
	hits := []SemanticHit{}
	for _, r := range rows {
		var v []float32
		if json.Unmarshal(r.Vector, &v) != nil || len(v) == 0 || len(v) != len(qv) {
			continue
		}
		hits = append(hits, SemanticHit{Type: r.ElementType, ID: r.ElementID, Name: r.Name,
			DomainID: r.DomainID, Text: r.Text, Score: cosine32(qv, v)})
	}
	sort.Slice(hits, func(i, j int) bool { return hits[i].Score > hits[j].Score })
	if len(hits) > limit {
		hits = hits[:limit]
	}
	return hits, nil
}

// marshalVectorLiteral []float32 → pgvector 文本字面量 "[v1,v2,...]"(同时是合法 JSON)。
func marshalVectorLiteral(v []float32) string {
	var b strings.Builder
	b.WriteByte('[')
	for i, x := range v {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(strconv.FormatFloat(float64(x), 'g', -1, 32))
	}
	b.WriteByte(']')
	return b.String()
}

func cosine32(a, b []float32) float64 {
	var dot, na, nb float64
	for i := range a {
		dot += float64(a[i]) * float64(b[i])
		na += float64(a[i]) * float64(a[i])
		nb += float64(b[i]) * float64(b[i])
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return dot / (math.Sqrt(na) * math.Sqrt(nb))
}

// semanticKindLabels 语义命中类型 → kg_search 的 kind 文案。
var semanticKindLabels = map[string]string{
	"object": "对象", "attribute": "属性", "relation": "关系",
	"metric": "口径", "vocab_term": "词表术语", "cq": "能力问题",
}

// mergeSemanticHits 把语义命中并入关键词命中(去重:Kind+Name+DomainID;语义命中追加在尾部)。
func (e *Engine) mergeSemanticHits(ctx context.Context, tenantID uint64, out []SearchHit, keyword string, domains []Domain, domainIDs []string) []SearchHit {
	sem, err := e.SemanticSearch(ctx, tenantID, keyword, 12)
	if err != nil || len(sem) == 0 {
		return out
	}
	allow := map[string]bool{}
	if len(domainIDs) > 0 {
		for _, d := range domains {
			for _, w := range domainIDs {
				if d.ID == w || d.Name == w {
					allow[d.ID] = true
				}
			}
		}
	}
	domName := map[string]string{}
	for _, d := range domains {
		domName[d.ID] = d.Name
	}
	// 对象语义命中补绑定属性(kg_query_sql 依赖知道可过滤字段;惰性构建,纯属性/关系命中不查库)
	needAttrs := false
	for _, s := range sem {
		if s.Type == "object" && len(domainIDs) == 0 || allow[s.DomainID] {
			needAttrs = true
			break
		}
	}
	attrsByObj := map[string][]HitAttr{}
	if needAttrs {
		for _, d := range domains {
			objs, _ := e.repo.ListObjects(ctx, tenantID, d.ID)
			for _, o := range objs {
				attrs, _ := e.repo.ListAttributes(ctx, tenantID, o.ID)
				hitAttrs := make([]HitAttr, 0, len(attrs))
				for _, a := range attrs {
					hitAttrs = append(hitAttrs, HitAttr{Name: a.Name, Type: a.Type, Required: a.Required, Bind: a.Bind, Mask: a.Mask, Note: a.Note})
				}
				attrsByObj[o.ID] = hitAttrs
			}
		}
	}
	seen := map[string]bool{}
	for _, h := range out {
		seen[h.Kind+"|"+h.Name+"|"+h.DomainID] = true
	}
	for _, s := range sem {
		if len(domainIDs) > 0 && !allow[s.DomainID] {
			continue
		}
		kind := semanticKindLabels[s.Type]
		if kind == "" {
			continue
		}
		key := kind + "|" + s.Name + "|" + s.DomainID
		if seen[key] {
			continue
		}
		seen[key] = true
		hit := SearchHit{Kind: kind, DomainID: s.DomainID, DomainName: domName[s.DomainID], Name: s.Name,
			Detail: fmt.Sprintf("%s（语义相似度 %.2f）", truncRunes(s.Text, 80), s.Score)}
		if s.Type == "object" {
			hit.Object = s.Name
			hit.Attributes = attrsByObj[s.ID]
		} else if s.Type == "attribute" {
			hit.Object = strings.SplitN(s.Name, ".", 2)[0]
		}
		out = append(out, hit)
	}
	return out
}

// SearchPublishedVector 纯语义检索(向量模式):按相似度返回已发布要素,域裁剪与关键词路径
// 同规则(域 ID 或名称均可)。对象命中补齐绑定属性——kg_query_sql 需要知道可过滤字段。
// 需要嵌入模型,未注入/索引不可用时返回错误,由调用方(kg_search 工具)回退关键词并附 note。
func (e *Engine) SearchPublishedVector(ctx context.Context, tenantID uint64, query string, topK int, domainIDs []string) ([]SearchHit, error) {
	sem, err := e.SemanticSearch(ctx, tenantID, query, topK)
	if err != nil {
		return nil, err
	}
	out := make([]SearchHit, 0, len(sem))
	if len(sem) == 0 {
		return out, nil
	}
	domains, err := e.repo.ListDomains(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	// filterDomainsByNameOrID 在 want 为空时返回空切片,与关键词路径一致:仅在显式给定域时裁剪
	scoped := domains
	if len(domainIDs) > 0 {
		scoped = filterDomainsByNameOrID(domains, domainIDs)
	}
	allow := map[string]bool{}
	domName := map[string]string{}
	for _, d := range scoped {
		allow[d.ID] = true
		domName[d.ID] = d.Name
	}
	attrsByObj := map[string][]HitAttr{}
	for _, d := range scoped {
		objs, _ := e.repo.ListObjects(ctx, tenantID, d.ID)
		for _, o := range objs {
			attrs, _ := e.repo.ListAttributes(ctx, tenantID, o.ID)
			hitAttrs := make([]HitAttr, 0, len(attrs))
			for _, a := range attrs {
				hitAttrs = append(hitAttrs, HitAttr{Name: a.Name, Type: a.Type, Required: a.Required, Bind: a.Bind, Mask: a.Mask, Note: a.Note})
			}
			attrsByObj[o.ID] = hitAttrs
		}
	}
	seenSeats := map[string]bool{}
	for _, s := range sem {
		if len(domainIDs) > 0 && !allow[s.DomainID] {
			continue
		}
		kind := semanticKindLabels[s.Type]
		if kind == "" {
			continue
		}
		hit := SearchHit{Kind: kind, DomainID: s.DomainID, DomainName: domName[s.DomainID], Name: s.Name,
			Detail: fmt.Sprintf("%s（语义相似度 %.2f）", truncRunes(s.Text, 80), s.Score)}
		switch s.Type {
		case "object":
			hit.Object = s.Name
			hit.Attributes = attrsByObj[s.ID]
		case "attribute":
			hit.Object = strings.SplitN(s.Name, ".", 2)[0]
		}
		// Repeat registrations of one question must not take several seats. The
		// page is already top-K truncated by SemanticSearch, so drop duplicates
		// here without re-slicing; other kinds stay one-per-element by ID.
		if key := searchSeatKey(hit); key != "" {
			if seenSeats[key] {
				continue
			}
			seenSeats[key] = true
		}
		out = append(out, hit)
	}
	return out, nil
}
