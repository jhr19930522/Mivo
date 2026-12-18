// Package mivosqlite provides the single canonical SQLite DDL for Mivo's core
// tables so repository, handler, and integration tests never drift from GORM
// models or versioned PostgreSQL migrations (000138+).
//
// We maintain explicit SQLite DDL instead of relying purely on GORM AutoMigrate
// because models like types.KnowledgeBase carry PostgreSQL-specific `type:jsonb`
// tags that AutoMigrate does not translate consistently on SQLite. Schema parity
// against every Mivo GORM model and migration is enforced mechanically by
// TestMivoSQLiteSchemaMatchesModelsAndMigrations.
package mivosqlite

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// ModelsDDL creates the SQLite `models` table aligned with types.Model
// and migration 000147.
const ModelsDDL = `
CREATE TABLE IF NOT EXISTS models (
	id VARCHAR(64) PRIMARY KEY,
	tenant_id INTEGER NOT NULL,
	name VARCHAR(255) NOT NULL,
	display_name VARCHAR(255) NOT NULL DEFAULT '',
	type VARCHAR(50) NOT NULL,
	source VARCHAR(50) NOT NULL,
	description TEXT,
	parameters TEXT NOT NULL DEFAULT '{}',
	is_default BOOLEAN NOT NULL DEFAULT 0,
	is_builtin BOOLEAN NOT NULL DEFAULT 0,
	is_shared BOOLEAN NOT NULL DEFAULT 0,
	managed_by VARCHAR(32) NOT NULL DEFAULT '',
	status VARCHAR(50) NOT NULL DEFAULT 'active',
	created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
	updated_at DATETIME DEFAULT CURRENT_TIMESTAMP,
	deleted_at DATETIME
);
CREATE INDEX IF NOT EXISTS idx_models_is_shared
	ON models(is_shared)
	WHERE is_shared = 1;
`

// KnowledgeBasesDDL creates the SQLite `knowledge_bases` table aligned with
// types.KnowledgeBase and migrations 000138 / 000140 / 000143 / 000144 / 000146.
const KnowledgeBasesDDL = `
CREATE TABLE IF NOT EXISTS knowledge_bases (
	id VARCHAR(36) PRIMARY KEY,
	name VARCHAR(255) NOT NULL DEFAULT '',
	type VARCHAR(32) NOT NULL DEFAULT 'document',
	space_type VARCHAR(32) NOT NULL DEFAULT 'department_project',
	external_api_enabled BOOLEAN NOT NULL DEFAULT 0,
	index_schedule_mode VARCHAR(16) NOT NULL DEFAULT 'realtime',
	index_cron_expr VARCHAR(64) NOT NULL DEFAULT '',
	is_temporary BOOLEAN NOT NULL DEFAULT 0,
	description TEXT,
	tenant_id INTEGER NOT NULL,
	creator_id VARCHAR(36) NOT NULL DEFAULT '',
	chunking_config TEXT NOT NULL DEFAULT '{}',
	image_processing_config TEXT NOT NULL DEFAULT '{}',
	embedding_model_id VARCHAR(64) NOT NULL DEFAULT '',
	summary_model_id VARCHAR(64) NOT NULL DEFAULT '',
	vlm_config TEXT NOT NULL DEFAULT '{}',
	asr_config TEXT,
	storage_provider_config TEXT DEFAULT NULL,
	storage_backend_id VARCHAR(36) DEFAULT NULL,
	cos_config TEXT NOT NULL DEFAULT '{}',
	vector_store_id VARCHAR(36),
	extract_config TEXT NULL DEFAULT NULL,
	faq_config TEXT,
	question_generation_config TEXT NULL,
	auto_tag_config TEXT NULL,
	regulation_config TEXT NULL,
	reporting_basis_config TEXT NULL,
	profile_config TEXT,
	generated_profile TEXT,
	wiki_config TEXT,
	indexing_strategy TEXT,
	is_pinned INTEGER NOT NULL DEFAULT 0,
	pinned_at DATETIME NULL,
	created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
	updated_at DATETIME DEFAULT CURRENT_TIMESTAMP,
	deleted_at DATETIME
);
`

