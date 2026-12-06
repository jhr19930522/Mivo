package regulation

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"
)

const (
	// DefaultRerankerBaseURL is the in-cluster default address for mivo-reranker (ADR-0008).
	DefaultRerankerBaseURL = "http://bge-reranker:80"
	// DefaultRerankerMaxClientBatchSize mirrors mivo-reranker's MAX_CLIENT_BATCH_SIZE cap.
	DefaultRerankerMaxClientBatchSize = 32
	// MaxModelVersionTagLen matches mivo-reranker/model_manager.py and trainer/package_weights.py.
	MaxModelVersionTagLen = 64

	rerankerMaxResponseBytes = 4 << 20 // 4 MiB
)

var modelVersionTagRE = regexp.MustCompile(`^[a-zA-Z0-9._-]+$`)

// ValidateModelVersionTag validates a fine-tuned model version tag strictly
// against ^[a-zA-Z0-9._-]+$ with zero path-traversal or hidden-file risk.
func ValidateModelVersionTag(version string) (string, error) {
	v := strings.TrimSpace(version)
	if v == "" || len(v) > MaxModelVersionTagLen {
		return "", fmt.Errorf("version must be 1..%d characters", MaxModelVersionTagLen)
	}
	if v == "." || v == ".." || strings.HasPrefix(v, ".") || strings.Contains(v, "..") {
		return "", fmt.Errorf("unsafe version tag rejected: %q", version)
	}
	if !modelVersionTagRE.MatchString(v) {
		return "", fmt.Errorf("version tag %q must match ^[a-zA-Z0-9._-]+$", version)
	}
	return v, nil
}

// RerankerInfo mirrors the JSON payload returned by mivo-reranker GET /info.
type RerankerInfo struct {
	ModelID            string  `json:"model_id"`
	ActiveVersion      string  `json:"active_version"`
	CandidateVersion   *string `json:"candidate_version"`
	Device             string  `json:"device"`
	MaxBatchTokens     int     `json:"max_batch_tokens"`
	MaxClientBatchSize int     `json:"max_client_batch_size"`
}

// RerankerScoreItem mirrors one element in the TEI-compatible POST /rerank response.
type RerankerScoreItem struct {
	Index int     `json:"index"`
	Score float64 `json:"score"`
	Text  string  `json:"text,omitempty"`
}

// RerankerHTTPError captures a non-2xx HTTP error returned by mivo-reranker.
type RerankerHTTPError struct {
	Method     string
	Path       string
	StatusCode int
	Body       string
}

func (e *RerankerHTTPError) Error() string {
	if e.Body != "" {
		return fmt.Sprintf("reranker %s %s failed (status=%d): %s", e.Method, e.Path, e.StatusCode, e.Body)
	}
	return fmt.Sprintf("reranker %s %s failed (status=%d)", e.Method, e.Path, e.StatusCode)
}

// RerankerClient abstracts mivo-reranker management and dual-slot scoring operations
// so evaluation, mining, promotion, and rollback can run offline against mocks.
type RerankerClient interface {
	Info(ctx context.Context) (*RerankerInfo, error)
	Load(ctx context.Context, version, slot string) error
	Promote(ctx context.Context) error
	Unload(ctx context.Context, slot string) error
	Reload(ctx context.Context, version string) error
	RerankSlot(ctx context.Context, slot, query string, texts []string) ([]RerankerScoreItem, error)
}

// RerankerAdminClient communicates with the custom hot-reloadable mivo-reranker
// service (ADR-0008), authenticating management calls with X-Internal-Token.
type RerankerAdminClient struct {
	baseURL            string
	internalToken      string
	rerankAPIKey       string
	httpClient         *http.Client
	maxClientBatchSize int
}

// NewRerankerAdminClient constructs a RerankerAdminClient targeting baseURL.
func NewRerankerAdminClient(baseURL, internalToken, rerankAPIKey string, httpClient *http.Client) *RerankerAdminClient {
	cleaned := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 120 * time.Second}
	}
	return &RerankerAdminClient{
		baseURL:            cleaned,
		internalToken:      strings.TrimSpace(internalToken),
		rerankAPIKey:       strings.TrimSpace(rerankAPIKey),
		httpClient:         httpClient,
		maxClientBatchSize: DefaultRerankerMaxClientBatchSize,
	}
}

