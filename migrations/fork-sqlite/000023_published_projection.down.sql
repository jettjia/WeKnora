-- Removing this ledger discards generation history; never auto-reset engine fences.
DROP TABLE IF EXISTS ontology_projection_states;
