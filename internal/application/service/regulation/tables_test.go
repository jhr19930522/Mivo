package regulation

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/testutil/mivosqlite"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stubTableIndexer struct {
	indexedItems []*types.IndexInfo
	deletedIDs   []string
	indexErr     error
	deleteErr    error
}

func (s *stubTableIndexer) BatchIndex(_ context.Context, items []*types.IndexInfo) error {
	if s.indexErr != nil {
		return s.indexErr
	}
	s.indexedItems = append(s.indexedItems, items...)
	return nil
}

func (s *stubTableIndexer) DeleteByChunkIDList(_ context.Context, ids []string) error {
	if s.deleteErr != nil {
		return s.deleteErr
	}
	s.deletedIDs = append(s.deletedIDs, ids...)
	return nil
}

func TestExtractMarkdownTables(t *testing.T) {
	sample := `### 附件1 信用风险权重表

| 资产类别 | 风险权重 | 备注 |
| --- | ---: | :--- |
| 我国中央政府债权 | 0% | 含中国人民银行 |
| 一般企业债权 | 100% | 含中小微 \| 个体 |
| 符合标准的小微企业债权 | 75% | 单户授信不超过1000万元 |

说明：上述权重适用于第一档银行。

` + "```markdown\n| 忽略列1 | 忽略列2 |\n| --- | --- |\n| 代码块内 | 不提取 |\n```" + `

表2 档次划分标准
| 档次 | 调整后表内外资产余额 | 境外债权债务余额 |
| :--- | :--- | :--- |
| 第一档 | ≥5000亿元 | 或≥300亿元 |
| 第二档 | ≥100亿元且<5000亿元 | <300亿元 |
`

	tables := ExtractMarkdownTables(sample)
	require.Len(t, tables, 2)

	assert.Equal(t, "附件1 信用风险权重表", tables[0].Caption)
	assert.Equal(t, []string{"资产类别", "风险权重", "备注"}, tables[0].Headers)
	require.Len(t, tables[0].Rows, 3)
	assert.Equal(t, "75%", tables[0].Rows[2][1])
	assert.Equal(t, "含中小微 | 个体", tables[0].Rows[1][2])
	assert.Contains(t, tables[0].Markdown, "| 符合标准的小微企业债权 | 75% | 单户授信不超过1000万元 |")

	assert.Equal(t, "表2 档次划分标准", tables[1].Caption)
	assert.Equal(t, []string{"档次", "调整后表内外资产余额", "境外债权债务余额"}, tables[1].Headers)
	require.Len(t, tables[1].Rows, 2)
}

