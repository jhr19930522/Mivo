package regulation

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/testutil/mivosqlite"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stubSystemSettingService struct {
	interfaces.SystemSettingService
	values map[string]string
}

func (s *stubSystemSettingService) GetString(_ context.Context, key, _ string, def string) string {
	if s.values != nil {
		if v, ok := s.values[key]; ok {
			return v
		}
	}
	return def
}

func (s *stubSystemSettingService) Update(_ context.Context, key string, rawValue any) (*types.SystemSetting, error) {
	if s.values == nil {
		s.values = make(map[string]string)
	}
	if str, ok := rawValue.(string); ok {
		s.values[key] = str
	}
	return &types.SystemSetting{Key: key}, nil
}

type stubTaskEnqueuer struct {
	tasks []*asynq.Task
}

func (e *stubTaskEnqueuer) Enqueue(task *asynq.Task, _ ...asynq.Option) (*asynq.TaskInfo, error) {
	e.tasks = append(e.tasks, task)
	return &asynq.TaskInfo{Type: task.Type()}, nil
}

type baseChat interface {
	chat.Chat
}

type stubTeacherChat struct {
	baseChat
	fn func(ctx context.Context, messages []chat.Message) (string, error)
}

func (s *stubTeacherChat) Chat(ctx context.Context, messages []chat.Message, _ *chat.ChatOptions) (*types.ChatResponse, error) {
	content, err := s.fn(ctx, messages)
	if err != nil {
		return nil, err
	}
	return &types.ChatResponse{Content: content}, nil
}

type stubCandidateRetriever struct {
	candidates []CandidatePassage
}

func (r *stubCandidateRetriever) RetrieveCandidates(_ context.Context, _ string, topK int) ([]CandidatePassage, error) {
	if topK > 0 && len(r.candidates) > topK {
		return append([]CandidatePassage(nil), r.candidates[:topK]...), nil
	}
	return append([]CandidatePassage(nil), r.candidates...), nil
}

type stubRerankerClient struct {
	info         *RerankerInfo
	scoreBySlot  map[string]map[string]float64 // slot -> passage substring -> score
	loaded       []string
	promotedCnt  int
	unloaded     []string
	reloaded     []string
	activeVer    string
	candidateVer *string
}

func (r *stubRerankerClient) Info(_ context.Context) (*RerankerInfo, error) {
	if r.info != nil {
		cp := *r.info
		if r.activeVer != "" {
			cp.ActiveVersion = r.activeVer
		}
		cp.CandidateVersion = r.candidateVer
		return &cp, nil
	}
	return &RerankerInfo{
		ModelID:          DefaultRerankerBaseModel,
		ActiveVersion:    r.activeVer,
		CandidateVersion: r.candidateVer,
	}, nil
}

func (r *stubRerankerClient) Load(_ context.Context, version, _ string) error {
	r.loaded = append(r.loaded, version)
	v := version
	r.candidateVer = &v
	return nil
}

func (r *stubRerankerClient) Promote(_ context.Context) error {
	r.promotedCnt++
	if r.candidateVer != nil {
		r.activeVer = *r.candidateVer
		r.candidateVer = nil
	}
	return nil
}

func (r *stubRerankerClient) Unload(_ context.Context, slot string) error {
	r.unloaded = append(r.unloaded, slot)
	r.candidateVer = nil
	return nil
}

func (r *stubRerankerClient) Reload(_ context.Context, version string) error {
	r.reloaded = append(r.reloaded, version)
	r.activeVer = version
	r.candidateVer = nil
	return nil
}

func (r *stubRerankerClient) RerankSlot(_ context.Context, slot, _ string, texts []string) ([]RerankerScoreItem, error) {
	rules := r.scoreBySlot[slot]
	items := make([]RerankerScoreItem, 0, len(texts))
	for i, txt := range texts {
		score := 0.1
		for substr, val := range rules {
			if strings.Contains(txt, substr) {
				score = val
				break
			}
		}
		items = append(items, RerankerScoreItem{Index: i, Score: score})
	}
	// Sort descending by score, tie-break by index ascending.
	for i := 0; i < len(items); i++ {
		for j := i + 1; j < len(items); j++ {
			if items[j].Score > items[i].Score || (items[j].Score == items[i].Score && items[j].Index < items[i].Index) {
				items[i], items[j] = items[j], items[i]
			}
		}
	}
	return items, nil
}

