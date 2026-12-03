package repository

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/testutil/mivosqlite"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPendingIndexAndFailedIndexVisibilityAndFilters(t *testing.T) {
	db := mivosqlite.OpenInMemoryDB(
		t,
		mivosqlite.KnowledgeBasesDDL,
		mivosqlite.KnowledgesDDL,
		mivosqlite.KnowledgeTagsDDL,
		mivosqlite.KnowledgeTagRelationsDDL,
	)

	kbRepo := NewKnowledgeBaseRepository(db)
	kgRepo := NewKnowledgeRepository(db)
	ctx := context.Background()

	space := &types.KnowledgeBase{
		ID:                "space-cron-1",
		Name:              "Off-Peak Space",
		TenantID:          1,
		Type:              types.KnowledgeBaseTypeDocument,
		SpaceType:         types.SpaceTypeDepartmentProject,
		IndexScheduleMode: types.IndexScheduleModeCron,
		IndexCronExpr:     "0 2 * * *",
		EmbeddingModelID:  "mivo-bge-m3-1024",
	}
	require.NoError(t, kbRepo.CreateKnowledgeBase(ctx, space))

	reloadedSpace, err := kbRepo.GetKnowledgeBaseByID(ctx, space.ID)
	require.NoError(t, err)
	assert.Equal(t, types.IndexScheduleModeCron, reloadedSpace.IndexScheduleMode)
	assert.Equal(t, "0 2 * * *", reloadedSpace.IndexCronExpr)

	pendingDoc := &types.Knowledge{
		ID:              uuid.New().String(),
		TenantID:        1,
		KnowledgeBaseID: space.ID,
		Type:            "file",
		Title:           "Q4_Architecture_Spec.pdf",
		FileName:        "Q4_Architecture_Spec.pdf",
		FileType:        "pdf",
		FilePath:        "minio://mivo-documents/1/q4.pdf",
		ParseStatus:     types.ParseStatusPendingIndex,
		EnableStatus:    "disabled",
	}
	failedDoc := &types.Knowledge{
		ID:              uuid.New().String(),
		TenantID:        1,
		KnowledgeBaseID: space.ID,
		Type:            "file",
		Title:           "Scanned_Contract_OCR_Issue.pdf",
		FileName:        "Scanned_Contract_OCR_Issue.pdf",
		FileType:        "pdf",
		FilePath:        "minio://mivo-documents/1/scan.pdf",
		ParseStatus:     types.ParseStatusFailedIndex,
		ErrorMessage:    "DocReader OCR timeout",
		EnableStatus:    "disabled",
	}
	require.NoError(t, kgRepo.CreateKnowledge(ctx, pendingDoc))
	require.NoError(t, kgRepo.CreateKnowledge(ctx, failedDoc))

	// 1. Default listing immediately shows both pending_index and failed_index Documents.
	rows, total, err := kgRepo.ListPagedKnowledgeByKnowledgeBaseID(
		ctx, 1, space.ID, &types.Pagination{Page: 1, PageSize: 20}, types.KnowledgeListFilter{},
	)
	require.NoError(t, err)
	assert.Equal(t, int64(2), total)
	require.Len(t, rows, 2)

	// 2. Filename search immediately locates pending_index Document (0-second visibility)
	//    and failed_index Document (graceful degradation without blocking search).
	foundPending, _, err := kgRepo.SearchKnowledge(ctx, 1, "Q4_Architecture", 0, 10, nil)
	require.NoError(t, err)
	require.Len(t, foundPending, 1)
	assert.Equal(t, pendingDoc.ID, foundPending[0].ID)
	assert.Equal(t, types.ParseStatusPendingIndex, foundPending[0].ParseStatus)

	foundFailed, _, totalFailed, err := kgRepo.SearchKnowledgeInScopes(
		ctx,
		[]types.KnowledgeSearchScope{{TenantID: 1, KBID: space.ID}},
		"Scanned_Contract",
		0, 10, nil,
	)
	require.NoError(t, err)
	assert.Equal(t, int64(1), totalFailed)
	require.Len(t, foundFailed, 1)
	assert.Equal(t, failedDoc.ID, foundFailed[0].ID)
	assert.Equal(t, types.ParseStatusFailedIndex, foundFailed[0].ParseStatus)

	// 3. Status filters treat pending/pending_index and failed/failed_index consistently.
	for _, statusFilter := range []string{types.ParseStatusPendingIndex, types.ParseStatusPending} {
		filtered, cnt, err := kgRepo.ListPagedKnowledgeByKnowledgeBaseID(
			ctx, 1, space.ID, &types.Pagination{Page: 1, PageSize: 20},
			types.KnowledgeListFilter{ParseStatus: statusFilter},
		)
		require.NoError(t, err)
		assert.Equal(t, int64(1), cnt, "filter=%s", statusFilter)
		require.Len(t, filtered, 1, "filter=%s", statusFilter)
		assert.Equal(t, pendingDoc.ID, filtered[0].ID)
	}

	for _, statusFilter := range []string{types.ParseStatusFailedIndex, types.ParseStatusFailed} {
		filtered, cnt, err := kgRepo.ListPagedKnowledgeByKnowledgeBaseID(
			ctx, 1, space.ID, &types.Pagination{Page: 1, PageSize: 20},
			types.KnowledgeListFilter{ParseStatus: statusFilter},
		)
		require.NoError(t, err)
		assert.Equal(t, int64(1), cnt, "filter=%s", statusFilter)
		require.Len(t, filtered, 1, "filter=%s", statusFilter)
		assert.Equal(t, failedDoc.ID, filtered[0].ID)
	}
}
