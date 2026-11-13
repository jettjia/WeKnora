package ontology

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// withDuplicateQuestions replaces the fixture's competency questions with N
// copies of one sentence: this workspace published eight copies of
// "2026年10月各客户的有效销售金额和订单数是多少？". They are distinct rows with
// distinct IDs, so an ID-keyed dedupe keeps every one of them.
func withDuplicateQuestions(st *elementState, copies int) *elementState {
	question := "各客户的有效销售金额和订单数是多少？"
	st.Questions = []CompetencyQuestion{}
	for i := 0; i < copies; i++ {
		st.Questions = append(st.Questions, CompetencyQuestion{
			ID: newID(), TenantID: publishedTestTenant, DomainID: "sales", Question: question,
		})
	}
	return st
}

// countQuestionSeats reports how many page seats one competency question holds.
func countQuestionSeats(hits []SearchHit, question string) int {
	seen := 0
	for _, hit := range hits {
		if hit.Kind == "能力问题" && strings.TrimSpace(hit.Name) == question {
			seen++
		}
	}
	return seen
}

// The keyword page must spend one seat on a repeated question, leaving room for
// the objects and metrics that actually answer it.
func TestPublishedKeywordSearchDedupesRepeatedQuestions(t *testing.T) {
	e, r, st := publishedTestEngine(t)
	st = withDuplicateQuestions(st, 8)
	v := publishedTestVersion(t, r, st, "cq-dupes")
	view, err := e.LoadPublishedReadView(context.Background(), publishedTestTenant, v.ID)
	require.NoError(t, err)

	hits, _, _, err := e.SearchPublishedViewDetailed(context.Background(), publishedTestTenant, view,
		"各客户的有效销售金额和订单数是多少", "keyword", 8, []string{"sales"})
	require.NoError(t, err)
	require.NotEmpty(t, hits)
	require.Equal(t, 1, countQuestionSeats(hits, "各客户的有效销售金额和订单数是多少？"),
		"the repeated question must occupy exactly one seat: %+v", hits)

	// Distinct questions remain distinct elements.
	st.Questions = append(st.Questions, CompetencyQuestion{ID: newID(), TenantID: publishedTestTenant, DomainID: "sales", Question: "订单总量是多少？"})
	v2 := publishedTestVersion(t, r, st, "cq-dupes-2")
	view2, err := e.LoadPublishedReadView(context.Background(), publishedTestTenant, v2.ID)
	require.NoError(t, err)
	hits2, _, _, err := e.SearchPublishedViewDetailed(context.Background(), publishedTestTenant, view2,
		"订单总量 各客户的有效销售金额和订单数是多少", "keyword", 8, []string{"sales"})
	require.NoError(t, err)
	require.Equal(t, 1, countQuestionSeats(hits2, "订单总量是多少？"))
}

// The vector path truncates to top-K, so dedupe has to happen while ranking:
// deduping afterwards would leave the page full of duplicates and nothing else.
func TestPublishedVectorSearchDedupesBeforeTopK(t *testing.T) {
	e, r, st := publishedTestEngine(t)
	st = withDuplicateQuestions(st, 8)
	v := publishedTestVersion(t, r, st, "cq-dupes-vec")
	view, err := e.LoadPublishedReadView(context.Background(), publishedTestTenant, v.ID)
	require.NoError(t, err)
	// Only competency-question texts align with the query vector, so the eight
	// copies take the whole top-K on their own. Without dedupe the page is three
	// identical sentences and the caller learns nothing.
	publishedUseEmbedder(t, &publishedFakeEmbedder{
		query: func(context.Context, string) ([]float32, error) { return []float32{1, 0}, nil },
		batch: func(_ context.Context, texts []string) ([][]float32, error) {
			out := make([][]float32, len(texts))
			for i, text := range texts {
				if strings.HasPrefix(text, "能力问题") {
					out[i] = []float32{1, 0}
				} else {
					out[i] = []float32{0, 1}
				}
			}
			return out, nil
		},
	})

	hits, _, err := e.SearchPublishedView(context.Background(), publishedTestTenant, view,
		"各客户的有效销售金额和订单数是多少", "vector", 3, []string{"sales"})
	require.NoError(t, err)
	require.Equal(t, 1, countQuestionSeats(hits, "各客户的有效销售金额和订单数是多少？"),
		"top-K must not be filled with one repeated question: %+v", hits)
}

// The workspace-wide endpoint has a separate dedupe over a different index. It
// was keyed by element ID, so every registered copy survived.
func TestWorkspaceSemanticSearchDedupesRepeatedQuestions(t *testing.T) {
	ctx := context.Background()
	e, _ := newTestEngine(t)
	SetEmbedderResolver(func(context.Context, uint64) (TextEmbedder, error) { return fakeEmbedder{512}, nil })
	t.Cleanup(func() { SetEmbedderResolver(nil) })

	const tenant = uint64(313)
	dom, err := e.CreateDomain(ctx, tenant, "owner", &Domain{Name: "销售域", Status: StatusActive})
	require.NoError(t, err)
	obj, err := e.CreateObject(ctx, tenant, "owner", &Object{DomainID: dom.ID, Name: "订单", Status: ObjectPublished})
	require.NoError(t, err)
	_, err = e.CreateAttribute(ctx, tenant, "owner", &Attribute{ObjectID: obj.ID, Name: "金额", Type: AttrDecimal, Bind: "库.orders.amount"})
	require.NoError(t, err)

	question := "各客户的有效销售金额和订单数是多少？"
	for i := 0; i < 8; i++ {
		_, err := e.CreateCQ(ctx, tenant, "owner", &CompetencyQuestion{DomainID: dom.ID, Question: question})
		require.NoError(t, err)
	}

	hits, err := e.SearchPublishedVector(ctx, tenant, question, 8, nil)
	require.NoError(t, err)
	require.NotEmpty(t, hits)
	require.Equal(t, 1, countQuestionSeats(hits, question), "one seat per question: %+v", hits)
}

