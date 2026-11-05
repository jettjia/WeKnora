# Disposable database acceptance fixtures

Opt in to the full PostgreSQL migration gate from the repository root:

```sh
go test -tags disposable_db -run '^TestDisposablePostgresFullMigrationGate$' -count=1 -v -timeout=8m ./internal/database
```

This selects **only** the owned-fixture gate, not the legacy arbitrary-DSN PostgreSQL tests. No `.env`, application DSN, existing database, or environment fallback is read by the gate. Ordinary `go test` does not select the tagged acceptance test.

## Ownership and prerequisites

The runner uses only `unix:///var/run/docker.sock`, an empty temporary Docker CLI configuration, and the fixed image allowlist. Remote/context overrides fail closed; proxy/Docker CLI environment overrides are removed from the child command. The daemon's own network configuration is not changed. PostgreSQL migration acceptance explicitly selects `ParadeDB` (`paradedb/paradedb:v0.25.11-pg17`); ordinary `Postgres` remains `postgres:17.6`. No arbitrary image or DSN is accepted. A missing pinned image gets one pull bounded to three minutes per invocation; unavailable image/daemon/extension fails the test, never skips or substitutes a registry, daemon, SQL dialect, partial migration chain, skip-embedding flag, or ORM schema creation.

Resources are newly created with random private ownership labels, a dedicated ordinary bridge, tmpfs storage, resource limits, random credentials, and exactly one numeric-loopback ephemeral port. This is not network-egress isolation. Before each connection or migration callback, exact container ID/image/labels, dedicated network ownership, running state, tmpfs/no persistent mounts, and loopback mapping are checked again. `WithMigrationDSN` exposes only the fixture-generated private DSN to a synchronous callback after that verification; it never wraps callback errors (drivers may include credentials). Callbacks must not retain or log the DSN. The gate captures production migration logs and scrubs private connection details before reporting failures.

Cleanup is registered before container creation/start/readiness and removes only verified exact owned IDs, never names or unrelated daemon resources. Successful cleanup prints both container and network IDs. An image-unavailable failure happens before creating either resource or issuing database statements.

## Full-chain assertions

The gate discovers current filesystem tips and pins its reviewed rollback boundaries to upstream **134** and fork **24**. It runs production `RunMigrationsWithOptions` with dirty recovery disabled, including all extension-backed upstream and fork migrations. Both one-row watermarks must be clean at their independent tips. It checks application tables, valid indexes (including BM25/vector and CQ history), actual JSONB types/operators/defaults, required installed extensions, and the metadata-only CQ evidence columns.

In that same newly created disposable database only, it seeds representative old tenant/CQ data, applies the real down scripts precisely to upstream 133 and fork 22 (down 24 then 23), verifies old data and absent new features, then invokes production startup again to restore both tips. Old CQ content/trace/note must survive with NULL verification configuration; old tenant data must survive with NULL default settings. A final startup must be a clean no-op and preserve configured JSONB data. Migration errors fail immediately; historical SQL and production migration APIs are not modified.

Safe runner verification without creating resources:

```sh
go test -count=1 ./internal/testutil/disposabledb
go test -race -count=1 ./internal/testutil/disposabledb
go vet ./internal/testutil/disposabledb
go test -tags disposable_db -run '^$' ./internal/database
go vet -tags disposable_db ./internal/database
```
