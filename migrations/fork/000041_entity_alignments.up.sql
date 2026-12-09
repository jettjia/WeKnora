-- semantica 实体对齐候选与人工决策队列。
-- scores 是粗粒度事实;敏感属性在 BFF 组装实体输入前已被排除。
CREATE TABLE ontology_entity_alignments (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id BIGINT NOT NULL,
    domain_id VARCHAR(36) NOT NULL,
    domain_name VARCHAR(128) NOT NULL DEFAULT '',
    keep_object_id VARCHAR(36) NOT NULL,
    merge_object_id VARCHAR(36) NOT NULL,
    keep_object_name VARCHAR(128) NOT NULL DEFAULT '',
    merge_object_name VARCHAR(128) NOT NULL DEFAULT '',
    similarity DOUBLE PRECISION NOT NULL DEFAULT 0,
    confidence DOUBLE PRECISION NOT NULL DEFAULT 0,
    reasons JSONB NOT NULL DEFAULT '[]'::jsonb,
    status VARCHAR(16) NOT NULL DEFAULT 'candidate',
    adopted_by VARCHAR(64) NOT NULL DEFAULT '',
    adopted_at TIMESTAMP NULL,
    rejected_by VARCHAR(64) NOT NULL DEFAULT '',
    rejected_at TIMESTAMP NULL,
    created_at TIMESTAMP NOT NULL,
    updated_at TIMESTAMP NOT NULL,
    CONSTRAINT uq_ont_entity_align_pair UNIQUE (tenant_id, keep_object_id, merge_object_id)
);
CREATE INDEX idx_ont_entity_align_tenant_status ON ontology_entity_alignments (tenant_id, status);
CREATE INDEX idx_ont_entity_align_tenant_domain ON ontology_entity_alignments (tenant_id, domain_id);
