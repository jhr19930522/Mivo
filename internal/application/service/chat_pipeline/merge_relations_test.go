package chatpipeline

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/application/service/regulation"
	"github.com/Tencent/WeKnora/internal/testutil/mivosqlite"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func strPtr(s string) *string { return &s }

func TestPluginMerge_ClauseRelationExpansionNilSafeAndACLAndFilterTopK(t *testing.T) {
	ctx := context.Background()
	db := mivosqlite.OpenInMemoryDB(t)
	regRepo := repository.NewRegulationRepository(db)
	relRepo := repository.NewClauseRelationRepository(db)
	chunkRepo := repository.NewChunkRepository(db)
	kgRepo := repository.NewKnowledgeRepository(db)

	eff := types.EffectivenessEffective
	repealed := types.EffectivenessRepealed

	docs := []*types.Knowledge{
		{ID: "doc-main", TenantID: 1, KnowledgeBaseID: "kb-allowed", Title: "商业银行资本管理办法", ParseStatus: types.ParseStatusCompleted, EffectivenessStatus: &eff},
		{ID: "doc-amend", TenantID: 1, KnowledgeBaseID: "kb-allowed", Title: "资本管理办法修订通知", ParseStatus: types.ParseStatusCompleted, EffectivenessStatus: &eff},
		{ID: "doc-repealed", TenantID: 1, KnowledgeBaseID: "kb-allowed", Title: "旧资本办法", ParseStatus: types.ParseStatusCompleted, EffectivenessStatus: &repealed},
		{ID: "doc-secret", TenantID: 1, KnowledgeBaseID: "kb-forbidden", Title: "私密风控文档", ParseStatus: types.ParseStatusCompleted, EffectivenessStatus: &eff},
	}
	for _, d := range docs {
		require.NoError(t, db.Create(d).Error)
	}

	require.NoError(t, regRepo.UpsertClauses(ctx, "doc-main", []*types.RegulationClause{
		{TenantID: 1, KnowledgeBaseID: "kb-allowed", ClauseKey: "a20", Label: "第二十条", Breadcrumb: "商业银行资本管理办法 > 第二十条", Ordinal: 1, ContentHash: strings.Repeat("1", 64)},
		{TenantID: 1, KnowledgeBaseID: "kb-allowed", ClauseKey: "att1", Label: "附件1 权重表", Breadcrumb: "商业银行资本管理办法 > 附件1 权重表", Ordinal: 2, ContentHash: strings.Repeat("2", 64)},
	}))
	require.NoError(t, regRepo.UpsertClauses(ctx, "doc-amend", []*types.RegulationClause{
		{TenantID: 1, KnowledgeBaseID: "kb-allowed", ClauseKey: "a1", Label: "第一条", Breadcrumb: "资本管理办法修订通知 > 第一条", Ordinal: 1, ContentHash: strings.Repeat("3", 64)},
	}))
	require.NoError(t, regRepo.UpsertClauses(ctx, "doc-repealed", []*types.RegulationClause{
		{TenantID: 1, KnowledgeBaseID: "kb-allowed", ClauseKey: "a1", Label: "第一条", Breadcrumb: "旧资本办法 > 第一条", Ordinal: 1, ContentHash: strings.Repeat("4", 64)},
	}))
	require.NoError(t, regRepo.UpsertClauses(ctx, "doc-secret", []*types.RegulationClause{
		{TenantID: 1, KnowledgeBaseID: "kb-forbidden", ClauseKey: "a1", Label: "第一条", Breadcrumb: "私密风控文档 > 第一条", Ordinal: 1, ContentHash: strings.Repeat("5", 64)},
	}))

	require.NoError(t, chunkRepo.CreateChunks(ctx, []*types.Chunk{
		{ID: "chk-a20", TenantID: 1, KnowledgeID: "doc-main", KnowledgeBaseID: "kb-allowed", ChunkType: types.ChunkTypeText, ClauseKey: "a20", ChunkIndex: 0, Content: "第二十条 小微企业风险权重详见附件1。", IsEnabled: true},
		{ID: "chk-att1-raw", TenantID: 1, KnowledgeID: "doc-main", KnowledgeBaseID: "kb-allowed", ChunkType: types.ChunkTypeRegulationTable, ClauseKey: "att1", ChunkIndex: 10, Content: "| 资产类别 | 权重 |\n| --- | --- |\n| 小微企业 | 75% |", IsEnabled: true},
		{ID: "chk-att1-sum", TenantID: 1, KnowledgeID: "doc-main", KnowledgeBaseID: "kb-allowed", ChunkType: types.ChunkTypeTableSummary, ParentChunkID: "chk-att1-raw", ClauseKey: "att1", ChunkIndex: 11, Content: "附件1风险权重表摘要", IsEnabled: true},
		{ID: "chk-amend-a1", TenantID: 1, KnowledgeID: "doc-amend", KnowledgeBaseID: "kb-allowed", ChunkType: types.ChunkTypeText, ClauseKey: "a1", ChunkIndex: 0, Content: "第一条 修订小微企业风险权重适用条件。", IsEnabled: true},
		{ID: "chk-rep-a1", TenantID: 1, KnowledgeID: "doc-repealed", KnowledgeBaseID: "kb-allowed", ChunkType: types.ChunkTypeText, ClauseKey: "a1", ChunkIndex: 0, Content: "已废止旧口径。", IsEnabled: true},
		{ID: "chk-sec-a1", TenantID: 1, KnowledgeID: "doc-secret", KnowledgeBaseID: "kb-forbidden", ChunkType: types.ChunkTypeText, ClauseKey: "a1", ChunkIndex: 0, Content: "不可见私密条款。", IsEnabled: true},
	}))

	require.NoError(t, relRepo.ReplaceRelationsBySource(ctx, "doc-main", types.ClauseRelationExtractorRegex, []*types.ClauseRelation{
		{TenantID: 1, SrcClauseKey: "a20", DstKnowledgeID: strPtr("doc-main"), DstClauseKey: strPtr("att1"), RelationType: types.ClauseRelationReferences},
		{TenantID: 1, SrcClauseKey: "a20", DstKnowledgeID: strPtr("doc-amend"), DstClauseKey: strPtr("a1"), RelationType: types.ClauseRelationAmends},
		{TenantID: 1, SrcClauseKey: "a20", DstKnowledgeID: strPtr("doc-repealed"), DstClauseKey: strPtr("a1"), RelationType: types.ClauseRelationReferences},
		{TenantID: 1, SrcClauseKey: "a20", DstKnowledgeID: strPtr("doc-secret"), DstClauseKey: strPtr("a1"), RelationType: types.ClauseRelationReferences},
	}))

	// 1. Nil-safe when clauseRelRepo is NOT wired.
	emNoRel := NewEventManager()
	pNoRel := NewPluginMerge(emNoRel, chunkRepo, nil, regRepo)
	pNoRel.SetClauseRelationRepository(nil)
	cmNoRel := &types.ChatManage{
		PipelineRequest: types.PipelineRequest{
			SessionID: "sess-1",
			TenantID:  1,
			SearchTargets: types.SearchTargets{
				{Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "kb-allowed"},
			},
			RerankTopK: 1,
		},
		PipelineState: types.PipelineState{
			RerankResult: []*types.SearchResult{
				{
					ID: "chk-a20", KnowledgeID: "doc-main", KnowledgeBaseID: "kb-allowed",
					ChunkType: string(types.ChunkTypeText), ClauseKey: "a20", ClauseLabel: "第二十条",
					Content: "第二十条 小微企业风险权重详见附件1。", Score: 0.9,
				},
			},
		},
	}
	require.Nil(t, pNoRel.OnEvent(ctx, types.CHUNK_MERGE, cmNoRel, func() *PluginError { return nil }))
	require.Len(t, cmNoRel.MergeResult, 1)

	// 2. With clauseRelRepo wired via SetClauseRelationRepository + followed by PluginFilterTopK!
	em := NewEventManager()
	mergePlugin := NewPluginMerge(em, chunkRepo, nil, regRepo)
	mergePlugin.SetClauseRelationRepository(relRepo)
	mergePlugin.SetKnowledgeRepository(kgRepo)
	filterPlugin := NewPluginFilterTopK(em)

	cm := &types.ChatManage{
		PipelineRequest: types.PipelineRequest{
			SessionID: "sess-2",
			TenantID:  1,
			SearchTargets: types.SearchTargets{
				{Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "kb-allowed"},
			},
			RerankTopK: 1,
		},
		PipelineState: types.PipelineState{
			RerankResult: []*types.SearchResult{
				{
					ID: "chk-a20", KnowledgeID: "doc-main", KnowledgeBaseID: "kb-allowed",
					ChunkType: string(types.ChunkTypeText), ClauseKey: "a20", ClauseLabel: "第二十条",
					Content: "第二十条 小微企业风险权重详见附件1。", Score: 0.92,
				},
			},
		},
	}
	require.Nil(t, mergePlugin.OnEvent(ctx, types.CHUNK_MERGE, cm, func() *PluginError { return nil }))
	// Run FILTER_TOP_K with RerankTopK=1 -> related clauses MUST survive TopK!
	require.Nil(t, filterPlugin.OnEvent(ctx, types.FILTER_TOP_K, cm, func() *PluginError { return nil }))

	require.Len(t, cm.MergeResult, 3, "expected 1 anchor + 2 authorized non-repealed related clauses")
	byID := make(map[string]*types.SearchResult, len(cm.MergeResult))
	for _, r := range cm.MergeResult {
		byID[r.ID] = r
	}
	require.Contains(t, byID, "chk-a20")
	require.Contains(t, byID, "chk-att1-sum")
	assert.Contains(t, byID["chk-att1-sum"].Content, "| 小微企业 | 75% |")
	assert.Equal(t, regulation.MetadataRelationContextValue, byID["chk-att1-sum"].Metadata[regulation.MetadataRelationContext])
	require.Contains(t, byID, "chk-amend-a1")
	assert.Equal(t, "amends", byID["chk-amend-a1"].Metadata[regulation.MetadataRelationType])

	assert.NotContains(t, byID, "chk-rep-a1", "repealed clause must be filtered out")
	assert.NotContains(t, byID, "chk-sec-a1", "unauthorized Space clause must be silently skipped")
}

