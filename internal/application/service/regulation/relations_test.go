package regulation

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/testutil/mivosqlite"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func strPtr(s string) *string { return &s }

func TestExtractRegexClauseRelations_IntraDocAndExternalResolution(t *testing.T) {
	srcDoc := &types.Knowledge{
		ID:              "doc-capital",
		TenantID:        1,
		KnowledgeBaseID: "kb-1",
		Title:           "商业银行资本管理办法",
		ParseStatus:     types.ParseStatusCompleted,
	}
	peerDoc := &types.Knowledge{
		ID:              "doc-risk-class",
		TenantID:        1,
		KnowledgeBaseID: "kb-1",
		Title:           "商业银行金融资产风险分类办法（2023修订）",
		ParseStatus:     types.ParseStatusCompleted,
	}
	ambiguous1 := &types.Knowledge{
		ID:              "doc-amb-1",
		TenantID:        1,
		KnowledgeBaseID: "kb-1",
		Title:           "支付结算办法",
		ParseStatus:     types.ParseStatusCompleted,
	}
	ambiguous2 := &types.Knowledge{
		ID:              "doc-amb-2",
		TenantID:        1,
		KnowledgeBaseID: "kb-2",
		Title:           "支付结算办法（试行）",
		ParseStatus:     types.ParseStatusCompleted,
	}

	clauseTexts := map[string]string{
		"a20":  "第二十条 风险权重计量详见附件1、附件二，并应符合本办法第五条、第十条以及第十五条第二款的规定。",
		"a21":  "第二十一条 违反前条规定的，应按照《商业银行金融资产风险分类办法》第十二条执行，同时参照《中华人民共和国商业银行法》第三十五条和《支付结算办法》第八条处理。",
		"att1": "附件1 信用风险权重表\n本附件权重表供参考，另见附件2。",
	}

	edges := ExtractRegexClauseRelations(srcDoc, clauseTexts, []*types.Knowledge{srcDoc, peerDoc, ambiguous1, ambiguous2})

	type edgeKey struct {
		src    string
		dstKID string
		dstCK  string
		dstExt string
		typ    types.ClauseRelationType
	}
	got := make(map[edgeKey]bool, len(edges))
	for _, e := range edges {
		k := edgeKey{src: e.SrcClauseKey, typ: e.RelationType}
		if e.DstKnowledgeID != nil {
			k.dstKID = *e.DstKnowledgeID
		}
		if e.DstClauseKey != nil {
			k.dstCK = *e.DstClauseKey
		}
		if e.DstExternalRef != nil {
			k.dstExt = *e.DstExternalRef
		}
		got[k] = true
		assert.Equal(t, types.ClauseRelationExtractorRegex, e.Extractor)
	}

	// Intra-doc attachments
	assert.True(t, got[edgeKey{"a20", "doc-capital", "att1", "", types.ClauseRelationReferences}], "expected a20 -> att1")
	assert.True(t, got[edgeKey{"a20", "doc-capital", "att2", "", types.ClauseRelationReferences}], "expected a20 -> att2")
	// Intra-doc articles & paragraph
	assert.True(t, got[edgeKey{"a20", "doc-capital", "a5", "", types.ClauseRelationReferences}], "expected a20 -> a5")
	assert.True(t, got[edgeKey{"a20", "doc-capital", "a10", "", types.ClauseRelationReferences}], "expected a20 -> a10")
	assert.True(t, got[edgeKey{"a20", "doc-capital", "a15.k2", "", types.ClauseRelationReferences}], "expected a20 -> a15.k2")
	// 前条 from a21 -> a20
	assert.True(t, got[edgeKey{"a21", "doc-capital", "a20", "", types.ClauseRelationReferences}], "expected a21 -> a20 (前条)")
	// Unambiguous in-tenant external resolution
	assert.True(t, got[edgeKey{"a21", "doc-risk-class", "a12", "", types.ClauseRelationReferences}], "expected a21 -> doc-risk-class:a12")
	// Must NOT misclassify 《商业银行金融资产风险分类办法》第十二条 as intra-doc a12
	assert.False(t, got[edgeKey{"a21", "doc-capital", "a12", "", types.ClauseRelationReferences}], "must not emit intra-doc a12 for external ref")
	// Unresolved external regulation -> dst_knowledge_id=NULL + dst_external_ref
	assert.True(t, got[edgeKey{"a21", "", "", "《中华人民共和国商业银行法》第三十五条", types.ClauseRelationReferences}], "expected unresolved external ref")
	// Ambiguous normalized title -> stays unresolved external ref
	assert.True(t, got[edgeKey{"a21", "", "", "《支付结算办法》第八条", types.ClauseRelationReferences}], "expected ambiguous title to stay external ref")
	// att1 should link to att2 and NOT self-loop to att1
	assert.True(t, got[edgeKey{"att1", "doc-capital", "att2", "", types.ClauseRelationReferences}], "expected att1 -> att2")
	assert.False(t, got[edgeKey{"att1", "doc-capital", "att1", "", types.ClauseRelationReferences}], "must not self-loop att1 -> att1")
}

