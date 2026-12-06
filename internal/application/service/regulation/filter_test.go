package regulation

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/testutil/mivosqlite"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type stubRegulationRepo struct {
	excludedIDs           []string
	excludedErr           error
	lastExcludeKBIDs      []string
	lastIncludeRepealed   bool
	lastIncludeNotYetEff  bool
	excludeCallCount      int
	filteredIDs           []string
	filteredErr           error
	lastFilterKBIDs       []string
	lastFilter            *types.RegulationFilter
	filterCallCount       int
	clausesByDoc          map[string][]*types.RegulationClause
	clauseErrByDoc        map[string]error
	clauseCallCountByDocs map[string]int
}

func (s *stubRegulationRepo) UpsertClauses(context.Context, string, []*types.RegulationClause) error {
	return nil
}

func (s *stubRegulationRepo) ListClausesByKnowledge(_ context.Context, knowledgeID string) ([]*types.RegulationClause, error) {
	if s.clauseCallCountByDocs == nil {
		s.clauseCallCountByDocs = make(map[string]int)
	}
	s.clauseCallCountByDocs[knowledgeID]++
	if err, ok := s.clauseErrByDoc[knowledgeID]; ok {
		return nil, err
	}
	return s.clausesByDoc[knowledgeID], nil
}

func (s *stubRegulationRepo) GetClauseByKey(context.Context, string, string) (*types.RegulationClause, error) {
	return nil, nil
}

func (s *stubRegulationRepo) ListExcludedKnowledgeIDs(
	_ context.Context,
	kbIDs []string,
	includeRepealed, includeNotYetEffective bool,
) ([]string, error) {
	s.excludeCallCount++
	s.lastExcludeKBIDs = append([]string(nil), kbIDs...)
	s.lastIncludeRepealed = includeRepealed
	s.lastIncludeNotYetEff = includeNotYetEffective
	if s.excludedErr != nil {
		return nil, s.excludedErr
	}
	return append([]string(nil), s.excludedIDs...), nil
}

func (s *stubRegulationRepo) FilterKnowledgeIDsByRegulationMeta(
	_ context.Context,
	kbIDs []string,
	filter *types.RegulationFilter,
) ([]string, error) {
	s.filterCallCount++
	s.lastFilterKBIDs = append([]string(nil), kbIDs...)
	s.lastFilter = filter
	if s.filteredErr != nil {
		return nil, s.filteredErr
	}
	return append([]string(nil), s.filteredIDs...), nil
}

func (s *stubRegulationRepo) UpdateKnowledgeRegulationMeta(context.Context, string, map[string]any) error {
	return nil
}

func (s *stubRegulationRepo) TransitionDueNotYetEffective(context.Context, time.Time) (int64, error) {
	return 0, nil
}

func (s *stubRegulationRepo) UpsertSupersedeCandidate(context.Context, *types.SupersedeCandidate) error {
	return nil
}

func (s *stubRegulationRepo) OrientSupersedeCandidate(context.Context, string, string, string) (*types.SupersedeCandidate, error) {
	return nil, nil
}

func (s *stubRegulationRepo) ListSupersedeCandidatesByKB(context.Context, string, types.SupersedeState) ([]*types.SupersedeCandidate, error) {
	return nil, nil
}

func (s *stubRegulationRepo) GetSupersedeCandidate(context.Context, string) (*types.SupersedeCandidate, error) {
	return nil, nil
}

func (s *stubRegulationRepo) ResolveSupersedeCandidate(context.Context, string, types.SupersedeState, string) error {
	return nil
}

func (s *stubRegulationRepo) UpdateClauseEnrichment(context.Context, string, string, []string, string, string) error {
	return nil
}

func (s *stubRegulationRepo) ListUnenrichedClauses(context.Context, string) ([]*types.RegulationClause, error) {
	return nil, nil
}

func TestResolveSearchFilter_NilRepoSafe(t *testing.T) {
	params := types.SearchParams{
		QueryText:    "capital ratio",
		KnowledgeIDs: []string{"doc-1"},
	}
	got, empty, err := ResolveSearchFilter(context.Background(), nil, []string{"kb-1"}, params)
	require.NoError(t, err)
	assert.False(t, empty)
	assert.Equal(t, params, got)
}

