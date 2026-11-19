-- 000028: 能力问题去重 + (tenant_id, domain_id, question_norm) 唯一约束。
--
-- 背景：验收脚本重跑与数据集导入反复 POST /ontology/cqs 且无 upsert，同域
-- 同文的问题被重复登记（实测 44 条仅 11 条唯一），能力报告的覆盖率因此失真。
--
-- 本迁移：
--   1) 删除重复行：规范化文本（lower+trim）相同视为同一问题，保留
--      created_at 最早的一条（同刻取 id 较小者）；
--   2) 新增 question_norm 列并回填，规范化规则与写入侧 cqNormalize 一致
--      （lower(trim(question))），两处不要单改一边；
--   3) 建唯一索引兜底并发。Engine.CreateCQ/UpdateCQ 同步做幂等与冲突拒绝。

DELETE FROM ontology_competency_questions
WHERE id IN (
    SELECT a.id
    FROM ontology_competency_questions a
    JOIN ontology_competency_questions b
      ON a.tenant_id = b.tenant_id
     AND a.domain_id = b.domain_id
     AND LOWER(TRIM(a.question)) = LOWER(TRIM(b.question))
     AND (a.created_at > b.created_at OR (a.created_at = b.created_at AND a.id > b.id))
);

ALTER TABLE ontology_competency_questions ADD COLUMN IF NOT EXISTS question_norm TEXT NOT NULL DEFAULT '';

UPDATE ontology_competency_questions SET question_norm = LOWER(TRIM(question));

CREATE UNIQUE INDEX IF NOT EXISTS idx_ont_cq_norm
    ON ontology_competency_questions(tenant_id, domain_id, question_norm);
