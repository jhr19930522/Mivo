package service

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stubTenantRepoForDefaults struct {
	interfaces.TenantRepository
	created *types.Tenant
}

func (r *stubTenantRepoForDefaults) CreateTenant(_ context.Context, tenant *types.Tenant) error {
	tenant.ID = 20001
	r.created = tenant
	return nil
}

type stubModelRepoForDefaults struct {
	interfaces.ModelRepository
	models []*types.Model
}

func (r *stubModelRepoForDefaults) List(
	_ context.Context, _ uint64, _ types.ModelType, _ types.ModelSource,
) ([]*types.Model, error) {
	return r.models, nil
}

type stubAgentRepoForDefaults struct {
	interfaces.CustomAgentRepository
	agents []*types.CustomAgent
}

func (r *stubAgentRepoForDefaults) ListAgentsByTenantID(_ context.Context, _ uint64) ([]*types.CustomAgent, error) {
	return r.agents, nil
}

func (r *stubAgentRepoForDefaults) GetAgentByID(_ context.Context, id string, _ uint64) (*types.CustomAgent, error) {
	for _, a := range r.agents {
		if a != nil && a.ID == id {
			cp := *a
			return &cp, nil
		}
	}
	return nil, repository.ErrCustomAgentNotFound
}

type stubModelSvcForDefaults struct {
	interfaces.ModelService
	models []*types.Model
}

func (s *stubModelSvcForDefaults) ListModels(_ context.Context) ([]*types.Model, error) {
	return s.models, nil
}

func (s *stubModelSvcForDefaults) GetModelByID(_ context.Context, id string) (*types.Model, error) {
	for _, m := range s.models {
		if m != nil && m.ID == id {
			return m, nil
		}
	}
	return nil, nil
}

func TestCreateTenantSeedsBuiltinEmbeddingAndRerankDefaultsOnly(t *testing.T) {
	tenantRepo := &stubTenantRepoForDefaults{}
	modelRepo := &stubModelRepoForDefaults{
		models: []*types.Model{
			{ID: "opencode-go-qwen4-max", Type: types.ModelTypeKnowledgeQA, Status: types.ModelStatusActive, IsBuiltin: true, IsDefault: true},
			{ID: "non-builtin-emb", Type: types.ModelTypeEmbedding, Status: types.ModelStatusActive, IsBuiltin: false, IsDefault: true},
			{ID: "mivo-bge-m3-1024", Type: types.ModelTypeEmbedding, Status: types.ModelStatusActive, IsBuiltin: true, IsDefault: true},
			{ID: "mivo-bge-reranker-v2-m3", Type: types.ModelTypeRerank, Status: types.ModelStatusActive, IsBuiltin: true, IsDefault: true},
		},
	}

	svc := NewTenantService(tenantRepo, nil, nil, WithTenantModelRepository(modelRepo))
	created, err := svc.CreateTenant(context.Background(), &types.Tenant{Name: "new-user's Workspace"})
	require.NoError(t, err)
	require.NotNil(t, created.DefaultSettings)
	assert.Empty(t, created.DefaultSettings.ChatModelID, "chat model stays empty for composer dropdown selection")
	assert.Equal(t, "mivo-bge-m3-1024", created.DefaultSettings.EmbeddingModelID)
	assert.Equal(t, "mivo-bge-reranker-v2-m3", created.DefaultSettings.RerankModelID)

	// Explicit caller choice must be preserved while filling missing slots.
	customTenant, err := svc.CreateTenant(context.Background(), &types.Tenant{
		Name: "custom's Workspace",
		DefaultSettings: &types.DefaultSettings{
			EmbeddingModelID: "custom-emb",
		},
	})
	require.NoError(t, err)
	require.NotNil(t, customTenant.DefaultSettings)
	assert.Equal(t, "custom-emb", customTenant.DefaultSettings.EmbeddingModelID)
	assert.Equal(t, "mivo-bge-reranker-v2-m3", customTenant.DefaultSettings.RerankModelID)
	assert.Empty(t, customTenant.DefaultSettings.ChatModelID)
}