func TestExtractAndPersistClauseRelations_LLMAdvisoryAndPreservesRejected(t *testing.T) {
	ctx := context.Background()
	db := mivosqlite.OpenInMemoryDB(t)
	regRepo := repository.NewRegulationRepository(db)
	relRepo := repository.NewClauseRelationRepository(db)
	chunkRepo := repository.NewChunkRepository(db)

	eff := types.EffectivenessEffective
	docA := &types.Knowledge{
		ID:                  "doc-a",
		TenantID:            1,
		KnowledgeBaseID:     "kb-1",
		Title:               "新信贷管理办法",
		ParseStatus:         types.ParseStatusCompleted,
		EffectivenessStatus: &eff,
	}
	docOld := &types.Knowledge{
		ID:                  "doc-old",
		TenantID:            1,
		KnowledgeBaseID:     "kb-1",
		Title:               "旧信贷管理办法",
		ParseStatus:         types.ParseStatusCompleted,
		EffectivenessStatus: &eff,
	}
	require.NoError(t, db.Create(docA).Error)
	require.NoError(t, db.Create(docOld).Error)

	require.NoError(t, chunkRepo.CreateChunks(ctx, []*types.Chunk{
		{
			ID: "c-a1", TenantID: 1, KnowledgeID: docA.ID, KnowledgeBaseID: "kb-1",
			ChunkType: types.ChunkTypeText, ClauseKey: "a1", ChunkIndex: 0, IsEnabled: true,
			Content: "第一条 详见附件1。但政策性银行除外，不适用本办法第二条。",
		},
		{
			ID: "c-a2", TenantID: 1, KnowledgeID: docA.ID, KnowledgeBaseID: "kb-1",
			ChunkType: types.ChunkTypeText, ClauseKey: "a2", ChunkIndex: 1, IsEnabled: true,
			Content: "第二条 本办法自施行之日起废止《旧信贷管理办法》第三条。",
		},
	}))

	llmStub := &concurrentStubChat{
		handler: func(_ context.Context, messages []chat.Message) (string, error) {
			user := messages[len(messages)-1].Content
			if strings.Contains(user, "当前条款键: a1") {
				return `{"relations":[{"relation_type":"exception_to","target_scope":"same_doc","target_clause_key":"a2","confidence":0.92,"evidence":"但政策性银行除外，不适用本办法第二条"}]}`, nil
			}
			return `{"relations":[{"relation_type":"repeals","target_scope":"external","target_document":"旧信贷管理办法","target_clause_key":"a3","target_ref":"《旧信贷管理办法》第三条","confidence":0.95,"evidence":"废止《旧信贷管理办法》第三条"}]}`, nil
		},
	}

	res, err := ExtractAndPersistClauseRelations(ctx, relRepo, regRepo, chunkRepo, docA, []*types.Knowledge{docA, docOld}, llmStub)
	require.NoError(t, err)
	assert.True(t, res.UsedLLM)
	assert.GreaterOrEqual(t, res.RegexEdges, 2)
	assert.Equal(t, 2, res.LLMEdges)

	// CRITICAL invariant: repeals edge MUST NOT mutate docOld.EffectivenessStatus!
	var reloadedOld types.Knowledge
	require.NoError(t, db.Where("id = ?", docOld.ID).First(&reloadedOld).Error)
	require.NotNil(t, reloadedOld.EffectivenessStatus)
	assert.Equal(t, types.EffectivenessEffective, *reloadedOld.EffectivenessStatus, "amends/repeals edges must be strictly advisory")

	// Reject one regex edge and re-run extraction -> rejected edge MUST NOT be resurrected!
	allActive, err := relRepo.ListActiveRelationsByKnowledge(ctx, docA.ID)
	require.NoError(t, err)
	var att1EdgeID string
	for _, r := range allActive {
		if r.Extractor == types.ClauseRelationExtractorRegex && r.DstClauseKey != nil && *r.DstClauseKey == "att1" {
			att1EdgeID = r.ID
			break
		}
	}
	require.NotEmpty(t, att1EdgeID)
	require.NoError(t, relRepo.UpdateRelationState(ctx, att1EdgeID, types.ClauseRelationStateRejected))

	_, err = ExtractAndPersistClauseRelations(ctx, relRepo, regRepo, chunkRepo, docA, []*types.Knowledge{docA, docOld}, llmStub)
	require.NoError(t, err)

	afterActive, err := relRepo.ListActiveRelationsByKnowledge(ctx, docA.ID)
	require.NoError(t, err)
	for _, r := range afterActive {
		if r.Extractor == types.ClauseRelationExtractorRegex && r.DstClauseKey != nil {
			assert.NotEqual(t, "att1", *r.DstClauseKey, "rejected edge must not be resurrected on re-extraction")
		}
	}
}

