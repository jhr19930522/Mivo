-- Rollback: 000144_mivo_regulation_mode

DROP INDEX IF EXISTS idx_supersede_candidates_kb_state;
DROP TABLE IF EXISTS supersede_candidates;

DROP INDEX IF EXISTS idx_regulation_clauses_tenant_knowledge;
DROP INDEX IF EXISTS idx_regulation_clauses_kb_knowledge;
DROP TABLE IF EXISTS regulation_clauses;

DROP INDEX IF EXISTS idx_chunks_knowledge_clause_key;
ALTER TABLE chunks
    DROP COLUMN IF EXISTS clause_key;

DROP INDEX IF EXISTS idx_knowledges_business_lines_gin;
DROP INDEX IF EXISTS idx_knowledges_doc_number_trgm;
DROP INDEX IF EXISTS idx_knowledges_kb_effectiveness;

ALTER TABLE knowledges
    DROP CONSTRAINT IF EXISTS chk_knowledges_effectiveness_source;
ALTER TABLE knowledges
    DROP CONSTRAINT IF EXISTS chk_knowledges_effectiveness_status;

ALTER TABLE knowledges
    DROP COLUMN IF EXISTS regulation_meta_source;
ALTER TABLE knowledges
    DROP COLUMN IF EXISTS business_lines;
ALTER TABLE knowledges
    DROP COLUMN IF EXISTS effectiveness_source;
ALTER TABLE knowledges
    DROP COLUMN IF EXISTS effectiveness_status;
ALTER TABLE knowledges
    DROP COLUMN IF EXISTS effective_date;
ALTER TABLE knowledges
    DROP COLUMN IF EXISTS issuing_authority;
ALTER TABLE knowledges
    DROP COLUMN IF EXISTS doc_number;

ALTER TABLE knowledge_bases
    DROP COLUMN IF EXISTS regulation_config;
