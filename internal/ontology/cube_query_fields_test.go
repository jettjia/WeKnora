package ontology

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/cubemodel"
	"github.com/stretchr/testify/require"
)

// Cube rows are keyed by business ID. Fields must carry the author's name, unit
// note, mask and vocabulary labels, otherwise an agent reports UUIDs and guesses
// what "0" means.
func TestCubeQueryFieldsCarrySemantics(t *testing.T) {
	view := &PublishedReadView{
		objects: map[string]Object{"order": {ID: "order", Name: "订单"}},
		state: &elementState{
			Terms: []VocabularyTerm{
				{VocabularyID: "status-vocab", Label: "待入职"},
				{VocabularyID: "status-vocab", Label: "在职"},
			},
			Metrics: []Metric{{ID: "avg", ObjectID: "order", Name: "平均耗时"}},
		},
	}
	material := &cubeMaterial{Models: map[string]*cubeEffectiveModel{
		"order": {Attributes: map[string]Attribute{
			"status": {ID: "status", Name: "入职状态", Type: AttrEnum, VocabID: "status-vocab", Note: "0=待入职 1=在职"},
			"amount": {ID: "amount", Name: "金额", Type: AttrDecimal, Note: "元", Mask: MaskHash},
			"value":  {ID: "value", Name: "耗时", Type: AttrDecimal, Note: "秒"},
		}},
	}}
	members := map[string]cubeQueryMember{
		"status": {objectID: "order", attr: &cubemodel.AttributeSpec{ID: "status"}},
		"amount": {objectID: "order", attr: &cubemodel.AttributeSpec{ID: "amount"}},
		"avg":    {objectID: "order", metric: &cubemodel.MetricSpec{ID: "avg", Type: "avg", AttributeID: "value"}},
	}

	fields := cubeQueryFields(view, material, members, []string{"status", "amount"},
		&CubeQueryTimeDimension{AttributeID: "status", Granularity: "month"})
	require.Equal(t, QueryField{ID: "status", Name: "入职状态", Object: "订单", Kind: "attribute",
		Type: AttrEnum, Note: "0=待入职 1=在职", EnumValues: []string{"待入职", "在职"}, Granularity: "month"}, fields[0])
	require.Equal(t, QueryField{ID: "amount", Name: "金额", Object: "订单", Kind: "attribute",
		Type: AttrDecimal, Note: "元", Mask: MaskHash}, fields[1])

	metricFields := cubeQueryFields(view, material, members, []string{"avg"}, nil)
	require.Equal(t, QueryField{ID: "avg", Name: "平均耗时", Object: "订单", Kind: "metric",
		Type: AttrDecimal, Note: "秒", Aggregation: "avg"}, metricFields[0])
}
