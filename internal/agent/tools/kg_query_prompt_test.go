package tools

import (
	"github.com/stretchr/testify/require"
	"testing"
)

func TestKgQueryPromptMandatesRelationIDsForCrossObjectQueries(t *testing.T) {
	require.Contains(t, kgQueryTool.Description(), "must carry relationIds")
	require.Contains(t, kgQueryTool.Description(), "kg_catalog(domainId=…, includeRelations=true)")
	require.Contains(t, kgQueryTool.Description(), "relation_path_required")
}
