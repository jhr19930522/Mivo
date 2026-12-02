-- Migration 000139 Down: Roll back PostgreSQL pinyin metadata search columns and indexes

DROP INDEX IF EXISTS idx_knowledge_tag_relations_tag_knowledge;
DROP INDEX IF EXISTS idx_knowledge_tags_name_trgm;
DROP INDEX IF EXISTS idx_knowledges_pinyin_prefix;
DROP INDEX IF EXISTS idx_knowledges_pinyin_initials_prefix;
DROP INDEX IF EXISTS idx_knowledges_file_type_trgm;
DROP INDEX IF EXISTS idx_knowledges_pinyin_initials_trgm;
DROP INDEX IF EXISTS idx_knowledges_pinyin_trgm;
DROP INDEX IF EXISTS idx_knowledges_folder_path_trgm;
DROP INDEX IF EXISTS idx_knowledges_title_trgm;
DROP INDEX IF EXISTS idx_knowledges_file_name_trgm;
DROP INDEX IF EXISTS idx_knowledges_space_active_updated;

ALTER TABLE knowledges DROP COLUMN IF EXISTS pinyin_initials;
ALTER TABLE knowledges DROP COLUMN IF EXISTS pinyin;
