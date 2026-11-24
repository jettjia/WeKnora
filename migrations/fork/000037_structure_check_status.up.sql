ALTER TABLE ontology_structure_checks
    ADD COLUMN IF NOT EXISTS status VARCHAR(16) NOT NULL DEFAULT 'ok';
ALTER TABLE ontology_structure_checks
    ADD COLUMN IF NOT EXISTS failure_code VARCHAR(32) NOT NULL DEFAULT '';
