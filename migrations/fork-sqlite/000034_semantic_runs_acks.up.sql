-- 000034: 画像台账 + 警告确认台账——与 fork/000034 同语义的 sqlite 序列。
-- sqlite 不校验 VARCHAR 长度,基线 status 列无需 ALTER。

CREATE TABLE IF NOT EXISTS ontology_profile_runs (
    tenant_id INTEGER NOT NULL,
    object_id VARCHAR(36) NOT NULL,
    status VARCHAR(16) NOT NULL DEFAULT 'ok',
    reason VARCHAR(64) NOT NULL DEFAULT '',
    attr_total INTEGER NOT NULL DEFAULT 0,
    attr_ok INTEGER NOT NULL DEFAULT 0,
    attr_err INTEGER NOT NULL DEFAULT 0,
    attr_skipped INTEGER NOT NULL DEFAULT 0,
    profiled_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    error TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (tenant_id, object_id)
);
CREATE INDEX IF NOT EXISTS idx_ontology_profile_runs_time
    ON ontology_profile_runs(tenant_id, profiled_at DESC);

CREATE TABLE IF NOT EXISTS ontology_warning_acks (
    tenant_id INTEGER NOT NULL,
    snapshot_hash VARCHAR(64) NOT NULL,
    fingerprint VARCHAR(64) NOT NULL,
    acknowledged_by VARCHAR(128) NOT NULL DEFAULT '',
    acknowledged_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (tenant_id, snapshot_hash, fingerprint)
);
