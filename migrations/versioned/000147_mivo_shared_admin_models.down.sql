-- Migration: 000147_mivo_shared_admin_models (down)

DROP INDEX IF EXISTS idx_models_is_shared;

ALTER TABLE models
    DROP COLUMN IF EXISTS is_shared;
