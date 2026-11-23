-- 000033: 语义层可证伪地基(工程计划 v4 P0-G1/G4,docs/design/ontology-platform-refactor-plan.md)。
--
-- 设计决定:
--   - 列画像只存聚合事实(distinct/命中率/top 值),永不存行数据;
--     掩码属性在应用层直接跳过(status='skipped'),原始值不落库。
--   - top_values 单值 ≤64 字符,长值并入 others_count;单次扫描同时产出
--     值域与命中率,消除双 LIMIT 子集不一致。
--   - 画像是异步产物(asynq):发布只消费新鲜画像(应用层按 profiled_at 过滤),
--     无新鲜画像时相关门禁降级,不许拿陈旧画像硬拦。
--   - 度量基线 = 发布期直连真值(声明口径的机械直译),供发布后异步校验
--     (真实身份走治理链路比对)与平台级 semantic-tests 使用;value 可为 NULL。

CREATE TABLE IF NOT EXISTS ontology_column_profiles (
    tenant_id BIGINT NOT NULL,
    object_id VARCHAR(36) NOT NULL,
    attribute_id VARCHAR(36) NOT NULL,
    connection_id VARCHAR(36) NOT NULL,
    schema_name VARCHAR(128) NOT NULL DEFAULT '',
    table_name VARCHAR(128) NOT NULL DEFAULT '',
    column_name VARCHAR(128) NOT NULL DEFAULT '',
    profiled_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    status VARCHAR(16) NOT NULL DEFAULT 'ok',
    skip_reason VARCHAR(32) NOT NULL DEFAULT '',
    sample_rows BIGINT NOT NULL DEFAULT 0,
    total_estimate BIGINT,
    hit_rows BIGINT NOT NULL DEFAULT 0,
    distinct_in_sample INTEGER NOT NULL DEFAULT 0,
    truncated BOOLEAN NOT NULL DEFAULT FALSE,
    top_values JSONB NOT NULL DEFAULT '[]'::jsonb,
    others_count BIGINT NOT NULL DEFAULT 0,
    error TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (tenant_id, object_id, attribute_id)
);
CREATE INDEX IF NOT EXISTS idx_ontology_profile_tenant_time
    ON ontology_column_profiles(tenant_id, profiled_at DESC);

CREATE TABLE IF NOT EXISTS ontology_metric_baselines (
    tenant_id BIGINT NOT NULL,
    metric_id VARCHAR(36) NOT NULL,
    version_id VARCHAR(36) NOT NULL,
    value NUMERIC,
    row_count BIGINT NOT NULL DEFAULT 0,
    computed_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    status VARCHAR(16) NOT NULL DEFAULT 'ok',
    error TEXT NOT NULL DEFAULT '',
    meta JSONB NOT NULL DEFAULT '{}'::jsonb,
    PRIMARY KEY (tenant_id, metric_id, version_id)
);
CREATE INDEX IF NOT EXISTS idx_ontology_baseline_version
    ON ontology_metric_baselines(tenant_id, version_id);
