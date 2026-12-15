package service

import (
	"context"
	"errors"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

type captureAgentRepo struct {
	interfaces.CustomAgentRepository
	saved    *types.CustomAgent
	existing *types.CustomAgent
}

func (r *captureAgentRepo) CreateAgent(_ context.Context, agent *types.CustomAgent) error {
	r.saved = agent
	return nil
}

func (r *captureAgentRepo) UpdateAgent(_ context.Context, agent *types.CustomAgent) error {
	r.saved = agent
	return nil
}

func (r *captureAgentRepo) GetAgentByID(_ context.Context, _ string, _ uint64) (*types.CustomAgent, error) {
	if r.existing != nil {
		cp := *r.existing
		return &cp, nil
	}
	return nil, repository.ErrCustomAgentNotFound
}

func TestCreateAgentDefaultsOmittedModeToSmartReasoning(t *testing.T) {
	repo := &captureAgentRepo{}
	svc := &customAgentService{repo: repo}
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(1))

	created, err := svc.CreateAgent(ctx, &types.CustomAgent{Name: "天气查询助手"})
	if err != nil {
		t.Fatal(err)
	}
	if created.Config.AgentMode != types.AgentModeSmartReasoning {
		t.Fatalf("agent_mode = %q, want smart-reasoning", created.Config.AgentMode)
	}
	if !created.Config.MultiTurnEnabled {
		t.Fatal("smart-reasoning agent should keep earlier turns")
	}
	if created.Config.MaxIterations != types.UnlimitedMaxIterations {
		t.Fatalf("new agent max_iterations = %d, want unlimited", created.Config.MaxIterations)
	}
	if got := types.AgentRoundMaxCompletionTokens(created.Config.MaxCompletionTokens); got != 24576 {
		t.Fatalf("new agent completion budget = %d, want 24576", got)
	}
}

func TestCreateAgentKeepsExplicitQuickAnswer(t *testing.T) {
	repo := &captureAgentRepo{}
	svc := &customAgentService{repo: repo}
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(1))

	created, err := svc.CreateAgent(ctx, &types.CustomAgent{
		Name:   "知识库问答",
		Config: types.CustomAgentConfig{AgentMode: types.AgentModeQuickAnswer},
	})
	if err != nil {
		t.Fatal(err)
	}
	if created.Config.AgentMode != types.AgentModeQuickAnswer {
		t.Fatalf("agent_mode = %q, want quick-answer", created.Config.AgentMode)
	}
}

func TestCustomAgentService_RegulatoryAssistantLockAndReadRepair(t *testing.T) {
	memOff := false
	restore := types.OverrideBuiltinAgentEntriesForTest(map[string]*types.BuiltinAgentEntry{
		types.BuiltinRegulatoryAssistantID: {
			ID:        types.BuiltinRegulatoryAssistantID,
			IsBuiltin: true,
			I18n: map[string]types.BuiltinAgentI18n{
				"default": {Name: "Regulatory Assistant"},
				"zh-CN":   {Name: "监管助手"},
			},
			Config: types.CustomAgentConfig{
				AgentMode:           types.AgentModeSmartReasoning,
				AgentType:           types.AgentTypeRAGQA,
				SystemPromptID:      "regulatory_assistant",
				KBSelectionMode:     "all",
				AllowedTools:        types.LockedRegulatoryAssistantAllowedTools(),
				WebSearchEnabled:    false,
				MCPSelectionMode:    "none",
				SkillsSelectionMode: "none",
				MemoryEnabled:       &memOff,
				AccessLevel:         types.AssistantAccessReadOnly,
			},
		},
	})
	t.Cleanup(restore)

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

	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(1))

	t.Run("UpdateAgent rejects enabling web_search or modifying tools", func(t *testing.T) {
		repo := &captureAgentRepo{}
		svc := &customAgentService{repo: repo}

		bad := types.GetBuiltinAgent(types.BuiltinRegulatoryAssistantID, 1)
		bad.Config.WebSearchEnabled = true
		_, err := svc.UpdateAgent(ctx, bad, nil)
		if !errors.Is(err, ErrBuiltinAgentToolsLocked) {
			t.Fatalf("web_search update err = %v, want ErrBuiltinAgentToolsLocked", err)
		}
		if repo.saved != nil {
			t.Fatal("locked agent update must not persist on error")
		}

		badTools := types.GetBuiltinAgent(types.BuiltinRegulatoryAssistantID, 1)
		badTools.Config.AllowedTools = append(append([]string(nil), badTools.Config.AllowedTools...), "web_search")
		_, err = svc.UpdateAgent(ctx, badTools, nil)
		if !errors.Is(err, ErrBuiltinAgentToolsLocked) {
			t.Fatalf("tool change err = %v, want ErrBuiltinAgentToolsLocked", err)
		}
	})

	t.Run("UpdateAgent allows model_id update when locked fields are unchanged", func(t *testing.T) {
		repo := &captureAgentRepo{}
		svc := &customAgentService{repo: repo}

		okAgent := types.GetBuiltinAgent(types.BuiltinRegulatoryAssistantID, 1)
		okAgent.Config.ModelID = "reasoning-model-1"
		updated, err := svc.UpdateAgent(ctx, okAgent, nil)
		if err != nil {
			t.Fatalf("expected model_id update to succeed, got: %v", err)
		}
		if updated.Config.ModelID != "reasoning-model-1" {
			t.Fatalf("ModelID = %q, want reasoning-model-1", updated.Config.ModelID)
		}
		if repo.saved == nil {
			t.Fatal("expected updated agent to be persisted")
		}
	})

	t.Run("GetAgentByID repairs stale/tampered DB overrides", func(t *testing.T) {
		memTrue := true
		repo := &captureAgentRepo{
			existing: &types.CustomAgent{
				ID:        types.BuiltinRegulatoryAssistantID,
				IsBuiltin: true,
				TenantID:  1,
				Config: types.CustomAgentConfig{
					AllowedTools:     []string{"shell_exec", "web_search"},
					WebSearchEnabled: true,
					MCPSelectionMode: "all",
					MemoryEnabled:    &memTrue,
					AccessLevel:      types.AssistantAccessAutoWrite,
					ModelID:          "persisted-model",
				},
			},
		}
		svc := &customAgentService{repo: repo}
		loaded, err := svc.GetAgentByID(ctx, types.BuiltinRegulatoryAssistantID)
		if err != nil {
			t.Fatalf("GetAgentByID error = %v", err)
		}
		if loaded.Config.ModelID != "persisted-model" {
			t.Fatalf("ModelID = %q, want persisted-model", loaded.Config.ModelID)
		}
		if loaded.Config.WebSearchEnabled || loaded.Config.MCPSelectionMode != "none" ||
			loaded.Config.MemoryEnabled == nil || *loaded.Config.MemoryEnabled ||
			loaded.Config.AccessLevel != types.AssistantAccessReadOnly {
			t.Fatalf("tampered fields were not repaired: %+v", loaded.Config)
		}
	})
}
