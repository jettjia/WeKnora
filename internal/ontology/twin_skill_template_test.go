package ontology

import (
	"os"
	"testing"

	"github.com/Tencent/WeKnora/internal/ontology/twinspec"
	"github.com/stretchr/testify/require"
)

// TestAITwinSceneBaseTemplate keeps the shipped starter template compatible with
// the server-side artifact and Scene Spec validators.
func TestAITwinSceneBaseTemplate(t *testing.T) {
	raw, err := os.ReadFile("../../examples/skills/ai-twin-scene/assets/base.html")
	require.NoError(t, err)
	html := string(raw)
	require.NoError(t, ValidateTwinHTML(html))
	specRaw, ok := ExtractTwinSpec(html)
	require.True(t, ok, "base template must embed twin-spec")
	_, err = twinspec.Decode(specRaw)
	require.NoError(t, err)
}
