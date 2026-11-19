-- 000028 的 down 只回滚结构：被删除的重复行无法可靠还原，需要回退时请从
-- 升级前的备份恢复该表。
DROP INDEX IF EXISTS idx_ont_cq_norm;
ALTER TABLE ontology_competency_questions DROP COLUMN question_norm;
