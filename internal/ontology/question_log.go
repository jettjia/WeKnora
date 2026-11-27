// 提问遥测回流(进化#2):本体工具调用的问题原文/意图/结果落 ontology_question_log,
// 只追加;月度从这里长新 CQ、词表条目与"无知声明"。写入是尽力而为(best-effort)——
// 遥测失败绝不影响业务查询路径;回收按空间隔离。
package ontology

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/logger"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// QuestionLogEntry 是一次可记录的本体工具调用语义。
type QuestionLogEntry struct {
	Tool        string
	Question    string // 用户原问(模型改写前);回收语料的真源
	SearchTerm  string // 工具入参的搜索词(kg_search 等):模型如何翻译原问
	Kind        string
	ObjectID    string
	MetricIDs   []string
	AttributeID []string
	DomainIDs   []string
	OK          bool
	ErrorCode   string
	Rows        int
	DurationMs  int64
}

const questionLogMaxText = 4096

// RecordQuestionLog writes one telemetry row. Best-effort: any error is
// logged and swallowed — the governed query path must never fail because
// its own telemetry did.
func (e *Engine) RecordQuestionLog(ctx context.Context, tenantID uint64, userID, sessionID, modelVersionID string, entry QuestionLogEntry) {
	if e == nil {
		return
	}
	if e.telemetrySink != nil { // 测试桩:无仓库直转。
		e.telemetrySink(entry)
		return
	}
	if e.repo == nil || e.repo.db == nil {
		return
	}
	q := truncateText(entry.Question, questionLogMaxText)
	row := QuestionLog{
		ID:             newID(),
		TenantID:       tenantID,
		UserID:         userID,
		SessionID:      sessionID,
		Tool:           entry.Tool,
		QuestionText:   q,
		SearchTerm:     truncateText(entry.SearchTerm, questionLogMaxText),
		Kind:           entry.Kind,
		ObjectID:       entry.ObjectID,
		MetricIDs:      marshalIDList(entry.MetricIDs),
		AttributeIDs:   marshalIDList(entry.AttributeID),
		DomainIDs:      marshalIDList(entry.DomainIDs),
		ModelVersionID: modelVersionID,
		OK:             entry.OK,
		ErrorCode:      entry.ErrorCode,
		RowsReturned:   entry.Rows,
		DurationMs:     entry.DurationMs,
		CreatedAt:      time.Now(),
	}
	if err := e.repo.db.WithContext(ctx).Create(&row).Error; err != nil {
		// 遥测是副产物:失败只留日志,不向上冒泡。
		logger.Warnf(ctx, "[question-log] write failed (tool=%s tenant=%d): %v", entry.Tool, tenantID, err)
	}
}

// QuestionLogSummary aggregates a tenant's telemetry for the monthly
// harvest. It keeps top raw questions, top search terms, hit objects,
// refusal codes and rule-derived suggestions. Suggestions are advisory
// only: the caller must review and apply them through the normal draft /
// review / publish flow.
type QuestionLogSummary struct {
	TotalCalls     int64                   `json:"totalCalls"`
	TopQuestions   []qLogFrequency         `json:"topQuestions"`
	TopSearchTerms []qLogFrequency         `json:"topSearchTerms"`
	TopObjects     []qLogFrequency         `json:"topObjects"`
	Refusals       []qLogFrequency         `json:"refusals"`
	Suggestions    []QuestionLogSuggestion `json:"suggestions"`
	Since          time.Time               `json:"since"`
}

