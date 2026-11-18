package agent

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/types"
)

// argsIn decodes a JSON object literal into the map shape ToolCall.Args uses.
func argsIn(t *testing.T, literal string) map[string]any {
	t.Helper()
	args := map[string]any{}
	require.NoError(t, json.Unmarshal([]byte(literal), &args))
	return args
}

func failedCall(name string, args map[string]any, errText string) types.ToolCall {
	call := types.ToolCall{Name: name, Args: args}
	if errText != "" {
		call.Result = &types.ToolResult{Success: false, Error: errText}
	}
	return call
}

// The guard exists for the loop where a model hits the same rejection and
// varies the arguments each round — an args-based signature never trips it.
// The signature is therefore the failure reason: same tool + same error text
// counts, even when every payload differs.
func TestLoopGuardsCountSameFailureAcrossDifferentArgs(t *testing.T) {
	var g loopGuards

	name, n, nudge := g.recordFailedToolCall(failedCall("kg_query", argsIn(t, `{"objectId":"a"}`), "Invalid or unauthorized Cube business query"))
	require.Empty(t, name)
	require.Equal(t, 1, n)
	require.False(t, nudge)

	name, n, nudge = g.recordFailedToolCall(failedCall("kg_query", argsIn(t, `{"objectId":"b","attributeIds":["x"]}`), "Invalid or unauthorized Cube business query"))
	require.Equal(t, 2, n, "a different payload with the same failure keeps the streak")
	require.Equal(t, "kg_query", name)
	require.True(t, nudge, "two identical failures in a row already nudge the model to change strategy")

	// One guidance message per streak: further identical failures do not re-nudge.
	_, n, nudge = g.recordFailedToolCall(failedCall("kg_query", argsIn(t, `{"objectId":"c"}`), "Invalid or unauthorized Cube business query"))
	require.Equal(t, 3, n)
	require.False(t, nudge)
	_, _, nudge = g.recordFailedToolCall(failedCall("kg_query", argsIn(t, `{"objectId":"d"}`), "Invalid or unauthorized Cube business query"))
	require.False(t, nudge)
}

func TestLoopGuardsDifferentFailureBreaksStreak(t *testing.T) {
	var g loopGuards
	g.recordFailedToolCall(failedCall("kg_query", argsIn(t, `{"objectId":"a"}`), "failure one"))
	g.recordFailedToolCall(failedCall("kg_query", argsIn(t, `{"objectId":"a"}`), "failure one"))

	// A different error is a different reason: the streak restarts.
	_, n, nudge := g.recordFailedToolCall(failedCall("kg_query", argsIn(t, `{"objectId":"a"}`), "failure two"))
	require.Equal(t, 1, n)
	require.False(t, nudge)

	// So does a different tool.
	g.recordFailedToolCall(failedCall("kg_query", argsIn(t, `{"objectId":"a"}`), "failure two"))
	_, n, nudge = g.recordFailedToolCall(failedCall("kg_search", argsIn(t, `{"query":"x"}`), "failure two"))
	require.Equal(t, 1, n)
	require.False(t, nudge)
}

func TestLoopGuardsSuccessResetsStreak(t *testing.T) {
	var g loopGuards
	g.recordFailedToolCall(failedCall("kg_query", argsIn(t, `{"objectId":"a"}`), "boom"))
	g.recordFailedToolCall(failedCall("kg_query", argsIn(t, `{"objectId":"a"}`), "boom"))

	success := types.ToolCall{Name: "kg_query", Args: argsIn(t, `{"objectId":"a"}`)}
	success.Result = &types.ToolResult{Success: true}
	_, n, nudge := g.recordFailedToolCall(success)
	require.Equal(t, 0, n)
	require.False(t, nudge)

	// The streak restarts from one after the success.
	_, n, _ = g.recordFailedToolCall(failedCall("kg_query", argsIn(t, `{"objectId":"a"}`), "boom"))
	require.Equal(t, 1, n)
}

// Without a result (or without an error text) there is no failure reason to
// sign with, so the guard keeps the legacy name+args signature.
func TestLoopGuardsFallBackToArgsSignature(t *testing.T) {
	var g loopGuards
	noResult := types.ToolCall{Name: "kg_query", Args: argsIn(t, `{"objectId":"a"}`)}
	g.recordFailedToolCall(noResult)
	_, n, _ := g.recordFailedToolCall(noResult)
	require.Equal(t, 2, n)

	emptyError := failedCall("kg_query", argsIn(t, `{"objectId":"a"}`), "")
	g.recordFailedToolCall(emptyError)
	_, n, _ = g.recordFailedToolCall(emptyError)
	// A failed call with no error text signs with its args, so it continues the
	// same-args streak above (2 → 3 → 4) instead of opening a new one.
	require.Equal(t, 4, n, "a failed call with no error text signs with its args")

	// Same tool, same empty error, different args → different signature.
	_, n, _ = g.recordFailedToolCall(failedCall("kg_query", argsIn(t, `{"objectId":"b"}`), ""))
	require.Equal(t, 1, n)
}
