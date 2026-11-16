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
- domainId + includeRelations=true: every published relation inside that domain, in one call. Use this to list a domain's relations instead of paging each object.
- objectId: one object's attributes (id/name/type/note), metrics (id/name) and relations.
Use this first when you need to know what exists, then kg_search for a specific term and kg_query for data.
Returns only the current publication and the caller's authorized domains; never SQL, physical bindings, Cube members or workspace models.
- Each object carries readVia: cube | db | api | kb | duckdb | file | mixed | none.
  - cube → kg_query (published Cube mapping).
  - db → kg_query_sql, including count=true.
  - api | kb | duckdb → kg_query_sql (governed rows, but no count/aggregate; kb reads document metadata, use knowledge_search/read_document for content).
  - file → no governed row read; tell the user the object needs a database/API/KB connection and a republish.
  - mixed → bindings span several connection kinds; confirm per attribute instead of assuming one channel.
  - none → no usable binding in this publication.
Never claim a published object is unqueryable before checking readVia, and never send a non-cube object to kg_query.
- Attribute notes often carry the unit or value semantics ("MB", "秒", "0=停用 1=在用"). Report the unit from the note; never invent one. If the note is empty and the unit is not otherwise stated, say the unit is undeclared instead of guessing.

## Relations
Each relation carries id, name, fromObject/fromObjectId, toObject/toObjectId, cardinality (1:N, N:1, 1:1, N:M), viaType (fk, derived, api, ...) and via — how the rows actually meet, for example "orders.customer_id → customers.id".
- Read direction from from/to and cardinality, never from the Chinese name alone: from=订单 to=客户 with cardinality N:1 means many orders belong to one customer.
- Use cardinality to decide grain: "per customer" is safe on N:1, but on 1:N the same customer repeats once per child row unless you aggregate.
- A relation with viaType "derived" or "api" and no via has no physical join key. Say that, and use kg_query_sql on one object at a time instead of inventing a column.
- A relation with viaType "fk" and database endpoints can answer one-hop instance facts through kg_relation_facts (filters must identify one source row). Multi-hop paths remain model navigation only.
- These are declared relationships, not row evidence: none of this proves any particular pair of records exists.

## What absence means
Draft domains, draft objects and draft attributes are not part of a publication, so they never appear here. Absence from this catalog means "not in the published version", not "does not exist in the model": say so, and that the element may still be a draft.

## Scoped results
When this run's ontology binding covers fewer domains than the publication contains, the response carries "scopedTo" with "publishedDomains", "visibleDomains" and the binding.
Report the visible set as what this assistant can access, never as everything the system contains: say the binding limits this run instead of claiming other domains do not exist,
and suggest rebinding to the full set when the user expects more.

## Masked fields
An attribute's "mask" value is a policy marker, not data. Quote it exactly as returned (for example 产品名称 mask:"mask"); never turn it into a sample value and never present a masked example as the real value.`,
	schema: utils.GenerateSchema[KgCatalogInput](),
}

type KgCatalogInput struct {
	DomainID string `json:"domainId,omitempty" jsonschema:"Published domain stable id; omit to list domains"`
	ObjectID string `json:"objectId,omitempty" jsonschema:"Published object stable id; return one object's attributes, metrics and relations"`
	// IncludeRelations folds the domain's whole relation list into one response.
	// Listing relations per object cost 15 calls / 83s for a 12-object domain.
	IncludeRelations bool `json:"includeRelations,omitempty" jsonschema:"With domainId: also return every published relation in that domain, one call instead of one per object"`
	Limit            int  `json:"limit,omitempty" jsonschema:"Page size (1-50, default 20)"`
	Offset           int  `json:"offset,omitempty" jsonschema:"Page offset (default 0)"`
}