// NewRerankerAdminClientFromEnv constructs a RerankerAdminClient from standard
// Mivo environment variables (RERANK_BASE_URL, MIVO_RERANKER_INTERNAL_TOKEN, RERANK_API_KEY).
func NewRerankerAdminClientFromEnv() *RerankerAdminClient {
	baseURL := strings.TrimSpace(os.Getenv("RERANK_BASE_URL"))
	if baseURL == "" {
		baseURL = DefaultRerankerBaseURL
	}
	return NewRerankerAdminClient(
		baseURL,
		os.Getenv("MIVO_RERANKER_INTERNAL_TOKEN"),
		os.Getenv("RERANK_API_KEY"),
		nil,
	)
}

// WithMaxClientBatchSize overrides the per-request passage batch limit (default 32).
func (c *RerankerAdminClient) WithMaxClientBatchSize(limit int) *RerankerAdminClient {
	if limit > 0 {
		c.maxClientBatchSize = limit
	}
	return c
}

// Info calls GET /info on mivo-reranker.
func (c *RerankerAdminClient) Info(ctx context.Context) (*RerankerInfo, error) {
	var raw struct {
		ModelID            string  `json:"model_id"`
		ActiveVersion      *string `json:"active_version"`
		CandidateVersion   *string `json:"candidate_version"`
		Device             string  `json:"device"`
		MaxBatchTokens     int     `json:"max_batch_tokens"`
		MaxClientBatchSize int     `json:"max_client_batch_size"`
	}
	if err := c.doJSON(ctx, http.MethodGet, "/info", nil, nil, false, &raw); err != nil {
		return nil, err
	}
	activeVersion := ""
	if raw.ActiveVersion != nil {
		activeVersion = strings.TrimSpace(*raw.ActiveVersion)
	}
	var candidateVersion *string
	if raw.CandidateVersion != nil {
		if trimmed := strings.TrimSpace(*raw.CandidateVersion); trimmed != "" {
			candidateVersion = &trimmed
		}
	}
	return &RerankerInfo{
		ModelID:            raw.ModelID,
		ActiveVersion:      activeVersion,
		CandidateVersion:   candidateVersion,
		Device:             raw.Device,
		MaxBatchTokens:     raw.MaxBatchTokens,
		MaxClientBatchSize: raw.MaxClientBatchSize,
	}, nil
}

// Load calls POST /models/load to load version into slot ("candidate").
func (c *RerankerAdminClient) Load(ctx context.Context, version, slot string) error {
	safeVersion, err := ValidateModelVersionTag(version)
	if err != nil {
		return err
	}
	slot = strings.ToLower(strings.TrimSpace(slot))
	if slot == "" {
		slot = "candidate"
	}
	if slot != "candidate" {
		return fmt.Errorf("load only supports the 'candidate' slot, got %q", slot)
	}
	payload := map[string]string{
		"version": safeVersion,
		"slot":    slot,
	}
	return c.doJSON(ctx, http.MethodPost, "/models/load", nil, payload, true, nil)
}

// Promote calls POST /models/promote to atomically swap candidate -> active.
func (c *RerankerAdminClient) Promote(ctx context.Context) error {
	return c.doJSON(ctx, http.MethodPost, "/models/promote", nil, map[string]any{}, true, nil)
}

// Unload calls POST /models/unload to release the candidate slot and free VRAM.
func (c *RerankerAdminClient) Unload(ctx context.Context, slot string) error {
	slot = strings.ToLower(strings.TrimSpace(slot))
	if slot == "" {
		slot = "candidate"
	}
	if slot != "candidate" {
		return fmt.Errorf("unload only supports the 'candidate' slot, got %q", slot)
	}
	payload := map[string]string{
		"slot": slot,
	}
	return c.doJSON(ctx, http.MethodPost, "/models/unload", nil, payload, true, nil)
}

