package agent

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func knowledgeRefSteps() []types.AgentStep {
	return []types.AgentStep{{ToolCalls: []types.ToolCall{
		{Name: "search_knowledge", Result: &types.ToolResult{Success: true, Data: map[string]interface{}{
			"display_type": "search_results",
			"results": []map[string]interface{}{
				{
					"chunk_id": "c1", "chunk_index": 2, "knowledge_id": "k1", "knowledge_base_id": "kb1",
					"knowledge_title": "销售口径", "content": "金额含税", "score": 0.9, "chunk_type": "text",
					"images": []map[string]string{{"url": "local://img/a.png", "caption": "图"}},
				},
				{"faq_id": "f1", "index": 1, "knowledge_id": "k2", "faq_standard_question": "怎么退款"},
			},
		}}},
		// A failed retrieval contributes nothing.
		{Name: "search_knowledge", Result: &types.ToolResult{Success: false, Data: map[string]interface{}{
			"results": []map[string]interface{}{{"chunk_id": "bad"}},
		}}},
		// Non-retrieval tools contribute nothing even with chunk-shaped rows.
		{Name: "database_query", Result: &types.ToolResult{Success: true, Data: map[string]interface{}{
			"rows": []map[string]interface{}{{"chunk_id": "row"}},
		}}},
	}}, {ToolCalls: []types.ToolCall{
		{Name: "read_document", Result: &types.ToolResult{Success: true, Data: map[string]interface{}{
			"display_type":      "knowledge_chunks_list",
			"knowledge_base_id": "kb1",
			"knowledge_title":   "销售口径",
			"chunks": []map[string]interface{}{
				{"chunk_id": "c1", "knowledge_id": "k1", "content": "dup"},
				{"chunk_id": "c3", "knowledge_id": "k1", "chunk_index": 3, "content": "退货不计"},
			},
		}}},
		{Name: "web_fetch", Result: &types.ToolResult{Success: true, Data: map[string]interface{}{
			"results": []map[string]interface{}{
				{"url": "https://a.example/x", "status": "success", "raw_content": "page"},
				{"url": "https://a.example/y", "status": "failed"},
			},
		}}},
		{Name: "web_search", Result: &types.ToolResult{Success: true, Data: map[string]interface{}{
			"results": []map[string]interface{}{
				{"url": "https://a.example/x", "title": "X", "snippet": "dup url"},
				{"url": "https://b.example", "title": "B", "snippet": "s"},
			},
		}}},
	}}}
}

func TestCollectTurnKnowledgeRefsFromRetrievalTools(t *testing.T) {
	refs := collectTurnKnowledgeRefs(nil, knowledgeRefSteps())

	ids := make([]string, 0, len(refs))
	for _, ref := range refs {
		ids = append(ids, ref.ID)
	}
	require.Equal(t, []string{"c1", "f1", "c3", "https://a.example/x", "https://b.example"}, ids)

	c1 := refs[0]
	require.Equal(t, "k1", c1.KnowledgeID)
	require.Equal(t, "kb1", c1.KnowledgeBaseID)
	require.Equal(t, "销售口径", c1.KnowledgeTitle)
	require.Equal(t, 2, c1.ChunkIndex)
	require.Equal(t, "金额含税", c1.Content, "first occurrence wins on duplicate chunk IDs")
	require.Contains(t, c1.ImageInfo, "local://img/a.png", "image references stay authorizable")

	require.Equal(t, string(types.ChunkTypeFAQ), refs[1].ChunkType)
	require.Equal(t, "怎么退款", refs[1].KnowledgeTitle)
	require.Equal(t, 1, refs[1].ChunkIndex)

	c3 := refs[2]
	require.Equal(t, "kb1", c3.KnowledgeBaseID, "read_document rows inherit the document's KB")
	require.Equal(t, "销售口径", c3.KnowledgeTitle)

	web := refs[3]
	require.Equal(t, string(types.ChunkTypeWebSearch), web.ChunkType)
	require.Equal(t, "https://a.example/x", web.Metadata["url"])
	require.Equal(t, "page", web.Content)
}

func TestCollectTurnKnowledgeRefsKeepsExistingAndAcceptsSnapshotJSON(t *testing.T) {
	existing := []*types.SearchResult{{ID: "c1", Content: "from snapshot"}}

	// A run snapshot round-trips tool data through JSON: rows become
	// []interface{} of map[string]interface{} and numbers float64.
	raw, err := json.Marshal(knowledgeRefSteps())
	require.NoError(t, err)
	var restored []types.AgentStep
	require.NoError(t, json.Unmarshal(raw, &restored))

	refs := collectTurnKnowledgeRefs(existing, restored)
	require.Len(t, refs, 5)
	require.Equal(t, "from snapshot", refs[0].Content)
	require.Equal(t, 3, refs[2].ChunkIndex)
}

func TestCollectTurnKnowledgeRefsIsBounded(t *testing.T) {
	rows := make([]map[string]interface{}, 0, maxTurnKnowledgeRefs+20)
	for i := 0; i < maxTurnKnowledgeRefs+20; i++ {
		rows = append(rows, map[string]interface{}{"chunk_id": "c" + string(rune('A'+i%26)) + string(rune('a'+i/26))})
	}
	steps := []types.AgentStep{{ToolCalls: []types.ToolCall{{
		Name:   "search_knowledge",
		Result: &types.ToolResult{Success: true, Data: map[string]interface{}{"results": rows}},
	}}}}
	require.Len(t, collectTurnKnowledgeRefs(nil, steps), maxTurnKnowledgeRefs)
}

// BA-01: the completion event (persisted as knowledge_references by the
// stream handler, IM and MCP) must carry the turn's retrieval sources.
func TestCompletionEventCarriesRetrievedKnowledgeRefs(t *testing.T) {
	engine := newTestEngine(t, &mockChat{})
	var got event.AgentCompleteData
	engine.eventBus.On(event.EventAgentComplete, func(_ context.Context, evt event.Event) error {
		got, _ = evt.Data.(event.AgentCompleteData)
		return nil
	})
	state := &types.AgentState{RoundSteps: knowledgeRefSteps()}
	engine.emitCompletionEvent(context.Background(), state, "session", "message", time.Now())

	require.Len(t, got.KnowledgeRefs, 5)
	first, ok := got.KnowledgeRefs[0].(*types.SearchResult)
	require.True(t, ok)
	require.Equal(t, "c1", first.ID)
	require.Len(t, state.KnowledgeRefs, 5, "state keeps the aggregate for snapshots")
}
