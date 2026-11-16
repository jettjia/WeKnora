package ontology

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

// A legacy sh:in constraint has no attributeId, so the renderer verifies it
// against the target attribute's vocabulary. That comparison must be a set:
// terms are sorted by ID during rendering, and a real sales shape listed the
// same three statuses in a different order. The ordered comparison degraded the
// whole projection and left the durable engine projection on v3.6.1.
func TestLegacyInConstraintMatchesVocabularyAsASet(t *testing.T) {
	shape := Shape{ID: "shape", DomainID: "sales", TargetObjectID: "order",
		Constraints: types.JSON(`[{"type":"in","value":["cancelled","completed","pending"]}]`)}
	attrs := []Attribute{{ID: "status", ObjectID: "order", Name: "状态", Type: AttrEnum, VocabID: "status-vocab"}}
	terms := map[string][]VocabularyTerm{
		"status-vocab": {
			{ID: "1", VocabularyID: "status-vocab", Label: "pending"},
			{ID: "2", VocabularyID: "status-vocab", Label: "completed"},
			{ID: "3", VocabularyID: "status-vocab", Label: "cancelled"},
		},
	}

	body, err := publishedShapeConstraints(shape, attrs, terms)
	require.NoError(t, err, "the same value set in another order must render")
	require.Empty(t, body, "legacy constraints remain verification-only")
}

// Set comparison must not turn into a rubber stamp: a different value set is
// still unverifiable and must keep failing closed.
func TestLegacyInConstraintRejectsDifferentVocabulary(t *testing.T) {
	shape := Shape{ID: "shape", DomainID: "sales", TargetObjectID: "order",
		Constraints: types.JSON(`[{"type":"in","value":["cancelled","completed","pending"]}]`)}
	attrs := []Attribute{{ID: "status", ObjectID: "order", Name: "状态", Type: AttrEnum, VocabID: "status-vocab"}}
	terms := map[string][]VocabularyTerm{
		"status-vocab": {
			{ID: "1", VocabularyID: "status-vocab", Label: "pending"},
			{ID: "2", VocabularyID: "status-vocab", Label: "completed"},
			{ID: "3", VocabularyID: "status-vocab", Label: "refunded"},
		},
	}

	_, err := publishedShapeConstraints(shape, attrs, terms)
	require.ErrorContains(t, err, "缺少结构化 attributeId")
}