func TestTriggerSynthesizeAndSynthesizeForClauses(t *testing.T) {
	db := mivosqlite.OpenInMemoryDB(t)
	trainingRepo := repository.NewTrainingRepository(db)
	regRepo := repository.NewRegulationRepository(db)
	kgRepo := repository.NewKnowledgeRepository(db)
	chunkRepo := repository.NewChunkRepository(db)
	kbRepo := repository.NewKnowledgeBaseRepository(db)

	kbReg1 := &types.KnowledgeBase{
		ID:               "kb-reg-1",
		TenantID:         1,
		Name:             "合规制度库1",
		Type:             types.KnowledgeBaseTypeDocument,
		SpaceType:        types.SpaceTypePublicPlaza,
		RegulationConfig: &types.RegulationConfig{Enabled: true},
	}
	kbReg2 := &types.KnowledgeBase{
		ID:               "kb-reg-2",
		TenantID:         1,
		Name:             "合规制度库2",
		Type:             types.KnowledgeBaseTypeDocument,
		SpaceType:        types.SpaceTypeDepartmentProject,
		RegulationConfig: &types.RegulationConfig{Enabled: true},
	}
	kbPlain := &types.KnowledgeBase{
		ID:               "kb-plain",
		TenantID:         1,
		Name:             "普通知识库",
		Type:             types.KnowledgeBaseTypeDocument,
		SpaceType:        types.SpaceTypeDepartmentProject,
		RegulationConfig: &types.RegulationConfig{Enabled: false},
	}
	for _, kb := range []*types.KnowledgeBase{kbReg1, kbReg2, kbPlain} {
		require.NoError(t, db.Create(kb).Error)
	}

	eff := types.EffectivenessEffective
	repealed := types.EffectivenessRepealed
	docs := []*types.Knowledge{
		{ID: "doc-reg-1", TenantID: 1, KnowledgeBaseID: kbReg1.ID, Title: "资本管理办法", ParseStatus: types.ParseStatusCompleted, EffectivenessStatus: &eff},
		{ID: "doc-reg-repealed", TenantID: 1, KnowledgeBaseID: kbReg1.ID, Title: "废止资本办法", ParseStatus: types.ParseStatusCompleted, EffectivenessStatus: &repealed},
		{ID: "doc-reg-2", TenantID: 1, KnowledgeBaseID: kbReg2.ID, Title: "流动资金贷款办法", ParseStatus: types.ParseStatusCompleted, EffectivenessStatus: &eff},
		{ID: "doc-plain", TenantID: 1, KnowledgeBaseID: kbPlain.ID, Title: "普通文档", ParseStatus: types.ParseStatusCompleted},
	}
	for _, d := range docs {
		require.NoError(t, db.Create(d).Error)
	}

	require.NoError(t, regRepo.UpsertClauses(context.Background(), "doc-reg-1", []*types.RegulationClause{
		{TenantID: 1, KnowledgeBaseID: kbReg1.ID, ClauseKey: "a1", Label: "第一条", Breadcrumb: "第一章 > 第一条", Ordinal: 1, ContentHash: "h1"},
		{TenantID: 1, KnowledgeBaseID: kbReg1.ID, ClauseKey: "a2", Label: "第二条", Breadcrumb: "第一章 > 第二条", Ordinal: 2, ContentHash: "h2"},
	}))
	require.NoError(t, regRepo.UpsertClauses(context.Background(), "doc-reg-2", []*types.RegulationClause{
		{TenantID: 1, KnowledgeBaseID: kbReg2.ID, ClauseKey: "a1", Label: "第一条", Breadcrumb: "第一章 > 第一条", Ordinal: 1, ContentHash: "h3"},
	}))
	require.NoError(t, chunkRepo.CreateChunks(context.Background(), []*types.Chunk{
		{ID: "c-1", TenantID: 1, KnowledgeBaseID: kbReg1.ID, KnowledgeID: "doc-reg-1", ClauseKey: "a1", Content: "第一条 商业银行核心一级资本充足率不得低于5%。", ChunkIndex: 0, ChunkType: types.ChunkTypeText, IsEnabled: true},
		{ID: "c-2", TenantID: 1, KnowledgeBaseID: kbReg1.ID, KnowledgeID: "doc-reg-1", ClauseKey: "a2", Content: "第二条 储备资本要求为风险加权资产的2.5%。", ChunkIndex: 1, ChunkType: types.ChunkTypeText, IsEnabled: true},
	}))

	// Seed a Golden Dataset item to prove synthesis NEVER duplicates/leaks Golden queries.
	require.NoError(t, trainingRepo.CreateGoldenItem(context.Background(), &types.GoldenItem{
		TenantID:  1,
		Query:     "核心一级资本充足率最低要求是多少？",
		Expected:  types.ClauseRefList{{KnowledgeID: "doc-reg-1", ClauseKey: "a1"}},
		IsTrap:    true,
		CreatedBy: "sysadmin-1",
	}))

	settings := &stubSystemSettingService{values: map[string]string{}}
	queue := &stubTaskEnqueuer{}
	svc := NewTrainingServiceWithOptions(
		trainingRepo,
		regRepo,
		kgRepo,
		chunkRepo,
		kbRepo,
		&stubKBService{kbs: map[string]*types.KnowledgeBase{
			kbReg1.ID:  kbReg1,
			kbReg2.ID:  kbReg2,
			kbPlain.ID: kbPlain,
		}},
		nil, nil, nil, nil, settings, queue,
	)

	// 1. TriggerSynthesize fails when Teacher Model is not configured.
	_, err := svc.TriggerSynthesize(context.Background(), &TriggerSynthesizeRequest{})
	require.Error(t, err)

	// 2. Configure Teacher Model and trigger across ALL Regulation Mode Spaces.
	settings.values[types.SystemSettingKeyTeacherModel] = "teacher-qwen-max"
	trigRes, err := svc.TriggerSynthesize(context.Background(), &TriggerSynthesizeRequest{MaxClauses: 10})
	require.NoError(t, err)
	assert.Equal(t, 3, trigRes.QueuedClauses) // 2 clauses in kbReg1 + 1 in kbReg2; repealed & plain skipped
	require.Len(t, queue.tasks, 2)
	for _, task := range queue.tasks {
		assert.Equal(t, types.TypeRegulationSynthesize, task.Type())
	}

	// 3. Run SynthesizeForClauses with mock Teacher Model.
	queue.tasks = nil
	teacher := &stubTeacherChat{
		fn: func(_ context.Context, _ []chat.Message) (string, error) {
			return `{"queries":[
				"核心一级资本充足率最低要求是多少？",
				"咱们行核心一级资本比例底线是多少个点？",
				"监管对商业银行核心一级资本最低标准怎么规定的？",
				"核心一级资本充足率不能低于多少百分比？"
			]}`, nil
		},
	}

	synRes, err := svc.SynthesizeForClauses(context.Background(), SynthesizeForClausesInput{
		KnowledgeID:  "doc-reg-1",
		ClauseKeys:   []string{"a1"},
		TeacherModel: teacher,
	})
	require.NoError(t, err)
	assert.Equal(t, 1, synRes.ProcessedClauses)
	assert.Equal(t, 1, synRes.SkippedGoldenDuplicates, "exact Golden Dataset query must be filtered out")
	assert.Equal(t, 3, synRes.SamplesCreated)
	assert.Equal(t, 3, synRes.EnqueuedMiningTasks)
	require.Len(t, queue.tasks, 3)

	for i, task := range queue.tasks {
		assert.Equal(t, types.TypeRegulationMineNegatives, task.Type())
		var p types.RegulationMineNegativesPayload
		require.NoError(t, json.Unmarshal(task.Payload(), &p))
		assert.Equal(t, synRes.SampleIDs[i], p.SampleID)
	}

	samples, total, err := trainingRepo.ListTrainingSamples(context.Background(), types.TrainingSampleFilter{
		Origin: types.TrainingSampleOriginSynthetic,
	})
	require.NoError(t, err)
	assert.Equal(t, int64(3), total)
	for _, s := range samples {
		assert.Equal(t, types.TrainingSampleStateActive, s.State)
		require.NotNil(t, s.TeacherModelID)
		assert.Equal(t, "teacher-qwen-max", *s.TeacherModelID)
		assert.NotEqual(t, "核心一级资本充足率最低要求是多少？", s.Query)
	}
}

