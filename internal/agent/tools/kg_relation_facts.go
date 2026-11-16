package tools

import (
	"github.com/Tencent/WeKnora/internal/utils"
)

const ToolKgRelationFacts = "kg_relation_facts"

var kgRelationFactsTool = BaseTool{
	name: ToolKgRelationFacts,
	description: `Read single-hop foreign-key facts across two published ontology objects.
- Pass relationId from kg_catalog or kg_search. The relation must have viaType="fk" and both endpoints must be database objects.
- filters identify exactly one from-object row; the tool then returns the related to-object rows. Ambiguous filters are rejected.
- This is one hop only. Multi-hop paths, junction/API/derived relations and non-database endpoints are not supported; use kg_trace_path for model navigation, or kg_query/kg_query_sql per object and combine the join key yourself.
- Results follow the same domain grants, masking and publication pinning as kg_query_sql. Do not claim a relation instance fact when this tool reports the relation is model-only.`,
	schema: utils.GenerateSchema[KgRelationFactsInput](),
}

type KgRelationFactsInput struct {
	RelationID string            `json:"relationId" jsonschema:"Relation element_id from kg_catalog or kg_search"`
	Filters    map[string]string `json:"filters,omitempty" jsonschema:"Equality filters that identify one from-object row; bound column or attribute name"`
	Limit      int               `json:"limit,omitempty" jsonschema:"Target row cap 1-100, default 50"`
}
