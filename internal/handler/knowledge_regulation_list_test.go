package handler

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestListKnowledge_RegulationQueryParamsValidationAndParsing(t *testing.T) {
	t.Run("accepts valid effectiveness_status and comma-separated business_lines", func(t *testing.T) {
		kg := &stubFolderKGService{}
		router := newFolderRouter(kg)

		q := url.Values{}
		q.Set("effectiveness_status", "effective")
		q.Set("business_lines", " 信贷 , 支付结算 ,, 信贷 ")
		req := httptest.NewRequest(http.MethodGet, "/knowledge-bases/kb-1/knowledge?"+q.Encode(), nil)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		require.Equal(t, http.StatusOK, w.Code, "body=%s", w.Body.String())
		assert.Equal(t, types.EffectivenessEffective, kg.gotFilter.EffectivenessStatus)
		assert.Equal(t, []string{"信贷", "支付结算"}, kg.gotFilter.BusinessLines)
	})

	t.Run("accepts repeated business_lines query params", func(t *testing.T) {
		kg := &stubFolderKGService{}
		router := newFolderRouter(kg)

		q := url.Values{}
		q.Set("effectiveness_status", "partially_amended")
		q.Add("business_lines", "零售")
		q.Add("business_lines", "反洗钱,信贷")
		req := httptest.NewRequest(http.MethodGet, "/knowledge-bases/kb-1/knowledge?"+q.Encode(), nil)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		require.Equal(t, http.StatusOK, w.Code, "body=%s", w.Body.String())
		assert.Equal(t, types.EffectivenessPartiallyAmended, kg.gotFilter.EffectivenessStatus)
		assert.Equal(t, []string{"零售", "反洗钱", "信贷"}, kg.gotFilter.BusinessLines)
	})

	t.Run("rejects invalid effectiveness_status with 400", func(t *testing.T) {
		kg := &stubFolderKGService{}
		router := newFolderRouter(kg)

		req := httptest.NewRequest(http.MethodGet, "/knowledge-bases/kb-1/knowledge?effectiveness_status=bogus_status", nil)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		require.Equal(t, http.StatusBadRequest, w.Code, "body=%s", w.Body.String())
		assert.Contains(t, w.Body.String(), "effectiveness_status")
	})

	t.Run("omitted params leave regulation filters empty", func(t *testing.T) {
		kg := &stubFolderKGService{}
		router := newFolderRouter(kg)

		req := httptest.NewRequest(http.MethodGet, "/knowledge-bases/kb-1/knowledge", nil)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		require.Equal(t, http.StatusOK, w.Code, "body=%s", w.Body.String())
		assert.Empty(t, kg.gotFilter.EffectivenessStatus)
		assert.Empty(t, kg.gotFilter.BusinessLines)
	})
}
