package repository

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

const fastSearchTestDDL = `
CREATE TABLE IF NOT EXISTS knowledge_bases (
	id VARCHAR(36) PRIMARY KEY,
	name VARCHAR(255) NOT NULL,
	type VARCHAR(32) NOT NULL DEFAULT 'document',
	space_type VARCHAR(32) NOT NULL DEFAULT 'department_project',
	tenant_id INTEGER NOT NULL,
	creator_id VARCHAR(36) NOT NULL DEFAULT '',
	deleted_at DATETIME
);
CREATE TABLE IF NOT EXISTS knowledges (
	profile TEXT,
	id VARCHAR(36) PRIMARY KEY,
	tenant_id INTEGER NOT NULL,
	knowledge_base_id VARCHAR(36) NOT NULL,
	creator_id VARCHAR(36) NOT NULL DEFAULT '',
	type VARCHAR(50) NOT NULL DEFAULT 'file',
	title VARCHAR(255) NOT NULL DEFAULT '',
	description TEXT,
	source VARCHAR(2048) NOT NULL DEFAULT '',
	parse_status VARCHAR(50) NOT NULL DEFAULT 'completed',
	enable_status VARCHAR(50) NOT NULL DEFAULT 'enabled',
	embedding_model_id VARCHAR(64),
	file_name VARCHAR(255) NOT NULL DEFAULT '',
	folder_path VARCHAR(1024) NOT NULL DEFAULT '',
	pinyin TEXT NOT NULL DEFAULT '',
	pinyin_initials VARCHAR(255) NOT NULL DEFAULT '',
	file_type VARCHAR(50) NOT NULL DEFAULT '',
	file_size BIGINT NOT NULL DEFAULT 0,
	file_path TEXT,
	preview_pdf_path TEXT NOT NULL DEFAULT '',
	preview_status VARCHAR(32) NOT NULL DEFAULT '',
	file_hash VARCHAR(64),
	storage_size BIGINT NOT NULL DEFAULT 0,
	metadata TEXT,
	custom_metadata TEXT NOT NULL DEFAULT '{}',
	last_faq_import_result TEXT DEFAULT NULL,
	channel VARCHAR(50) NOT NULL DEFAULT 'web',
	summary_status VARCHAR(32) DEFAULT 'none',
	pending_subtasks_count INT NOT NULL DEFAULT 0,
	created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
	updated_at DATETIME DEFAULT CURRENT_TIMESTAMP,
	processed_at DATETIME,
	error_message TEXT,
	deleted_at DATETIME
);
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
CREATE TABLE IF NOT EXISTS knowledge_tag_relations (
	knowledge_id VARCHAR(36) NOT NULL,
	tag_id VARCHAR(36) NOT NULL,
	source VARCHAR(16) NOT NULL DEFAULT 'manual',
	created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
	PRIMARY KEY (knowledge_id, tag_id)
);
`

func setupFastSearchSQLiteDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := "file:" + uuid.NewString() + "?mode=memory&cache=shared&_busy_timeout=5000"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.Exec(fastSearchTestDDL).Error)
	t.Cleanup(func() { _ = sqlDB.Close() })
	return db
}

func seedSpace(t *testing.T, db *gorm.DB, id, name string, spaceType types.SpaceType, tenantID uint64, creatorID string) {
	t.Helper()
	require.NoError(t, db.Exec(`
		INSERT INTO knowledge_bases (id, name, type, space_type, tenant_id, creator_id)
		VALUES (?, ?, 'document', ?, ?, ?)
	`, id, name, string(spaceType), tenantID, creatorID).Error)
}

