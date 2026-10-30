-- 000018: AI 数字孪生企业级生命周期（sqlite 方言）。
-- 000017 的 twin_scenes 保留;新增 current_version_id 与生命周期表。

ALTER TABLE twin_scenes ADD COLUMN current_version_id VARCHAR(36);
CREATE INDEX IF NOT EXISTS idx_twin_scene_current_version ON twin_scenes(current_version_id);

CREATE TABLE IF NOT EXISTS twin_scene_versions (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id INTEGER NOT NULL DEFAULT 0,
    scene_id VARCHAR(36) NOT NULL,
    version_no INTEGER NOT NULL,
    status VARCHAR(16) NOT NULL DEFAULT 'candidate',
    mode VARCHAR(16) NOT NULL DEFAULT 'spec',
    spec TEXT,
    spec_schema_version VARCHAR(16) NOT NULL DEFAULT '',
    renderer_name VARCHAR(64) NOT NULL DEFAULT 'twin-renderer',
    renderer_version VARCHAR(32) NOT NULL DEFAULT '1.0.0',
    html TEXT,
    html_sha256 VARCHAR(64) NOT NULL DEFAULT '',
    prompt TEXT,
    agent_id VARCHAR(64) NOT NULL DEFAULT '',
    agent_name VARCHAR(128) NOT NULL DEFAULT '',
    model_id VARCHAR(128) NOT NULL DEFAULT '',
    model_params TEXT,
    skills TEXT,
    ontology_version VARCHAR(64) NOT NULL DEFAULT '',
    data_scope TEXT,
    stats TEXT,
    data_as_of DATETIME,
    generation_run_id VARCHAR(36) NOT NULL DEFAULT '',
    artifact_session_id VARCHAR(36) NOT NULL DEFAULT '',
    artifact_message_id VARCHAR(36) NOT NULL DEFAULT '',
    artifact_index INTEGER NOT NULL DEFAULT -1,
    artifact_handle VARCHAR(256) NOT NULL DEFAULT '',
    artifact_sha256 VARCHAR(64) NOT NULL DEFAULT '',
    artifact_file_name VARCHAR(255) NOT NULL DEFAULT '',
    artifact_size INTEGER NOT NULL DEFAULT 0,
    created_by VARCHAR(64) NOT NULL DEFAULT '',
    created_at DATETIME,
    published_at DATETIME,
    published_by VARCHAR(64) NOT NULL DEFAULT ''
);
CREATE UNIQUE INDEX IF NOT EXISTS uq_twin_version_scene_no ON twin_scene_versions(tenant_id, scene_id, version_no);
CREATE INDEX IF NOT EXISTS idx_twin_version_scene ON twin_scene_versions(tenant_id, scene_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_twin_version_status ON twin_scene_versions(tenant_id, status);

CREATE TABLE IF NOT EXISTS twin_generation_runs (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id INTEGER NOT NULL DEFAULT 0,
    scene_id VARCHAR(36) NOT NULL,
    domain_id VARCHAR(36) NOT NULL DEFAULT '',
    agent_id VARCHAR(64) NOT NULL DEFAULT '',
    session_id VARCHAR(36) NOT NULL DEFAULT '',
    message_id VARCHAR(36) NOT NULL DEFAULT '',
    mode VARCHAR(16) NOT NULL DEFAULT 'spec',
    prompt TEXT,
    skills TEXT,
    status VARCHAR(16) NOT NULL DEFAULT 'running',
    error TEXT,
    usage TEXT,
    idempotency_key VARCHAR(64) NOT NULL DEFAULT '',
    artifact_index INTEGER NOT NULL DEFAULT -1,
    started_at DATETIME,
    finished_at DATETIME,
    created_by VARCHAR(64) NOT NULL DEFAULT '',
    created_at DATETIME,
    updated_at DATETIME
);
CREATE UNIQUE INDEX IF NOT EXISTS uq_twin_run_idempotency ON twin_generation_runs(tenant_id, idempotency_key) WHERE idempotency_key <> '';
CREATE INDEX IF NOT EXISTS idx_twin_run_scene ON twin_generation_runs(tenant_id, scene_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_twin_run_status ON twin_generation_runs(tenant_id, status);

CREATE TABLE IF NOT EXISTS twin_scene_reviews (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id INTEGER NOT NULL DEFAULT 0,
    scene_id VARCHAR(36) NOT NULL,
    version_id VARCHAR(36) NOT NULL,
    action VARCHAR(16) NOT NULL,
    comment TEXT,
    reviewer_id VARCHAR(64) NOT NULL DEFAULT '',
    created_at DATETIME
);
CREATE INDEX IF NOT EXISTS idx_twin_review_version ON twin_scene_reviews(tenant_id, version_id, created_at);

CREATE TABLE IF NOT EXISTS twin_scene_permissions (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id INTEGER NOT NULL DEFAULT 0,
    scene_id VARCHAR(36) NOT NULL,
    subject_type VARCHAR(16) NOT NULL DEFAULT 'user',
    subject_id VARCHAR(128) NOT NULL DEFAULT '',
    role VARCHAR(16) NOT NULL DEFAULT 'viewer',
    created_at DATETIME
);
CREATE UNIQUE INDEX IF NOT EXISTS uq_twin_scene_permission ON twin_scene_permissions(tenant_id, scene_id, subject_type, subject_id);

CREATE TABLE IF NOT EXISTS twin_scene_schedules (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id INTEGER NOT NULL DEFAULT 0,
    scene_id VARCHAR(36) NOT NULL,
    cron VARCHAR(64) NOT NULL DEFAULT '',
    refresh_mode VARCHAR(16) NOT NULL DEFAULT 'data',
    enabled INTEGER NOT NULL DEFAULT 1,
    last_run_at DATETIME,
    next_run_at DATETIME,
    created_at DATETIME,
    updated_at DATETIME
);
CREATE INDEX IF NOT EXISTS idx_twin_schedule_scene ON twin_scene_schedules(tenant_id, scene_id);