// KnowledgesDDL creates the SQLite `knowledges` table aligned with
// types.Knowledge and migrations 000138 / 000139 / 000141 / 000144.
const KnowledgesDDL = `
CREATE TABLE IF NOT EXISTS knowledges (
	id VARCHAR(36) PRIMARY KEY,
	tenant_id INTEGER NOT NULL,
	knowledge_base_id VARCHAR(36) NOT NULL,
	creator_id VARCHAR(36) NOT NULL DEFAULT '',
	type VARCHAR(50) NOT NULL DEFAULT '',
	title VARCHAR(255) NOT NULL DEFAULT '',
	description TEXT,
	source VARCHAR(2048) NOT NULL DEFAULT '',
	channel VARCHAR(50) NOT NULL DEFAULT 'web',
	parse_status VARCHAR(50) NOT NULL DEFAULT 'unprocessed',
	pending_subtasks_count INTEGER NOT NULL DEFAULT 0,
	summary_status VARCHAR(32) DEFAULT 'none',
	profile TEXT,
	enable_status VARCHAR(50) NOT NULL DEFAULT 'enabled',
	embedding_model_id VARCHAR(64),
	file_name VARCHAR(255) NOT NULL DEFAULT '',
	folder_path VARCHAR(1024) NOT NULL DEFAULT '',
	pinyin TEXT NOT NULL DEFAULT '',
	pinyin_initials VARCHAR(255) NOT NULL DEFAULT '',
	file_type VARCHAR(50) NOT NULL DEFAULT '',
	file_size BIGINT NOT NULL DEFAULT 0,
	file_hash VARCHAR(64),
	file_path TEXT,
	preview_pdf_path TEXT NOT NULL DEFAULT '',
	preview_status VARCHAR(32) NOT NULL DEFAULT '',
	storage_size BIGINT NOT NULL DEFAULT 0,
	metadata TEXT,
	custom_metadata TEXT NOT NULL DEFAULT '{}',
	last_faq_import_result TEXT DEFAULT NULL,
	doc_number VARCHAR(128),
	issuing_authority VARCHAR(255),
	effective_date DATE,
	effectiveness_status VARCHAR(32) CHECK (effectiveness_status IN ('effective', 'partially_amended', 'repealed', 'not_yet_effective')),
	effectiveness_source VARCHAR(16) CHECK (effectiveness_source IN ('default', 'date_rule', 'manual')),
	business_lines TEXT NOT NULL DEFAULT '[]',
	regulation_meta_source TEXT NOT NULL DEFAULT '{}',
	tag_id VARCHAR(36),
	created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
	updated_at DATETIME DEFAULT CURRENT_TIMESTAMP,
	processed_at DATETIME,
	error_message TEXT,
	deleted_at DATETIME
);
CREATE INDEX IF NOT EXISTS idx_knowledges_kb_effectiveness
	ON knowledges(knowledge_base_id, effectiveness_status)
	WHERE deleted_at IS NULL;
`

// SpaceMembersDDL creates the SQLite `space_members` table aligned with
// types.SpaceMember and migration 000138.
const SpaceMembersDDL = `
CREATE TABLE IF NOT EXISTS space_members (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	space_id VARCHAR(36) NOT NULL,
	user_id VARCHAR(36) NOT NULL,
	role VARCHAR(20) NOT NULL DEFAULT 'viewer',
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	deleted_at DATETIME
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_space_members_space_user_unique
	ON space_members(space_id, user_id)
	WHERE deleted_at IS NULL;
`

// MemberAPIKeysDDL creates the SQLite `member_api_keys` table aligned with
// types.MemberAPIKey and migration 000143.
const MemberAPIKeysDDL = `
CREATE TABLE IF NOT EXISTS member_api_keys (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	tenant_id INTEGER NOT NULL,
	user_id VARCHAR(36) NOT NULL,
	name VARCHAR(128) NOT NULL,
	key_prefix VARCHAR(24) NOT NULL,
	key_hash VARCHAR(64) NOT NULL,
	expires_at DATETIME,
	revoked_at DATETIME,
	last_used_at DATETIME,
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	deleted_at DATETIME
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_member_api_keys_key_hash
	ON member_api_keys(key_hash);
`

