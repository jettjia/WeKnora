-- 问数回收建议队列:把从 ontology_question_log 推导出的建议落库,
-- 保留处理状态/处理人/备注,支持管理员后续回顾与长期收割。
CREATE TABLE ontology_harvest_suggestions (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id BIGINT NOT NULL,
    fingerprint VARCHAR(64) NOT NULL,
    suggestion_type VARCHAR(32) NOT NULL,
    question TEXT NOT NULL DEFAULT '',
    search_term TEXT NOT NULL DEFAULT '',
    object_id VARCHAR(36) NOT NULL DEFAULT '',
    domain_ids TEXT NOT NULL DEFAULT '[]',
    error_code VARCHAR(64) NOT NULL DEFAULT '',
    count INTEGER NOT NULL DEFAULT 0,
    status VARCHAR(16) NOT NULL DEFAULT 'pending',
    note TEXT NOT NULL DEFAULT '',
    first_seen_at TIMESTAMP NOT NULL,
    last_seen_at TIMESTAMP NOT NULL,
    handled_at TIMESTAMP NULL,
    handled_by VARCHAR(64) NOT NULL DEFAULT '',
    created_at TIMESTAMP NOT NULL,
    updated_at TIMESTAMP NOT NULL,
    CONSTRAINT uq_ont_harvest_suggestion_fingerprint UNIQUE (tenant_id, fingerprint)
);
CREATE INDEX idx_ont_harvest_suggestion_tenant_status ON ontology_harvest_suggestions (tenant_id, status);
CREATE INDEX idx_ont_harvest_suggestion_tenant_last_seen ON ontology_harvest_suggestions (tenant_id, last_seen_at DESC);
CREATE INDEX idx_ont_harvest_suggestion_tenant_type ON ontology_harvest_suggestions (tenant_id, suggestion_type);