func TestPluginMerge_ResolveParentChunksHydratesRegulationTableSummary(t *testing.T) {
	rawParent := &types.Chunk{
		ID:              "raw-tbl-1",
		KnowledgeID:     "doc-1",
		KnowledgeBaseID: "kb-1",
		ChunkType:       types.ChunkTypeRegulationTable,
		ClauseKey:       "att1",
		Content:         "| 项目 | 比例 |\n| --- | --- |\n| 核心一级资本 | 5% |",
		IsEnabled:       true,
	}
	repo := &expandChunkRepo{
		chunks: map[string]*types.Chunk{"raw-tbl-1": rawParent},
	}
	plugin := &PluginMerge{chunkRepo: repo}
	ctx := context.Background()

	hit := &types.SearchResult{
		ID:              "sum-tbl-1",
		KnowledgeID:     "doc-1",
		KnowledgeBaseID: "kb-1",
		ChunkType:       string(types.ChunkTypeTableSummary),
		ParentChunkID:   "raw-tbl-1",
		Content:         "资本充足率最低比例表摘要",
	}
	got := plugin.resolveParentChunks(ctx, &types.ChatManage{}, []*types.SearchResult{hit})
	require.Len(t, got, 1)
	assert.Contains(t, got[0].Content, "资本充足率最低比例表摘要")
	assert.Contains(t, got[0].Content, "| 核心一级资本 | 5% |")
	assert.False(t, got[0].ContentRewritten, "table_summary hydration should not mark ContentRewritten")
	assert.Equal(t, "att1", got[0].ClauseKey)
}

