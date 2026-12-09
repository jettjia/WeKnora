package ontology

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/Tencent/WeKnora/internal/searchutil"
)

const (
	publishedSemanticMaxElements  = 2048
	publishedSemanticMaxTextBytes = 2 << 20
	publishedSemanticMaxDimension = 4096
	// publishedSemanticTimeout bounds the *whole* index build, not one batch.
	// It used to be 5s, which was never reachable: this publication has 449
	// elements in batches of 16 — 29 sequential remote embed calls — and a real
	// measured build took 18.3s. Every call therefore timed out and fell back to
	// keyword matching, so vector search was dead code that never once ran. The
	// budget now covers the measured cost with headroom for a slower vendor.
	publishedSemanticTimeout = 60 * time.Second
	// publishedSemanticQueryTimeout bounds a single query embed against an
	// already-built index.
	publishedSemanticQueryTimeout = 10 * time.Second
	publishedSemanticBatchSize    = 16
)

// The index belongs to a view, not a tenant/workspace. Once coalesces concurrent
// builds (including a failed build); the next loaded view may try again. The
// closed channel lets waiters honor their own cancellation without blocking on
// Once's mutex. The embedder used to build also embeds queries for this index.
//
// mu guards done only. The build goroutine publishes err before closing the
// channel, so any reader that receives from it also observes err; mu exists
// because a cached view lets a second request inspect the channel while the
// first one is still assigning it inside Once (see failed).
type publishedSemanticIndex struct {
	once     sync.Once
	mu       sync.Mutex
	done     chan struct{}
	embedder TextEmbedder
	vectors  [][]float32
	err      error
}

func (s *publishedSemanticIndex) channel() chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.done
}

func (s *publishedSemanticIndex) setChannel(done chan struct{}) {
	s.mu.Lock()
	s.done = done
	s.mu.Unlock()
}

// failed reports whether a completed build ended in an error. A build still
// running is not a failure: it may yet succeed, and evicting it would let
// concurrent requests start duplicate builds of the same index.
func (s *publishedSemanticIndex) failed() bool {
	done := s.channel()
	if done == nil {
		return false
	}
	select {
	case <-done:
		return s.err != nil
	default:
		return false
	}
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

	nameLower string
	textLower string
	tokens    []string
	aliases   []string
}

// searchTokens keeps underscores inside identifiers so total_amount remains one
// strong token, while also indexing its parts for queries like "amount". Other
// punctuation and whitespace separate tokens; CJK uses jieba search mode.
func searchTokens(text string) []string {
	text = strings.ToLower(strings.TrimSpace(text))
	if text == "" {
		return nil
	}
	var normalized strings.Builder
	normalized.Grow(len(text))
	for _, r := range text {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' {
			normalized.WriteRune(r)
		} else {
			normalized.WriteRune(' ')
		}
	}
	set := searchutil.TokenizeSimple(normalized.String())
	out := make([]string, 0, len(set)*2)
	for token := range set {
		out = append(out, token)
		if strings.Contains(token, "_") {
			for _, part := range strings.Split(token, "_") {
				if len([]rune(part)) > 1 {
					out = append(out, part)
				}
			}
		}
	}
	sort.Strings(out)
	deduped := out[:0]
	for _, token := range out {
		if len(deduped) == 0 || deduped[len(deduped)-1] != token {
			deduped = append(deduped, token)
		}
	}
	return deduped
}

func (el *publishedSearchElement) prepare(aliases []string) {
	el.nameLower = strings.ToLower(strings.TrimSpace(el.name))
	el.textLower = strings.ToLower(el.text)
	el.tokens = searchTokens(el.name + " " + el.text + " " + el.detail)
	el.aliases = aliases
}

func tokenIn(tokens []string, token string) bool {
	i := sort.SearchStrings(tokens, token)
	return i < len(tokens) && tokens[i] == token
}

