package repository

import (
	"context"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/testutil/mivosqlite"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGlobalTagDictionaryRepository_CRUDAndActiveNameLookup(t *testing.T) {
	db := mivosqlite.OpenInMemoryDB(t, mivosqlite.GlobalTagDictionaryDDL)

	repo := NewGlobalTagDictionaryRepository(db)
	ctx := context.Background()

	entry := &types.GlobalTagDictionaryEntry{
		ID:          uuid.New().String(),
		Name:        "Compliance",
		Color:       "#1677ff",
		Category:    "Governance",
		Description: "Regulatory and legal policies",
		SortOrder:   1,
		CreatedBy:   "admin-1",
		CreatedAt:   time.Now(),
		UpdatedAt:   time.Now(),
	}
	require.NoError(t, repo.Create(ctx, entry))

	got, err := repo.GetByID(ctx, entry.ID)
	require.NoError(t, err)
	assert.Equal(t, "Compliance", got.Name)
	assert.Equal(t, "#1677ff", got.Color)
	assert.Equal(t, "Governance", got.Category)
	assert.Equal(t, "Regulatory and legal policies", got.Description)

	// Case-insensitive lookup by name
	byName, err := repo.GetByName(ctx, "compliance")
	require.NoError(t, err)
	assert.Equal(t, entry.ID, byName.ID)

	// Update
	got.Description = "Updated compliance guidance"
	got.Color = "#52c41a"
	require.NoError(t, repo.Update(ctx, got))
	updated, err := repo.GetByID(ctx, entry.ID)
	require.NoError(t, err)
	assert.Equal(t, "Updated compliance guidance", updated.Description)
	assert.Equal(t, "#52c41a", updated.Color)

	// List with keyword and category filter
	second := &types.GlobalTagDictionaryEntry{
		ID:        uuid.New().String(),
		Name:      "Architecture",
		Color:     "#722ed1",
		Category:  "Engineering",
		SortOrder: 2,
		CreatedBy: "admin-1",
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	}
	require.NoError(t, repo.Create(ctx, second))

	all, err := repo.List(ctx, "", "")
	require.NoError(t, err)
	require.Len(t, all, 2)

	byCategory, err := repo.List(ctx, "", "Engineering")
	require.NoError(t, err)
	require.Len(t, byCategory, 1)
	assert.Equal(t, "Architecture", byCategory[0].Name)

	byKeyword, err := repo.List(ctx, "comp", "")
	require.NoError(t, err)
	require.Len(t, byKeyword, 1)
	assert.Equal(t, "Compliance", byKeyword[0].Name)

	// Soft-delete hides entry from GetByID, GetByName, and List
	require.NoError(t, repo.Delete(ctx, entry.ID))
	_, err = repo.GetByID(ctx, entry.ID)
	require.Error(t, err)
	_, err = repo.GetByName(ctx, "Compliance")
	require.Error(t, err)
	remaining, err := repo.List(ctx, "", "")
	require.NoError(t, err)
	require.Len(t, remaining, 1)
	assert.Equal(t, "Architecture", remaining[0].Name)
}

