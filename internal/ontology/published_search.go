package ontology

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	publishedSemanticMaxElements  = 2048
	publishedSemanticMaxTextBytes = 2 << 20
	publishedSemanticMaxDimension = 4096
	publishedSemanticTimeout      = 5 * time.Second
	publishedSemanticBatchSize    = 16
)

// The index belongs to a view, not a tenant/workspace. Once coalesces concurrent
// builds (including a failed build); the next loaded view may try again. The
// closed channel lets waiters honor their own cancellation without blocking on
// Once's mutex. The embedder used to build also embeds queries for this index.
type publishedSemanticIndex struct {
	once     sync.Once
	done     chan struct{}
	embedder TextEmbedder
	vectors  [][]float32
	err      error
}

type publishedSearchElement struct {
	id       string
	kind     string
	domainID string
	objectID string
	fromID   string
	toID     string
	name     string
	detail   string
	text     string
}

func (v *PublishedReadView) searchElements() []publishedSearchElement {
	out := make([]publishedSearchElement, 0, len(v.state.Objects)+len(v.state.Attributes))
	published := func(id string) (Object, bool) { o, ok := v.objects[id]; return o, ok && o.Status == ObjectPublished }
	for _, o := range v.state.Objects {
		if o.Status != ObjectPublished {
			continue
		}
		out = append(out, publishedSearchElement{id: o.ID, kind: "对象", domainID: o.DomainID, objectID: o.ID, name: o.Name, detail: o.Description,
			text: fmt.Sprintf("对象 %s：%s（别名 %s）", o.Name, truncRunes(o.Description, 240), o.Alias)})
		for _, a := range v.attributes[o.ID] {
			out = append(out, publishedSearchElement{id: a.ID, kind: "属性", domainID: o.DomainID, objectID: o.ID, name: o.Name + "." + a.Name, detail: a.Bind,
				text: fmt.Sprintf("%s 的属性 %s：%s（绑定 %s）", o.Name, a.Name, truncRunes(a.Note, 120), a.Bind)})
		}
	}
	for _, r := range v.state.Relations {
		from, fromOK := published(r.FromObjectID)
		to, toOK := published(r.ToObjectID)
		if r.Status != ObjectPublished || !fromOK || !toOK {
			continue
		}
		out = append(out, publishedSearchElement{id: r.ID, kind: "关系", domainID: r.DomainID, objectID: from.ID, fromID: from.ID, toID: to.ID, name: r.Name,
			detail: from.Name + " → " + to.Name, text: fmt.Sprintf("关系 %s：%s → %s %s", r.Name, from.Name, to.Name, truncRunes(r.Description, 120))})
	}
	for _, m := range v.state.Metrics {
		o, ok := published(m.ObjectID)
		if !ok {
			continue
		}
		out = append(out, publishedSearchElement{id: m.ID, kind: "口径", domainID: o.DomainID, objectID: o.ID, name: m.Name, detail: m.Expr,
			text: fmt.Sprintf("%s 的口径 %s：%s %s", o.Name, m.Name, truncRunes(m.Expr, 160), m.Window)})
	}
	vocabs := make(map[string]Vocabulary, len(v.state.Vocabularies))
	for _, vocabulary := range v.state.Vocabularies {
		vocabs[vocabulary.ID] = vocabulary
	}
	for _, term := range v.state.Terms {
		vocabulary, ok := vocabs[term.VocabularyID]
		if !ok {
			continue
		}
		out = append(out, publishedSearchElement{id: term.ID, kind: "词表术语", domainID: vocabulary.DomainID, name: term.Label, detail: vocabulary.Name,
			text: fmt.Sprintf("词表 %s 的术语 %s", vocabulary.Name, term.Label)})
	}
	for _, q := range v.state.Questions {
		out = append(out, publishedSearchElement{id: q.ID, kind: "能力问题", domainID: q.DomainID, name: q.Question, detail: q.Note,
			text: "能力问题：" + truncRunes(q.Question, 400)})
	}
	return out
}

func (v *PublishedReadView) visibleSearchElement(el publishedSearchElement, allowed map[string]bool) bool {
	if !allowed[el.domainID] {
		return false
	}
	if el.fromID != "" && (!allowed[v.objects[el.fromID].DomainID] || !allowed[v.objects[el.toID].DomainID]) {
		return false
	}
	return true
}

func (v *PublishedReadView) searchHit(el publishedSearchElement) SearchHit {
	hit := SearchHit{Kind: el.kind, ElementID: el.id, ObjectID: el.objectID, DomainID: el.domainID, DomainName: v.domains[el.domainID].Name, Name: el.name, Detail: el.detail}
	switch el.kind {
	case "属性":
		hit.AttributeID = el.id
	case "口径":
		hit.MetricID = el.id
	}
	if el.objectID != "" {
		hit.Object = v.objects[el.objectID].Name
	}
	if el.kind == "对象" {
		hit.Attributes = v.hitAttributes(el.objectID)
	}
	return hit
}

