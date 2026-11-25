CREATE TABLE ontology_structure_drift_events (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id BIGINT NOT NULL,
    fingerprint VARCHAR(64) NOT NULL,
    connection_id VARCHAR(36) NOT NULL,
    attribute_id VARCHAR(36) NOT NULL,
    object_id VARCHAR(36) NOT NULL,
    source_path VARCHAR(512) NOT NULL,
    expected_type VARCHAR(128) NOT NULL DEFAULT '',
    drift_type VARCHAR(32) NOT NULL,
    baseline_hash VARCHAR(64) NOT NULL,
    status VARCHAR(16) NOT NULL DEFAULT 'active',
    first_seen_at TIMESTAMP NOT NULL,
    last_seen_at TIMESTAMP NOT NULL,
    resolved_at TIMESTAMP NULL,
    resolved_by VARCHAR(64) NOT NULL DEFAULT '',
    resolution VARCHAR(32) NOT NULL DEFAULT '',
    CONSTRAINT uq_ont_structure_drift_fingerprint UNIQUE (tenant_id, fingerprint)
);
CREATE INDEX idx_ont_structure_drift_tenant_status ON ontology_structure_drift_events (tenant_id, status);
CREATE INDEX idx_ont_structure_drift_connection_status ON ontology_structure_drift_events (tenant_id, connection_id, status);
CREATE INDEX idx_ont_structure_drift_attribute_status ON ontology_structure_drift_events (tenant_id, attribute_id, status);
