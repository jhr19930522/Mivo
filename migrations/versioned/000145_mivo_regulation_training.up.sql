-- Migration: 000145_mivo_regulation_training
-- Implements Mivo Wave 2 Regulatory Enrichment, Multi-Hop Clause Graph,
-- Citation Corrections, Training Synthesis, Golden Dataset, and Model Versions
-- (GLOSSARY.md, ADR-0007, ADR-0008):
--   1. clause_relations: directed typed links between Clauses or external regulations.
--   2. citation_corrections: Member judgments marking wrongly cited Clauses.
--   3. training_samples: synthetic and correction-derived reranker training tuples.
--   4. golden_items: System Admin-curated local evaluation set (never exported).
--   5. training_exports: immutable audit records of exported training bundles.
--   6. model_versions: uploaded, evaluated, active, and retired reranker weights.

-- 1. Clause Relations (Multi-Hop Clause Graph)
CREATE TABLE IF NOT EXISTS clause_relations (
    id               VARCHAR(36) PRIMARY KEY,
    tenant_id        BIGINT NOT NULL,
    src_knowledge_id VARCHAR(36) NOT NULL,
    src_clause_key   VARCHAR(128) NOT NULL,
    dst_knowledge_id VARCHAR(36),
    dst_clause_key   VARCHAR(128),
    dst_external_ref TEXT,
    relation_type    VARCHAR(16) NOT NULL CHECK (relation_type IN ('references', 'amends', 'repeals', 'supplements', 'exception_to')),
    extractor        VARCHAR(8) NOT NULL CHECK (extractor IN ('regex', 'llm', 'manual')),
    confidence       REAL,
    evidence         TEXT,
    state            VARCHAR(12) NOT NULL DEFAULT 'active' CHECK (state IN ('active', 'rejected')),
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_clause_rel_src
    ON clause_relations (src_knowledge_id, src_clause_key)
    WHERE state = 'active';

CREATE INDEX IF NOT EXISTS idx_clause_rel_dst
    ON clause_relations (dst_knowledge_id, dst_clause_key)
    WHERE state = 'active';

CREATE INDEX IF NOT EXISTS idx_clause_rel_tenant_src
    ON clause_relations (tenant_id, src_knowledge_id);

-- 2. Citation Corrections
CREATE TABLE IF NOT EXISTS citation_corrections (
    id                   VARCHAR(36) PRIMARY KEY,
    tenant_id            BIGINT NOT NULL,
    session_id           VARCHAR(36),
    message_id           VARCHAR(36),
    query                TEXT NOT NULL,
    wrong_knowledge_id   VARCHAR(36),
    wrong_clause_key     VARCHAR(128),
    correct_knowledge_id VARCHAR(36),
    correct_clause_key   VARCHAR(128),
    is_trap_candidate    BOOLEAN NOT NULL DEFAULT false,
    corrected_by         VARCHAR(36) NOT NULL,
    created_at           TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_citation_corrections_tenant_created
    ON citation_corrections (tenant_id, created_at DESC);

CREATE INDEX IF NOT EXISTS idx_citation_corrections_wrong
    ON citation_corrections (wrong_knowledge_id, wrong_clause_key);

-- 3. Training Samples
CREATE TABLE IF NOT EXISTS training_samples (
    id                    VARCHAR(36) PRIMARY KEY,
    tenant_id             BIGINT NOT NULL,
    query                 TEXT NOT NULL,
    positive_knowledge_id VARCHAR(36) NOT NULL,
    positive_clause_key   VARCHAR(128) NOT NULL,
    positive_text         TEXT NOT NULL,
    negatives             JSONB NOT NULL DEFAULT '[]'::jsonb,
    origin                VARCHAR(12) NOT NULL CHECK (origin IN ('synthetic', 'correction')),
    correction_id         VARCHAR(36),
    teacher_model_id      VARCHAR(64),
    state                 VARCHAR(12) NOT NULL DEFAULT 'active' CHECK (state IN ('active', 'rejected')),
    rejected_by           VARCHAR(36),
    last_export_id        VARCHAR(36),
    created_at            TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_training_samples_state_origin_created
    ON training_samples (state, origin, created_at DESC);

CREATE INDEX IF NOT EXISTS idx_training_samples_positive
    ON training_samples (positive_knowledge_id, positive_clause_key);

-- 4. Golden Dataset Items (local-only evaluation set, never exported)
CREATE TABLE IF NOT EXISTS golden_items (
    id          VARCHAR(36) PRIMARY KEY,
    tenant_id   BIGINT NOT NULL,
    query       TEXT NOT NULL,
    expected    JSONB NOT NULL DEFAULT '[]'::jsonb,
    distractors JSONB NOT NULL DEFAULT '[]'::jsonb,
    is_trap     BOOLEAN NOT NULL DEFAULT false,
    origin      VARCHAR(12) NOT NULL CHECK (origin IN ('manual', 'correction')),
    created_by  VARCHAR(36) NOT NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    deleted_at  TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS idx_golden_items_deleted_trap
    ON golden_items (deleted_at, is_trap);

-- 5. Training Exports
CREATE TABLE IF NOT EXISTS training_exports (
    id           VARCHAR(36) PRIMARY KEY,
    created_by   VARCHAR(36) NOT NULL,
    sample_count INT NOT NULL,
    manifest     JSONB NOT NULL DEFAULT '{}'::jsonb,
    object_path  TEXT NOT NULL,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- 6. Model Versions (Reranker Gatekeeper & Hot-Reload Registry)
CREATE TABLE IF NOT EXISTS model_versions (
    id           VARCHAR(36) PRIMARY KEY,
    model_role   VARCHAR(16) NOT NULL CHECK (model_role IN ('reranker')),
    version      VARCHAR(64) NOT NULL UNIQUE,
    sha256       VARCHAR(64) NOT NULL,
    export_id    VARCHAR(36),
    state        VARCHAR(12) NOT NULL CHECK (state IN ('uploaded', 'evaluating', 'rejected', 'active', 'retired')),
    eval_report  JSONB,
    activated_at TIMESTAMPTZ,
    created_by   VARCHAR(36) NOT NULL,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_model_versions_role_state
    ON model_versions (model_role, state);
