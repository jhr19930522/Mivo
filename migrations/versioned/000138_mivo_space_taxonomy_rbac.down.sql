-- Rollback migration: 000138_mivo_space_taxonomy_rbac

DROP INDEX IF EXISTS idx_knowledges_kb_creator;
ALTER TABLE knowledges DROP COLUMN IF EXISTS creator_id;

DROP TABLE IF EXISTS space_members;

DROP INDEX IF EXISTS idx_knowledge_bases_tenant_space_type;
ALTER TABLE knowledge_bases DROP CONSTRAINT IF EXISTS chk_knowledge_bases_space_type;
ALTER TABLE knowledge_bases DROP COLUMN IF EXISTS space_type;
