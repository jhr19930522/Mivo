package postgres

import (
	"context"
	"regexp"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestVectorRetrieveAppliesExcludeKnowledgeIDs(t *testing.T) {
	t.Run("multiple excluded knowledge IDs with kb scope", func(t *testing.T) {
		repo, mock := newVectorFallbackTestRepository(t)
		expectVectorSettingSuccess(mock)
		mock.ExpectQuery(
			`SELECT .* FROM \(.* FROM embeddings WHERE dimension = \$2 AND knowledge_base_id IN \(\$3\) AND knowledge_id NOT IN \(\$4, \$5\) AND \(is_enabled IS NULL OR is_enabled = \$6\) ORDER BY`,
		).
			WithArgs("[1,0,0]", 3, "kb-reg", "doc-repealed", "doc-future", true, 100, 0.5, 5).
			WillReturnRows(sqlmock.NewRows([]string{
				"id", "content", "source_id", "source_type", "chunk_id", "knowledge_id", "knowledge_base_id", "tag_id", "score",
			}).AddRow(1, "现行条款内容", "chunk-1", 1, "chunk-1", "doc-active", "kb-reg", "", 0.92))
		mock.ExpectCommit()

		res, err := repo.VectorRetrieve(context.Background(), types.RetrieveParams{
			Embedding:           []float32{1, 0, 0},
			KnowledgeBaseIDs:    []string{"kb-reg"},
			ExcludeKnowledgeIDs: []string{"doc-repealed", "doc-future"},
			Threshold:           0.5,
			TopK:                5,
		})
		require.NoError(t, err)
		require.Len(t, res, 1)
		require.Len(t, res[0].Results, 1)
		require.Equal(t, "doc-active", res[0].Results[0].KnowledgeID)
	})

	t.Run("single excluded knowledge ID combined with whitelist", func(t *testing.T) {
		repo, mock := newVectorFallbackTestRepository(t)
		expectVectorSettingSuccess(mock)
		mock.ExpectQuery(
			`SELECT .* FROM \(.* FROM embeddings WHERE dimension = \$2 AND knowledge_base_id IN \(\$3\) AND knowledge_id IN \(\$4\) AND knowledge_id NOT IN \(\$5\) AND \(is_enabled IS NULL OR is_enabled = \$6\) ORDER BY`,
		).
			WithArgs("[1,0,0]", 3, "kb-reg", "doc-active", "doc-repealed", true, 100, 1.0, 10).
			WillReturnRows(emptyFallbackVectorRows())
		mock.ExpectCommit()

		res, err := repo.VectorRetrieve(context.Background(), types.RetrieveParams{
			Embedding:           []float32{1, 0, 0},
			KnowledgeBaseIDs:    []string{"kb-reg"},
			KnowledgeIDs:        []string{"doc-active"},
			ExcludeKnowledgeIDs: []string{"doc-repealed"},
			TopK:                10,
		})
		require.NoError(t, err)
		require.Len(t, res, 1)
		require.Empty(t, res[0].Results)
	})
}

func TestKeywordsRetrieveAppliesExcludeKnowledgeIDs(t *testing.T) {
	t.Run("multiple excluded knowledge IDs generate NOT IN", func(t *testing.T) {
		repo, mock := newKeywordTestRepository(t)
		mock.ExpectQuery(regexp.QuoteMeta(keywordScoreFunctionSQL)).
			WillReturnRows(sqlmock.NewRows([]string{"score_function"}).AddRow("paradedb.score"))

		query := `SELECT paradedb\.score\(id\) as score,.*FROM "embeddings" WHERE ` +
			`"knowledge_base_id" = \$1 AND "knowledge_id" NOT IN \(\$2,\$3\) AND ` +
			`content \|\|\| \$4 AND \(\(is_enabled IS NULL OR is_enabled = \$5\)\) ` +
			`ORDER BY "score" DESC LIMIT \$6`
		mock.ExpectQuery(query).
			WithArgs("kb-reg", "doc-repealed", "doc-future", "资本充足率", true, 5).
			WillReturnRows(sqlmock.NewRows([]string{
				"id", "chunk_id", "knowledge_id", "knowledge_base_id", "tag_id", "score",
			}).AddRow(1, "chunk-1", "doc-active", "kb-reg", "", 12.5))

		res, err := repo.KeywordsRetrieve(context.Background(), types.RetrieveParams{
			RetrieverType:       types.KeywordsRetrieverType,
			Query:               "资本充足率",
			TopK:                5,
			KnowledgeBaseIDs:    []string{"kb-reg"},
			ExcludeKnowledgeIDs: []string{"doc-repealed", "doc-future"},
		})
		require.NoError(t, err)
		require.Len(t, res, 1)
		require.Len(t, res[0].Results, 1)
		require.Equal(t, "doc-active", res[0].Results[0].KnowledgeID)
	})

	t.Run("single excluded knowledge ID combined with whitelist", func(t *testing.T) {
		repo, mock := newKeywordTestRepository(t)
		mock.ExpectQuery(regexp.QuoteMeta(keywordScoreFunctionSQL)).
			WillReturnRows(sqlmock.NewRows([]string{"score_function"}).AddRow("paradedb.score"))

		query := `SELECT paradedb\.score\(id\) as score,.*FROM "embeddings" WHERE ` +
			`"knowledge_base_id" = \$1 AND "knowledge_id" = \$2 AND "knowledge_id" <> \$3 AND ` +
			`content \|\|\| \$4 AND \(\(is_enabled IS NULL OR is_enabled = \$5\)\) ` +
			`ORDER BY "score" DESC LIMIT \$6`
		mock.ExpectQuery(query).
			WithArgs("kb-reg", "doc-active", "doc-repealed", "备付金", true, 5).
			WillReturnRows(sqlmock.NewRows([]string{
				"id", "chunk_id", "knowledge_id", "knowledge_base_id", "tag_id", "score",
			}).AddRow(2, "chunk-2", "doc-active", "kb-reg", "", 8.4))

		res, err := repo.KeywordsRetrieve(context.Background(), types.RetrieveParams{
			RetrieverType:       types.KeywordsRetrieverType,
			Query:               "备付金",
			TopK:                5,
			KnowledgeBaseIDs:    []string{"kb-reg"},
			KnowledgeIDs:        []string{"doc-active"},
			ExcludeKnowledgeIDs: []string{"doc-repealed"},
		})
		require.NoError(t, err)
		require.Len(t, res, 1)
		require.Len(t, res[0].Results, 1)
		require.Equal(t, "chunk-2", res[0].Results[0].ChunkID)
	})
}
