# Cube legacy runtime hardening (batch A)

This overlay pins `cubejs/cube:v1.8.18`. It supports two runtime modes, defaulting to strict separation: hardened legacy workspace access **or** governed admission using backend-generated artifacts. Configure both admission settings below to enable governed mode; there is no cross-mode fallback.

Setting `CUBE_ONTOLOGY_HYBRID=true` opts into a **single container serving both modes**. Cube already isolates work per request (`checkAuth`, `repositoryFactory`, `driverFactory`, `contextToAppId`, `schemaVersion` are all context-scoped functions), so `runtime-hybrid.js` routes each token by shape:

- a token carrying any of `iss`/`aud`/`artifact_id`/`model_version_id`/`policy_revision`/`binding_revision`/`effective_hash` takes the governed path: issuer/audience verified, admission fetched, admitted files and credentials used, partition prefixed `ontology_`;
- any other token takes the legacy path with the original rules: no issuer/audience, workspace repository, `datasources.yaml` drivers, partition prefixed `semantic_`.

Neither branch can reach the other's material: a governed-shaped token whose admission fails is denied (never downgraded to the workspace), and a legacy context never resolves admitted files. Each branch keeps its original validation rules; the hybrid layer adds dispatch, not permissiveness. Strict separation remains the default for deployments that do not set the flag.

Production acceptance still requires a verified image digest and real-image/backend integration tests.

## Runtime contract

