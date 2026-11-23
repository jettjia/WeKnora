-- 000034 down:移除画像台账与警告确认台账,基线状态列宽还原。

DROP TABLE IF EXISTS ontology_warning_acks;
DROP TABLE IF EXISTS ontology_profile_runs;
ALTER TABLE ontology_metric_baselines ALTER COLUMN status TYPE VARCHAR(16);
