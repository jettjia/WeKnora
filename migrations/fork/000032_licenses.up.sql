-- 000032: 私有化部署授权表（License Gate）。
--
-- 设计决定:
--   - 单行活跃授权语义:Import 走事务替换(先清后插),Status 取 installed_at
--     最新一条;历史授权不留存——授权码本身在交付方手里可重新签发。
--   - payload 存授权码原文(Ed25519 验签通过的 base64 段),签名校验在应用层,
--     DB 只做持久化;机器指纹与时间窗冗余成列,便于运维直接 SQL 巡检。
--   - last_seen_max 记录"见过的最大时钟",应用层每小时推进一次;当前时间
--     早于它 24h 以上判定时钟回拨并锁死(防客户改表时间续期)。
--   - 无授权(表空)系统保持锁死:登录/全部 API/后台任务均被门禁拦截,
--     数据完整保留,导入授权后原样恢复。

CREATE TABLE IF NOT EXISTS licenses (
    id BIGSERIAL PRIMARY KEY,
    license_id VARCHAR(64) NOT NULL UNIQUE,
    customer VARCHAR(256) NOT NULL DEFAULT '',
    machine_id_hash VARCHAR(64) NOT NULL DEFAULT '',
    payload TEXT NOT NULL,
    not_before TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    expires_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    status VARCHAR(32) NOT NULL DEFAULT 'active',
    installed_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    last_seen_max TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_licenses_expires_at ON licenses (expires_at);
