-- 000028 的 down 只回滚结构：被删除的重复行与回填的规范化文本无法可靠还原
-- （删了哪些重复无从得知），需要回退时请从升级前的备份恢复该表。
DROP INDEX IF EXISTS idx_ont_cq_norm;
ALTER TABLE ontology_competency_questions DROP COLUMN IF EXISTS question_norm;
