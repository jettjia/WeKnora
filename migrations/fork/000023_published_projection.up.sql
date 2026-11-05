-- Durable desired-state fence for the derived published ontology graph.
CREATE TABLE IF NOT EXISTS ontology_projection_states (
    tenant_id BIGINT PRIMARY KEY,
    key VARCHAR(80) NOT NULL UNIQUE,
    generation BIGINT NOT NULL DEFAULT 0,
    version_id VARCHAR(36) NOT NULL DEFAULT '',
    version VARCHAR(64) NOT NULL DEFAULT '',
    snapshot_hash VARCHAR(64) NOT NULL DEFAULT '',
    payload_hash VARCHAR(64) NOT NULL DEFAULT '',
    confirmed_generation BIGINT NOT NULL DEFAULT 0,
    confirmed_version_id VARCHAR(36) NOT NULL DEFAULT '',
    status VARCHAR(24) NOT NULL DEFAULT 'pending',
    error_code VARCHAR(48) NOT NULL DEFAULT '',
    sync_attempt_id VARCHAR(36) NOT NULL DEFAULT '',
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);
