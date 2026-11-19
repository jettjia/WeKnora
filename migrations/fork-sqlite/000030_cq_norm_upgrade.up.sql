-- 000030: 能力问题规范化升级（与 fork/000030 同语义的 sqlite 序列）。
-- 规范化 = lower + 全角标点归一半角 + 去空格，与写入侧 cqNormalize 同一规则。

DELETE FROM ontology_competency_questions
WHERE id IN (
    SELECT a.id
    FROM ontology_competency_questions a
    JOIN ontology_competency_questions b
      ON a.tenant_id = b.tenant_id
     AND a.domain_id = b.domain_id
     AND REPLACE(REPLACE(REPLACE(REPLACE(REPLACE(REPLACE(REPLACE(REPLACE(REPLACE(
             REPLACE(LOWER(TRIM(a.question)),'，',','),'？','?'),'！','!'),'：',':'),'；',';'),
             '（','('),'）',')'),'、',','),'　',' '),' ','')
       = REPLACE(REPLACE(REPLACE(REPLACE(REPLACE(REPLACE(REPLACE(REPLACE(REPLACE(
             REPLACE(LOWER(TRIM(b.question)),'，',','),'？','?'),'！','!'),'：',':'),'；',';'),
             '（','('),'）',')'),'、',','),'　',' '),' ','')
     AND (a.created_at > b.created_at OR (a.created_at = b.created_at AND a.id > b.id))
);

UPDATE ontology_competency_questions
SET question_norm = REPLACE(REPLACE(REPLACE(REPLACE(REPLACE(REPLACE(REPLACE(REPLACE(REPLACE(
        REPLACE(LOWER(TRIM(question)),'，',','),'？','?'),'！','!'),'：',':'),'；',';'),
        '（','('),'）',')'),'、',','),'　',' '),' ','');