// GlobalTagDictionaryDDL creates the SQLite `global_tag_dictionary` table
// aligned with types.GlobalTagDictionaryEntry and migration 000142.
const GlobalTagDictionaryDDL = `
CREATE TABLE IF NOT EXISTS global_tag_dictionary (
	id VARCHAR(36) PRIMARY KEY,
	name VARCHAR(128) NOT NULL,
	color VARCHAR(32) NOT NULL DEFAULT '',
	category VARCHAR(64) NOT NULL DEFAULT '',
	description TEXT NOT NULL DEFAULT '',
	sort_order INTEGER NOT NULL DEFAULT 0,
	created_by VARCHAR(36) NOT NULL DEFAULT '',
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	deleted_at DATETIME
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_global_tag_dictionary_active_name
	ON global_tag_dictionary(LOWER(name))
	WHERE deleted_at IS NULL;
`

// KnowledgeTagsDDL creates the SQLite `knowledge_tags` table aligned with
// types.KnowledgeTag.
const KnowledgeTagsDDL = `
CREATE TABLE IF NOT EXISTS knowledge_tags (
	id VARCHAR(36) PRIMARY KEY,
	seq_id INTEGER NOT NULL DEFAULT 0,
	tenant_id INTEGER NOT NULL,
	knowledge_base_id VARCHAR(36) NOT NULL,
	name VARCHAR(128) NOT NULL,
	color VARCHAR(32) NOT NULL DEFAULT '',
	sort_order INTEGER NOT NULL DEFAULT 0,
	created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
	updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
);
`

// KnowledgeTagRelationsDDL creates the SQLite `knowledge_tag_relations` table
// aligned with types.KnowledgeTagRelation and migration 000142.
const KnowledgeTagRelationsDDL = `
CREATE TABLE IF NOT EXISTS knowledge_tag_relations (
	knowledge_id VARCHAR(36) NOT NULL,
	tag_id VARCHAR(36) NOT NULL,
	source VARCHAR(16) NOT NULL DEFAULT 'manual',
	created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
	PRIMARY KEY (knowledge_id, tag_id)
);
`

// ChunksDDL creates the SQLite `chunks` table aligned with types.Chunk and
// migration 000144.
const ChunksDDL = `
CREATE TABLE IF NOT EXISTS chunks (
	id VARCHAR(36) PRIMARY KEY,
	seq_id INTEGER,
	tenant_id INTEGER NOT NULL,
	knowledge_id VARCHAR(36) NOT NULL,
	knowledge_base_id VARCHAR(36) NOT NULL,
	tag_id VARCHAR(36),
	content TEXT NOT NULL DEFAULT '',
	source_content TEXT NOT NULL DEFAULT '',
	content_revision INTEGER NOT NULL DEFAULT 0,
	index_status VARCHAR(16) NOT NULL DEFAULT 'ready',
	last_editor_id VARCHAR(64) NOT NULL DEFAULT '',
	chunk_index INTEGER NOT NULL DEFAULT 0,
	is_enabled BOOLEAN NOT NULL DEFAULT 1,
	flags INTEGER NOT NULL DEFAULT 1,
	status INTEGER NOT NULL DEFAULT 0,
	start_at INTEGER NOT NULL DEFAULT 0,
	end_at INTEGER NOT NULL DEFAULT 0,
	pre_chunk_id VARCHAR(36),
	next_chunk_id VARCHAR(36),
	chunk_type VARCHAR(20) NOT NULL DEFAULT 'text',
	parent_chunk_id VARCHAR(36),
	relation_chunks TEXT,
	indirect_relation_chunks TEXT,
	metadata TEXT,
	content_hash VARCHAR(64),
	image_info TEXT,
	created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
	updated_at DATETIME DEFAULT CURRENT_TIMESTAMP,
	deleted_at DATETIME,
	context_header TEXT NOT NULL DEFAULT '',
	source_locators TEXT,
	clause_key VARCHAR(128)
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_chunks_seq_id
	ON chunks(seq_id);
CREATE INDEX IF NOT EXISTS idx_chunks_knowledge_clause_key
	ON chunks(knowledge_id, clause_key)
	WHERE clause_key IS NOT NULL;
`

