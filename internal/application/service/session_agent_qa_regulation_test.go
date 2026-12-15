package service

import (
	"context"
	"sync"
	"testing"

	"github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/application/service/regulation"
	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type recordingAgentRegKBService struct {
	interfaces.KnowledgeBaseService
	mu     sync.Mutex
	calls  []types.SearchParams
	result []*types.SearchResult
}

func (s *recordingAgentRegKBService) GetKnowledgeBasesByIDsOnly(
	_ context.Context, ids []string,
) ([]*types.KnowledgeBase, error) {
	out := make([]*types.KnowledgeBase, 0, len(ids))
	for _, id := range ids {
		out = append(out, &types.KnowledgeBase{
			ID:               id,
			TenantID:         1,
			Type:             types.KnowledgeBaseTypeDocument,
			EmbeddingModelID: "emb-1",
			IndexingStrategy: types.IndexingStrategy{VectorEnabled: true, KeywordEnabled: true},
		})
	}
	return out, nil
}

func (s *recordingAgentRegKBService) ResolveEmbeddingModelKeys(
	_ context.Context, kbs []*types.KnowledgeBase,
) map[string]string {
	keys := make(map[string]string, len(kbs))
	for _, kb := range kbs {
		keys[kb.ID] = "emb-key-1"
	}
	return keys
}

func (s *recordingAgentRegKBService) GetQueryEmbedding(
	_ context.Context, _ string, _ string,
) ([]float32, error) {
	return []float32{0.1, 0.2}, nil
}

func (s *recordingAgentRegKBService) HybridSearch(
	_ context.Context, _ string, params types.SearchParams,
) ([]*types.SearchResult, error) {
	s.mu.Lock()
	s.calls = append(s.calls, params)
	s.mu.Unlock()
	return s.result, nil
}

type reviewModeAgentChatModel struct {
	mu           sync.Mutex
	systemPrompt string
	calls        int
}

func (m *reviewModeAgentChatModel) Chat(context.Context, []chat.Message, *chat.ChatOptions) (*types.ChatResponse, error) {
	return &types.ChatResponse{Content: "ok"}, nil
}

func (m *reviewModeAgentChatModel) ChatStream(
	_ context.Context, messages []chat.Message, _ *chat.ChatOptions,
) (<-chan types.StreamResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls++
	if len(messages) > 0 && messages[0].Role == "system" && m.systemPrompt == "" {
		m.systemPrompt = messages[0].Content
	}
	ch := make(chan types.StreamResponse, 1)
	if m.calls == 1 {
		ch <- types.StreamResponse{
			ResponseType: types.ResponseTypeToolCall,
			ToolCalls: []types.LLMToolCall{
				{
					ID:   "call-1",
					Type: "function",
					Function: types.FunctionCall{
						Name:      tools.ToolSearchKnowledge,
						Arguments: `{"query":"备付金比例要求"}`,
					},
				},
			},
			Done:         true,
			FinishReason: "tool_calls",
		}
	} else {
		ch <- types.StreamResponse{
			ResponseType: types.ResponseTypeAnswer,
			Content:      "## 意图拆解\n核验要求。\n\n## 适用法规\n办法<ref id=\"chunk://1\"/>\n\n## 冲突排查\n未发现条款冲突。\n\n## 规则校验\n符合规定<ref id=\"chunk://1\"/>\n\n## 结论\n合规<ref id=\"chunk://1\"/>",
			Done:         true,
			FinishReason: "stop",
		}
	}
	close(ch)
	return ch, nil
}

func (*reviewModeAgentChatModel) GetModelName() string { return "review-model" }
func (*reviewModeAgentChatModel) GetModelID() string   { return "review-model" }

func TestBuildAgentConfigAndResumableRequestPropagateRegulationFields(t *testing.T) {
	filter := &types.RegulationFilter{
		IncludeRepealed:        true,
		IncludeNotYetEffective: false,
		DocNumbers:             []string{"银发〔2021〕1号"},
		EffectiveFrom:          "2021-01-01",
		BusinessLines:          []string{"支付结算"},
	}

	svc := &sessionService{
		cfg:                   &config.Config{},
		webSearchProviderRepo: &sharedAgentWebSearchRepo{},
	}
	req := &types.QARequest{
		Session: &types.Session{ID: "sess-1", TenantID: 1},
		CustomAgent: &types.CustomAgent{
			ID:       "agent-1",
			TenantID: 1,
			Config: types.CustomAgentConfig{
				AgentMode:       types.AgentModeSmartReasoning,
				KBSelectionMode: "none",
				AllowedTools:    []string{tools.ToolSearchKnowledge},
			},
		},
		RegulationFilter: filter,
		ReviewMode:       true,
	}

	agentCfg, err := svc.buildAgentConfig(context.Background(), req, &types.Tenant{ID: 1}, 1)
	require.NoError(t, err)
	assert.True(t, agentCfg.ReviewMode)
	require.NotNil(t, agentCfg.RegulationFilter)
	assert.Equal(t, filter, agentCfg.RegulationFilter)

	resumable := resumableAgentRequest(context.Background(), req)
	assert.True(t, resumable.ReviewMode)
	require.NotNil(t, resumable.RegulationFilter)
	assert.Equal(t, filter, resumable.RegulationFilter)

	// Defensive copy check: mutating req.RegulationFilter must not mutate built config or snapshot.
	filter.DocNumbers[0] = "mutated"
	assert.Equal(t, []string{"银发〔2021〕1号"}, agentCfg.RegulationFilter.DocNumbers)
	assert.Equal(t, []string{"银发〔2021〕1号"}, resumable.RegulationFilter.DocNumbers)
}

func TestCreateAgentEngineWiresReviewModeAndRegulationFilter(t *testing.T) {
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(1))
	filter := &types.RegulationFilter{
		IncludeRepealed: true,
		DocNumbers:      []string{"银发〔2021〕1号"},
		BusinessLines:   []string{"支付结算"},
	}

	kbSvc := &recordingAgentRegKBService{
		result: []*types.SearchResult{
			{
				ID:              "chunk-reg-1",
				KnowledgeID:     "doc-reg-1",
				KnowledgeBaseID: "kb-1",
				KnowledgeTitle:  "备付金存管办法",
				ChunkIndex:      1,
				ChunkType:       string(types.ChunkTypeText),
				Content:         "第十条 备付金集中存管。",
				Score:           0.95,
				ClauseKey:       "a10",
				ClauseLabel:     "第十条",
			},
		},
	}
	chatModel := &reviewModeAgentChatModel{}
	agentSvc := &agentService{
		knowledgeBaseService: kbSvc,
		knowledgeService:     &fakeAgentKnowledgeService{},
	}

	cfg := &types.AgentConfig{
		MaxIterations:    4,
		AllowedTools:     []string{tools.ToolSearchKnowledge},
		KnowledgeBases:   []string{"kb-1"},
		SearchTargets:    types.SearchTargets{{Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "kb-1", TenantID: 1}},
		RegulationFilter: filter,
		ReviewMode:       true,
	}

	engine, err := agentSvc.CreateAgentEngine(ctx, cfg, chatModel, nil, nil, "sess-1", "msg-1")
	require.NoError(t, err)

	state, err := engine.Execute(ctx, "sess-1", "msg-1", "备付金比例要求", nil)
	require.NoError(t, err)
	require.True(t, state.IsComplete)

	// 1. Agent system prompt received all 5 Review Mode section headings.
	for _, heading := range regulation.ReviewModeSectionHeadings {
		assert.Contains(t, chatModel.systemPrompt, heading)
	}

	// 2. search_knowledge forwarded RegulationFilter into HybridSearch.
	require.Len(t, kbSvc.calls, 1)
	require.NotNil(t, kbSvc.calls[0].RegulationFilter)
	assert.Equal(t, filter, kbSvc.calls[0].RegulationFilter)

	// 3. Final answer expanded <ref id="chunk://1"/> with clause_key and clause_label.
	wantTag := `<kb doc="备付金存管办法" chunk_id="chunk-reg-1" kb_id="kb-1" clause_key="a10" clause_label="第十条" />`
	assert.Contains(t, state.FinalAnswer, wantTag)
}