func TestKnowledgeTagRelations_UnionMergePreservesManualAndRecordsAIProvenance(t *testing.T) {
	db := setupKnowledgeTagTestDB(t)
	repo := &knowledgeRepository{db: db}
	kbID, knowledgeID, manualTagID, aiTagID := seedKnowledgeTagFixture(t, db)
	ctx := context.Background()

	// 1. User attaches manual tag
	require.NoError(t, repo.SetKnowledgeTags(ctx, knowledgeID, []string{manualTagID}))

	// 2. AI Auto-Tagging merges overlapping manualTagID + new aiTagID with source="ai"
	require.NoError(t, repo.AddKnowledgeTagRelationsWithSource(
		ctx, 1, kbID, knowledgeID, []string{manualTagID, aiTagID}, types.TagSourceAI,
	))

	// 3. Verify manualTagID stays source="manual" (never overwritten or deleted)
	// and aiTagID has source="ai".
	tagMap, err := repo.GetKnowledgeTags(ctx, []string{knowledgeID})
	require.NoError(t, err)
	require.Len(t, tagMap[knowledgeID], 2)

	sourceByID := make(map[string]string, 2)
	for _, tag := range tagMap[knowledgeID] {
		sourceByID[tag.ID] = tag.Source
	}
	assert.Equal(t, types.TagSourceManual, sourceByID[manualTagID])
	assert.Equal(t, types.TagSourceAI, sourceByID[aiTagID])

	// 4. Subsequent manual edit keeping aiTagID + adding tagC preserves aiTagID's "ai" provenance.
	tagC := uuid.New().String()
	require.NoError(t, db.Exec(`
		INSERT INTO knowledge_tags (id, seq_id, tenant_id, knowledge_base_id, name)
		VALUES (?, 3, 1, ?, 'gamma')
	`, tagC, kbID).Error)

	require.NoError(t, repo.SetKnowledgeTags(ctx, knowledgeID, []string{manualTagID, aiTagID, tagC}))
	tagMap, err = repo.GetKnowledgeTags(ctx, []string{knowledgeID})
	require.NoError(t, err)
	require.Len(t, tagMap[knowledgeID], 3)

	sourceByID = make(map[string]string, 3)
	for _, tag := range tagMap[knowledgeID] {
		sourceByID[tag.ID] = tag.Source
	}
	assert.Equal(t, types.TagSourceManual, sourceByID[manualTagID])
	assert.Equal(t, types.TagSourceAI, sourceByID[aiTagID])
	assert.Equal(t, types.TagSourceManual, sourceByID[tagC])
}

func TestSearchKnowledgeInScopes_MatchesAttachedAITagName(t *testing.T) {
	db := setupKnowledgeTestDB(t)
	require.NoError(t, db.AutoMigrate(&types.KnowledgeBase{}, &types.Knowledge{}, &types.KnowledgeTag{}, &types.KnowledgeTagRelation{}))

	repo := &knowledgeRepository{db: db}
	ctx := context.Background()

	kb := &types.KnowledgeBase{
		ID:        uuid.New().String(),
		Name:      "Engineering Space",
		Type:      types.KnowledgeBaseTypeDocument,
		SpaceType: types.SpaceTypeDepartmentProject,
		TenantID:  1,
	}
	require.NoError(t, db.Create(kb).Error)

	doc := &types.Knowledge{
		ID:              uuid.New().String(),
		TenantID:        1,
		KnowledgeBaseID: kb.ID,
		Type:            "file",
		Title:           "Q4 Report",
		FileName:        "q4-report.pdf",
		ParseStatus:     types.ParseStatusCompleted,
		EnableStatus:    "enabled",
	}
	require.NoError(t, db.Create(doc).Error)

	aiTag := &types.KnowledgeTag{
		ID:              uuid.New().String(),
		SeqID:           1,
		TenantID:        1,
		KnowledgeBaseID: kb.ID,
		Name:            "ComplianceAudit",
		Color:           "#1677ff",
	}
	require.NoError(t, db.Create(aiTag).Error)

	require.NoError(t, repo.AddKnowledgeTagRelationsWithSource(
		ctx, 1, kb.ID, doc.ID, []string{aiTag.ID}, types.TagSourceAI,
	))

	// Searching by AI tag name finds the document even though filename/title don't contain it.
	results, _, total, err := repo.SearchKnowledgeInScopes(
		ctx,
		[]types.KnowledgeSearchScope{{TenantID: 1, KBID: kb.ID}},
		"complianceaudit",
		0,
		10,
		nil,
	)
	require.NoError(t, err)
	assert.Equal(t, int64(1), total)
	require.Len(t, results, 1)
	assert.Equal(t, doc.ID, results[0].ID)
}
