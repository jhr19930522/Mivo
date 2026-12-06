-- Migration: 000144_mivo_regulation_mode
-- Implements Mivo Wave 1 Regulatory Compliance Mode schema (GLOSSARY.md):
--   1. knowledge_bases.regulation_config: opt-in Space-level Regulation Mode policy (JSONB).
--   2. knowledges: regulatory metadata columns (doc_number, issuing_authority,
--      effective_date, effectiveness_status, effectiveness_source, business_lines,
--      regulation_meta_source) + CHECK constraints and retrieval/trgm/GIN indexes.
--   3. chunks.clause_key: stable structural Clause key linking Chunks to Clauses.
--   4. regulation_clauses: canonical Clause entities with stable IDs across re-parse.
--   5. supersede_candidates: suspected new-version / duplicate pairings for Member review.

CREATE EXTENSION IF NOT EXISTS pg_trgm;

-- 1. Opt-in Regulation Mode config on knowledge_bases
ALTER TABLE knowledge_bases
    ADD COLUMN IF NOT EXISTS regulation_config JSONB;

-- 2. Regulatory metadata columns on knowledges
ALTER TABLE knowledges
    ADD COLUMN IF NOT EXISTS doc_number VARCHAR(128);

ALTER TABLE knowledges
    ADD COLUMN IF NOT EXISTS issuing_authority VARCHAR(255);

ALTER TABLE knowledges
    ADD COLUMN IF NOT EXISTS effective_date DATE;

ALTER TABLE knowledges
    ADD COLUMN IF NOT EXISTS effectiveness_status VARCHAR(32);

ALTER TABLE knowledges
    ADD COLUMN IF NOT EXISTS effectiveness_source VARCHAR(16);

ALTER TABLE knowledges
    ADD COLUMN IF NOT EXISTS business_lines JSONB NOT NULL DEFAULT '[]'::jsonb;

ALTER TABLE knowledges
    ADD COLUMN IF NOT EXISTS regulation_meta_source JSONB NOT NULL DEFAULT '{}'::jsonb;

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1
          FROM pg_constraint
         WHERE conname = 'chk_knowledges_effectiveness_status'
    ) THEN
        ALTER TABLE knowledges
            ADD CONSTRAINT chk_knowledges_effectiveness_status
            CHECK (effectiveness_status IN ('effective', 'partially_amended', 'repealed', 'not_yet_effective'));
    END IF;
END $$;

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1
          FROM pg_constraint
         WHERE conname = 'chk_knowledges_effectiveness_source'
    ) THEN
        ALTER TABLE knowledges
            ADD CONSTRAINT chk_knowledges_effectiveness_source
            CHECK (effectiveness_source IN ('default', 'date_rule', 'manual'));
    END IF;
END $$;

CREATE INDEX IF NOT EXISTS idx_knowledges_kb_effectiveness
    ON knowledges (knowledge_base_id, effectiveness_status)
    WHERE deleted_at IS NULL;

CREATE INDEX IF NOT EXISTS idx_knowledges_doc_number_trgm
    ON knowledges USING gin (doc_number gin_trgm_ops);

CREATE INDEX IF NOT EXISTS idx_knowledges_business_lines_gin
    ON knowledges USING gin (business_lines);

-- 3. Clause key link on chunks
ALTER TABLE chunks
    ADD COLUMN IF NOT EXISTS clause_key VARCHAR(128);

CREATE INDEX IF NOT EXISTS idx_chunks_knowledge_clause_key
    ON chunks (knowledge_id, clause_key)
    WHERE clause_key IS NOT NULL;

-- 4. Canonical regulatory Clauses table
CREATE TABLE IF NOT EXISTS regulation_clauses (
    id                   VARCHAR(36) PRIMARY KEY,
    tenant_id            BIGINT NOT NULL,
    knowledge_base_id    VARCHAR(36) NOT NULL,
    knowledge_id         VARCHAR(36) NOT NULL,
    clause_key           VARCHAR(128) NOT NULL,
    label                VARCHAR(64) NOT NULL,
    breadcrumb           TEXT NOT NULL,
    ordinal              INT NOT NULL,
    content_hash         VARCHAR(64) NOT NULL,
    scenario_tags        JSONB NOT NULL DEFAULT '[]'::jsonb,
    plain_interpretation TEXT,
    enrich_status        VARCHAR(16) NOT NULL DEFAULT 'none',
    created_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    deleted_at           TIMESTAMPTZ,
    UNIQUE (knowledge_id, clause_key)
);

CREATE INDEX IF NOT EXISTS idx_regulation_clauses_kb_knowledge
    ON regulation_clauses (knowledge_base_id, knowledge_id);

CREATE INDEX IF NOT EXISTS idx_regulation_clauses_tenant_knowledge
    ON regulation_clauses (tenant_id, knowledge_id);

-- 5. Supersede Candidates table
CREATE TABLE IF NOT EXISTS supersede_candidates (
    id                VARCHAR(36) PRIMARY KEY,
    tenant_id         BIGINT NOT NULL,
    knowledge_base_id VARCHAR(36) NOT NULL,
    new_knowledge_id  VARCHAR(36) NOT NULL,
    old_knowledge_id  VARCHAR(36) NOT NULL,
    kind              VARCHAR(16) NOT NULL CHECK (kind IN ('duplicate', 'new_version')),
    title_similarity  REAL,
    clause_overlap    REAL,
    state             VARCHAR(24) NOT NULL DEFAULT 'pending' CHECK (state IN ('pending', 'marked_repealed', 'marked_partial', 'dismissed')),
    resolved_by       VARCHAR(36),
    resolved_at       TIMESTAMPTZ,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (new_knowledge_id, old_knowledge_id)
);

CREATE INDEX IF NOT EXISTS idx_supersede_candidates_kb_state
    ON supersede_candidates (knowledge_base_id, state);
