package handler

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHybridSearch_BindsRegulationFilterAndReturnsClauseMetadata(t *testing.T) {
	svc := &hybridSearchTestService{
		results: []*types.SearchResult{
			{
				ID:          "chunk-reg-1",
				KnowledgeID: "doc-reg-1",
				Content:     "第二十条第二款内容",
				ClauseKey:   "a20.k2",
				ClauseLabel: "第二十条第二款",
			},
		},
	}

	body := `{
		"query_text": "外资银行资本要求",
		"regulation_filter": {
			"include_repealed": true,
			"include_not_yet_effective": false,
			"doc_numbers": ["银发〔2021〕1号"],
			"effective_from": "2020-01-01",
			"effective_to": "2025-12-31",
			"business_lines": ["跨境", "零售"]
		}
	}`
	resp := performHybridSearchRequest(svc, body)
	require.Equal(t, http.StatusOK, resp.Code, "body=%s", resp.Body.String())
	require.Equal(t, 1, svc.searchCalls)
	require.NotNil(t, svc.searchParams.RegulationFilter)
	assert.True(t, svc.searchParams.RegulationFilter.IncludeRepealed)
	assert.False(t, svc.searchParams.RegulationFilter.IncludeNotYetEffective)
	assert.Equal(t, []string{"银发〔2021〕1号"}, svc.searchParams.RegulationFilter.DocNumbers)
	assert.Equal(t, "2020-01-01", svc.searchParams.RegulationFilter.EffectiveFrom)
	assert.Equal(t, "2025-12-31", svc.searchParams.RegulationFilter.EffectiveTo)
	assert.Equal(t, []string{"跨境", "零售"}, svc.searchParams.RegulationFilter.BusinessLines)

	var decoded struct {
		Success bool                  `json:"success"`
		Data    []*types.SearchResult `json:"data"`
	}
	require.NoError(t, json.Unmarshal(resp.Body.Bytes(), &decoded))
	require.True(t, decoded.Success)
	require.Len(t, decoded.Data, 1)
	assert.Equal(t, "a20.k2", decoded.Data[0].ClauseKey)
	assert.Equal(t, "第二十条第二款", decoded.Data[0].ClauseLabel)
}

func TestHybridSearch_RejectsInvalidRegulationFilterDate(t *testing.T) {
	svc := &hybridSearchTestService{}
	resp := performHybridSearchRequest(svc, `{
		"query_text": "合规审查",
		"regulation_filter": {
			"effective_from": "2021/01/01"
		}
	}`)
	require.Equal(t, http.StatusBadRequest, resp.Code, "body=%s", resp.Body.String())
	assert.Contains(t, resp.Body.String(), "effective_from")
	assert.Equal(t, 0, svc.searchCalls)
}
