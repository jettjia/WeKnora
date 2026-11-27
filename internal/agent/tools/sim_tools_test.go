package tools

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/Tencent/WeKnora/internal/ontology"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

// The sim group must behave like one fence: a bound agent may only simulate
// its own domains; an unbound agent (empty fence) is denied — same semantics
// as the kg group's "未绑定即禁用".
func TestSimToolsDomainFence(t *testing.T) {
	fenced := NewSimTools([]string{"domain-a"})
	require.True(t, fenced.domainAllowed("domain-a"))
	require.False(t, fenced.domainAllowed("domain-b"), "a bound agent must not simulate outside its domains")

	unbound := NewSimTools(nil)
	require.False(t, unbound.domainAllowed("domain-a"), "empty binding denies everything, mirroring kg binding semantics")

	unrestricted := NewSimTools([]string{})
	// Empty non-nil slice also means empty binding: still denied.
	require.False(t, unrestricted.domainAllowed("domain-a"))
}

func TestSimClampStep(t *testing.T) {
	require.Equal(t, 1, simClampStep(0), "zero/negative means one tick")
	require.Equal(t, 1, simClampStep(-5))
	require.Equal(t, 7, simClampStep(7))
	require.Equal(t, simStepMax, simClampStep(50), "an engine-max request is capped for the agent")
	require.Equal(t, simStepMax, simClampStep(1000))
}

// The runtime group, the editor catalog and the policy registry must agree on
// the tool list — a missing definition hides the checkbox, a missing policy
// fails tool_policy_coverage.
func TestSimToolNamesSyncedWithDefinitions(t *testing.T) {
	names := SimToolNames()
	require.NotEmpty(t, names)

	byName := map[string]AvailableTool{}
	for _, d := range AvailableToolDefinitions() {
		byName[d.Name] = d
	}
	for _, n := range names {
		d, ok := byName[n]
		require.True(t, ok, "sim tool %q has no AvailableToolDefinitions entry", n)
		require.Equal(t, ToolGroupSim, d.Group, "sim tool %q must sit in the sim group", n)
	}

	require.Len(t, names, 10, "the sim group is a closed set; update both lists together")
}

func TestSimToolsToolWiring(t *testing.T) {
	run := NewSimTools([]string{"domain-a"})
	for _, n := range SimToolNames() {
		tool := run.Tool(n)
		require.NotNil(t, tool, n)
		require.Equal(t, n, tool.Name(), "wired tool must keep its name")
	}
	require.Nil(t, run.Tool("sim_unknown"))
}

// Without the ontology module wired (unit environment), every sim tool fails
// closed with the unavailable message instead of panicking or pretending.
func TestSimToolsFailClosedWithoutEngine(t *testing.T) {
	run := NewSimTools([]string{"domain-a"})
	for _, n := range SimToolNames() {
		tool := run.Tool(n)
		res, err := tool.Execute(context.Background(), json.RawMessage(`{}`))
		require.NoError(t, err, n)
		require.NotNil(t, res, n)
		require.False(t, res.Success, "%s must fail closed when the engine is absent", n)
		require.Contains(t, res.Error, "沙盘推演引擎未启用")
	}
}

// 一次性 what-if 世界靠 Config.origin 标记识别:新建时自动归档同域更早的同类,
// 世界列表只留最新一个活跃。识别必须宽容脏数据(坏 JSON/空配置都不算)。
func TestIsAgentSimWorld(t *testing.T) {
	withOrigin, err := json.Marshal(ontology.WorldConfig{TickMinutes: 30, Origin: "agent-sim"})
	require.NoError(t, err)
	withoutOrigin, err := json.Marshal(ontology.WorldConfig{TickMinutes: 30})
	require.NoError(t, err)

	require.True(t, isAgentSimWorld(&ontology.SimulationWorld{Config: withOrigin}))
	require.False(t, isAgentSimWorld(&ontology.SimulationWorld{Config: withoutOrigin}), "手动/分叉世界不受新世界归档影响")
	require.False(t, isAgentSimWorld(&ontology.SimulationWorld{Config: types.JSON(`{broken`)}), "坏 JSON 不算 agent 世界")
	require.False(t, isAgentSimWorld(nil))
	require.False(t, isAgentSimWorld(&ontology.SimulationWorld{}), "空配置(旧世界)不算 agent 世界")
}

func TestSimKpiListToleratesDoubleEncodedArray(t *testing.T) {
	// 模型有时把数组序列化成字符串再塞进参数:宽容一次解包,不让整个工具调用报废。
	var plain SimKpiList
	require.Nil(t, json.Unmarshal([]byte(`[{"name":"签单金额","object":"销售订单","attr":"amount_untaxed","agg":"sum"}]`), &plain))
	require.Len(t, plain, 1)
	require.Equal(t, "签单金额", plain[0].Name)

	var wrapped SimKpiList
	require.Nil(t, json.Unmarshal([]byte(`"[{\"name\":\"签单金额\",\"object\":\"销售订单\",\"attr\":\"amount_untaxed\",\"agg\":\"sum\",\"unit\":\"元\",\"op\":\"gte\"}]"`), &wrapped))
	require.Len(t, wrapped, 1)
	require.Equal(t, "amount_untaxed", wrapped[0].Attr)
	require.Equal(t, "gte", wrapped[0].Op)

	var broken SimKpiList
	require.NotNil(t, json.Unmarshal([]byte(`"[not json"`), &broken))
}
