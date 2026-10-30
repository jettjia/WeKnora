-- 000018: AI 数字孪生企业级生命周期 — Scene Spec / Version / Run / Review / ACL / Schedule。
-- 000017 created twin_scenes for the first-cut product. This migration evolves it
-- without dropping the table: legacy prompt/skills/spec/html columns stay in
-- place but are no longer written by the server.

ALTER TABLE twin_scenes ADD COLUMN IF NOT EXISTS current_version_id VARCHAR(36);
CREATE INDEX IF NOT EXISTS idx_twin_scene_current_version ON twin_scenes(current_version_id);

CREATE TABLE IF NOT EXISTS twin_scene_versions (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id BIGINT NOT NULL DEFAULT 0,
    scene_id VARCHAR(36) NOT NULL,
    version_no INTEGER NOT NULL,
    status VARCHAR(16) NOT NULL DEFAULT 'candidate',
    mode VARCHAR(16) NOT NULL DEFAULT 'spec',
    spec JSONB,
    spec_schema_version VARCHAR(16) NOT NULL DEFAULT '',
    renderer_name VARCHAR(64) NOT NULL DEFAULT 'twin-renderer',
    renderer_version VARCHAR(32) NOT NULL DEFAULT '1.0.0',
    html TEXT,
    html_sha256 VARCHAR(64) NOT NULL DEFAULT '',
    prompt TEXT,
    agent_id VARCHAR(64) NOT NULL DEFAULT '',
    agent_name VARCHAR(128) NOT NULL DEFAULT '',
    model_id VARCHAR(128) NOT NULL DEFAULT '',
    model_params JSONB,
    skills JSONB,
    ontology_version VARCHAR(64) NOT NULL DEFAULT '',
    data_scope JSONB,
    stats JSONB,
    data_as_of TIMESTAMPTZ,
    generation_run_id VARCHAR(36) NOT NULL DEFAULT '',
    artifact_session_id VARCHAR(36) NOT NULL DEFAULT '',
    artifact_message_id VARCHAR(36) NOT NULL DEFAULT '',
    artifact_index INTEGER NOT NULL DEFAULT -1,
    artifact_handle VARCHAR(256) NOT NULL DEFAULT '',
    artifact_sha256 VARCHAR(64) NOT NULL DEFAULT '',
    artifact_file_name VARCHAR(255) NOT NULL DEFAULT '',
    artifact_size BIGINT NOT NULL DEFAULT 0,
    created_by VARCHAR(64) NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ,
    published_at TIMESTAMPTZ,
    published_by VARCHAR(64) NOT NULL DEFAULT ''
);
CREATE UNIQUE INDEX IF NOT EXISTS uq_twin_version_scene_no ON twin_scene_versions(tenant_id, scene_id, version_no);
CREATE INDEX IF NOT EXISTS idx_twin_version_scene ON twin_scene_versions(tenant_id, scene_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_twin_version_status ON twin_scene_versions(tenant_id, status);

CREATE TABLE IF NOT EXISTS twin_generation_runs (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id BIGINT NOT NULL DEFAULT 0,
    scene_id VARCHAR(36) NOT NULL,
    domain_id VARCHAR(36) NOT NULL DEFAULT '',
    agent_id VARCHAR(64) NOT NULL DEFAULT '',
    session_id VARCHAR(36) NOT NULL DEFAULT '',
    message_id VARCHAR(36) NOT NULL DEFAULT '',
    mode VARCHAR(16) NOT NULL DEFAULT 'spec',
    prompt TEXT,
    skills JSONB,
    status VARCHAR(16) NOT NULL DEFAULT 'running',
    error TEXT,
    usage JSONB,
    idempotency_key VARCHAR(64) NOT NULL DEFAULT '',
    artifact_index INTEGER NOT NULL DEFAULT -1,
    started_at TIMESTAMPTZ,
    finished_at TIMESTAMPTZ,
    created_by VARCHAR(64) NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ,
    updated_at TIMESTAMPTZ
);
CREATE UNIQUE INDEX IF NOT EXISTS uq_twin_run_idempotency ON twin_generation_runs(tenant_id, idempotency_key) WHERE idempotency_key <> '';
CREATE INDEX IF NOT EXISTS idx_twin_run_scene ON twin_generation_runs(tenant_id, scene_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_twin_run_status ON twin_generation_runs(tenant_id, status);

CREATE TABLE IF NOT EXISTS twin_scene_reviews (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id BIGINT NOT NULL DEFAULT 0,
    scene_id VARCHAR(36) NOT NULL,
    version_id VARCHAR(36) NOT NULL,
    action VARCHAR(16) NOT NULL,
    comment TEXT,
    reviewer_id VARCHAR(64) NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS idx_twin_review_version ON twin_scene_reviews(tenant_id, version_id, created_at);

CREATE TABLE IF NOT EXISTS twin_scene_permissions (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id BIGINT NOT NULL DEFAULT 0,
    scene_id VARCHAR(36) NOT NULL,
    subject_type VARCHAR(16) NOT NULL DEFAULT 'user',
    subject_id VARCHAR(128) NOT NULL DEFAULT '',
    role VARCHAR(16) NOT NULL DEFAULT 'viewer',
    created_at TIMESTAMPTZ
);
CREATE UNIQUE INDEX IF NOT EXISTS uq_twin_scene_permission ON twin_scene_permissions(tenant_id, scene_id, subject_type, subject_id);

CREATE TABLE IF NOT EXISTS twin_scene_schedules (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id BIGINT NOT NULL DEFAULT 0,
    scene_id VARCHAR(36) NOT NULL,
    cron VARCHAR(64) NOT NULL DEFAULT '',
    refresh_mode VARCHAR(16) NOT NULL DEFAULT 'data',
    enabled BOOLEAN NOT NULL DEFAULT TRUE,
    last_run_at TIMESTAMPTZ,
    next_run_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ,
    updated_at TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS idx_twin_schedule_scene ON twin_scene_schedules(tenant_id, scene_id);