func TestExpandRelatedClauses_TwoHopACLAndEffectivenessAndBudgetCap(t *testing.T) {
	ctx := context.Background()
	db := mivosqlite.OpenInMemoryDB(t)
	regRepo := repository.NewRegulationRepository(db)
	relRepo := repository.NewClauseRelationRepository(db)
	chunkRepo := repository.NewChunkRepository(db)
	kgRepo := repository.NewKnowledgeRepository(db)

	eff := types.EffectivenessEffective
	partial := types.EffectivenessPartiallyAmended
	repealed := types.EffectivenessRepealed
	notYet := types.EffectivenessNotYetEffective

	docs := []*types.Knowledge{
		{ID: "doc-anchor", TenantID: 1, KnowledgeBaseID: "kb-allowed", Title: "主办法", ParseStatus: types.ParseStatusCompleted, EffectivenessStatus: &eff},
		{ID: "doc-amend-mid", TenantID: 1, KnowledgeBaseID: "kb-allowed", Title: "修订通知1", ParseStatus: types.ParseStatusCompleted, EffectivenessStatus: &partial},
		{ID: "doc-amend-hop2", TenantID: 1, KnowledgeBaseID: "kb-allowed", Title: "修订通知2", ParseStatus: types.ParseStatusCompleted, EffectivenessStatus: &eff},
		{ID: "doc-ref-hop2", TenantID: 1, KnowledgeBaseID: "kb-allowed", Title: "二级引用不应扩展", ParseStatus: types.ParseStatusCompleted, EffectivenessStatus: &eff},
		{ID: "doc-repealed", TenantID: 1, KnowledgeBaseID: "kb-allowed", Title: "已废止办法", ParseStatus: types.ParseStatusCompleted, EffectivenessStatus: &repealed},
		{ID: "doc-future", TenantID: 1, KnowledgeBaseID: "kb-allowed", Title: "尚未生效办法", ParseStatus: types.ParseStatusCompleted, EffectivenessStatus: &notYet},
		{ID: "doc-secret", TenantID: 1, KnowledgeBaseID: "kb-forbidden", Title: "私密空间制度", ParseStatus: types.ParseStatusCompleted, EffectivenessStatus: &eff},
	}
	for _, d := range docs {
		require.NoError(t, db.Create(d).Error)
	}

	// Create clauses & chunks for each target.
	addClause := func(docID, kbID, ck, label, content string, idx int) {
		require.NoError(t, regRepo.UpsertClauses(ctx, docID, []*types.RegulationClause{
			{TenantID: 1, KnowledgeBaseID: kbID, ClauseKey: ck, Label: label, Breadcrumb: docID + " > " + label, Ordinal: idx, ContentHash: strings.Repeat("c", 64)},
		}))
		require.NoError(t, chunkRepo.CreateChunks(ctx, []*types.Chunk{
			{
				ID:              fmt.Sprintf("chk-%s-%s", docID, ck),
				TenantID:        1,
				KnowledgeID:     docID,
				KnowledgeBaseID: kbID,
				ChunkType:       types.ChunkTypeText,
				ClauseKey:       ck,
				ChunkIndex:      idx,
				Content:         content,
				IsEnabled:       true,
			},
		}))
	}

	// Anchor doc has a1 (anchor) and att1 (dual-layer attachment table!).
	require.NoError(t, regRepo.UpsertClauses(ctx, "doc-anchor", []*types.RegulationClause{
		{TenantID: 1, KnowledgeBaseID: "kb-allowed", ClauseKey: "a1", Label: "第一条", Breadcrumb: "主办法 > 第一条", Ordinal: 1, ContentHash: strings.Repeat("1", 64)},
		{TenantID: 1, KnowledgeBaseID: "kb-allowed", ClauseKey: "att1", Label: "附件1", Breadcrumb: "主办法 > 附件1", Ordinal: 2, ContentHash: strings.Repeat("2", 64)},
	}))
	require.NoError(t, chunkRepo.CreateChunks(ctx, []*types.Chunk{
		{ID: "chk-anchor-a1", TenantID: 1, KnowledgeID: "doc-anchor", KnowledgeBaseID: "kb-allowed", ChunkType: types.ChunkTypeText, ClauseKey: "a1", ChunkIndex: 0, Content: "第一条 详见附件1。", IsEnabled: true},
		{ID: "raw-att1", TenantID: 1, KnowledgeID: "doc-anchor", KnowledgeBaseID: "kb-allowed", ChunkType: types.ChunkTypeRegulationTable, ClauseKey: "att1", ChunkIndex: 10, Content: "| 类别 | 权重 |\n| --- | --- |\n| 小微 | 75% |", IsEnabled: true},
		{ID: "sum-att1", TenantID: 1, KnowledgeID: "doc-anchor", KnowledgeBaseID: "kb-allowed", ChunkType: types.ChunkTypeTableSummary, ParentChunkID: "raw-att1", ClauseKey: "att1", ChunkIndex: 11, Content: "附件1小微权重表摘要", IsEnabled: true},
	}))

	addClause("doc-amend-mid", "kb-allowed", "a1", "第一条", "修订第一条内容", 1)
	addClause("doc-amend-hop2", "kb-allowed", "a1", "第一条", "二次修订链条条款", 1)
	addClause("doc-ref-hop2", "kb-allowed", "a1", "第一条", "普通二级引用不应被扩展", 1)
	addClause("doc-repealed", "kb-allowed", "a1", "第一条", "已废止条款内容", 1)
	addClause("doc-future", "kb-allowed", "a1", "第一条", "未生效条款内容", 1)
	addClause("doc-secret", "kb-forbidden", "a1", "第一条", "机密条款绝不可泄露", 1)

	// Hop-1 edges from doc-anchor:a1:
	//  - references -> doc-anchor:att1 (allowed, dual-layer table!)
	//  - amends     -> doc-amend-mid:a1 (allowed -> seeds Hop 2!)
	//  - references -> doc-repealed:a1 (excluded by repealed status!)
	//  - references -> doc-future:a1 (excluded by not_yet_effective status!)
	//  - references -> doc-secret:a1 (BLOCKED by Space ACL!)
	require.NoError(t, relRepo.ReplaceRelationsBySource(ctx, "doc-anchor", types.ClauseRelationExtractorRegex, []*types.ClauseRelation{
		{TenantID: 1, SrcClauseKey: "a1", DstKnowledgeID: strPtr("doc-anchor"), DstClauseKey: strPtr("att1"), RelationType: types.ClauseRelationReferences},
		{TenantID: 1, SrcClauseKey: "a1", DstKnowledgeID: strPtr("doc-amend-mid"), DstClauseKey: strPtr("a1"), RelationType: types.ClauseRelationAmends},
		{TenantID: 1, SrcClauseKey: "a1", DstKnowledgeID: strPtr("doc-repealed"), DstClauseKey: strPtr("a1"), RelationType: types.ClauseRelationReferences},
		{TenantID: 1, SrcClauseKey: "a1", DstKnowledgeID: strPtr("doc-future"), DstClauseKey: strPtr("a1"), RelationType: types.ClauseRelationReferences},
		{TenantID: 1, SrcClauseKey: "a1", DstKnowledgeID: strPtr("doc-secret"), DstClauseKey: strPtr("a1"), RelationType: types.ClauseRelationReferences},
	}))

	// Hop-2 edges from doc-amend-mid:a1:
	//  - repeals    -> doc-amend-hop2:a1 (ALLOWED at Hop 2!)
	//  - references -> doc-ref-hop2:a1   (NOT allowed at Hop 2 — only amends/repeals!)
	require.NoError(t, relRepo.ReplaceRelationsBySource(ctx, "doc-amend-mid", types.ClauseRelationExtractorLLM, []*types.ClauseRelation{
		{TenantID: 1, SrcClauseKey: "a1", DstKnowledgeID: strPtr("doc-amend-hop2"), DstClauseKey: strPtr("a1"), RelationType: types.ClauseRelationRepeals},
		{TenantID: 1, SrcClauseKey: "a1", DstKnowledgeID: strPtr("doc-ref-hop2"), DstClauseKey: strPtr("a1"), RelationType: types.ClauseRelationReferences},
	}))

	anchors := []*types.SearchResult{
		{
			ID:              "chk-anchor-a1",
			KnowledgeID:     "doc-anchor",
			KnowledgeBaseID: "kb-allowed",
			ClauseKey:       "a1",
			ClauseLabel:     "第一条",
			Content:         "第一条 详见附件1。",
			Score:           0.95,
		},
	}

	// Test WITH knowledgeRepo == nil (PluginMerge path) AND WITH knowledgeRepo != nil!
	for _, tc := range []struct {
		name   string
		kgRepo bool
	}{
		{"without_knowledge_repo", false},
		{"with_knowledge_repo", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var kr = kgRepo
			if !tc.kgRepo {
				kr = nil
			}
			expanded, err := ExpandRelatedClauses(ctx, relRepo, regRepo, chunkRepo, kr, ClauseExpansionParams{
				Anchors:         anchors,
				AuthorizedKBIDs: []string{"kb-allowed"},
				TenantID:        1,
			})
			require.NoError(t, err)

			gotDocs := make(map[string]*types.SearchResult)
			for _, r := range expanded {
				gotDocs[r.KnowledgeID+":"+r.ClauseKey] = r
				assert.Equal(t, MetadataRelationContextValue, r.Metadata[MetadataRelationContext])
				assert.NotEmpty(t, r.Metadata[MetadataRelationType])
				assert.NotEmpty(t, r.Metadata[MetadataRelationFrom])
				assert.Equal(t, KeptByClauseRelation, r.Metadata[types.MetadataKeptBy])
			}

			// Allowed Hop-1 + Hop-2 targets present.
			require.Contains(t, gotDocs, "doc-anchor:att1")
			assert.Contains(t, gotDocs["doc-anchor:att1"].Content, "| 小微 | 75% |", "expanded table_summary must hydrate parent regulation_table markdown")
			assert.Equal(t, "1", gotDocs["doc-anchor:att1"].Metadata[MetadataRelationHop])

			require.Contains(t, gotDocs, "doc-amend-mid:a1")
			assert.Equal(t, "amends", gotDocs["doc-amend-mid:a1"].Metadata[MetadataRelationType])

			require.Contains(t, gotDocs, "doc-amend-hop2:a1")
			assert.Equal(t, "2", gotDocs["doc-amend-hop2:a1"].Metadata[MetadataRelationHop])
			assert.Equal(t, "repeals", gotDocs["doc-amend-hop2:a1"].Metadata[MetadataRelationType])

			// Blocked / excluded / disallowed-hop2 targets MUST be absent!
			assert.NotContains(t, gotDocs, "doc-ref-hop2:a1", "Hop 2 must NOT traverse non-amends/repeals edges")
			assert.NotContains(t, gotDocs, "doc-repealed:a1", "repealed target must be filtered out by default")
			assert.NotContains(t, gotDocs, "doc-future:a1", "not_yet_effective target must be filtered out by default")
			assert.NotContains(t, gotDocs, "doc-secret:a1", "cross-Space unauthorized target must be silently skipped")
			assert.Len(t, expanded, 3)
		})
	}

	// Opt-in IncludeRepealed allows doc-repealed while still blocking kb-forbidden!
	optedIn, err := ExpandRelatedClauses(ctx, relRepo, regRepo, chunkRepo, kgRepo, ClauseExpansionParams{
		Anchors:          anchors,
		AuthorizedKBIDs:  []string{"kb-allowed"},
		RegulationFilter: &types.RegulationFilter{IncludeRepealed: true},
		TenantID:         1,
	})
	require.NoError(t, err)
	gotOpted := make(map[string]bool)
	for _, r := range optedIn {
		gotOpted[r.KnowledgeID+":"+r.ClauseKey] = true
	}
	assert.True(t, gotOpted["doc-repealed:a1"])
	assert.False(t, gotOpted["doc-secret:a1"], "IncludeRepealed must NEVER bypass Space ACL")

	// Empty AuthorizedKBIDs fails closed (returns 0 results).
	denied, err := ExpandRelatedClauses(ctx, relRepo, regRepo, chunkRepo, kgRepo, ClauseExpansionParams{
		Anchors:         anchors,
		AuthorizedKBIDs: nil,
		TenantID:        1,
	})
	require.NoError(t, err)
	assert.Empty(t, denied)
}

