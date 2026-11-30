package tools

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestKgQueryPromptMandatesRelationIDsForCrossObjectQueries(t *testing.T) {
	require.Contains(t, kgQueryTool.Description(), "must carry relationIds")
	require.Contains(t, kgQueryTool.Description(), "kg_catalog(domainId=…, includeRelations=true)")
	require.Contains(t, kgQueryTool.Description(), "relation_path_required")
}

func TestKgQueryPromptsPreserveFilteredCount(t *testing.T) {
	for _, tool := range []BaseTool{kgQueryTool, kgQuerySQLTool} {
		t.Run(tool.Name(), func(t *testing.T) {
			description := tool.Description()
			require.Contains(t, description, "single filtered count")
			require.Contains(t, description, "unchanged")
			require.Contains(t, description, "never add their counts together")
			require.Contains(t, description, "disclose the discrepancy")
			require.Contains(t, description, "machine-readable output pattern")
			require.Contains(t, description, "48, not 48小时")
		})
	}
	require.Contains(t, kgQueryTool.Description(), "exact requested filters")
	require.Contains(t, kgQueryTool.Description(), "do not issue an unrequested grouping query")
}

func TestKgRunActionPromptRequiresAuditableBusinessKeys(t *testing.T) {
	require.Contains(t, kgRunActionTool.Description(), "echo the action result and its business keys")
	require.Contains(t, kgRunActionTool.Description(), "identifiers passed in params")
}