func TestResolveSearchFilter_ValidatesDateFormatEvenWithNilRepo(t *testing.T) {
	_, _, err := ResolveSearchFilter(context.Background(), nil, []string{"kb-1"}, types.SearchParams{
		RegulationFilter: &types.RegulationFilter{EffectiveFrom: "2025/01/01"},
	})
	require.Error(t, err)
	_, ok := apperrors.IsAppError(err)
	assert.True(t, ok, "malformed effective_from should produce a typed BadRequest AppError")

	_, _, err = ResolveSearchFilter(context.Background(), nil, []string{"kb-1"}, types.SearchParams{
		RegulationFilter: &types.RegulationFilter{EffectiveTo: "not-a-date"},
	})
	require.Error(t, err)
	_, ok = apperrors.IsAppError(err)
	assert.True(t, ok, "malformed effective_to should produce a typed BadRequest AppError")
}

func TestResolveSearchFilter_DefaultEffectivenessExclusionMergesAndDeduplicates(t *testing.T) {
	repo := &stubRegulationRepo{
		excludedIDs: []string{"doc-repealed", "doc-future", "doc-existing"},
	}
	origExclude := []string{"doc-existing", "doc-manual"}
	params := types.SearchParams{
		QueryText:           "reserve ratio",
		ExcludeKnowledgeIDs: origExclude,
	}

	got, empty, err := ResolveSearchFilter(context.Background(), repo, []string{"kb-1", "kb-2"}, params)
	require.NoError(t, err)
	assert.False(t, empty)
	assert.Equal(t, 1, repo.excludeCallCount)
	assert.Equal(t, 0, repo.filterCallCount)
	assert.Equal(t, []string{"kb-1", "kb-2"}, repo.lastExcludeKBIDs)
	assert.False(t, repo.lastIncludeRepealed)
	assert.False(t, repo.lastIncludeNotYetEff)
	assert.Equal(t, []string{"doc-existing", "doc-manual", "doc-repealed", "doc-future"}, got.ExcludeKnowledgeIDs)
	// Caller slice must not be mutated.
	assert.Equal(t, []string{"doc-existing", "doc-manual"}, origExclude)
}

func TestResolveSearchFilter_OptInBothSkipsStatusQuery(t *testing.T) {
	repo := &stubRegulationRepo{
		excludedIDs: []string{"should-not-be-queried"},
	}
	params := types.SearchParams{
		RegulationFilter: &types.RegulationFilter{
			IncludeRepealed:        true,
			IncludeNotYetEffective: true,
		},
	}

	got, empty, err := ResolveSearchFilter(context.Background(), repo, []string{"kb-1"}, params)
	require.NoError(t, err)
	assert.False(t, empty)
	assert.Equal(t, 0, repo.excludeCallCount)
	assert.Empty(t, got.ExcludeKnowledgeIDs)
}

func TestResolveSearchFilter_ExplicitFilterMatchesMoreThan20DocsUncapped(t *testing.T) {
	matched := make([]string, 35)
	for i := range matched {
		matched[i] = fmt.Sprintf("doc-%02d", i+1)
	}
	repo := &stubRegulationRepo{
		filteredIDs: matched,
	}
	params := types.SearchParams{
		RegulationFilter: &types.RegulationFilter{
			BusinessLines: []string{"零售"},
		},
	}

	got, empty, err := ResolveSearchFilter(context.Background(), repo, []string{"kb-1"}, params)
	require.NoError(t, err)
	assert.False(t, empty)
	assert.Equal(t, 1, repo.filterCallCount)
	assert.Len(t, got.KnowledgeIDs, 35, "internal service-side whitelist must not be capped at 20 IDs")
	assert.Equal(t, matched, got.KnowledgeIDs)
}

func TestResolveSearchFilter_ExplicitFilterZeroMatchShortCircuits(t *testing.T) {
	repo := &stubRegulationRepo{
		filteredIDs: []string{},
	}
	params := types.SearchParams{
		RegulationFilter: &types.RegulationFilter{
			DocNumbers: []string{"不存在文号〔2099〕999号"},
		},
	}

	_, empty, err := ResolveSearchFilter(context.Background(), repo, []string{"kb-1"}, params)
	require.NoError(t, err)
	assert.True(t, empty, "explicit metadata filter matching 0 docs must short-circuit")
}