func allTokensInName(name string, tokens []string) bool {
	if len(tokens) == 0 {
		return false
	}
	for _, token := range tokens {
		if !strings.Contains(name, token) {
			return false
		}
	}
	return true
}

// allNameTokensInQuery recognizes an object name embedded in a natural-language
// question: "BasKitHeader有多少个字段" must rank the BasKitHeader object as a
// name hit even though the question carries extra tokens. Without this, exact
// object lookups only work when the user types the bare name.
func allNameTokensInQuery(name string, queryTokens []string) bool {
	nameTokens := searchTokens(name)
	if len(nameTokens) == 0 {
		return false
	}
	for _, token := range nameTokens {
		if !tokenIn(queryTokens, token) {
			return false
		}
	}
	return true
}

func aliasMatches(aliases, queryTokens []string, query string) bool {
	for _, alias := range aliases {
		if alias == "" {
			continue
		}
		if alias == query {
			return true
		}
		aliasTokens := searchTokens(alias)
		for _, token := range queryTokens {
			if tokenIn(aliasTokens, token) {
				return true
			}
		}
	}
	return false
}

// objectParts names the elements that belong to an object, for the object's own
// search text.
type objectParts struct {
	attributes []string
	metrics    []string
	relations  []string // "订单客户→客户" style, direction kept because it is meaningful
	terms      []string
}

// partsOf collects one object's published parts in a stable order.
func (v *PublishedReadView) partsOf(objectID string) objectParts {
	parts := objectParts{}
	for _, a := range v.attributes[objectID] {
		if a.Name != "" {
			parts.attributes = append(parts.attributes, a.Name)
		}
	}
	for _, m := range v.state.Metrics {
		if m.ObjectID == objectID && m.Name != "" {
			parts.metrics = append(parts.metrics, m.Name)
		}
	}
	for _, r := range v.state.Relations {
		if r.Status != ObjectPublished || r.FromObjectID != objectID {
			continue
		}
		to, ok := v.objects[r.ToObjectID]
		if !ok || to.Status != ObjectPublished {
			continue
		}
		parts.relations = append(parts.relations, r.Name+"→"+to.Name)
	}
	for _, term := range v.state.Terms {
		for _, a := range v.attributes[objectID] {
			if a.VocabID == term.VocabularyID && term.Label != "" {
				parts.terms = append(parts.terms, term.Label)
			}
		}
	}
	sort.Strings(parts.attributes)
	sort.Strings(parts.metrics)
	sort.Strings(parts.relations)
	return parts
}

// objectSearchText is the embedded text for a concept.
//
// Order matters for retrieval: the name and description lead, the parts follow
// and are capped, so a concept with 40 fields does not drown out a concept with
// 5. The cap keeps the text budget meaningful and avoids one large object
// dominating the index.
func objectSearchText(o Object, parts objectParts) string {
	var b strings.Builder
	fmt.Fprintf(&b, "对象 %s：%s", o.Name, truncRunes(o.Description, 240))
	if o.Alias != "" {
		fmt.Fprintf(&b, "（别名 %s）", o.Alias)
	}
	appendPart := func(label string, values []string, max int) {
		if len(values) == 0 {
			return
		}
		if len(values) > max {
			values = values[:max]
		}
		fmt.Fprintf(&b, " %s %s", label, strings.Join(values, "、"))
	}
	appendPart("其字段", parts.attributes, 12)
	appendPart("其指标", parts.metrics, 6)
	appendPart("其关系", parts.relations, 6)
	appendPart("其术语", parts.terms, 6)
	return b.String()
}

