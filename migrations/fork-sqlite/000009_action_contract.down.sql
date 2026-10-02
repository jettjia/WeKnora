-- sqlite 3.35+ 支持 DROP COLUMN;旧版 SQLite 忽略(列冗余无害)
ALTER TABLE ontology_actions DROP COLUMN binding;
ALTER TABLE ontology_actions DROP COLUMN conditions;