func TestExtractAndIndexAttachmentTables_DualLayerIdempotencyAndFallback(t *testing.T) {
	ctx := context.Background()
	db := mivosqlite.OpenInMemoryDB(t)
	chunkRepo := repository.NewChunkRepository(db)

	doc := &types.Knowledge{
		ID:              "doc-tables-1",
		TenantID:        1,
		KnowledgeBaseID: "kb-reg-1",
		Title:           "商业银行资本管理办法",
	}

	attContent := `附件1 风险权重表

| 资产类别 | 风险权重 | 适用条件 |
| --- | --- | --- |
| 小微企业债权 | 75% | 单户授信不超过1000万元 |
| 一般公司债权 | 100% | 投资级以外一般企业 |
`
	require.NoError(t, chunkRepo.CreateChunks(ctx, []*types.Chunk{
		{
			ID:              "text-a1",
			TenantID:        1,
			KnowledgeID:     doc.ID,
			KnowledgeBaseID: doc.KnowledgeBaseID,
			ChunkType:       types.ChunkTypeText,
			ClauseKey:       "a1",
			ChunkIndex:      0,
			Content:         "第一条 商业银行应按附件1确定信用风险权重。",
			IsEnabled:       true,
		},
		{
			ID:              "text-att1",
			TenantID:        1,
			KnowledgeID:     doc.ID,
			KnowledgeBaseID: doc.KnowledgeBaseID,
			ChunkType:       types.ChunkTypeText,
			ClauseKey:       "att1",
			ContextHeader:   "商业银行资本管理办法 > 附件1 风险权重表",
			ChunkIndex:      1,
			Content:         attContent,
			IsEnabled:       true,
		},
	}))

	// 1. Run with nil Labeling Model -> deterministic fallback summary, ONLY table_summary indexed.
	indexer1 := &stubTableIndexer{}
	res1, err := ExtractAndIndexAttachmentTables(ctx, chunkRepo, doc, nil, indexer1)
	require.NoError(t, err)
	assert.Equal(t, 1, res1.TablesFound)
	assert.Equal(t, 1, res1.RawChunksSaved)
	assert.Equal(t, 1, res1.SummaryChunks)
	assert.Equal(t, 1, res1.SummaryIndexed)
	assert.Equal(t, 0, res1.UsedLLMCount)
	assert.Equal(t, 1, res1.FallbackCount)

	// Verify raw regulation_table chunk was persisted & NOT indexed.
	rawChunks, err := chunkRepo.ListChunksByKnowledgeIDAndTypes(ctx, 1, doc.ID, []types.ChunkType{types.ChunkTypeRegulationTable})
	require.NoError(t, err)
	require.Len(t, rawChunks, 1)
	rawChunk := rawChunks[0]
	assert.Equal(t, "att1", rawChunk.ClauseKey)
	assert.Equal(t, int(types.ChunkStatusStored), rawChunk.Status)
	assert.Contains(t, rawChunk.Content, "| 小微企业债权 | 75% | 单户授信不超过1000万元 |")

	decodedPayload, err := types.DecodeRegulationTablePayload(string(rawChunk.Metadata))
	require.NoError(t, err)
	assert.Equal(t, []string{"资产类别", "风险权重", "适用条件"}, decodedPayload.Headers)
	assert.Len(t, decodedPayload.Rows, 2)

	// Verify table_summary chunk points to rawChunk via ParentChunkID and WAS indexed.
	summaryChunks, err := chunkRepo.ListChunksByKnowledgeIDAndTypes(ctx, 1, doc.ID, []types.ChunkType{types.ChunkTypeTableSummary})
	require.NoError(t, err)
	require.Len(t, summaryChunks, 1)
	summaryChunk := summaryChunks[0]
	assert.Equal(t, rawChunk.ID, summaryChunk.ParentChunkID)
	assert.Equal(t, "att1", summaryChunk.ClauseKey)
	assert.Equal(t, int(types.ChunkStatusIndexed), summaryChunk.Status)
	assert.Contains(t, summaryChunk.Content, "资产类别")
	assert.Contains(t, summaryChunk.Content, "共2行数据")

	require.Len(t, indexer1.indexedItems, 1)
	assert.Equal(t, summaryChunk.ID, indexer1.indexedItems[0].ChunkID)
	assert.NotEqual(t, rawChunk.ID, indexer1.indexedItems[0].ChunkID)

	// 2. Test parent table hydration on SearchResult!
	hit := &types.SearchResult{
		ID:              summaryChunk.ID,
		KnowledgeID:     doc.ID,
		KnowledgeBaseID: doc.KnowledgeBaseID,
		ChunkType:       string(types.ChunkTypeTableSummary),
		ParentChunkID:   summaryChunk.ParentChunkID,
		Content:         summaryChunk.Content,
	}
	HydrateRegulationTableParents(ctx, chunkRepo, []*types.SearchResult{hit})
	assert.Contains(t, hit.Content, summaryChunk.Content)
	assert.Contains(t, hit.Content, "| 小微企业债权 | 75% | 单户授信不超过1000万元 |")
	assert.Equal(t, "att1", hit.ClauseKey)
	assert.Equal(t, "true", hit.Metadata["table_hydrated"])
	assert.Equal(t, rawChunk.ID, hit.Metadata["table_parent_chunk_id"])

	// Idempotent second hydration must not duplicate the table markdown.
	before := hit.Content
	HydrateRegulationTableParents(ctx, chunkRepo, []*types.SearchResult{hit})
	assert.Equal(t, before, hit.Content)

	// 3. Re-run with Labeling Model -> replaces old chunks & deletes old summary index cleanly.
	llmStub := &stubLabelingChat{reply: "本表规定商业银行信用风险权重法下小微企业（75%）与一般公司（100%）债权的适用权重及授信条件。"}
	indexer2 := &stubTableIndexer{}
	res2, err := ExtractAndIndexAttachmentTables(ctx, chunkRepo, doc, llmStub, indexer2)
	require.NoError(t, err)
	assert.Equal(t, 2, res2.ReplacedOldRows)
	assert.Equal(t, 1, res2.UsedLLMCount)
	assert.Equal(t, 0, res2.FallbackCount)
	assert.Equal(t, []string{summaryChunk.ID}, indexer2.deletedIDs)

	// Only 1 raw + 1 summary chunk remain (no duplicates).
	rawAfter, err := chunkRepo.ListChunksByKnowledgeIDAndTypes(ctx, 1, doc.ID, []types.ChunkType{types.ChunkTypeRegulationTable})
	require.NoError(t, err)
	require.Len(t, rawAfter, 1)
	summaryAfter, err := chunkRepo.ListChunksByKnowledgeIDAndTypes(ctx, 1, doc.ID, []types.ChunkType{types.ChunkTypeTableSummary})
	require.NoError(t, err)
	require.Len(t, summaryAfter, 1)
	assert.Equal(t, rawAfter[0].ID, summaryAfter[0].ParentChunkID)
	assert.Contains(t, summaryAfter[0].Content, "75%")

	// 4. LLM failure degrades cleanly to deterministic fallback without error.
	failingLLM := &stubLabelingChat{err: errors.New("timeout")}
	indexer3 := &stubTableIndexer{}
	res3, err := ExtractAndIndexAttachmentTables(ctx, chunkRepo, doc, failingLLM, indexer3)
	require.NoError(t, err)
	assert.Equal(t, 0, res3.UsedLLMCount)
	assert.Equal(t, 1, res3.FallbackCount)
}