// RegulationClausesDDL creates the SQLite `regulation_clauses` table aligned
// with types.RegulationClause and migration 000144.
const RegulationClausesDDL = `
CREATE TABLE IF NOT EXISTS regulation_clauses (
	id VARCHAR(36) PRIMARY KEY,
	tenant_id INTEGER NOT NULL,
	knowledge_base_id VARCHAR(36) NOT NULL,
	knowledge_id VARCHAR(36) NOT NULL,
	clause_key VARCHAR(128) NOT NULL,
	label VARCHAR(64) NOT NULL,
	breadcrumb TEXT NOT NULL,
	ordinal INTEGER NOT NULL,
	content_hash VARCHAR(64) NOT NULL,
	scenario_tags TEXT NOT NULL DEFAULT '[]',
	plain_interpretation TEXT,
	enrich_status VARCHAR(16) NOT NULL DEFAULT 'none',
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	deleted_at DATETIME,
	UNIQUE (knowledge_id, clause_key)
);
CREATE INDEX IF NOT EXISTS idx_regulation_clauses_kb_knowledge
	ON regulation_clauses(knowledge_base_id, knowledge_id);
CREATE INDEX IF NOT EXISTS idx_regulation_clauses_tenant_knowledge
	ON regulation_clauses(tenant_id, knowledge_id);
`

// SupersedeCandidatesDDL creates the SQLite `supersede_candidates` table
// aligned with types.SupersedeCandidate and migration 000144.
const SupersedeCandidatesDDL = `
CREATE TABLE IF NOT EXISTS supersede_candidates (
	id VARCHAR(36) PRIMARY KEY,
	tenant_id INTEGER NOT NULL,
	knowledge_base_id VARCHAR(36) NOT NULL,
	new_knowledge_id VARCHAR(36) NOT NULL,
	old_knowledge_id VARCHAR(36) NOT NULL,
	kind VARCHAR(16) NOT NULL CHECK (kind IN ('duplicate', 'new_version')),
	title_similarity REAL,
	clause_overlap REAL,
	state VARCHAR(24) NOT NULL DEFAULT 'pending' CHECK (state IN ('pending', 'marked_repealed', 'marked_partial', 'dismissed')),
	resolved_by VARCHAR(36),
	resolved_at DATETIME,
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	UNIQUE (new_knowledge_id, old_knowledge_id)
);
CREATE INDEX IF NOT EXISTS idx_supersede_candidates_kb_state
	ON supersede_candidates(knowledge_base_id, state);
`

// ClauseRelationsDDL creates the SQLite `clause_relations` table aligned with
// types.ClauseRelation and migration 000145.
const ClauseRelationsDDL = `
CREATE TABLE IF NOT EXISTS clause_relations (
	id VARCHAR(36) PRIMARY KEY,
	tenant_id INTEGER NOT NULL,
	src_knowledge_id VARCHAR(36) NOT NULL,
	src_clause_key VARCHAR(128) NOT NULL,
	dst_knowledge_id VARCHAR(36),
	dst_clause_key VARCHAR(128),
	dst_external_ref TEXT,
	relation_type VARCHAR(16) NOT NULL CHECK (relation_type IN ('references', 'amends', 'repeals', 'supplements', 'exception_to')),
	extractor VARCHAR(8) NOT NULL CHECK (extractor IN ('regex', 'llm', 'manual')),
	confidence REAL,
	evidence TEXT,
	state VARCHAR(12) NOT NULL DEFAULT 'active' CHECK (state IN ('active', 'rejected')),
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_clause_rel_src
	ON clause_relations(src_knowledge_id, src_clause_key)
	WHERE state = 'active';
CREATE INDEX IF NOT EXISTS idx_clause_rel_dst
	ON clause_relations(dst_knowledge_id, dst_clause_key)
	WHERE state = 'active';
CREATE INDEX IF NOT EXISTS idx_clause_rel_tenant_src
	ON clause_relations(tenant_id, src_knowledge_id);
`

// CitationCorrectionsDDL creates the SQLite `citation_corrections` table aligned
// with types.CitationCorrection and migration 000145.
const CitationCorrectionsDDL = `
CREATE TABLE IF NOT EXISTS citation_corrections (
	id VARCHAR(36) PRIMARY KEY,
	tenant_id INTEGER NOT NULL,
	session_id VARCHAR(36),
	message_id VARCHAR(36),
	query TEXT NOT NULL,
	wrong_knowledge_id VARCHAR(36),
	wrong_clause_key VARCHAR(128),
	correct_knowledge_id VARCHAR(36),
	correct_clause_key VARCHAR(128),
	is_trap_candidate BOOLEAN NOT NULL DEFAULT 0,
	corrected_by VARCHAR(36) NOT NULL,
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_citation_corrections_tenant_created
	ON citation_corrections(tenant_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_citation_corrections_wrong
	ON citation_corrections(wrong_knowledge_id, wrong_clause_key);
`

