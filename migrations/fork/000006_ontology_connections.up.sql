-- 000006_ontology_connections.up.sql — 精简数据连接（postgres）
-- 连接即链接：只存连接配置与只读结构快照，无定时任务、无数据拷贝（§0.4）。

CREATE TABLE IF NOT EXISTS ontology_connections (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id BIGINT NOT NULL DEFAULT 0,
    name VARCHAR(128) NOT NULL,
    kind VARCHAR(8) NOT NULL DEFAULT 'db',
    db_type VARCHAR(32) DEFAULT '',
    host VARCHAR(255) DEFAULT '',
    port INTEGER NOT NULL DEFAULT 0,
    database VARCHAR(128) DEFAULT '',
    username VARCHAR(128) DEFAULT '',
    password_enc TEXT DEFAULT '',
    url VARCHAR(512) DEFAULT '',
    auth_type VARCHAR(16) NOT NULL DEFAULT 'none',
    auth_enc TEXT DEFAULT '',
    auth_updated_at TIMESTAMPTZ,
    status VARCHAR(16) NOT NULL DEFAULT 'unverified',
    structure_snapshot JSONB,
    structure_at TIMESTAMPTZ,
    last_tested_at TIMESTAMPTZ,
    last_latency_ms BIGINT NOT NULL DEFAULT 0,
    created_by VARCHAR(64) DEFAULT '',
    created_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
    deleted_at TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS idx_ontology_conns_tenant ON ontology_connections(tenant_id);
CREATE UNIQUE INDEX IF NOT EXISTS idx_ontology_conn_name_tenant ON ontology_connections(tenant_id, name) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_ontology_conns_deleted ON ontology_connections(deleted_at);
