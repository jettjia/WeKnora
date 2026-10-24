-- 000016: 孪生应用(参照 OntoFlow 孪生大屏)——把本体实时运行状态做成可交互可发布的大屏。
-- 设计:
--   - boards=文档式大屏(pages jsonb: 多页,每页 widgets[] {i,type,x,y,w,h,binding,options});
--   - 组件数据一律运行时按 binding 解析(对象查询走掩码下推/图谱走实例图),不缓存业务数据;
--   - status: draft|published;发布走 admin 审计,运行页 viewer+域授权。
CREATE TABLE IF NOT EXISTS twin_boards (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id BIGINT NOT NULL DEFAULT 0,
    domain_id VARCHAR(36) NOT NULL DEFAULT '',
    title VARCHAR(128) NOT NULL DEFAULT '',
    description TEXT DEFAULT '',
    pages JSONB,
    refresh_sec INT NOT NULL DEFAULT 10,
    status VARCHAR(16) NOT NULL DEFAULT 'draft',
    published_at TIMESTAMPTZ,
    created_by VARCHAR(64) DEFAULT '',
    created_at TIMESTAMPTZ DEFAULT NOW(),
    updated_at TIMESTAMPTZ DEFAULT NOW(),
    deleted_at TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS idx_twin_board_tenant ON twin_boards(tenant_id);
CREATE INDEX IF NOT EXISTS idx_twin_board_domain ON twin_boards(domain_id);
