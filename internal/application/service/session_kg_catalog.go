package service

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/Tencent/WeKnora/internal/ontology"
)

// kgCatalogQuestion reports whether a knowledge-base turn is asking about the
// published ontology. The check gates an optional catalog snapshot: loading a
// publication decodes its whole snapshot, so it must not run on every document
// question. A missed match only loses the snapshot; the capability note below
// still keeps the model from pretending to call a tool.
func kgCatalogQuestion(query string) bool {
	q := strings.ToLower(query)
	// Domain-scoped questions are ontology questions even when they name no
	// ontology term: "供应链域里有没有发票这个对象" was answered by inventing the
	// object from knowledge-base documents, because only "业务域" matched here.
	// A named business domain plus a structure noun is enough.
	domainNoun := strings.Contains(q, "域") || strings.Contains(q, "domain")
	for _, keyword := range []string{
		"业务域", "業務域", "本体", "本體", "已发布", "已發佈", "ontology",
		"business domain", "kg_catalog", "kg_search", "published domain", "published object",
		"domain count", "object count",
		"業務ドメイン", "オントロジー", "公開済み",
		"비즈니스 도메인", "온톨로지", "게시된",
		"бизнес-домен", "онтолог", "опубликован",
	} {
		if strings.Contains(q, keyword) {
			return true
		}
	}
	for _, keyword := range []string{
		"这个对象", "該物件", "该对象", "对象名", "對象名", "有哪些对象", "对象有",
		"属性", "字段", "关系", "度量", "指标",
		"object", "attribute", "relation", "metric",
		"オブジェクト", "属性", "関係",
		"객체", "속성", "관계",
		"объект", "атрибут", "связ",
	} {
		if strings.Contains(q, keyword) && (domainNoun || strings.Contains(q, "已发布") || strings.Contains(q, "published")) {
			return true
		}
	}
	return false
}

const noToolQuickAnswerNote = `Runtime capability note: this turn runs the quick-answer (knowledge-base RAG) pipeline and has NO tool calling. Never emit a tool call, tool-call JSON, or a claim that you called a tool.`

const noPublishedOntologyNote = `Runtime capability note: this turn runs the quick-answer (knowledge-base RAG) pipeline and has NO tool calling. The workspace has no published business ontology version yet. If the user asks for published business domains or objects, say none are published; do not emit a tool call and do not infer publication state from graph_database_engine, Neo4j or any system setting.`

const noVisibleOntologyNote = `Runtime capability note: this turn runs the quick-answer (knowledge-base RAG) pipeline and has NO tool calling. No published business domain is in scope for this turn: an explicitly mentioned domain is unknown or not granted, or this account has no domain grant. If the user asks for published business domains, say none are in scope; do not emit a tool call and do not report a published-domain count.`

// quickAnswerOntologyDiscipline is appended to every quick-answer turn, including
// the ones with no catalog. Knowledge-base documents describe the business, so a
// model asked "does object X exist in domain Y" happily answered from a document
// and invented the object's attributes. Retrieval is not evidence about the
// published model, and this pipeline cannot check the model.
const quickAnswerOntologyDiscipline = `Runtime capability note: this turn cannot read the published business ontology (the quick-answer pipeline has no tools). Retrieved documents describe the business but are NOT evidence about the ontology model: never state that a business object, attribute or relation exists, or does not exist, in a business domain based on documents, and never list a domain's objects or attributes from them. If the question asks about the published ontology, say the published model can only be read in an agent with that business domain bound (智能体 → 能力 → 业务建模).`

// publishedCatalogPrompt returns the runtime note appended to the quick-answer
// system prompt when the question is about the published ontology. Quick-answer
// has no tool loop, so without this the model invented a kg_catalog call as
// text or answered "0 domains" from unrelated system settings. The snapshot is
// filtered by the caller's domain grants and carries metadata only.
func publishedCatalogPrompt(ctx context.Context, tenantID uint64, query string, domains []string) string {
	if tenantID == 0 {
		return ""
	}
	if !kgCatalogQuestion(query) {
		// Not an ontology question: keep the turn cheap, but still forbid
		// answering model questions from retrieval.
		return quickAnswerOntologyDiscipline
	}
	engine := ontology.Default()
	if engine == nil {
		return quickAnswerOntologyDiscipline
	}
	catalog, err := engine.PublishedCatalogForCaller(ctx, tenantID, domains, 50)
	if err != nil {
		switch {
		case errors.Is(err, ontology.ErrNotFound):
			return noPublishedOntologyNote
		case errors.Is(err, ontology.ErrForbidden):
			return noVisibleOntologyNote
		default:
			// An engine failure is not evidence about publication; stay silent
			// rather than telling the model something untrue.
			return quickAnswerOntologyDiscipline
		}
	}
	if catalog == nil || len(catalog.Domains) == 0 {
		return noVisibleOntologyNote
	}

	var b strings.Builder
	b.WriteString(noToolQuickAnswerNote)
	b.WriteString("\nThe workspace's published business ontology is listed below; it is metadata only (names and published object names) and is filtered to the domains the signed-in user may view. This list IS the published model: an object not named under a domain is not published in that domain, so do not describe it as existing and do not invent its attributes. Draft objects are not in a publication and are therefore absent here. For business data rows or actions, say the user needs an agent with that business domain bound (智能体 → 能力 → 业务建模).\n")
	scoped := catalog.ScopedTo != nil && catalog.ScopedTo.PublishedDomains > catalog.ScopedTo.VisibleDomains
	if scoped {
		fmt.Fprintf(&b, "Published business domains in scope for this turn: %d of %d in the publication (the rest are outside the mentioned domain or not granted).\n", catalog.Total, catalog.ScopedTo.PublishedDomains)
	} else {
		fmt.Fprintf(&b, "Published business domains visible to this user: %d\n", catalog.Total)
	}
	for _, d := range catalog.Domains {
		if len(d.Objects) == 0 {
			fmt.Fprintf(&b, "- %s: 0 published objects\n", d.Name)
			continue
		}
		fmt.Fprintf(&b, "- %s (%d published objects): %s\n", d.Name, d.ObjectCount, strings.Join(d.Objects, "、"))
	}
	if scoped {
		b.WriteString("Do not describe the in-scope subset as the whole workspace.\n")
	}
	return strings.TrimSpace(b.String())
}
