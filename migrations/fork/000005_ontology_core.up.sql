-- 000005_ontology_core.up.sql — 知识图谱·本体建模模块核心表（postgres）
-- 编号从 000005 起：000001-000004 为 feat/jett-0.8.2 线 semantic/automation 保留（见 migrations/fork/README.md）。

CREATE TABLE IF NOT EXISTS ontology_domains (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id BIGINT NOT NULL DEFAULT 0,
    name VARCHAR(128) NOT NULL,
    iri VARCHAR(255) DEFAULT '',
    description TEXT DEFAULT '',
    status VARCHAR(16) NOT NULL DEFAULT 'draft',
    audience VARCHAR(255) DEFAULT '',
    owner_name VARCHAR(64) DEFAULT '',
    created_by VARCHAR(64) DEFAULT '',
    created_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
    deleted_at TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS idx_ontology_domains_tenant ON ontology_domains(tenant_id);
CREATE UNIQUE INDEX IF NOT EXISTS idx_ontology_domain_name_tenant ON ontology_domains(tenant_id, name) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_ontology_domains_deleted ON ontology_domains(deleted_at);

CREATE TABLE IF NOT EXISTS ontology_objects (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id BIGINT NOT NULL DEFAULT 0,
    domain_id VARCHAR(36) NOT NULL DEFAULT '',
    name VARCHAR(128) NOT NULL,
    alias VARCHAR(128) DEFAULT '',
    parent_id VARCHAR(36) DEFAULT '',
    sort_group VARCHAR(64) DEFAULT '',
    description TEXT DEFAULT '',
    status VARCHAR(16) NOT NULL DEFAULT 'draft',
    created_by VARCHAR(64) DEFAULT '',
    created_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_ontology_objects_tenant ON ontology_objects(tenant_id);
CREATE INDEX IF NOT EXISTS idx_ontology_objects_domain ON ontology_objects(domain_id);

CREATE TABLE IF NOT EXISTS ontology_attributes (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id BIGINT NOT NULL DEFAULT 0,
    object_id VARCHAR(36) NOT NULL DEFAULT '',
    name VARCHAR(128) NOT NULL,
    type VARCHAR(16) NOT NULL DEFAULT 'string',
    required BOOLEAN NOT NULL DEFAULT FALSE,
    bind VARCHAR(255) DEFAULT '',
    mask VARCHAR(8) DEFAULT '',
    vocab_id VARCHAR(36) DEFAULT '',
    note TEXT DEFAULT '',
    sort_order INTEGER NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_ontology_attributes_tenant ON ontology_attributes(tenant_id);
CREATE INDEX IF NOT EXISTS idx_ontology_attributes_object ON ontology_attributes(object_id);

CREATE TABLE IF NOT EXISTS ontology_object_metrics (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id BIGINT NOT NULL DEFAULT 0,
    object_id VARCHAR(36) NOT NULL DEFAULT '',
    name VARCHAR(128) NOT NULL,
    expr TEXT DEFAULT '',
    time_window VARCHAR(64) DEFAULT '',
    owner_name VARCHAR(64) DEFAULT '',
    created_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_ontology_metrics_tenant ON ontology_object_metrics(tenant_id);
CREATE INDEX IF NOT EXISTS idx_ontology_metrics_object ON ontology_object_metrics(object_id);

CREATE TABLE IF NOT EXISTS ontology_relations (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id BIGINT NOT NULL DEFAULT 0,
    domain_id VARCHAR(36) NOT NULL DEFAULT '',
    name VARCHAR(128) NOT NULL,
    from_object_id VARCHAR(36) NOT NULL DEFAULT '',
    to_object_id VARCHAR(36) NOT NULL DEFAULT '',
    cardinality VARCHAR(8) DEFAULT '',
    via_type VARCHAR(16) DEFAULT '',
    via_note VARCHAR(255) DEFAULT '',
    description TEXT DEFAULT '',
    status VARCHAR(16) NOT NULL DEFAULT 'draft',
    created_by VARCHAR(64) DEFAULT '',
    created_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
    deleted_at TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS idx_ontology_relations_tenant ON ontology_relations(tenant_id);
CREATE INDEX IF NOT EXISTS idx_ontology_relations_domain ON ontology_relations(domain_id);
CREATE INDEX IF NOT EXISTS idx_ontology_relations_deleted ON ontology_relations(deleted_at);

CREATE TABLE IF NOT EXISTS ontology_actions (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id BIGINT NOT NULL DEFAULT 0,
    domain_id VARCHAR(36) NOT NULL DEFAULT '',
    name VARCHAR(128) NOT NULL,
    target_object_id VARCHAR(36) DEFAULT '',
    target_type VARCHAR(16) DEFAULT '',
    params_schema JSONB,
    risk VARCHAR(8) NOT NULL DEFAULT 'low',
    approval_required BOOLEAN NOT NULL DEFAULT FALSE,
    identity VARCHAR(128) DEFAULT '',
    description TEXT DEFAULT '',
    status VARCHAR(16) NOT NULL DEFAULT 'draft',
    last_run_at TIMESTAMPTZ,
    created_by VARCHAR(64) DEFAULT '',
    created_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
    deleted_at TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS idx_ontology_actions_tenant ON ontology_actions(tenant_id);
CREATE INDEX IF NOT EXISTS idx_ontology_actions_domain ON ontology_actions(domain_id);
CREATE INDEX IF NOT EXISTS idx_ontology_actions_deleted ON ontology_actions(deleted_at);

CREATE TABLE IF NOT EXISTS ontology_vocabularies (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id BIGINT NOT NULL DEFAULT 0,
    domain_id VARCHAR(36) NOT NULL DEFAULT '',
    name VARCHAR(128) NOT NULL,
    iri VARCHAR(255) DEFAULT '',
    purpose TEXT DEFAULT '',
    used_by JSONB,
    created_by VARCHAR(64) DEFAULT '',
    created_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
    deleted_at TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS idx_ontology_vocab_tenant ON ontology_vocabularies(tenant_id);
CREATE INDEX IF NOT EXISTS idx_ontology_vocab_domain ON ontology_vocabularies(domain_id);
CREATE INDEX IF NOT EXISTS idx_ontology_vocab_deleted ON ontology_vocabularies(deleted_at);

CREATE TABLE IF NOT EXISTS ontology_vocabulary_terms (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id BIGINT NOT NULL DEFAULT 0,
    vocabulary_id VARCHAR(36) NOT NULL DEFAULT '',
    label VARCHAR(128) NOT NULL,
    parent_id VARCHAR(36) DEFAULT '',
    sort_order INTEGER NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_ontology_vocab_terms_tenant ON ontology_vocabulary_terms(tenant_id);
CREATE INDEX IF NOT EXISTS idx_ontology_vocab_terms_vocab ON ontology_vocabulary_terms(vocabulary_id);

CREATE TABLE IF NOT EXISTS ontology_shapes (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id BIGINT NOT NULL DEFAULT 0,
    domain_id VARCHAR(36) NOT NULL DEFAULT '',
    target_object_id VARCHAR(36) NOT NULL DEFAULT '',
    constraints JSONB,
    violation_count INTEGER NOT NULL DEFAULT 0,
    generated_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_ontology_shapes_tenant ON ontology_shapes(tenant_id);
CREATE INDEX IF NOT EXISTS idx_ontology_shapes_domain ON ontology_shapes(domain_id);

CREATE TABLE IF NOT EXISTS ontology_competency_questions (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id BIGINT NOT NULL DEFAULT 0,
    domain_id VARCHAR(36) NOT NULL DEFAULT '',
    question TEXT NOT NULL,
    priority VARCHAR(8) NOT NULL DEFAULT 'P2',
    category VARCHAR(16) DEFAULT '',
    status VARCHAR(8) NOT NULL DEFAULT 'no',
    trace JSONB,
    note TEXT DEFAULT '',
    created_by VARCHAR(64) DEFAULT '',
    created_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_ontology_cqs_tenant ON ontology_competency_questions(tenant_id);
CREATE INDEX IF NOT EXISTS idx_ontology_cqs_domain ON ontology_competency_questions(domain_id);

CREATE TABLE IF NOT EXISTS ontology_grants (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id BIGINT NOT NULL DEFAULT 0,
    domain_id VARCHAR(36) NOT NULL DEFAULT '',
    subject_type VARCHAR(8) NOT NULL DEFAULT 'user',
    subject_id VARCHAR(64) NOT NULL DEFAULT '',
    subject_name VARCHAR(128) DEFAULT '',
    role VARCHAR(8) NOT NULL DEFAULT 'viewer',
    granted_by VARCHAR(64) DEFAULT '',
    granted_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
    created_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_ontology_grants_tenant ON ontology_grants(tenant_id);
CREATE INDEX IF NOT EXISTS idx_ontology_grants_domain ON ontology_grants(domain_id);

CREATE TABLE IF NOT EXISTS ontology_changes (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id BIGINT NOT NULL DEFAULT 0,
    domain_id VARCHAR(36) DEFAULT '',
    section VARCHAR(32) NOT NULL DEFAULT '',
    op VARCHAR(32) NOT NULL DEFAULT '',
    description TEXT DEFAULT '',
    origin VARCHAR(8) NOT NULL DEFAULT 'manual',
    status VARCHAR(16) NOT NULL DEFAULT 'pending',
    created_by VARCHAR(64) DEFAULT '',
    created_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_ontology_changes_tenant ON ontology_changes(tenant_id);
CREATE INDEX IF NOT EXISTS idx_ontology_changes_domain ON ontology_changes(domain_id);

CREATE TABLE IF NOT EXISTS ontology_versions (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id BIGINT NOT NULL DEFAULT 0,
    version VARCHAR(32) NOT NULL,
    semver_kind VARCHAR(8) NOT NULL DEFAULT 'patch',
    kind VARCHAR(8) NOT NULL DEFAULT 'release',
    changelog TEXT DEFAULT '',
    snapshot JSONB,
    content_hash VARCHAR(32) DEFAULT '',
    published_by VARCHAR(64) DEFAULT '',
    published_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
    created_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_ontology_versions_tenant ON ontology_versions(tenant_id);

CREATE TABLE IF NOT EXISTS ontology_audit_logs (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id BIGINT NOT NULL DEFAULT 0,
    user_id VARCHAR(64) DEFAULT '',
    action VARCHAR(64) NOT NULL DEFAULT '',
    target VARCHAR(255) DEFAULT '',
    detail JSONB,
    created_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_ontology_audit_tenant ON ontology_audit_logs(tenant_id);
CREATE INDEX IF NOT EXISTS idx_ontology_audit_action ON ontology_audit_logs(action);
