-- 000005_ontology_core.down.sql — 回滚本体建模核心表（postgres）
DROP TABLE IF EXISTS ontology_audit_logs;
DROP TABLE IF EXISTS ontology_versions;
DROP TABLE IF EXISTS ontology_changes;
DROP TABLE IF EXISTS ontology_grants;
DROP TABLE IF EXISTS ontology_competency_questions;
DROP TABLE IF EXISTS ontology_shapes;
DROP TABLE IF EXISTS ontology_vocabulary_terms;
DROP TABLE IF EXISTS ontology_vocabularies;
DROP TABLE IF EXISTS ontology_actions;
DROP TABLE IF EXISTS ontology_relations;
DROP TABLE IF EXISTS ontology_object_metrics;
DROP TABLE IF EXISTS ontology_attributes;
DROP TABLE IF EXISTS ontology_objects;
DROP TABLE IF EXISTS ontology_domains;