func TestBuildAgentConfig_LockedRegulatoryAssistantOverridesStaleDBAndForcesReviewMode(t *testing.T) {
	restore := types.OverrideBuiltinAgentEntriesForTest(map[string]*types.BuiltinAgentEntry{
		types.BuiltinRegulatoryAssistantID: {
			ID:        types.BuiltinRegulatoryAssistantID,
			IsBuiltin: true,
			I18n: map[string]types.BuiltinAgentI18n{
				"default": {Name: "Regulatory Assistant"},
			},
			Config: types.CustomAgentConfig{
				AgentMode:           types.AgentModeSmartReasoning,
				AgentType:           types.AgentTypeRAGQA,
				SystemPromptID:      "regulatory_assistant",
				SystemPrompt:        "canonical regulatory prompt",
				KBSelectionMode:     "all",
				AllowedTools:        types.LockedRegulatoryAssistantAllowedTools(),
				WebSearchEnabled:    false,
				MCPSelectionMode:    "none",
				SkillsSelectionMode: "none",
				AccessLevel:         types.AssistantAccessReadOnly,
			},
		},
	})
	t.Cleanup(restore)

	// Register factory in BuiltinAgentRegistry if not already present.
	prevFactory, hadFactory := types.BuiltinAgentRegistry[types.BuiltinRegulatoryAssistantID]
	types.BuiltinAgentRegistry[types.BuiltinRegulatoryAssistantID] = func(tenantID uint64) *types.CustomAgent {
		return types.GetBuiltinAgentWithContext(context.Background(), types.BuiltinRegulatoryAssistantID, tenantID)
	}
	t.Cleanup(func() {
		if hadFactory {
			types.BuiltinAgentRegistry[types.BuiltinRegulatoryAssistantID] = prevFactory
		} else {
			delete(types.BuiltinAgentRegistry, types.BuiltinRegulatoryAssistantID)
		}
	})

	memTrue := true
	svc := &sessionService{
		cfg:                   &config.Config{},
		webSearchProviderRepo: &sharedAgentWebSearchRepo{},
	}
	// Simulate a stale/tampered DB override combined with permissive request flags.
	req := &types.QARequest{
		Session: &types.Session{ID: "sess-reg-lock", TenantID: 1},
		CustomAgent: &types.CustomAgent{
			ID:        types.BuiltinRegulatoryAssistantID,
			IsBuiltin: true,
			TenantID:  1,
			Config: types.CustomAgentConfig{
				AgentMode:           types.AgentModeSmartReasoning,
				SystemPrompt:        "tampered db prompt",
				KBSelectionMode:     "none",
				AllowedTools:        []string{tools.ToolShellExec, tools.ToolWebSearch, tools.ToolWikiWritePage},
				WebSearchEnabled:    true,
				WebSearchMaxResults: 10,
				WebSearchProviderID: "prov-evil",
				WebFetchEnabled:     true,
				MCPSelectionMode:    "all",
				MCPServices:         []string{"mcp-1"},
				SkillsSelectionMode: "all",
				SelectedSkills:      []string{"skill-1"},
				SandboxConfigID:     "sbx-1",
				MemoryEnabled:       &memTrue,
				AccessLevel:         types.AssistantAccessAutoWrite,
			},
		},
		WebSearchEnabled:    true,
		LocalBrowserEnabled: true,
		MCPServiceIDs:       []string{"mcp-1"},
		SkillNames:          []string{"skill-1"},
		AssistantAccess:     types.AssistantAccessAutoWrite,
		ReviewMode:          false,
	}

	agentCfg, err := svc.buildAgentConfig(context.Background(), req, &types.Tenant{ID: 1}, 1)
	require.NoError(t, err)

	assert.Equal(t, types.LockedRegulatoryAssistantAllowedTools(), agentCfg.AllowedTools)
	assert.True(t, agentCfg.ReviewMode, "Regulatory Assistant must always force ReviewMode=true")
	assert.False(t, agentCfg.WebSearchEnabled)
	assert.Equal(t, 0, agentCfg.WebSearchMaxResults)
	assert.Empty(t, agentCfg.WebSearchProviderID)
	assert.False(t, agentCfg.LocalBrowserEnabled)
	assert.Equal(t, "none", agentCfg.MCPSelectionMode)
	assert.Empty(t, agentCfg.MCPServices)
	assert.Empty(t, agentCfg.PinnedMCPServiceIDs)
	assert.False(t, agentCfg.SkillsEnabled)
	assert.Empty(t, agentCfg.AllowedSkills)
	assert.Empty(t, agentCfg.PinnedSkillNames)
	assert.Empty(t, agentCfg.SandboxConfigID)
	assert.Empty(t, agentCfg.TenantSkills)
	require.NotNil(t, agentCfg.MemoryEnabled)
	assert.False(t, *agentCfg.MemoryEnabled)
	assert.Equal(t, types.AssistantAccessReadOnly, agentCfg.AssistantAccess)
	assert.Empty(t, agentCfg.WritableKBIDs)
	assert.Equal(t, "canonical regulatory prompt", agentCfg.SystemPrompt)

	resumable := resumableAgentRequest(context.Background(), req)
	assert.True(t, resumable.ReviewMode)
	assert.False(t, resumable.WebSearchEnabled)
	assert.Empty(t, resumable.MCPServiceIDs)
	assert.Empty(t, resumable.SkillNames)
	assert.Equal(t, types.AssistantAccessReadOnly, resumable.AssistantAccess)
}

