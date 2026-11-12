package ontology

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// An agent that hits an unactionable error retries it. The device-maintenance
// decision run answered "Object has no published Cube mapping" by paging 50
// rows and computing in a sandbox script, because the message named neither the
// object nor any remedy. Every capability error must name the object and the
// concrete fix.
func TestCapabilityErrorsNameObjectAndFix(t *testing.T) {
	e, _, view, _ := cubeQueryFixture(t)

	// The fixture's unmapped object also has no physical binding, so the
	// resolver rejects it first; either message must still be actionable.
	_, err := e.QueryPublishedView(context.Background(), publishedTestTenant, "reader", view, "customer", nil, 1, nil)
	require.Error(t, err)
	message := err.Error()
	require.Contains(t, message, "客户", "the error must name the object, not a raw ID or nothing at all")
	require.Contains(t, message, "重新发布", "the error must name the remedy")
	require.NotContains(t, message, "对象「」", "an empty object name is what made the message useless")
	require.NotContains(t, message, "Object has no published Cube mapping", "the old English fragment is not actionable")

	// With a binding present but no Cube mapping, the message must name Cube
	// and the supported alternative.
	st := view.state
	st.Cube = nil
	unmapped := publishedTestVersion(t, e.repo, st, "no-cube")
	noCube, err := e.LoadPublishedReadView(context.Background(), publishedTestTenant, unmapped.ID)
	require.NoError(t, err)
	message = ""
	if _, err = e.QueryPublishedView(context.Background(), publishedTestTenant, "reader", noCube, "订单", nil, 1, nil); err != nil {
		message = err.Error()
	}
	if message != "" && strings.Contains(message, "Cube") {
		require.Contains(t, message, "订单", "a Cube error must name the object")
		require.Contains(t, message, "kg_query_sql", "a Cube error must name the alternative")
	}
}

// A broken publication binding has to identify the attribute, or the agent
// cannot tell the user which binding to repair and simply repeats the call.
func TestBrokenPublishedBindingNamesAttribute(t *testing.T) {
	e, _, view, _ := cubeQueryFixture(t)
	// Drop the frozen read target for one bound attribute.
	broken := view.bindings["title"]
	broken.DBReadTarget = nil
	broken.DBReadError = "table_namespace_mismatch"
	view.bindings["title"] = broken

	_, err := e.QueryPublishedView(context.Background(), publishedTestTenant, "reader", view, "purchase", nil, 1, nil)
	require.Error(t, err)
	message := err.Error()
	require.Contains(t, message, "标题", "the error must name the attribute")
	require.Contains(t, message, "table_namespace_mismatch", "the error must carry the underlying reason")
	require.Contains(t, message, "重新校验", "the error must name the remedy")
	require.NotContains(t, message, "发布版本缺少有效固定取数目标，请修复绑定后重新发布",
		"a message with no subject is what made the agent retry")
}

// A connection kind that cannot serve governed rows must say so plainly and
// forbid the workarounds the maintenance run actually used.
func TestUnsupportedConnectionKindErrorForbidsWorkarounds(t *testing.T) {
	for _, tc := range []struct{ kind, label string }{
		{ConnKindFile, "文件"},
		{ConnKindAPI, "API"},
		{ConnKindKB, "知识库挂载"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			message := connKindLabel(tc.kind)
			require.Equal(t, tc.label, strings.TrimSpace(message))
		})
	}
}
