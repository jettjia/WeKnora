-- 000026 的 down 只恢复结构，不恢复数据（表已在 up 时删除）。
-- 若需要回滚到含 Action 的版本，请从该版本的备份恢复。
CREATE TABLE IF NOT EXISTS semantic_actions (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id BIGINT NOT NULL,
    name VARCHAR(64) NOT NULL,
    title VARCHAR(255) NOT NULL DEFAULT '',
    description TEXT NOT NULL DEFAULT '',
    object_types JSONB NOT NULL DEFAULT '[]',
    input_schema JSONB NOT NULL DEFAULT '[]',
    preconditions JSONB NOT NULL DEFAULT '[]',
    backend JSONB NOT NULL DEFAULT '{}',
    allowed_groups JSONB NOT NULL DEFAULT '[]',
    status VARCHAR(16) NOT NULL DEFAULT 'active',
    created_by VARCHAR(64) NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    deleted_at TIMESTAMPTZ
);
CREATE UNIQUE INDEX IF NOT EXISTS uidx_semantic_actions_tenant_name
    ON semantic_actions (tenant_id, name) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_semantic_actions_tenant
    ON semantic_actions (tenant_id);