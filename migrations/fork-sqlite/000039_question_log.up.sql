CREATE TABLE ontology_question_log (
    id TEXT PRIMARY KEY,
    tenant_id INTEGER NOT NULL,
    user_id TEXT NOT NULL DEFAULT '',
    session_id TEXT NOT NULL DEFAULT '',
    tool TEXT NOT NULL,
    question TEXT NOT NULL DEFAULT '',
    search_term TEXT NOT NULL DEFAULT '',
    kind TEXT NOT NULL DEFAULT '',
    object_id TEXT NOT NULL DEFAULT '',
    metric_ids TEXT NOT NULL DEFAULT '[]',
    attribute_ids TEXT NOT NULL DEFAULT '[]',
    domain_ids TEXT NOT NULL DEFAULT '[]',
    model_version_id TEXT NOT NULL DEFAULT '',
    ok BOOLEAN NOT NULL DEFAULT 1,
    error_code TEXT NOT NULL DEFAULT '',
    rows_returned INTEGER NOT NULL DEFAULT 0,
    duration_ms INTEGER NOT NULL DEFAULT 0,
    created_at TIMESTAMP NOT NULL
);
CREATE INDEX idx_ont_question_log_tenant_time ON ontology_question_log (tenant_id, created_at DESC);
CREATE INDEX idx_ont_question_log_tenant_object ON ontology_question_log (tenant_id, object_id, created_at DESC);
CREATE INDEX idx_ont_question_log_tenant_error ON ontology_question_log (tenant_id, error_code, created_at DESC);
