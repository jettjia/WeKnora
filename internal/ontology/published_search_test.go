package ontology

import (
	"context"
	"errors"
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type publishedFakeEmbedder struct {
	batchCalls atomic.Int32
	queryCalls atomic.Int32
	batch      func(context.Context, []string) ([][]float32, error)
	query      func(context.Context, string) ([]float32, error)
}

func (f *publishedFakeEmbedder) Embed(ctx context.Context, text string) ([]float32, error) {
	f.queryCalls.Add(1)
	if f.query != nil {
		return f.query(ctx, text)
	}
	return []float32{1, 0}, nil
}

func (f *publishedFakeEmbedder) BatchEmbed(ctx context.Context, texts []string) ([][]float32, error) {
	f.batchCalls.Add(1)
	if f.batch != nil {
		return f.batch(ctx, texts)
	}
	out := make([][]float32, len(texts))
	for i := range out {
		out[i] = []float32{1, 0}
	}
	return out, nil
}

func publishedUseEmbedder(t *testing.T, f TextEmbedder) {
	t.Helper()
	embedderMu.RLock()
	old := embedderResolver
	embedderMu.RUnlock()
	SetEmbedderResolver(func(context.Context, uint64) (TextEmbedder, error) { return f, nil })
	t.Cleanup(func() { SetEmbedderResolver(old) })
}

func TestPublishedSearchSnapshotOnlyAndScopeBeforeTopK(t *testing.T) {
	e, r, st := publishedTestEngine(t)
	private := Domain{ID: "private", TenantID: publishedTestTenant, Name: "私域"}
	require.NoError(t, r.DB().Create(&private).Error)
	st.Domains = append(st.Domains, private)
	st.Objects = append(st.Objects, Object{ID: "top-secret", TenantID: publishedTestTenant, DomainID: "private", Name: "不能召回", Status: ObjectPublished})
	v := publishedTestVersion(t, r, st, "v1")
	view, err := e.LoadPublishedReadView(context.Background(), publishedTestTenant, v.ID)
	require.NoError(t, err)
	poison := OntologyEmbedding{TenantID: publishedTestTenant, ElementType: "object", ElementID: "poison", DomainID: "sales", Name: "草稿污染", Text: "草稿污染", Vector: types.JSON(`[1,0]`), BuiltAt: time.Now().Add(time.Hour)}
	require.NoError(t, r.DB().Create(&poison).Error)
	var embeddingReads atomic.Int32
	require.NoError(t, r.DB().Callback().Query().Before("gorm:query").Register("published:no_embedding_reads", func(tx *gorm.DB) {
		if tx.Statement.Table == "ontology_embeddings" {
			embeddingReads.Add(1)
			tx.AddError(errors.New("workspace embedding read forbidden"))
		}
	}))
	t.Cleanup(func() { _ = r.DB().Callback().Query().Remove("published:no_embedding_reads") })
	fake := &publishedFakeEmbedder{batch: func(ctx context.Context, texts []string) ([][]float32, error) {
		out := make([][]float32, len(texts))
		for i, text := range texts {
			switch {
			case strings.HasPrefix(text, "对象 订单"):
				out[i] = []float32{0.8, 0.6}
			case strings.Contains(text, "不能召回"):
				out[i] = []float32{1, 0}
			default:
				out[i] = []float32{0, 1}
			}
		}
		return out, nil
	}}
	publishedUseEmbedder(t, fake)
	hits, note, err := e.SearchPublishedView(context.Background(), publishedTestTenant, view, "synonym", "vector", 1, []string{"销售域"})
	require.NoError(t, err)
	require.Empty(t, note)
	require.Len(t, hits, 1)
	require.Equal(t, "订单", hits[0].Name)
	require.Equal(t, "标题", hits[0].Attributes[0].Name)
	require.Zero(t, embeddingReads.Load())
	// Later publication and workspace deletion cannot change this view or its vectors.
	st.Objects[0].Name = "新版对象"
	publishedTestVersion(t, r, st, "v2")
	hits[0].Attributes[0].Name = "caller mutation"
	again, note, err := e.SearchPublishedView(context.Background(), publishedTestTenant, view, "synonym", "vector", 1, []string{"sales"})
	require.NoError(t, err)
	require.Empty(t, note)
	require.Equal(t, "订单", again[0].Name)
	require.Equal(t, "标题", again[0].Attributes[0].Name)
	require.EqualValues(t, 1, fake.batchCalls.Load())
}

func TestPublishedKeywordRankingBucketsAliasRescueAndCounts(t *testing.T) {
	e, r, st := publishedTestEngine(t)
	// Link the attribute to the existing vocabulary so the term label is also a
	// searchable alias for the attribute.
	st.Attributes[0].VocabID = "status"
	// The existing attribute carries the published binding; use an underscored
	// identifier to verify token preservation without adding an unbound attribute.
	st.Attributes[0].Bind = "source.records.total_amount"
	for _, name := range []string{"对象甲", "对象乙", "对象丙"} {
		st.Objects = append(st.Objects, Object{ID: "alias-" + name, TenantID: publishedTestTenant,
			DomainID: "sales", Name: name, Alias: "purchase", Status: ObjectPublished})
	}
	st.Objects = append(st.Objects, Object{ID: "kit-header", TenantID: publishedTestTenant,
		DomainID: "sales", Name: "BasKitHeader", Alias: "bas_kit_header", Status: ObjectPublished})
	v := publishedTestVersion(t, r, st, "ranking-v1")
	view, err := e.LoadPublishedReadView(context.Background(), publishedTestTenant, v.ID)
	require.NoError(t, err)
	ctx := context.Background()

	hits, counts, _, err := e.SearchPublishedViewDetailed(ctx, publishedTestTenant, view, "订单", "keyword", 10, []string{"sales"})
	require.NoError(t, err)
	require.NotEmpty(t, hits)
	require.Equal(t, "订单", hits[0].Name, "object name must outrank its attributes")
	require.Positive(t, counts["对象"])
	require.Positive(t, counts["属性"])
	var orderHit SearchHit
	for _, hit := range hits {
		if hit.Kind == "对象" && hit.Name == "订单" {
			orderHit = hit
		}
	}
	require.Equal(t, "total", orderHit.Metrics[0].ID, "object hit must carry metric IDs")

	hits, _, _, err = e.SearchPublishedViewDetailed(ctx, publishedTestTenant, view, "订单总量", "keyword", 10, []string{"sales"})
	require.NoError(t, err)
	require.Equal(t, "订单总量", hits[0].Name, "exact metric name must rank first")

	hits, _, _, err = e.SearchPublishedViewDetailed(ctx, publishedTestTenant, view, "purchase", "keyword", 10, []string{"sales"})
	require.NoError(t, err)
	aliasOnly := 0
	for _, hit := range hits {
		if hit.Kind == "对象" && hit.Name != "订单" {
			aliasOnly++
		}
	}
	require.LessOrEqual(t, aliasOnly, 2, "alias-only hits must be capped")

	hits, _, _, err = e.SearchPublishedViewDetailed(ctx, publishedTestTenant, view, "已付款", "keyword", 10, []string{"sales"})
	require.NoError(t, err)
	foundLinkedAttr := false
	for _, hit := range hits {
		if hit.Kind == "属性" && hit.Name == "订单.标题" {
			foundLinkedAttr = true
		}
	}
	require.True(t, foundLinkedAttr, "vocabulary term must match its linked attribute")

	for _, query := range []string{"total_amount", "amount"} {
		hits, _, _, err = e.SearchPublishedViewDetailed(ctx, publishedTestTenant, view, query, "keyword", 10, []string{"sales"})
		require.NoError(t, err)
		found := false
		for _, hit := range hits {
			if hit.AttributeID == "title" {
				found = true
			}
		}
		require.True(t, found, "identifier token %q must match dotted/underscored bind", query)
	}

	first, _, _, err := e.SearchPublishedViewDetailed(ctx, publishedTestTenant, view, "订单 purchase", "keyword", 10, []string{"sales"})
	require.NoError(t, err)
	second, _, _, err := e.SearchPublishedViewDetailed(ctx, publishedTestTenant, view, "订单 purchase", "keyword", 10, []string{"sales"})
	require.NoError(t, err)
	require.Equal(t, hitNames(first), hitNames(second), "repeated queries must be deterministic")
	require.Equal(t, "订单", first[0].Name)

	hits, _, _, err = e.SearchPublishedViewDetailed(ctx, publishedTestTenant, view, "BasKitHeader有多少个字段", "keyword", 10, []string{"sales"})
	require.NoError(t, err)
	require.NotEmpty(t, hits)
	require.Equal(t, "对象", hits[0].Kind, "an object name embedded in a question must be recognized as a name hit")
	require.Equal(t, "BasKitHeader", hits[0].Name)
}

func hitNames(hits []SearchHit) []string {
	out := make([]string, len(hits))
	for i, hit := range hits {
		out[i] = hit.Kind + ":" + hit.Name
	}
	return out
}

func TestPublishedSearchConcurrentBuildAndDetachedVectors(t *testing.T) {
	e, r, st := publishedTestEngine(t)
	v := publishedTestVersion(t, r, st, "v1")
	view, err := e.LoadPublishedReadView(context.Background(), publishedTestTenant, v.ID)
	require.NoError(t, err)
	entered, release := make(chan struct{}), make(chan struct{})
	var providerVectors [][]float32
	fake := &publishedFakeEmbedder{batch: func(ctx context.Context, texts []string) ([][]float32, error) {
		close(entered)
		select {
		case <-release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		providerVectors = make([][]float32, len(texts))
		for i := range providerVectors {
			providerVectors[i] = []float32{1, 0}
		}
		return providerVectors, nil
	}}
	publishedUseEmbedder(t, fake)
	const parallel = 16
	var wg sync.WaitGroup
	errs := make(chan error, parallel)
	for i := 0; i < parallel; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			hits, note, err := e.SearchPublishedView(context.Background(), publishedTestTenant, view, "订单", "vector", 8, nil)
			if err != nil {
				errs <- err
				return
			}
			if note != "" || len(hits) == 0 {
				errs <- errors.New("unexpected semantic fallback")
				return
			}
			for i := range hits {
				if len(hits[i].Attributes) > 0 {
					hits[i].Attributes[0].Name = "caller mutation"
				}
			}
		}()
	}
	<-entered
	close(release)
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
	require.EqualValues(t, 1, fake.batchCalls.Load())
	// Embedder-owned buffers must not be retained by the immutable index.
	for _, vec := range providerVectors {
		vec[0], vec[1] = 0, 1
	}
	hits, note, err := e.SearchPublishedView(context.Background(), publishedTestTenant, view, "订单", "vector", 8, nil)
	require.NoError(t, err)
	require.Empty(t, note)
	require.NotEmpty(t, hits)
	for _, h := range hits {
		for _, a := range h.Attributes {
			require.NotEqual(t, "caller mutation", a.Name)
		}
	}
}

