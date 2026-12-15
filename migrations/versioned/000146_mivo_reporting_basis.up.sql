-- Migration: 000146_mivo_reporting_basis
-- Implements Mivo Regulatory Reporting Basis schema (GLOSSARY.md, ADR-0009, ADR-0010, ADR-0011):
--   1. knowledge_bases.reporting_basis_config: opt-in Space-level basis role ("standard" | "bank").
--   2. space_source_banks: confidential Source Bank metadata (never serialized with knowledge_bases).
--   3. reporting_system_versions: Standard Basis regulation versions per Reporting System.
--   4. reporting_tables: Reporting Tables per regulation version with pg_trgm/pinyin search indexes.
--   5. reporting_items: Reporting Items per Reporting Table with pg_trgm/pinyin search indexes.
--   6. reporting_item_correspondences: version-bound cross-system Item Correspondences.
--   7. bank_bases: whole-versioned Bank Bases with max-one-active-draft partial unique index.
--   8. basis_segments: business-line / data-source Basis Segments whose union defines a Bank Basis.
--   9. item_mappings: per-(segment, item) business & technical Item Mappings.
--  10. basis_format_profiles: reusable confirmed extraction plans indexed by header fingerprint.
--  11. basis_import_jobs: async analyze/preview/apply import job records with de-identification hits.

CREATE EXTENSION IF NOT EXISTS pg_trgm;

-- 1. Opt-in Space-level Reporting Basis role ("standard" | "bank")
ALTER TABLE knowledge_bases
    ADD COLUMN IF NOT EXISTS reporting_basis_config JSONB;

