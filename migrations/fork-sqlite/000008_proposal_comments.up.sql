-- 000008: 提案评论(§5.3.2 评审评论) — sqlite 方言
CREATE TABLE IF NOT EXISTS ontology_proposal_comments (
    id VARCHAR(36) NOT NULL PRIMARY KEY,
    tenant_id BIGINT NOT NULL DEFAULT 0,
    proposal_id VARCHAR(36) NOT NULL DEFAULT '',
    user_id VARCHAR(64) DEFAULT '',
    user_name VARCHAR(128) DEFAULT '',
    content TEXT,
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_ont_pcomment_tenant ON ontology_proposal_comments (tenant_id);
CREATE INDEX IF NOT EXISTS idx_ont_pcomment_proposal ON ontology_proposal_comments (proposal_id);
