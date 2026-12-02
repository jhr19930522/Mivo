package router

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	apprepo "github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/handler"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/Tencent/WeKnora/internal/utils"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type tagDictRouterEnv struct {
	engine      *gin.Engine
	db          *gorm.DB
	tagDictSvc  interfaces.TagDictionaryService
	settingSvc  interfaces.SystemSettingService
	settingRepo interfaces.SystemSettingRepository
}

func newTagDictRouterEnv(t *testing.T) *tagDictRouterEnv {
	t.Helper()
	gin.SetMode(gin.TestMode)

	dsn := "file:" + uuid.New().String() + "?mode=memory&cache=shared&_busy_timeout=5000"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, db.AutoMigrate(&types.GlobalTagDictionaryEntry{}, &types.SystemSetting{}))

	dictRepo := apprepo.NewGlobalTagDictionaryRepository(db)
	settingRepo := apprepo.NewSystemSettingRepository(db)
	enabled := true
	cfg := &config.Config{Tenant: &config.TenantConfig{EnableRBAC: &enabled}}

	settingSvc := service.NewSystemSettingService(settingRepo, nil, nil, cfg)
	tagDictSvc := service.NewTagDictionaryService(dictRepo, settingSvc)
	tagDictHandler := handler.NewTagDictionaryHandler(tagDictSvc)
	sysHandler := handler.NewSystemHandler(cfg, nil, nil, nil, nil, settingSvc, nil, nil, nil, nil, nil, nil, nil, nil)

	guards := newRBACGuards(cfg, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)

	r := gin.New()
	r.Use(middleware.ErrorHandler())
	r.Use(func(c *gin.Context) {
		uid := c.GetHeader("X-Test-User")
		role := types.TenantRole(c.GetHeader("X-Test-Tenant-Role"))
		if role == "" {
			role = types.TenantRoleViewer
		}
		isSysAdmin := c.GetHeader("X-Test-System-Admin") == "true"

		ctx := types.WithCaller(c.Request.Context(), types.Caller{
			TenantID: 1,
			UserID:   uid,
			Role:     role,
		})
		ctx = types.WithExecutionTenant(ctx, 1)
		ctx = context.WithValue(ctx, types.TenantRoleContextKey, role)
		ctx = context.WithValue(ctx, types.SystemAdminContextKey, isSysAdmin)
		ctx = context.WithValue(ctx, types.UserIDContextKey, uid)
		c.Request = c.Request.WithContext(ctx)
		c.Set(types.TenantIDContextKey.String(), uint64(1))
		c.Set(types.UserIDContextKey.String(), uid)
		c.Set(types.SystemAdminContextKey.String(), isSysAdmin)
		c.Next()
	})

	v1 := r.Group("/api/v1")
	RegisterSystemAdminRoutes(v1, sysHandler, nil, guards)
	RegisterTagDictionaryRoutes(v1, tagDictHandler, guards)

	return &tagDictRouterEnv{
		engine:      r,
		db:          db,
		tagDictSvc:  tagDictSvc,
		settingSvc:  settingSvc,
		settingRepo: settingRepo,
	}
}

func (e *tagDictRouterEnv) do(userID string, sysAdmin bool, method, path string, body any) *httptest.ResponseRecorder {
	var reader io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		reader = bytes.NewReader(b)
	}
	req := httptest.NewRequest(method, path, reader)
	req.Header.Set("X-Test-User", userID)
	req.Header.Set("X-Test-Tenant-Role", string(types.TenantRoleOwner))
	if sysAdmin {
		req.Header.Set("X-Test-System-Admin", "true")
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	e.engine.ServeHTTP(rec, req)
	return rec
}

func TestGlobalTagDictionaryCRUDAndSystemAdminRBAC(t *testing.T) {
	env := newTagDictRouterEnv(t)

	// Non-SystemAdmin (even workspace Owner) is denied all admin CRUD endpoints.
	for _, tc := range []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodGet, "/api/v1/system/admin/tag-dictionary", nil},
		{http.MethodPost, "/api/v1/system/admin/tag-dictionary", map[string]any{"name": "Legal"}},
		{http.MethodPut, "/api/v1/system/admin/tag-dictionary/id-1", map[string]any{"name": "Legal"}},
		{http.MethodDelete, "/api/v1/system/admin/tag-dictionary/id-1", nil},
	} {
		rec := env.do("member-1", false, tc.method, tc.path, tc.body)
		require.Equal(t, http.StatusForbidden, rec.Code, "%s %s must be forbidden for non-SystemAdmin", tc.method, tc.path)
	}

	// System Admin creates a standard Tag Dictionary entry.
	rec := env.do("sysadmin-1", true, http.MethodPost, "/api/v1/system/admin/tag-dictionary", map[string]any{
		"name":        "Compliance",
		"color":       "#1677ff",
		"category":    "Governance",
		"description": "Regulatory compliance and audit documents",
	})
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())

	var createdResp struct {
		Success bool                           `json:"success"`
		Data    types.GlobalTagDictionaryEntry `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &createdResp))
	require.True(t, createdResp.Success)
	require.NotEmpty(t, createdResp.Data.ID)
	assert.Equal(t, "Compliance", createdResp.Data.Name)
	assert.Equal(t, "#1677ff", createdResp.Data.Color)
	assert.Equal(t, "Governance", createdResp.Data.Category)
	assert.Equal(t, "sysadmin-1", createdResp.Data.CreatedBy)

	// Duplicate active name (case-insensitive) -> 409 Conflict.
	rec = env.do("sysadmin-1", true, http.MethodPost, "/api/v1/system/admin/tag-dictionary", map[string]any{
		"name": "compliance",
	})
	require.Equal(t, http.StatusConflict, rec.Code, rec.Body.String())

	// Regular authenticated Member CAN list standard Tag Dictionary entries via /system/tag-dictionary.
	rec = env.do("member-1", false, http.MethodGet, "/api/v1/system/tag-dictionary", nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var memberList struct {
		Success bool                             `json:"success"`
		Data    []types.GlobalTagDictionaryEntry `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &memberList))
	require.Len(t, memberList.Data, 1)
	assert.Equal(t, "Compliance", memberList.Data[0].Name)

	// System Admin updates the entry.
	rec = env.do("sysadmin-1", true, http.MethodPut, "/api/v1/system/admin/tag-dictionary/"+createdResp.Data.ID, map[string]any{
		"name":        "Compliance & Risk",
		"color":       "#fa8c16",
		"category":    "Governance",
		"description": "Updated compliance description",
	})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	// System Admin deletes the entry.
	rec = env.do("sysadmin-1", true, http.MethodDelete, "/api/v1/system/admin/tag-dictionary/"+createdResp.Data.ID, nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	// Deleted entry is no longer listed, and the name can be re-created cleanly.
	rec = env.do("sysadmin-1", true, http.MethodGet, "/api/v1/system/admin/tag-dictionary", nil)
	require.Equal(t, http.StatusOK, rec.Code)
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &memberList))
	assert.Empty(t, memberList.Data)

	rec = env.do("sysadmin-1", true, http.MethodPost, "/api/v1/system/admin/tag-dictionary", map[string]any{
		"name": "Compliance & Risk",
	})
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
}

