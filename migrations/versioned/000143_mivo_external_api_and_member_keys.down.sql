-- Rollback: 000143_mivo_external_api_and_member_keys

DROP TABLE IF EXISTS member_api_keys;

DROP INDEX IF EXISTS idx_knowledge_bases_external_api;

ALTER TABLE knowledge_bases
    DROP CONSTRAINT IF EXISTS chk_knowledge_bases_personal_vault_external_api;

ALTER TABLE knowledge_bases
    DROP COLUMN IF EXISTS external_api_enabled;
