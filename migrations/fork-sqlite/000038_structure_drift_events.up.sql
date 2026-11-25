CREATE TABLE ontology_structure_drift_events (
    id TEXT PRIMARY KEY,
    tenant_id INTEGER NOT NULL,
    fingerprint TEXT NOT NULL,
    connection_id TEXT NOT NULL,
    attribute_id TEXT NOT NULL,
    object_id TEXT NOT NULL,
    source_path TEXT NOT NULL,
    expected_type TEXT NOT NULL DEFAULT '',
    drift_type TEXT NOT NULL,
    baseline_hash TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT 'active',
    first_seen_at DATETIME NOT NULL,
    last_seen_at DATETIME NOT NULL,
    resolved_at DATETIME NULL,
    resolved_by TEXT NOT NULL DEFAULT '',
    resolution TEXT NOT NULL DEFAULT '',
    UNIQUE (tenant_id, fingerprint)
);
CREATE INDEX idx_ont_structure_drift_tenant_status ON ontology_structure_drift_events (tenant_id, status);
CREATE INDEX idx_ont_structure_drift_connection_status ON ontology_structure_drift_events (tenant_id, connection_id, status);
CREATE INDEX idx_ont_structure_drift_attribute_status ON ontology_structure_drift_events (tenant_id, attribute_id, status);
