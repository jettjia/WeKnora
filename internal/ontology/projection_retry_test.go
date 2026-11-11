package ontology

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// A release whose renderer failed before any payload hash existed can never
// recover through syncProjection: it short-circuits on the empty hash and stays
// degraded forever, so "retry projection" was a no-op. This reproduces that
// state and proves a retry recomputes the intent instead of replaying it.
func TestRetryProjectionRecomputesIntentAfterRenderFailure(t *testing.T) {
	eng, repo, st := publishedTestEngine(t)
	ctx := context.Background()
	version := publishedTestVersion(t, repo, st, "v-retry-1")

	// Seed the post-failure state: degraded with an empty payload hash.
	require.NoError(t, repo.db.WithContext(ctx).Create(&ProjectionState{
		TenantID: publishedTestTenant, Key: projectionKey(publishedTestTenant), Generation: 1,
		VersionID: version.ID, Version: version.Version, SnapshotHash: version.ContentHash,
		PayloadHash: "", ConfirmedGeneration: 0, Status: "degraded", ErrorCode: "render_invalid",
	}).Error)

	state, err := eng.RetryProjection(ctx, publishedTestTenant)
	require.NoError(t, err)
	require.NotEmpty(t, state.PayloadHash, "retry must recompute the render hash")
	require.Greater(t, state.Generation, int64(1), "recomputing bumps the generation fence")
	require.NotEqual(t, "render_invalid", state.ErrorCode)
}

// A pending intent that already has a payload hash is replayed as-is: a retry
// must not bump the generation when there is nothing to recompute.
func TestRetryProjectionReplaysHealthyIntent(t *testing.T) {
	eng, repo, st := publishedTestEngine(t)
	ctx := context.Background()
	version := publishedTestVersion(t, repo, st, "v-retry-2")

	_, payload, err := renderPublishedProjection(version)
	require.NoError(t, err)
	require.NotEmpty(t, payload)

	require.NoError(t, repo.db.WithContext(ctx).Create(&ProjectionState{
		TenantID: publishedTestTenant, Key: projectionKey(publishedTestTenant), Generation: 4,
		VersionID: version.ID, Version: version.Version, SnapshotHash: version.ContentHash,
		PayloadHash: payload, ConfirmedGeneration: 0, Status: "pending", UpdatedAt: time.Now(),
	}).Error)

	state, err := eng.RetryProjection(ctx, publishedTestTenant)
	require.NoError(t, err)
	require.Equal(t, int64(4), state.Generation, "a healthy retry keeps the generation")
}

// Every legacy spelling present in immutable published snapshots must render.
// These are the exact values that degraded a real projection (number/datetime/
// unset), so this guards the regression at the renderer boundary.
func TestPublishedSnapshotWithLegacyTypesRenders(t *testing.T) {
	eng, repo, st := publishedTestEngine(t)
	_ = eng
	st.Attributes = append(st.Attributes,
		Attribute{ID: "legacy-number", TenantID: publishedTestTenant, ObjectID: "order", Name: "金额", Type: "number"},
		Attribute{ID: "legacy-datetime", TenantID: publishedTestTenant, ObjectID: "order", Name: "下单时间", Type: "datetime"},
		Attribute{ID: "legacy-empty", TenantID: publishedTestTenant, ObjectID: "order", Name: "备注", Type: ""},
	)
	version := publishedTestVersion(t, repo, st, "v-legacy-types")

	domains, payload, err := renderPublishedProjection(version)
	require.NoError(t, err, "legacy spellings must not degrade the projection")
	require.NotEmpty(t, payload)
	require.NotEmpty(t, domains)
}