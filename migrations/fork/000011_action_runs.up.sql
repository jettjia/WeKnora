-- 000011: 行动审批运行表(批次B 审批闭环)——冻结入参 + 审批状态机 + 执行结果。
-- 状态机: pending → approved → (执行) success | failed;pending → rejected。
CREATE TABLE IF NOT EXISTS ontology_action_runs (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id BIGINT NOT NULL DEFAULT 0,
    action_id VARCHAR(36) NOT NULL DEFAULT '',
    action_name VARCHAR(128) DEFAULT '',
    domain_id VARCHAR(36) NOT NULL DEFAULT '',
    binding VARCHAR(16) DEFAULT '',
    params JSONB,
    target_object_id VARCHAR(36) DEFAULT '',
    status VARCHAR(16) NOT NULL DEFAULT 'pending',
    request_via VARCHAR(16) DEFAULT '',
    requested_by VARCHAR(64) DEFAULT '',
    approver_id VARCHAR(64) DEFAULT '',
    approver_name VARCHAR(128) DEFAULT '',
    approve_comment TEXT DEFAULT '',
    approved_at TIMESTAMPTZ,
    executed_at TIMESTAMPTZ,
    result JSONB,
    created_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_ont_run_tenant ON ontology_action_runs (tenant_id);
CREATE INDEX IF NOT EXISTS idx_ont_run_status ON ontology_action_runs (tenant_id, status);
CREATE INDEX IF NOT EXISTS idx_ont_run_action ON ontology_action_runs (action_id);