-- 2. Source Bank (ADR-0009): stored separately, never serialized with knowledge_bases
CREATE TABLE IF NOT EXISTS space_source_banks (
    knowledge_base_id VARCHAR(36) PRIMARY KEY,
    tenant_id         BIGINT NOT NULL,
    real_name         VARCHAR(255) NOT NULL,
    aliases           JSONB NOT NULL DEFAULT '[]'::jsonb,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_space_source_banks_tenant
    ON space_source_banks (tenant_id);

-- 3. Reporting System Versions (Standard Basis per regulation version)
CREATE TABLE IF NOT EXISTS reporting_system_versions (
    id                   VARCHAR(36) PRIMARY KEY,
    tenant_id            BIGINT NOT NULL,
    knowledge_base_id    VARCHAR(36) NOT NULL,
    system_code          VARCHAR(32) NOT NULL CHECK (system_code IN ('east', 'one_table', 'r1104', 'fin_base_data', 'pboc_central')),
    version_label        VARCHAR(64) NOT NULL,
    effective_from       DATE,
    effective_to         DATE,
    source_knowledge_ids JSONB NOT NULL DEFAULT '[]'::jsonb,
    pending_verification BOOLEAN NOT NULL DEFAULT false,
    created_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    deleted_at           TIMESTAMPTZ,
    UNIQUE (tenant_id, knowledge_base_id, system_code, version_label)
);

CREATE INDEX IF NOT EXISTS idx_reporting_system_versions_kb_system
    ON reporting_system_versions (knowledge_base_id, system_code)
    WHERE deleted_at IS NULL;

CREATE INDEX IF NOT EXISTS idx_reporting_system_versions_tenant_kb
    ON reporting_system_versions (tenant_id, knowledge_base_id)
    WHERE deleted_at IS NULL;

CREATE INDEX IF NOT EXISTS idx_reporting_system_versions_source_kids_gin
    ON reporting_system_versions USING gin (source_knowledge_ids);

-- 4. Reporting Tables
CREATE TABLE IF NOT EXISTS reporting_tables (
    id                VARCHAR(36) PRIMARY KEY,
    tenant_id         BIGINT NOT NULL,
    knowledge_base_id VARCHAR(36) NOT NULL,
    system_version_id VARCHAR(36) NOT NULL,
    code              VARCHAR(64),
    name              VARCHAR(255) NOT NULL,
    collection_scope  TEXT,
    regulator_notes   TEXT,
    frequency         VARCHAR(16),
    load_type         VARCHAR(16),
    enabled_from      DATE,
    disabled_from     DATE,
    seq               INT NOT NULL DEFAULT 0,
    source_anchor     JSONB,
    pinyin            TEXT NOT NULL DEFAULT '',
    pinyin_initials   VARCHAR(255) NOT NULL DEFAULT '',
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    deleted_at        TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS idx_reporting_tables_kb_version_seq
    ON reporting_tables (knowledge_base_id, system_version_id, seq)
    WHERE deleted_at IS NULL;

CREATE INDEX IF NOT EXISTS idx_reporting_tables_version
    ON reporting_tables (system_version_id)
    WHERE deleted_at IS NULL;

CREATE INDEX IF NOT EXISTS idx_reporting_tables_name_trgm
    ON reporting_tables USING gin (lower(name) gin_trgm_ops)
    WHERE deleted_at IS NULL;

CREATE INDEX IF NOT EXISTS idx_reporting_tables_code_trgm
    ON reporting_tables USING gin (lower(coalesce(code, '')) gin_trgm_ops)
    WHERE deleted_at IS NULL;

CREATE INDEX IF NOT EXISTS idx_reporting_tables_pinyin_trgm
    ON reporting_tables USING gin (lower(pinyin) gin_trgm_ops)
    WHERE deleted_at IS NULL;

CREATE INDEX IF NOT EXISTS idx_reporting_tables_pinyin_initials_trgm
    ON reporting_tables USING gin (lower(pinyin_initials) gin_trgm_ops)
    WHERE deleted_at IS NULL;

-- 5. Reporting Items
CREATE TABLE IF NOT EXISTS reporting_items (
    id                   VARCHAR(36) PRIMARY KEY,
    tenant_id            BIGINT NOT NULL,
    knowledge_base_id    VARCHAR(36) NOT NULL,
    table_id             VARCHAR(36) NOT NULL,
    code                 VARCHAR(64),
    name                 VARCHAR(255) NOT NULL,
    name_en              VARCHAR(128),
    data_format          VARCHAR(64),
    definition           TEXT,
    filling_rule         TEXT,
    code_values          TEXT,
    is_formula           BOOLEAN NOT NULL DEFAULT false,
    formula              TEXT,
    enabled_from         DATE,
    disabled_from        DATE,
    seq                  INT NOT NULL DEFAULT 0,
    source_anchor        JSONB,
    pending_verification BOOLEAN NOT NULL DEFAULT false,
    pinyin               TEXT NOT NULL DEFAULT '',
    pinyin_initials      VARCHAR(255) NOT NULL DEFAULT '',
    created_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    deleted_at           TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS idx_reporting_items_table_seq
    ON reporting_items (table_id, seq)
    WHERE deleted_at IS NULL;

CREATE INDEX IF NOT EXISTS idx_reporting_items_kb_table
    ON reporting_items (knowledge_base_id, table_id)
    WHERE deleted_at IS NULL;

CREATE INDEX IF NOT EXISTS idx_reporting_items_name_trgm
    ON reporting_items USING gin (lower(name) gin_trgm_ops)
    WHERE deleted_at IS NULL;

CREATE INDEX IF NOT EXISTS idx_reporting_items_code_trgm
    ON reporting_items USING gin (lower(coalesce(code, '')) gin_trgm_ops)
    WHERE deleted_at IS NULL;

CREATE INDEX IF NOT EXISTS idx_reporting_items_pinyin_trgm
    ON reporting_items USING gin (lower(pinyin) gin_trgm_ops)
    WHERE deleted_at IS NULL;

CREATE INDEX IF NOT EXISTS idx_reporting_items_pinyin_initials_trgm
    ON reporting_items USING gin (lower(pinyin_initials) gin_trgm_ops)
    WHERE deleted_at IS NULL;

-- 6. Reporting Item Correspondences (bound to regulation versions on both sides)
CREATE TABLE IF NOT EXISTS reporting_item_correspondences (
    id                VARCHAR(36) PRIMARY KEY,
    tenant_id         BIGINT NOT NULL,
    knowledge_base_id VARCHAR(36) NOT NULL,
    from_item_id      VARCHAR(36) NOT NULL,
    to_item_id        VARCHAR(36) NOT NULL,
    from_version_id   VARCHAR(36) NOT NULL,
    to_version_id     VARCHAR(36) NOT NULL,
    relation          VARCHAR(16) NOT NULL CHECK (relation IN ('identical', 'differs')),
    diff_note         TEXT,
    source_note       TEXT,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    deleted_at        TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS idx_reporting_item_corr_from
    ON reporting_item_correspondences (from_item_id)
    WHERE deleted_at IS NULL;

CREATE INDEX IF NOT EXISTS idx_reporting_item_corr_to
    ON reporting_item_correspondences (to_item_id)
    WHERE deleted_at IS NULL;

CREATE INDEX IF NOT EXISTS idx_reporting_item_corr_kb_versions
    ON reporting_item_correspondences (knowledge_base_id, from_version_id, to_version_id)
    WHERE deleted_at IS NULL;

-- 7. Bank Bases (ADR-0011: whole-versioned per Space + Reporting Table)
CREATE TABLE IF NOT EXISTS bank_bases (
    id                 VARCHAR(36) PRIMARY KEY,
    tenant_id          BIGINT NOT NULL,
    knowledge_base_id  VARCHAR(36) NOT NULL,
    reporting_table_id VARCHAR(36) NOT NULL,
    version_no         INT NOT NULL,
    status             VARCHAR(16) NOT NULL CHECK (status IN ('draft', 'published')),
    effective_from     DATE,
    effective_to       DATE,
    change_note        TEXT,
    created_by         VARCHAR(36),
    published_by       VARCHAR(36),
    published_at       TIMESTAMPTZ,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    deleted_at         TIMESTAMPTZ,
    UNIQUE (knowledge_base_id, reporting_table_id, version_no)
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_bank_bases_one_draft
    ON bank_bases (knowledge_base_id, reporting_table_id)
    WHERE status = 'draft' AND deleted_at IS NULL;

CREATE INDEX IF NOT EXISTS idx_bank_bases_kb_table_status
    ON bank_bases (knowledge_base_id, reporting_table_id, status, version_no DESC)
    WHERE deleted_at IS NULL;

-- 8. Basis Segments (union slices of a Bank Basis)
CREATE TABLE IF NOT EXISTS basis_segments (
    id                VARCHAR(36) PRIMARY KEY,
    tenant_id         BIGINT NOT NULL,
    knowledge_base_id VARCHAR(36) NOT NULL,
    bank_basis_id     VARCHAR(36) NOT NULL,
    seq               INT NOT NULL DEFAULT 0,
    name              VARCHAR(255) NOT NULL,
    source_systems    TEXT,
    source_screens    TEXT,
    collection_scope  TEXT,
    filters           TEXT,
    business_rules    TEXT,
    remarks           TEXT,
    tech_main_table   TEXT,
    tech_joins        TEXT,
    tech_conditions   TEXT,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    deleted_at        TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS idx_basis_segments_basis_seq
    ON basis_segments (bank_basis_id, seq)
    WHERE deleted_at IS NULL;

CREATE INDEX IF NOT EXISTS idx_basis_segments_kb
    ON basis_segments (knowledge_base_id)
    WHERE deleted_at IS NULL;

CREATE INDEX IF NOT EXISTS idx_basis_segments_name_trgm
    ON basis_segments USING gin (lower(name) gin_trgm_ops)
    WHERE deleted_at IS NULL;

-- 9. Item Mappings (business + technical facets per segment x reporting item)
CREATE TABLE IF NOT EXISTS item_mappings (
    id                VARCHAR(36) PRIMARY KEY,
    tenant_id         BIGINT NOT NULL,
    knowledge_base_id VARCHAR(36) NOT NULL,
    segment_id        VARCHAR(36) NOT NULL,
    reporting_item_id VARCHAR(36) NOT NULL,
    source_system     TEXT,
    screen            TEXT,
    screen_field      TEXT,
    business_rule     TEXT,
    remarks           TEXT,
    mapping_method    VARCHAR(16) CHECK (mapping_method IN ('direct', 'derived', 'fixed', 'manual', 'formula', 'none')),
    expression        TEXT,
    source_fields     JSONB NOT NULL DEFAULT '[]'::jsonb,
    measure           TEXT,
    dimension_filter  TEXT,
    satisfaction      VARCHAR(16) CHECK (satisfaction IN ('full', 'partial', 'none', 'pending')),
    satisfaction_note TEXT,
    open_question     TEXT,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    deleted_at        TIMESTAMPTZ,
    UNIQUE (segment_id, reporting_item_id)
);

CREATE INDEX IF NOT EXISTS idx_item_mappings_segment
    ON item_mappings (segment_id)
    WHERE deleted_at IS NULL;

CREATE INDEX IF NOT EXISTS idx_item_mappings_item
    ON item_mappings (reporting_item_id)
    WHERE deleted_at IS NULL;

CREATE INDEX IF NOT EXISTS idx_item_mappings_kb
    ON item_mappings (knowledge_base_id)
    WHERE deleted_at IS NULL;

-- 10. Basis Format Profiles (reusable confirmed extraction plans)
CREATE TABLE IF NOT EXISTS basis_format_profiles (
    id          VARCHAR(36) PRIMARY KEY,
    tenant_id   BIGINT NOT NULL,
    name        VARCHAR(255) NOT NULL,
    fingerprint VARCHAR(64) NOT NULL,
    plan        JSONB NOT NULL DEFAULT '{}'::jsonb,
    use_count   INT NOT NULL DEFAULT 0,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    deleted_at  TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS idx_basis_format_profiles_tenant_fp
    ON basis_format_profiles (tenant_id, fingerprint)
    WHERE deleted_at IS NULL;

-- 11. Basis Import Jobs (async analyze -> review -> apply lifecycle)
CREATE TABLE IF NOT EXISTS basis_import_jobs (
    id                VARCHAR(36) PRIMARY KEY,
    tenant_id         BIGINT NOT NULL,
    knowledge_base_id VARCHAR(36) NOT NULL,
    source            VARCHAR(16) NOT NULL CHECK (source IN ('upload', 'knowledge')),
    knowledge_id      VARCHAR(36),
    file_path         TEXT,
    target            VARCHAR(16) NOT NULL CHECK (target IN ('standard', 'bank')),
    status            VARCHAR(24) NOT NULL CHECK (status IN ('analyzing', 'awaiting_review', 'applying', 'applied', 'failed')),
    plan              JSONB,
    preview           JSONB,
    deidentify_hits   JSONB,
    profile_id        VARCHAR(36),
    error             TEXT,
    created_by        VARCHAR(36),
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    deleted_at        TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS idx_basis_import_jobs_kb_created
    ON basis_import_jobs (knowledge_base_id, created_at DESC)
    WHERE deleted_at IS NULL;

CREATE INDEX IF NOT EXISTS idx_basis_import_jobs_tenant_status
    ON basis_import_jobs (tenant_id, status)
    WHERE deleted_at IS NULL;
