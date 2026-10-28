-- 000017: AI 数字孪生(AI Twin Studio) — 移除旧孪生大屏表,新增场景产物表。
-- 场景=真实业务域数据快照 + 声明式 Scene Spec;HTML 由服务端受控模板渲染(不执行模型代码)。
DROP TABLE IF EXISTS twin_boards;

CREATE TABLE IF NOT EXISTS twin_scenes (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id BIGINT NOT NULL DEFAULT 0,
    domain_id VARCHAR(36) NOT NULL DEFAULT '',
    domain_name VARCHAR(128) NOT NULL DEFAULT '',
    title VARCHAR(160) NOT NULL DEFAULT '',
    description TEXT,
    prompt TEXT,
    skills JSONB,
    spec JSONB,
    html TEXT,
    status VARCHAR(16) NOT NULL DEFAULT 'draft',
    version VARCHAR(24) NOT NULL DEFAULT 'v1.0.0',
    stats JSONB,
    created_by VARCHAR(64) DEFAULT '',
    created_at TIMESTAMPTZ,
    updated_at TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS idx_twin_scene_tenant ON twin_scenes(tenant_id);
CREATE INDEX IF NOT EXISTS idx_twin_scene_domain ON twin_scenes(domain_id);
CREATE INDEX IF NOT EXISTS idx_twin_scene_created ON twin_scenes(created_at);
