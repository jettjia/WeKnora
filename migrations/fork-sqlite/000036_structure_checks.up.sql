-- 000036: persist manual source structure checks and their schema diffs.
CREATE TABLE IF NOT EXISTS ontology_structure_checks (
    id TEXT PRIMARY KEY,
    tenant_id INTEGER NOT NULL,
    connection_id TEXT NOT NULL,
    checked_by TEXT NOT NULL DEFAULT '',
    checked_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    snapshot_hash TEXT NOT NULL DEFAULT '',
    diff TEXT NOT NULL DEFAULT '{}'
);
CREATE INDEX IF NOT EXISTS idx_ont_structure_checks_tenant_connection
    ON ontology_structure_checks(tenant_id, connection_id, checked_at DESC);