func TestPublishedSearchFailureFallsBackToSameSnapshot(t *testing.T) {
	cases := []struct {
		name string
		fake *publishedFakeEmbedder
	}{
		{"unavailable", &publishedFakeEmbedder{batch: func(context.Context, []string) ([][]float32, error) {
			return nil, errors.New("provider unavailable with private-url")
		}}},
		{"wrong-count", &publishedFakeEmbedder{batch: func(context.Context, []string) ([][]float32, error) { return [][]float32{{1, 0}}, nil }}},
		{"invalid-query", &publishedFakeEmbedder{query: func(context.Context, string) ([]float32, error) { return []float32{float32(math.NaN()), 1}, nil }}},
		{"wrong-dimension", &publishedFakeEmbedder{query: func(context.Context, string) ([]float32, error) { return []float32{1}, nil }}},
		{"timeout", &publishedFakeEmbedder{batch: func(ctx context.Context, texts []string) ([][]float32, error) {
			if _, ok := ctx.Deadline(); !ok {
				return nil, errors.New("missing timeout budget")
			}
			return nil, context.DeadlineExceeded
		}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e, r, st := publishedTestEngine(t)
			v := publishedTestVersion(t, r, st, "v1")
			view, err := e.LoadPublishedReadView(context.Background(), publishedTestTenant, v.ID)
			require.NoError(t, err)
			publishedUseEmbedder(t, tc.fake)
			hits, note, err := e.SearchPublishedView(context.Background(), publishedTestTenant, view, "订单", "vector", 8, nil)
			require.NoError(t, err)
			require.NotEmpty(t, hits)
			require.Equal(t, "订单", hits[0].Name)
			require.Contains(t, note, "关键词")
			require.NotContains(t, note, "private-url", "provider error details must not leak into tool notes")
		})
	}
}