type failingExcludedRegRepo struct {
	interfaces.RegulationRepository
	err error
}

func (f *failingExcludedRegRepo) ListExcludedKnowledgeIDs(context.Context, []string, bool, bool) ([]string, error) {
	return nil, f.err
}

func TestPluginMerge_ClauseRelationExpansionFailClosedOnEmptyTargetsAndFilterError(t *testing.T) {
	ctx := context.Background()
	db := mivosqlite.OpenInMemoryDB(t)
	regRepo := repository.NewRegulationRepository(db)
	relRepo := repository.NewClauseRelationRepository(db)
	chunkRepo := repository.NewChunkRepository(db)

	require.NoError(t, regRepo.UpsertClauses(ctx, "doc-main", []*types.RegulationClause{
		{TenantID: 1, KnowledgeBaseID: "kb-allowed", ClauseKey: "a1", Label: "第一条", Breadcrumb: "办法 > 第一条", Ordinal: 1, ContentHash: strings.Repeat("1", 64)},
		{TenantID: 1, KnowledgeBaseID: "kb-allowed", ClauseKey: "a2", Label: "第二条", Breadcrumb: "办法 > 第二条", Ordinal: 2, ContentHash: strings.Repeat("2", 64)},
	}))
	require.NoError(t, chunkRepo.CreateChunks(ctx, []*types.Chunk{
		{ID: "c-a1", TenantID: 1, KnowledgeID: "doc-main", KnowledgeBaseID: "kb-allowed", ChunkType: types.ChunkTypeText, ClauseKey: "a1", ChunkIndex: 0, Content: "第一条 详见第二条。", IsEnabled: true},
		{ID: "c-a2", TenantID: 1, KnowledgeID: "doc-main", KnowledgeBaseID: "kb-allowed", ChunkType: types.ChunkTypeText, ClauseKey: "a2", ChunkIndex: 1, Content: "第二条 关联目标内容。", IsEnabled: true},
	}))
	require.NoError(t, relRepo.ReplaceRelationsBySource(ctx, "doc-main", types.ClauseRelationExtractorRegex, []*types.ClauseRelation{
		{TenantID: 1, SrcClauseKey: "a1", DstKnowledgeID: strPtr("doc-main"), DstClauseKey: strPtr("a2"), RelationType: types.ClauseRelationReferences},
	}))

	anchor := func() []*types.SearchResult {
		return []*types.SearchResult{{
			ID: "c-a1", KnowledgeID: "doc-main", KnowledgeBaseID: "kb-allowed",
			ChunkType: string(types.ChunkTypeText), ClauseKey: "a1", ClauseLabel: "第一条",
			Content: "第一条 详见第二条。", Score: 0.9,
		}}
	}

	// Case 1: Empty SearchTargets must NEVER fall back to raw KnowledgeBaseIDs.
	em1 := NewEventManager()
	p1 := NewPluginMerge(em1, chunkRepo, nil, regRepo)
	p1.SetClauseRelationRepository(relRepo)
	cm1 := &types.ChatManage{
		PipelineRequest: types.PipelineRequest{
			SessionID:        "sess-empty-targets",
			TenantID:         1,
			KnowledgeBaseIDs: []string{"kb-allowed"}, // raw request input only
			SearchTargets:    nil,
		},
		PipelineState: types.PipelineState{RerankResult: anchor()},
	}
	require.Nil(t, p1.OnEvent(ctx, types.CHUNK_MERGE, cm1, func() *PluginError { return nil }))
	assert.Len(t, cm1.MergeResult, 1, "empty SearchTargets must fail closed and not fall back to raw KnowledgeBaseIDs")

	// Case 2: Empty SearchTargetTypeKnowledge target (no KnowledgeIDs) is NOT a whole-KB target.
	cm2 := &types.ChatManage{
		PipelineRequest: types.PipelineRequest{
			SessionID:        "sess-empty-doc-target",
			TenantID:         1,
			KnowledgeBaseIDs: []string{"kb-allowed"},
			SearchTargets: types.SearchTargets{
				{Type: types.SearchTargetTypeKnowledge, KnowledgeBaseID: "kb-allowed", KnowledgeIDs: nil},
				{Type: types.SearchTargetTypeKnowledge, KnowledgeBaseID: "kb-allowed", KnowledgeIDs: []string{"   "}},
			},
		},
		PipelineState: types.PipelineState{RerankResult: anchor()},
	}
	require.Nil(t, p1.OnEvent(ctx, types.CHUNK_MERGE, cm2, func() *PluginError { return nil }))
	assert.Len(t, cm2.MergeResult, 1, "empty document SearchTarget must not authorize whole-KB expansion")

	// Case 3: Regulation filter lookup error fails closed (returns anchors only, zero leakage).
	em3 := NewEventManager()
	p3 := NewPluginMerge(em3, chunkRepo, nil, &failingExcludedRegRepo{
		RegulationRepository: regRepo,
		err:                  errors.New("db unavailable"),
	})
	p3.SetClauseRelationRepository(relRepo)
	cm3 := &types.ChatManage{
		PipelineRequest: types.PipelineRequest{
			SessionID: "sess-reg-err",
			TenantID:  1,
			SearchTargets: types.SearchTargets{
				{Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "kb-allowed"},
			},
		},
		PipelineState: types.PipelineState{RerankResult: anchor()},
	}
	require.Nil(t, p3.OnEvent(ctx, types.CHUNK_MERGE, cm3, func() *PluginError { return nil }))
	assert.Len(t, cm3.MergeResult, 1, "filter repository error must fail closed and return only anchors")
}
