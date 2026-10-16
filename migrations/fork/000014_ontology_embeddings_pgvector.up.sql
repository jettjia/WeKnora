-- 000014: ontology_embeddings 归一化到 pgvector(外部评价改进项)。
-- 前提:vector extension 已由上游 versioned 000002 在主库启用(ParadeDB 镜像内置 0.8.1)。
-- 设计:
--   - 列不带 typmod:维度跟随嵌入模型(记录在 model 列),多租户多模型互不干扰
--     (上游知识库链路同样以表达式索引支持多维度,见 versioned 000002 的 halfvec(3584)/halfvec(798))
--   - HNSW 表达式索引按当前数据的统一维度建立(与上游同款选型,中小数据集优于 ivfflat);
--     若存在混合维度(模型切换过渡期)则跳过建索引,检索自动回退 Go 侧暴力余弦
--   - fork-sqlite 无 pgvector:以 no-op 000014 保持双序列编号对齐,SQLite 继续 JSON+Go 回退路径
ALTER TABLE ontology_embeddings
    ALTER COLUMN vector TYPE vector
    USING regexp_replace(vector::text, '\s+', '', 'g')::vector;

DO $$
DECLARE
    dims int;
BEGIN
    SELECT count(DISTINCT vector_dims(vector)) INTO dims
    FROM ontology_embeddings WHERE vector IS NOT NULL;
    IF dims = 1 THEN
        EXECUTE format(
            'CREATE INDEX IF NOT EXISTS idx_ont_emb_vec_hnsw ON ontology_embeddings
             USING hnsw ((vector::vector(%s)) vector_cosine_ops)',
            (SELECT vector_dims(vector) FROM ontology_embeddings WHERE vector IS NOT NULL LIMIT 1));
    END IF;
END $$;