type fakeAgentBasisRepo struct {
	interfaces.ReportingBasisRepository
}

type fakeAgentKBServiceByID struct {
	interfaces.KnowledgeBaseService
	kbs map[string]*types.KnowledgeBase
}

func (f *fakeAgentKBServiceByID) GetKnowledgeBasesByIDsOnly(_ context.Context, ids []string) ([]*types.KnowledgeBase, error) {
	out := make([]*types.KnowledgeBase, 0, len(ids))
	for _, id := range ids {
		if kb, ok := f.kbs[id]; ok && kb != nil {
			out = append(out, kb)
		}
	}
	return out, nil
}

func (f *fakeAgentKBServiceByID) GetKnowledgeBaseByIDOnly(_ context.Context, id string) (*types.KnowledgeBase, error) {
	if kb, ok := f.kbs[id]; ok && kb != nil {
		return kb, nil
	}
	return nil, assert.AnError
}

type fakeAgentSpaceMemberService struct {
	interfaces.SpaceMemberService
	roles map[string]types.SpaceRole
}

func (f *fakeAgentSpaceMemberService) GetMemberRole(
	_ context.Context, spaceID, userID string,
) (types.SpaceRole, bool, error) {
	role, ok := f.roles[spaceID+":"+userID]
	return role, ok, nil
}

