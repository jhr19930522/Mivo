package router

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/handler"
	sessionhandler "github.com/Tencent/WeKnora/internal/handler/session"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const auditMemberAPIKeyRawToken = "mvk_audit_allowlist_guard_token"

type auditMemberAPIKeyService struct {
	interfaces.MemberAPIKeyService
}

func (auditMemberAPIKeyService) AuthenticateMemberAPIKey(_ context.Context, rawKey string) (*types.MemberAPIKey, error) {
	if rawKey == auditMemberAPIKeyRawToken {
		return &types.MemberAPIKey{
			ID:        101,
			TenantID:  1,
			UserID:    "audit-alice",
			Name:      "Audit Agent Key",
			KeyPrefix: "mvk_audit_al",
		}, nil
	}
	return nil, assert.AnError
}

type auditUserService struct {
	interfaces.UserService
}

func (auditUserService) GetUserByID(_ context.Context, id string) (*types.User, error) {
	if id == "audit-alice" {
		return &types.User{
			ID:                  "audit-alice",
			Username:            "Alice",
			Email:               "alice@mivo.test",
			TenantID:            1,
			IsActive:            true,
			IsSystemAdmin:       true, // Deliberately privileged owner/admin to prove Member API Key never escalates.
			CanAccessAllTenants: true,
		}, nil
	}
	return nil, assert.AnError
}

type auditTenantService struct {
	interfaces.TenantService
}

func (auditTenantService) GetTenantByID(_ context.Context, id uint64) (*types.Tenant, error) {
	if id == 1 {
		return &types.Tenant{ID: 1, Name: "Mivo Audit Workspace", Status: "active"}, nil
	}
	return nil, assert.AnError
}

type auditTenantMemberService struct {
	interfaces.TenantMemberService
}

func (auditTenantMemberService) GetMembership(_ context.Context, userID string, tenantID uint64) (*types.TenantMember, error) {
	if userID == "audit-alice" && tenantID == 1 {
		return &types.TenantMember{
			UserID:   "audit-alice",
			TenantID: 1,
			Role:     types.TenantRoleOwner,
			Status:   types.TenantMemberStatusActive,
		}, nil
	}
	return nil, assert.AnError
}

func (auditTenantMemberService) ListByUser(_ context.Context, userID string) ([]*types.TenantMember, error) {
	if userID == "audit-alice" {
		return []*types.TenantMember{{
			UserID:   "audit-alice",
			TenantID: 1,
			Role:     types.TenantRoleOwner,
			Status:   types.TenantMemberStatusActive,
		}}, nil
	}
	return nil, nil
}

