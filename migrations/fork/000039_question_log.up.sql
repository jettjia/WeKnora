-- 提问遥测回流(进化#2):用户怎么问、命中哪些对象/指标、被拒原因。
-- 原料表:月度从这里长新 CQ、词表条目与"无知声明"(哪些问法该优雅拒绝)。
-- 每行 = 一次本体工具调用:question=用户原问,search_term=工具入参搜索词(模型
-- 怎么翻译原问),kg_query 记结构化意图(objectId/kind),拒绝记 error_code。
CREATE TABLE ontology_question_log (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id BIGINT NOT NULL,
    user_id VARCHAR(36) NOT NULL DEFAULT '',
    session_id VARCHAR(36) NOT NULL DEFAULT '',
    tool VARCHAR(32) NOT NULL,
    question TEXT NOT NULL DEFAULT '',
    search_term TEXT NOT NULL DEFAULT '',
    kind VARCHAR(16) NOT NULL DEFAULT '',
    object_id VARCHAR(36) NOT NULL DEFAULT '',
    metric_ids TEXT NOT NULL DEFAULT '[]',
    attribute_ids TEXT NOT NULL DEFAULT '[]',
    domain_ids TEXT NOT NULL DEFAULT '[]',
    model_version_id VARCHAR(36) NOT NULL DEFAULT '',
    ok BOOLEAN NOT NULL DEFAULT TRUE,
    error_code VARCHAR(64) NOT NULL DEFAULT '',
    rows_returned INTEGER NOT NULL DEFAULT 0,
    duration_ms BIGINT NOT NULL DEFAULT 0,
    created_at TIMESTAMP NOT NULL,
    CONSTRAINT uq_ont_question_log UNIQUE (id)
);
CREATE INDEX idx_ont_question_log_tenant_time ON ontology_question_log (tenant_id, created_at DESC);
CREATE INDEX idx_ont_question_log_tenant_object ON ontology_question_log (tenant_id, object_id, created_at DESC);
CREATE INDEX idx_ont_question_log_tenant_error ON ontology_question_log (tenant_id, error_code, created_at DESC);