// QuestionLogSuggestion is a lightweight, rule-derived harvest recommendation.
type QuestionLogSuggestion struct {
	ID         string     `json:"id,omitempty"`
	Type       string     `json:"type"`
	Question   string     `json:"question,omitempty"`
	SearchTerm string     `json:"searchTerm,omitempty"`
	ObjectID   string     `json:"objectId,omitempty"`
	DomainIDs  []string   `json:"domainIds,omitempty"`
	ErrorCode  string     `json:"errorCode,omitempty"`
	Count      int64      `json:"count"`
	Reason     string     `json:"reason"`
	Action     string     `json:"action"`
	Status     string     `json:"status,omitempty"`
	Note       string     `json:"note,omitempty"`
	HandledAt  *time.Time `json:"handledAt,omitempty"`
	HandledBy  string     `json:"handledBy,omitempty"`
}

type qLogFrequency struct {
	Value string `json:"value"`
	Count int    `json:"count"`
}

// SummarizeQuestionLog returns the harvest view for one tenant since the
// given time (coarse GROUP BY in SQL; no cross-tenant access).
func (e *Engine) SummarizeQuestionLog(ctx context.Context, tenantID uint64, since time.Time) (*QuestionLogSummary, error) {
	if e == nil || e.repo == nil || e.repo.db == nil {
		return nil, invalidInput("本体引擎不可用")
	}
	db := e.repo.db.WithContext(ctx)
	out := &QuestionLogSummary{Since: since}
	if err := db.Model(&QuestionLog{}).
		Where("tenant_id = ? AND created_at >= ?", tenantID, since).
		Count(&out.TotalCalls).Error; err != nil {
		return nil, err
	}
	// GROUP BY 两方言的坑位正好相反:Postgres 不认别名(GORM 加引号变物理列),
	// SQLite 不认位置序号(1 被当常量,整表并成一组且静默)。两处都实测踩过。
	// 唯一双合法的是原始表达式本身,不带引号传入。
	out.TopQuestions = groupQuestionLog(db, tenantID, since,
		"tool IN ('kg_search','kg_enhance_rag') AND length(question) > 0", "substr(question,1,64)", 20)
	out.TopSearchTerms = groupQuestionLog(db, tenantID, since,
		"length(search_term) > 0", "substr(search_term,1,64)", 20)
	out.TopObjects = groupQuestionLog(db, tenantID, since,
		"object_id <> ''", "object_id", 20)
	out.Refusals = groupQuestionLog(db, tenantID, since,
		"error_code <> ''", "error_code", 20, gormWhere{clause: "ok = ?", args: []any{false}})
	suggestions := harvestSuggestions(ctx, db, tenantID, since)
	if err := e.persistHarvestSuggestions(ctx, tenantID, suggestions); err != nil {
		return nil, err
	}
	if err := e.attachHarvestSuggestionState(ctx, tenantID, suggestions); err != nil {
		return nil, err
	}
	out.Suggestions = suggestions
	return out, nil
}

type gormWhere struct {
	clause string
	args   []any
}

func groupQuestionLog(db *gorm.DB, tenantID uint64, since time.Time, condition, valueExpr string, limit int, extra ...gormWhere) []qLogFrequency {
	var rows []qLogFrequency
	query := db.Model(&QuestionLog{}).
		Select(valueExpr+" AS value, COUNT(*) AS count").
		Where("tenant_id = ? AND created_at >= ? AND "+condition, tenantID, since)
	for _, w := range extra {
		query = query.Where(w.clause, w.args...)
	}
	// GROUP BY 的坑位两方言正好相反:别名在 Postgres 被 GORM 引号成物理列;
	// 位置序号 "1" 在 SQLite 是常量。DB.Group(string) 两条路都会中招,
	// 只能组 clause.GroupBy 携带 Raw 列(原文拼接),两个方言都按表达式分组。
	query = query.Clauses(clause.GroupBy{Columns: []clause.Column{{Name: valueExpr, Raw: true}}}).
		Order("count DESC").Limit(limit).Scan(&rows)
	return rows
}

func truncateText(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max]
}

func marshalIDList(ids []string) string {
	if len(ids) == 0 {
		return "[]"
	}
	raw, err := json.Marshal(ids)
	if err != nil {
		return "[]"
	}
	return string(raw)
}

