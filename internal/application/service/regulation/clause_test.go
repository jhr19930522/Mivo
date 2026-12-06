package regulation

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/infrastructure/chunker"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func newTestRegulationDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := "file:" + uuid.New().String() + "?mode=memory&cache=shared&_busy_timeout=5000"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, db.AutoMigrate(
		&types.KnowledgeBase{},
		&types.Knowledge{},
		&types.Chunk{},
		&types.RegulationClause{},
		&types.SupersedeCandidate{},
		&types.SpaceMember{},
	))
	return db
}

func TestBuildDocumentTitle(t *testing.T) {
	assert.Equal(t, "商业银行资本管理办法", BuildDocumentTitle("商业银行资本管理办法", "ignored.pdf"))
	assert.Equal(t, "商业银行资本管理办法", BuildDocumentTitle("  ", "商业银行资本管理办法.pdf"))
	assert.Equal(t, "G4F填报说明", BuildDocumentTitle("", "/tmp/uploads/G4F填报说明.docx"))
	assert.Equal(t, "README", BuildDocumentTitle("", "README"))
	assert.Equal(t, "", BuildDocumentTitle("", ""))
}

func TestSyncDocumentClauses_NoOpCases(t *testing.T) {
	ctx := context.Background()
	db := newTestRegulationDB(t)
	regRepo := repository.NewRegulationRepository(db)

	doc := &types.Knowledge{ID: "doc-1", TenantID: 1, KnowledgeBaseID: "kb-1"}

	n, err := SyncDocumentClauses(ctx, nil, doc, []chunker.Chunk{{ClauseKey: "a1", Content: "x"}})
	require.NoError(t, err)
	assert.Equal(t, 0, n)

	n, err = SyncDocumentClauses(ctx, regRepo, nil, []chunker.Chunk{{ClauseKey: "a1", Content: "x"}})
	require.NoError(t, err)
	assert.Equal(t, 0, n)

	// Plain non-regulation chunks (empty ClauseKey) should no-op gracefully.
	n, err = SyncDocumentClauses(ctx, regRepo, doc, []chunker.Chunk{
		{Content: "plain paragraph 1"},
		{Content: "plain paragraph 2"},
	})
	require.NoError(t, err)
	assert.Equal(t, 0, n)

	stored, err := regRepo.ListClausesByKnowledge(ctx, doc.ID)
	require.NoError(t, err)
	assert.Empty(t, stored)
}

func TestSyncDocumentClauses_EndToEndAndReparseStability(t *testing.T) {
	ctx := context.Background()
	db := newTestRegulationDB(t)
	regRepo := repository.NewRegulationRepository(db)

	sample := `商业银行合规风险管理指引

第一章 总则

第一条 为规范商业银行合规风险管理，维护商业银行安全稳健运行，保障存款人和其他客户合法权益，促进银行业健康有序发展，根据有关法律法规制定本指引。

第二条 本指引所称合规，是指使商业银行的经营活动与法律、规则和准则相一致。本指引所称法律、规则和准则，是指适用于银行业经营活动的法律、行政法规、部门规章及其他规范性文件、经营规则、自律性组织的行业准则、行为守则和职业操守。

第三条 商业银行应建立与其经营范围、组织结构和业务规模相适应的合规风险管理体系，明确董事会、监事会、高级管理层以及合规管理部门在合规风险管理中的职责边界与报告路线。

第四条 商业银行董事会应对商业银行经营活动的合规性负最终责任，审议批准商业银行的合规政策并监督合规政策的实施，定期听取高级管理层关于合规风险管理情况的专项报告。`

	doc := &types.Knowledge{
		ID:              "doc-reg-1",
		TenantID:        1,
		KnowledgeBaseID: "kb-reg-1",
		Title:           "商业银行合规风险管理指引",
	}

	cfg := chunker.NormalizeSplitterConfig(chunker.SplitterConfig{
		ChunkSize:     120,
		ChunkOverlap:  0,
		Strategy:      chunker.StrategyRegulation,
		DocumentTitle: BuildDocumentTitle(doc.Title, doc.FileName),
	})
	splitChunks := chunker.Split(sample, cfg)
	require.NotEmpty(t, splitChunks)

	count, err := SyncDocumentClauses(ctx, regRepo, doc, splitChunks)
	require.NoError(t, err)
	require.GreaterOrEqual(t, count, 4)

	firstPass, err := regRepo.ListClausesByKnowledge(ctx, doc.ID)
	require.NoError(t, err)
	require.Len(t, firstPass, count)

	idByKey := make(map[string]string, len(firstPass))
	for _, cl := range firstPass {
		assert.Equal(t, doc.TenantID, cl.TenantID)
		assert.Equal(t, doc.KnowledgeBaseID, cl.KnowledgeBaseID)
		assert.Equal(t, doc.ID, cl.KnowledgeID)
		assert.NotEmpty(t, cl.ClauseKey)
		assert.NotEmpty(t, cl.Label)
		assert.NotEmpty(t, cl.ContentHash)
		assert.Equal(t, types.RegulationClauseEnrichNone, cl.EnrichStatus)
		idByKey[cl.ClauseKey] = cl.ID
	}

	// Simulate re-parse via ParsedChunksToChunkerChunks round-trip with the last clause removed.
	removedKey := firstPass[len(firstPass)-1].ClauseKey
	parsed := make([]types.ParsedChunk, 0, len(splitChunks))
	for _, c := range splitChunks {
		if c.ClauseKey == removedKey {
			continue
		}
		parsed = append(parsed, types.ParsedChunk{
			Content:       c.Content,
			ContextHeader: c.ContextHeader,
			ClauseKey:     c.ClauseKey,
			ClauseLabel:   c.ClauseLabel,
			Seq:           c.Seq,
			Start:         c.Start,
			End:           c.End,
		})
	}

	secondCount, err := SyncDocumentClauses(ctx, regRepo, doc, ParsedChunksToChunkerChunks(parsed))
	require.NoError(t, err)
	assert.Equal(t, count-1, secondCount)

	secondPass, err := regRepo.ListClausesByKnowledge(ctx, doc.ID)
	require.NoError(t, err)
	require.Len(t, secondPass, count-1)
	for _, cl := range secondPass {
		assert.Equal(t, idByKey[cl.ClauseKey], cl.ID, "clause %s should keep stable UUID across re-parse", cl.ClauseKey)
	}
}