func TestResolveSearchFilter_ExplicitFilterIntersectionWithExistingKnowledgeIDs(t *testing.T) {
	t.Run("non-empty intersection keeps overlap minus excluded", func(t *testing.T) {
		repo := &stubRegulationRepo{
			excludedIDs: []string{"doc-2"},
			filteredIDs: []string{"doc-1", "doc-2", "doc-3"},
		}
		params := types.SearchParams{
			KnowledgeIDs: []string{"doc-2", "doc-3", "doc-4"},
			RegulationFilter: &types.RegulationFilter{
				BusinessLines: []string{"跨境"},
			},
		}
		got, empty, err := ResolveSearchFilter(context.Background(), repo, []string{"kb-1"}, params)
		require.NoError(t, err)
		assert.False(t, empty)
		assert.Equal(t, []string{"doc-3"}, got.KnowledgeIDs)
		assert.Equal(t, []string{"doc-2"}, got.ExcludeKnowledgeIDs)
	})

	t.Run("empty intersection short-circuits", func(t *testing.T) {
		repo := &stubRegulationRepo{
			filteredIDs: []string{"doc-1", "doc-2"},
		}
		params := types.SearchParams{
			KnowledgeIDs: []string{"doc-9"},
			RegulationFilter: &types.RegulationFilter{
				DocNumbers: []string{"银发〔2021〕1号"},
			},
		}
		_, empty, err := ResolveSearchFilter(context.Background(), repo, []string{"kb-1"}, params)
		require.NoError(t, err)
		assert.True(t, empty)
	})

	t.Run("all explicit whitelist docs excluded by effectiveness status short-circuits", func(t *testing.T) {
		repo := &stubRegulationRepo{
			excludedIDs: []string{"doc-repealed"},
			filteredIDs: []string{"doc-repealed"},
		}
		params := types.SearchParams{
			RegulationFilter: &types.RegulationFilter{
				DocNumbers: []string{"旧文号"},
			},
		}
		_, empty, err := ResolveSearchFilter(context.Background(), repo, []string{"kb-1"}, params)
		require.NoError(t, err)
		assert.True(t, empty)
	})
}

func TestResolveSearchFilter_PropagatesRepoErrorsFailClosed(t *testing.T) {
	t.Run("exclude lookup error fails closed", func(t *testing.T) {
		boom := errors.New("db offline")
		repo := &stubRegulationRepo{excludedErr: boom}
		_, empty, err := ResolveSearchFilter(context.Background(), repo, []string{"kb-1"}, types.SearchParams{})
		require.ErrorIs(t, err, boom)
		assert.False(t, empty)
	})

	t.Run("metadata filter error fails closed", func(t *testing.T) {
		boom := errors.New("filter query failed")
		repo := &stubRegulationRepo{filteredErr: boom}
		_, empty, err := ResolveSearchFilter(context.Background(), repo, []string{"kb-1"}, types.SearchParams{
			RegulationFilter: &types.RegulationFilter{BusinessLines: []string{"零售"}},
		})
		require.ErrorIs(t, err, boom)
		assert.False(t, empty)
	})
}