func TestFastMetadataSearch_WritePathsRefreshPinyin(t *testing.T) {
	db := setupFastSearchSQLiteDB(t)
	repo := NewKnowledgeRepository(db)
	ctx := context.Background()

	seedSpace(t, db, "space-public", "Public Plaza", types.SpaceTypePublicPlaza, 1, "alice")

	// 1. Create persists pinyin and pinyin_initials
	doc := &types.Knowledge{
		ID:              "doc-hr",
		TenantID:        1,
		KnowledgeBaseID: "space-public",
		CreatorID:       "alice",
		Type:            "file",
		Title:           "招聘制度.pdf",
		FileName:        "招聘制度.pdf",
		FileType:        "pdf",
		FolderPath:      "人事部/规章",
		ParseStatus:     types.ParseStatusCompleted,
		EnableStatus:    "enabled",
		CreatedAt:       time.Now(),
		UpdatedAt:       time.Now(),
	}
	require.NoError(t, repo.CreateKnowledge(ctx, doc))

	reloaded, err := repo.GetKnowledgeByID(ctx, 1, doc.ID)
	require.NoError(t, err)
	assert.Contains(t, reloaded.Pinyin, "zhaopinzhidu")
	assert.Contains(t, reloaded.Pinyin, "renshibu")
	assert.Contains(t, reloaded.PinyinInitials, "zpzd")
	assert.Contains(t, reloaded.PinyinInitials, "rsb")

	// 2. Rename (UpdateKnowledge) refreshes pinyin & pinyin_initials
	reloaded.Title = "晋升管理规范.pdf"
	reloaded.FileName = "晋升管理规范.pdf"
	require.NoError(t, repo.UpdateKnowledge(ctx, reloaded))

	afterRename, err := repo.GetKnowledgeByID(ctx, 1, doc.ID)
	require.NoError(t, err)
	assert.Contains(t, afterRename.Pinyin, "jinshengguanliguifan")
	assert.Contains(t, afterRename.PinyinInitials, "jsglgf")
	assert.NotContains(t, afterRename.PinyinInitials, "zpzd")

	// 3. Move across folders (UpdateKnowledgeFolderPath) updates folder pinyin
	affected, err := repo.UpdateKnowledgeFolderPath(ctx, 1, "space-public", []string{doc.ID}, "财务部/年度考核")
	require.NoError(t, err)
	assert.Equal(t, int64(1), affected)

	afterMove, err := repo.GetKnowledgeByID(ctx, 1, doc.ID)
	require.NoError(t, err)
	assert.Equal(t, "财务部/年度考核", afterMove.FolderPath)
	assert.Contains(t, afterMove.Pinyin, "caiwubu")
	assert.Contains(t, afterMove.PinyinInitials, "cwb")
	assert.Contains(t, afterMove.PinyinInitials, "ndkh")
	assert.NotContains(t, afterMove.PinyinInitials, "rsb")

	// 4. Rename folder subtree (RenameKnowledgeFolderPath) refreshes pinyin for descendants
	affected, err = repo.RenameKnowledgeFolderPath(ctx, 1, "space-public", "财务部", "审计中心")
	require.NoError(t, err)
	assert.Equal(t, int64(1), affected)

	afterFolderRename, err := repo.GetKnowledgeByID(ctx, 1, doc.ID)
	require.NoError(t, err)
	assert.Equal(t, "审计中心/年度考核", afterFolderRename.FolderPath)
	assert.Contains(t, afterFolderRename.Pinyin, "shenjizhongxin")
	assert.Contains(t, afterFolderRename.PinyinInitials, "sjzx")
	assert.NotContains(t, afterFolderRename.PinyinInitials, "cwb")
}

