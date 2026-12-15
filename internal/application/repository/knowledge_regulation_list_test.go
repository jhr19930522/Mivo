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

func TestListPagedKnowledge_RegulationFiltersAndMultiPageCounts(t *testing.T) {
	db := mivosqlite.OpenInMemoryDB(t)
	repo := NewKnowledgeRepository(db)
	ctx := context.Background()

	const tenantID = uint64(1)
	kbID := uuid.NewString()
	baseTime := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)

	seed := func(id, title string, createdOffset int, status *types.EffectivenessStatus, lines []string) {
		doc := &types.Knowledge{
			ID:                  id,
			TenantID:            tenantID,
			KnowledgeBaseID:     kbID,
			CreatorID:           "admin-1",
			Type:                "file",
			Title:               title,
			FileName:            title + ".pdf",
			FileType:            "pdf",
			ParseStatus:         types.ParseStatusCompleted,
			EnableStatus:        "enabled",
			EffectivenessStatus: status,
			BusinessLines:       types.StringSliceJSON(lines),
			CreatedAt:           baseTime.Add(time.Duration(createdOffset) * time.Minute),
			UpdatedAt:           baseTime.Add(time.Duration(createdOffset) * time.Minute),
		}
		require.NoError(t, db.Create(doc).Error)
	}

	// 5 effective credit/payments docs across multiple pages, plus repealed,
	// partially_amended, not_yet_effective, and unset (NULL) docs.
	seed("doc-1", "信贷管理办法A", 1, effStatusPtr(types.EffectivenessEffective), []string{"信贷", "公司业务"})
	seed("doc-2", "信贷管理办法B", 2, effStatusPtr(types.EffectivenessEffective), []string{"信贷"})
	seed("doc-3", "支付结算办法C", 3, effStatusPtr(types.EffectivenessEffective), []string{"支付结算"})
	seed("doc-4", "反洗钱与信贷指引D", 4, effStatusPtr(types.EffectivenessEffective), []string{"反洗钱", "信贷"})
	seed("doc-5", "已废止信贷办法E", 5, effStatusPtr(types.EffectivenessRepealed), []string{"信贷"})
	seed("doc-6", "修订后支付办法F", 6, effStatusPtr(types.EffectivenessPartiallyAmended), []string{"支付结算"})
	seed("doc-7", "未生效反洗钱办法G", 7, effStatusPtr(types.EffectivenessNotYetEffective), []string{"反洗钱"})
	seed("doc-8", "普通制度文档H", 8, nil, nil)

	// Insert a legacy row with raw empty string business_lines to ensure json_valid guards SQLite json_each.
	require.NoError(t, db.Exec(`
		INSERT INTO knowledges (id, tenant_id, knowledge_base_id, type, title, file_name, file_type, parse_status, enable_status, business_lines, created_at, updated_at)
		VALUES ('doc-legacy-empty', ?, ?, 'file', '历史空白行', 'legacy.pdf', 'pdf', 'completed', 'enabled', '', ?, ?)
	`, tenantID, kbID, baseTime.Add(9*time.Minute), baseTime.Add(9*time.Minute)).Error)

	t.Run("filter by effectiveness_status across pages", func(t *testing.T) {
		p1, total1, err := repo.ListPagedKnowledgeByKnowledgeBaseID(
			ctx, tenantID, kbID,
			&types.Pagination{Page: 1, PageSize: 2},
			types.KnowledgeListFilter{
				EffectivenessStatus: types.EffectivenessEffective,
				SortBy:              types.KnowledgeListSortByCreatedAt,
				SortOrder:           types.KnowledgeListSortAscending,
			},
		)
		require.NoError(t, err)
		assert.Equal(t, int64(4), total1)
		require.Len(t, p1, 2)
		assert.Equal(t, []string{"doc-1", "doc-2"}, []string{p1[0].ID, p1[1].ID})

		p2, total2, err := repo.ListPagedKnowledgeByKnowledgeBaseID(
			ctx, tenantID, kbID,
			&types.Pagination{Page: 2, PageSize: 2},
			types.KnowledgeListFilter{
				EffectivenessStatus: types.EffectivenessEffective,
				SortBy:              types.KnowledgeListSortByCreatedAt,
				SortOrder:           types.KnowledgeListSortAscending,
			},
		)
		require.NoError(t, err)
		assert.Equal(t, int64(4), total2)
		require.Len(t, p2, 2)
		assert.Equal(t, []string{"doc-3", "doc-4"}, []string{p2[0].ID, p2[1].ID})
	})

	t.Run("filter by single business_line across pages", func(t *testing.T) {
		p1, total, err := repo.ListPagedKnowledgeByKnowledgeBaseID(
			ctx, tenantID, kbID,
			&types.Pagination{Page: 1, PageSize: 2},
			types.KnowledgeListFilter{
				BusinessLines: []string{"信贷"},
				SortBy:        types.KnowledgeListSortByCreatedAt,
				SortOrder:     types.KnowledgeListSortAscending,
			},
		)
		require.NoError(t, err)
		assert.Equal(t, int64(4), total)
		require.Len(t, p1, 2)
		assert.Equal(t, []string{"doc-1", "doc-2"}, []string{p1[0].ID, p1[1].ID})

		p2, total2, err := repo.ListPagedKnowledgeByKnowledgeBaseID(
			ctx, tenantID, kbID,
			&types.Pagination{Page: 2, PageSize: 2},
			types.KnowledgeListFilter{
				BusinessLines: []string{"信贷"},
				SortBy:        types.KnowledgeListSortByCreatedAt,
				SortOrder:     types.KnowledgeListSortAscending,
			},
		)
		require.NoError(t, err)
		assert.Equal(t, int64(4), total2)
		require.Len(t, p2, 2)
		assert.Equal(t, []string{"doc-4", "doc-5"}, []string{p2[0].ID, p2[1].ID})
	})

	t.Run("filter by multiple business_lines uses OR semantics and combines with effectiveness_status", func(t *testing.T) {
		rows, total, err := repo.ListPagedKnowledgeByKnowledgeBaseID(
			ctx, tenantID, kbID,
			&types.Pagination{Page: 1, PageSize: 10},
			types.KnowledgeListFilter{
				EffectivenessStatus: types.EffectivenessEffective,
				BusinessLines:       []string{"支付结算", "反洗钱"},
				SortBy:              types.KnowledgeListSortByCreatedAt,
				SortOrder:           types.KnowledgeListSortAscending,
			},
		)
		require.NoError(t, err)
		assert.Equal(t, int64(2), total)
		require.Len(t, rows, 2)
		assert.Equal(t, []string{"doc-3", "doc-4"}, []string{rows[0].ID, rows[1].ID})
	})

	t.Run("unmatched business_line returns empty slice and zero total", func(t *testing.T) {
		rows, total, err := repo.ListPagedKnowledgeByKnowledgeBaseID(
			ctx, tenantID, kbID,
			&types.Pagination{Page: 1, PageSize: 10},
			types.KnowledgeListFilter{
				BusinessLines: []string{"不存在条线"},
			},
		)
		require.NoError(t, err)
		assert.Equal(t, int64(0), total)
		assert.Empty(t, rows)
	})

	t.Run("RegulationFilter excludes repealed and not_yet_effective at SQL layer while keeping NULL with zero pagination holes", func(t *testing.T) {
		// Seeded docs: doc-1..4 (effective), doc-5 (repealed), doc-6 (partially_amended),
		// doc-7 (not_yet_effective), doc-8 (NULL), doc-legacy-empty (NULL).
		// Expected visible under default RegulationFilter: 7 docs (all except doc-5 and doc-7).
		p1, total1, err := repo.ListPagedKnowledgeByKnowledgeBaseID(
			ctx, tenantID, kbID,
			&types.Pagination{Page: 1, PageSize: 3},
			types.KnowledgeListFilter{
				RegulationFilter: &types.RegulationFilter{},
				SortBy:           types.KnowledgeListSortByCreatedAt,
				SortOrder:        types.KnowledgeListSortAscending,
			},
		)
		require.NoError(t, err)
		assert.Equal(t, int64(7), total1)
		require.Len(t, p1, 3)
		assert.Equal(t, []string{"doc-1", "doc-2", "doc-3"}, []string{p1[0].ID, p1[1].ID, p1[2].ID})

		p2, total2, err := repo.ListPagedKnowledgeByKnowledgeBaseID(
			ctx, tenantID, kbID,
			&types.Pagination{Page: 2, PageSize: 3},
			types.KnowledgeListFilter{
				RegulationFilter: &types.RegulationFilter{},
				SortBy:           types.KnowledgeListSortByCreatedAt,
				SortOrder:        types.KnowledgeListSortAscending,
			},
		)
		require.NoError(t, err)
		assert.Equal(t, int64(7), total2)
		require.Len(t, p2, 3)
		// Skips doc-5 (repealed) and doc-7 (not_yet_effective) cleanly without holes!
		assert.Equal(t, []string{"doc-4", "doc-6", "doc-8"}, []string{p2[0].ID, p2[1].ID, p2[2].ID})

		p3, total3, err := repo.ListPagedKnowledgeByKnowledgeBaseID(
			ctx, tenantID, kbID,
			&types.Pagination{Page: 3, PageSize: 3},
			types.KnowledgeListFilter{
				RegulationFilter: &types.RegulationFilter{},
				SortBy:           types.KnowledgeListSortByCreatedAt,
				SortOrder:        types.KnowledgeListSortAscending,
			},
		)
		require.NoError(t, err)
		assert.Equal(t, int64(7), total3)
		require.Len(t, p3, 1)
		assert.Equal(t, "doc-legacy-empty", p3[0].ID)

		// Opt-in include_repealed with business_lines narrows cleanly.
		optedIn, totalOptedIn, err := repo.ListPagedKnowledgeByKnowledgeBaseID(
			ctx, tenantID, kbID,
			&types.Pagination{Page: 1, PageSize: 10},
			types.KnowledgeListFilter{
				RegulationFilter: &types.RegulationFilter{
					IncludeRepealed: true,
					BusinessLines:   []string{"信贷"},
				},
				SortBy:    types.KnowledgeListSortByCreatedAt,
				SortOrder: types.KnowledgeListSortAscending,
			},
		)
		require.NoError(t, err)
		assert.Equal(t, int64(4), totalOptedIn)
		assert.Equal(t, []string{"doc-1", "doc-2", "doc-4", "doc-5"}, []string{optedIn[0].ID, optedIn[1].ID, optedIn[2].ID, optedIn[3].ID})
	})
}
