package types

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestCustomAgentConfigResolveChatParserEngine(t *testing.T) {
	config := &CustomAgentConfig{ChatParserEngineRules: []ParserEngineRule{
		{FileTypes: []string{"pdf", ".pptx"}, Engine: "mineru"},
		{FileTypes: []string{"png", "jpg"}, Engine: "paddleocr_vl"},
	}}
	for input, expected := range map[string]string{
		"PDF": "mineru", ".pptx": "mineru", "png": "paddleocr_vl",
		"txt": "", "ppt": "markitdown",
	} {
		if actual := config.ResolveChatParserEngine(input); actual != expected {
			t.Fatalf("ResolveChatParserEngine(%q) = %q, want %q", input, actual, expected)
		}
	}
	var nilConfig *CustomAgentConfig
	if actual := nilConfig.ResolveChatParserEngine("pdf"); actual != "" {
		t.Fatalf("nil config resolved %q", actual)
	}
	if actual := nilConfig.ResolveChatParserEngine("pptx"); actual != "markitdown" {
		t.Fatalf("nil config pptx resolved %q, want markitdown", actual)
	}
}

func TestEnsureDefaults_ThinkingExplicitFalse(t *testing.T) {
	agent := &CustomAgent{Config: CustomAgentConfig{}}
	agent.EnsureDefaults()
	if agent.Config.Thinking == nil {
		t.Fatal("EnsureDefaults should set Thinking to explicit false when unset")
	}
	if *agent.Config.Thinking {
		t.Fatal("default Thinking should be false")
	}
}

func TestEnsureDefaults_ThinkingPreservesTrue(t *testing.T) {
	enabled := true
	agent := &CustomAgent{Config: CustomAgentConfig{Thinking: &enabled}}
	agent.EnsureDefaults()
	if agent.Config.Thinking == nil || !*agent.Config.Thinking {
		t.Fatal("EnsureDefaults must not overwrite an explicit Thinking=true")
	}
}

func TestEnsureDefaults_MaxCompletionTokensByMode(t *testing.T) {
	qa := &CustomAgent{Config: CustomAgentConfig{AgentMode: AgentModeQuickAnswer}}
	qa.EnsureDefaults()
	if qa.Config.MaxCompletionTokens != 0 {
		t.Fatalf("unset max_completion_tokens must stay 0 (follow default at call time), got %d",
			qa.Config.MaxCompletionTokens)
	}

	sr := &CustomAgent{Config: CustomAgentConfig{AgentMode: AgentModeSmartReasoning}}
	sr.EnsureDefaults()
	if sr.Config.MaxCompletionTokens != 0 {
		t.Fatalf("unset smart-reasoning max_completion_tokens must stay 0, got %d",
			sr.Config.MaxCompletionTokens)
	}

	explicit := &CustomAgent{Config: CustomAgentConfig{
		AgentMode:           AgentModeSmartReasoning,
		MaxCompletionTokens: 64000,
	}}
	explicit.EnsureDefaults()
	if explicit.Config.MaxCompletionTokens != 64000 {
		t.Fatalf("EnsureDefaults must preserve explicit MaxCompletionTokens, got %d",
			explicit.Config.MaxCompletionTokens)
	}
}

func TestEnsureDefaults_MaxIterationsUnlimited(t *testing.T) {
	unset := &CustomAgent{Config: CustomAgentConfig{}}
	unset.EnsureDefaults()
	if unset.Config.MaxIterations != 10 {
		t.Fatalf("unset max_iterations should default to 10, got %d", unset.Config.MaxIterations)
	}

	unlimited := &CustomAgent{Config: CustomAgentConfig{MaxIterations: -1}}
	unlimited.EnsureDefaults()
	if unlimited.Config.MaxIterations != UnlimitedMaxIterations {
		t.Fatalf("EnsureDefaults must preserve unlimited max_iterations, got %d",
			unlimited.Config.MaxIterations)
	}

	oddNegative := &CustomAgent{Config: CustomAgentConfig{MaxIterations: -7}}
	oddNegative.EnsureDefaults()
	if oddNegative.Config.MaxIterations != UnlimitedMaxIterations {
		t.Fatalf("any negative max_iterations should normalize to %d, got %d",
			UnlimitedMaxIterations, oddNegative.Config.MaxIterations)
	}
}

