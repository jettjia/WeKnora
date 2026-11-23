-- 000035: 语义查询计划(P1 §5.1,docs/design/ontology-platform-refactor-plan.md)。
--
-- 设计决定:
--   - planId = sha256(canonical(semanticPlan))[:16],canonical 只含语义字段
--     (kind/objectId/measures(含 scope)/filters/groupByIds/objectWhere/rowScope/
--     modelVersionId),排除 createdAt/artifactId 等运行时字段——同参数+同版本
--     → 同 planId(B1/B2 重放验收成立的前提)。
--   - 同 planId 重复查询更新 last_seen_at 而非新行(B1);重发布后 artifact_id
--     刷新(B2,artifactId 不进哈希)。
--   - TTL 30 天(ONTOLOGY_QUERY_PLAN_TTL_HOURS 可调),模块内每日 GC worker。

CREATE TABLE IF NOT EXISTS ontology_query_plans (
    tenant_id BIGINT NOT NULL,
    plan_id VARCHAR(16) NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    last_seen_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    artifact_id VARCHAR(64) NOT NULL DEFAULT '',
    plan JSONB NOT NULL DEFAULT '{}'::jsonb,
    PRIMARY KEY (tenant_id, plan_id)
);
CREATE INDEX IF NOT EXISTS idx_ontology_plans_last_seen
    ON ontology_query_plans(last_seen_at);
