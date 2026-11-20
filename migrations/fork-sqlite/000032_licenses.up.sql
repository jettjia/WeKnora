-- 000032: 授权表——与 fork/000032 同语义的 sqlite 序列。
-- 类型归迁移管,AutoMigrate 只建 scratch 测试库。

CREATE TABLE IF NOT EXISTS licenses (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    license_id VARCHAR(64) NOT NULL UNIQUE,
    customer VARCHAR(256) NOT NULL DEFAULT '',
    machine_id_hash VARCHAR(64) NOT NULL DEFAULT '',
    payload TEXT NOT NULL,
    not_before TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    expires_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    status VARCHAR(32) NOT NULL DEFAULT 'active',
    installed_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    last_seen_max TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_licenses_expires_at ON licenses (expires_at);
