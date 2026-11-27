package ontology

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// 提问遥测(进化#2)引擎侧契约:
//   1. RecordQuestionLog best-effort 落行,超长截断,不报错;
//   2. SummarizeQuestionLog 按空间隔离聚合(SQLite 方言;Postgres 由迁移+手工
//      SQL 验证,GROUP BY 位置序号两种方言都合法);
//   3. DeleteExpiredQuestionLogs 只清过期行。

func TestQuestionLogRecordAndSummarize(t *testing.T) {
	eng, _ := newTestEngine(t)
	ctx := context.Background()

	eng.RecordQuestionLog(ctx, 10001, "u1", "s1", "v1", QuestionLogEntry{
		Tool: "kg_search", Question: "华东上月订单金额合计是多少", SearchTerm: "订单金额 销售订单",
		DomainIDs: []string{"domain-sale"}, OK: true, Rows: 20, DurationMs: 120,
	})
	eng.RecordQuestionLog(ctx, 10001, "u1", "s1", "v1", QuestionLogEntry{
		Tool: "kg_query", Question: "华东上月订单金额合计是多少", Kind: "aggregate",
		ObjectID: "obj-sale", MetricIDs: []string{"m1"}, OK: true, Rows: 1, DurationMs: 3400,
	})
	eng.RecordQuestionLog(ctx, 10001, "u2", "s2", "v1", QuestionLogEntry{
		Tool: "kg_query", Question: "帮我查芝加哥空间的数据", Kind: "aggregate",
		ObjectID: "obj-sale", OK: false, ErrorCode: "object_not_readable", DurationMs: 800,
	})
	// 别的空间:必须不出现在 10001 的回收视图里。
	eng.RecordQuestionLog(ctx, 10002, "u3", "s3", "v2", QuestionLogEntry{
		Tool: "kg_search", Question: "芝加哥在产数量", OK: true, Rows: 5,
	})
	// 进化#3建议规则:
	//   coverage_gap: 原问/搜索词一致,但未命中已声明对象;
	//   empty_result: 原问/搜索词一致且对象存在,但成功后返回0行。
	eng.RecordQuestionLog(ctx, 10001, "u4", "s4", "v1", QuestionLogEntry{
		Tool: "kg_search", Question: "查所有客户和产品", SearchTerm: "客户和产品", OK: true, Rows: 3,
	})
	eng.RecordQuestionLog(ctx, 10001, "u5", "s5", "v1", QuestionLogEntry{
		Tool: "kg_query", Question: "查批准的合同", SearchTerm: "批准的合同",
		ObjectID: "obj-contract", OK: true, Rows: 0,
	})
	// 超长原问:截断不报错。
	long := make([]byte, questionLogMaxText+500)
	for i := range long {
		long[i] = 'q'
	}
	eng.RecordQuestionLog(ctx, 10001, "u9", "s9", "v1", QuestionLogEntry{
		Tool: "kg_search", Question: string(long), OK: true,
	})

	sum, err := eng.SummarizeQuestionLog(ctx, 10001, time.Now().Add(-24*time.Hour))
	require.NoError(t, err)
	require.EqualValues(t, 6, sum.TotalCalls)

	require.NotEmpty(t, sum.TopQuestions)
	questionValues := make([]string, 0, len(sum.TopQuestions))
	for _, q := range sum.TopQuestions {
		questionValues = append(questionValues, q.Value)
	}
	require.Contains(t, questionValues, "华东上月订单金额合计是多少")
	require.Contains(t, questionValues, "查所有客户和产品")

	require.NotEmpty(t, sum.TopObjects)
	require.Equal(t, "obj-sale", sum.TopObjects[0].Value)
	require.EqualValues(t, 2, sum.TopObjects[0].Count)

	require.NotEmpty(t, sum.TopSearchTerms)
	searchTermValues := make([]string, 0, len(sum.TopSearchTerms))
	for _, term := range sum.TopSearchTerms {
		searchTermValues = append(searchTermValues, term.Value)
	}
	require.Contains(t, searchTermValues, "订单金额 销售订单")
	require.NotEmpty(t, sum.Suggestions)
	semID := suggestionOf(sum.Suggestions, "semantic_mismatch", "华东上月订单金额合计是多少").ID
	require.NotEmpty(t, semID)
	require.Equal(t, "pending", suggestionOf(sum.Suggestions, "semantic_mismatch", "华东上月订单金额合计是多少").Status)
	require.Contains(t, suggestionOf(sum.Suggestions, "semantic_mismatch", "华东上月订单金额合计是多少").DomainIDs, "domain-sale")
	require.NoError(t, eng.UpdateHarvestSuggestion(ctx, 10001, "u1", semID, "accepted", "登记 CQ"))
	sum2, err := eng.SummarizeQuestionLog(ctx, 10001, time.Now().Add(-24*time.Hour))
	require.NoError(t, err)
	require.Equal(t, semID, suggestionOf(sum2.Suggestions, "semantic_mismatch", "华东上月订单金额合计是多少").ID)
	require.Equal(t, "accepted", suggestionOf(sum2.Suggestions, "semantic_mismatch", "华东上月订单金额合计是多少").Status)
	require.NotEmpty(t, suggestionOf(sum2.Suggestions, "semantic_mismatch", "华东上月订单金额合计是多少").HandledBy)
	require.True(t, hasSuggestion(sum.Suggestions, "missing_search_term", truncateText(string(long), questionLogMaxText)))
	require.True(t, hasSuggestion(sum.Suggestions, "refusal", "帮我查芝加哥空间的数据"))
	require.True(t, hasSuggestion(sum.Suggestions, "coverage_gap", "查所有客户和产品"))
	require.True(t, hasSuggestion(sum.Suggestions, "empty_result", "查批准的合同"))

	require.NotEmpty(t, sum.Refusals)
	require.Equal(t, "object_not_readable", sum.Refusals[0].Value)
	require.EqualValues(t, 1, sum.Refusals[0].Count)

	// 空间隔离:10002 的原问不进 10001 的 top。
	for _, q := range sum.TopQuestions {
		require.NotContains(t, q.Value, "芝加哥在产数量")
	}
}

