-- 000031: GraphRAG 社区摘要(spike L 批,评审稿 2026-11-19)。
--
-- 设计决定:
--   - 发布快照不可变 ⇒ 社区索引是 (tenant_id, version_id) 的纯函数,
--     应用侧全量 delete+insert 重建,不做增量;社区 ID 只在单次构建内稳定。
--   - 按域聚类:行携带 domain_id,检索端按域授权裁剪;不做跨域社区。
--   - 摘要两级:model 列区分 extractive(内置确定性摘要,零 LLM 成本)与
--     LLM 升级(应用层注入 summarizer,失败保留 extractive 文本)。
--   - 成员引用只含发布稳定 ID 与名称,不含物理绑定或行级数据。

CREATE TABLE IF NOT EXISTS ontology_community_summaries (
    tenant_id BIGINT NOT NULL,
    version_id VARCHAR(36) NOT NULL,
    domain_id VARCHAR(36) NOT NULL,
    community_id VARCHAR(16) NOT NULL,
    member_count INTEGER NOT NULL DEFAULT 0,
    member_refs JSONB NOT NULL DEFAULT '[]'::jsonb,
    summary TEXT NOT NULL DEFAULT '',
    model VARCHAR(128) NOT NULL DEFAULT 'extractive',
    built_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (tenant_id, version_id, domain_id, community_id)
);
CREATE INDEX IF NOT EXISTS idx_ontology_community_version
    ON ontology_community_summaries(tenant_id, version_id);
CREATE INDEX IF NOT EXISTS idx_ontology_community_domain
    ON ontology_community_summaries(tenant_id, version_id, domain_id);