func (v *PublishedReadView) searchElements() []publishedSearchElement {
	out := make([]publishedSearchElement, 0, len(v.state.Objects)+len(v.state.Attributes))
	published := func(id string) (Object, bool) { o, ok := v.objects[id]; return o, ok && o.Status == ObjectPublished }
	termsByVocab := make(map[string][]string, len(v.state.Vocabularies))
	for _, term := range v.state.Terms {
		termsByVocab[term.VocabularyID] = append(termsByVocab[term.VocabularyID], term.Label)
	}
	for _, labels := range termsByVocab {
		sort.Strings(labels)
	}
	for _, o := range v.state.Objects {
		if o.Status != ObjectPublished {
			continue
		}
		// The object's own text carries its structure, not just its one-line
		// description. A 22-character description competes against attributes
		// that embed a full physical binding string, so the concept lost on
		// information alone. Naming the parts ("其字段 客户ID、下单时间 …、指标
		// 销售额、关联 订单客户") describes the concept without pretending to be
		// each field, so "客户下的单" can match the object that owns them.
		el := publishedSearchElement{id: o.ID, kind: "对象", domainID: o.DomainID, objectID: o.ID, name: o.Name, detail: o.Description,
			text: objectSearchText(o, v.partsOf(o.ID))}
		el.prepare(splitAlias(o.Alias))
		out = append(out, el)
		for _, a := range v.attributes[o.ID] {
			// The object name is deliberately NOT in the embedded text. It used
			// to lead every attribute ("订单 的属性 客户ID"), so all 265 attributes
			// inherited the object's meaning and outranked the object itself:
			// asking for 客户下的单 returned 订单.客户ID、订单.下单时间 … and never
			// 订单. Discovery is a concept question, so the concept keeps its own
			// name and its parts describe themselves. The owning object is still
			// carried in the structured hit (`object`) and shown in the label.
			text := fmt.Sprintf("属性 %s：%s（绑定 %s）", a.Name, truncRunes(a.Note, 120), a.Bind)
			// Controlled vocabulary labels act as aliases for the bound attribute
			// without becoming a second attribute row.
			if labels := termsByVocab[a.VocabID]; len(labels) > 0 {
				text += " 术语 " + strings.Join(labels, " ")
			}
			el := publishedSearchElement{id: a.ID, kind: "属性", domainID: o.DomainID, objectID: o.ID, name: o.Name + "." + a.Name, detail: a.Bind, text: text}
			el.prepare(nil)
			out = append(out, el)
		}
	}
	for _, r := range v.state.Relations {
		from, fromOK := published(r.FromObjectID)
		to, toOK := published(r.ToObjectID)
		if r.Status != ObjectPublished || !fromOK || !toOK {
			continue
		}
		el := publishedSearchElement{id: r.ID, kind: "关系", domainID: r.DomainID, objectID: from.ID, fromID: from.ID, toID: to.ID, name: r.Name,
			detail: from.Name + " → " + to.Name, text: fmt.Sprintf("关系 %s：%s → %s %s", r.Name, from.Name, to.Name, truncRunes(r.Description, 120))}
		el.prepare(nil)
		out = append(out, el)
	}
	for _, m := range v.state.Metrics {
		o, ok := published(m.ObjectID)
		if !ok {
			continue
		}
		el := publishedSearchElement{id: m.ID, kind: "口径", domainID: o.DomainID, objectID: o.ID, name: m.Name, detail: m.Expr,
			text: fmt.Sprintf("%s 的口径 %s：%s %s", o.Name, m.Name, truncRunes(m.Expr, 160), m.Window)}
		el.prepare(nil)
		out = append(out, el)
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
		el := publishedSearchElement{id: term.ID, kind: "词表术语", domainID: vocabulary.DomainID, name: term.Label, detail: vocabulary.Name,
			text: fmt.Sprintf("词表 %s 的术语 %s", vocabulary.Name, term.Label)}
		el.prepare(nil)
		out = append(out, el)
	}
	for _, q := range v.state.Questions {
		el := publishedSearchElement{id: q.ID, kind: "能力问题", domainID: q.DomainID, name: q.Question, detail: q.Note,
			text: "能力问题：" + truncRunes(q.Question, 400)}
		el.prepare(nil)
		out = append(out, el)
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
		hit.ReadVia = v.objectReadVia(el.objectID)
	}
	if el.kind == "对象" {
		hit.Attributes = v.hitAttributes(el.objectID)
		hit.Metrics = v.hitMetrics(el.objectID)
	}
	return hit
}

