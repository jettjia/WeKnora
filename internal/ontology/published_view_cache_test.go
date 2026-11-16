package ontology

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

// Loading a publication twice must reuse one view, because the view owns the
// semantic index. Rebuilding it costs one embedding batch per 16 elements — 29
// sequential remote calls for this publication — and it used to happen once per
// agent run: three concurrent questions measured 14.1s, 21.2s and 26.9s on their
// first kg_search and 0.2-0.8s on the second.
func TestPublishedViewIsReusedAcrossLoads(t *testing.T) {
	e, r, st := publishedTestEngine(t)
	v := publishedTestVersion(t, r, st, "v1")
	fake := &publishedFakeEmbedder{}
	publishedUseEmbedder(t, fake)

	first, err := e.LoadPublishedReadView(context.Background(), publishedTestTenant, v.ID)
	require.NoError(t, err)
	_, _, err = e.SearchPublishedView(context.Background(), publishedTestTenant, first, "订单", "vector", 5, nil)
	require.NoError(t, err)
	require.EqualValues(t, 1, fake.batchCalls.Load(), "the index is built in batches")

	second, err := e.LoadPublishedReadView(context.Background(), publishedTestTenant, v.ID)
	require.NoError(t, err)
	require.Same(t, first, second, "the same publication must reuse its loaded view")

	// The reused view still owns a working index.
	hits, note, err := e.SearchPublishedView(context.Background(), publishedTestTenant, second, "订单", "vector", 5, nil)
	require.NoError(t, err)
	require.Empty(t, note)
	require.NotEmpty(t, hits)
	// The second search embedded only its query, not all 449 elements again.
	require.EqualValues(t, 1, fake.batchCalls.Load(), "a cached view must not rebuild the index")
}

// A publication rewritten under the same version ID must not be served from the
// cache. Content hash, not the ID, identifies the snapshot.
func TestPublishedViewCacheRejectsChangedContent(t *testing.T) {
	e, r, st := publishedTestEngine(t)
	v := publishedTestVersion(t, r, st, "v1")
	publishedUseEmbedder(t, &publishedFakeEmbedder{})

	first, err := e.LoadPublishedReadView(context.Background(), publishedTestTenant, v.ID)
	require.NoError(t, err)

	// Rewrite the stored content hash while keeping the ID and the snapshot, so
	// the row no longer matches what was cached. The load must fail on the hash
	// check instead of returning the model that was cached under the old content.
	var row Version
	require.NoError(t, r.DB().First(&row, "id = ?", v.ID).Error)
	require.NoError(t, r.DB().Model(&Version{}).Where("id = ?", v.ID).
		Update("content_hash", "0000000000000000000000000000000000000000000000000000000000000000").Error)

	_, err = e.LoadPublishedReadView(context.Background(), publishedTestTenant, v.ID)
	require.Error(t, err, "a content-hash mismatch must fail, never serve the cached model")

	// Restoring the original hash restores matching content, so the view already
	// built for it is reused rather than rebuilt: the cache is keyed by content,
	// and an unrelated failed load neither invalidates nor poisons it.
	require.NoError(t, r.DB().Model(&Version{}).Where("id = ?", v.ID).Update("content_hash", row.ContentHash).Error)
	third, err := e.LoadPublishedReadView(context.Background(), publishedTestTenant, v.ID)
	require.NoError(t, err)
	require.Same(t, first, third)
}

// A failed semantic build must not be cached: before the cache every request
// reloaded the view and retried, and a single embedding-provider blip would
// otherwise pin the tenant to keyword search until the process restarted.
func TestPublishedViewCacheRetriesAfterSemanticFailure(t *testing.T) {
	e, r, st := publishedTestEngine(t)
	v := publishedTestVersion(t, r, st, "v1")

	broken := &publishedFakeEmbedder{batch: func(context.Context, []string) ([][]float32, error) {
		return nil, errors.New("provider unavailable")
	}}
	publishedUseEmbedder(t, broken)
	failed, err := e.LoadPublishedReadView(context.Background(), publishedTestTenant, v.ID)
	require.NoError(t, err)
	_, note, err := e.SearchPublishedView(context.Background(), publishedTestTenant, failed, "订单", "vector", 5, nil)
	require.NoError(t, err)
	require.Contains(t, note, "关键词", "a broken index falls back to keyword search")
	require.Greater(t, broken.batchCalls.Load(), int32(0), "the build must have been attempted")
	require.True(t, failed.semantic.failed())

	// The next load must not hand back the poisoned view.
	healthy := &publishedFakeEmbedder{}
	publishedUseEmbedder(t, healthy)
	recovered, err := e.LoadPublishedReadView(context.Background(), publishedTestTenant, v.ID)
	require.NoError(t, err)
	require.NotSame(t, failed, recovered, "a view whose build failed must not be reused")

	hits, note, err := e.SearchPublishedView(context.Background(), publishedTestTenant, recovered, "订单", "vector", 5, nil)
	require.NoError(t, err)
	require.Empty(t, note)
	require.NotEmpty(t, hits)
}