func (v *PublishedReadView) keywordSearch(query string, limit int, allowed map[string]bool) []SearchHit {
	query = strings.ToLower(strings.TrimSpace(query))
	out := []SearchHit{}
	for _, el := range v.search {
		if !v.visibleSearchElement(el, allowed) {
			continue
		}
		if !strings.Contains(strings.ToLower(el.name+" "+el.text), query) {
			continue
		}
		out = append(out, v.searchHit(el))
		if len(out) == limit {
			break
		}
	}
	return out
}

func validPublishedVector(vector []float32, dimension int) bool {
	if len(vector) == 0 || len(vector) > publishedSemanticMaxDimension || (dimension > 0 && len(vector) != dimension) {
		return false
	}
	var norm float64
	for _, x := range vector {
		value := float64(x)
		if math.IsNaN(value) || math.IsInf(value, 0) {
			return false
		}
		norm += value * value
	}
	return norm > 0
}

func (v *PublishedReadView) buildSemanticIndex(ctx context.Context) error {
	if len(v.search) > publishedSemanticMaxElements {
		return fmt.Errorf("发布语义索引超过要素预算")
	}
	texts := make([]string, len(v.search))
	bytes := 0
	for i, el := range v.search {
		bytes += len(el.text)
		if bytes > publishedSemanticMaxTextBytes {
			return fmt.Errorf("发布语义索引超过文本预算")
		}
		texts[i] = el.text
	}
	if len(texts) == 0 {
		return nil
	}
	embedder, err := embedderFor(ctx, v.tenantID)
	if err != nil {
		return err
	}
	if embedder == nil {
		return fmt.Errorf("嵌入模型不可用")
	}
	vectors := make([][]float32, 0, len(texts))
	dimension := 0
	for start := 0; start < len(texts); start += publishedSemanticBatchSize {
		if err := ctx.Err(); err != nil {
			return err
		}
		end := min(start+publishedSemanticBatchSize, len(texts))
		batch, err := embedder.BatchEmbed(ctx, texts[start:end])
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if len(batch) != end-start {
			return fmt.Errorf("嵌入返回数量不匹配")
		}
		for _, vector := range batch {
			if !validPublishedVector(vector, dimension) {
				return fmt.Errorf("嵌入返回向量无效")
			}
			dimension = len(vector)
			vectors = append(vectors, append([]float32(nil), vector...))
		}
	}
	v.semantic.embedder, v.semantic.vectors = embedder, vectors
	return nil
}

func (v *PublishedReadView) semanticQueryVector(ctx context.Context, query string) ([]float32, error) {
	budget, cancel := context.WithTimeout(ctx, publishedSemanticTimeout)
	defer cancel()
	v.semantic.once.Do(func() {
		v.semantic.done = make(chan struct{})
		// One bounded build survives the initiating caller's cancellation; each
		// waiter retains its own deadline. A conforming TextEmbedder honors ctx.
		buildCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), publishedSemanticTimeout)
		go func() {
			defer stop()
			defer close(v.semantic.done)
			v.semantic.err = v.buildSemanticIndex(buildCtx)
		}()
	})
	select {
	case <-budget.Done():
		return nil, budget.Err()
	case <-v.semantic.done:
	}
	if v.semantic.err != nil {
		return nil, v.semantic.err
	}
	if len(v.semantic.vectors) == 0 {
		return nil, nil
	}
	queryVector, err := v.semantic.embedder.Embed(budget, query)
	if err != nil {
		return nil, err
	}
	if err := budget.Err(); err != nil {
		return nil, err
	}
	if !validPublishedVector(queryVector, len(v.semantic.vectors[0])) {
		return nil, fmt.Errorf("查询向量无效")
	}
	return queryVector, nil
}

// Rank only after the caller's live scope has been revalidated following all
// embedding work. This avoids both revocation leaks and post-top-K starvation.
func (v *PublishedReadView) rankSemantic(queryVector []float32, limit int, allowed map[string]bool) []SearchHit {
	if len(queryVector) == 0 {
		return []SearchHit{}
	}
	type scored struct {
		index int
		score float64
	}
	ranked := make([]scored, 0, len(v.search))
	for i, el := range v.search {
		// Scope must be applied before ranking/top-K, never after it.
		if !v.visibleSearchElement(el, allowed) {
			continue
		}
		score := cosine32(queryVector, v.semantic.vectors[i])
		if score >= semanticMinScore {
			ranked = append(ranked, scored{i, score})
		}
	}
	sort.SliceStable(ranked, func(i, j int) bool { return ranked[i].score > ranked[j].score })
	if len(ranked) > limit {
		ranked = ranked[:limit]
	}
	out := make([]SearchHit, 0, len(ranked))
	for _, row := range ranked {
		hit := v.searchHit(v.search[row.index])
		hit.Detail = fmt.Sprintf("%s（语义相似度 %.2f）", hit.Detail, row.score)
		out = append(out, hit)
	}
	return out
}