// TrainingSamplesDDL creates the SQLite `training_samples` table aligned with
// types.TrainingSample and migration 000145.
const TrainingSamplesDDL = `
CREATE TABLE IF NOT EXISTS training_samples (
	id VARCHAR(36) PRIMARY KEY,
	tenant_id INTEGER NOT NULL,
	query TEXT NOT NULL,
	positive_knowledge_id VARCHAR(36) NOT NULL,
	positive_clause_key VARCHAR(128) NOT NULL,
	positive_text TEXT NOT NULL,
	negatives TEXT NOT NULL DEFAULT '[]',
	origin VARCHAR(12) NOT NULL CHECK (origin IN ('synthetic', 'correction')),
	correction_id VARCHAR(36),
	teacher_model_id VARCHAR(64),
	state VARCHAR(12) NOT NULL DEFAULT 'active' CHECK (state IN ('active', 'rejected')),
	rejected_by VARCHAR(36),
	last_export_id VARCHAR(36),
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_training_samples_state_origin_created
	ON training_samples(state, origin, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_training_samples_positive
	ON training_samples(positive_knowledge_id, positive_clause_key);
`

// GoldenItemsDDL creates the SQLite `golden_items` table aligned with
// types.GoldenItem and migration 000145.
const GoldenItemsDDL = `
CREATE TABLE IF NOT EXISTS golden_items (
	id VARCHAR(36) PRIMARY KEY,
	tenant_id INTEGER NOT NULL,
	query TEXT NOT NULL,
	expected TEXT NOT NULL DEFAULT '[]',
	distractors TEXT NOT NULL DEFAULT '[]',
	is_trap BOOLEAN NOT NULL DEFAULT 0,
	origin VARCHAR(12) NOT NULL CHECK (origin IN ('manual', 'correction')),
	created_by VARCHAR(36) NOT NULL,
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	deleted_at DATETIME
);
CREATE INDEX IF NOT EXISTS idx_golden_items_deleted_trap
	ON golden_items(deleted_at, is_trap);
`

// TrainingExportsDDL creates the SQLite `training_exports` table aligned with
// types.TrainingExport and migration 000145.
const TrainingExportsDDL = `
CREATE TABLE IF NOT EXISTS training_exports (
	id VARCHAR(36) PRIMARY KEY,
	created_by VARCHAR(36) NOT NULL,
	sample_count INTEGER NOT NULL,
	manifest TEXT NOT NULL DEFAULT '{}',
	object_path TEXT NOT NULL,
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
`

// ModelVersionsDDL creates the SQLite `model_versions` table aligned with
// types.ModelVersion and migration 000145.
const ModelVersionsDDL = `
CREATE TABLE IF NOT EXISTS model_versions (
	id VARCHAR(36) PRIMARY KEY,
	model_role VARCHAR(16) NOT NULL CHECK (model_role IN ('reranker')),
	version VARCHAR(64) NOT NULL UNIQUE,
	sha256 VARCHAR(64) NOT NULL,
	export_id VARCHAR(36),
	state VARCHAR(12) NOT NULL CHECK (state IN ('uploaded', 'evaluating', 'rejected', 'active', 'retired')),
	eval_report TEXT,
	activated_at DATETIME,
	created_by VARCHAR(36) NOT NULL,
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_model_versions_role_state
	ON model_versions(model_role, state);
`

// SpaceSourceBanksDDL creates the SQLite `space_source_banks` table aligned
// with types.SpaceSourceBank and migration 000146.
const SpaceSourceBanksDDL = `
CREATE TABLE IF NOT EXISTS space_source_banks (
	knowledge_base_id VARCHAR(36) PRIMARY KEY,
	tenant_id INTEGER NOT NULL,
	real_name VARCHAR(255) NOT NULL,
	aliases TEXT NOT NULL DEFAULT '[]',
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_space_source_banks_tenant
	ON space_source_banks(tenant_id);
`

