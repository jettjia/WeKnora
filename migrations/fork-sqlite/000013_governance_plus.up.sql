-- 000013: 治理增强 — sqlite 方言
CREATE TABLE IF NOT EXISTS ontology_risk_types (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id INTEGER NOT NULL DEFAULT 0,
    name VARCHAR(128) NOT NULL DEFAULT '',
    level VARCHAR(8) NOT NULL DEFAULT 'mid',
    triggers TEXT DEFAULT '',
    policy TEXT DEFAULT '',
    status VARCHAR(16) NOT NULL DEFAULT 'published',
    created_by VARCHAR(64) DEFAULT '',
    created_at DATETIME,
    updated_at DATETIME,
    deleted_at DATETIME
);
CREATE INDEX IF NOT EXISTS idx_ont_risktype_tenant ON ontology_risk_types(tenant_id);

ALTER TABLE ontology_actions ADD COLUMN impact TEXT DEFAULT '';
ALTER TABLE ontology_actions ADD COLUMN risk_type_id VARCHAR(36) DEFAULT '';

ALTER TABLE ontology_domains ADD COLUMN skill_doc TEXT DEFAULT '';