func hasSuggestion(suggestions []QuestionLogSuggestion, typ, question string) bool {
	for _, s := range suggestions {
		if s.Type == typ && s.Question == question {
			return true
		}
	}
	return false
}

func suggestionOf(suggestions []QuestionLogSuggestion, typ, question string) QuestionLogSuggestion {
	for _, s := range suggestions {
		if s.Type == typ && s.Question == question {
			return s
		}
	}
	return QuestionLogSuggestion{}
}

func TestQuestionLogRetentionSweep(t *testing.T) {
	eng, repo := newTestEngine(t)
	ctx := context.Background()
	eng.RecordQuestionLog(ctx, 10001, "u1", "s1", "v1", QuestionLogEntry{Tool: "kg_search", Question: "旧问题", OK: true})
	// 直接把行改成 400 天前,再扫 180 天 TTL。
	require.NoError(t, repo.db.Exec("UPDATE ontology_question_log SET created_at = ?", time.Now().AddDate(0, 0, -400)).Error)

	n, err := repo.DeleteExpiredQuestionLogs(ctx, time.Now().Add(-180*24*time.Hour))
	require.NoError(t, err)
	require.EqualValues(t, 1, n)

	sum, err := eng.SummarizeQuestionLog(ctx, 10001, time.Now().Add(-24*time.Hour))
	require.NoError(t, err)
	require.EqualValues(t, 0, sum.TotalCalls)
}
func TestHarvestSuggestionTypeUsesPhysicalColumnName(t *testing.T) {
	found := false
	for i := 0; i < 20; i++ {
		f := reflect.TypeOf(HarvestSuggestion{}).Field(i)
		if f.Name != "Type" {
			continue
		}
		found = strings.Contains(f.Tag.Get("gorm"), "column:suggestion_type")
		break
	}
	require.True(t, found, "HarvestSuggestion.Type must map to suggestion_type, not type")
}

func TestParseDomainIDs(t *testing.T) {
	require.Nil(t, parseDomainIDs(""))
	require.Equal(t, []string{"domain-sale"}, parseDomainIDs(`["domain-sale"]`))
	require.Nil(t, parseDomainIDs(`invalid-json`))
}
func TestHarvestSuggestionFingerprintAndJSON(t *testing.T) {
	s := QuestionLogSuggestion{Type: "semantic_mismatch", Question: "q", SearchTerm: "st", DomainIDs: []string{"d2", "d1"}}
	fp := harvestSuggestionFingerprint(s)
	require.NotEmpty(t, fp)
	require.Equal(t, fp, harvestSuggestionFingerprint(s))

	ids := []string{"d2", "d1"}
	require.JSONEq(t, `["d1","d2"]`, mustJSONList(ids))
}
