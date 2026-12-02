-- Migration: 000138_mivo_space_taxonomy_rbac
-- Introduces Mivo's three-tier Space taxonomy, four-tier Space Role RBAC,
-- and Document uploader ownership tracking (ADR-0002, Issue #2):
--   1. knowledge_bases.space_type: public_plaza | department_project | personal_vault
--      (existing rows backfilled to department_project).
--   2. space_members table: (space_id, user_id, role) strictly at the Space layer
--      with roles space_admin | editor | contributor | viewer.
--   3. knowledges.creator_id: tracks the uploading Member for Contributor
--      edit/delete ownership checks without per-Folder or per-Document read ACLs.

-- 1. Three-tier Space taxonomy on knowledge_bases
ALTER TABLE knowledge_bases
    ADD COLUMN IF NOT EXISTS space_type VARCHAR(32) NOT NULL DEFAULT 'department_project';

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1
          FROM pg_constraint
         WHERE conname = 'chk_knowledge_bases_space_type'
    ) THEN
        ALTER TABLE knowledge_bases
            ADD CONSTRAINT chk_knowledge_bases_space_type
            CHECK (space_type IN ('public_plaza', 'department_project', 'personal_vault'));
    END IF;
END $$;

CREATE INDEX IF NOT EXISTS idx_knowledge_bases_tenant_space_type
    ON knowledge_bases(tenant_id, space_type)
    WHERE deleted_at IS NULL;

-- 2. Space-level four-tier RBAC membership table
CREATE TABLE IF NOT EXISTS space_members (
    id          BIGSERIAL PRIMARY KEY,
    space_id    VARCHAR(36) NOT NULL,
    user_id     VARCHAR(36) NOT NULL,
    role        VARCHAR(20) NOT NULL DEFAULT 'viewer',
    created_at  TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at  TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT CURRENT_TIMESTAMP,
    deleted_at  TIMESTAMP WITH TIME ZONE,
    CONSTRAINT chk_space_members_role CHECK (role IN ('space_admin', 'editor', 'contributor', 'viewer'))
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_space_members_space_user_unique
    ON space_members(space_id, user_id)
    WHERE deleted_at IS NULL;

CREATE INDEX IF NOT EXISTS idx_space_members_user_id
    ON space_members(user_id)
    WHERE deleted_at IS NULL;

CREATE INDEX IF NOT EXISTS idx_space_members_space_id
    ON space_members(space_id)
    WHERE deleted_at IS NULL;

-- Backfill existing Space creators as space_admin so existing data remains accessible.
INSERT INTO space_members (space_id, user_id, role, created_at, updated_at)
SELECT kb.id,
       kb.creator_id,
       'space_admin',
       CURRENT_TIMESTAMP,
       CURRENT_TIMESTAMP
  FROM knowledge_bases kb
 WHERE kb.deleted_at IS NULL
   AND kb.creator_id IS NOT NULL
   AND kb.creator_id <> ''
ON CONFLICT DO NOTHING;

-- 3. Document uploader tracking for Contributor mutation ownership checks
ALTER TABLE knowledges
    ADD COLUMN IF NOT EXISTS creator_id VARCHAR(36) NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS idx_knowledges_kb_creator
    ON knowledges(knowledge_base_id, creator_id)
    WHERE deleted_at IS NULL;
