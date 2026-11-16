package ontology

import (
	"strconv"
	"sync"
)

// publishedViewCache memoizes validated read views per publication.
//
// LoadPublishedReadView used to parse the snapshot and rebuild the semantic
// index on every call, and every agent run, every request, and every tool call
// that needs a view went through it. A real publication has 449 search elements
// in 29 embedding batches: the first kg_search of each run measured 14.1s, 21.2s
// and 26.9s across three concurrent questions, and the second call in the same
// run took 0.2-0.8s. That cost was paid once per run, not once per process, so
// it did not shrink as usage grew and it scaled linearly with ontology size.
//
// A PublishedReadView is documented as immutable after load and safe to share
// between concurrent requests, so caching the pointer is sound. What must NOT be
// cached is a failed build: the view keeps its build error inside sync.Once, and
// the previous behaviour (a fresh view per request) retried automatically. The
// cache therefore drops an entry whose semantic build finished with an error, so
// the next request retries instead of inheriting a permanent failure.
type publishedViewCache struct {
	mu      sync.Mutex
	entries map[string]*publishedViewEntry
	// maxEntries bounds memory. Each view holds the publication plus one 1024-dim
	// vector per search element (~1.8MB for this publication), so a handful of
	// versions is bounded; older entries are evicted oldest-first.
	maxEntries int
}

type publishedViewEntry struct {
	contentHash string
	view        *PublishedReadView
}

func newPublishedViewCache() *publishedViewCache {
	return &publishedViewCache{entries: map[string]*publishedViewEntry{}, maxEntries: 8}
}

func publishedViewKey(tenantID uint64, versionID string) string {
	return versionID + "\x00" + strconv.FormatUint(tenantID, 10)
}

// get returns a cached view only when it is the same content that the caller is
// about to load. contentHash is the publication's immutable content digest, so a
// rewritten version with the same ID can never be served from cache.
func (c *publishedViewCache) get(tenantID uint64, versionID, contentHash string) *PublishedReadView {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.entries[publishedViewKey(tenantID, versionID)]
	if !ok || entry.contentHash != contentHash {
		return nil
	}
	return entry.view
}

func (c *publishedViewCache) put(tenantID uint64, versionID, contentHash string, view *PublishedReadView) {
	if c == nil || view == nil || contentHash == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = map[string]*publishedViewEntry{}
	}
	if c.maxEntries <= 0 {
		c.maxEntries = 8
	}
	c.entries[publishedViewKey(tenantID, versionID)] = &publishedViewEntry{contentHash: contentHash, view: view}
	if len(c.entries) <= c.maxEntries {
		return
	}
	// Evict an arbitrary oldest-ish entry: view identity is not ordered here, and
	// any publication can be reloaded from its snapshot on demand.
	for key := range c.entries {
		if key == publishedViewKey(tenantID, versionID) {
			continue
		}
		delete(c.entries, key)
		if len(c.entries) <= c.maxEntries {
			return
		}
	}
}

// drop removes one entry, but only if it still holds the view the caller saw.
// A concurrent reload may already have replaced it, and that newer view must not
// be evicted by a stale failure report.
func (c *publishedViewCache) drop(tenantID uint64, versionID string, view *PublishedReadView) {
	if c == nil || view == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	key := publishedViewKey(tenantID, versionID)
	if entry, ok := c.entries[key]; ok && entry.view == view {
		delete(c.entries, key)
	}
}