func newFullAuditRouter() *gin.Engine {
	gin.SetMode(gin.TestMode)
	enableRBAC := true
	return NewRouter(RouterParams{
		Config:                       &config.Config{Tenant: &config.TenantConfig{EnableRBAC: &enableRBAC}},
		UserService:                  auditUserService{},
		TenantService:                auditTenantService{},
		TenantMemberService:          auditTenantMemberService{},
		MemberAPIKeyService:          auditMemberAPIKeyService{},
		SpaceMemberHandler:           &handler.SpaceMemberHandler{},
		KBHandler:                    &handler.KnowledgeBaseHandler{},
		GraphSearchHandler:           &handler.GraphSearchHandler{},
		KnowledgeHandler:             &handler.KnowledgeHandler{},
		RegulationHandler:            &handler.RegulationHandler{},
		SourceBankHandler:            &handler.SourceBankHandler{},
		ReportingBasisHandler:        &handler.ReportingBasisHandler{},
		TrainingHandler:              &handler.TrainingHandler{},
		TenantHandler:                &handler.TenantHandler{},
		MemberAPIKeyHandler:          &handler.MemberAPIKeyHandler{},
		TenantMemberHandler:          &handler.TenantMemberHandler{},
		TenantInvitationHandler:      &handler.TenantInvitationHandler{},
		AuditLogHandler:              &handler.AuditLogHandler{},
		ChunkHandler:                 &handler.ChunkHandler{},
		SessionHandler:               &sessionhandler.Handler{},
		MessageHandler:               &handler.MessageHandler{},
		MessageSuggestionHandler:     &handler.MessageSuggestionHandler{},
		ModelHandler:                 &handler.ModelHandler{},
		ModelCredentialsHandler:      &handler.ModelCredentialsHandler{},
		SandboxConfigHandler:         &handler.SandboxConfigHandler{},
		SandboxSkillHandler:          &handler.SandboxSkillHandler{},
		MeEnvVarHandler:              &handler.MeEnvVarHandler{},
		CredentialVaultHandler:       &handler.CredentialVaultHandler{},
		EvaluationHandler:            &handler.EvaluationHandler{},
		AuthHandler:                  &handler.AuthHandler{},
		InitializationHandler:        &handler.InitializationHandler{},
		SystemHandler:                &handler.SystemHandler{},
		MCPServiceHandler:            &handler.MCPServiceHandler{},
		MCPCredentialsHandler:        &handler.MCPCredentialsHandler{},
		MCPOAuthHandler:              &handler.MCPOAuthHandler{},
		WebSearchHandler:             &handler.WebSearchHandler{},
		WebSearchProviderHandler:     &handler.WebSearchProviderHandler{},
		WebSearchCredentialsHandler:  &handler.WebSearchProviderCredentialsHandler{},
		VectorStoreHandler:           &handler.VectorStoreHandler{},
		StorageBackendHandler:        &handler.StorageBackendHandler{},
		FAQHandler:                   &handler.FAQHandler{},
		TagHandler:                   &handler.TagHandler{},
		TagDictionaryHandler:         &handler.TagDictionaryHandler{},
		CustomAgentHandler:           &handler.CustomAgentHandler{},
		UserFavoriteHandler:          &handler.UserResourceFavoriteHandler{},
		SkillHandler:                 &handler.SkillHandler{},
		OrganizationHandler:          &handler.OrganizationHandler{},
		IMHandler:                    &handler.IMHandler{},
		EmbedChannelHandler:          &handler.EmbedChannelHandler{},
		MCPEndpointHandler:           &handler.MCPEndpointHandler{},
		DataSourceHandler:            &handler.DataSourceHandler{},
		DataSourceCredentialsHandler: &handler.DataSourceCredentialsHandler{},
		WeKnoraCloudHandler:          &handler.WeKnoraCloudHandler{},
		WikiPageHandler:              &handler.WikiPageHandler{},
		MemoryHandler:                &handler.MemoryHandler{},
		AutomationHandler:            &handler.AutomationHandler{},
	})
}

func materializeGinRoutePath(tmpl string) string {
	parts := strings.Split(tmpl, "/")
	for i, seg := range parts {
		if strings.HasPrefix(seg, ":") {
			parts[i] = "probe-" + seg[1:]
		} else if strings.HasPrefix(seg, "*") {
			parts[i] = "probe/file.txt"
		}
	}
	return strings.Join(parts, "/")
}

func normalizeAuditRouteKey(method, routePath string) string {
	p := routePath
	if len(p) > 1 {
		p = strings.TrimRight(p, "/")
	}
	return strings.ToUpper(method) + " " + p
}

// isPreAuthOrPublicRoute identifies routes intentionally mounted outside the
// global AuthWithMemberAPIKeys + APIKeyRouteAuthorizer REST gate (unauthenticated
// login/health/swagger routes or self-authenticated webhook/embed/MCP surfaces).
func isPreAuthOrPublicRoute(method, routePath string) bool {
	key := normalizeAuditRouteKey(method, routePath)
	publicExact := map[string]bool{
		"GET /health":                                    true,
		"GET /swagger/*any":                              true,
		"POST /api/v1/auth/register":                     true,
		"POST /api/v1/auth/login":                        true,
		"POST /api/v1/auth/auto-setup":                   true,
		"POST /api/v1/auth/invitations/lookup":           true,
		"POST /api/v1/auth/register-by-invite":           true,
		"GET /api/v1/auth/config":                        true,
		"GET /api/v1/auth/oidc/config":                   true,
		"GET /api/v1/auth/oidc/url":                      true,
		"GET /api/v1/auth/oidc/start":                    true,
		"GET /api/v1/auth/oidc/callback":                 true,
		"POST /api/v1/auth/refresh":                      true,
		"GET /api/v1/mcp-oauth/callback":                 true,
		"GET /api/v1/files/presigned":                    true,
		"HEAD /api/v1/files/presigned":                   true,
		"GET /api/v1/sessions/:id/sandbox/terminal":      true,
		"GET /api/v1/sessions/:id/sandbox/desktop":       true,
		"GET /api/v1/local-browser/extension":            true,
		"POST /api/v1/local-browser/extension/authorize": true,
		"POST /api/v1/local-browser/internal":            true,
	}
	if publicExact[key] {
		return true
	}
	for _, prefix := range []string{
		"/im/",
		"/api/v1/im/callback/",
		"/api/v1/embed/",
		"/r/",
		"/mcp",
	} {
		if strings.HasPrefix(routePath, prefix) {
			return true
		}
	}
	return false
}

