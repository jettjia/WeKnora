-- 000017: AI 数字孪生(AI Twin Studio) — sqlite 方言
DROP TABLE IF EXISTS twin_boards;

CREATE TABLE IF NOT EXISTS twin_scenes (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id INTEGER NOT NULL DEFAULT 0,
    domain_id VARCHAR(36) NOT NULL DEFAULT '',
    domain_name VARCHAR(128) NOT NULL DEFAULT '',
    title VARCHAR(160) NOT NULL DEFAULT '',
    description TEXT,
    prompt TEXT,
    skills TEXT,
    spec TEXT,
    html TEXT,
    status VARCHAR(16) NOT NULL DEFAULT 'draft',
    version VARCHAR(24) NOT NULL DEFAULT 'v1.0.0',
    stats TEXT,
    created_by VARCHAR(64) DEFAULT '',
    created_at DATETIME,
    updated_at DATETIME
);
CREATE INDEX IF NOT EXISTS idx_twin_scene_tenant ON twin_scenes(tenant_id);
CREATE INDEX IF NOT EXISTS idx_twin_scene_domain ON twin_scenes(domain_id);
CREATE INDEX IF NOT EXISTS idx_twin_scene_created ON twin_scenes(created_at);