// filterSemanticHits is the workspace dedupe itself; check its keys directly so
// a regression is not masked by the resolver plumbing above.
func TestFilterSemanticHitsDedupesQuestionsByText(t *testing.T) {
	question := "各客户的有效销售金额和订单数是多少？"
	hits := []SemanticHit{}
	for i := 0; i < 8; i++ {
		hits = append(hits, SemanticHit{Type: "cq", ID: newID(), Name: question, Score: 0.9})
	}
	hits = append(hits, SemanticHit{Type: "object", ID: "o1", Name: "订单", Score: 0.5})
	// Whitespace variants are the same question.
	hits = append(hits, SemanticHit{Type: "cq", ID: newID(), Name: "  " + question + " ", Score: 0.4})

	out := filterSemanticHits(hits, 8)
	cqs, objects := 0, 0
	for _, hit := range out {
		switch hit.Type {
		case "cq":
			cqs++
		case "object":
			objects++
		}
	}
	require.Equal(t, 1, cqs)
	require.Equal(t, 1, objects)

	// Distinct questions are distinct elements and must all survive.
	two := []SemanticHit{
		{Type: "cq", ID: "a", Name: "各客户金额是多少？", Score: 0.9},
		{Type: "cq", ID: "b", Name: "各客户订单数是多少？", Score: 0.8},
	}
	require.Len(t, filterSemanticHits(two, 8), 2)

	// Attributes that share a generic name are genuinely different and stay.
	attrs := []SemanticHit{
		{Type: "attribute", ID: "a1", Name: "名称", Score: 0.9},
		{Type: "attribute", ID: "a2", Name: "名称", Score: 0.8},
	}
	require.Len(t, filterSemanticHits(attrs, 8), 2)
}
// A vocabulary label can live in several vocabularies, so the same term is
// registered more than once with different IDs. A real query returned
// 传感器预警 four times and filled the page with one label.
func TestPublishedVectorDedupesRepeatedVocabularyTerms(t *testing.T) {
	e, r, st := publishedTestEngine(t)
	// Two vocabularies in the same domain sharing one label.
	st.Vocabularies = append(st.Vocabularies, Vocabulary{ID: "sensor", TenantID: publishedTestTenant, DomainID: "sales", Name: "设备术语"})
	for i := 0; i < 4; i++ {
		vocab := "status"
		if i%2 == 1 {
			vocab = "sensor"
		}
		st.Terms = append(st.Terms, VocabularyTerm{
			ID: newID(), TenantID: publishedTestTenant, VocabularyID: vocab, Label: "传感器预警",
		})
	}
	v := publishedTestVersion(t, r, st, "term-dupes")
	view, err := e.LoadPublishedReadView(context.Background(), publishedTestTenant, v.ID)
	require.NoError(t, err)
	publishedUseEmbedder(t, &publishedFakeEmbedder{
		query: func(context.Context, string) ([]float32, error) { return []float32{1, 0}, nil },
		batch: func(_ context.Context, texts []string) ([][]float32, error) {
			out := make([][]float32, len(texts))
			for i, text := range texts {
				if strings.Contains(text, "传感器预警") {
					out[i] = []float32{1, 0}
				} else {
					out[i] = []float32{0, 1}
				}
			}
			return out, nil
		},
	})

	hits, _, err := e.SearchPublishedView(context.Background(), publishedTestTenant, view,
		"传感器预警", "vector", 6, []string{"sales"})
	require.NoError(t, err)
	seen := 0
	for _, hit := range hits {
		if hit.Kind == "词表术语" && hit.Name == "传感器预警" {
			seen++
		}
	}
	require.Equal(t, 1, seen, "one seat per vocabulary label: %+v", hits)
}

// The keyword page follows the same rule.
func TestPublishedKeywordDedupesRepeatedVocabularyTerms(t *testing.T) {
	e, r, st := publishedTestEngine(t)
	st.Vocabularies = append(st.Vocabularies, Vocabulary{ID: "sensor", TenantID: publishedTestTenant, DomainID: "sales", Name: "设备术语"})
	for i := 0; i < 3; i++ {
		vocab := "status"
		if i%2 == 1 {
			vocab = "sensor"
		}
		st.Terms = append(st.Terms, VocabularyTerm{
			ID: newID(), TenantID: publishedTestTenant, VocabularyID: vocab, Label: "传感器预警",
		})
	}
	v := publishedTestVersion(t, r, st, "term-dupes-kw")
	view, err := e.LoadPublishedReadView(context.Background(), publishedTestTenant, v.ID)
	require.NoError(t, err)

	hits, _ := view.keywordSearch("传感器预警", 8, map[string]bool{"sales": true})
	seen := 0
	for _, hit := range hits {
		if hit.Kind == "词表术语" && hit.Name == "传感器预警" {
			seen++
		}
	}
	require.Equal(t, 1, seen, "one seat per vocabulary label: %+v", hits)
}
