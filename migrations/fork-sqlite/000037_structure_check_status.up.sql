ALTER TABLE ontology_structure_checks ADD COLUMN status TEXT NOT NULL DEFAULT 'ok';
ALTER TABLE ontology_structure_checks ADD COLUMN failure_code TEXT NOT NULL DEFAULT '';
