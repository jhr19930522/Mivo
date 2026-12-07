-- Rollback: 000145_mivo_regulation_training

DROP INDEX IF EXISTS idx_model_versions_role_state;
DROP TABLE IF EXISTS model_versions;

DROP TABLE IF EXISTS training_exports;

DROP INDEX IF EXISTS idx_golden_items_deleted_trap;
DROP TABLE IF EXISTS golden_items;

DROP INDEX IF EXISTS idx_training_samples_positive;
DROP INDEX IF EXISTS idx_training_samples_state_origin_created;
DROP TABLE IF EXISTS training_samples;

DROP INDEX IF EXISTS idx_citation_corrections_wrong;
DROP INDEX IF EXISTS idx_citation_corrections_tenant_created;
DROP TABLE IF EXISTS citation_corrections;

DROP INDEX IF EXISTS idx_clause_rel_tenant_src;
DROP INDEX IF EXISTS idx_clause_rel_dst;
DROP INDEX IF EXISTS idx_clause_rel_src;
DROP TABLE IF EXISTS clause_relations;
