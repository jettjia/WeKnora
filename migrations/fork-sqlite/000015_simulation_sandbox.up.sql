-- 000015: 推演沙盘 — sqlite 方言
CREATE TABLE IF NOT EXISTS simulation_worlds (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id INTEGER NOT NULL DEFAULT 0,
    domain_id VARCHAR(36) NOT NULL DEFAULT '',
    name VARCHAR(128) NOT NULL DEFAULT '',
    status VARCHAR(16) NOT NULL DEFAULT 'active',
    base_version_id VARCHAR(36) NOT NULL DEFAULT '',
    tick INTEGER NOT NULL DEFAULT 0,
    sim_time DATETIME,
    posture TEXT,
    config TEXT,
    retention_hours INTEGER NOT NULL DEFAULT 168,
    created_by VARCHAR(64) DEFAULT '',
    created_at DATETIME,
    updated_at DATETIME,
    deleted_at DATETIME
);
CREATE INDEX IF NOT EXISTS idx_sim_world_tenant ON simulation_worlds(tenant_id);
CREATE INDEX IF NOT EXISTS idx_sim_world_domain ON simulation_worlds(domain_id);

CREATE TABLE IF NOT EXISTS simulation_entities (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id INTEGER NOT NULL DEFAULT 0,
    world_id VARCHAR(36) NOT NULL DEFAULT '',
    object_name VARCHAR(128) NOT NULL DEFAULT '',
    entity_key VARCHAR(256) NOT NULL DEFAULT '',
    label VARCHAR(256) NOT NULL DEFAULT '',
    attrs TEXT,
    violations TEXT,
    created_at DATETIME,
    updated_at DATETIME
);
CREATE INDEX IF NOT EXISTS idx_sim_ent_world ON simulation_entities(world_id);
CREATE INDEX IF NOT EXISTS idx_sim_ent_obj ON simulation_entities(world_id, object_name);

CREATE TABLE IF NOT EXISTS simulation_events (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id INTEGER NOT NULL DEFAULT 0,
    world_id VARCHAR(36) NOT NULL DEFAULT '',
    tick_due INTEGER NOT NULL DEFAULT 0,
    kind VARCHAR(32) NOT NULL DEFAULT 'action',
    deadline BOOLEAN NOT NULL DEFAULT FALSE,
    payload TEXT,
    status VARCHAR(16) NOT NULL DEFAULT 'pending',
    created_by VARCHAR(64) DEFAULT '',
    created_at DATETIME,
    updated_at DATETIME
);
CREATE INDEX IF NOT EXISTS idx_sim_evt_world ON simulation_events(world_id, status);

CREATE TABLE IF NOT EXISTS simulation_effects (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id INTEGER NOT NULL DEFAULT 0,
    world_id VARCHAR(36) NOT NULL DEFAULT '',
    tick INTEGER NOT NULL DEFAULT 0,
    level VARCHAR(8) NOT NULL DEFAULT 'L1',
    action_id VARCHAR(36) DEFAULT '',
    rule_id VARCHAR(36) DEFAULT '',
    entity_refs TEXT,
    before TEXT,
    after TEXT,
    detail TEXT,
    created_at DATETIME
);
CREATE INDEX IF NOT EXISTS idx_sim_eff_world ON simulation_effects(world_id, tick);

CREATE TABLE IF NOT EXISTS simulation_checkpoints (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id INTEGER NOT NULL DEFAULT 0,
    world_id VARCHAR(36) NOT NULL DEFAULT '',
    name VARCHAR(128) NOT NULL DEFAULT '',
    tick INTEGER NOT NULL DEFAULT 0,
    snapshot TEXT,
    created_at DATETIME
);
CREATE INDEX IF NOT EXISTS idx_sim_cp_world ON simulation_checkpoints(world_id);

CREATE TABLE IF NOT EXISTS simulation_rules (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id INTEGER NOT NULL DEFAULT 0,
    domain_id VARCHAR(36) NOT NULL DEFAULT '',
    name VARCHAR(128) NOT NULL DEFAULT '',
    enabled BOOLEAN NOT NULL DEFAULT TRUE,
    priority INTEGER NOT NULL DEFAULT 100,
    cooldown_ticks INTEGER NOT NULL DEFAULT 0,
    when_object VARCHAR(128) NOT NULL DEFAULT '',
    when_attr VARCHAR(128) NOT NULL DEFAULT '',
    when_op VARCHAR(8) NOT NULL DEFAULT 'lt',
    when_value TEXT DEFAULT '',
    then_object VARCHAR(128) NOT NULL DEFAULT '',
    then_attr VARCHAR(128) NOT NULL DEFAULT '',
    then_effect VARCHAR(8) NOT NULL DEFAULT 'delta',
    then_value TEXT DEFAULT '',
    via_relation VARCHAR(128) DEFAULT '',
    delay_ticks INTEGER NOT NULL DEFAULT 1,
    note TEXT DEFAULT '',
    created_by VARCHAR(64) DEFAULT '',
    created_at DATETIME,
    updated_at DATETIME,
    deleted_at DATETIME
);
CREATE INDEX IF NOT EXISTS idx_sim_rule_domain ON simulation_rules(domain_id);

CREATE TABLE IF NOT EXISTS simulation_kpi_hist (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id INTEGER NOT NULL DEFAULT 0,
    world_id VARCHAR(36) NOT NULL DEFAULT '',
    tick INTEGER NOT NULL DEFAULT 0,
    values_json TEXT,
    created_at DATETIME
);
CREATE INDEX IF NOT EXISTS idx_sim_kpi_world ON simulation_kpi_hist(world_id, tick);
