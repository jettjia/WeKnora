-- Downgrade removes contract guarantees; pending runs require manual handling.
ALTER TABLE ontology_action_runs DROP COLUMN retryable;
ALTER TABLE ontology_action_runs DROP COLUMN outcome;
ALTER TABLE ontology_action_runs DROP COLUMN attempt_count;
ALTER TABLE ontology_action_runs DROP COLUMN attempt_id;
ALTER TABLE ontology_action_runs DROP COLUMN contract_source;
ALTER TABLE ontology_action_runs DROP COLUMN model_version;
ALTER TABLE ontology_action_runs DROP COLUMN model_version_id;
ALTER TABLE ontology_action_runs DROP COLUMN contract_hash;
ALTER TABLE ontology_action_runs DROP COLUMN contract;
ALTER TABLE ontology_action_runs DROP COLUMN contract_version;