func TestExpandRelatedClauses_HardBudgetCapFive(t *testing.T) {
	ctx := context.Background()
	db := mivosqlite.OpenInMemoryDB(t)
	regRepo := repository.NewRegulationRepository(db)
	relRepo := repository.NewClauseRelationRepository(db)
	chunkRepo := repository.NewChunkRepository(db)

	clauses := make([]*types.RegulationClause, 0, 10)
	chunks := make([]*types.Chunk, 0, 10)
	rels := make([]*types.ClauseRelation, 0, 9)
	for i := 1; i <= 10; i++ {
		ck := fmt.Sprintf("a%d", i)
		clauses = append(clauses, &types.RegulationClause{
			TenantID: 1, KnowledgeBaseID: "kb-1", ClauseKey: ck,
			Label: fmt.Sprintf("第%d条", i), Breadcrumb: fmt.Sprintf("制度 > 第%d条", i),
			Ordinal: i, ContentHash: strings.Repeat(fmt.Sprintf("%d", i%10), 64),
		})
		chunks = append(chunks, &types.Chunk{
			ID: fmt.Sprintf("c-%d", i), TenantID: 1, KnowledgeID: "doc-many", KnowledgeBaseID: "kb-1",
			ChunkType: types.ChunkTypeText, ClauseKey: ck, ChunkIndex: i,
			Content: fmt.Sprintf("第%d条内容", i), IsEnabled: true,
		})
		if i > 1 {
			dstKID := "doc-many"
			dstCK := ck
			rels = append(rels, &types.ClauseRelation{
				TenantID: 1, SrcClauseKey: "a1", DstKnowledgeID: &dstKID, DstClauseKey: &dstCK,
				RelationType: types.ClauseRelationReferences,
			})
		}
	}
	require.NoError(t, regRepo.UpsertClauses(ctx, "doc-many", clauses))
	require.NoError(t, chunkRepo.CreateChunks(ctx, chunks))
	require.NoError(t, relRepo.ReplaceRelationsBySource(ctx, "doc-many", types.ClauseRelationExtractorRegex, rels))

	expanded, err := ExpandRelatedClauses(ctx, relRepo, regRepo, chunkRepo, nil, ClauseExpansionParams{
		Anchors: []*types.SearchResult{
			{ID: "c-1", KnowledgeID: "doc-many", KnowledgeBaseID: "kb-1", ClauseKey: "a1", Content: "第1条内容"},
		},
		AuthorizedKBIDs: []string{"kb-1"},
		TenantID:        1,
		MaxExtra:        99, // Must be clamped to hard cap 5!
	})
	require.NoError(t, err)
	assert.Len(t, expanded, MaxExpandedRelatedClauses, "expansion must enforce hard budget cap of 5 extra clauses")
}

