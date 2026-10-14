-- 000013: 治理增强(借鉴 open_bkn 案例包)——风险登记表 + 行动影响声明 + 域使用指南。
-- 1) ontology_risk_types:风险类型登记表(控制策略一等公民,行动引用);
-- 2) ontology_actions 加 impact(影响声明,创建/更新时按绑定合成)、risk_type_id(引用登记表);
-- 3) ontology_domains 加 skill_doc(域使用指南,空则由服务端按域内容自动生成)。
CREATE TABLE IF NOT EXISTS ontology_risk_types (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id BIGINT NOT NULL DEFAULT 0,
    name VARCHAR(128) NOT NULL DEFAULT '',
    level VARCHAR(8) NOT NULL DEFAULT 'mid',
    triggers TEXT DEFAULT '',
    policy TEXT DEFAULT '',
    status VARCHAR(16) NOT NULL DEFAULT 'published',
    created_by VARCHAR(64) DEFAULT '',
    created_at TIMESTAMPTZ DEFAULT NOW(),
    updated_at TIMESTAMPTZ DEFAULT NOW(),
    deleted_at TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS idx_ont_risktype_tenant ON ontology_risk_types(tenant_id);

ALTER TABLE ontology_actions ADD COLUMN IF NOT EXISTS impact TEXT DEFAULT '';
ALTER TABLE ontology_actions ADD COLUMN IF NOT EXISTS risk_type_id VARCHAR(36) DEFAULT '';

ALTER TABLE ontology_domains ADD COLUMN IF NOT EXISTS skill_doc TEXT DEFAULT '';
