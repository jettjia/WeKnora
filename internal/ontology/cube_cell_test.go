package ontology

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

// A MySQL JSON column arrives from Cube as a decoded object. The ontology
// attribute is a string, so the row must carry the JSON text rather than fail
// the entire detail query as an upstream fault.
func TestCubeCellValueRendersJSONDocumentAsText(t *testing.T) {
	document := map[string]any{
		"email_count":  "5000",
		"newest_email": "2026-03-19",
	}
	value, ok := cubeCellValue(document)
	require.True(t, ok)
	require.Equal(t, `{"email_count":"5000","newest_email":"2026-03-19"}`, value)

	list, ok := cubeCellValue([]any{"a", "b"})
	require.True(t, ok)
	require.Equal(t, `["a","b"]`, list)
}

func TestCubeCellValueKeepsScalars(t *testing.T) {
	for _, value := range []any{nil, "text", true, json.Number("42"), float64(1.5), int64(7)} {
		got, ok := cubeCellValue(value)
		require.True(t, ok, "%T must remain a valid cell", value)
		require.Equal(t, value, got)
	}
}

// Anything else still fails closed: the decoder only widens the shapes it can
// name, so a driver-specific value cannot reach the caller unchecked.
func TestCubeCellValueRejectsUnknownShape(t *testing.T) {
	_, ok := cubeCellValue(struct{ X int }{X: 1})
	require.False(t, ok)
}
