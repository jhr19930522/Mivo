package regulation

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/testutil/mivosqlite"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type concurrentStubChat struct {
	handler     func(ctx context.Context, messages []chat.Message) (string, error)
	inFlight    atomic.Int32
	maxInFlight atomic.Int32
	calls       atomic.Int32
}

func (c *concurrentStubChat) Chat(ctx context.Context, messages []chat.Message, _ *chat.ChatOptions) (*types.ChatResponse, error) {
	cur := c.inFlight.Add(1)
	defer c.inFlight.Add(-1)
	for {
		prev := c.maxInFlight.Load()
		if cur <= prev || c.maxInFlight.CompareAndSwap(prev, cur) {
			break
		}
	}
	c.calls.Add(1)
	reply, err := c.handler(ctx, messages)
	if err != nil {
		return nil, err
	}
	return &types.ChatResponse{Content: reply}, nil
}

func (c *concurrentStubChat) ChatStream(context.Context, []chat.Message, *chat.ChatOptions) (<-chan types.StreamResponse, error) {
	return nil, errors.New("not implemented")
}

func (c *concurrentStubChat) GetModelName() string { return "stub-enrich-model" }
func (c *concurrentStubChat) GetModelID() string   { return "stub-enrich-id" }

func TestResolveEnrichConcurrency(t *testing.T) {
	t.Setenv("WEKNORA_MODEL_MAX_CONCURRENCY", "")
	assert.Equal(t, 4, ResolveEnrichConcurrency(0))

	t.Setenv("WEKNORA_MODEL_MAX_CONCURRENCY", "6")
	assert.Equal(t, 6, ResolveEnrichConcurrency(0))

	t.Setenv("WEKNORA_MODEL_MAX_CONCURRENCY", "999")
	assert.Equal(t, maxEnrichConcurrency, ResolveEnrichConcurrency(0))

	t.Setenv("WEKNORA_MODEL_MAX_CONCURRENCY", "invalid")
	assert.Equal(t, 4, ResolveEnrichConcurrency(0))

	assert.Equal(t, 2, ResolveEnrichConcurrency(2))
	assert.Equal(t, maxEnrichConcurrency, ResolveEnrichConcurrency(100))
}

func TestEnrichDocumentClauses_NilModelIsNonBlocking(t *testing.T) {
	ctx := context.Background()
	db := mivosqlite.OpenInMemoryDB(t)
	regRepo := repository.NewRegulationRepository(db)
	chunkRepo := repository.NewChunkRepository(db)

	doc := &types.Knowledge{ID: "doc-no-llm", TenantID: 1, KnowledgeBaseID: "kb-1", Title: "商业银行资本管理办法"}
	require.NoError(t, regRepo.UpsertClauses(ctx, doc.ID, []*types.RegulationClause{
		{TenantID: 1, KnowledgeBaseID: "kb-1", ClauseKey: "a1", Label: "第一条", Breadcrumb: "第一章 > 第一条", Ordinal: 1, ContentHash: strings.Repeat("a", 64)},
	}))

	res, err := EnrichDocumentClauses(ctx, regRepo, chunkRepo, doc, nil, EnrichOptions{})
	require.NoError(t, err)
	assert.Equal(t, "no_labeling_model", res.SkippedReason)
	assert.Equal(t, 0, res.Processed)

	// Clause remains untouched (enrich_status = 'none'), not marked failed.
	got, err := regRepo.GetClauseByKey(ctx, doc.ID, "a1")
	require.NoError(t, err)
	assert.Equal(t, types.RegulationClauseEnrichNone, got.EnrichStatus)
}

