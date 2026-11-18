package tools

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/ontology"
	"github.com/Tencent/WeKnora/internal/types"
)

func problemTool() *kgPublishedTool {
	return &kgPublishedTool{
		BaseTool: BaseTool{name: "kg_query"},
		run:      &KgPublishedTools{selection: types.AgentPublishedModel{State: types.AgentPublishedReady, VersionID: "v1", VersionName: "V1"}},
	}
}

// A typed QueryProblem must reach the model as a structured payload — class,
// machine code, remedy list, terminal flag and the field name — not as one
// opaque sentence. This is the contract the prompt tells the model to act on.
func TestKgPublishedFailEmitsStructuredProblem(t *testing.T) {
	t0 := problemTool()
	p := &ontology.QueryProblem{
		Class: ontology.ProblemMaskedField, Code: "masked_field_not_sortable",
		Message: "字段「薪资」已脱敏", Remedy: []string{"改用未脱敏字段排序"}, Field: "薪资",
	}
	res, err := t0.fail(p)
	require.NoError(t, err)
	require.False(t, res.Success)
	require.Equal(t, p.Message, res.Error)

	var body map[string]any
	require.NoError(t, json.Unmarshal([]byte(res.Output), &body))
	require.Equal(t, "masked_field", body["error_class"])
	require.Equal(t, "masked_field_not_sortable", body["code"])
	require.Equal(t, "薪资", body["field"])
	require.Contains(t, res.Output, "改用未脱敏字段排序", "the remedy list travels with the payload")
	require.NotContains(t, res.Output, "terminal", "terminal is omitted when false")

	terminal := &ontology.QueryProblem{
		Class: ontology.ProblemAuthorization, Code: "object_not_readable",
		Message: "Invalid or unauthorized Cube business query", Terminal: true,
	}
	res, err = t0.fail(terminal)
	require.NoError(t, err)
	require.Contains(t, res.Output, `"terminal":true`)
}

// Untyped errors keep the legacy behaviour: the message travels in Error and
// note, with no structured fields — internal failures must not pretend to be
// caller-correctable.
func TestKgPublishedFailLegacyUntypedError(t *testing.T) {
	t0 := problemTool()
	res, err := t0.fail(errors.New("dial tcp: connection refused"))
	require.NoError(t, err)
	require.False(t, res.Success)
	require.Equal(t, "dial tcp: connection refused", res.Error)

	var body map[string]any
	require.NoError(t, json.Unmarshal([]byte(res.Output), &body))
	require.Equal(t, "dial tcp: connection refused", body["note"])
	require.NotContains(t, body, "error_class")
}
