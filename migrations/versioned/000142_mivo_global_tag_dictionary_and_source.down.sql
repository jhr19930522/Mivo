-- Rollback: 000142_mivo_global_tag_dictionary_and_source

DROP INDEX IF EXISTS idx_ktr_knowledge_source;
ALTER TABLE knowledge_tag_relations
    DROP CONSTRAINT IF EXISTS chk_knowledge_tag_relations_source;
ALTER TABLE knowledge_tag_relations
    DROP COLUMN IF EXISTS source;

DROP INDEX IF EXISTS idx_global_tag_dictionary_category_sort;
DROP INDEX IF EXISTS idx_global_tag_dictionary_active_name;
DROP TABLE IF EXISTS global_tag_dictionary;
