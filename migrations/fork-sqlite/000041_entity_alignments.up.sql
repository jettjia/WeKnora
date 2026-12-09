-- semantica 实体对齐候选与人工决策队列（SQLite 版）。
CREATE TABLE ontology_entity_alignments (
    id TEXT PRIMARY KEY,
    tenant_id INTEGER NOT NULL,
    domain_id TEXT NOT NULL,
    domain_name TEXT NOT NULL DEFAULT '',
    keep_object_id TEXT NOT NULL,
    merge_object_id TEXT NOT NULL,
    keep_object_name TEXT NOT NULL DEFAULT '',
    merge_object_name TEXT NOT NULL DEFAULT '',
    similarity REAL NOT NULL DEFAULT 0,
    confidence REAL NOT NULL DEFAULT 0,
    reasons TEXT NOT NULL DEFAULT '[]',
    status TEXT NOT NULL DEFAULT 'candidate',
    adopted_by TEXT NOT NULL DEFAULT '',
    adopted_at DATETIME NULL,
    rejected_by TEXT NOT NULL DEFAULT '',
    rejected_at DATETIME NULL,
    created_at DATETIME NOT NULL,
    updated_at DATETIME NOT NULL,
    UNIQUE (tenant_id, keep_object_id, merge_object_id)
);
CREATE INDEX idx_ont_entity_align_tenant_status ON ontology_entity_alignments (tenant_id, status);
CREATE INDEX idx_ont_entity_align_tenant_domain ON ontology_entity_alignments (tenant_id, domain_id);