func isBlockedByMemberAPIKeyGate(rec *httptest.ResponseRecorder) bool {
	if rec.Code != http.StatusForbidden {
		return false
	}
	body := rec.Body.String()
	return strings.Contains(body, "Member API key is restricted to read-only external retrieval endpoints") ||
		strings.Contains(body, "Member API keys must access files through Space-scoped document endpoints") ||
		strings.Contains(body, "API keys cannot access this endpoint")
}

// TestMemberAPIKeyGinRouteAllowlistAudit walks EVERY registered route on the
// full production Gin router (NewRouter) and proves that the set of authenticated
// REST routes reachable by a Member API Key is IDENTICAL to Mivo's explicit
// Phase 1 read-only external retrieval allowlist (ADR-0005). Any newly added
// wiki, graph, org-shared, write, or admin route that accidentally becomes
// reachable by a Member API Key fails this test immediately.
func TestMemberAPIKeyGinRouteAllowlistAudit(t *testing.T) {
	engine := newFullAuditRouter()

	expectedPhase1Allowlist := map[string]bool{
		"GET /api/v1/auth/me":                                       true,
		"GET /api/v1/knowledge-bases":                               true,
		"GET /api/v1/knowledge-bases/:id":                           true,
		"GET /api/v1/knowledge-bases/:id/hybrid-search":             true,
		"POST /api/v1/knowledge-bases/:id/hybrid-search":            true,
		"GET /api/v1/knowledge-bases/:id/knowledge":                 true,
		"GET /api/v1/knowledge-bases/:id/knowledge/folders":         true,
		"POST /api/v1/knowledge-bases/:id/knowledge/batch-download": true,
		"GET /api/v1/knowledge-bases/:id/tags":                      true,
		"GET /api/v1/knowledge/fast-search":                         true,
		"GET /api/v1/knowledge/search":                              true,
		"GET /api/v1/knowledge/batch":                               true,
		"GET /api/v1/knowledge/:id":                                 true,
		"GET /api/v1/knowledge/:id/download":                        true,
		"GET /api/v1/knowledge/:id/preview":                         true,
		"GET /api/v1/knowledge/:id/preview-pdf":                     true,
		"POST /api/v1/knowledge-search":                             true,
		"GET /api/v1/chunks/:knowledge_id":                          true,
		"GET /api/v1/chunks/by-id/:id":                              true,
	}

	routes := engine.Routes()
	require.NotEmpty(t, routes, "expected NewRouter to register routes")

	registeredSet := make(map[string]bool, len(routes))
	reachable := make(map[string]bool)
	var unexpectedReachable []string

	for _, ri := range routes {
		key := normalizeAuditRouteKey(ri.Method, ri.Path)
		registeredSet[key] = true

		if isPreAuthOrPublicRoute(ri.Method, ri.Path) {
			continue
		}

		var bodyReader *strings.Reader
		if ri.Method == http.MethodPost || ri.Method == http.MethodPut || ri.Method == http.MethodPatch {
			bodyReader = strings.NewReader("{}")
		} else {
			bodyReader = strings.NewReader("")
		}
		req := httptest.NewRequest(ri.Method, materializeGinRoutePath(ri.Path), bodyReader)
		req.Header.Set("Authorization", "Bearer "+auditMemberAPIKeyRawToken)
		if ri.Method == http.MethodPost || ri.Method == http.MethodPut || ri.Method == http.MethodPatch {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, req)

		if !isBlockedByMemberAPIKeyGate(rec) {
			reachable[key] = true
			if !expectedPhase1Allowlist[key] {
				unexpectedReachable = append(unexpectedReachable, key+" (status="+http.StatusText(rec.Code)+")")
			}
			// Safety check: Member API Keys must NEVER reach PUT/PATCH/DELETE.
			assert.NotContains(
				t,
				[]string{http.MethodPut, http.MethodPatch, http.MethodDelete},
				ri.Method,
				"mutating HTTP verb %s must never be reachable by Member API Key",
				key,
			)
		}
	}

	sort.Strings(unexpectedReachable)
	assert.Empty(
		t,
		unexpectedReachable,
		"routes outside the Phase 1 Member API Key allowlist became reachable:\n%s",
		strings.Join(unexpectedReachable, "\n"),
	)

	var missingAllowed []string
	for allowedKey := range expectedPhase1Allowlist {
		if !reachable[allowedKey] {
			missingAllowed = append(missingAllowed, allowedKey)
		}
	}
	sort.Strings(missingAllowed)
	assert.Empty(
		t,
		missingAllowed,
		"expected Phase 1 Member API Key routes were unexpectedly blocked or missing:\n%s",
		strings.Join(missingAllowed, "\n"),
	)

	// Explicitly verify high-risk forbidden categories ARE registered on the real
	// Gin engine and ARE denied fail-closed under BOTH Bearer and X-API-Key headers.
	mustBeRegisteredAndDenied := []struct {
		category string
		method   string
		path     string
	}{
		// Wiki routes
		{"wiki", http.MethodPost, "/api/v1/wiki-search"},
		{"wiki", http.MethodGet, "/api/v1/knowledgebase/:kb_id/wiki/pages"},
		{"wiki", http.MethodPost, "/api/v1/knowledgebase/:kb_id/wiki/pages"},
		// Graph routes
		{"graph", http.MethodPost, "/api/v1/knowledge-bases/:id/graph-search"},
		// Organization-shared routes
		{"org-shared", http.MethodGet, "/api/v1/shared-knowledge-bases"},
		{"org-shared", http.MethodGet, "/api/v1/organizations/:id/shared-knowledge-bases"},
		{"org-shared", http.MethodGet, "/api/v1/organizations"},
		// Write / mutating routes
		{"write", http.MethodPost, "/api/v1/knowledge-bases"},
		{"write", http.MethodPut, "/api/v1/knowledge-bases/:id"},
		{"write", http.MethodPatch, "/api/v1/knowledge-bases/:id"},
		{"write", http.MethodDelete, "/api/v1/knowledge-bases/:id"},
		{"write", http.MethodPost, "/api/v1/knowledge-bases/:id/knowledge/file"},
		{"write", http.MethodDelete, "/api/v1/knowledge/:id"},
		{"write", http.MethodPost, "/api/v1/knowledge/batch-delete"},
		{"write", http.MethodPost, "/api/v1/knowledge/move"},
		{"write", http.MethodPost, "/api/v1/knowledge-bases/:id/rebuild-index"},
		// Member API Key & Space RBAC management routes (including WIP /me/api-keys/spaces)
		{"key-mgmt", http.MethodGet, "/api/v1/me/api-keys"},
		{"key-mgmt", http.MethodGet, "/api/v1/me/api-keys/spaces"},
		{"key-mgmt", http.MethodPost, "/api/v1/me/api-keys"},
		{"key-mgmt", http.MethodDelete, "/api/v1/me/api-keys/:id"},
		{"space-rbac", http.MethodGet, "/api/v1/knowledge-bases/:id/members"},
		{"space-rbac", http.MethodPost, "/api/v1/knowledge-bases/:id/members"},
		// Admin / system / infra / debug / raw-file routes
		{"admin", http.MethodGet, "/api/v1/system/admin/settings"},
		{"admin", http.MethodGet, "/api/v1/system/admin/users"},
		{"admin", http.MethodPost, "/api/v1/system/admin/tag-dictionary"},
		{"admin", http.MethodGet, "/api/v1/system/admin/auto-tag-llm"},
		// Wave 2 Citation Correction & System Admin Training/Model routes
		{"regulation-training", http.MethodPost, "/api/v1/citation-corrections"},
		{"regulation-training", http.MethodGet, "/api/v1/training/config"},
		{"regulation-training", http.MethodPut, "/api/v1/training/config"},
		{"regulation-training", http.MethodPost, "/api/v1/training/synthesize"},
		{"regulation-training", http.MethodGet, "/api/v1/training/samples"},
		{"regulation-training", http.MethodPatch, "/api/v1/training/samples/:id"},
		{"regulation-training", http.MethodGet, "/api/v1/training/golden-items"},
		{"regulation-training", http.MethodPost, "/api/v1/training/golden-items"},
		{"regulation-training", http.MethodPut, "/api/v1/training/golden-items/:id"},
		{"regulation-training", http.MethodDelete, "/api/v1/training/golden-items/:id"},
		{"regulation-training", http.MethodGet, "/api/v1/training/exports"},
		{"regulation-training", http.MethodPost, "/api/v1/training/exports"},
		{"regulation-training", http.MethodGet, "/api/v1/training/exports/:id/download"},
		{"regulation-training", http.MethodGet, "/api/v1/training/models"},
		{"regulation-training", http.MethodPost, "/api/v1/training/models"},
		{"regulation-training", http.MethodPost, "/api/v1/training/models/:id/evaluate"},
		{"regulation-training", http.MethodPost, "/api/v1/training/models/:id/activate"},
		{"regulation-training", http.MethodPost, "/api/v1/training/models/:id/rollback"},
		// Regulatory Reporting Basis & confidential Source Bank routes (ADR-0009, ADR-0011)
		{"reporting-basis", http.MethodGet, "/api/v1/knowledge-bases/:id/source-bank"},
		{"reporting-basis", http.MethodPut, "/api/v1/knowledge-bases/:id/source-bank"},
		{"reporting-basis", http.MethodGet, "/api/v1/knowledge-bases/:id/basis/tree"},
		{"reporting-basis", http.MethodGet, "/api/v1/knowledge-bases/:id/basis/tables/:tableId"},
		{"reporting-basis", http.MethodGet, "/api/v1/knowledge-bases/:id/basis/tables/:tableId/versions"},
		{"reporting-basis", http.MethodPost, "/api/v1/knowledge-bases/:id/basis/tables/:tableId/drafts"},
		{"reporting-basis", http.MethodPut, "/api/v1/knowledge-bases/:id/basis/drafts/:bbId/segments"},
		{"reporting-basis", http.MethodPut, "/api/v1/knowledge-bases/:id/basis/drafts/:bbId/mappings"},
		{"reporting-basis", http.MethodPost, "/api/v1/knowledge-bases/:id/basis/drafts/:bbId/publish"},
		{"reporting-basis", http.MethodPost, "/api/v1/knowledge-bases/:id/basis/imports"},
		{"reporting-basis", http.MethodGet, "/api/v1/knowledge-bases/:id/basis/imports"},
		{"reporting-basis", http.MethodGet, "/api/v1/knowledge-bases/:id/basis/imports/:jobId"},
		{"reporting-basis", http.MethodPost, "/api/v1/knowledge-bases/:id/basis/imports/:jobId/plan"},
		{"reporting-basis", http.MethodPost, "/api/v1/knowledge-bases/:id/basis/imports/:jobId/apply"},
		{"reporting-basis", http.MethodGet, "/api/v1/knowledge-bases/:id/basis/tables/:tableId/export"},
		{"reporting-basis", http.MethodGet, "/api/v1/knowledge-bases/:id/basis/export"},
		{"reporting-basis", http.MethodGet, "/api/v1/knowledge-bases/:id/basis/search"},
		{"reporting-basis", http.MethodGet, "/api/v1/knowledge-bases/:id/basis/document-summaries"},
		{"system", http.MethodGet, "/api/v1/system/info"},
		{"system", http.MethodGet, "/api/v1/system/capabilities"},
		{"infra", http.MethodGet, "/api/v1/models"},
		{"infra", http.MethodGet, "/api/v1/tenants"},
		{"debug", http.MethodPost, "/api/v1/chunker/preview"},
		{"init", http.MethodGet, "/api/v1/initialization/config/:kbId"},
		{"raw-files", http.MethodGet, "/api/v1/knowledge-bases/:id/files"},
		{"raw-files", http.MethodGet, "/api/v1/files/presigned-preview"},
		{"raw-files", http.MethodGet, "/files"},
	}

	for _, tc := range mustBeRegisteredAndDenied {
		key := normalizeAuditRouteKey(tc.method, tc.path)
		require.True(t, registeredSet[key], "audit invariant broken: %s route %q not registered on NewRouter", tc.category, key)

		for _, headerName := range []string{"Authorization", "X-API-Key"} {
			req := httptest.NewRequest(tc.method, materializeGinRoutePath(tc.path), strings.NewReader("{}"))
			if headerName == "Authorization" {
				req.Header.Set("Authorization", "Bearer "+auditMemberAPIKeyRawToken)
			} else {
				req.Header.Set("X-API-Key", auditMemberAPIKeyRawToken)
			}
			rec := httptest.NewRecorder()
			engine.ServeHTTP(rec, req)
			assert.True(
				t,
				isBlockedByMemberAPIKeyGate(rec),
				"%s route %s via %s must be denied by Member API Key gate (got status=%d body=%s)",
				tc.category,
				key,
				headerName,
				rec.Code,
				rec.Body.String(),
			)
		}
	}
}
