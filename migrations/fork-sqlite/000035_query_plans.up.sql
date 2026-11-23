-- 000035: 语义查询计划——与 fork/000035 同语义的 sqlite 序列。

CREATE TABLE IF NOT EXISTS ontology_query_plans (
    tenant_id INTEGER NOT NULL,
    plan_id VARCHAR(16) NOT NULL,
    created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    last_seen_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    artifact_id VARCHAR(64) NOT NULL DEFAULT '',
    plan TEXT NOT NULL DEFAULT '{}',
    PRIMARY KEY (tenant_id, plan_id)
);
CREATE INDEX IF NOT EXISTS idx_ontology_plans_last_seen
    ON ontology_query_plans(last_seen_at);