// SearchPublishedView never touches workspace embeddings or workspace model
// rows. Keyword mode retains semantic recall; vector mode ranks by similarity.
// Semantic failure falls back to keyword results from this same publication,
// with a non-sensitive note rather than a misleading silent mode switch.
func (e *Engine) SearchPublishedView(ctx context.Context, tenantID uint64, view *PublishedReadView, query string, mode string, topK int, scope []string) ([]SearchHit, string, error) {
	allowed, err := e.publishedAllowedDomains(ctx, tenantID, view, scope)
	if err != nil {
		return nil, "", err
	}
	mode = strings.ToLower(strings.TrimSpace(mode))
	if mode != "" && mode != "keyword" && mode != "vector" {
		return nil, "", invalidInput("mode 仅支持 keyword|vector")
	}
	query = strings.TrimSpace(query)
	if len(query) > 8192 {
		return nil, "", invalidInput("查询文本过长,最大允许8192字节")
	}
	if query == "" {
		return []SearchHit{}, "", nil
	}
	if topK <= 0 || topK > 50 {
		topK = 8
	}
	queryVector, semErr := view.semanticQueryVector(ctx, query)
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}
	// Revalidate after potentially slow embedding, then filter BEFORE top-K.
	allowed, err = e.publishedAllowedDomains(ctx, tenantID, view, scope)
	if err != nil {
		return nil, "", err
	}
	keyword := view.keywordSearch(query, topK, allowed)
	if semErr != nil {
		return keyword, "发布版本语义检索不可用或超出预算，已回退同一发布快照的关键词匹配", nil
	}
	semantic := view.rankSemantic(queryVector, topK, allowed)
	if mode == "vector" {
		return semantic, "", nil
	}
	out := keyword
	seen := make(map[string]bool, len(out))
	key := func(h SearchHit) string { return h.Kind + "\x00" + h.ElementID }
	for _, h := range out {
		seen[key(h)] = true
	}
	for _, h := range semantic {
		if len(out) >= topK {
			break
		}
		if !seen[key(h)] {
			out = append(out, h)
			seen[key(h)] = true
		}
	}
	return out, "", nil
}

func (e *Engine) EnhancePublishedView(ctx context.Context, tenantID uint64, view *PublishedReadView, question string, scope []string) (*RAGEnhancement, string, error) {
	hits, note, err := e.SearchPublishedView(ctx, tenantID, view, question, "keyword", 12, scope)
	if err != nil {
		return nil, note, err
	}
	out := &RAGEnhancement{Question: question, MentionedObjects: []string{}, MentionedAttrs: []string{}, Suggestions: []string{}}
	objects, attrs := map[string]bool{}, map[string]bool{}
	for _, h := range hits {
		if h.Object != "" && !objects[h.Object] {
			objects[h.Object] = true
			out.MentionedObjects = append(out.MentionedObjects, h.Object)
		}
		for _, a := range h.Attributes {
			if !attrs[a.Name] {
				attrs[a.Name] = true
				out.MentionedAttrs = append(out.MentionedAttrs, a.Name)
			}
		}
		if h.Kind == "属性" && !attrs[h.Name] {
			attrs[h.Name] = true
			out.MentionedAttrs = append(out.MentionedAttrs, h.Name)
		}
	}
	if len(out.MentionedObjects) > 0 {
		out.Suggestions = append(out.Suggestions, fmt.Sprintf("使用 kg_query_sql 查询 %s 的数据", out.MentionedObjects[0]))
		out.Context = fmt.Sprintf("问题涉及 %d 个业务对象: %s", len(out.MentionedObjects), strings.Join(out.MentionedObjects, ", "))
		if len(out.MentionedAttrs) > 0 {
			out.Context += fmt.Sprintf("，%d 个属性: %s", len(out.MentionedAttrs), strings.Join(out.MentionedAttrs[:min(5, len(out.MentionedAttrs))], ", "))
		}
	} else {
		out.Context = "未识别到明确的本体对象，建议先使用 kg_search 探索可用对象"
		out.Suggestions = append(out.Suggestions, "未找到匹配的本体对象，请检查问题描述或扩大搜索范围")
	}
	if len(out.MentionedObjects) >= 2 {
		out.Suggestions = append(out.Suggestions, fmt.Sprintf("使用 kg_trace_path 查找 %s 到 %s 的关系路径", out.MentionedObjects[0], out.MentionedObjects[1]))
	}
	return out, note, nil
}
