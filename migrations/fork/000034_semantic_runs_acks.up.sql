-- 000034: P0 验收修订(2026-11-23 外部验收 B1/B2/B4)。
--
-- 设计决定:
--   - ontology_profile_runs:画像的对象级台账。预算按对象计(不再按画像行计,
--     旧行为曾把 47 个映射对象饿到只剩 9 个且完全静默);每次画像尝试都落
--     status/reason(never silent),门禁据此区分「画像不适用」与「覆盖缺口」。
--   - ontology_warning_acks:语义口径警告确认按 (tenant, snapshot_hash,
--     fingerprint) 持久化——同快照重复发布不再重复索要确认;快照或底层事实
--     变化后指纹轮换,确认自然失效。确认者进台账,审计流照旧。
--   - ontology_metric_baselines.status 加宽到 VARCHAR(32):新增
--     zero_scope_suspect(口径作用域聚合为 0/空而物理表有行,交人复核)。

CREATE TABLE IF NOT EXISTS ontology_profile_runs (
    tenant_id BIGINT NOT NULL,
    object_id VARCHAR(36) NOT NULL,
    status VARCHAR(16) NOT NULL DEFAULT 'ok',
    reason VARCHAR(64) NOT NULL DEFAULT '',
    attr_total INTEGER NOT NULL DEFAULT 0,
    attr_ok INTEGER NOT NULL DEFAULT 0,
    attr_err INTEGER NOT NULL DEFAULT 0,
    attr_skipped INTEGER NOT NULL DEFAULT 0,
    profiled_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    error TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (tenant_id, object_id)
);
CREATE INDEX IF NOT EXISTS idx_ontology_profile_runs_time
    ON ontology_profile_runs(tenant_id, profiled_at DESC);

CREATE TABLE IF NOT EXISTS ontology_warning_acks (
    tenant_id BIGINT NOT NULL,
    snapshot_hash VARCHAR(64) NOT NULL,
    fingerprint VARCHAR(64) NOT NULL,
    acknowledged_by VARCHAR(128) NOT NULL DEFAULT '',
    acknowledged_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (tenant_id, snapshot_hash, fingerprint)
);

ALTER TABLE ontology_metric_baselines ALTER COLUMN status TYPE VARCHAR(32);