func (v *PublishedReadView) hitMetrics(objectID string) []HitMetric {
	out := []HitMetric{}
	for _, m := range v.state.Metrics {
		if m.ObjectID == objectID {
			out = append(out, HitMetric{ID: m.ID, Name: m.Name})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// keywordSearch uses deterministic rank buckets instead of raw substring order:
// exact name > name match > whole-word alias > description coverage. Alias-only
// hits are capped so they cannot crowd out precise name matches.
func (v *PublishedReadView) keywordSearch(query string, limit int, allowed map[string]bool) ([]SearchHit, map[string]int) {
	query = strings.ToLower(strings.TrimSpace(query))
	counts := map[string]int{}
	if query == "" || limit <= 0 {
		return []SearchHit{}, counts
	}
	queryTokens := searchTokens(query)
	type ranked struct {
		index    int
		bucket   int
		coverage int
		nameLen  int
		name     string
	}
	rows := make([]ranked, 0, len(v.search))
	for i := range v.search {
		el := &v.search[i]
		if !v.visibleSearchElement(*el, allowed) {
			continue
		}
		exact := el.nameLower == query
		nameHit := allTokensInName(el.nameLower, queryTokens) ||
			(el.kind == "对象" && allNameTokensInQuery(el.nameLower, queryTokens))
		aliasHit := !exact && aliasMatches(el.aliases, queryTokens, query)
		coverage := 0
		for _, token := range queryTokens {
			if strings.Contains(el.nameLower, token) || strings.Contains(el.textLower, token) || tokenIn(el.tokens, token) {
				coverage++
			}
		}
		fullText := strings.Contains(el.textLower, query)
		if !exact && !nameHit && !aliasHit && coverage == 0 && !fullText {
			continue
		}
		bucket := 3
		if exact {
			bucket = 0
		} else if nameHit {
			bucket = 1
		} else if aliasHit {
			bucket = 2
		}
		counts[el.kind]++
		rows = append(rows, ranked{index: i, bucket: bucket, coverage: coverage, nameLen: len([]rune(el.name)), name: el.nameLower})
	}
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		if a.bucket != b.bucket {
			return a.bucket < b.bucket
		}
		if a.coverage != b.coverage {
			return a.coverage > b.coverage
		}
		if a.nameLen != b.nameLen {
			return a.nameLen < b.nameLen
		}
		if a.name != b.name {
			return a.name < b.name
		}
		return a.index < b.index
	})
	out := make([]SearchHit, 0, min(limit, len(rows)))
	aliasSeats := 0
	// One seat per concept. Duplicate competency questions are a real state —
	// the same question can be registered repeatedly, and this workspace holds
	// eight copies of one CQ — so an undeduped page returns the same sentence
	// several times and crowds out the objects and metrics the caller needs to
	// answer it. Other kinds stay keyed by ID: attributes that share a generic
	// name (e.g. "名称") are genuinely different elements.
	seen := make(map[string]bool, len(rows))
	for _, row := range rows {
		if row.bucket == 2 {
			if aliasSeats >= 2 {
				continue
			}
			aliasSeats++
		}
		hit := v.searchHit(v.search[row.index])
		if key := searchSeatKey(hit); key != "" {
			if seen[key] {
				continue
			}
			seen[key] = true
		}
		out = append(out, hit)
		if len(out) == limit {
			break
		}
	}
	return out, counts
}

// searchSeatKey identifies a hit that may appear only once in a result page.
// Competency questions are keyed by their text: the element ID differs per
// registration, so an ID key would not dedupe them. Empty means "do not dedupe".
// searchSeatKey identifies a hit that may appear only once in a result page.
//
// Competency questions and vocabulary terms are keyed by their text: the element
// ID differs per registration (the same question can be registered repeatedly,
// and one label can live in several vocabularies), so an ID key would not dedupe
// them. A real query returned 传感器预警 four times and filled the page.
//
// Empty means "do not dedupe": attributes that share a generic name such as
// "名称" are genuinely different elements on different objects.
func searchSeatKey(hit SearchHit) string {
	switch hit.Kind {
	case "能力问题", "词表术语":
	default:
		return ""
	}
	text := strings.ToLower(strings.Join(strings.Fields(hit.Name), " "))
	if text == "" {
		return ""
	}
	return hit.Kind + "\x00" + text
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

// semanticQueryVector builds the index on first use, then embeds the query.
//
// The build and the query have separate budgets on purpose. A build runs once
// per view and costs N remote batches; a query costs one call. Sharing a single
// short deadline meant the first caller paid the build time inside its own
// request budget, so any publication larger than a handful of elements could
// never do a vector search.
//
// A build in flight does not block the caller past its budget: the caller waits
// on its own deadline and falls back to keyword search if the build is still
// running. The build itself continues (WithoutCancel) so one slow first caller
// does not poison the view for everyone else — if it fails, the view keeps the
// error and the next loaded view retries.
func (v *PublishedReadView) semanticQueryVector(ctx context.Context, query string) ([]float32, error) {
	waitBudget := ctx
	if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > publishedSemanticTimeout {
		var cancel context.CancelFunc
		waitBudget, cancel = context.WithTimeout(ctx, publishedSemanticTimeout)
		defer cancel()
	}
	v.semantic.once.Do(func() {
		done := make(chan struct{})
		v.semantic.setChannel(done)
		// One bounded build survives the initiating caller's cancellation; each
		// waiter retains its own deadline. A conforming TextEmbedder honors ctx.
		buildCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), publishedSemanticTimeout)
		go func() {
			defer stop()
			defer close(done)
			v.semantic.err = v.buildSemanticIndex(buildCtx)
		}()
	})
	select {
	case <-waitBudget.Done():
		return nil, waitBudget.Err()
	case <-v.semantic.channel():
	}
	if v.semantic.err != nil {
		return nil, v.semantic.err
	}
	if len(v.semantic.vectors) == 0 {
		return nil, nil
	}
	queryCtx, cancelQuery := context.WithTimeout(ctx, publishedSemanticQueryTimeout)
	defer cancelQuery()
	queryVector, err := v.semantic.embedder.Embed(queryCtx, query)
	if err != nil {
		return nil, err
	}
	if !validPublishedVector(queryVector, len(v.semantic.vectors[0])) {
		return nil, fmt.Errorf("查询向量无效")
	}
	return queryVector, nil
}