func TestMineHardNegatives_ThreeLayerFalseNegativeFilter(t *testing.T) {
	db := mivosqlite.OpenInMemoryDB(t)
	trainingRepo := repository.NewTrainingRepository(db)
	regRepo := repository.NewRegulationRepository(db)
	kgRepo := repository.NewKnowledgeRepository(db)
	chunkRepo := repository.NewChunkRepository(db)
	kbRepo := repository.NewKnowledgeBaseRepository(db)

	kb := &types.KnowledgeBase{
		ID:               "kb-mine",
		TenantID:         1,
		Name:             "制度库",
		SpaceType:        types.SpaceTypePublicPlaza,
		RegulationConfig: &types.RegulationConfig{Enabled: true},
	}
	require.NoError(t, db.Create(kb).Error)

	// Supersede chain: doc-v1 <-> doc-v2 <-> doc-v3 (transitive!), plus dismissed doc-unrelated.
	for _, id := range []string{"doc-v1", "doc-v2", "doc-v3", "doc-dismissed", "doc-other"} {
		require.NoError(t, db.Create(&types.Knowledge{
			ID:              id,
			TenantID:        1,
			KnowledgeBaseID: kb.ID,
			Title:           id,
			ParseStatus:     types.ParseStatusCompleted,
		}).Error)
	}
	require.NoError(t, regRepo.UpsertSupersedeCandidate(context.Background(), &types.SupersedeCandidate{
		TenantID: 1, KnowledgeBaseID: kb.ID, NewKnowledgeID: "doc-v2", OldKnowledgeID: "doc-v1",
		Kind: types.SupersedeKindNewVersion, State: types.SupersedeStateMarkedRepealed,
	}))
	require.NoError(t, regRepo.UpsertSupersedeCandidate(context.Background(), &types.SupersedeCandidate{
		TenantID: 1, KnowledgeBaseID: kb.ID, NewKnowledgeID: "doc-v3", OldKnowledgeID: "doc-v2",
		Kind: types.SupersedeKindNewVersion, State: types.SupersedeStatePending,
	}))
	require.NoError(t, regRepo.UpsertSupersedeCandidate(context.Background(), &types.SupersedeCandidate{
		TenantID: 1, KnowledgeBaseID: kb.ID, NewKnowledgeID: "doc-v3", OldKnowledgeID: "doc-dismissed",
		Kind: types.SupersedeKindNewVersion, State: types.SupersedeStateDismissed,
	}))

	sample := &types.TrainingSample{
		TenantID:            1,
		Query:               "风险参与是否需要计入表外信用风险加权资产？",
		PositiveKnowledgeID: "doc-v3",
		PositiveClauseKey:   "a5",
		PositiveText:        "[POS] 第五条 风险参与业务应计入表外信用风险加权资产。",
		Origin:              types.TrainingSampleOriginSynthetic,
		State:               types.TrainingSampleStateActive,
	}
	require.NoError(t, trainingRepo.CreateTrainingSample(context.Background(), sample))

	retriever := &stubCandidateRetriever{
		candidates: []CandidatePassage{
			// Dropped by Layer 1: exact same (knowledge_id, clause_key)
			{KnowledgeID: "doc-v3", ClauseKey: "a5", Text: "[POS] 第五条 风险参与业务应计入表外信用风险加权资产。", Score: 0.99},
			// Dropped by Layer 1: direct supersede linked doc (doc-v2)
			{KnowledgeID: "doc-v2", ClauseKey: "a5", Text: "[OLD-V2] 第五条 旧版风险参与表述。", Score: 0.96},
			// Dropped by Layer 1: transitive supersede linked doc (doc-v1 -> doc-v2 -> doc-v3)
			{KnowledgeID: "doc-v1", ClauseKey: "a5", Text: "[OLD-V1] 第五条 早期风险参与表述。", Score: 0.94},
			// Dropped by Layer 2: reranker score 0.87 >= pos(0.90) * 0.95 (0.855)
			{KnowledgeID: "doc-other", ClauseKey: "a10", Text: "[HIGH-L2] 第十条 几乎同义的风险参与表外计提。", Score: 0.91},
			// Dropped by Layer 3: Labeling Model judges can_answer=true
			{KnowledgeID: "doc-other", ClauseKey: "a11", Text: "[L3-ANSWERABLE] 第十一条 表外信用风险计提通用规则。", Score: 0.88},
			// Kept #1 (hardest verified negative): sibling clause in same doc (allowed!)
			{KnowledgeID: "doc-v3", ClauseKey: "a6", Text: "[NEG-1] 第六条 风险参与合同签署流程与审批权限。", Score: 0.84},
			// Kept #2: dismissed supersede peer (dismissed is NOT in supersede chain)
			{KnowledgeID: "doc-dismissed", ClauseKey: "a2", Text: "[NEG-2] 第二条 信贷资产转让应当遵循真实性原则。", Score: 0.80},
			// Kept #3: another hard negative
			{KnowledgeID: "doc-other", ClauseKey: "a12", Text: "[NEG-3] 第十二条 同业拆借期限不得超过一年。", Score: 0.75},
			// Truncated by max-3 cap
			{KnowledgeID: "doc-other", ClauseKey: "a13", Text: "[NEG-4] 第十三条 流动性覆盖率最低监管标准。", Score: 0.70},
		},
	}

	reranker := &stubRerankerClient{
		activeVer: "base",
		scoreBySlot: map[string]map[string]float64{
			"active": {
				"[POS]":           0.90,
				"[HIGH-L2]":       0.87, // >= 0.90 * 0.95 = 0.855 -> excluded by Layer 2
				"[L3-ANSWERABLE]": 0.82, // < 0.855 -> passes Layer 2, caught by Layer 3
				"[NEG-1]":         0.78,
				"[NEG-2]":         0.72,
				"[NEG-3]":         0.65,
				"[NEG-4]":         0.55,
			},
		},
	}

	labelingModel := &stubTeacherChat{
		fn: func(_ context.Context, messages []chat.Message) (string, error) {
			userMsg := messages[len(messages)-1].Content
			if strings.Contains(userMsg, "[L3-ANSWERABLE]") {
				return `{"can_answer": true, "reason": "directly answers the question"}`, nil
			}
			return `{"can_answer": false, "reason": "different regulatory topic"}`, nil
		},
	}

	svc := NewTrainingServiceWithOptions(
		trainingRepo, regRepo, kgRepo, chunkRepo, kbRepo,
		&stubKBService{kbs: map[string]*types.KnowledgeBase{kb.ID: kb}},
		nil, nil, nil, nil, nil, nil,
		WithCandidateRetriever(retriever),
		WithRerankerClient(reranker),
	)

	res, err := svc.MineHardNegatives(context.Background(), MineHardNegativesInput{
		SampleID:      sample.ID,
		TopK:          10,
		LabelingModel: labelingModel,
	})
	require.NoError(t, err)
	assert.Equal(t, 9, res.RetrievedCount)
	assert.Equal(t, 6, res.AfterLayer1Count) // 9 - 3 (exact + v2 + v1)
	assert.Equal(t, 5, res.AfterLayer2Count) // 6 - 1 ([HIGH-L2])
	assert.Equal(t, 3, res.AfterLayer3Count) // [L3-ANSWERABLE] dropped, capped at 3 ([NEG-1], [NEG-2], [NEG-3])
	require.Len(t, res.SavedNegatives, 3)

	assert.Equal(t, "a6", res.SavedNegatives[0].ClauseKey)
	assert.Equal(t, "mined", res.SavedNegatives[0].Origin)
	assert.Equal(t, "doc-dismissed", res.SavedNegatives[1].KnowledgeID)
	assert.Equal(t, "a12", res.SavedNegatives[2].ClauseKey)

	reloaded, err := trainingRepo.GetTrainingSample(context.Background(), sample.ID)
	require.NoError(t, err)
	require.Len(t, reloaded.Negatives, 3)
}
