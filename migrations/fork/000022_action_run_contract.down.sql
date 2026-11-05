-- Downgrade removes contract guarantees. Never resume old pending runs on old code.
ALTER TABLE ontology_action_runs DROP COLUMN IF EXISTS retryable;
ALTER TABLE ontology_action_runs DROP COLUMN IF EXISTS outcome;
ALTER TABLE ontology_action_runs DROP COLUMN IF EXISTS attempt_count;
ALTER TABLE ontology_action_runs DROP COLUMN IF EXISTS attempt_id;
ALTER TABLE ontology_action_runs DROP COLUMN IF EXISTS contract_source;
ALTER TABLE ontology_action_runs DROP COLUMN IF EXISTS model_version;
ALTER TABLE ontology_action_runs DROP COLUMN IF EXISTS model_version_id;
ALTER TABLE ontology_action_runs DROP COLUMN IF EXISTS contract_hash;
ALTER TABLE ontology_action_runs DROP COLUMN IF EXISTS contract;
ALTER TABLE ontology_action_runs DROP COLUMN IF EXISTS contract_version;
