package service

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// Quick-answer has no tool loop. The runtime note gives it the published
// catalog (permission-filtered) and says plainly that tools cannot be called,
// so the model stops printing a kg_catalog call as text or reporting "0
// domains" from an unrelated system setting.
func TestPublishedCatalogPromptForQuickAnswer(t *testing.T) {
	eng, ctx, object := servicePublishedFixture(t)

	// A workspace with no publication is a fact, not silence.
	note := publishedCatalogPrompt(ctx, servicePublishedTenant, "当前已发布业务域有哪些？", nil)
	require.Contains(t, note, "no published business ontology version yet")

	servicePublish(t, eng, ctx)

	note = publishedCatalogPrompt(ctx, servicePublishedTenant, "当前已发布业务域及对象数", nil)
	require.Contains(t, note, "NO tool calling")
	require.Contains(t, note, "Never emit a tool call")
	require.Contains(t, note, "业务域")
	require.Contains(t, note, "published objects")
	// The snapshot names the objects, so a tool-less turn can answer "does
	// object X exist" instead of inferring the model from a document.
	require.Contains(t, note, "1 published objects")

	// An @mentioned domain narrows the snapshot instead of being ignored.
	scoped := publishedCatalogPrompt(ctx, servicePublishedTenant, "已发布对象", []string{object.DomainID})
	require.Contains(t, scoped, "业务域")

	// A domain the caller did not mention and cannot see is never widened into
	// the answer; the note states that nothing is in scope instead.
	missing := publishedCatalogPrompt(ctx, servicePublishedTenant, "已发布对象", []string{"missing"})
	require.Contains(t, missing, "none are in scope")
}

// A document question must not pay for a publication snapshot, but it must still
// forbid answering ontology questions from retrieved text: the reported F1 case
// invented an object and its attributes from a knowledge-base document.
func TestPublishedCatalogPromptGuardsDocumentTurns(t *testing.T) {
	eng, ctx, _ := servicePublishedFixture(t)
	servicePublish(t, eng, ctx)

	note := publishedCatalogPrompt(ctx, servicePublishedTenant, "报销流程是什么", nil)
	require.NotContains(t, note, "published business domains visible", "a document turn must not load the catalog")
	require.Contains(t, note, "quick-answer")
	require.Contains(t, note, "NOT evidence about the ontology model")
	require.Contains(t, note, "agent with that business domain bound")

	// The same guard applies when nothing is in scope.
	require.NotEmpty(t, publishedCatalogPrompt(ctx, servicePublishedTenant, "已发布对象", []string{"missing"}))
}

func TestKgCatalogQuestionRecognizesLocales(t *testing.T) {
	for _, q := range []string{
		"当前已发布业务域有哪些",
		"目前有哪些已發佈業務域",
		"which business domains are published",
		"公開済みのオントロジーを教えて",
		"게시된 비즈니스 도메인",
		"опубликованные онтологии",
		"请调用 kg_catalog",
		// A named domain plus a structure noun is an ontology question even
		// without an ontology keyword; this is the reported F1 wording.
		"供应链域里有没有发票这个对象？没有就明确说不存在，不要编造",
		"销售域有哪些属性",
	} {
		require.True(t, kgCatalogQuestion(q), q)
	}
	for _, q := range []string{
		"报销流程是什么",
		"how do I reset my password",
		"帮我写一封邮件",
	} {
		require.False(t, kgCatalogQuestion(q), q)
	}
}