func TestHydrateRegulationTableParents_CrossDocumentGuardAndCSVNoOp(t *testing.T) {
	ctx := context.Background()
	db := mivosqlite.OpenInMemoryDB(t)
	chunkRepo := repository.NewChunkRepository(db)

	require.NoError(t, chunkRepo.CreateChunks(ctx, []*types.Chunk{
		{
			ID:              "raw-doc-a",
			TenantID:        1,
			KnowledgeID:     "doc-a",
			KnowledgeBaseID: "kb-a",
			ChunkType:       types.ChunkTypeRegulationTable,
			Content:         "| col1 | col2 |\n| --- | --- |\n| secret | 99% |",
			IsEnabled:       true,
		},
		{
			ID:              "csv-parent",
			TenantID:        1,
			KnowledgeID:     "doc-csv",
			KnowledgeBaseID: "kb-a",
			ChunkType:       types.ChunkTypeText,
			Content:         "not a regulation table",
			IsEnabled:       true,
		},
	}))

	// Cross-document mismatch must NOT leak raw-doc-a into a hit from doc-b.
	crossDocHit := &types.SearchResult{
		ID:              "sum-b",
		KnowledgeID:     "doc-b",
		KnowledgeBaseID: "kb-b",
		ChunkType:       string(types.ChunkTypeTableSummary),
		ParentChunkID:   "raw-doc-a",
		Content:         "doc-b summary",
	}
	// CSV table_summary pointing to non-regulation_table parent must remain untouched.
	csvHit := &types.SearchResult{
		ID:              "csv-sum",
		KnowledgeID:     "doc-csv",
		KnowledgeBaseID: "kb-a",
		ChunkType:       string(types.ChunkTypeTableSummary),
		ParentChunkID:   "csv-parent",
		Content:         "csv summary",
	}

	HydrateRegulationTableParents(ctx, chunkRepo, []*types.SearchResult{crossDocHit, csvHit})
	assert.False(t, strings.Contains(crossDocHit.Content, "secret"))
	assert.Equal(t, "doc-b summary", crossDocHit.Content)
	assert.Equal(t, "csv summary", csvHit.Content)
}
