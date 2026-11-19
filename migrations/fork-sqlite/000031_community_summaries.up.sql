-- 000031: 社区摘要(GraphRAG spike)——与 fork/000031 同语义的 sqlite 序列。
-- member_refs 在 sqlite 序列存 JSON 文本,与 OntologyEmbedding.vector 同策略:
-- 类型归迁移管,AutoMigrate 只建 scratch 测试库。

CREATE TABLE IF NOT EXISTS ontology_community_summaries (
    tenant_id INTEGER NOT NULL,
    version_id VARCHAR(36) NOT NULL,
    domain_id VARCHAR(36) NOT NULL,
    community_id VARCHAR(16) NOT NULL,
    member_count INTEGER NOT NULL DEFAULT 0,
    member_refs TEXT NOT NULL DEFAULT '[]',
    summary TEXT NOT NULL DEFAULT '',
    model VARCHAR(128) NOT NULL DEFAULT 'extractive',
    built_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (tenant_id, version_id, domain_id, community_id)
);
CREATE INDEX IF NOT EXISTS idx_ontology_community_version
    ON ontology_community_summaries(tenant_id, version_id);
CREATE INDEX IF NOT EXISTS idx_ontology_community_domain
    ON ontology_community_summaries(tenant_id, version_id, domain_id);