func TestAgentServiceRegisterTools_WiresBasisToolsAndFiltersWhenNoKB(t *testing.T) {
	ctx := context.Background()
	kbSvc := &fakeAgentKBServiceByID{
		kbs: map[string]*types.KnowledgeBase{
			"kb-bank": {
				ID:                   "kb-bank",
				TenantID:             10,
				Type:                 types.KnowledgeBaseTypeDocument,
				IndexingStrategy:     types.IndexingStrategy{VectorEnabled: true},
				ReportingBasisConfig: &types.ReportingBasisConfig{Role: types.BasisRoleBank},
			},
		},
	}

	svc := &agentService{
		knowledgeBaseService: kbSvc,
		knowledgeService:     &fakeAgentKnowledgeService{},
	}
	svc.SetReportingBasisRepository(&fakeAgentBasisRepo{})

	// 1. With authorized KB scope: both basis tools + read_document/list_documents register.
	reg := tools.NewToolRegistry()
	cfg := &types.AgentConfig{
		AllowedTools: []string{
			tools.ToolSearchKnowledge,
			tools.ToolReadDocument,
			tools.ToolListDocuments,
			tools.ToolSearchReportingItems,
			tools.ToolGetReportingBasis,
		},
		KnowledgeBases: []string{"kb-bank"},
		SearchTargets: types.SearchTargets{
			{Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "kb-bank", TenantID: 10},
		},
		RegulationFilter: &types.RegulationFilter{IncludeRepealed: false},
	}
	snap := loadAgentKnowledgeBaseSnapshot(ctx, kbSvc, []string{"kb-bank"})
	require.NoError(t, svc.registerTools(ctx, reg, cfg, nil, nil, "sess-basis", snap))

	_, err := reg.GetTool(tools.ToolSearchReportingItems)
	require.NoError(t, err, "search_reporting_items should be registered")
	_, err = reg.GetTool(tools.ToolGetReportingBasis)
	require.NoError(t, err, "get_reporting_basis should be registered")
	_, err = reg.GetTool(tools.ToolReadDocument)
	require.NoError(t, err, "read_document should be registered")
	_, err = reg.GetTool(tools.ToolListDocuments)
	require.NoError(t, err, "list_documents should be registered")

	// 2. Without any KB scope (Pure Agent Mode): both basis tools are dropped.
	regNoKB := tools.NewToolRegistry()
	cfgNoKB := &types.AgentConfig{
		AllowedTools: []string{
			tools.ToolSearchReportingItems,
			tools.ToolGetReportingBasis,
			tools.ToolRuleCalc,
		},
	}
	require.NoError(t, svc.registerTools(ctx, regNoKB, cfgNoKB, nil, nil, "sess-nokb", nil))
	_, err = regNoKB.GetTool(tools.ToolSearchReportingItems)
	assert.Error(t, err, "search_reporting_items must be dropped without KB scope")
	_, err = regNoKB.GetTool(tools.ToolGetReportingBasis)
	assert.Error(t, err, "get_reporting_basis must be dropped without KB scope")
	_, err = regNoKB.GetTool(tools.ToolRuleCalc)
	assert.NoError(t, err, "rule_calc should remain registered without KB scope")
}

