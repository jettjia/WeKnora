package ontology

import (
	"github.com/stretchr/testify/require"
	"testing"
)

func TestCubeConfigSeparateGovernedEndpoint(t *testing.T) {
	t.Setenv("ONTOLOGY_CUBE_ENABLE", "true")
	t.Setenv("CUBE_API_URL", "http://legacy.invalid/cubejs-api/v1")
	t.Setenv("CUBEJS_API_SECRET", "synthetic-legacy-key")
	t.Setenv("ONTOLOGY_CUBE_API_URL", "http://governed.invalid/cubejs-api/v1")
	t.Setenv("ONTOLOGY_CUBE_API_SECRET", "synthetic-governed-key")
	t.Setenv("CUBE_ONTOLOGY_ADMISSION_KEY", "synthetic-admission-key")
	cfg := loadCubeConfig()
	require.True(t, cfg.Enabled)
	require.Equal(t, "http://governed.invalid/cubejs-api/v1", cfg.URL)
	require.Equal(t, "synthetic-governed-key", cfg.Secret)
	require.Equal(t, "synthetic-admission-key", cfg.AdmissionKey)
	t.Setenv("ONTOLOGY_CUBE_API_URL", "")
	t.Setenv("ONTOLOGY_CUBE_API_SECRET", "")
	cfg = loadCubeConfig()
	require.Equal(t, "http://legacy.invalid/cubejs-api/v1", cfg.URL)
	require.Equal(t, "synthetic-legacy-key", cfg.Secret)
}