// semanticKindBoost lifts concepts above their own parts in vector ranking.
//
// An object's attributes and relations are built from the object's name
// ("订单 的属性 客户ID"), so every one of the 265 attributes in this publication
// carries the object's semantics in its text. Cosine similarity alone therefore
// ranks a concept below its own fields: "客户下的单" returned 订单.客户ID,
// 订单客户, 订单.下单时间 … and never the 订单 object itself, which is the only
// hit an agent can query.
//
// Discovery is a "which concept do you mean" question, so a concept that is
// merely close should outrank a field that is closer. Metrics and controlled
// vocabulary terms are queryable concepts too and get a smaller lift; attributes
// and relations stay at zero because they are reached through their object.
//
// The lift is deliberately small. At 0.10 every object from an unrelated corner
// of the publication jumped above the metric that actually answered the
// question ("东西够不够卖" put 需求预测 above 可用库存合计). 0.04 is enough to break
// the tie against an attribute with the same name prefix, which is what this
// exists for, without overriding a clearly better similarity score.
var semanticKindBoost = map[string]float64{
	"对象":   0.04,
	"口径":   0.02,
	"词表术语": 0.01,
}

// semanticFloorForQuery lowers the cutoff for conversational sentences.
//
// semanticMinScore (0.45) was tuned on short ontology terms, where a real match
// scores 0.55-0.7. A colloquial question is a different distribution: "东西够不够卖"
// scored 0.45-0.47 against the inventory metric that actually answers it, so the
// floor cut away the right answer along with the noise. A long natural-language
// sentence that is asking something is not evidence of a weak match, so the
// floor drops a little. Short term lookups keep the strict floor.
//
// This is not "lower the bar until something matches": unrelated text still
// clusters far below 0.40.
func semanticFloorForQuery(query string) float64 {
	trimmed := strings.TrimSpace(query)
	runes := len([]rune(trimmed))
	if runes == 0 {
		return semanticMinScore
	}
	// Asking, or speaking rather than naming: particles and measure words mark
	// a sentence ("东西够不够卖"), while a bare term does not ("库存").
	asking := strings.ContainsAny(trimmed, "？?吗呢吧")
	// Colloquial markers. Kept to words that do not appear in real ontology names.
	speaking := strings.Contains(trimmed, "够不够") || strings.Contains(trimmed, "有没有") ||
		strings.Contains(trimmed, "是不是") || strings.Contains(trimmed, "要不要") ||
		strings.Contains(trimmed, "多少") || strings.Contains(trimmed, "哪些") ||
		strings.Contains(trimmed, "比较") || strings.Contains(trimmed, "东西")
	if asking || speaking || runes >= 8 {
		return 0.40
	}
	return semanticMinScore
}

