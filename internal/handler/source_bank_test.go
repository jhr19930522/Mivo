package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Tencent/WeKnora/internal/anonymize"
	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/testutil/mivosqlite"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
)

type stubSourceBankKBService struct {
	interfaces.KnowledgeBaseService
	kbs map[string]*types.KnowledgeBase
}

func (s *stubSourceBankKBService) GetKnowledgeBaseByIDOnly(_ context.Context, id string) (*types.KnowledgeBase, error) {
	kb, ok := s.kbs[id]
	if !ok {
		return nil, repository.ErrSpaceSourceBankNotFound
	}
	return kb, nil
}

type stubSourceBankSpaceRoles struct {
	interfaces.SpaceMemberService
	roles map[string]types.SpaceRole // "spaceID:userID" -> role
}

func (s *stubSourceBankSpaceRoles) GetMemberRole(_ context.Context, spaceID, userID string) (types.SpaceRole, bool, error) {
	role, ok := s.roles[spaceID+":"+userID]
	return role, ok, nil
}

type spyAnonymizeService struct {
	invalidated []uint64
}

func (s *spyAnonymizeService) Denylist(_ context.Context) (*anonymize.Denylist, error) {
	return anonymize.NewDenylist(nil), nil
}
func (s *spyAnonymizeService) NewStreamFilter(_ context.Context) (*anonymize.StreamFilter, error) {
	return anonymize.NewStreamFilter(nil), nil
}
func (s *spyAnonymizeService) ScrubText(_ context.Context, text string) string { return text }
func (s *spyAnonymizeService) InvalidateTenant(tenantID uint64) {
	s.invalidated = append(s.invalidated, tenantID)
}

func setupSourceBankTestRouter(
	t *testing.T,
	ctxBuilder func(*gin.Context),
) (*gin.Engine, *spyAnonymizeService, interfaces.ReportingBasisRepository) {
	t.Helper()
	gin.SetMode(gin.TestMode)

	db := mivosqlite.OpenInMemoryDB(t)
	basisRepo := repository.NewReportingBasisRepository(db)
	kbSvc := &stubSourceBankKBService{
		kbs: map[string]*types.KnowledgeBase{
			"kb-bank-1": {
				ID:        "kb-bank-1",
				TenantID:  10,
				Name:      "BANK-01",
				SpaceType: types.SpaceTypeDepartmentProject,
				CreatorID: "user-space-admin",
			},
		},
	}
	spaceRoles := &stubSourceBankSpaceRoles{
		roles: map[string]types.SpaceRole{
			"kb-bank-1:user-space-admin": types.SpaceRoleSpaceAdmin,
			"kb-bank-1:user-editor":      types.SpaceRoleEditor,
			"kb-bank-1:user-contributor": types.SpaceRoleContributor,
			"kb-bank-1:user-viewer":      types.SpaceRoleViewer,
		},
	}
	spy := &spyAnonymizeService{}
	h := NewSourceBankHandler(kbSvc, spaceRoles, basisRepo, spy)

	r := gin.New()
	r.Use(middleware.ErrorHandler())
	r.Use(func(c *gin.Context) {
		ctxBuilder(c)
		c.Next()
	})
	r.GET("/api/v1/knowledge-bases/:id/source-bank", h.GetSourceBank)
	r.PUT("/api/v1/knowledge-bases/:id/source-bank", h.UpsertSourceBank)
	return r, spy, basisRepo
}

func withCallerContext(tenantID uint64, userID string, systemAdmin bool) func(*gin.Context) {
	return func(c *gin.Context) {
		ctx := types.WithCaller(c.Request.Context(), types.Caller{
			TenantID: tenantID,
			UserID:   userID,
			Role:     types.TenantRoleViewer,
		})
		ctx = context.WithValue(ctx, types.TenantIDContextKey, tenantID)
		ctx = context.WithValue(ctx, types.UserIDContextKey, userID)
		if systemAdmin {
			ctx = context.WithValue(ctx, types.UserContextKey, &types.User{
				ID:                  userID,
				TenantID:            tenantID,
				CanAccessAllTenants: true,
			})
		}
		c.Request = c.Request.WithContext(ctx)
	}
}

