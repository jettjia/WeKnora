package ontology

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

// problem() must preserve both error behaviours at once: the HTTP layer maps
// ErrInvalid to 400 (so a caller-fixable rejection never surfaces as a 500),
// and the tool layer extracts the structured problem to build a remedy-bearing
// payload. The rendered text stays the legacy "ontology: invalid input: <msg>"
// format so every log/prefix assertion keeps working.
func TestProblemWrapsErrInvalidAndStaysExtractable(t *testing.T) {
	p := &QueryProblem{
		Class: ProblemMaskedField, Code: "masked_field_not_sortable",
		Message: "字段「薪资」已脱敏", Field: "薪资",
	}
	err := problem(p)

	require.ErrorIs(t, err, ErrInvalid, "HTTP mapping depends on ErrInvalid")
	require.Equal(t, "ontology: invalid input: 字段「薪资」已脱敏", err.Error())

	got, ok := ProblemOf(err)
	require.True(t, ok, "the tool layer extracts the structured problem")
	require.Same(t, p, got)

	require.ErrorIs(t, err, error(p), "the problem itself is also matchable")
	require.False(t, problem(nil) == nil, "a nil problem falls back to ErrInvalid")

	require.ErrorIs(t, problem(nil), ErrInvalid)
}

func TestProblemOfRejectsUntypedErrors(t *testing.T) {
	_, ok := ProblemOf(invalidInput("plain legacy failure"))
	require.False(t, ok, "legacy invalidInput errors carry no structured problem")

	_, ok = ProblemOf(errors.New("anything"))
	require.False(t, ok)
}
