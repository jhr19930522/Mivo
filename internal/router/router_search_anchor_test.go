package router

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Tencent/WeKnora/internal/handler"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type anchorStubKBService struct {
	interfaces.KnowledgeBaseService
	kb      *types.KnowledgeBase
	results []*types.SearchResult
}

func (s *anchorStubKBService) GetKnowledgeBaseByID(_ context.Context, id string) (*types.KnowledgeBase, error) {
	if s.kb != nil && s.kb.ID == id {
		return s.kb, nil
	}
	return &types.KnowledgeBase{ID: id, TenantID: 1, Name: "Public Plaza"}, nil
}

func (s *anchorStubKBService) HybridSearch(_ context.Context, _ string, _ types.SearchParams) ([]*types.SearchResult, error) {
	return s.results, nil
}

func TestSearchEndpointsReturnSourceLocatorsAndStructuredAnchors(t *testing.T) {
	env := newSearchIsolationEnv(t)

	pdfHit := &types.SearchResult{
		ID:                "chunk-pdf-1",
		KnowledgeID:       "doc-pdf",
		KnowledgeBaseID:   "space-public",
		KnowledgeTitle:    "架构白皮书.pdf",
		KnowledgeFilename: "架构白皮书.pdf",
		Content:           "本地 RTX 5060 显存预算严格控制在 8 GB 以内。",
		MatchedContent:    "显存预算严格控制在 8 GB 以内",
		Score:             0.96,
		SourceLocators: types.SourceLocators{{
			Type:       types.SourceLocatorPDF,
			Mapping:    "exact",
			Page:       4,
			SourceHash: "hash-pdf",
			Quote:      "本地 RTX 5060 显存预算严格控制在 8 GB 以内。",
		}},
	}
	codeHit := &types.SearchResult{
		ID:                "chunk-code-1",
		KnowledgeID:       "doc-go",
		KnowledgeBaseID:   "space-public",
		KnowledgeTitle:    "rbac.go",
		KnowledgeFilename: "rbac.go",
		Content:           "func CheckSpaceRole(ctx context.Context) bool {\n\treturn true\n}",
		Score:             0.91,
		SourceLocators: types.SourceLocators{{
			Type:      types.SourceLocatorText,
			Mapping:   "exact",
			Start:     120,
			End:       180,
			LineStart: 12,
			LineEnd:   14,
			Quote:     "func CheckSpaceRole(ctx context.Context) bool { return true }",
		}},
	}
	excelHit := &types.SearchResult{
		ID:                "chunk-xlsx-1",
		KnowledgeID:       "doc-xlsx",
		KnowledgeBaseID:   "space-public",
		KnowledgeTitle:    "2026预算.xlsx",
		KnowledgeFilename: "2026预算.xlsx",
		Content:           "| 研发部 | 120万 |",
		Score:             0.88,
		SourceLocators: types.SourceLocators{{
			Type:     types.SourceLocatorSheet,
			Mapping:  "exact",
			Sheet:    "研发预算",
			RowStart: 5,
			RowEnd:   7,
			Quote:    "| 研发部 | 120万 |",
		}},
	}
	env.sessionSvc.chunksByKB["space-public"] = []*types.SearchResult{pdfHit, codeHit, excelHit}

	// 1. Global Cmd/Ctrl+K body search: POST /api/v1/knowledge-search
	body, err := json.Marshal(map[string]any{
		"query":              "显存预算",
		"knowledge_base_ids": []string{"space-public"},
	})
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/knowledge-search", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Test-User-ID", "alice")
	rec := httptest.NewRecorder()
	env.engine.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	var globalResp struct {
		Success bool `json:"success"`
		Data    []struct {
			ID             string                 `json:"id"`
			SourceLocators types.SourceLocators   `json:"source_locators"`
			Anchor         *types.SearchHitAnchor `json:"anchor"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &globalResp))
	require.True(t, globalResp.Success)
	require.Len(t, globalResp.Data, 3)

	// PDF / converted Office PDF anchor
	require.NotNil(t, globalResp.Data[0].Anchor)
	assert.Equal(t, 4, globalResp.Data[0].Anchor.PageNo)
	assert.Equal(t, "显存预算严格控制在 8 GB 以内", globalResp.Data[0].Anchor.Excerpt)
	require.Len(t, globalResp.Data[0].SourceLocators, 1)
	assert.Equal(t, 4, globalResp.Data[0].SourceLocators[0].Page)

	// Code/Markdown/TXT line + char anchor
	require.NotNil(t, globalResp.Data[1].Anchor)
	assert.Equal(t, 12, globalResp.Data[1].Anchor.LineStart)
	assert.Equal(t, 14, globalResp.Data[1].Anchor.LineEnd)
	assert.Equal(t, 120, globalResp.Data[1].Anchor.CharStart)
	assert.Equal(t, 180, globalResp.Data[1].Anchor.CharEnd)
	require.Len(t, globalResp.Data[1].SourceLocators, 1)
	assert.Equal(t, 12, globalResp.Data[1].SourceLocators[0].LineStart)
	assert.Equal(t, 14, globalResp.Data[1].SourceLocators[0].LineEnd)

	// Excel/CSV sheet + row anchor
	require.NotNil(t, globalResp.Data[2].Anchor)
	assert.Equal(t, "研发预算", globalResp.Data[2].Anchor.Sheet)
	assert.Equal(t, 5, globalResp.Data[2].Anchor.RowStart)
	assert.Equal(t, 7, globalResp.Data[2].Anchor.RowEnd)

	// 2. In-Space hybrid search: POST /api/v1/knowledge-bases/:id/hybrid-search
	gin.SetMode(gin.TestMode)
	kbEngine := gin.New()
	kbEngine.Use(func(c *gin.Context) {
		ctx := context.WithValue(c.Request.Context(), types.TenantIDContextKey, uint64(1))
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	})
	kbHandler := handler.NewKnowledgeBaseHandler(
		nil,
		&anchorStubKBService{results: []*types.SearchResult{pdfHit, codeHit, excelHit}},
		nil, nil, nil, nil, nil, nil, nil, nil, nil, nil,
	)
	kbEngine.POST("/api/v1/knowledge-bases/:id/hybrid-search", kbHandler.HybridSearch)

	hsBody, err := json.Marshal(map[string]any{"query_text": "显存预算"})
	require.NoError(t, err)
	hsReq := httptest.NewRequest(http.MethodPost, "/api/v1/knowledge-bases/space-public/hybrid-search", bytes.NewReader(hsBody))
	hsReq.Header.Set("Content-Type", "application/json")
	hsRec := httptest.NewRecorder()
	kbEngine.ServeHTTP(hsRec, hsReq)
	require.Equal(t, http.StatusOK, hsRec.Code, hsRec.Body.String())

	var hsResp struct {
		Success bool `json:"success"`
		Data    []struct {
			ID             string                 `json:"id"`
			SourceLocators types.SourceLocators   `json:"source_locators"`
			Anchor         *types.SearchHitAnchor `json:"anchor"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(hsRec.Body.Bytes(), &hsResp))
	require.True(t, hsResp.Success)
	require.Len(t, hsResp.Data, 3)
	require.NotNil(t, hsResp.Data[0].Anchor)
	assert.Equal(t, 4, hsResp.Data[0].Anchor.PageNo)
	require.NotNil(t, hsResp.Data[1].Anchor)
	assert.Equal(t, 12, hsResp.Data[1].Anchor.LineStart)
	require.NotNil(t, hsResp.Data[2].Anchor)
	assert.Equal(t, "研发预算", hsResp.Data[2].Anchor.Sheet)
	assert.Equal(t, 5, hsResp.Data[2].Anchor.RowStart)
}
