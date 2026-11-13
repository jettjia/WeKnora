package ontology

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// Discovery answers "which concept do you mean". An object is the only hit an
// agent can actually query, so it must appear in its own domain's results.
//
// Two defects produced a page of attributes with no object at all:
//  1. every attribute's embedded text led with the owning object's name, so all
//     265 attributes in the real publication inherited the object's meaning and
//     buried it — "客户下的单" returned 订单.客户ID … and never 订单;
//  2. an object's text was only name + a one-line description (22 characters in
//     the real publication), which loses on information against attributes that
//     embed a full physical binding.
//
// These tests fail if either regression returns.

// objectFirstIndex reports where the first object and first attribute landed.
func objectFirstIndex(hits []SearchHit) (objectAt, attrAt int) {
	objectAt, attrAt = -1, -1
	for i, hit := range hits {
		if objectAt < 0 && hit.Kind == "对象" {
			objectAt = i
		}
		if attrAt < 0 && hit.Kind == "属性" {
			attrAt = i
		}
	}
	return objectAt, attrAt
}

// A concept must not be buried behind its own fields when the query names it.
func TestSemanticRankingKeepsObjectsAboveTheirOwnFields(t *testing.T) {
	e, r, st := publishedTestEngine(t)
	v := publishedTestVersion(t, r, st, "v1")
	view, err := e.LoadPublishedReadView(context.Background(), publishedTestTenant, v.ID)
	require.NoError(t, err)
	publishedUseEmbedder(t, &publishedFakeEmbedder{})

	hits, _, err := e.SearchPublishedView(context.Background(), publishedTestTenant, view, "订单", "vector", 8, []string{"sales"})
	require.NoError(t, err)
	require.NotEmpty(t, hits)

	objectAt, attrAt := objectFirstIndex(hits)
	require.GreaterOrEqual(t, objectAt, 0, "the object must be discoverable: %+v", hits)
	if attrAt >= 0 {
		// An attribute may legitimately match first (it is a closer field), but
		// the concept cannot sit behind a wall of them.
		require.LessOrEqual(t, objectAt, attrAt+2,
			"the concept was buried behind its fields: %+v", hits)
	}
	// And the object must be first among objects.
	require.Equal(t, "订单", hits[objectAt].Name)
}

// The object's search text names its parts so a concept matches queries about
// what it contains, while each part describes only itself.
func TestObjectSearchTextNamesPartsWithoutClaimingIdentity(t *testing.T) {
	_, r, st := publishedTestEngine(t)
	v := publishedTestVersion(t, r, st, "v1")
	e, err := NewEngine(Config{Enabled: true, EngineURL: "http://127.0.0.1:1", AuditLimit: 50}, r.DB())
	require.NoError(t, err)
	e.actionIdentityResolver = testActionIdentity
	view, err := e.LoadPublishedReadView(context.Background(), publishedTestTenant, v.ID)
	require.NoError(t, err)

	var objectEl, attrEl *publishedSearchElement
	for i := range view.search {
		el := &view.search[i]
		switch {
		case el.kind == "对象" && el.id == "order":
			objectEl = el
		case el.kind == "属性" && el.id == "title":
			attrEl = el
		}
	}
	require.NotNil(t, objectEl)
	require.NotNil(t, attrEl)

	// The object advertises its parts. The fixture stores 订单 → 客户 via 属于.
	require.Contains(t, objectEl.text, "订单")
	require.Contains(t, objectEl.text, "其字段")
	require.Contains(t, objectEl.text, "标题")
	require.Contains(t, objectEl.text, "其关系")
	require.Contains(t, objectEl.text, "属于")
	require.Contains(t, objectEl.text, "其指标")
	require.Contains(t, objectEl.text, "订单总量")

	// The attribute describes itself and does not lead with the object name.
	require.True(t, strings.HasPrefix(attrEl.text, "属性 标题"),
		"attribute text must describe itself: %s", attrEl.text)
	require.NotContains(t, attrEl.text, "订单 的属性",
		"the object name must not lead the attribute text")

	// Keyword recall is preserved: tokens still hold the qualified name.
	require.Contains(t, attrEl.tokens, "订单")
}

// The parts list is capped so a concept with many fields cannot dominate the
// index by text volume.
func TestObjectSearchTextCapsParts(t *testing.T) {
	o := Object{Name: "大对象", Description: strings.Repeat("描", 40)}
	parts := objectParts{}
	for i := 0; i < 50; i++ {
		parts.attributes = append(parts.attributes, "字段甲")
		parts.metrics = append(parts.metrics, "指标乙")
	}
	text := objectSearchText(o, parts)
	fieldSection := strings.Split(text, "其字段 ")[1]
	require.Equal(t, 12, strings.Count(strings.SplitN(fieldSection, " 其", 2)[0], "字段甲"),
		"at most 12 attributes are named: %s", text)
	metricSection := strings.Split(text, "其指标 ")[1]
	require.Equal(t, 6, strings.Count(metricSection, "指标乙"),
		"at most 6 metrics are named: %s", text)
	require.Less(t, len(text), 700, "the text stays bounded: %d", len(text))

	// A trim cap must not produce a dangling separator.
	require.NotContains(t, text, "、 其")
	require.NotContains(t, text, "、其")
}

// An empty parts list must not add empty labels.
func TestObjectSearchTextWithoutParts(t *testing.T) {
	text := objectSearchText(Object{Name: "独立对象"}, objectParts{})
	require.Equal(t, "对象 独立对象：", text)
	require.NotContains(t, text, "其字段")
	require.NotContains(t, text, "其指标")
}
// The similarity floor is tuned per query shape. A colloquial question scores
// lower than a bare term even when it names the right concept, so the strict
// floor cut away correct answers. Short lookups keep the strict floor so
// unrelated text cannot slip in.
func TestSemanticFloorForQuery(t *testing.T) {
	strict := semanticMinScore
	loose := 0.40

	for _, q := range []string{"东西够不够卖", "上个月谁买的比较多", "客户下的单有哪些", "库存还剩多少？"} {
		require.Equal(t, loose, semanticFloorForQuery(q), "conversational query %q must use the lower floor", q)
	}
	for _, q := range []string{"订单", "客户", "发票", "销售订单"} {
		require.Equal(t, strict, semanticFloorForQuery(q), "short lookup %q must keep the strict floor", q)
	}
	require.Equal(t, strict, semanticFloorForQuery(""), "an empty query never relaxes")
	require.Equal(t, loose, semanticFloorForQuery("库存够吗"), "an explicit question relaxes even when short")
	require.Equal(t, loose, semanticFloorForQuery("库存够不够"), "a colloquial sentence relaxes without punctuation")
	require.Equal(t, loose, semanticFloorForQuery("有没有发票"), "a colloquial yes/no question relaxes")
	// A bare term that happens to be 8+ runes is still a term lookup only if it
	// carries no sentence markers; length alone relaxes, so a long single name
	// is the one case where the lower floor applies to a non-question.
	require.Equal(t, loose, semanticFloorForQuery("智能温控器产品需求计划"))
}
