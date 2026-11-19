-- 000030: 能力问题规范化升级 + 按新规则重算去重。
--
-- 背景（2026-11-19 F 批次验收）：000028 的规范化只有 lower+trim，同义变体
-- （多空格、全角标点、无空格）仍会各自新建，用户手输与 LLM 生成的 CQ 会
-- 重新长出重复。
--
-- 本迁移把规范化升级为：lower + 全角标点归一半角 + 去全部空白，与写入侧
-- cqNormalize 同一规则（两处不要单改一边）：
--   1) 按新规则删除重复行（保留 created_at 最早的一条）；
--   2) 重算全部行的 question_norm。
-- 000028 建的唯一索引 (tenant_id, domain_id, question_norm) 保持不变；
-- 先删后填，保证 UPDATE 不撞索引。

DELETE FROM ontology_competency_questions
WHERE id IN (
    SELECT a.id
    FROM ontology_competency_questions a
    JOIN ontology_competency_questions b
      ON a.tenant_id = b.tenant_id
     AND a.domain_id = b.domain_id
     AND regexp_replace(translate(lower(btrim(a.question)), '，？！：；（）、　', ',?!:;(), '), '\s', '', 'g')
       = regexp_replace(translate(lower(btrim(b.question)), '，？！：；（）、　', ',?!:;(), '), '\s', '', 'g')
     AND (a.created_at > b.created_at OR (a.created_at = b.created_at AND a.id > b.id))
);

UPDATE ontology_competency_questions
SET question_norm = regexp_replace(translate(lower(btrim(question)), '，？！：；（）、　', ',?!:;(), '), '\s', '', 'g');
