-- 000031 down:删除社区摘要表。行可由任意版本快照确定性重建
-- (抽取式摘要零外部依赖),无需保留历史。
DROP TABLE IF EXISTS ontology_community_summaries;