// rankSemantic ranks by similarity plus the kind prior above.
func (v *PublishedReadView) rankSemantic(queryVector []float32, query string, limit int, allowed map[string]bool) []SearchHit {
	if len(queryVector) == 0 {
		return []SearchHit{}
	}
	type scored struct {
		index    int
		score    float64 // raw cosine similarity, reported to the caller
		priority float64 // score plus kind prior, used only for ordering
	}
	ranked := make([]scored, 0, len(v.search))
	floor := semanticFloorForQuery(query)
	for i, el := range v.search {
		// Scope must be applied before ranking/top-K, never after it.
		if !v.visibleSearchElement(el, allowed) {
			continue
		}
		score := cosine32(queryVector, v.semantic.vectors[i])
		if score >= floor {
			ranked = append(ranked, scored{index: i, score: score, priority: score + semanticKindBoost[el.kind]})
		}
	}
	sort.SliceStable(ranked, func(i, j int) bool {
		if ranked[i].priority != ranked[j].priority {
			return ranked[i].priority > ranked[j].priority
		}
		return ranked[i].score > ranked[j].score
	})
	// Dedupe before truncation, not after: otherwise duplicate competency
	// questions occupy every top-K seat and the caller never sees the object or
	// metric that would answer the question. Each surviving duplicate still
	// counts once toward the page budget.
	seen := make(map[string]bool, len(ranked))
	kept := ranked[:0]
	for _, row := range ranked {
		hit := v.searchHit(v.search[row.index])
		if key := searchSeatKey(hit); key != "" {
			if seen[key] {
				continue
			}
			seen[key] = true
		}
		kept = append(kept, row)
	}
	ranked = kept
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
	hits, _, note, err := e.SearchPublishedViewDetailed(ctx, tenantID, view, query, mode, topK, scope)
	return hits, note, err
}

