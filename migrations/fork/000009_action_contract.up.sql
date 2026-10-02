-- 000009: 行动契约升级(批次A)——执行绑定 binding + 前置条件 conditions
-- binding: rules=白名单参数化 SQL 写回 / api=REST webhook / mcp=MCP 工具(批次B 接通)
ALTER TABLE ontology_actions ADD COLUMN IF NOT EXISTS binding VARCHAR(16) NOT NULL DEFAULT 'rules';
ALTER TABLE ontology_actions ADD COLUMN IF NOT EXISTS conditions JSONB;

-- 既有行动按 target_type 回填执行绑定:connection→rules(直连库写回),api→api,task→api
UPDATE ontology_actions SET binding = 'api' WHERE target_type = 'api';
UPDATE ontology_actions SET binding = 'api' WHERE target_type = 'task';
