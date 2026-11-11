-- 000027 的 down 只做占位：规范化是单向的语义收紧。
-- 原始拼写（number / datetime / 空）无法从 canonical 值可靠还原
-- （decimal 也可能本来就是 decimal），因此不伪造回滚。
-- 需要回退时请从升级前的备份恢复 ontology_attributes。
SELECT 1;