func TestSourceBankPermissionMatrix(t *testing.T) {
	deniedCases := []struct {
		name     string
		tenantID uint64
		userID   string
	}{
		{name: "viewer gets 403", tenantID: 10, userID: "user-viewer"},
		{name: "contributor gets 403", tenantID: 10, userID: "user-contributor"},
		{name: "editor gets 403", tenantID: 10, userID: "user-editor"},
		{name: "non-member gets 403", tenantID: 10, userID: "user-outsider"},
		{name: "other tenant user gets 403", tenantID: 99, userID: "user-space-admin"},
	}

	for _, tc := range deniedCases {
		t.Run(tc.name, func(t *testing.T) {
			r, spy, _ := setupSourceBankTestRouter(t, withCallerContext(tc.tenantID, tc.userID, false))

			reqGet := httptest.NewRequest(http.MethodGet, "/api/v1/knowledge-bases/kb-bank-1/source-bank", nil)
			wGet := httptest.NewRecorder()
			r.ServeHTTP(wGet, reqGet)
			if wGet.Code != http.StatusForbidden {
				t.Fatalf("GET status = %d, want 403; body=%s", wGet.Code, wGet.Body.String())
			}

			body := bytes.NewBufferString(`{"real_name":"示例商业银行","aliases":["示例银行"]}`)
			reqPut := httptest.NewRequest(http.MethodPut, "/api/v1/knowledge-bases/kb-bank-1/source-bank", body)
			reqPut.Header.Set("Content-Type", "application/json")
			wPut := httptest.NewRecorder()
			r.ServeHTTP(wPut, reqPut)
			if wPut.Code != http.StatusForbidden {
				t.Fatalf("PUT status = %d, want 403; body=%s", wPut.Code, wPut.Body.String())
			}
			if len(spy.invalidated) != 0 {
				t.Fatalf("denied PUT must not invalidate cache: %v", spy.invalidated)
			}
		})
	}

	t.Run("member API key gets 403 even for space admin user", func(t *testing.T) {
		r, _, _ := setupSourceBankTestRouter(t, func(c *gin.Context) {
			withCallerContext(10, "user-space-admin", false)(c)
			ctx := types.WithMemberAPIKeyScope(c.Request.Context(), types.MemberAPIKeyScope{
				KeyID:  1,
				UserID: "user-space-admin",
			})
			c.Request = c.Request.WithContext(ctx)
		})

		req := httptest.NewRequest(http.MethodGet, "/api/v1/knowledge-bases/kb-bank-1/source-bank", nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusForbidden {
			t.Fatalf("Member API key GET status = %d, want 403", w.Code)
		}
	})
}

func TestSourceBankSpaceAdminAndSystemAdminCRUDAndInvalidation(t *testing.T) {
	t.Run("space admin GET empty then PUT then GET", func(t *testing.T) {
		r, spy, basisRepo := setupSourceBankTestRouter(t, withCallerContext(10, "user-space-admin", false))

		// Initial GET returns empty record with 200 OK.
		w1 := httptest.NewRecorder()
		r.ServeHTTP(w1, httptest.NewRequest(http.MethodGet, "/api/v1/knowledge-bases/kb-bank-1/source-bank", nil))
		if w1.Code != http.StatusOK {
			t.Fatalf("initial GET status = %d, body=%s", w1.Code, w1.Body.String())
		}

		// PUT invalid blank real_name -> 400.
		wBad := httptest.NewRecorder()
		badReq := httptest.NewRequest(http.MethodPut, "/api/v1/knowledge-bases/kb-bank-1/source-bank", bytes.NewBufferString(`{"real_name":"   "}`))
		badReq.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(wBad, badReq)
		if wBad.Code != http.StatusBadRequest {
			t.Fatalf("blank real_name status = %d, want 400", wBad.Code)
		}

		// PUT valid Source Bank -> 200 and invalidates tenant 10.
		putBody := `{"real_name":" 示例商业银行 ","aliases":["示例银行","示例银行","","示例商业银行","示例农商"]}`
		putReq := httptest.NewRequest(http.MethodPut, "/api/v1/knowledge-bases/kb-bank-1/source-bank", bytes.NewBufferString(putBody))
		putReq.Header.Set("Content-Type", "application/json")
		wPut := httptest.NewRecorder()
		r.ServeHTTP(wPut, putReq)
		if wPut.Code != http.StatusOK {
			t.Fatalf("PUT status = %d, body=%s", wPut.Code, wPut.Body.String())
		}
		if len(spy.invalidated) != 1 || spy.invalidated[0] != 10 {
			t.Fatalf("InvalidateTenant calls = %v, want [10]", spy.invalidated)
		}

		// Subsequent GET returns persisted & sanitized values.
		w2 := httptest.NewRecorder()
		r.ServeHTTP(w2, httptest.NewRequest(http.MethodGet, "/api/v1/knowledge-bases/kb-bank-1/source-bank", nil))
		if w2.Code != http.StatusOK {
			t.Fatalf("GET after PUT status = %d, body=%s", w2.Code, w2.Body.String())
		}
		var payload struct {
			Success bool               `json:"success"`
			Data    SourceBankResponse `json:"data"`
		}
		if err := json.Unmarshal(w2.Body.Bytes(), &payload); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if !payload.Success || payload.Data.RealName != "示例商业银行" {
			t.Fatalf("unexpected GET payload: %+v", payload)
		}
		if len(payload.Data.Aliases) != 2 || payload.Data.Aliases[0] != "示例银行" || payload.Data.Aliases[1] != "示例农商" {
			t.Fatalf("unexpected aliases: %+v", payload.Data.Aliases)
		}

		// Verify ListAllBankNames includes all persisted names.
		names, err := basisRepo.ListAllBankNames(context.Background(), 10)
		if err != nil || len(names) != 3 {
			t.Fatalf("ListAllBankNames = %v, err=%v", names, err)
		}
	})

	t.Run("system admin without explicit space membership gets 200", func(t *testing.T) {
		r, spy, _ := setupSourceBankTestRouter(t, withCallerContext(1, "user-sysadmin", true))

		putReq := httptest.NewRequest(http.MethodPut, "/api/v1/knowledge-bases/kb-bank-1/source-bank",
			bytes.NewBufferString(`{"real_name":"示范商业银行","aliases":["示范银行"]}`))
		putReq.Header.Set("Content-Type", "application/json")
		wPut := httptest.NewRecorder()
		r.ServeHTTP(wPut, putReq)
		if wPut.Code != http.StatusOK {
			t.Fatalf("system admin PUT status = %d, body=%s", wPut.Code, wPut.Body.String())
		}
		if len(spy.invalidated) != 1 || spy.invalidated[0] != 10 {
			t.Fatalf("system admin PUT must invalidate KB tenant 10, got %v", spy.invalidated)
		}

		wGet := httptest.NewRecorder()
		r.ServeHTTP(wGet, httptest.NewRequest(http.MethodGet, "/api/v1/knowledge-bases/kb-bank-1/source-bank", nil))
		if wGet.Code != http.StatusOK {
			t.Fatalf("system admin GET status = %d, body=%s", wGet.Code, wGet.Body.String())
		}
	})
}
