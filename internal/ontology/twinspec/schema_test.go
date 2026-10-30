package twinspec

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSceneSpecSchemaIsValidJSON(t *testing.T) {
	raw, err := os.ReadFile("scene-spec.schema.json")
	require.NoError(t, err)
	var schema map[string]any
	require.NoError(t, json.Unmarshal(raw, &schema))
	require.Equal(t, "https://json-schema.org/draft/2020-12/schema", schema["$schema"])
	require.NotEmpty(t, schema["$defs"])
}
