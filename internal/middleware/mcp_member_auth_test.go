package middleware

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sort"
	"testing"

	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
)

type fakeMemberAPIKeyService struct {
	interfaces.MemberAPIKeyService
	keys map[string]*types.MemberAPIKey
}

func (f *fakeMemberAPIKeyService) AuthenticateMemberAPIKey(_ context.Context, rawKey string) (*types.MemberAPIKey, error) {
	if f == nil {
		return nil, errors.New("not configured")
	}
	key, ok := f.keys[rawKey]
	if !ok || key == nil {
		return nil, errors.New("invalid api key")
	}
	return key, nil
}

type fakeMemberMCPUserService struct {
	interfaces.UserService
	users map[string]*types.User
}

func (f *fakeMemberMCPUserService) GetUserByID(_ context.Context, id string) (*types.User, error) {
	u, ok := f.users[id]
	if !ok || u == nil {
		return nil, errors.New("user not found")
	}
	return u, nil
}

type fakeMemberMCPTenantService struct {
	interfaces.TenantService
	tenants map[uint64]*types.Tenant
}

func (f *fakeMemberMCPTenantService) GetTenantByID(_ context.Context, id uint64) (*types.Tenant, error) {
	t, ok := f.tenants[id]
	if !ok || t == nil {
		return nil, errors.New("tenant not found")
	}
	return t, nil
}

type fakeMemberMCPTenantMemberService struct {
	interfaces.TenantMemberService
	members     map[string]*types.TenantMember
	membersList map[string][]*types.TenantMember
}

func (f *fakeMemberMCPTenantMemberService) GetMembership(_ context.Context, userID string, tenantID uint64) (*types.TenantMember, error) {
	if list, ok := f.membersList[userID]; ok {
		for _, m := range list {
			if m != nil && m.TenantID == tenantID {
				return m, nil
			}
		}
		return nil, errors.New("member not found")
	}
	m, ok := f.members[userID]
	if !ok || m == nil || m.TenantID != tenantID {
		return nil, errors.New("member not found")
	}
	return m, nil
}

func (f *fakeMemberMCPTenantMemberService) ListByUser(_ context.Context, userID string) ([]*types.TenantMember, error) {
	if list, ok := f.membersList[userID]; ok {
		return list, nil
	}
	if m, ok := f.members[userID]; ok && m != nil {
		return []*types.TenantMember{m}, nil
	}
	return []*types.TenantMember{}, nil
}

func (f *fakeMemberMCPTenantMemberService) HasAnyMembers(_ context.Context, tenantID uint64) (bool, error) {
	for _, list := range f.membersList {
		for _, m := range list {
			if m != nil && m.TenantID == tenantID {
				return true, nil
			}
		}
	}
	for _, m := range f.members {
		if m != nil && m.TenantID == tenantID {
			return true, nil
		}
	}
	return false, nil
}

func newMemberMCPAuthTestEngine(
	keySvc interfaces.MemberAPIKeyService,
	userSvc interfaces.UserService,
	tenantSvc interfaces.TenantService,
	memberSvc interfaces.TenantMemberService,
	capture *map[string]any,
) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.ContextWithFallback = true
	enabled := true
	cfg := &config.Config{Tenant: &config.TenantConfig{EnableRBAC: &enabled}}
	r.POST("/mcp", MemberAPIKeyMCPAuth(keySvc, userSvc, tenantSvc, memberSvc, cfg), func(c *gin.Context) {
		ctx := c.Request.Context()
		ep, _ := MCPEndpointFromContext(ctx)
		memberScope, hasMemberScope := types.MemberAPIKeyScopeFromContext(ctx)
		_, hasTenantAPIKeyScope := types.TenantAPIKeyScopeFromContext(ctx)
		tenantID, _ := types.TenantIDFromContext(ctx)
		userID, _ := types.UserIDFromContext(ctx)
		principal, _ := types.PrincipalFromContext(ctx)
		*capture = map[string]any{
			"endpoint":            ep,
			"memberScope":         memberScope,
			"hasMemberScope":      hasMemberScope,
			"hasTenantAPIKeyScope": hasTenantAPIKeyScope,
			"tenantID":            tenantID,
			"userID":              userID,
			"caller":              types.CallerFromContext(ctx),
			"principal":           principal,
			"authSource":          types.PrincipalAuthSourceFromContext(ctx),
		}
		c.Status(http.StatusNoContent)
	})
	return r
}