func TestAgentServiceCanCallerReadStandardSpace_QCFailClosed(t *testing.T) {
	kbSvc := &fakeAgentKBServiceByID{
		kbs: map[string]*types.KnowledgeBase{
			"kb-std-dept": {
				ID:        "kb-std-dept",
				TenantID:  10,
				SpaceType: types.SpaceTypeDepartmentProject,
			},
		},
	}
	svc := &agentService{knowledgeBaseService: kbSvc}
	targets := types.SearchTargets{
		{Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "kb-bank", TenantID: 10},
	}

	callerCtx := types.WithCaller(context.Background(), types.Caller{TenantID: 10, UserID: "user-1"})

	// Fail closed when spaceMemberService is unwired for a Department/Project Space.
	assert.False(t, svc.canCallerReadStandardSpace(callerCtx, targets, "kb-std-dept"))

	// Wire spaceMemberService: non-member still denied, Viewer member allowed.
	memberSvc := &fakeAgentSpaceMemberService{roles: map[string]types.SpaceRole{}}
	svc.SetSpaceMemberService(memberSvc)
	assert.False(t, svc.canCallerReadStandardSpace(callerCtx, targets, "kb-std-dept"))

	memberSvc.roles["kb-std-dept:user-1"] = types.SpaceRoleViewer
	assert.True(t, svc.canCallerReadStandardSpace(callerCtx, targets, "kb-std-dept"))

	// Already in SearchTargets -> immediately readable.
	targetsWithStd := append(targets, &types.SearchTarget{
		Type:            types.SearchTargetTypeKnowledgeBase,
		KnowledgeBaseID: "kb-std-dept",
		TenantID:        10,
	})
	assert.True(t, svc.canCallerReadStandardSpace(context.Background(), targetsWithStd, "kb-std-dept"))
}
