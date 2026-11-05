-- SQLite migrations execute once through the fork migration ledger.
ALTER TABLE ontology_action_runs ADD COLUMN contract_version INTEGER NOT NULL DEFAULT 0;
ALTER TABLE ontology_action_runs ADD COLUMN contract TEXT;
ALTER TABLE ontology_action_runs ADD COLUMN contract_hash VARCHAR(64) NOT NULL DEFAULT '';
ALTER TABLE ontology_action_runs ADD COLUMN model_version_id VARCHAR(36) NOT NULL DEFAULT '';
ALTER TABLE ontology_action_runs ADD COLUMN model_version VARCHAR(32) NOT NULL DEFAULT '';
ALTER TABLE ontology_action_runs ADD COLUMN contract_source VARCHAR(32) NOT NULL DEFAULT '';
ALTER TABLE ontology_action_runs ADD COLUMN attempt_id VARCHAR(36) NOT NULL DEFAULT '';
ALTER TABLE ontology_action_runs ADD COLUMN attempt_count INTEGER NOT NULL DEFAULT 0;
ALTER TABLE ontology_action_runs ADD COLUMN outcome VARCHAR(24) NOT NULL DEFAULT '';
ALTER TABLE ontology_action_runs ADD COLUMN retryable INTEGER NOT NULL DEFAULT 0;