func TestPublishedSearchBudgetAndCancellation(t *testing.T) {
	e, r, st := publishedTestEngine(t)
	for i := 0; i <= publishedSemanticMaxElements; i++ {
		st.Objects = append(st.Objects, Object{ID: newID(), TenantID: publishedTestTenant, DomainID: "sales", Name: "额外对象", Status: ObjectPublished})
	}
	v := publishedTestVersion(t, r, st, "v1")
	view, err := e.LoadPublishedReadView(context.Background(), publishedTestTenant, v.ID)
	require.NoError(t, err)
	fake := &publishedFakeEmbedder{}
	publishedUseEmbedder(t, fake)
	hits, note, err := e.SearchPublishedView(context.Background(), publishedTestTenant, view, "订单", "vector", 8, nil)
	require.NoError(t, err)
	require.NotEmpty(t, hits)
	require.NotEmpty(t, note)
	require.Zero(t, fake.batchCalls.Load())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _, err = e.SearchPublishedView(ctx, publishedTestTenant, view, "订单", "vector", 8, nil)
	require.ErrorIs(t, err, context.Canceled)
}

func TestPublishedSearchLivePermissionAfterIndexBuild(t *testing.T) {
	e, r, st := publishedTestEngine(t)
	e.cfg.EnforceDomainGrants = true
	ctx := types.WithCaller(context.Background(), types.Caller{TenantID: publishedTestTenant, UserID: "reader", Role: types.TenantRoleViewer})
	grant := Grant{ID: newID(), TenantID: publishedTestTenant, DomainID: "sales", SubjectType: SubjectUser, SubjectID: "reader", Role: GrantViewer}
	require.NoError(t, r.DB().Create(&grant).Error)
	v := publishedTestVersion(t, r, st, "v1")
	view, err := e.LoadPublishedReadView(ctx, publishedTestTenant, v.ID)
	require.NoError(t, err)
	publishedUseEmbedder(t, &publishedFakeEmbedder{})
	hits, _, err := e.SearchPublishedView(ctx, publishedTestTenant, view, "订单", "vector", 8, []string{"sales"})
	require.NoError(t, err)
	require.NotEmpty(t, hits)
	require.NoError(t, r.DB().Delete(&grant).Error)
	_, _, err = e.SearchPublishedView(ctx, publishedTestTenant, view, "订单", "vector", 8, []string{"sales"})
	require.ErrorIs(t, err, ErrForbidden)
}
