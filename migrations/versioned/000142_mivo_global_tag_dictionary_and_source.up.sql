-- Migration: 000142_mivo_global_tag_dictionary_and_source
-- Introduces Mivo's global Tag Dictionary maintained by System Admins and
-- tag provenance tracking ('manual' vs 'ai') on document tag relations (Issue #8):
--   1. global_tag_dictionary: company-wide controlled vocabulary of standard Tags
--      with unique active name (case-insensitive).
--   2. knowledge_tag_relations.source: 'manual' (default) or 'ai' so AI Auto-Tagging
--      and Space-wide backfill can union-merge without deleting or overwriting manual Tags.

-- 1. Global Tag Dictionary table
CREATE TABLE IF NOT EXISTS global_tag_dictionary (
    id          VARCHAR(36) PRIMARY KEY,
    name        VARCHAR(128) NOT NULL,
    color       VARCHAR(32) NOT NULL DEFAULT '',
    category    VARCHAR(64) NOT NULL DEFAULT '',
    description TEXT NOT NULL DEFAULT '',
    sort_order  INTEGER NOT NULL DEFAULT 0,
    created_by  VARCHAR(36) NOT NULL DEFAULT '',
    created_at  TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at  TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT CURRENT_TIMESTAMP,
    deleted_at  TIMESTAMP WITH TIME ZONE
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_global_tag_dictionary_active_name
    ON global_tag_dictionary(LOWER(name))
    WHERE deleted_at IS NULL;

CREATE INDEX IF NOT EXISTS idx_global_tag_dictionary_category_sort
    ON global_tag_dictionary(category, sort_order, created_at)
    WHERE deleted_at IS NULL;

-- 2. Tag relation provenance ('manual' vs 'ai') on knowledge_tag_relations
ALTER TABLE knowledge_tag_relations
    ADD COLUMN IF NOT EXISTS source VARCHAR(16) NOT NULL DEFAULT 'manual';

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1
          FROM pg_constraint
         WHERE conname = 'chk_knowledge_tag_relations_source'
    ) THEN
        ALTER TABLE knowledge_tag_relations
            ADD CONSTRAINT chk_knowledge_tag_relations_source
            CHECK (source IN ('manual', 'ai'));
    END IF;
END $$;

CREATE INDEX IF NOT EXISTS idx_ktr_knowledge_source
    ON knowledge_tag_relations(knowledge_id, source);