func TestFastMetadataSearch_MatchesAllMetadataDimensionsAndEnforcesSpaceIsolation(t *testing.T) {
	db := setupFastSearchSQLiteDB(t)
	repo := NewKnowledgeRepository(db)
	ctx := context.Background()

	seedSpace(t, db, "space-public", "Public Plaza", types.SpaceTypePublicPlaza, 1, "admin")
	seedSpace(t, db, "space-eng", "Engineering Space", types.SpaceTypeDepartmentProject, 1, "alice")
	seedSpace(t, db, "space-secret", "Finance Secret Space", types.SpaceTypeDepartmentProject, 1, "bob")
	seedSpace(t, db, "space-bob-vault", "Bob Personal Vault", types.SpaceTypePersonalVault, 1, "bob")

	now := time.Now()
	docs := []*types.Knowledge{
		{
			ID: "doc-zp", TenantID: 1, KnowledgeBaseID: "space-public", CreatorID: "alice",
			Type: "file", Title: "招聘制度.pdf", FileName: "招聘制度.pdf", FileType: "pdf",
			FolderPath: "人事部/招聘", ParseStatus: types.ParseStatusCompleted, EnableStatus: "enabled",
			CreatedAt: now, UpdatedAt: now,
		},
		{
			ID: "doc-arch", TenantID: 1, KnowledgeBaseID: "space-eng", CreatorID: "alice",
			Type: "file", Title: "Mivo架构设计", FileName: "architecture.docx", FileType: "docx",
			FolderPath: "engineering/backend", ParseStatus: types.ParseStatusCompleted, EnableStatus: "enabled",
			CreatedAt: now.Add(-time.Minute), UpdatedAt: now.Add(-time.Minute),
		},
		{
			ID: "doc-deleting", TenantID: 1, KnowledgeBaseID: "space-public", CreatorID: "alice",
			Type: "file", Title: "招聘草稿删除中.pdf", FileName: "招聘草稿删除中.pdf", FileType: "pdf",
			FolderPath: "人事部", ParseStatus: types.ParseStatusDeleting, EnableStatus: "disabled",
			CreatedAt: now, UpdatedAt: now,
		},
		{
			ID: "doc-secret-finance", TenantID: 1, KnowledgeBaseID: "space-secret", CreatorID: "bob",
			Type: "file", Title: "招聘薪资保密方案.pdf", FileName: "招聘薪资保密方案.pdf", FileType: "pdf",
			FolderPath: "人事部/机密", ParseStatus: types.ParseStatusCompleted, EnableStatus: "enabled",
			CreatedAt: now, UpdatedAt: now,
		},
		{
			ID: "doc-bob-private", TenantID: 1, KnowledgeBaseID: "space-bob-vault", CreatorID: "bob",
			Type: "file", Title: "招聘面试私密笔记.pdf", FileName: "招聘面试私密笔记.pdf", FileType: "pdf",
			FolderPath: "私密", ParseStatus: types.ParseStatusCompleted, EnableStatus: "enabled",
			CreatedAt: now, UpdatedAt: now,
		},
	}
	for _, d := range docs {
		require.NoError(t, repo.CreateKnowledge(ctx, d))
	}

	// Attach tags to authorized doc and unauthorized doc
	require.NoError(t, db.Exec(`
		INSERT INTO knowledge_tags (id, seq_id, tenant_id, knowledge_base_id, name, color)
		VALUES ('tag-compliance', 1, 1, 'space-public', '核心合规', '#0052d9'),
		       ('tag-secret', 2, 1, 'space-secret', '核心合规', '#e34d59')
	`).Error)
	require.NoError(t, repo.SetKnowledgeTags(ctx, "doc-zp", []string{"tag-compliance"}))
	require.NoError(t, repo.SetKnowledgeTags(ctx, "doc-secret-finance", []string{"tag-secret"}))

	// Alice can ONLY read space-public and space-eng (NOT space-secret or space-bob-vault)
	aliceScopes := []types.KnowledgeSearchScope{
		{TenantID: 1, KBID: "space-public"},
		{TenantID: 1, KBID: "space-eng"},
	}

	t.Run("pinyin initials zp matches 招聘制度.pdf and never leaks unauthorized spaces or deleting docs", func(t *testing.T) {
		hits, hasMore, err := repo.FastMetadataSearch(ctx, aliceScopes, "zp", 20, nil)
		require.NoError(t, err)
		assert.False(t, hasMore)
		require.Len(t, hits, 1)
		assert.Equal(t, "doc-zp", hits[0].ID)
		assert.Equal(t, "Public Plaza", hits[0].KnowledgeBaseName)
		assert.Equal(t, types.SpaceTypePublicPlaza, hits[0].SpaceType)
		require.Len(t, hits[0].Tags, 1)
		assert.Equal(t, "核心合规", hits[0].Tags[0].Name)
	})

	t.Run("full chinese pinyin matches", func(t *testing.T) {
		hits, _, err := repo.FastMetadataSearch(ctx, aliceScopes, "zhaopinzhidu", 20, nil)
		require.NoError(t, err)
		require.Len(t, hits, 1)
		assert.Equal(t, "doc-zp", hits[0].ID)
	})

	t.Run("filename substring matches", func(t *testing.T) {
		hits, _, err := repo.FastMetadataSearch(ctx, aliceScopes, "架构设计", 20, nil)
		require.NoError(t, err)
		require.Len(t, hits, 1)
		assert.Equal(t, "doc-arch", hits[0].ID)
	})

	t.Run("extension match with or without leading dot", func(t *testing.T) {
		for _, q := range []string{"docx", ".docx"} {
			hits, _, err := repo.FastMetadataSearch(ctx, aliceScopes, q, 20, nil)
			require.NoError(t, err)
			require.Len(t, hits, 1)
			assert.Equal(t, "doc-arch", hits[0].ID)
		}
	})

	t.Run("folder path match works for both ASCII and Chinese paths", func(t *testing.T) {
		hits, _, err := repo.FastMetadataSearch(ctx, aliceScopes, "engineering/backend", 20, nil)
		require.NoError(t, err)
		require.Len(t, hits, 1)
		assert.Equal(t, "doc-arch", hits[0].ID)

		hitsCN, _, err := repo.FastMetadataSearch(ctx, aliceScopes, "rsb", 20, nil)
		require.NoError(t, err)
		require.Len(t, hitsCN, 1)
		assert.Equal(t, "doc-zp", hitsCN[0].ID)
	})

	t.Run("attached Tag name match respects Space pre-filter", func(t *testing.T) {
		hits, _, err := repo.FastMetadataSearch(ctx, aliceScopes, "核心合规", 20, nil)
		require.NoError(t, err)
		require.Len(t, hits, 1)
		assert.Equal(t, "doc-zp", hits[0].ID)
	})

	t.Run("multi-token Everything query matches across pinyin and extension", func(t *testing.T) {
		hits, _, err := repo.FastMetadataSearch(ctx, aliceScopes, "zp pdf", 20, nil)
		require.NoError(t, err)
		require.Len(t, hits, 1)
		assert.Equal(t, "doc-zp", hits[0].ID)
	})

	t.Run("empty authorized scopes never return any Document", func(t *testing.T) {
		hits, hasMore, err := repo.FastMetadataSearch(ctx, nil, "zp", 20, nil)
		require.NoError(t, err)
		assert.False(t, hasMore)
		assert.Empty(t, hits)
	})
}

