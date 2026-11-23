-- 000033: 列画像与度量基线——与 fork/000033 同语义的 sqlite 序列。
-- top_values 在 sqlite 序列存 JSON 文本(与 member_refs 同策略);
-- 类型归迁移管,AutoMigrate 只建 scratch 测试库。

CREATE TABLE IF NOT EXISTS ontology_column_profiles (
    tenant_id INTEGER NOT NULL,
    object_id VARCHAR(36) NOT NULL,
    attribute_id VARCHAR(36) NOT NULL,
    connection_id VARCHAR(36) NOT NULL,
    schema_name VARCHAR(128) NOT NULL DEFAULT '',
    table_name VARCHAR(128) NOT NULL DEFAULT '',
    column_name VARCHAR(128) NOT NULL DEFAULT '',
    profiled_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    status VARCHAR(16) NOT NULL DEFAULT 'ok',
    skip_reason VARCHAR(32) NOT NULL DEFAULT '',
    sample_rows INTEGER NOT NULL DEFAULT 0,
    total_estimate INTEGER,
    hit_rows INTEGER NOT NULL DEFAULT 0,
    distinct_in_sample INTEGER NOT NULL DEFAULT 0,
    truncated BOOLEAN NOT NULL DEFAULT 0,
    top_values TEXT NOT NULL DEFAULT '[]',
    others_count INTEGER NOT NULL DEFAULT 0,
    error TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (tenant_id, object_id, attribute_id)
);
CREATE INDEX IF NOT EXISTS idx_ontology_profile_tenant_time
    ON ontology_column_profiles(tenant_id, profiled_at DESC);

CREATE TABLE IF NOT EXISTS ontology_metric_baselines (
    tenant_id INTEGER NOT NULL,
    metric_id VARCHAR(36) NOT NULL,
    version_id VARCHAR(36) NOT NULL,
    value NUMERIC,
    row_count INTEGER NOT NULL DEFAULT 0,
    computed_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    status VARCHAR(16) NOT NULL DEFAULT 'ok',
    error TEXT NOT NULL DEFAULT '',
    meta TEXT NOT NULL DEFAULT '{}',
    PRIMARY KEY (tenant_id, metric_id, version_id)
);
CREATE INDEX IF NOT EXISTS idx_ontology_baseline_version
    ON ontology_metric_baselines(tenant_id, version_id);