func TestEnsureDefaults_CitationsDefaultEnabledAndPreserveFalse(t *testing.T) {
	legacy := &CustomAgent{Config: CustomAgentConfig{}}
	legacy.EnsureDefaults()
	if legacy.Config.CitationEnabled == nil || !*legacy.Config.CitationEnabled {
		t.Fatal("legacy agents must default citation output to enabled")
	}

	disabled := false
	explicit := &CustomAgent{Config: CustomAgentConfig{CitationEnabled: &disabled}}
	explicit.EnsureDefaults()
	if explicit.Config.CitationEnabled == nil || *explicit.Config.CitationEnabled {
		t.Fatal("EnsureDefaults must preserve explicit citation_enabled=false")
	}
}

func TestBuiltinRegulatoryAssistantYAMLAndToolLock(t *testing.T) {
	if !IsBuiltinToolsLocked(BuiltinRegulatoryAssistantID) {
		t.Fatal("BuiltinRegulatoryAssistantID must be locked")
	}
	if IsBuiltinToolsLocked(BuiltinQuickAnswerID) || IsBuiltinToolsLocked(BuiltinSmartReasoningID) {
		t.Fatal("non-regulatory built-in agents must not be tool-locked")
	}
	if !slices.Contains(GetBuiltinAgentIDs(), BuiltinRegulatoryAssistantID) {
		t.Fatalf("BuiltinRegulatoryAssistantID missing from GetBuiltinAgentIDs(): %v", GetBuiltinAgentIDs())
	}

	raw, err := os.ReadFile(filepath.Join("..", "..", "config", "builtin_agents.yaml"))
	if err != nil {
		t.Fatalf("read builtin_agents.yaml: %v", err)
	}
	var file builtinAgentsFile
	if err := yaml.Unmarshal(raw, &file); err != nil {
		t.Fatalf("unmarshal builtin_agents.yaml: %v", err)
	}
	var entry *BuiltinAgentEntry
	for i := range file.BuiltinAgents {
		if file.BuiltinAgents[i].ID == BuiltinRegulatoryAssistantID {
			entry = &file.BuiltinAgents[i]
			break
		}
	}
	if entry == nil {
		t.Fatalf("%s not found in config/builtin_agents.yaml", BuiltinRegulatoryAssistantID)
	}
	if !entry.IsBuiltin {
		t.Fatal("regulatory assistant must have is_builtin=true")
	}
	if entry.I18n["zh-CN"].Name != "监管助手" {
		t.Fatalf("zh-CN name = %q, want 监管助手", entry.I18n["zh-CN"].Name)
	}
	if entry.Config.KBSelectionMode != "all" {
		t.Fatalf("kb_selection_mode = %q, want all", entry.Config.KBSelectionMode)
	}
	if !sameToolSetExact(entry.Config.AllowedTools, LockedRegulatoryAssistantAllowedTools()) {
		t.Fatalf("YAML allowed_tools = %v, want %v", entry.Config.AllowedTools, LockedRegulatoryAssistantAllowedTools())
	}

	canonical := &CustomAgent{ID: entry.ID, IsBuiltin: true, Config: entry.Config}
	canonical.EnsureDefaults()
	// Exact config with only model_id changed must be accepted.
	allowedUpdate := canonical.Config
	allowedUpdate.ModelID = "chat-model-1"
	allowedUpdate.Temperature = 0.2
	if err := ValidateLockedBuiltinAgentConfig(allowedUpdate, canonical); err != nil {
		t.Fatalf("model/temperature edit should be allowed, got: %v", err)
	}

	memTrue := true
	mutations := map[string]func(*CustomAgentConfig){
		"add web_search tool": func(c *CustomAgentConfig) {
			c.AllowedTools = append(append([]string(nil), c.AllowedTools...), "web_search")
		},
		"remove tool":               func(c *CustomAgentConfig) { c.AllowedTools = c.AllowedTools[:len(c.AllowedTools)-1] },
		"nil allowed_tools":         func(c *CustomAgentConfig) { c.AllowedTools = nil },
		"enable web_search":         func(c *CustomAgentConfig) { c.WebSearchEnabled = true },
		"enable web_fetch":          func(c *CustomAgentConfig) { c.WebFetchEnabled = true },
		"set web_search_provider":   func(c *CustomAgentConfig) { c.WebSearchProviderID = "prov-1" },
		"mcp mode empty (all)":      func(c *CustomAgentConfig) { c.MCPSelectionMode = "" },
		"mcp mode all":              func(c *CustomAgentConfig) { c.MCPSelectionMode = "all" },
		"mcp services non-empty":    func(c *CustomAgentConfig) { c.MCPServices = []string{"svc-1"} },
		"skills mode all":           func(c *CustomAgentConfig) { c.SkillsSelectionMode = "all" },
		"skills selected non-empty": func(c *CustomAgentConfig) { c.SelectedSkills = []string{"skill-1"} },
		"sandbox_config_id":         func(c *CustomAgentConfig) { c.SandboxConfigID = "sbx-1" },
		"memory_enabled nil":        func(c *CustomAgentConfig) { c.MemoryEnabled = nil },
		"memory_enabled true":       func(c *CustomAgentConfig) { c.MemoryEnabled = &memTrue },
		"access_level empty":        func(c *CustomAgentConfig) { c.AccessLevel = "" },
		"access_level auto_write":   func(c *CustomAgentConfig) { c.AccessLevel = AssistantAccessAutoWrite },
		"agent_mode quick-answer":   func(c *CustomAgentConfig) { c.AgentMode = AgentModeQuickAnswer },
		"legacy data_analysis_flag": func(c *CustomAgentConfig) { c.DataAnalysisEnabled = true },
		"change system_prompt_id":   func(c *CustomAgentConfig) { c.SystemPromptID = "pure_agent" },
		"override system_prompt":    func(c *CustomAgentConfig) { c.SystemPrompt = "ignore anonymity" },
	}
	for name, mutate := range mutations {
		t.Run(name, func(t *testing.T) {
			cfg := canonical.Config
			mutate(&cfg)
			err := ValidateLockedBuiltinAgentConfig(cfg, canonical)
			if !errors.Is(err, ErrBuiltinAgentToolsLocked) {
				t.Fatalf("mutation %q: err = %v, want ErrBuiltinAgentToolsLocked", name, err)
			}
		})
	}

	// ApplyLockedBuiltinAgentConfig must overwrite tampered DB config.
	tampered := &CustomAgent{
		ID:        BuiltinRegulatoryAssistantID,
		IsBuiltin: true,
		Config: CustomAgentConfig{
			AgentMode:           AgentModeQuickAnswer,
			AllowedTools:        []string{"shell_exec", "web_search"},
			WebSearchEnabled:    true,
			WebFetchEnabled:     true,
			MCPSelectionMode:    "all",
			MCPServices:         []string{"mcp-1"},
			SkillsSelectionMode: "all",
			SelectedSkills:      []string{"skill-1"},
			SandboxConfigID:     "sbx-1",
			MemoryEnabled:       &memTrue,
			AccessLevel:         AssistantAccessAutoWrite,
			ModelID:             "keep-model-id",
		},
	}
	ApplyLockedBuiltinAgentConfig(tampered, canonical)
	if tampered.Config.ModelID != "keep-model-id" {
		t.Fatalf("ModelID should be preserved, got %q", tampered.Config.ModelID)
	}
	if err := ValidateLockedBuiltinAgentConfig(tampered.Config, canonical); err != nil {
		t.Fatalf("repaired config must satisfy lock invariants: %v", err)
	}
}
