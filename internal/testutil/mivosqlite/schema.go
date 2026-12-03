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

// KnowledgeBasesDDL creates the SQLite `knowledge_bases` table aligned with
// types.KnowledgeBase and migrations 000138 / 000140 / 000143.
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
// types.Knowledge and migrations 000138 / 000139 / 000141.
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
	tag_id VARCHAR(36),
	created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
	updated_at DATETIME DEFAULT CURRENT_TIMESTAMP,
	processed_at DATETIME,
	error_message TEXT,
	deleted_at DATETIME
);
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

// CoreDDLs is the ordered list of all Mivo core table DDLs.
var CoreDDLs = []string{
	KnowledgeBasesDDL,
	KnowledgesDDL,
	SpaceMembersDDL,
	MemberAPIKeysDDL,
	GlobalTagDictionaryDDL,
	KnowledgeTagsDDL,
	KnowledgeTagRelationsDDL,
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
