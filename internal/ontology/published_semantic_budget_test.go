package ontology

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// The published-snapshot index is built once per view by embedding every search
// element in batches. The budget must cover that whole build.
//
// It was 5s for 449 elements / 29 sequential batches, and a real measured build
// took 18.3s, so every vector search timed out and silently fell back to keyword
// matching: the feature never ran once in production. These tests pin the budget
// to the measured cost so a smaller value cannot be reintroduced.
func TestPublishedSemanticBuildBudgetCoversRealisticPublication(t *testing.T) {
	// 449 elements in batches of 16 is 29 remote calls. At the ~630ms/batch this
	// environment measured, that is ~18.3s. The budget must clear it with room
	// for a slower vendor, and must not be so large that a hung provider stalls
	// a request indefinitely.
	batches := (449 + publishedSemanticBatchSize - 1) / publishedSemanticBatchSize
	require.Equal(t, 29, batches)
	const measuredPerBatch = 630 * time.Millisecond
	measured := time.Duration(batches) * measuredPerBatch
	require.Greater(t, publishedSemanticTimeout, measured,
		"the build budget must exceed the measured build time (%v)", measured)
	require.LessOrEqual(t, publishedSemanticTimeout, 5*time.Minute,
		"the build budget must still bound a hung provider")

	// A query against a built index is one call, not a build.
	require.Greater(t, publishedSemanticQueryTimeout, time.Duration(0))
	require.Less(t, publishedSemanticQueryTimeout, publishedSemanticTimeout,
		"a query must not inherit the whole build budget")
}

// A build that outlives the caller's patience must not be retried per request,
// and must not be reported as "the index is broken". The first caller falls back
// to keyword search; the build keeps going and later callers get vectors.
func TestPublishedSemanticBuildSurvivesOneImpatientCaller(t *testing.T) {
	e, r, st := publishedTestEngine(t)
	v := publishedTestVersion(t, r, st, "v1")
	view, err := e.LoadPublishedReadView(context.Background(), publishedTestTenant, v.ID)
	require.NoError(t, err)

	release := make(chan struct{})
	var batchCalls atomic.Int32
	publishedUseEmbedder(t, &publishedFakeEmbedder{
		batch: func(ctx context.Context, texts []string) ([][]float32, error) {
			batchCalls.Add(1)
			<-release // hold the build open past the caller's deadline
			out := make([][]float32, len(texts))
			for i := range out {
				out[i] = []float32{1, 0}
			}
			return out, nil
		},
	})

	// First caller gives up waiting; it must still get usable keyword hits.
	impatient, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	hits, note, err := e.SearchPublishedView(impatient, publishedTestTenant, view, "订单", "vector", 8, nil)
	require.NoError(t, err)
	require.NotEmpty(t, hits, "a caller that stops waiting still gets keyword results")
	require.Contains(t, note, "关键词")
	require.Contains(t, note, "kg_catalog", "the note must say how to confirm existence")

	// The build was started once and is still running, not restarted per call.
	require.EqualValues(t, 1, batchCalls.Load())

	close(release)
	// A later caller reuses the finished build.
	require.Eventually(t, func() bool {
		hits, note, err := e.SearchPublishedView(context.Background(), publishedTestTenant, view, "订单", "vector", 8, nil)
		return err == nil && note == "" && len(hits) > 0
	}, 5*time.Second, 20*time.Millisecond, "the completed build must serve later callers")
}

// Fallback notes must name a class of failure and must never reproduce the
// provider's error text: it can carry endpoint URLs, model names or credentials.
func TestPublishedSemanticFallbackNoteIsClassifiedAndRedacted(t *testing.T) {
	cases := []struct {
		name    string
		fake    TextEmbedder
		wantSub string
	}{
		{"timeout", &publishedFakeEmbedder{batch: func(context.Context, []string) ([][]float32, error) {
			return nil, context.DeadlineExceeded
		}}, "超时"},
		{"no embedder text", &publishedFakeEmbedder{batch: func(context.Context, []string) ([][]float32, error) {
			return nil, errors.New("嵌入模型未注入,语义检索不可用")
		}}, "没有可用的嵌入模型"},
		{"element budget", &publishedFakeEmbedder{batch: func(context.Context, []string) ([][]float32, error) {
			return nil, errors.New("发布语义索引超过要素预算")
		}}, "超过语义索引预算"},
		{"provider crash", &publishedFakeEmbedder{batch: func(context.Context, []string) ([][]float32, error) {
			return nil, errors.New("dial https://dashscope.aliyuncs.com: api_key=sk-secret failed")
		}}, "语义索引构建失败"},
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
			require.Contains(t, note, tc.wantSub, "the failure class must be named: %s", note)
			require.Contains(t, note, "关键词")
			require.Contains(t, note, "kg_catalog")
			// No upstream detail of any kind.
			for _, leak := range []string{"dashscope", "sk-secret", "api_key", "https://"} {
				require.NotContains(t, strings.ToLower(note), leak)
			}
		})
	}
}

// A keyword-only page cannot support "this concept does not exist". The note has
// to say so, because an agent reading count=0 without it answers 不存在.
func TestPublishedSemanticFallbackWarnsAgainstAbsenceConclusion(t *testing.T) {
	e, r, st := publishedTestEngine(t)
	v := publishedTestVersion(t, r, st, "v1")
	view, err := e.LoadPublishedReadView(context.Background(), publishedTestTenant, v.ID)
	require.NoError(t, err)
	publishedUseEmbedder(t, &publishedFakeEmbedder{batch: func(context.Context, []string) ([][]float32, error) {
		return nil, context.DeadlineExceeded
	}})

	_, note, err := e.SearchPublishedView(context.Background(), publishedTestTenant, view, "客户下的单", "keyword", 8, nil)
	require.NoError(t, err)
	require.Contains(t, note, "不能作为概念不存在的证据")

	// A successful vector search carries no note at all.
	publishedUseEmbedder(t, &publishedFakeEmbedder{})
	fresh, err := e.LoadPublishedReadView(context.Background(), publishedTestTenant, v.ID)
	require.NoError(t, err)
	_, note, err = e.SearchPublishedView(context.Background(), publishedTestTenant, fresh, "订单", "vector", 8, nil)
	require.NoError(t, err)
	require.Empty(t, note)
}