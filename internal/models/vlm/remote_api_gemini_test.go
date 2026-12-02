package vlm

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/models/providers"
)

func TestRemoteAPIVLMGoogleAIStudioNativeProtocol(t *testing.T) {
	withVLMSSRFWhitelist(t, "127.0.0.1")

	var gotPath string
	var gotAPIKey string
	var gotInlineMIME string
	var gotInlineData string

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAPIKey = r.Header.Get("x-goog-api-key")
		var req struct {
			Contents []struct {
				Parts []struct {
					Text       string `json:"text"`
					InlineData *struct {
						MIMEType string `json:"mimeType"`
						Data     string `json:"data"`
					} `json:"inlineData"`
				} `json:"parts"`
			} `json:"contents"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		for _, c := range req.Contents {
			for _, p := range c.Parts {
				if p.InlineData != nil {
					gotInlineMIME = p.InlineData.MIMEType
					gotInlineData = p.InlineData.Data
				}
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"candidates":[{"content":{"parts":[{"text":"gemini vision ok"}]},"finishReason":"STOP"}]}`))
	}))
	defer server.Close()

	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}

	v, err := NewRemoteAPIVLM(&Config{
		Provider:  providers.GeminiID,
		BaseURL:   server.URL + "/v1beta",
		ModelName: "gemini-2.5-flash",
		APIKey:    "AIzaTestKey123",
	})
	if err != nil {
		t.Fatalf("NewRemoteAPIVLM: %v", err)
	}
	got, err := v.Predict(t.Context(), [][]byte{buf.Bytes()}, "extract text")
	if err != nil {
		t.Fatalf("Predict(gemini native): %v", err)
	}
	if got != "gemini vision ok" {
		t.Errorf("Predict = %q, want %q", got, "gemini vision ok")
	}
	if !strings.HasSuffix(gotPath, "/models/gemini-2.5-flash:generateContent") {
		t.Errorf("request path = %q, want native generateContent endpoint", gotPath)
	}
	if gotAPIKey != "AIzaTestKey123" {
		t.Errorf("x-goog-api-key = %q, want %q", gotAPIKey, "AIzaTestKey123")
	}
	if !strings.HasPrefix(gotInlineMIME, "image/") || gotInlineData == "" {
		t.Errorf("inlineData = (%q, len=%d), want image MIME and non-empty base64 payload", gotInlineMIME, len(gotInlineData))
	}
}