// ReportingSystemVersionsDDL creates the SQLite `reporting_system_versions`
// table aligned with types.ReportingSystemVersion and migration 000146.
const ReportingSystemVersionsDDL = `
CREATE TABLE IF NOT EXISTS reporting_system_versions (
	id VARCHAR(36) PRIMARY KEY,
	tenant_id INTEGER NOT NULL,
	knowledge_base_id VARCHAR(36) NOT NULL,
	system_code VARCHAR(32) NOT NULL CHECK (system_code IN ('east', 'one_table', 'r1104', 'fin_base_data', 'pboc_central')),
	version_label VARCHAR(64) NOT NULL,
	effective_from DATE,
	effective_to DATE,
	source_knowledge_ids TEXT NOT NULL DEFAULT '[]',
	pending_verification BOOLEAN NOT NULL DEFAULT 0,
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	deleted_at DATETIME,
	UNIQUE (tenant_id, knowledge_base_id, system_code, version_label)
);
CREATE INDEX IF NOT EXISTS idx_reporting_system_versions_kb_system
	ON reporting_system_versions(knowledge_base_id, system_code)
	WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_reporting_system_versions_tenant_kb
	ON reporting_system_versions(tenant_id, knowledge_base_id)
	WHERE deleted_at IS NULL;
`

// ReportingTablesDDL creates the SQLite `reporting_tables` table aligned with
// types.ReportingTable and migration 000146.
const ReportingTablesDDL = `
CREATE TABLE IF NOT EXISTS reporting_tables (
	id VARCHAR(36) PRIMARY KEY,
	tenant_id INTEGER NOT NULL,
	knowledge_base_id VARCHAR(36) NOT NULL,
	system_version_id VARCHAR(36) NOT NULL,
	code VARCHAR(64),
	name VARCHAR(255) NOT NULL,
	collection_scope TEXT,
	regulator_notes TEXT,
	frequency VARCHAR(16),
	load_type VARCHAR(16),
	enabled_from DATE,
	disabled_from DATE,
	seq INTEGER NOT NULL DEFAULT 0,
	source_anchor TEXT,
	pinyin TEXT NOT NULL DEFAULT '',
	pinyin_initials VARCHAR(255) NOT NULL DEFAULT '',
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	deleted_at DATETIME
);
CREATE INDEX IF NOT EXISTS idx_reporting_tables_kb_version_seq
	ON reporting_tables(knowledge_base_id, system_version_id, seq)
	WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_reporting_tables_version
	ON reporting_tables(system_version_id)
	WHERE deleted_at IS NULL;
`

// ReportingItemsDDL creates the SQLite `reporting_items` table aligned with
// types.ReportingItem and migration 000146.
const ReportingItemsDDL = `
CREATE TABLE IF NOT EXISTS reporting_items (
	id VARCHAR(36) PRIMARY KEY,
	tenant_id INTEGER NOT NULL,
	knowledge_base_id VARCHAR(36) NOT NULL,
	table_id VARCHAR(36) NOT NULL,
	code VARCHAR(64),
	name VARCHAR(255) NOT NULL,
	name_en VARCHAR(128),
	data_format VARCHAR(64),
	definition TEXT,
	filling_rule TEXT,
	code_values TEXT,
	is_formula BOOLEAN NOT NULL DEFAULT 0,
	formula TEXT,
	enabled_from DATE,
	disabled_from DATE,
	seq INTEGER NOT NULL DEFAULT 0,
	source_anchor TEXT,
	pending_verification BOOLEAN NOT NULL DEFAULT 0,
	pinyin TEXT NOT NULL DEFAULT '',
	pinyin_initials VARCHAR(255) NOT NULL DEFAULT '',
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	deleted_at DATETIME
);
CREATE INDEX IF NOT EXISTS idx_reporting_items_table_seq
	ON reporting_items(table_id, seq)
	WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_reporting_items_kb_table
	ON reporting_items(knowledge_base_id, table_id)
	WHERE deleted_at IS NULL;
`

// ReportingItemCorrespondencesDDL creates the SQLite `reporting_item_correspondences`
// table aligned with types.ReportingItemCorrespondence and migration 000146.
const ReportingItemCorrespondencesDDL = `
CREATE TABLE IF NOT EXISTS reporting_item_correspondences (
	id VARCHAR(36) PRIMARY KEY,
	tenant_id INTEGER NOT NULL,
	knowledge_base_id VARCHAR(36) NOT NULL,
	from_item_id VARCHAR(36) NOT NULL,
	to_item_id VARCHAR(36) NOT NULL,
	from_version_id VARCHAR(36) NOT NULL,
	to_version_id VARCHAR(36) NOT NULL,
	relation VARCHAR(16) NOT NULL CHECK (relation IN ('identical', 'differs')),
	diff_note TEXT,
	source_note TEXT,
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	deleted_at DATETIME
);
CREATE INDEX IF NOT EXISTS idx_reporting_item_corr_from
	ON reporting_item_correspondences(from_item_id)
	WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_reporting_item_corr_to
	ON reporting_item_correspondences(to_item_id)
	WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_reporting_item_corr_kb_versions
	ON reporting_item_correspondences(knowledge_base_id, from_version_id, to_version_id)
	WHERE deleted_at IS NULL;
`

