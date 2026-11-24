-- 000036: persist manual source structure checks and their schema diffs.
CREATE TABLE IF NOT EXISTS ontology_structure_checks (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id BIGINT NOT NULL,
    connection_id VARCHAR(36) NOT NULL,
    checked_by VARCHAR(64) NOT NULL DEFAULT '',
    checked_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    snapshot_hash VARCHAR(64) NOT NULL DEFAULT '',
    diff JSONB NOT NULL DEFAULT '{}'::jsonb
);
CREATE INDEX IF NOT EXISTS idx_ont_structure_checks_tenant_connection
    ON ontology_structure_checks(tenant_id, connection_id, checked_at DESC);
