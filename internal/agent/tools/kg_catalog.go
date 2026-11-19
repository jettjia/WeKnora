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
- objectId: one object's attributes (id/name/type/note/usable/usableReason/enumValues), metrics (id/name/aggregation/window/note/usable/usableReason) and relations.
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
- Metrics carry aggregation (count/sum/avg/min/max, from the published mapping — state it, do not guess) and window (the model's declared time window, e.g. natural_month; absent = undeclared). A metric's note is inherited from the aggregated attribute, so "退款额(sum) · note 元" answers "退款总额口径" in one discovery step. Pick the aggregation the question needs; do not re-derive it by probing.
- Enum attributes carry enumValues — the official labels from the domain vocabulary. These are the allowed-value labels, NOT a raw-code mapping: never invent "0=待入职" style code assignments from them; report the labels and, when the stored values are codes, say the label-to-code mapping is not in the model.

## Usability gate (check BEFORE probing)
Attributes and metrics carry usable + usableReason. When a question touches another person's data, cross-organization entities, or sensitive/masked fields, read the catalog entry first: usable=false (for example masked_field_output_only, not_in_read_policy, masked column) means the governed read will refuse. Answer from the reason directly — state the limitation and the visible scope — instead of probing kg_query/kg_query_sql with different words. After a terminal refusal, stop; do not retry the same field through other tools.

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

## Usable flags (per-caller, decide before you query)
An object detail's attributes/metrics may carry "usable" and "usableReason", computed from YOUR OWN read policy for this run — they tell you how you can use each member before you hit a rejection:
- usable=true → use it normally for output, groupBy, filter, order and metrics.
- usable=true with usableReason="masked_field_output_only" → the field is masked: you may put it in attributeIds as a detail output column (values come back masked), but it cannot group, filter, order or feed a metric.
- usable=false with usableReason="not_in_read_policy" / "metric_not_in_policy" / "object_policy_missing" → not in your read policy: do NOT put it into a query. Tell the user it is outside the current read policy and that they can ask a domain administrator for access, instead of retrying with different spellings.
Pick usable members first; a usable=false member stays visible in the catalog but the query planner will reject it. The flags describe your own policy and leak nothing about other identities.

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
