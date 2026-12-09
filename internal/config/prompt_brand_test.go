package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPromptTemplatesUseMivoIdentity(t *testing.T) {
	forbidden := []string{
		"developed by Tencent",
		"You are WeKnora",
		"You are the WeKnora",
		"小精卫",
	}

	files, err := filepath.Glob(filepath.Join("..", "..", "config", "prompt_templates", "*.yaml"))
	if err != nil {
		t.Fatalf("glob prompt templates: %v", err)
	}
	if len(files) == 0 {
		t.Fatal("expected prompt template files in config/prompt_templates")
	}
	files = append(files, filepath.Join("..", "..", "config", "builtin_agents.yaml"))

	for _, path := range files {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		text := string(raw)
		for _, needle := range forbidden {
			if strings.Contains(text, needle) {
				t.Errorf("%s must not contain upstream identity text %q", filepath.ToSlash(path), needle)
			}
		}
	}

	// Ensure greeting prompt explicitly introduces Mivo (觅知).
	greetingRaw, err := os.ReadFile(filepath.Join("..", "..", "config", "prompt_templates", "intent_prompts.yaml"))
	if err != nil {
		t.Fatalf("read intent_prompts.yaml: %v", err)
	}
	if !strings.Contains(string(greetingRaw), "You are Mivo (觅知)") {
		t.Error("intent_prompts.yaml must introduce Mivo (觅知)")
	}

	// Ensure internal template/agent IDs stay backward-compatible.
	agentRaw, err := os.ReadFile(filepath.Join("..", "..", "config", "builtin_agents.yaml"))
	if err != nil {
		t.Fatalf("read builtin_agents.yaml: %v", err)
	}
	if !strings.Contains(string(agentRaw), `id: "builtin-weknora-assistant"`) {
		t.Error("builtin_agents.yaml must preserve internal id builtin-weknora-assistant")
	}
	if strings.Contains(string(agentRaw), `name: "WeKnora Assistant"`) || strings.Contains(string(agentRaw), `name: "WeKnora 助手"`) {
		t.Error("builtin_agents.yaml must not expose WeKnora Assistant display name")
	}
}