// Reload calls POST /reload to load and immediately promote version into active.
func (c *RerankerAdminClient) Reload(ctx context.Context, version string) error {
	safeVersion, err := ValidateModelVersionTag(version)
	if err != nil {
		return err
	}
	payload := map[string]string{
		"version": safeVersion,
	}
	return c.doJSON(ctx, http.MethodPost, "/reload", nil, payload, true, nil)
}

// RerankSlot calls POST /rerank with X-Model-Slot ("active" or "candidate"),
// micro-batching automatically when len(texts) exceeds maxClientBatchSize.
// Returned items are sorted by score descending (tie-broken by original index ascending).
func (c *RerankerAdminClient) RerankSlot(
	ctx context.Context,
	slot, query string,
	texts []string,
) ([]RerankerScoreItem, error) {
	slot = strings.ToLower(strings.TrimSpace(slot))
	if slot == "" {
		slot = "active"
	}
	if slot != "active" && slot != "candidate" {
		return nil, fmt.Errorf("invalid reranker slot %q: expected 'active' or 'candidate'", slot)
	}
	if len(texts) == 0 {
		return []RerankerScoreItem{}, nil
	}

	batchSize := c.maxClientBatchSize
	if batchSize <= 0 {
		batchSize = DefaultRerankerMaxClientBatchSize
	}

	headers := map[string]string{
		"X-Model-Slot": slot,
	}
	if c.rerankAPIKey != "" {
		headers["Authorization"] = "Bearer " + c.rerankAPIKey
	}

	all := make([]RerankerScoreItem, 0, len(texts))
	for start := 0; start < len(texts); start += batchSize {
		end := start + batchSize
		if end > len(texts) {
			end = len(texts)
		}
		reqBody := map[string]any{
			"query":       query,
			"texts":       texts[start:end],
			"raw_scores":  false,
			"truncate":    true,
			"return_text": false,
		}
		var batchResp []RerankerScoreItem
		if err := c.doJSON(ctx, http.MethodPost, "/rerank", headers, reqBody, false, &batchResp); err != nil {
			return nil, err
		}
		for _, item := range batchResp {
			all = append(all, RerankerScoreItem{
				Index: start + item.Index,
				Score: item.Score,
				Text:  item.Text,
			})
		}
	}

	sort.Slice(all, func(i, j int) bool {
		if all[i].Score != all[j].Score {
			return all[i].Score > all[j].Score
		}
		return all[i].Index < all[j].Index
	})
	return all, nil
}

func (c *RerankerAdminClient) doJSON(
	ctx context.Context,
	method, path string,
	extraHeaders map[string]string,
	reqBody any,
	requireInternalToken bool,
	dest any,
) error {
	if c == nil || c.baseURL == "" {
		return errors.New("reranker base URL is not configured")
	}

	var bodyReader io.Reader
	if reqBody != nil {
		encoded, err := json.Marshal(reqBody)
		if err != nil {
			return fmt.Errorf("marshal reranker request %s %s: %w", method, path, err)
		}
		bodyReader = bytes.NewReader(encoded)
	}

	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, bodyReader)
	if err != nil {
		return fmt.Errorf("build reranker request %s %s: %w", method, path, err)
	}
	req.Header.Set("Accept", "application/json")
	if reqBody != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if requireInternalToken && c.internalToken != "" {
		req.Header.Set("X-Internal-Token", c.internalToken)
	}
	for k, v := range extraHeaders {
		req.Header.Set(k, v)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("reranker %s %s request failed: %w", method, path, err)
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, rerankerMaxResponseBytes))
	if err != nil {
		return fmt.Errorf("read reranker response %s %s: %w", method, path, err)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return &RerankerHTTPError{
			Method:     method,
			Path:       path,
			StatusCode: resp.StatusCode,
			Body:       strings.TrimSpace(string(respBytes)),
		}
	}

	if dest != nil && len(bytes.TrimSpace(respBytes)) > 0 {
		if err := json.Unmarshal(respBytes, dest); err != nil {
			return fmt.Errorf("decode reranker response %s %s: %w", method, path, err)
		}
	}
	return nil
}
