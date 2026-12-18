-- Migration: 000147_mivo_shared_admin_models
--
-- 1. Add models.is_shared so models configured by a platform administrator in
--    Model Management are visible and callable by all users across workspaces,
--    and disappear for everyone as soon as the administrator deletes them.
-- 2. Cancel forced built-in status on the 4 legacy opencode models (demote
--    is_builtin = false, managed_by = '', is_shared = true) so administrators
--    can delete them cleanly through Model Management.
-- 3. Mark existing non-builtin models owned by system-admin workspaces as shared
--    so already-configured admin models become immediately callable by all users.

DO $$ BEGIN RAISE NOTICE '[Migration 000147] Adding models.is_shared and un-locking opencode models...'; END $$;

ALTER TABLE models
    ADD COLUMN IF NOT EXISTS is_shared BOOLEAN NOT NULL DEFAULT false;

CREATE INDEX IF NOT EXISTS idx_models_is_shared
    ON models (is_shared)
    WHERE is_shared = true;

UPDATE models
SET is_builtin = false,
    managed_by = '',
    is_shared  = true,
    updated_at = NOW()
WHERE deleted_at IS NULL
  AND (id LIKE 'opencode-%' OR COALESCE(parameters::text, '') ILIKE '%opencode%');

UPDATE models
SET is_builtin = false,
    managed_by = ''
WHERE deleted_at IS NOT NULL
  AND is_builtin = true
  AND (id LIKE 'opencode-%' OR COALESCE(parameters::text, '') ILIKE '%opencode%');

UPDATE models
SET is_shared  = true,
    updated_at = NOW()
WHERE deleted_at IS NULL
  AND is_builtin = false
  AND is_shared = false
  AND (
      tenant_id IN (
          SELECT tenant_id
          FROM users
          WHERE is_system_admin = true
            AND deleted_at IS NULL
            AND tenant_id > 0
      )
      OR tenant_id = 10000
  );

DO $$ BEGIN RAISE NOTICE '[Migration 000147] Done'; END $$;
