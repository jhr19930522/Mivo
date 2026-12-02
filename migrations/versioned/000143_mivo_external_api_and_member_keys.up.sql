-- Migration: 000143_mivo_external_api_and_member_keys
-- Implements Mivo's External API Exposure switch per Space and Member-issued
-- API Keys (ADR-0005, Issue #9):
--   1. knowledge_bases.external_api_enabled: opt-in boolean (default FALSE),
--      permanently forbidden on Personal Vaults via DB CHECK constraint.
--   2. member_api_keys table: personal revocable API Keys owned by a Member
--      (SHA-256 hashed, prefix stored for display, plaintext never persisted).

-- 1. Opt-in Space External API Exposure switch on knowledge_bases
ALTER TABLE knowledge_bases
    ADD COLUMN IF NOT EXISTS external_api_enabled BOOLEAN NOT NULL DEFAULT FALSE;

-- Defensive backfill before adding CHECK constraint
UPDATE knowledge_bases
   SET external_api_enabled = FALSE
 WHERE space_type = 'personal_vault'
   AND external_api_enabled = TRUE;

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1
          FROM pg_constraint
         WHERE conname = 'chk_knowledge_bases_personal_vault_external_api'
    ) THEN
        ALTER TABLE knowledge_bases
            ADD CONSTRAINT chk_knowledge_bases_personal_vault_external_api
            CHECK (NOT (space_type = 'personal_vault' AND external_api_enabled = TRUE));
    END IF;
END $$;

CREATE INDEX IF NOT EXISTS idx_knowledge_bases_external_api
    ON knowledge_bases(tenant_id, external_api_enabled)
    WHERE deleted_at IS NULL AND external_api_enabled = TRUE;

-- 2. Dedicated member_api_keys table (avoids chk_tenant_api_keys_scope on tenant_api_keys)
CREATE TABLE IF NOT EXISTS member_api_keys (
    id           BIGSERIAL PRIMARY KEY,
    tenant_id    INTEGER NOT NULL,
    user_id      VARCHAR(36) NOT NULL,
    name         VARCHAR(128) NOT NULL,
    key_prefix   VARCHAR(24) NOT NULL,
    key_hash     VARCHAR(64) NOT NULL,
    expires_at   TIMESTAMP WITH TIME ZONE,
    revoked_at   TIMESTAMP WITH TIME ZONE,
    last_used_at TIMESTAMP WITH TIME ZONE,
    created_at   TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at   TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT CURRENT_TIMESTAMP,
    deleted_at   TIMESTAMP WITH TIME ZONE
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_member_api_keys_key_hash
    ON member_api_keys(key_hash);

CREATE INDEX IF NOT EXISTS idx_member_api_keys_user_tenant
    ON member_api_keys(tenant_id, user_id)
    WHERE deleted_at IS NULL;

CREATE INDEX IF NOT EXISTS idx_member_api_keys_revoked_at
    ON member_api_keys(revoked_at);