func TestResolveSearchFilter_SQLiteEndToEnd(t *testing.T) {
	db := mivosqlite.OpenInMemoryDB(t)
	regRepo := repository.NewRegulationRepository(db)
	ctx := context.Background()
	kbID := uuid.NewString()

	seedDoc := func(
		title, docNum string,
		effDate *time.Time,
		status *types.EffectivenessStatus,
		lines []string,
	) string {
		now := time.Now().UTC().Truncate(time.Second)
		doc := &types.Knowledge{
			ID:                  uuid.NewString(),
			TenantID:            1,
			KnowledgeBaseID:     kbID,
			CreatorID:           "alice",
			Type:                "file",
			Title:               title,
			FileName:            title + ".docx",
			FileType:            "docx",
			ParseStatus:         types.ParseStatusCompleted,
			EnableStatus:        "enabled",
			DocNumber:           docNum,
			EffectiveDate:       effDate,
			EffectivenessStatus: status,
			BusinessLines:       types.StringSliceJSON(lines),
			CreatedAt:           now,
			UpdatedAt:           now,
		}
		require.NoError(t, db.Create(doc).Error)
		return doc.ID
	}

	statusPtr := func(s types.EffectivenessStatus) *types.EffectivenessStatus { return &s }
	datePtr := func(y int, m time.Month, d int) *time.Time {
		dt := time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
		return &dt
	}

	docEffective := seedDoc("现行办法", "银发〔2021〕1号", datePtr(2021, 3, 1), statusPtr(types.EffectivenessEffective), []string{"支付结算", "零售"})
	docPartial := seedDoc("修订办法", "银发〔2020〕2号", datePtr(2020, 6, 1), statusPtr(types.EffectivenessPartiallyAmended), []string{"零售"})
	docRepealed := seedDoc("已废止办法", "银发〔2015〕3号", datePtr(2015, 1, 1), statusPtr(types.EffectivenessRepealed), []string{"零售"})
	docFuture := seedDoc("尚未生效办法", "银发〔2030〕4号", datePtr(2030, 1, 1), statusPtr(types.EffectivenessNotYetEffective), []string{"零售"})
	docNoStatus := seedDoc("普通文档无状态", "", nil, nil, nil)

	// 1. Default search excludes repealed and not_yet_effective, NEVER excludes NULL status / effective / partial.
	got, empty, err := ResolveSearchFilter(ctx, regRepo, []string{kbID}, types.SearchParams{QueryText: "监管要求"})
	require.NoError(t, err)
	assert.False(t, empty)
	assert.ElementsMatch(t, []string{docRepealed, docFuture}, got.ExcludeKnowledgeIDs)
	assert.NotContains(t, got.ExcludeKnowledgeIDs, docNoStatus)
	assert.NotContains(t, got.ExcludeKnowledgeIDs, docEffective)
	assert.NotContains(t, got.ExcludeKnowledgeIDs, docPartial)

	// 2. Explicit metadata filter narrows to matching effective docs and drops repealed/future unless opted in.
	got, empty, err = ResolveSearchFilter(ctx, regRepo, []string{kbID}, types.SearchParams{
		QueryText: "零售监管",
		RegulationFilter: &types.RegulationFilter{
			BusinessLines: []string{"零售"},
		},
	})
	require.NoError(t, err)
	assert.False(t, empty)
	assert.ElementsMatch(t, []string{docEffective, docPartial}, got.KnowledgeIDs)

	// 3. Opting into repealed includes docRepealed when matching metadata.
	got, empty, err = ResolveSearchFilter(ctx, regRepo, []string{kbID}, types.SearchParams{
		QueryText: "历史办法",
		RegulationFilter: &types.RegulationFilter{
			IncludeRepealed: true,
			DocNumbers:      []string{"2015"},
		},
	})
	require.NoError(t, err)
	assert.False(t, empty)
	assert.Equal(t, []string{docRepealed}, got.KnowledgeIDs)

	// 4. Without IncludeRepealed, querying repealed doc_number short-circuits to emptyResult=true.
	_, empty, err = ResolveSearchFilter(ctx, regRepo, []string{kbID}, types.SearchParams{
		QueryText: "历史办法",
		RegulationFilter: &types.RegulationFilter{
			DocNumbers: []string{"2015"},
		},
	})
	require.NoError(t, err)
	assert.True(t, empty)
}

