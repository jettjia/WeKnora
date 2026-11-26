package tools

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/ontology"
	"github.com/Tencent/WeKnora/internal/types"
)

// 提问遥测(进化#2)的契约:
//   1. fail 路径落一行 OK=false 的拒绝记录,带 QueryProblem 的机器码;
//   2. 遥测状态在 per-call 的 kgPublishedTool 上:两个工具实例(模拟并行
//      调用各自 Tool() 新建)互不影响,谁也不能关掉谁的记录;
//   3. 遥测失败绝不向上冒泡(best-effort,业务路径零依赖);
//   4. telemetryIdentity 从 ctx 取 session/原问(ToolExecContext)与 user(auth ctx)。

func telemetryTool() *kgPublishedTool {
	return &kgPublishedTool{
		BaseTool: BaseTool{name: "kg_query"},
		run: &KgPublishedTools{
			tenantID: 7,
			selection: types.AgentPublishedModel{
				State: types.AgentPublishedReady, VersionID: "v1", VersionName: "V1",
			},
		},
	}
}

func TestKgPublishedFailTelemetryGuardWithoutEngine(t *testing.T) {
	t0 := telemetryTool()
	// engine == nil:不 panic、不写库,fail 契约原样。
	res, err := t0.failWith(context.Background(), errors.New("dial tcp: connection refused"))
	require.NoError(t, err)
	require.False(t, res.Success)
}

func TestKgPublishedTelemetryPerCallStateIsolated(t *testing.T) {
	// 同一 run 下两个工具实例 = 并行调用各自拿到的对象。
	// 第一个实例已记遥测(成功出口置位),第二个实例的失败出口不受影响。
	first := telemetryTool()
	second := telemetryTool()
	first.run = second.run
	first.telemetryDone = true

	var calls int
	eng := ontology.NewTelemetryStub(func(entry ontology.QuestionLogEntry) { calls++ })
	second.run.engine = eng

	_, err := second.failWith(context.Background(), errors.New("upstream gone"))
	require.NoError(t, err)
	require.Equal(t, 1, calls, "per-call state: second tool must still record")
}

func TestKgPublishedTelemetryRefusalCapturesProblemCode(t *testing.T) {
	var captured *ontology.QuestionLogEntry
	eng := ontology.NewTelemetryStub(func(entry ontology.QuestionLogEntry) {
		captured = &entry
	})
	run := &KgPublishedTools{tenantID: 7, engine: eng,
		selection: types.AgentPublishedModel{State: types.AgentPublishedReady, VersionID: "v1"}}
	t0 := &kgPublishedTool{BaseTool: BaseTool{name: "kg_query"}, run: run}

	ctx := WithToolExecContext(context.Background(), &ToolExecContext{
		SessionID: "sess-1", UserQuery: "华东上月订单金额合计",
	})

	p := &ontology.QueryProblem{
		Class: ontology.ProblemAuthorization, Code: "object_not_readable",
		Message: "Invalid or unauthorized Cube business query", Terminal: true,
	}
	_, err := t0.failWith(ctx, p)
	require.NoError(t, err)
	require.NotNil(t, captured, "refusal telemetry must be recorded")
	require.False(t, captured.OK)
	require.Equal(t, "kg_query", captured.Tool)
	require.Equal(t, "object_not_readable", captured.ErrorCode)
	require.Equal(t, "华东上月订单金额合计", captured.Question, "raw user question must travel with the refusal")
}

func TestTelemetryIdentityFallsBackWithoutExecContext(t *testing.T) {
	userID, sessionID, userQuery := telemetryIdentity(context.Background())
	require.Empty(t, userID)
	require.Empty(t, sessionID)
	require.Empty(t, userQuery)
}

var _ = json.RawMessage{}
var _ = types.TenantIDContextKey
