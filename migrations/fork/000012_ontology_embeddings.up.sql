-- 000012: 本体要素语义索引(语义召回批次A)——要素文本的向量。
-- 惰性重建:要素表 MAX(updated_at) > MAX(built_at) 时全量重嵌。
-- 复用应用层嵌入模型(知识库同款);向量 JSONB 存 []float32,余弦在 Go 侧暴力计算(要素量级数百)。
CREATE TABLE IF NOT EXISTS ontology_embeddings (
    tenant_id BIGINT NOT NULL DEFAULT 0,
    element_type VARCHAR(16) NOT NULL DEFAULT '',
    element_id VARCHAR(64) NOT NULL DEFAULT '',
    domain_id VARCHAR(36) NOT NULL DEFAULT '',
    name VARCHAR(255) DEFAULT '',
    text TEXT DEFAULT '',
    vector JSONB,
    model VARCHAR(128) DEFAULT '',
    built_at TIMESTAMPTZ,
    PRIMARY KEY (tenant_id, element_type, element_id)
);
CREATE INDEX IF NOT EXISTS idx_ont_emb_domain ON ontology_embeddings(tenant_id, domain_id);