// SearchPublishedViewDetailed additionally returns keyword match counts by kind
// before top-K truncation. Counts describe discovery coverage, not a page size.
func (e *Engine) SearchPublishedViewDetailed(ctx context.Context, tenantID uint64, view *PublishedReadView, query string, mode string, topK int, scope []string) ([]SearchHit, map[string]int, string, error) {
	allowed, err := e.publishedAllowedDomains(ctx, tenantID, view, scope)
	if err != nil {
		return nil, nil, "", err
	}
	mode = strings.ToLower(strings.TrimSpace(mode))
	if mode != "" && mode != "keyword" && mode != "vector" {
		return nil, nil, "", invalidInput("mode 仅支持 keyword|vector")
	}
	query = strings.TrimSpace(query)
	if len(query) > 8192 {
		return nil, nil, "", invalidInput("查询文本过长,最大允许8192字节")
	}
	if query == "" {
		return []SearchHit{}, map[string]int{}, "", nil
	}
	if topK <= 0 || topK > 50 {
		topK = 8
	}
	queryVector, semErr := view.semanticQueryVector(ctx, query)
	// The fallback below is local work: it reads the pinned snapshot, not the
	// network. So a caller whose own deadline expired while waiting for the
	// embedder must still get keyword results — refusing there would turn
	// "semantic search was slow" into "the tool returned nothing". Only an
	// explicit cancellation is terminal.
	fallbackCtx := ctx
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		fallbackCtx = context.WithoutCancel(ctx)
	}
	if err := fallbackCtx.Err(); err != nil {
		return nil, nil, "", err
	}
	// Revalidate after potentially slow embedding, then filter BEFORE top-K.
	allowed, err = e.publishedAllowedDomains(fallbackCtx, tenantID, view, scope)
	if err != nil {
		return nil, nil, "", err
	}
	keyword, counts := view.keywordSearch(query, topK, allowed)
	// 社区命中(GraphRAG spike):只水合不写入(发布读路径零写入纪律);构建
	// 发生在发布后与显式重建端点。这里立即并入 keyword——下面的语义降级
	// 提前返回也要携带社区命中,否则无嵌入模型部署永远看不到社区。
	communityHits := e.communitySearchHits(fallbackCtx, tenantID, view, query, allowed, topK)
	if len(communityHits) > 0 {
		counts["社区"] = len(communityHits)
		communitySeen := make(map[string]bool, len(keyword))
		for _, h := range keyword {
			communitySeen[h.Kind+"\x00"+h.ElementID] = true
		}
		for _, h := range communityHits {
			if len(keyword) >= topK {
				break
			}
			if !communitySeen[h.Kind+"\x00"+h.ElementID] {
				keyword = append(keyword, h)
				communitySeen[h.Kind+"\x00"+h.ElementID] = true
			}
		}
	}
	if semErr != nil {
		// Classify instead of one catch-all sentence. The caller needs to know
		// whether to retry (timeout / build in flight) or stop trying (no
		// embedder, broken index) — and keyword-only recall cannot support a
		// "this concept does not exist" conclusion, which is the one thing an
		// agent must not infer from count=0 here.
		//
		// The provider error text is not reproduced: it can carry endpoint URLs,
		// model names or credentials. The classes below are fixed phrases.
		reason := "语义索引构建失败"
		switch {
		case errors.Is(semErr, context.DeadlineExceeded):
			reason = "语义索引构建超时，可重试"
		case errors.Is(semErr, context.Canceled):
			reason = "语义索引构建被取消"
		default:
			msg := semErr.Error()
			switch {
			case strings.Contains(msg, "嵌入模型未注入"), strings.Contains(msg, "没有可用的嵌入模型"):
				reason = "当前租户没有可用的嵌入模型"
			case strings.Contains(msg, "超过要素预算"), strings.Contains(msg, "超过文本预算"):
				reason = "发布版本要素数量超过语义索引预算"
			case strings.Contains(msg, "向量无效"), strings.Contains(msg, "数量不匹配"), strings.Contains(msg, "维度"):
				reason = "嵌入返回的向量不符合索引要求"
			}
		}
		return keyword, counts, "已回退关键词匹配：" + reason +
			"。关键词是字面匹配，count=0 不能作为概念不存在的证据；确认某对象是否存在请用 kg_catalog 遍历该域。", nil
	}
	semantic := view.rankSemantic(queryVector, query, topK, allowed)
	if mode == "vector" {
		vectorCounts := map[string]int{}
		for _, hit := range semantic {
			vectorCounts[hit.Kind]++
		}
		return semantic, vectorCounts, "", nil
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
	for _, h := range communityHits {
		if len(out) >= topK {
			break
		}
		if !seen[key(h)] {
			out = append(out, h)
			seen[key(h)] = true
		}
	}
	return out, counts, "", nil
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
