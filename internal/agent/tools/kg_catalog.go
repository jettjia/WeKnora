package tools

import (
	"github.com/Tencent/WeKnora/internal/utils"
)

const ToolKgCatalog = "kg_catalog"

// kgCatalogTool exposes a bounded, publication-pinned catalog. It is discovery
// only: no data rows, SQL, physical bindings or Cube members.
var kgCatalogTool = BaseTool{
	name: ToolKgCatalog,
	description: `List the fixed published ontology catalog in bounded pages.
- No arguments: domains and their published object counts.
- domainId: published objects in that domain, each with attribute/metric/relation counts.
- objectId: one object's attributes (id/name/type), metrics (id/name) and relations (id/name/endpoints).
Use this first when you need to know what exists, then kg_search for a specific term and kg_query for data.
Returns only the current publication and the caller's authorized domains; never SQL, physical bindings, Cube members or workspace models.

## Scoped results
When this run's ontology binding covers fewer domains than the publication contains, the response carries "scopedTo" with "publishedDomains", "visibleDomains" and the binding.
Report the visible set as what this assistant can access, never as everything the system contains: say the binding limits this run instead of claiming other domains do not exist,
and suggest rebinding to the full set when the user expects more.`,
	schema: utils.GenerateSchema[KgCatalogInput](),
}

type KgCatalogInput struct {
	DomainID string `json:"domainId,omitempty" jsonschema:"Published domain stable id; omit to list domains"`
	ObjectID string `json:"objectId,omitempty" jsonschema:"Published object stable id; return one object's attributes, metrics and relations"`
	Limit    int    `json:"limit,omitempty" jsonschema:"Page size (1-50, default 20)"`
	Offset   int    `json:"offset,omitempty" jsonschema:"Page offset (default 0)"`
}