func TestMemberAPIKeyMCPAuthHydratesMemberScopeAndReadOnlyPhase1Endpoint(t *testing.T) {
	keySvc := &fakeMemberAPIKeyService{
		keys: map[string]*types.MemberAPIKey{
			"mvk_valid_alice": {
				ID: 7, TenantID: 42, UserID: "alice", Name: "Antigravity Agent", KeyPrefix: "mvk_valid_al",
			},
		},
	}
	userSvc := &fakeMemberMCPUserService{
		users: map[string]*types.User{
			"alice": {ID: "alice", Username: "Alice", Email: "alice@mivo.test", TenantID: 42, IsActive: true},
		},
	}
	tenantSvc := &fakeMemberMCPTenantService{
		tenants: map[uint64]*types.Tenant{42: {ID: 42, Name: "Mivo Corp", Status: "active"}},
	}
	memberSvc := &fakeMemberMCPTenantMemberService{
		members: map[string]*types.TenantMember{
			"alice": {TenantID: 42, UserID: "alice", Role: types.TenantRoleContributor, Status: types.TenantMemberStatusActive},
		},
	}

	var captured map[string]any
	r := newMemberMCPAuthTestEngine(keySvc, userSvc, tenantSvc, memberSvc, &captured)

	req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	req.Header.Set("Authorization", "Bearer mvk_valid_alice")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusNoContent {
		t.Fatalf("status = %d body = %s", w.Code, w.Body.String())
	}
	if got, _ := captured["hasMemberScope"].(bool); !got {
		t.Fatal("expected MemberAPIKeyScope on request context")
	}
	if got, _ := captured["hasTenantAPIKeyScope"].(bool); got {
		t.Fatal("must NOT attach TenantAPIKeyScope (which would bypass Space membership checks in ResolveKB)")
	}
	scope := captured["memberScope"].(types.MemberAPIKeyScope)
	if scope.KeyID != 7 || scope.TenantID != 42 || scope.UserID != "alice" || scope.Name != "Antigravity Agent" {
		t.Fatalf("unexpected member scope: %+v", scope)
	}
	if got, _ := captured["tenantID"].(uint64); got != 42 {
		t.Fatalf("tenantID = %v, want 42", got)
	}
	if got, _ := captured["userID"].(string); got != "alice" {
		t.Fatalf("userID = %q, want alice", got)
	}
	caller := captured["caller"].(types.Caller)
	if caller.TenantID != 42 || caller.UserID != "alice" || caller.Role != types.TenantRoleViewer {
		t.Fatalf("unexpected caller: %+v", caller)
	}
	principal := captured["principal"].(types.Principal)
	if principal.Type != types.PrincipalMemberAPIKey || principal.ID != "alice:7" {
		t.Fatalf("unexpected principal: %+v", principal)
	}
	if got, _ := captured["authSource"].(string); got != types.AuthSourceMemberAPIKey {
		t.Fatalf("authSource = %q, want %q", got, types.AuthSourceMemberAPIKey)
	}

	ep, _ := captured["endpoint"].(*types.MCPEndpoint)
	if ep == nil || !ep.Enabled || ep.TenantID != 42 {
		t.Fatalf("unexpected synthesized endpoint: %+v", ep)
	}
	gotTools := append([]string(nil), ep.Tools...)
	sort.Strings(gotTools)
	wantTools := []string{
		types.MCPEndpointToolGrepChunks,
		types.MCPEndpointToolListDocuments,
		types.MCPEndpointToolListSpaces,
		types.MCPEndpointToolReadDocument,
		types.MCPEndpointToolSearchKnowledge,
	}
	if len(gotTools) != len(wantTools) {
		t.Fatalf("tools = %v, want %v", gotTools, wantTools)
	}
	for i := range wantTools {
		if gotTools[i] != wantTools[i] {
			t.Fatalf("tool[%d] = %q, want %q", i, gotTools[i], wantTools[i])
		}
	}
}

func TestMemberAPIKeyMCPAuthRejectsInvalidRevokedExpiredOrInactive(t *testing.T) {
	keySvc := &fakeMemberAPIKeyService{
		keys: map[string]*types.MemberAPIKey{
			"mvk_inactive_user": {ID: 8, TenantID: 42, UserID: "disabled-user", Name: "Key"},
			"mvk_inactive_ws":   {ID: 9, TenantID: 99, UserID: "alice", Name: "Key"},
			"mvk_non_member":    {ID: 10, TenantID: 42, UserID: "outsider", Name: "Key"},
		},
	}
	userSvc := &fakeMemberMCPUserService{
		users: map[string]*types.User{
			"alice":         {ID: "alice", TenantID: 42, IsActive: true},
			"disabled-user": {ID: "disabled-user", TenantID: 42, IsActive: false},
			"outsider":      {ID: "outsider", TenantID: 42, IsActive: true},
		},
	}
	tenantSvc := &fakeMemberMCPTenantService{
		tenants: map[uint64]*types.Tenant{
			42: {ID: 42, Status: "active"},
			99: {ID: 99, Status: "disabled"},
		},
	}
	memberSvc := &fakeMemberMCPTenantMemberService{
		members: map[string]*types.TenantMember{
			"alice":         {TenantID: 42, UserID: "alice", Role: types.TenantRoleViewer, Status: types.TenantMemberStatusActive},
			"alice-99":      {TenantID: 99, UserID: "alice-99", Role: types.TenantRoleViewer, Status: types.TenantMemberStatusActive},
			"alice-100":     {TenantID: 100, UserID: "alice-100", Role: types.TenantRoleViewer, Status: types.TenantMemberStatusActive},
		},
	}

	var captured map[string]any
	r := newMemberMCPAuthTestEngine(keySvc, userSvc, tenantSvc, memberSvc, &captured)

	cases := []struct {
		name   string
		target string
		header string
		want   int
	}{
		{"missing authorization header", "/mcp", "", http.StatusUnauthorized},
		{"query token rejected", "/mcp?token=mvk_valid_alice", "", http.StatusUnauthorized},
		{"wrong scheme", "/mcp", "Basic abc123", http.StatusUnauthorized},
		{"empty bearer token", "/mcp", "Bearer   ", http.StatusUnauthorized},
		{"unknown or revoked key", "/mcp", "Bearer mvk_revoked_or_expired", http.StatusUnauthorized},
		{"inactive owner user", "/mcp", "Bearer mvk_inactive_user", http.StatusUnauthorized},
		{"inactive workspace", "/mcp", "Bearer mvk_inactive_ws", http.StatusForbidden},
		{"removed workspace member", "/mcp", "Bearer mvk_non_member", http.StatusForbidden},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, tc.target, nil)
			if tc.header != "" {
				req.Header.Set("Authorization", tc.header)
			}
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			if w.Code != tc.want {
				t.Fatalf("status = %d, want %d (body: %s)", w.Code, tc.want, w.Body.String())
			}
			if tc.want == http.StatusUnauthorized && w.Header().Get("WWW-Authenticate") == "" {
				t.Fatal("expected WWW-Authenticate header on 401 response")
			}
		})
	}
}

