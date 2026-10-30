-- 000020: tenant-internal scene share links + schedule freshness fields.
-- Share tokens are stored as SHA-256 only and expire; a share never bypasses
-- authentication or the domain data grant, it only bypasses scene visibility.
-- A scheduled refresh probes bindings and stores a fingerprint, never rows.

CREATE TABLE IF NOT EXISTS twin_scene_shares (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id BIGINT NOT NULL DEFAULT 0,
    scene_id VARCHAR(36) NOT NULL,
    token_hash VARCHAR(64) NOT NULL,
    token_prefix VARCHAR(12) NOT NULL DEFAULT '',
    version_id VARCHAR(36) NOT NULL DEFAULT '',
    expires_at TIMESTAMPTZ NOT NULL,
    revoked_at TIMESTAMPTZ,
    last_access_at TIMESTAMPTZ,
    access_count BIGINT NOT NULL DEFAULT 0,
    created_by VARCHAR(64) NOT NULL DEFAULT '',
    created_is_admin BOOLEAN NOT NULL DEFAULT FALSE,
    created_at TIMESTAMPTZ
);
CREATE UNIQUE INDEX IF NOT EXISTS uq_twin_share_token ON twin_scene_shares(tenant_id, token_hash);
CREATE INDEX IF NOT EXISTS idx_twin_share_scene ON twin_scene_shares(tenant_id, scene_id, created_at DESC);

ALTER TABLE twin_scene_schedules ADD COLUMN IF NOT EXISTS created_by VARCHAR(64) NOT NULL DEFAULT '';
ALTER TABLE twin_scene_schedules ADD COLUMN IF NOT EXISTS last_status VARCHAR(16) NOT NULL DEFAULT 'never';
ALTER TABLE twin_scene_schedules ADD COLUMN IF NOT EXISTS last_error TEXT;
ALTER TABLE twin_scene_schedules ADD COLUMN IF NOT EXISTS last_data_hash VARCHAR(64) NOT NULL DEFAULT '';
ALTER TABLE twin_scene_schedules ADD COLUMN IF NOT EXISTS last_entities INTEGER NOT NULL DEFAULT 0;
ALTER TABLE twin_scene_schedules ADD COLUMN IF NOT EXISTS last_alarms INTEGER NOT NULL DEFAULT 0;
ALTER TABLE twin_scene_schedules ADD COLUMN IF NOT EXISTS last_duration_ms BIGINT NOT NULL DEFAULT 0;
ALTER TABLE twin_scene_schedules ADD COLUMN IF NOT EXISTS last_change_at TIMESTAMPTZ;
ALTER TABLE twin_scene_schedules ADD COLUMN IF NOT EXISTS run_count BIGINT NOT NULL DEFAULT 0;
CREATE INDEX IF NOT EXISTS idx_twin_schedule_due ON twin_scene_schedules(next_run_at) WHERE enabled;