func TestEnrichDocumentClauses_BoundedConcurrencyAndPartialFailure(t *testing.T) {
	ctx := context.Background()
	db := mivosqlite.OpenInMemoryDB(t)
	regRepo := repository.NewRegulationRepository(db)
	chunkRepo := repository.NewChunkRepository(db)

	doc := &types.Knowledge{
		ID:              "doc-enrich-1",
		TenantID:        1,
		KnowledgeBaseID: "kb-reg",
		Title:           "商业银行资本管理办法",
	}

	clauses := make([]*types.RegulationClause, 0, 8)
	chunks := make([]*types.Chunk, 0, 8)
	for i := 1; i <= 8; i++ {
		key := fmt.Sprintf("a%d", i)
		clauses = append(clauses, &types.RegulationClause{
			TenantID:        1,
			KnowledgeBaseID: doc.KnowledgeBaseID,
			ClauseKey:       key,
			Label:           fmt.Sprintf("第%d条", i),
			Breadcrumb:      fmt.Sprintf("商业银行资本管理办法 > 第一章 > 第%d条", i),
			Ordinal:         i,
			ContentHash:     strings.Repeat(fmt.Sprintf("%d", i), 64),
		})
		chunks = append(chunks, &types.Chunk{
			ID:              fmt.Sprintf("chk-%d", i),
			TenantID:        1,
			KnowledgeID:     doc.ID,
			KnowledgeBaseID: doc.KnowledgeBaseID,
			ChunkType:       types.ChunkTypeText,
			ClauseKey:       key,
			ChunkIndex:      i,
			StartAt:         i * 100,
			EndAt:           i*100 + 50,
			Content:         fmt.Sprintf("第%d条 商业银行核心一级资本充足率不得低于5%%。", i),
			IsEnabled:       true,
		})
	}
	require.NoError(t, regRepo.UpsertClauses(ctx, doc.ID, clauses))
	require.NoError(t, chunkRepo.CreateChunks(ctx, chunks))

	// Pre-complete a1 so ListUnenrichedClauses skips it.
	require.NoError(t, regRepo.UpdateClauseEnrichment(
		ctx, doc.ID, "a1", []string{"已有标签"}, "已有释义", types.RegulationClauseEnrichCompleted,
	))

	t.Setenv("WEKNORA_MODEL_MAX_CONCURRENCY", "2")
	stub := &concurrentStubChat{
		handler: func(_ context.Context, messages []chat.Message) (string, error) {
			time.Sleep(15 * time.Millisecond)
			userMsg := messages[len(messages)-1].Content
			if strings.Contains(userMsg, "第3条") {
				return "", errors.New("upstream rate limited")
			}
			if strings.Contains(userMsg, "第4条") {
				return "not-json", nil
			}
			return "```json\n{\"scenario_tags\": [\"资本充足率计量\", \"小微授信\", \"资本充足率计量\"], \"plain_interpretation\": \"核心一级资本充足率底线为5%。\"}\n```", nil
		},
	}

	res, err := EnrichDocumentClauses(ctx, regRepo, chunkRepo, doc, stub, EnrichOptions{})
	require.NoError(t, err)
	assert.Equal(t, 7, res.TotalClauses)
	assert.Equal(t, 7, res.Processed)
	assert.Equal(t, 5, res.Succeeded)
	assert.Equal(t, 2, res.Failed)
	assert.LessOrEqual(t, int(stub.maxInFlight.Load()), 2, "semaphore must cap concurrent calls to WEKNORA_MODEL_MAX_CONCURRENCY=2")
	assert.Equal(t, int32(7), stub.calls.Load())

	// Pre-completed clause untouched.
	gotA1, err := regRepo.GetClauseByKey(ctx, doc.ID, "a1")
	require.NoError(t, err)
	assert.Equal(t, types.StringSliceJSON{"已有标签"}, gotA1.ScenarioTags)
	assert.Equal(t, types.RegulationClauseEnrichCompleted, gotA1.EnrichStatus)

	// Succeeded clause persisted with deduplicated tags & completed status.
	gotA2, err := regRepo.GetClauseByKey(ctx, doc.ID, "a2")
	require.NoError(t, err)
	assert.Equal(t, types.StringSliceJSON{"资本充足率计量", "小微授信"}, gotA2.ScenarioTags)
	assert.Equal(t, "核心一级资本充足率底线为5%。", gotA2.PlainInterpretation)
	assert.Equal(t, types.RegulationClauseEnrichCompleted, gotA2.EnrichStatus)

	// Failed clauses marked failed without aborting the batch.
	for _, failedKey := range []string{"a3", "a4"} {
		gotFailed, err := regRepo.GetClauseByKey(ctx, doc.ID, failedKey)
		require.NoError(t, err)
		assert.Equal(t, types.RegulationClauseEnrichFailed, gotFailed.EnrichStatus)
	}

	// Re-run without Force only retries the 2 failed clauses (a3, a4).
	stubRetry := &concurrentStubChat{
		handler: func(_ context.Context, _ []chat.Message) (string, error) {
			return `{"scenario_tags":["补充标签"],"plain_interpretation":"重试成功。"}`, nil
		},
	}
	retryRes, err := EnrichDocumentClauses(ctx, regRepo, chunkRepo, doc, stubRetry, EnrichOptions{})
	require.NoError(t, err)
	assert.Equal(t, 2, retryRes.TotalClauses)
	assert.Equal(t, 2, retryRes.Succeeded)
	assert.Equal(t, int32(2), stubRetry.calls.Load())
}