// TestFastMetadataSearchPostgresPinyinAndIsolation verifies migration 000139
// (pg_trgm GIN indexes + pinyin/pinyin_initials columns), pinyin matching,
// write-path updates, and strict cross-Space isolation against live PostgreSQL.
func TestFastMetadataSearchPostgresPinyinAndIsolation(t *testing.T) {
	dsn := os.Getenv("WEKNORA_REPOSITORY_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set WEKNORA_REPOSITORY_TEST_POSTGRES_DSN to run PostgreSQL pg_trgm fast metadata search tests")
	}

	admin, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	adminSQL, err := admin.DB()
	require.NoError(t, err)

	schema := "mivo_fast_search_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	require.NoError(t, admin.Exec("CREATE SCHEMA "+schema).Error)
	t.Cleanup(func() {
		require.NoError(t, admin.Exec("DROP SCHEMA "+schema+" CASCADE").Error)
		require.NoError(t, adminSQL.Close())
	})

	sep := " "
	if strings.Contains(dsn, "://") {
		sep = "?"
		if strings.Contains(dsn, "?") {
			sep = "&"
		}
	}
	db, err := gorm.Open(postgres.Open(dsn+sep+"search_path="+schema+",public"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })

	// Bootstrap minimal base tables matching production before applying 000139.
	require.NoError(t, db.Exec(`
		CREATE TABLE knowledge_bases (
			id VARCHAR(36) PRIMARY KEY,
			name VARCHAR(255) NOT NULL,
			type VARCHAR(32) NOT NULL DEFAULT 'document',
			space_type VARCHAR(32) NOT NULL DEFAULT 'department_project',
			tenant_id BIGINT NOT NULL,
			creator_id VARCHAR(36) NOT NULL DEFAULT '',
			deleted_at TIMESTAMPTZ
		);
		CREATE TABLE knowledges (
			profile JSONB,
			id VARCHAR(36) PRIMARY KEY,
			tenant_id BIGINT NOT NULL,
			knowledge_base_id VARCHAR(36) NOT NULL,
			creator_id VARCHAR(36) NOT NULL DEFAULT '',
			type VARCHAR(50) NOT NULL DEFAULT 'file',
			title VARCHAR(255) NOT NULL DEFAULT '',
			description TEXT,
			source VARCHAR(2048) NOT NULL DEFAULT '',
			parse_status VARCHAR(50) NOT NULL DEFAULT 'completed',
			enable_status VARCHAR(50) NOT NULL DEFAULT 'enabled',
			embedding_model_id VARCHAR(64),
			file_name VARCHAR(255) NOT NULL DEFAULT '',
			folder_path VARCHAR(1024) NOT NULL DEFAULT '',
			file_type VARCHAR(50) NOT NULL DEFAULT '',
			file_size BIGINT NOT NULL DEFAULT 0,
			file_path TEXT,
			preview_pdf_path TEXT NOT NULL DEFAULT '',
			preview_status VARCHAR(32) NOT NULL DEFAULT '',
			file_hash VARCHAR(64),
			storage_size BIGINT NOT NULL DEFAULT 0,
			metadata JSONB,
			custom_metadata JSONB NOT NULL DEFAULT '{}'::jsonb,
			last_faq_import_result JSONB,
			channel VARCHAR(50) NOT NULL DEFAULT 'web',
			summary_status VARCHAR(32) DEFAULT 'none',
			pending_subtasks_count INT NOT NULL DEFAULT 0,
			created_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
			updated_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
			processed_at TIMESTAMPTZ,
			error_message TEXT,
			deleted_at TIMESTAMPTZ
		);
		CREATE TABLE knowledge_tags (
			id VARCHAR(36) PRIMARY KEY,
			seq_id BIGINT NOT NULL DEFAULT 0,
			tenant_id BIGINT NOT NULL,
			knowledge_base_id VARCHAR(36) NOT NULL,
			name VARCHAR(128) NOT NULL,
			color VARCHAR(32) NOT NULL DEFAULT '',
			sort_order INT NOT NULL DEFAULT 0,
			created_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
			updated_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP
		);
		CREATE TABLE knowledge_tag_relations (
			knowledge_id VARCHAR(36) NOT NULL,
			tag_id VARCHAR(36) NOT NULL,
			created_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
			PRIMARY KEY (knowledge_id, tag_id)
		);
	`).Error)

	// Apply actual migration 000139 up SQL!
	upSQL, err := os.ReadFile(filepath.Join("..", "..", "..", "migrations", "versioned", "000139_mivo_pinyin_metadata_search.up.sql"))
	require.NoError(t, err)
	require.NoError(t, db.Exec(string(upSQL)).Error)

	ctx := context.Background()
	repo := NewKnowledgeRepository(db)

	seedSpace(t, db, "space-public", "Public Plaza", types.SpaceTypePublicPlaza, 1, "alice")
	seedSpace(t, db, "space-vault-bob", "Bob Vault", types.SpaceTypePersonalVault, 1, "bob")

	require.NoError(t, repo.CreateKnowledge(ctx, &types.Knowledge{
		ID: "pg-doc-1", TenantID: 1, KnowledgeBaseID: "space-public", CreatorID: "alice",
		Type: "file", Title: "招聘制度.pdf", FileName: "招聘制度.pdf", FileType: "pdf",
		FolderPath: "人事部/入职", ParseStatus: types.ParseStatusCompleted, EnableStatus: "enabled",
	}))
	require.NoError(t, repo.CreateKnowledge(ctx, &types.Knowledge{
		ID: "pg-doc-secret", TenantID: 1, KnowledgeBaseID: "space-vault-bob", CreatorID: "bob",
		Type: "file", Title: "招聘私密记录.pdf", FileName: "招聘私密记录.pdf", FileType: "pdf",
		FolderPath: "私密", ParseStatus: types.ParseStatusCompleted, EnableStatus: "enabled",
	}))

	hits, _, err := repo.FastMetadataSearch(ctx, []types.KnowledgeSearchScope{
		{TenantID: 1, KBID: "space-public"},
	}, "zp", 20, nil)
	require.NoError(t, err)
	require.Len(t, hits, 1)
	assert.Equal(t, "pg-doc-1", hits[0].ID)

	// Verify down migration rolls back cleanly
	downSQL, err := os.ReadFile(filepath.Join("..", "..", "..", "migrations", "versioned", "000139_mivo_pinyin_metadata_search.down.sql"))
	require.NoError(t, err)
	require.NoError(t, db.Exec(string(downSQL)).Error)
}
