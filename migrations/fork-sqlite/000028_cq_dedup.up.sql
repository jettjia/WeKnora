-- 000028: 能力问题去重 + (tenant_id, domain_id, question_norm) 唯一约束。
-- 与 fork/000028 同一语义的 sqlite 序列；规范化规则与写入侧 cqNormalize
-- （lower(trim(question))）保持一致，两处不要单改一边。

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

ALTER TABLE ontology_competency_questions ADD COLUMN question_norm TEXT NOT NULL DEFAULT '';

UPDATE ontology_competency_questions SET question_norm = LOWER(TRIM(question));

CREATE UNIQUE INDEX IF NOT EXISTS idx_ont_cq_norm
    ON ontology_competency_questions(tenant_id, domain_id, question_norm);