func TestExpandRelatedClauses_FailClosedOnFilterErrorsAndUnwiredRepos(t *testing.T) {
	ctx := context.Background()
	db := mivosqlite.OpenInMemoryDB(t)
	relRepo := repository.NewClauseRelationRepository(db)
	chunkRepo := repository.NewChunkRepository(db)

	require.NoError(t, chunkRepo.CreateChunks(ctx, []*types.Chunk{
		{ID: "fc-1", TenantID: 1, KnowledgeID: "doc-fc", KnowledgeBaseID: "kb-1", ChunkType: types.ChunkTypeText, ClauseKey: "a1", ChunkIndex: 0, Content: "第一条", IsEnabled: true},
		{ID: "fc-2", TenantID: 1, KnowledgeID: "doc-fc", KnowledgeBaseID: "kb-1", ChunkType: types.ChunkTypeText, ClauseKey: "a2", ChunkIndex: 1, Content: "第二条", IsEnabled: true},
	}))
	require.NoError(t, relRepo.ReplaceRelationsBySource(ctx, "doc-fc", types.ClauseRelationExtractorRegex, []*types.ClauseRelation{
		{TenantID: 1, SrcClauseKey: "a1", DstKnowledgeID: strPtr("doc-fc"), DstClauseKey: strPtr("a2"), RelationType: types.ClauseRelationReferences},
	}))

	anchors := []*types.SearchResult{
		{ID: "fc-1", KnowledgeID: "doc-fc", KnowledgeBaseID: "kb-1", ClauseKey: "a1", Content: "第一条"},
	}

	// 1. ListExcludedKnowledgeIDs error must fail closed (return error, never leak).
	errExcludeRepo := &stubRegulationRepo{excludedErr: errors.New("postgres timeout")}
	got, err := ExpandRelatedClauses(ctx, relRepo, errExcludeRepo, chunkRepo, nil, ClauseExpansionParams{
		Anchors:         anchors,
		AuthorizedKBIDs: []string{"kb-1"},
		TenantID:        1,
	})
	require.Error(t, err)
	assert.Empty(t, got)

	// 2. FilterKnowledgeIDsByRegulationMeta error must fail closed (return error, never leak).
	errMetaRepo := &stubRegulationRepo{filteredErr: errors.New("meta query failed")}
	got, err = ExpandRelatedClauses(ctx, relRepo, errMetaRepo, chunkRepo, nil, ClauseExpansionParams{
		Anchors:          anchors,
		AuthorizedKBIDs:  []string{"kb-1"},
		RegulationFilter: &types.RegulationFilter{BusinessLines: []string{"资本管理"}},
		TenantID:         1,
	})
	require.Error(t, err)
	assert.Empty(t, got)

	// 3. Both regRepo == nil and knowledgeRepo == nil under default effectiveness filtering -> fail closed (nil, nil).
	got, err = ExpandRelatedClauses(ctx, relRepo, nil, chunkRepo, nil, ClauseExpansionParams{
		Anchors:         anchors,
		AuthorizedKBIDs: []string{"kb-1"},
		TenantID:        1,
	})
	require.NoError(t, err)
	assert.Empty(t, got, "must fail closed when neither regRepo nor knowledgeRepo can enforce effectiveness filtering")

	// 4. Both regRepo == nil and knowledgeRepo == nil under explicit metadata filtering (even with repealed+notYet opted in) -> fail closed.
	got, err = ExpandRelatedClauses(ctx, relRepo, nil, chunkRepo, nil, ClauseExpansionParams{
		Anchors:         anchors,
		AuthorizedKBIDs: []string{"kb-1"},
		RegulationFilter: &types.RegulationFilter{
			IncludeRepealed:        true,
			IncludeNotYetEffective: true,
			DocNumbers:             []string{"金发〔2025〕20号"},
		},
		TenantID: 1,
	})
	require.NoError(t, err)
	assert.Empty(t, got, "must fail closed when neither regRepo nor knowledgeRepo can enforce explicit metadata filters")
}