func TestHydrateSearchResultClauseLabels(t *testing.T) {
	repo := &stubRegulationRepo{
		clausesByDoc: map[string][]*types.RegulationClause{
			"doc-1": {
				{KnowledgeID: "doc-1", ClauseKey: "a20", Label: "第二十条"},
				{KnowledgeID: "doc-1", ClauseKey: "a20.k2", Label: "第二十条第二款"},
			},
		},
		clauseErrByDoc: map[string]error{
			"doc-err": gorm.ErrInvalidDB,
		},
	}

	results := []*types.SearchResult{
		{ID: "c1", KnowledgeID: "doc-1", ClauseKey: "a20.k2"},
		{ID: "c2", KnowledgeID: "doc-1", ClauseKey: "a20"},
		{ID: "c3", KnowledgeID: "doc-1", ClauseKey: "a99"},                              // missing key stays empty
		{ID: "c4", KnowledgeID: "doc-plain"},                                            // non-regulation chunk skipped
		{ID: "c5", KnowledgeID: "doc-1", ClauseKey: "a20", ClauseLabel: "preset-label"}, // existing label preserved
		{ID: "c6", KnowledgeID: "doc-err", ClauseKey: "a1"},                             // error degrades gracefully
		{
			ID:          "c7",
			KnowledgeID: "doc-1",
			CitationSources: []*types.SearchResult{
				{ID: "c7-sub", KnowledgeID: "doc-1", ClauseKey: "a20.k2"},
			},
		},
	}

	HydrateSearchResultClauseLabels(context.Background(), repo, results)

	assert.Equal(t, "第二十条第二款", results[0].ClauseLabel)
	assert.Equal(t, "第二十条", results[1].ClauseLabel)
	assert.Empty(t, results[2].ClauseLabel)
	assert.Empty(t, results[3].ClauseLabel)
	assert.Equal(t, "preset-label", results[4].ClauseLabel)
	assert.Empty(t, results[5].ClauseLabel)
	assert.Equal(t, "第二十条第二款", results[6].CitationSources[0].ClauseLabel)

	// Batched once per unique KnowledgeID that needed lookup (doc-plain must not be queried).
	assert.Equal(t, 1, repo.clauseCallCountByDocs["doc-1"])
	assert.Equal(t, 1, repo.clauseCallCountByDocs["doc-err"])
	assert.Equal(t, 0, repo.clauseCallCountByDocs["doc-plain"])
}

func TestKnowledgeMatchesFilter(t *testing.T) {
	eff := types.EffectivenessEffective
	rep := types.EffectivenessRepealed
	fut := types.EffectivenessNotYetEffective
	d2021 := time.Date(2021, 3, 1, 0, 0, 0, 0, time.UTC)

	normalDoc := &types.Knowledge{ID: "plain"}
	effectiveDoc := &types.Knowledge{
		ID:                  "eff",
		DocNumber:           "中国人民银行令〔2021〕第1号",
		EffectiveDate:       &d2021,
		EffectivenessStatus: &eff,
		BusinessLines:       types.StringSliceJSON{"支付结算", "零售"},
	}
	repealedDoc := &types.Knowledge{ID: "rep", EffectivenessStatus: &rep}
	futureDoc := &types.Knowledge{ID: "fut", EffectivenessStatus: &fut}

	assert.False(t, KnowledgeMatchesFilter(nil, nil))
	assert.True(t, KnowledgeMatchesFilter(normalDoc, nil))
	assert.True(t, KnowledgeMatchesFilter(effectiveDoc, nil))
	assert.False(t, KnowledgeMatchesFilter(repealedDoc, nil))
	assert.False(t, KnowledgeMatchesFilter(futureDoc, nil))

	assert.True(t, KnowledgeMatchesFilter(repealedDoc, &types.RegulationFilter{IncludeRepealed: true}))
	assert.True(t, KnowledgeMatchesFilter(futureDoc, &types.RegulationFilter{IncludeNotYetEffective: true}))

	assert.True(t, KnowledgeMatchesFilter(effectiveDoc, &types.RegulationFilter{
		DocNumbers:    []string{"〔2021〕第1号"},
		EffectiveFrom: "2021-01-01",
		EffectiveTo:   "2021-12-31",
		BusinessLines: []string{"零售"},
	}))
	assert.False(t, KnowledgeMatchesFilter(effectiveDoc, &types.RegulationFilter{
		EffectiveFrom: "2022-01-01",
	}))
	assert.False(t, KnowledgeMatchesFilter(effectiveDoc, &types.RegulationFilter{
		BusinessLines: []string{"小微零售"},
	}))
	assert.False(t, KnowledgeMatchesFilter(normalDoc, &types.RegulationFilter{
		EffectiveFrom: "2020-01-01",
	}))
}
