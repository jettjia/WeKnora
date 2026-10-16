-- 000014: no-op。pgvector 列类型归一化仅适用于 PostgreSQL(fork/000014);
-- SQLite 无 pgvector,ontology_embeddings 继续以 JSON 文本存向量、Go 侧暴力余弦,
-- 本文件仅保持 fork 与 fork-sqlite 双序列编号对齐。
SELECT 1;