func TestGlobalAutoTagLLMConfigEncryptionRedactionAndRBAC(t *testing.T) {
	// Pin a 32-byte AES-256 key so encryption at rest is exercised directly.
	t.Setenv("SYSTEM_AES_KEY", "0123456789abcdef0123456789abcdef")

	env := newTagDictRouterEnv(t)

	// Non-SystemAdmin is denied GET and PUT on /system/admin/auto-tag-llm.
	rec := env.do("member-1", false, http.MethodGet, "/api/v1/system/admin/auto-tag-llm", nil)
	require.Equal(t, http.StatusForbidden, rec.Code)
	rec = env.do("member-1", false, http.MethodPut, "/api/v1/system/admin/auto-tag-llm", map[string]any{
		"base_url":   "https://api.example.com/v1",
		"model_name": "gpt-4o-mini",
		"api_key":    "sk-secret-key-9876543210",
	})
	require.Equal(t, http.StatusForbidden, rec.Code)

	// System Admin saves the single global external LLM credential.
	secretKey := "sk-live-supersecret-9876543210"
	rec = env.do("sysadmin-1", true, http.MethodPut, "/api/v1/system/admin/auto-tag-llm", map[string]any{
		"base_url":   "https://api.example.com/v1",
		"model_name": "gpt-4o-mini",
		"api_key":    secretKey,
	})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.NotContains(t, rec.Body.String(), secretKey, "PUT response must never echo plaintext API key")

	// Verify DB row is encrypted at rest with AES-GCM (enc:v1:...) and marked is_secret=true.
	row, err := env.settingRepo.Get(context.Background(), service.SettingKeyAutoTagLLMAPIKey)
	require.NoError(t, err)
	require.NotNil(t, row)
	assert.True(t, row.IsSecret)
	var storedVal string
	require.NoError(t, json.Unmarshal(row.Value, &storedVal))
	assert.True(t, strings.HasPrefix(storedVal, utils.EncPrefix), "API key must be encrypted at rest, got %q", storedVal)
	assert.NotContains(t, storedVal, secretKey)

	// GET returns masked key and configured=true, never plaintext or ciphertext.
	rec = env.do("sysadmin-1", true, http.MethodGet, "/api/v1/system/admin/auto-tag-llm", nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.NotContains(t, rec.Body.String(), secretKey)
	assert.NotContains(t, rec.Body.String(), utils.EncPrefix)

	var cfgResp struct {
		Success bool                   `json:"success"`
		Data    types.AutoTagLLMConfig `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &cfgResp))
	assert.True(t, cfgResp.Success)
	assert.Equal(t, "https://api.example.com/v1", cfgResp.Data.BaseURL)
	assert.Equal(t, "gpt-4o-mini", cfgResp.Data.ModelName)
	assert.True(t, cfgResp.Data.HasAPIKey)
	assert.True(t, cfgResp.Data.Configured)
	assert.NotEmpty(t, cfgResp.Data.APIKey)
	assert.NotEqual(t, secretKey, cfgResp.Data.APIKey)

	// Generic GET /api/v1/system/admin/settings must ALSO never leak plaintext or ciphertext.
	rec = env.do("sysadmin-1", true, http.MethodGet, "/api/v1/system/admin/settings", nil)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.NotContains(t, rec.Body.String(), secretKey)
	assert.NotContains(t, rec.Body.String(), utils.EncPrefix)

	// Updating model_name without sending api_key preserves the stored encrypted secret.
	rec = env.do("sysadmin-1", true, http.MethodPut, "/api/v1/system/admin/auto-tag-llm", map[string]any{
		"base_url":   "https://api.example.com/v1",
		"model_name": "deepseek-chat",
	})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	// Internal backend resolver decrypts the stored API key accurately.
	baseURL, modelName, apiKey, configured, err := env.tagDictSvc.ResolveAutoTagLLMSettings(context.Background())
	require.NoError(t, err)
	assert.True(t, configured)
	assert.Equal(t, "https://api.example.com/v1", baseURL)
	assert.Equal(t, "deepseek-chat", modelName)
	assert.Equal(t, secretKey, apiKey)
}
