// 提问遥测回流(进化#2):本体工具调用的问题原文/意图/结果落 ontology_question_log,
// 只追加;月度从这里长新 CQ、词表条目与"无知声明"。写入是尽力而为(best-effort)——
// 遥测失败绝不影响业务查询路径;回收按空间隔离。
package ontology

import (
	"context"
	"encoding/json"
	"time"

	"github.com/Tencent/WeKnora/internal/logger"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// QuestionLogEntry 是一次可记录的本体工具调用语义。
type QuestionLogEntry struct {
	Tool      string
	Question  string // 用户原问(模型改写前);回收语料的真源
	SearchTerm string // 工具入参的搜索词(kg_search 等):模型如何翻译原问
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

// QuestionLogSummary aggregates a tenant's question telemetry for the
// monthly harvest: top raw questions, hit objects, refusal codes.
type QuestionLogSummary struct {
	TotalCalls   int64           `json:"totalCalls"`
	TopQuestions []qLogFrequency `json:"topQuestions"`
	TopObjects   []qLogFrequency `json:"topObjects"`
	Refusals     []qLogFrequency `json:"refusals"`
	Since        time.Time       `json:"since"`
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
	out.TopObjects = groupQuestionLog(db, tenantID, since,
		"object_id <> ''", "object_id", 20)
	out.Refusals = groupQuestionLog(db, tenantID, since,
		"error_code <> ''", "error_code", 20, gormWhere{clause: "ok = ?", args: []any{false}})
	return out, nil
}

type gormWhere struct {
	clause string
	args   []any
}

func groupQuestionLog(db *gorm.DB, tenantID uint64, since time.Time, condition, valueExpr string, limit int, extra ...gormWhere) []qLogFrequency {
	var rows []qLogFrequency
	query := db.Model(&QuestionLog{}).
		Select(valueExpr + " AS value, COUNT(*) AS count").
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
