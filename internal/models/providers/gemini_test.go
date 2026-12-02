package providers_test

import (
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/models/api"
	"github.com/Tencent/WeKnora/internal/models/providers"
	modelruntime "github.com/Tencent/WeKnora/internal/models/runtime"
	"github.com/Tencent/WeKnora/internal/types"
)

func TestGoogleAIStudioProviderMetadataAndModelTypes(t *testing.T) {
	v, ok := modelruntime.Get(providers.GeminiID)
	if !ok {
		t.Fatal("gemini provider missing")
	}
	if !strings.Contains(v.Name, "Google AI Studio") {
		t.Errorf("provider Name = %q, want to include Google AI Studio", v.Name)
	}
	if !strings.Contains(v.Names["zh-CN"], "Google AI Studio") {
		t.Errorf("provider Names[zh-CN] = %q, want to include Google AI Studio", v.Names["zh-CN"])
	}
	if !strings.Contains(v.Website, "aistudio.google.com") {
		t.Errorf("provider Website = %q, want Google AI Studio URL", v.Website)
	}

	for _, kind := range []types.ModelType{
		types.ModelTypeKnowledgeQA,
		types.ModelTypeEmbedding,
		types.ModelTypeVLLM,
	} {
		if !v.SupportsType(kind) {
			t.Errorf("gemini provider should support %s", kind)
		}
		if got := v.GetDefaultURL(kind); got != providers.GeminiBaseURL {
			t.Errorf("gemini default URL for %s = %q, want %q", kind, got, providers.GeminiBaseURL)
		}
		cred := v.CredentialLabelFor(kind)
		if cred == nil {
			t.Errorf("gemini credential label for %s = nil, want Google AI Studio hint", kind)
			continue
		}
		if !strings.Contains(cred.Placeholder, "AIza") {
			t.Errorf("gemini credential placeholder for %s = %q, want AIza prefix hint", kind, cred.Placeholder)
		}
	}

	vlmModels := v.ModelsByType(types.ModelTypeVLLM)
	if len(vlmModels) == 0 {
		t.Fatal("gemini provider returned no VLM models")
	}
	hasFlash := false
	for _, m := range vlmModels {
		if m.ID == "gemini-2.5-flash" {
			hasFlash = true
			break
		}
	}
	if !hasFlash {
		t.Error("gemini VLM catalog should include gemini-2.5-flash")
	}
}

func TestGoogleAIStudioAutoDetectURLResolution(t *testing.T) {
	// Simulates global AI Auto-Tagging LLM configuration where only base_url,
	// model_name, and api_key are configured without an explicit provider ID.
	cases := []struct {
		name     string
		baseURL  string
		wantAPI  api.API
		wantAuth providers.AuthStyle
	}{
		{
			name:     "native generateContent endpoint",
			baseURL:  providers.GeminiBaseURL,
			wantAPI:  api.APIGoogleGenerativeAI,
			wantAuth: providers.AuthGoogleAPIKey,
		},
		{
			name:     "OpenAI-compatible endpoint",
			baseURL:  providers.GeminiOpenAICompatBaseURL,
			wantAPI:  api.APIOpenAICompletions,
			wantAuth: providers.AuthBearer,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resolved, err := modelruntime.Resolve(modelruntime.Ref{
				BaseURL: tc.baseURL,
				Model:   "gemini-2.5-flash",
			})
			if err != nil {
				t.Fatalf("resolve %q: %v", tc.baseURL, err)
			}
			if resolved.Vendor == nil || resolved.Vendor.ID != providers.GeminiID {
				t.Fatalf("vendor = %v, want %q", resolved.Vendor, providers.GeminiID)
			}
			if resolved.API != tc.wantAPI {
				t.Errorf("API = %q, want %q", resolved.API, tc.wantAPI)
			}
			if gotAuth := resolved.Vendor.AuthStyleFor(resolved.API); gotAuth != tc.wantAuth {
				t.Errorf("AuthStyle = %q, want %q", gotAuth, tc.wantAuth)
			}
		})
	}
}
