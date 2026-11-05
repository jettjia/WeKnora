-- CQ definitions are versioned; observations remain runtime-only metadata.
ALTER TABLE ontology_competency_questions ADD COLUMN verification_spec JSONB;
CREATE TABLE ontology_cq_validation_runs (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id BIGINT NOT NULL,
    domain_id VARCHAR(36) NOT NULL,
    cq_id VARCHAR(36) NOT NULL,
    object_id VARCHAR(36) NOT NULL DEFAULT '',
    spec_hash VARCHAR(64) NOT NULL DEFAULT '',
    model_version_id VARCHAR(36) NOT NULL DEFAULT '',
    model_version VARCHAR(64) NOT NULL DEFAULT '',
    dependency_hash VARCHAR(64) NOT NULL DEFAULT '',
    status VARCHAR(24) NOT NULL,
    error_code VARCHAR(48) NOT NULL DEFAULT '',
    checks JSONB NOT NULL DEFAULT '[]',
    sample_rows INTEGER NOT NULL DEFAULT 0,
    sample_limit INTEGER NOT NULL DEFAULT 0,
    elapsed_ms BIGINT NOT NULL DEFAULT 0,
    requested_by VARCHAR(64) NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX idx_ontology_cq_runs_history ON ontology_cq_validation_runs(tenant_id, domain_id, cq_id, created_at DESC, id DESC);