// BankBasesDDL creates the SQLite `bank_bases` table aligned with
// types.BankBasis and migration 000146.
const BankBasesDDL = `
CREATE TABLE IF NOT EXISTS bank_bases (
	id VARCHAR(36) PRIMARY KEY,
	tenant_id INTEGER NOT NULL,
	knowledge_base_id VARCHAR(36) NOT NULL,
	reporting_table_id VARCHAR(36) NOT NULL,
	version_no INTEGER NOT NULL,
	status VARCHAR(16) NOT NULL CHECK (status IN ('draft', 'published')),
	effective_from DATE,
	effective_to DATE,
	change_note TEXT,
	created_by VARCHAR(36),
	published_by VARCHAR(36),
	published_at DATETIME,
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	deleted_at DATETIME,
	UNIQUE (knowledge_base_id, reporting_table_id, version_no)
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_bank_bases_one_draft
	ON bank_bases(knowledge_base_id, reporting_table_id)
	WHERE status = 'draft' AND deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_bank_bases_kb_table_status
	ON bank_bases(knowledge_base_id, reporting_table_id, status, version_no DESC)
	WHERE deleted_at IS NULL;
`

// BasisSegmentsDDL creates the SQLite `basis_segments` table aligned with
// types.BasisSegment and migration 000146.
const BasisSegmentsDDL = `
CREATE TABLE IF NOT EXISTS basis_segments (
	id VARCHAR(36) PRIMARY KEY,
	tenant_id INTEGER NOT NULL,
	knowledge_base_id VARCHAR(36) NOT NULL,
	bank_basis_id VARCHAR(36) NOT NULL,
	seq INTEGER NOT NULL DEFAULT 0,
	name VARCHAR(255) NOT NULL,
	source_systems TEXT,
	source_screens TEXT,
	collection_scope TEXT,
	filters TEXT,
	business_rules TEXT,
	remarks TEXT,
	tech_main_table TEXT,
	tech_joins TEXT,
	tech_conditions TEXT,
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	deleted_at DATETIME
);
CREATE INDEX IF NOT EXISTS idx_basis_segments_basis_seq
	ON basis_segments(bank_basis_id, seq)
	WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_basis_segments_kb
	ON basis_segments(knowledge_base_id)
	WHERE deleted_at IS NULL;
`

// ItemMappingsDDL creates the SQLite `item_mappings` table aligned with
// types.ItemMapping and migration 000146.
const ItemMappingsDDL = `
CREATE TABLE IF NOT EXISTS item_mappings (
	id VARCHAR(36) PRIMARY KEY,
	tenant_id INTEGER NOT NULL,
	knowledge_base_id VARCHAR(36) NOT NULL,
	segment_id VARCHAR(36) NOT NULL,
	reporting_item_id VARCHAR(36) NOT NULL,
	source_system TEXT,
	screen TEXT,
	screen_field TEXT,
	business_rule TEXT,
	remarks TEXT,
	mapping_method VARCHAR(16) CHECK (mapping_method IN ('direct', 'derived', 'fixed', 'manual', 'formula', 'none')),
	expression TEXT,
	source_fields TEXT NOT NULL DEFAULT '[]',
	measure TEXT,
	dimension_filter TEXT,
	satisfaction VARCHAR(16) CHECK (satisfaction IN ('full', 'partial', 'none', 'pending')),
	satisfaction_note TEXT,
	open_question TEXT,
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	deleted_at DATETIME,
	UNIQUE (segment_id, reporting_item_id)
);
CREATE INDEX IF NOT EXISTS idx_item_mappings_segment
	ON item_mappings(segment_id)
	WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_item_mappings_item
	ON item_mappings(reporting_item_id)
	WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_item_mappings_kb
	ON item_mappings(knowledge_base_id)
	WHERE deleted_at IS NULL;
`