- `CUBEJS_API_SECRET` must be nonempty and shared with the backend. `checkAuth` verifies a signed JWT using `jsonwebtoken.verify` with **only HS256** enabled. It requires a nonblank string `sub`, positive `tenant_id`, integer `iat` and unexpired integer `exp`. Optional `groups` must be an array of nonblank strings; absent groups grant nothing. No request, compiler or test auth bypass exists.
- Legacy backend tokens currently carry numeric tenant IDs. Decimal-string positive tenant IDs are also accepted without precision loss. Unsafe JavaScript numeric tenant IDs are rejected; the backend must serialize large IDs as strings.
- Publisher/compiler service subjects are accepted as ordinary nonempty subjects **only with a valid signature, tenant and lifetime**. No special subject grants the `admin` group. Backend publication must propagate or explicitly issue its real tenant-scoped identity; an identity-free compile token intentionally fails. Backend `/readyz` probes are not identity-bearing data requests.
- `contextToGroups` takes the **full Cube request context** and reads only `context.securityContext`. Top-level groups/identity metadata is ignored. App and orchestrator IDs hash tenant, subject and sorted/deduplicated groups with SHA-256, rather than sharing a global cache partition.
- `CUBE_DATASOURCES_FILE` selects the legacy backend-written YAML document. IDs must exactly match backend stable slugs (`^[a-z][a-z0-9_]{0,62}$`). Duplicate IDs, invalid documents, unreadable files and invalid driver settings fail closed. The document is re-read on each driver selection, with no stale-cache fallback.
- Exact model `data_source` lookup is mandatory, **even for a single datasource**. Unknown explicit IDs never fall back. Cube's legacy absent/`default` internal calls require `CUBE_DEFAULT_DATASOURCE` to explicitly name an existing exact ID (WeKnora writes tenant-namespaced ids `t<tenantID>_<connection-slug>`, because `datasources.yaml` is shared by every workspace). An invalid configured default is rejected, not silently ignored. No first-entry default exists. A datasource literally named `default` is an ordinary exact ID.
- The only accepted fields are `id`, optional string `title`, `type`, nonblank strings `host`/`database`/`user`, optional integer `port` (1–65535), and optional string `password` (empty if absent). There is no arbitrary extra-field passthrough or credential-file/host-secret loading. Driver types are limited to `mysql` (3306), `postgres` (5432), `clickhouse` (8123), legacy `sqlserver` (1433, translated to Cube's `mssql` driver with `server`), and `oracle` (1521). Oracle uses the connection's `database` field as its service name/PDB and passes that value to Cube as `db`; arbitrary TNS connection strings remain rejected. All other types and options, including nested TLS options, are rejected pending explicit review. This intentionally narrows the previous passthrough contract; do not work around it with unreviewed options.

## Deployment defaults and boundaries

The Cube service has no host port mapping. The backend must reach `http://cube:4000/cubejs-api/v1` on the container network; a backend running only on the host is not supported by the default overlay. Dev mode, the refresh worker, the pre-aggregation builder, scheduled refresh contexts and the scheduled refresh timer are disabled. `orchestratorOptions.preAggregationsOptions.externalRefresh: true` prevents query-triggered pre-aggregation builds; queries requiring a nonexistent external rollup can fail rather than build it. No separate builder is provisioned. Database credentials must independently be read-only; these runtime defaults are not a database authorization substitute.

`cube.js`, `runtime.js`, `runtime-ontology.js`, the workspace and the model mount are read-only **inside Cube**. The legacy app workspace mount remains writable so its existing publisher can operate. Thus models are still mutable by the legacy backend; read-only mounting is not immutable artifact admission. Only the internal CubeStore named volume is writable for Cube's runtime storage. Do not mount host secret directories. Model updates in production mode are not guaranteed to hot-reload under this legacy overlay; the governed repository/version mechanism must handle refresh correctly.

### Required image acceptance before production

The image release tag is `v1.8.18`; installed npm packages report `1.8.18`. Tags are not immutable. On 2026-11-05, inspection of the user-pulled linux/amd64 image on the pinned local daemon returned image ID `sha256:88e97693ae7eb2dd4e2fa2f11db27fefe331bea7e6ef9127e65bc24e17cfeb15` and RepoDigest `cubejs/cube@sha256:d382326a0d2786242c3992f3dd462efbea82d07b2823ecdc83d619d2d6f5dcb7`. This records local daemon metadata, not an independent signature/provenance verification or full runtime acceptance. Before production deployment, approve the intended platform/digest and use the verified `cubejs/cube:v1.8.18@sha256:<verified-digest>` reference. Never fabricate a digest or replace it with `latest`. No existing service was deployed or changed.

Acceptance must also verify that the pinned image resolves `jsonwebtoken` and `js-yaml` from `/cube/conf/runtime.js`, exercise real expired/wrong-algorithm/signed-empty-identity rejection, full-context access-policy callbacks, compiler identity propagation, exact datasource routing, disabled pre-aggregation builds and read-only mounts. A tag pin plus mocked unit tests is not sufficient release acceptance.

## Tests (no installed dependencies or deployment needed)

From the repository root:

```sh
node --test deploy/cube/runtime.test.js deploy/cube/runtime-ontology.test.js
node --check deploy/cube/runtime.js
node --check deploy/cube/runtime-ontology.js
node --check deploy/cube/cube.js
git diff --check -- deploy/cube docker-compose.cube.yml
```

The Node tests use synthetic fixtures only. They cover wrong/unknown/single-source/default routing, duplicate/invalid IDs, driver and field/type allowlists, fixed-algorithm JWT verification call wiring, invalid signatures/identities/lifetimes/groups, full-context group handling, cache isolation, fail-closed reloads, disabled refresh/builds, and Compose defaults. The production require path is loaded in a Node VM with mocked `jsonwebtoken` and `js-yaml`; a real HMAC fixture verifier checks the supplied algorithm restriction but does not claim to test those third-party libraries. Tests read only source/test/Compose files, never live workspace datasource credentials or `.env`. Existing shell integration scripts require running services and are not run by this batch.

## Governed admission mode

Governed and legacy tokens are intentionally separate. Enabling admission on an existing Cube endpoint **without** `CUBE_ONTOLOGY_HYBRID` makes legacy semantic-workspace JWTs fail closed; it is not a transparent in-place upgrade for independent semantic-model agents. Two supported deployments:

- **One container (recommended)**: set `CUBE_ONTOLOGY_HYBRID=true` plus both admission settings. Both token shapes are served by the same process; the backend needs no separate `ONTOLOGY_CUBE_API_URL` (it may share `CUBE_API_URL`) and both consumers must share the same `CUBEJS_API_SECRET`. See "Hybrid mode" above for the isolation guarantees.
- **Two containers (strict)**: a governed endpoint and a legacy endpoint. Set `ONTOLOGY_CUBE_API_URL` and `ONTOLOGY_CUBE_API_SECRET` for the governed one; when absent they default to `CUBE_API_URL` and `CUBEJS_API_SECRET`. Shared-endpoint defaults are only suitable when all consumers use the same runtime mode.

The governed runtime's `CUBEJS_API_SECRET` must match the selected Ontology secret.

`cube.js` delegates to `createRuntime()` in `runtime.js`. Setting either admission variable enables governed configuration validation: **both must be present** or startup fails. Set `CUBE_ONTOLOGY_ADMISSION_URL` to the backend's internal `/internal/ontology/cube/admit` endpoint, e.g. `http://app:8080/internal/ontology/cube/admit`, and `CUBE_ONTOLOGY_ADMISSION_KEY` to a separate shared service secret. The Compose overlay passes these settings to Cube; configure the backend's corresponding service settings separately. Use trusted private networking or HTTPS; HTTP itself does not encrypt the service key, JWT or datasource response.

`runtime-ontology.js` implements the following fail-closed hooks:

- Assert the installed `@cubejs-backend/server-core` package version is exactly `1.8.18` before accepting governed configuration.
- Verify only HS256, issuer `weknora-ontology`, audience `weknora-cube`, nonempty subject, positive tenant, integer lifetime of at most 125 seconds, nonempty `model_version_id` (at most 256 characters), and lowercase 64-hex `artifact_id`, `policy_revision`, `binding_revision`, `effective_hash`. Legacy tokens are not accepted in governed mode. Conversely artifact/issuer/audience-bearing tokens are rejected by legacy mode, preventing accidental downgrade when admission configuration is missing.
- POST only `{token: <verified JWT>}` with `Authorization: Bearer <separate service key>`. Never follow redirects, accept only HTTP 200 JSON, enforce a 2 MiB response limit and 10-second total wall-clock budget. Do not expose identities until admission finishes. All request-time admission/auth errors return only `Cube admission denied`; no credentials or response payloads are logged.
- Compare returned `artifactId`, `policyRevision`, `bindingRevision`, `effectiveHash` exactly with verified claims and require `runtimeVersion: "1.8.18"`. Accept 1–256 uniquely named `o_<lowercase64hex>.yml` files with nonempty content, and 1–256 unique `ds_<lowercase64hex>` sources using the same reviewed driver/field types as legacy. Invalid response paths, IDs, options, default IDs, duplicates and stale revisions are rejected. The backend is responsible for generating restrictive YAML from pinned artifacts and current live policies; this runtime does not interpret user policy or execute user model files.
- Expose only admitted generated files through synchronous `repositoryFactory` and its asynchronous `dataSchemaFiles`. It never scans disk or loads dependency models. Read-only legacy mounts are not consulted. Admission files and datasource credentials remain exclusively in a private WeakMap bound to the authenticated security context; they are not attached to public context fields. A forged/copied object cannot inject a repository or credentials.
- Emit the fixed trusted group `ontology_reader`; isolate compilation and orchestration by subject, tenant, model version and all four artifact/policy/binding/effective revision hashes. `schemaVersion` uses `effectiveHash`. Recheck token expiry after admission on every incoming request. Cached compiler/driver callbacks use immutable admitted state without the first request's expiry gate; fresh requests must still authenticate and pass current backend admission before accessing caches. Driver selection uses exact admitted IDs; only a response-declared existing `defaultDatasource` can resolve `default`/absent internal requests. Multiple exact sources work without a default. `CUBE_DEFAULT_DATASOURCE` is never used in governed mode.

### Disposable acceptance

Run only against the fixed local Docker socket with the two exact images already available. These tests create new random-labelled tmpfs-only resources and clean exact owned IDs; they do not reuse deployed containers or application credentials:

```sh
go test -tags disposable_db -p 1 -timeout 10m -v ./internal/testutil/disposablecube ./internal/ontology -run '^TestDisposableCube(MySQLAcceptance|GovernedAdmission|ProductionPolicy)$' -count=1
```

On 2026-11-05 all three real gates passed with Cube server/server-core 1.8.18 and MySQL 8.4.6: `MySQLAcceptance` (24.65s) checks modeled fanout, decimal duplicate details and org policies. `ProductionPolicy` (24.74s) uses exact backend-generated model bytes with a test driver configuration. `GovernedAdmission` (22.25s) installs unchanged deployment hooks and serves the real backend admission handler on the newly owned bridge gateway, with no datasource configuration injected into Cube. It checks business-level detail queries, a SELECT-only reader's CREATE denial, warmed-cache policy changes and revoked grants (4 successful admissions, 2 denied). Exact owned containers/networks were cleaned and independently confirmed absent. Synthetic ontology publications are inserted by test helpers; this does not test the publication HTTP workflow, Agent/LLM conclusions, or document evidence. The fixture explicitly passes `cube.js` to the programmatic server constructor, which does not load it automatically, and uses an in-process memory queue/cache only for this single-process acceptance.

The subsequent normal-authoring/publication monthly customer-sales scenario also passed with real Cube/MySQL (including final race run): stable-ID sum/count, customer join, explicit month/status/deletion filters, deterministic top-five/pages, and v1 replay after a changed v2. Run `go test -race -tags disposable_db -p 1 ./internal/ontology -run '^TestDisposableCubeBusinessMonthlySales(Material)?$' -count=1`. See `docs/superpowers/specs/2026-11-05-ontology-business-acceptance.md` for exact expected rows and the separately reported scripted-Agent/FTS evidence gate. That gate found an open structured-reference persistence gap; neither gate is a production ERP/real-LLM acceptance.

### Remaining integration/acceptance work

The main backend owns JWT issuance, generated manifest/restrictive YAML production, current policy/revocation and binding checks, and the admission endpoint. The disposable governed gate verified the real callback context propagation, admitted repository/driver contract, fixed-group policies and warmed-cache policy partition changes; an additional real `-race` run passed (27.13s). Deployment still requires explicit environment wiring and image provenance/digest approval; compiler eviction/restart across publication versions and multi-replica/cache retention remain separate acceptance work. Request admission is not a mid-query revocation mechanism: the business-query backend rechecks live material before returning, but the real gate tested between-request policy/grant changes, not concurrent mid-query revocation.

The local governed suite exercises claim rejection, stale responses, unsafe/oversized files, unauthorized source/default selection, no legacy fallback, all revision partitions, copied-context rejection and await-before-admission behavior. Synthetic local HTTP servers verify bearer/token request shape, redirect rejection, JSON/status/stream/size failures and the real 10-second deadline. These tests do not contact deployed services, read runtime credentials, or replace backend/real-Cube acceptance.
