package agent

import (
	"encoding/json"
	"fmt"
	"strings"

	agenttools "github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/types"
)

// maxTurnKnowledgeRefs bounds the aggregate persisted on the message. Tool
// steps keep their own full results; this list is source metadata for export,
// MCP and collaboration summaries.
const maxTurnKnowledgeRefs = 100

// collectTurnKnowledgeRefs derives the turn's structured references from the
// successful retrieval tool results in steps. Semantics: "retrieved and shown
// to the model", the same contract RAG answers use for knowledge_references;
// the cited subset stays in the answer's inline <kb>/<web> tags. Every source
// here came from a tool the caller was authorized to run in this turn, so no
// scope is widened. existing (e.g. restored from a run snapshot) keeps its
// order and wins on duplicates.
func collectTurnKnowledgeRefs(existing []*types.SearchResult, steps []types.AgentStep) []*types.SearchResult {
	refs := make([]*types.SearchResult, 0, len(existing))
	seen := make(map[string]struct{}, len(existing))
	add := func(ref *types.SearchResult) {
		if ref == nil || len(refs) >= maxTurnKnowledgeRefs {
			return
		}
		key := knowledgeRefKey(ref)
		if key == "" {
			return
		}
		if _, dup := seen[key]; dup {
			return
		}
		seen[key] = struct{}{}
		refs = append(refs, ref)
	}
	for _, ref := range existing {
		add(ref)
	}
	for _, step := range steps {
		for _, call := range step.ToolCalls {
			if call.Result == nil || !call.Result.Success || call.Result.Data == nil {
				continue
			}
			for _, ref := range knowledgeRefsFromToolResult(call.ExecutionName(), call.Result.Data) {
				add(ref)
			}
		}
	}
	return refs
}

func knowledgeRefKey(ref *types.SearchResult) string {
	if ref.ChunkType == string(types.ChunkTypeWebSearch) {
		if url := ref.Metadata["url"]; url != "" {
			return "web:" + url
		}
	}
	if ref.ID != "" {
		return "chunk:" + ref.ID
	}
	return ""
}

func knowledgeRefsFromToolResult(toolName string, data map[string]interface{}) []*types.SearchResult {
	switch toolName {
	case agenttools.ToolSearchKnowledge, agenttools.LegacyToolKnowledgeSearch, agenttools.ToolQueryKnowledgeGraph:
		return chunkRefsFromRows(refRows(data["results"]), "", "", types.MatchTypeEmbedding)
	case agenttools.ToolReadDocument, agenttools.LegacyToolListKnowledgeChunks, agenttools.LegacyToolWikiReadSourceDoc:
		return chunkRefsFromRows(
			refRows(data["chunks"]),
			refString(data, "knowledge_base_id"),
			refString(data, "knowledge_title"),
			types.MatchTypeNearByChunk,
		)
	case agenttools.ToolWebSearch:
		return webRefsFromRows(refRows(data["results"]), "snippet")
	case agenttools.ToolWebFetch:
		rows := refRows(data["results"])
		fetched := rows[:0]
		for _, row := range rows {
			if refString(row, "status") == "success" {
				fetched = append(fetched, row)
			}
		}
		return webRefsFromRows(fetched, "raw_content")
	}
	return nil
}

func chunkRefsFromRows(
	rows []map[string]interface{}, kbID, title string, matchType types.MatchType,
) []*types.SearchResult {
	out := make([]*types.SearchResult, 0, len(rows))
	for _, row := range rows {
		id := firstRefString(row, "chunk_id", "faq_id")
		if id == "" {
			continue
		}
		chunkIndex := refInt(row, "chunk_index")
		if chunkIndex == 0 {
			chunkIndex = refInt(row, "index")
		}
		ref := &types.SearchResult{
			ID:              id,
			Content:         refString(row, "content"),
			KnowledgeID:     refString(row, "knowledge_id"),
			KnowledgeBaseID: firstNonEmptyString(firstRefString(row, "knowledge_base_id", "knowledge_base"), kbID),
			KnowledgeTitle:  firstNonEmptyString(firstRefString(row, "faq_standard_question", "knowledge_title"), title),
			ChunkIndex:      chunkIndex,
			ChunkType:       refString(row, "chunk_type"),
			Score:           refFloat(row, "score"),
			MatchType:       matchType,
			ParentChunkID:   refString(row, "parent_chunk_id"),
			ImageInfo:       refImageInfo(row["images"]),
		}
		if ref.ChunkType == "" && refString(row, "faq_id") != "" {
			ref.ChunkType = string(types.ChunkTypeFAQ)
		}
		out = append(out, ref)
	}
	return out
}

func webRefsFromRows(rows []map[string]interface{}, contentKey string) []*types.SearchResult {
	out := make([]*types.SearchResult, 0, len(rows))
	for _, row := range rows {
		url := refString(row, "url")
		if url == "" {
			continue
		}
		title := firstNonEmptyString(refString(row, "title"), url)
		content := firstNonEmptyString(refString(row, contentKey), refString(row, "content"))
		out = append(out, &types.SearchResult{
			ID:              url,
			KnowledgeID:     url,
			Content:         content,
			KnowledgeTitle:  title,
			MatchType:       types.MatchTypeWebSearch,
			ChunkType:       string(types.ChunkTypeWebSearch),
			KnowledgeSource: "web_search",
			Metadata: map[string]string{
				"url":     url,
				"title":   title,
				"snippet": refString(row, "snippet"),
			},
		})
	}
	return out
}

// refRows accepts both in-memory tool data ([]map[string]interface{}) and the
// JSON-decoded shape restored from a run snapshot ([]interface{}).
func refRows(value interface{}) []map[string]interface{} {
	switch rows := value.(type) {
	case []map[string]interface{}:
		return rows
	case []interface{}:
		out := make([]map[string]interface{}, 0, len(rows))
		for _, item := range rows {
			if row, ok := item.(map[string]interface{}); ok {
				out = append(out, row)
			}
		}
		return out
	}
	return nil
}

func refString(row map[string]interface{}, key string) string {
	switch value := row[key].(type) {
	case string:
		return strings.TrimSpace(value)
	case fmt.Stringer:
		return strings.TrimSpace(value.String())
	}
	return ""
}

func firstRefString(row map[string]interface{}, keys ...string) string {
	for _, key := range keys {
		if value := refString(row, key); value != "" {
			return value
		}
	}
	return ""
}

func firstNonEmptyString(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

func refInt(row map[string]interface{}, key string) int {
	switch value := row[key].(type) {
	case int:
		return value
	case int64:
		return int(value)
	case float64:
		return int(value)
	case json.Number:
		n, _ := value.Int64()
		return int(n)
	}
	return 0
}

func refFloat(row map[string]interface{}, key string) float64 {
	switch value := row[key].(type) {
	case float64:
		return value
	case float32:
		return float64(value)
	case int:
		return float64(value)
	case json.Number:
		f, _ := value.Float64()
		return f
	}
	return 0
}

// refImageInfo restores the ImageInfo JSON shape from a tool row's image list
// so message-scoped image access keeps working for persisted references.
func refImageInfo(value interface{}) string {
	if value == nil {
		return ""
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return ""
	}
	var images []types.ImageInfo
	if json.Unmarshal(encoded, &images) != nil || len(images) == 0 {
		return ""
	}
	encoded, err = json.Marshal(images)
	if err != nil {
		return ""
	}
	return string(encoded)
}