// BasisFormatProfilesDDL creates the SQLite `basis_format_profiles` table aligned
// with types.BasisFormatProfile and migration 000146.
const BasisFormatProfilesDDL = `
CREATE TABLE IF NOT EXISTS basis_format_profiles (
	id VARCHAR(36) PRIMARY KEY,
	tenant_id INTEGER NOT NULL,
	name VARCHAR(255) NOT NULL,
	fingerprint VARCHAR(64) NOT NULL,
	plan TEXT NOT NULL DEFAULT '{}',
	use_count INTEGER NOT NULL DEFAULT 0,
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	deleted_at DATETIME
);
CREATE INDEX IF NOT EXISTS idx_basis_format_profiles_tenant_fp
	ON basis_format_profiles(tenant_id, fingerprint)
	WHERE deleted_at IS NULL;
`

// BasisImportJobsDDL creates the SQLite `basis_import_jobs` table aligned with
// types.BasisImportJob and migration 000146.
const BasisImportJobsDDL = `
CREATE TABLE IF NOT EXISTS basis_import_jobs (
	id VARCHAR(36) PRIMARY KEY,
	tenant_id INTEGER NOT NULL,
	knowledge_base_id VARCHAR(36) NOT NULL,
	source VARCHAR(16) NOT NULL CHECK (source IN ('upload', 'knowledge')),
	knowledge_id VARCHAR(36),
	file_path TEXT,
	target VARCHAR(16) NOT NULL CHECK (target IN ('standard', 'bank')),
	status VARCHAR(24) NOT NULL CHECK (status IN ('analyzing', 'awaiting_review', 'applying', 'applied', 'failed')),
	plan TEXT,
	preview TEXT,
	deidentify_hits TEXT,
	profile_id VARCHAR(36),
	error TEXT,
	created_by VARCHAR(36),
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	deleted_at DATETIME
);
CREATE INDEX IF NOT EXISTS idx_basis_import_jobs_kb_created
	ON basis_import_jobs(knowledge_base_id, created_at DESC)
	WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_basis_import_jobs_tenant_status
	ON basis_import_jobs(tenant_id, status)
	WHERE deleted_at IS NULL;
`

// CoreDDLs is the ordered list of all Mivo core table DDLs.
var CoreDDLs = []string{
	ModelsDDL,
	KnowledgeBasesDDL,
	KnowledgesDDL,
	SpaceMembersDDL,
	MemberAPIKeysDDL,
	GlobalTagDictionaryDDL,
	KnowledgeTagsDDL,
	KnowledgeTagRelationsDDL,
	ChunksDDL,
	RegulationClausesDDL,
	SupersedeCandidatesDDL,
	ClauseRelationsDDL,
	CitationCorrectionsDDL,
	TrainingSamplesDDL,
	GoldenItemsDDL,
	TrainingExportsDDL,
	ModelVersionsDDL,
	SpaceSourceBanksDDL,
	ReportingSystemVersionsDDL,
	ReportingTablesDDL,
	ReportingItemsDDL,
	ReportingItemCorrespondencesDDL,
	BankBasesDDL,
	BasisSegmentsDDL,
	ItemMappingsDDL,
	BasisFormatProfilesDDL,
	BasisImportJobsDDL,
}

// OpenInMemoryDB opens an isolated single-connection in-memory SQLite database
// (serialized via MaxOpenConns(1) and a 5s busy timeout) and applies the given
// DDL statements. When no ddls are passed, all CoreDDLs are applied.
func OpenInMemoryDB(t testing.TB, ddls ...string) *gorm.DB {
	t.Helper()
	dsn := "file:" + uuid.NewString() + "?mode=memory&cache=shared&_busy_timeout=5000"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })

	if len(ddls) == 0 {
		ApplyCoreSchema(t, db)
	} else {
		ApplyDDLs(t, db, ddls...)
	}
	return db
}

// ApplyCoreSchema executes all Mivo core table DDLs onto db.
func ApplyCoreSchema(t testing.TB, db *gorm.DB) {
	t.Helper()
	ApplyDDLs(t, db, CoreDDLs...)
}

// ApplyDDLs executes the provided SQL DDL snippets onto db.
func ApplyDDLs(t testing.TB, db *gorm.DB, ddls ...string) {
	t.Helper()
	for _, ddl := range ddls {
		require.NoError(t, db.Exec(ddl).Error)
	}
}