func TestCustomAgentServiceFillsBuiltinRerankDefaultPreservingDropdownChatModel(t *testing.T) {
	restore := types.OverrideBuiltinAgentEntriesForTest(map[string]*types.BuiltinAgentEntry{
		types.BuiltinQuickAnswerID: {
			ID:        types.BuiltinQuickAnswerID,
			IsBuiltin: true,
			Config:    types.CustomAgentConfig{AgentMode: types.AgentModeQuickAnswer, KBSelectionMode: "all"},
		},
		types.BuiltinSmartReasoningID: {
			ID:        types.BuiltinSmartReasoningID,
			IsBuiltin: true,
			Config:    types.CustomAgentConfig{AgentMode: types.AgentModeSmartReasoning, KBSelectionMode: "all", AllowedTools: []string{"search_knowledge"}},
		},
		types.BuiltinWikiResearcherID: {
			ID:        types.BuiltinWikiResearcherID,
			IsBuiltin: true,
			Config:    types.CustomAgentConfig{AgentMode: types.AgentModeSmartReasoning, KBSelectionMode: "all"},
		},
		types.BuiltinDataAnalystID: {
			ID:        types.BuiltinDataAnalystID,
			IsBuiltin: true,
			Config:    types.CustomAgentConfig{AgentMode: types.AgentModeSmartReasoning, KBSelectionMode: "all"},
		},
		types.BuiltinSkillInstallerID: {
			ID:        types.BuiltinSkillInstallerID,
			IsBuiltin: true,
			Config:    types.CustomAgentConfig{AgentMode: types.AgentModeSmartReasoning, KBSelectionMode: "none"},
		},
	})
	defer restore()

	agentRepo := &stubAgentRepoForDefaults{
		agents: []*types.CustomAgent{
			{
				ID:        "custom-1",
				Name:      "Custom Agent",
				IsBuiltin: false,
				Config:    types.CustomAgentConfig{AgentMode: types.AgentModeSmartReasoning, KBSelectionMode: "all"},
			},
		},
	}
	modelSvc := &stubModelSvcForDefaults{
		models: []*types.Model{
			{ID: "opencode-go-qwen4-max", Type: types.ModelTypeKnowledgeQA, Status: types.ModelStatusActive, IsBuiltin: true},
			{ID: "mivo-bge-reranker-v2-m3", Type: types.ModelTypeRerank, Status: types.ModelStatusActive, IsBuiltin: true, IsDefault: true},
		},
	}
	svc := NewCustomAgentService(agentRepo, nil, nil, nil, nil, nil, nil, nil, WithCustomAgentModelService(modelSvc))
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(10001))

	agents, err := svc.ListAgents(ctx)
	require.NoError(t, err)

	byID := make(map[string]*types.CustomAgent, len(agents))
	for _, a := range agents {
		byID[a.ID] = a
	}
	for _, id := range []string{
		types.BuiltinQuickAnswerID,
		types.BuiltinSmartReasoningID,
		types.BuiltinWikiResearcherID,
		types.BuiltinDataAnalystID,
	} {
		require.Contains(t, byID, id)
		assert.Equal(t, "mivo-bge-reranker-v2-m3", byID[id].Config.RerankModelID, id)
		assert.Empty(t, byID[id].Config.ModelID, "built-in chat model stays empty for dropdown: %s", id)
	}
	require.Contains(t, byID, "custom-1")
	assert.Empty(t, byID["custom-1"].Config.RerankModelID, "custom agent is not auto-populated")

	installer, err := svc.GetAgentByID(ctx, types.BuiltinSkillInstallerID)
	require.NoError(t, err)
	assert.Empty(t, installer.Config.RerankModelID, "kb_selection_mode=none stays empty")

	smart, err := svc.GetAgentByID(ctx, types.BuiltinSmartReasoningID)
	require.NoError(t, err)
	assert.Equal(t, "mivo-bge-reranker-v2-m3", smart.Config.RerankModelID)
	assert.Empty(t, smart.Config.ModelID)
}

func TestResolveChatModelIDAllowsDropdownOverrideForUnpinnedBuiltinAgent(t *testing.T) {
	svc := &sessionService{
		modelService: &stubModelSvcForDefaults{
			models: []*types.Model{
				{ID: "opencode-go-qwen4-max", Type: types.ModelTypeKnowledgeQA, Status: types.ModelStatusActive},
				{ID: "opencode-go-kimi-k3-1-pro", Type: types.ModelTypeKnowledgeQA, Status: types.ModelStatusActive},
			},
		},
	}
	req := &types.QARequest{
		Session: &types.Session{},
		CustomAgent: &types.CustomAgent{
			ID:        types.BuiltinSmartReasoningID,
			IsBuiltin: true,
		},
		SummaryModelID: "opencode-go-kimi-k3-1-pro",
	}

	modelID, _, err := svc.resolveChatModelID(context.Background(), req, nil, nil)
	require.NoError(t, err)
	assert.Equal(t, "opencode-go-kimi-k3-1-pro", modelID)
}
