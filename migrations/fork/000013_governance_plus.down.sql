DROP TABLE IF EXISTS ontology_risk_types;
ALTER TABLE ontology_actions DROP COLUMN IF EXISTS impact;
ALTER TABLE ontology_actions DROP COLUMN IF EXISTS risk_type_id;
ALTER TABLE ontology_domains DROP COLUMN IF EXISTS skill_doc;
