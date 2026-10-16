-- 000014 回滚:vector 列还原 JSONB(vector 文本格式 [1.0,2.0] 本身即合法 JSON)。
DROP INDEX IF EXISTS idx_ont_emb_vec_hnsw;
ALTER TABLE ontology_embeddings
    ALTER COLUMN vector TYPE jsonb
    USING vector::text::jsonb;
