-- 000012: 本体要素语义索引(语义召回批次A) — sqlite 方言
CREATE TABLE IF NOT EXISTS ontology_embeddings (
    tenant_id INTEGER NOT NULL DEFAULT 0,
    element_type VARCHAR(16) NOT NULL DEFAULT '',
    element_id VARCHAR(64) NOT NULL DEFAULT '',
    domain_id VARCHAR(36) NOT NULL DEFAULT '',
    name VARCHAR(255) DEFAULT '',
    text TEXT DEFAULT '',
    vector TEXT,
    model VARCHAR(128) DEFAULT '',
    built_at DATETIME,
    PRIMARY KEY (tenant_id, element_type, element_id)
);
CREATE INDEX IF NOT EXISTS idx_ont_emb_domain ON ontology_embeddings(tenant_id, domain_id);
