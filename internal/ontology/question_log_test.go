package ontology

import (
	"context"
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
		Tool: "kg_search", Question: "华东上月订单金额合计是多少", SearchTerm: "订单金额 销售订单", OK: true, Rows: 20, DurationMs: 120,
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
	require.EqualValues(t, 4, sum.TotalCalls)

	require.NotEmpty(t, sum.TopQuestions)
	require.Equal(t, "华东上月订单金额合计是多少", sum.TopQuestions[0].Value)
	require.GreaterOrEqual(t, sum.TopQuestions[0].Count, 1)

	require.NotEmpty(t, sum.TopObjects)
	require.Equal(t, "obj-sale", sum.TopObjects[0].Value)
	require.EqualValues(t, 2, sum.TopObjects[0].Count)

	require.NotEmpty(t, sum.Refusals)
	require.Equal(t, "object_not_readable", sum.Refusals[0].Value)
	require.EqualValues(t, 1, sum.Refusals[0].Count)

	// 空间隔离:10002 的原问不进 10001 的 top。
	for _, q := range sum.TopQuestions {
		require.NotContains(t, q.Value, "芝加哥在产数量")
	}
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
