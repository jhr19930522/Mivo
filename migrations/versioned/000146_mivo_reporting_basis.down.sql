-- Rollback: 000146_mivo_reporting_basis

DROP INDEX IF EXISTS idx_basis_import_jobs_tenant_status;
DROP INDEX IF EXISTS idx_basis_import_jobs_kb_created;
DROP TABLE IF EXISTS basis_import_jobs;

DROP INDEX IF EXISTS idx_basis_format_profiles_tenant_fp;
DROP TABLE IF EXISTS basis_format_profiles;

DROP INDEX IF EXISTS idx_item_mappings_kb;
DROP INDEX IF EXISTS idx_item_mappings_item;
DROP INDEX IF EXISTS idx_item_mappings_segment;
DROP TABLE IF EXISTS item_mappings;

DROP INDEX IF EXISTS idx_basis_segments_name_trgm;
DROP INDEX IF EXISTS idx_basis_segments_kb;
DROP INDEX IF EXISTS idx_basis_segments_basis_seq;
DROP TABLE IF EXISTS basis_segments;

DROP INDEX IF EXISTS idx_bank_bases_kb_table_status;
DROP INDEX IF EXISTS idx_bank_bases_one_draft;
DROP TABLE IF EXISTS bank_bases;

DROP INDEX IF EXISTS idx_reporting_item_corr_kb_versions;
DROP INDEX IF EXISTS idx_reporting_item_corr_to;
DROP INDEX IF EXISTS idx_reporting_item_corr_from;
DROP TABLE IF EXISTS reporting_item_correspondences;

DROP INDEX IF EXISTS idx_reporting_items_pinyin_initials_trgm;
DROP INDEX IF EXISTS idx_reporting_items_pinyin_trgm;
DROP INDEX IF EXISTS idx_reporting_items_code_trgm;
DROP INDEX IF EXISTS idx_reporting_items_name_trgm;
DROP INDEX IF EXISTS idx_reporting_items_kb_table;
DROP INDEX IF EXISTS idx_reporting_items_table_seq;
DROP TABLE IF EXISTS reporting_items;

DROP INDEX IF EXISTS idx_reporting_tables_pinyin_initials_trgm;
DROP INDEX IF EXISTS idx_reporting_tables_pinyin_trgm;
DROP INDEX IF EXISTS idx_reporting_tables_code_trgm;
DROP INDEX IF EXISTS idx_reporting_tables_name_trgm;
DROP INDEX IF EXISTS idx_reporting_tables_version;
DROP INDEX IF EXISTS idx_reporting_tables_kb_version_seq;
DROP TABLE IF EXISTS reporting_tables;

DROP INDEX IF EXISTS idx_reporting_system_versions_source_kids_gin;
DROP INDEX IF EXISTS idx_reporting_system_versions_tenant_kb;
DROP INDEX IF EXISTS idx_reporting_system_versions_kb_system;
DROP TABLE IF EXISTS reporting_system_versions;

DROP INDEX IF EXISTS idx_space_source_banks_tenant;
DROP TABLE IF EXISTS space_source_banks;

ALTER TABLE knowledge_bases
    DROP COLUMN IF EXISTS reporting_basis_config;
