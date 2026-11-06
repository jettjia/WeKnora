# Ontology + Cube governed execution

## Approved architecture

Ontology owns business definitions, immutable publication, current authorization, masking and evidence. Cube 1.8.18 is the target database read runtime (details, modeled same-source joins, metrics); Semantica remains the isolated graph/SHACL service; existing RAG tools supply authorized document evidence. No arbitrary LLM SQL/model code, no Cube writes, no automatic production deployment.

## Execution contract

Structure and live policy are separate. A publication contains a versioned, explicit Cube capability, stable object/member/source mappings and a content-addressed artifact manifest. Old format-2 snapshots remain readable and use only their original explicit legacy read capability; no inference from current workspace, names or latest versions. Existing physical Attribute.Bind remains available to frozen action contracts.

Artifacts are immutable generated YAML with complete dependencies, approved identifiers, primary keys/grain, joins/cardinality and typed measures. Runtime must select exact manifest-listed bytes, verify digests and version, and reject path/symlink/undeclared-file violations. schemaVersion alone is not artifact pinning.

Identity, membership, domain existence, row restrictions, masks and source status remain live. Signed short-lived claims identify artifact, policy and source revisions; admission checks current revisions before cache access, and the application rechecks before releasing results. Compiler and orchestrator partitions include the attributes that affect definitions, connections and authorization. Unknown/default datasource must never select the first source. No implicit admin/wildcard grant may unmask members.

Query plans reference stable IDs with allowlisted typed filters, bounded sorting/pagination, explicit detail grain or approved measure aggregation. Detail uses ungrouped semantics with required keys; measures/joins require reviewed definitions. Response budgets, cancellation and bounded Continue-wait polling apply. Return safe source/version/coverage/freshness metadata; do not expose SQL, secrets or raw upstream errors. CQ evidence remains observations rather than business rows.

## Delivery sequence

1. Harden Cube runtime/compose; add safe load-only client; build immutable model/artifact primitives.
2. Add explicit authoring/publication mappings and compatible migrations; stage and verify artifacts outside DB transactions.
3. Route Ontology reads through governed Cube with current policies and pre/post checks; add details, modeled joins and metrics.
4. Wire Agent/CQ/frontend and existing RAG evidence tools, avoiding generic Cube-tool bypass.
5. Run unit/protocol/race/build/frontend tests and disposable MySQL+Cube ERP acceptance. Validate duplicate detail rows, aggregate fanout, organization separation, old/new publication concurrency, cache-hit revocation and true document citations.

## Deployment/compatibility boundaries

Use the checked-out official Cube source through hooks, not a permanent fork. Pin tested image tag/digest; disable development, playground, fast reload, scheduled refresh and preaggregations initially. Isolate credentials (0600, protected mount), source read-only accounts and future preaggregation write storage. Caches/preaggregations hold derived data and need retention/access policies.

Do not read .env, runtime credential files, or existing business databases; do not inspect/recover the earlier C2 incident database. No SQL Server EULA acceptance. No production deployment, auto-publication, commit or push. Blocked real dependencies are reported as blocked, never replaced by mocks as proof of real acceptance.

## Completion criterion

Actual pinned-artifact Cube execution of details, same-source relationships and measures with Ontology security/evidence preservation, validated on disposable MySQL ERP fixtures. Foundations or a single-table adapter alone do not satisfy completion.
