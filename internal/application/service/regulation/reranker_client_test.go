package regulation

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidateModelVersionTag(t *testing.T) {
	valid := []string{
		"base",
		"reranker-v20261206-180000",
		"v1.0.2_rc-1",
	}
	for _, v := range valid {
		got, err := ValidateModelVersionTag(v)
		require.NoError(t, err, "expected valid version %q", v)
		assert.Equal(t, v, got)
	}

	invalid := []string{
		"",
		"   ",
		".",
		"..",
		".hidden",
		"v1..2",
		"../etc/passwd",
		"v1/v2",
		`v1\v2`,
		"bad tag with spaces",
		strings.Repeat("a", MaxModelVersionTagLen+1),
	}
	for _, v := range invalid {
		_, err := ValidateModelVersionTag(v)
		assert.Error(t, err, "expected invalid version %q to be rejected", v)
	}
}

type handlerRoundTripper struct {
	handler http.Handler
}

func (rt handlerRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Body == nil {
		req.Body = http.NoBody
	}
	rec := httptest.NewRecorder()
	rt.handler.ServeHTTP(rec, req)
	resp := rec.Result()
	resp.Request = req
	return resp, nil
}

func TestRerankerAdminClient_FullLifecycleAndBatching(t *testing.T) {
	const token = "internal-secret-token-xyz"
	const apiKey = "rerank-api-key-123"

	var (
		mu             sync.Mutex
		activeVer      = "base"
		candidateVer   *string
		rerankCalls    int
		lastRerankSlot string
	)

	mockHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()

		requireToken := func() bool {
			if r.Header.Get("X-Internal-Token") != token {
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"error":"invalid token"}`))
				return false
			}
			return true
		}

		bodyBytes, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")

		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/info":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"model_id":              "BAAI/bge-reranker-v2-m3",
				"active_version":        activeVer,
				"candidate_version":     candidateVer,
				"device":                "cuda:0",
				"max_batch_tokens":      2048,
				"max_client_batch_size": 32,
			})
		case r.Method == http.MethodPost && r.URL.Path == "/models/load":
			if !requireToken() {
				return
			}
			var req struct {
				Version string `json:"version"`
				Slot    string `json:"slot"`
			}
			require.NoError(t, json.Unmarshal(bodyBytes, &req))
			assert.Equal(t, "candidate", req.Slot)
			v := req.Version
			candidateVer = &v
			_ = json.NewEncoder(w).Encode(map[string]any{"status": "loaded", "version": v})
		case r.Method == http.MethodPost && r.URL.Path == "/models/promote":
			if !requireToken() {
				return
			}
			if candidateVer == nil {
				w.WriteHeader(http.StatusConflict)
				_, _ = w.Write([]byte(`{"error":"no candidate"}`))
				return
			}
			activeVer = *candidateVer
			candidateVer = nil
			_ = json.NewEncoder(w).Encode(map[string]any{"status": "promoted", "active_version": activeVer})
		case r.Method == http.MethodPost && r.URL.Path == "/models/unload":
			if !requireToken() {
				return
			}
			candidateVer = nil
			_ = json.NewEncoder(w).Encode(map[string]any{"status": "unloaded"})
		case r.Method == http.MethodPost && r.URL.Path == "/reload":
			if !requireToken() {
				return
			}
			var req struct {
				Version string `json:"version"`
			}
			require.NoError(t, json.Unmarshal(bodyBytes, &req))
			activeVer = req.Version
			candidateVer = nil
			_ = json.NewEncoder(w).Encode(map[string]any{"status": "reloaded", "active_version": activeVer})
		case r.Method == http.MethodPost && r.URL.Path == "/rerank":
			assert.Equal(t, "Bearer "+apiKey, r.Header.Get("Authorization"))
			rerankCalls++
			slot := r.Header.Get("X-Model-Slot")
			lastRerankSlot = slot
			if slot == "candidate" && candidateVer == nil {
				w.WriteHeader(http.StatusConflict)
				_, _ = w.Write([]byte(`{"error":"candidate unavailable"}`))
				return
			}
			var req struct {
				Query string   `json:"query"`
				Texts []string `json:"texts"`
			}
			require.NoError(t, json.Unmarshal(bodyBytes, &req))
			out := make([]RerankerScoreItem, 0, len(req.Texts))
			for idx, txt := range req.Texts {
				score := 0.2
				if strings.Contains(txt, "exact") {
					score = 0.95
				} else if slot == "candidate" && strings.Contains(txt, "cand-boost") {
					score = 0.99
				}
				out = append(out, RerankerScoreItem{Index: idx, Score: score})
			}
			_ = json.NewEncoder(w).Encode(out)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})

	httpClient := &http.Client{Transport: handlerRoundTripper{handler: mockHandler}}
	client := NewRerankerAdminClient("http://mivo-reranker.mock", token, apiKey, httpClient).WithMaxClientBatchSize(2)
	ctx := context.Background()

	// 1. Info before load.
	info, err := client.Info(ctx)
	require.NoError(t, err)
	assert.Equal(t, "base", info.ActiveVersion)
	assert.Nil(t, info.CandidateVersion)

	// 2. Reject invalid version locally before hitting server.
	assert.Error(t, client.Load(ctx, "../evil", "candidate"))
	assert.Error(t, client.Reload(ctx, "../evil"))
	assert.Error(t, client.Unload(ctx, "active"))

	// 3. Load candidate + verify Info reflects both slots.
	require.NoError(t, client.Load(ctx, "reranker-v20261206", "candidate"))
	info, err = client.Info(ctx)
	require.NoError(t, err)
	assert.Equal(t, "base", info.ActiveVersion)
	require.NotNil(t, info.CandidateVersion)
	assert.Equal(t, "reranker-v20261206", *info.CandidateVersion)

	// 4. Rerank across batches (> maxClientBatchSize=2) on candidate slot.
	items, err := client.RerankSlot(ctx, "candidate", "风险参与", []string{
		"other-0",
		"exact-1",
		"cand-boost-2",
		"other-3",
		"other-4",
	})
	require.NoError(t, err)
	require.Len(t, items, 5)
	assert.Equal(t, "candidate", lastRerankSlot)
	assert.Equal(t, 3, rerankCalls) // ceil(5 / 2) = 3 batches
	assert.Equal(t, 2, items[0].Index)
	assert.InDelta(t, 0.99, items[0].Score, 1e-6)
	assert.Equal(t, 1, items[1].Index)
	assert.InDelta(t, 0.95, items[1].Score, 1e-6)

	// 5. Promote candidate -> active.
	require.NoError(t, client.Promote(ctx))
	info, err = client.Info(ctx)
	require.NoError(t, err)
	assert.Equal(t, "reranker-v20261206", info.ActiveVersion)
	assert.Nil(t, info.CandidateVersion)

	// 6. Unload candidate cleanly (idempotent) + Reload back to base.
	require.NoError(t, client.Unload(ctx, "candidate"))
	require.NoError(t, client.Reload(ctx, "base"))
	info, err = client.Info(ctx)
	require.NoError(t, err)
	assert.Equal(t, "base", info.ActiveVersion)

	// 7. Bad internal token returns structured RerankerHTTPError.
	badClient := NewRerankerAdminClient("http://mivo-reranker.mock", "wrong-token", apiKey, httpClient)
	err = badClient.Promote(ctx)
	require.Error(t, err)
	var httpErr *RerankerHTTPError
	require.ErrorAs(t, err, &httpErr)
	assert.Equal(t, http.StatusForbidden, httpErr.StatusCode)
}
