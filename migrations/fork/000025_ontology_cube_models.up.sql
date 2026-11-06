-- Explicit authoring opt-ins. Runtime readiness is not inferred from these rows.
CREATE TABLE ontology_cube_object_mappings (
    object_id VARCHAR(36) NOT NULL,
    tenant_id BIGINT NOT NULL,
    domain_id VARCHAR(36) NOT NULL,
    definition JSONB NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (object_id, tenant_id)
);
CREATE INDEX idx_ontology_cube_object_mappings_domain_id ON ontology_cube_object_mappings(domain_id);
CREATE INDEX idx_ontology_cube_mappings_tenant_domain ON ontology_cube_object_mappings(tenant_id, domain_id);

-- Explicit per-principal policies; absence grants no Cube read capability.
CREATE TABLE ontology_cube_read_policies (
    tenant_id BIGINT NOT NULL,
    object_id VARCHAR(36) NOT NULL,
    user_id VARCHAR(64) NOT NULL,
    definition JSONB NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (tenant_id, object_id, user_id)
);
