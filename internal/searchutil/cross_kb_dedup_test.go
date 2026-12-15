package searchutil

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestCrossKBFileChunkKey(t *testing.T) {
	k1 := CrossKBFileChunkKey("ABC123", "DEF456", "text", 0, "hello")
	k2 := CrossKBFileChunkKey("abc123", "def456", "text", 3, "hello")
	require.Equal(t, k1, k2, "file_hash + content_hash must match case-insensitively across KBs")

	// Different file_hash with different content_hash must remain distinct.
	k3 := CrossKBFileChunkKey("OTHER", "ZZZ999", "text", 0, "world")
	require.NotEqual(t, k1, k3)

	// File hash without content_hash falls back to content signature.
	kSig1 := CrossKBFileChunkKey("abc123", "", "text", 0, "  第一条 监管口径要求  ")
	kSig2 := CrossKBFileChunkKey("abc123", "", "text", 2, "第一条 监管口径要求")
	require.Equal(t, kSig1, kSig2)

	// Empty hashes return empty key so callers fall back to ChunkID.
	require.Empty(t, CrossKBFileChunkKey("", "", "text", 0, "plain text without hashes"))
}

func TestDeduplicateCrossKBSearchResults_CountsDuplicateFileWeightOnce(t *testing.T) {
	results := []*types.SearchResult{
		{
			ID:               "chunk-kb2-copy",
			KnowledgeID:      "doc-kb2",
			KnowledgeBaseID:  "kb-2",
			FileHash:         "sha256-same-file",
			ChunkContentHash: "sha256-chunk-1",
			Content:          "商业银行票据贴现应纳入交易单据表报送",
			Score:            0.81,
		},
		{
			ID:               "chunk-kb1-copy",
			KnowledgeID:      "doc-kb1",
			KnowledgeBaseID:  "kb-1",
			FileHash:         "sha256-same-file",
			ChunkContentHash: "sha256-chunk-1",
			Content:          "商业银行票据贴现应纳入交易单据表报送",
			Score:            0.93,
		},
		{
			ID:               "chunk-distinct",
			KnowledgeID:      "doc-distinct",
			KnowledgeBaseID:  "kb-2",
			FileHash:         "sha256-other-file",
			ChunkContentHash: "sha256-chunk-2",
			Content:          "转贴现业务填报说明",
			Score:            0.85,
		},
	}

	got := DeduplicateCrossKBSearchResults(results, true)
	require.Len(t, got, 2)
	require.Equal(t, "chunk-kb1-copy", got[0].ID, "highest-scoring copy must win")
	require.InDelta(t, 0.93, got[0].Score, 1e-9, "score must never be summed across duplicate copies")
	require.Equal(t, "chunk-distinct", got[1].ID, "distinct document must immediately take rank 2")
}

func TestDeduplicateCrossKBSearchResults_PreservesDistinctImagesInSameDocBeforeRerank(t *testing.T) {
	img1 := &types.SearchResult{
		ID:               "img-1",
		KnowledgeID:      "doc-1",
		KnowledgeBaseID:  "kb-1",
		FileHash:         "sha256-doc-1",
		ChunkContentHash: "sha256-img-1",
		ChunkType:        string(types.ChunkTypeImageOCR),
		ImageInfo:        `[{"url":"img://1"}]`,
		Content:          "流程图",
		Score:            0.9,
	}
	img2 := &types.SearchResult{
		ID:               "img-2",
		KnowledgeID:      "doc-1",
		KnowledgeBaseID:  "kb-1",
		FileHash:         "sha256-doc-1",
		ChunkContentHash: "sha256-img-2",
		ChunkType:        string(types.ChunkTypeImageOCR),
		ImageInfo:        `[{"url":"img://2"}]`,
		Content:          "流程图",
		Score:            0.88,
	}
	img1DupOtherKB := &types.SearchResult{
		ID:               "img-1-kb2",
		KnowledgeID:      "doc-1-copy",
		KnowledgeBaseID:  "kb-2",
		FileHash:         "sha256-doc-1",
		ChunkContentHash: "sha256-img-1",
		ChunkType:        string(types.ChunkTypeImageOCR),
		ImageInfo:        `[{"url":"img://1-copy"}]`,
		Content:          "流程图",
		Score:            0.85,
	}

	got := DeduplicateCrossKBSearchResults([]*types.SearchResult{img1, img2, img1DupOtherKB}, true)
	require.Len(t, got, 2)
	require.Equal(t, "img-1", got[0].ID)
	require.Equal(t, "img-2", got[1].ID)
}