// NewTelemetryStub builds an Engine whose RecordQuestionLog forwards to the
// callback — test-only seam for the tool layer; no DB involved.
func NewTelemetryStub(sink func(entry QuestionLogEntry)) *Engine {
	e := &Engine{repo: nil}
	e.telemetrySink = sink
	return e
}

// harvestSuggestions selects a bounded sample of recent telemetry and derives
// advisory categories from it. It is intentionally conservative: no suggestion
// mutates ontology elements, vocabulary entries or prompts directly.
func parseDomainIDs(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var ids []string
	if err := json.Unmarshal([]byte(raw), &ids); err != nil {
		return nil
	}
	return ids
}

func harvestSuggestions(ctx context.Context, db *gorm.DB, tenantID uint64, since time.Time) []QuestionLogSuggestion {
	var rows []QuestionLog
	if err := db.WithContext(ctx).
		Where("tenant_id = ? AND created_at >= ?", tenantID, since).
		Order("created_at DESC").
		Limit(100).
		Find(&rows).Error; err != nil {
		return []QuestionLogSuggestion{}
	}

	type key struct {
		suggestionType string
		question       string
		searchTerm     string
		objectID       string
		errorCode      string
		domainJSON     string
	}
	type bucket struct {
		count int64
	}
	out := map[key]*bucket{}
	for _, row := range rows {
		q := strings.TrimSpace(row.QuestionText)
		term := strings.TrimSpace(row.SearchTerm)
		typ := ""
		switch {
		case q != "" && term != "" && !strings.Contains(strings.ToLower(q), strings.ToLower(term)) && !strings.Contains(strings.ToLower(term), strings.ToLower(q)):
			typ = "semantic_mismatch"
		case row.ErrorCode != "":
			typ = "refusal"
		case q != "" && term == "" && (row.Tool == "kg_search" || row.Tool == "kg_enhance_rag"):
			typ = "missing_search_term"
		case q != "" && row.ObjectID == "":
			typ = "coverage_gap"
		case row.RowsReturned == 0:
			typ = "empty_result"
		default:
			continue
		}
		k := key{suggestionType: typ, question: q, searchTerm: term, objectID: row.ObjectID, errorCode: row.ErrorCode, domainJSON: row.DomainIDs}
		if _, ok := out[k]; !ok {
			out[k] = &bucket{}
		}
		out[k].count++
	}

	suggestions := make([]QuestionLogSuggestion, 0, len(out))
	for k, v := range out {
		reason, action := suggestionReasonAction(k.suggestionType)
		suggestions = append(suggestions, QuestionLogSuggestion{
			Type:       k.suggestionType,
			Question:   k.question,
			SearchTerm: k.searchTerm,
			ObjectID:   k.objectID,
			DomainIDs:  parseDomainIDs(k.domainJSON),
			ErrorCode:  k.errorCode,
			Count:      v.count,
			Reason:     reason,
			Action:     action,
		})
	}
	sort.Slice(suggestions, func(i, j int) bool {
		if suggestions[i].Count != suggestions[j].Count {
			return suggestions[i].Count > suggestions[j].Count
		}
		return suggestions[i].Type < suggestions[j].Type
	})
	if len(suggestions) > 20 {
		suggestions = suggestions[:20]
	}
	return suggestions
}

func suggestionReasonAction(suggestionType string) (reason, action string) {
	switch suggestionType {
	case "semantic_mismatch":
		return "user question and model search term diverge", "review_tool_prompt_or_aliases"
	case "missing_search_term":
		return "question exists but model passed an empty search term", "review_tool_prompt"
	case "coverage_gap":
		return "question did not bind to a declared object", "add_cq_alias_or_object"
	case "refusal":
		return "call was rejected with a machine-readable code", "review_refusal_message"
	case "empty_result":
		return "call succeeded but returned no rows", "check_alias_scope_or_data"
	}
	return "unknown", "manual_review"
}
