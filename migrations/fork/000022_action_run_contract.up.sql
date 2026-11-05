-- Freeze action definitions and track execution ownership; old runs stay untrusted.
ALTER TABLE ontology_action_runs ADD COLUMN IF NOT EXISTS contract_version INTEGER NOT NULL DEFAULT 0;
ALTER TABLE ontology_action_runs ADD COLUMN IF NOT EXISTS contract JSONB;
ALTER TABLE ontology_action_runs ADD COLUMN IF NOT EXISTS contract_hash VARCHAR(64) NOT NULL DEFAULT '';
ALTER TABLE ontology_action_runs ADD COLUMN IF NOT EXISTS model_version_id VARCHAR(36) NOT NULL DEFAULT '';
ALTER TABLE ontology_action_runs ADD COLUMN IF NOT EXISTS model_version VARCHAR(32) NOT NULL DEFAULT '';
ALTER TABLE ontology_action_runs ADD COLUMN IF NOT EXISTS contract_source VARCHAR(32) NOT NULL DEFAULT '';
ALTER TABLE ontology_action_runs ADD COLUMN IF NOT EXISTS attempt_id VARCHAR(36) NOT NULL DEFAULT '';
ALTER TABLE ontology_action_runs ADD COLUMN IF NOT EXISTS attempt_count INTEGER NOT NULL DEFAULT 0;
ALTER TABLE ontology_action_runs ADD COLUMN IF NOT EXISTS outcome VARCHAR(24) NOT NULL DEFAULT '';
ALTER TABLE ontology_action_runs ADD COLUMN IF NOT EXISTS retryable BOOLEAN NOT NULL DEFAULT FALSE;
