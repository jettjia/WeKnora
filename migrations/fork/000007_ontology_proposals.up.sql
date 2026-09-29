-- 000007_ontology_proposals.up.sql — 提案评审（postgres）
-- 三态版本模型的提案环节：草稿区变更集 → 提案(diff+影响面+SHACL 预检) → 评审 → 发布/驳回。

CREATE TABLE IF NOT EXISTS ontology_proposals (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id BIGINT NOT NULL DEFAULT 0,
    title VARCHAR(255) NOT NULL,
    status VARCHAR(16) NOT NULL DEFAULT 'proposed',
    changes JSONB,
    impact JSONB,
    shacl_preflight JSONB,
    source VARCHAR(16) NOT NULL DEFAULT 'manual',
    submitted_by VARCHAR(64) DEFAULT '',
    reviewed_by VARCHAR(64) DEFAULT '',
    created_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_ontology_proposals_tenant ON ontology_proposals(tenant_id);
CREATE INDEX IF NOT EXISTS idx_ontology_proposals_status ON ontology_proposals(status);
