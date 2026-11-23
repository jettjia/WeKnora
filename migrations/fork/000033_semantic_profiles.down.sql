-- 000033 down:删除画像与基线表。两者皆可由源库+发布快照确定性重建
-- (画像异步任务/基线在发布期重算),无需保留历史。
DROP TABLE IF EXISTS ontology_metric_baselines;
DROP TABLE IF EXISTS ontology_column_profiles;
