-- Migration: 000139_mivo_pinyin_metadata_search
-- Implements Mivo's Everything-style sub-20ms metadata search directly in
-- PostgreSQL without Meilisearch (ADR-0003, Issue #4):
--   1. Adds pre-computed full Chinese pinyin and pinyin_initials columns to knowledges.
--   2. Adds pg_trgm GIN indexes over lower(file_name), lower(title), lower(folder_path),
--      lower(pinyin), lower(pinyin_initials), lower(file_type), and lower(knowledge_tags.name).
--   3. Adds supporting B-tree pattern_ops and Space pre-filter indexes for sub-20ms
--      prefix initials lookup (e.g. "zp" -> "zpzd") scoped to authorized Spaces.

CREATE EXTENSION IF NOT EXISTS pg_trgm;

-- 1. Pre-computed Chinese pinyin metadata columns on knowledges
ALTER TABLE knowledges
    ADD COLUMN IF NOT EXISTS pinyin TEXT NOT NULL DEFAULT '';

ALTER TABLE knowledges
    ADD COLUMN IF NOT EXISTS pinyin_initials VARCHAR(255) NOT NULL DEFAULT '';

-- 2. Space-scoped pre-filter + recency ordering index
CREATE INDEX IF NOT EXISTS idx_knowledges_space_active_updated
    ON knowledges (tenant_id, knowledge_base_id, updated_at DESC)
    WHERE deleted_at IS NULL;

-- 3. pg_trgm GIN indexes for fast substring matching across metadata fields
CREATE INDEX IF NOT EXISTS idx_knowledges_file_name_trgm
    ON knowledges USING gin (lower(file_name) gin_trgm_ops)
    WHERE deleted_at IS NULL;

CREATE INDEX IF NOT EXISTS idx_knowledges_title_trgm
    ON knowledges USING gin (lower(title) gin_trgm_ops)
    WHERE deleted_at IS NULL;

CREATE INDEX IF NOT EXISTS idx_knowledges_folder_path_trgm
    ON knowledges USING gin (lower(folder_path) gin_trgm_ops)
    WHERE deleted_at IS NULL;

CREATE INDEX IF NOT EXISTS idx_knowledges_pinyin_trgm
    ON knowledges USING gin (lower(pinyin) gin_trgm_ops)
    WHERE deleted_at IS NULL;

CREATE INDEX IF NOT EXISTS idx_knowledges_pinyin_initials_trgm
    ON knowledges USING gin (lower(pinyin_initials) gin_trgm_ops)
    WHERE deleted_at IS NULL;

CREATE INDEX IF NOT EXISTS idx_knowledges_file_type_trgm
    ON knowledges USING gin (lower(file_type) gin_trgm_ops)
    WHERE deleted_at IS NULL;

-- 4. Prefix pattern indexes for ultra-fast 1-2 character pinyin initials lookup
CREATE INDEX IF NOT EXISTS idx_knowledges_pinyin_initials_prefix
    ON knowledges (lower(pinyin_initials) varchar_pattern_ops)
    WHERE deleted_at IS NULL AND pinyin_initials <> '';

CREATE INDEX IF NOT EXISTS idx_knowledges_pinyin_prefix
    ON knowledges (lower(pinyin) text_pattern_ops)
    WHERE deleted_at IS NULL AND pinyin <> '';

-- 5. Tag name pg_trgm index + reverse relation lookup for fast Tag matching
CREATE INDEX IF NOT EXISTS idx_knowledge_tags_name_trgm
    ON knowledge_tags USING gin (lower(name) gin_trgm_ops);

CREATE INDEX IF NOT EXISTS idx_knowledge_tag_relations_tag_knowledge
    ON knowledge_tag_relations (tag_id, knowledge_id);
