-- 000009: 行动契约升级(批次A) — sqlite 方言
ALTER TABLE ontology_actions ADD COLUMN binding VARCHAR(16) NOT NULL DEFAULT 'rules';
ALTER TABLE ontology_actions ADD COLUMN conditions TEXT;

UPDATE ontology_actions SET binding = 'api' WHERE target_type = 'api';
UPDATE ontology_actions SET binding = 'api' WHERE target_type = 'task';
