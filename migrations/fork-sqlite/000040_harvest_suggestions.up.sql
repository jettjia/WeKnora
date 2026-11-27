CREATE TABLE ontology_harvest_suggestions (
    id TEXT PRIMARY KEY,
    tenant_id INTEGER NOT NULL,
    fingerprint TEXT NOT NULL,
    suggestion_type TEXT NOT NULL,
    question TEXT NOT NULL DEFAULT '',
    search_term TEXT NOT NULL DEFAULT '',
    object_id TEXT NOT NULL DEFAULT '',
    domain_ids TEXT NOT NULL DEFAULT '[]',
    error_code TEXT NOT NULL DEFAULT '',
    count INTEGER NOT NULL DEFAULT 0,
    status TEXT NOT NULL DEFAULT 'pending',
    note TEXT NOT NULL DEFAULT '',
    first_seen_at DATETIME NOT NULL,
    last_seen_at DATETIME NOT NULL,
    handled_at DATETIME NULL,
    handled_by TEXT NOT NULL DEFAULT '',
    created_at DATETIME NOT NULL,
    updated_at DATETIME NOT NULL,
    UNIQUE (tenant_id, fingerprint)
);
CREATE INDEX idx_ont_harvest_suggestion_tenant_status ON ontology_harvest_suggestions (tenant_id, status);
CREATE INDEX idx_ont_harvest_suggestion_tenant_last_seen ON ontology_harvest_suggestions (tenant_id, last_seen_at DESC);
CREATE INDEX idx_ont_harvest_suggestion_tenant_type ON ontology_harvest_suggestions (tenant_id, suggestion_type);