func TestRESTMemberAPIKeyAuthEnforcesIdenticalInactiveTenantAndUserChecks(t *testing.T) {
	keySvc := &fakeMemberAPIKeyService{
		keys: map[string]*types.MemberAPIKey{
			"mvk_active_alice":  {ID: 1, TenantID: 42, UserID: "alice", Name: "Active"},
			"mvk_inactive_user": {ID: 2, TenantID: 42, UserID: "disabled-user", Name: "Inactive User"},
			"mvk_disabled_ws":   {ID: 3, TenantID: 99, UserID: "alice-99", Name: "Disabled WS"},
			"mvk_inactive_ws":   {ID: 4, TenantID: 100, UserID: "alice-100", Name: "Inactive WS"},
			"mvk_non_member":    {ID: 5, TenantID: 42, UserID: "outsider", Name: "Non Member"},
		},
	}
	userSvc := &fakeMemberMCPUserService{
		users: map[string]*types.User{
			"alice":         {ID: "alice", TenantID: 42, IsActive: true},
			"alice-99":      {ID: "alice-99", TenantID: 99, IsActive: true},
			"alice-100":     {ID: "alice-100", TenantID: 100, IsActive: true},
			"disabled-user": {ID: "disabled-user", TenantID: 42, IsActive: false},
			"outsider":      {ID: "outsider", TenantID: 42, IsActive: true},
		},
	}
	tenantSvc := &fakeMemberMCPTenantService{
		tenants: map[uint64]*types.Tenant{
			42:  {ID: 42, Status: "active"},
			99:  {ID: 99, Status: "disabled"},
			100: {ID: 100, Status: "inactive"},
		},
	}
	memberSvc := &fakeMemberMCPTenantMemberService{
		members: map[string]*types.TenantMember{
			"alice":         {TenantID: 42, UserID: "alice", Role: types.TenantRoleViewer, Status: types.TenantMemberStatusActive},
			"alice-99":      {TenantID: 99, UserID: "alice-99", Role: types.TenantRoleViewer, Status: types.TenantMemberStatusActive},
			"alice-100":     {TenantID: 100, UserID: "alice-100", Role: types.TenantRoleViewer, Status: types.TenantMemberStatusActive},
		},
	}

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.ContextWithFallback = true
	enabled := true
	cfg := &config.Config{Tenant: &config.TenantConfig{EnableRBAC: &enabled}}
	r.Use(AuthWithMemberAPIKeys(tenantSvc, userSvc, memberSvc, nil, keySvc, cfg))
	r.GET("/api/v1/knowledge-bases", func(c *gin.Context) {
		c.Status(http.StatusOK)
	})

	cases := []struct {
		name   string
		header string
		value  string
		want   int
	}{
		{"active member key via Bearer", "Authorization", "Bearer mvk_active_alice", http.StatusOK},
		{"active member key via X-API-Key", "X-API-Key", "mvk_active_alice", http.StatusOK},
		{"inactive owner user rejected 401", "Authorization", "Bearer mvk_inactive_user", http.StatusUnauthorized},
		{"disabled workspace rejected 403", "Authorization", "Bearer mvk_disabled_ws", http.StatusForbidden},
		{"inactive workspace rejected 403", "X-API-Key", "mvk_inactive_ws", http.StatusForbidden},
		{"removed workspace member rejected 403", "Authorization", "Bearer mvk_non_member", http.StatusForbidden},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/v1/knowledge-bases", nil)
			req.Header.Set(tc.header, tc.value)
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			if w.Code != tc.want {
				t.Fatalf("status = %d, want %d (body: %s)", w.Code, tc.want, w.Body.String())
			}
		})
	}
}
