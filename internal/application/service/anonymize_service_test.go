package service

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

type stubBankNamesRepo struct {
	interfaces.ReportingBasisRepository

	mu      sync.Mutex
	byTen   map[uint64][]string
	calls   atomic.Int32
	onFetch func()
}

func (r *stubBankNamesRepo) ListAllBankNames(_ context.Context, tenantID uint64) ([]string, error) {
	r.calls.Add(1)
	if r.onFetch != nil {
		r.onFetch()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	src := r.byTen[tenantID]
	out := make([]string, len(src))
	copy(out, src)
	return out, nil
}

func TestAnonymizeServiceCacheInvalidationAndIsolation(t *testing.T) {
	repo := &stubBankNamesRepo{
		byTen: map[uint64][]string{
			1: {"示例商业银行", "示例银行"},
			2: {"示范农商银行"},
		},
	}
	svc := NewAnonymizeService(repo)

	ctx1 := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(1))
	ctx2 := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(2))

	// First call hits repo; second call hits cache.
	if got := svc.ScrubText(ctx1, "来自示例商业银行的口径"); got != "来自某银行的口径" {
		t.Fatalf("ScrubText(tenant 1) = %q", got)
	}
	if got := svc.ScrubText(ctx1, "示例银行和示范农商银行"); got != "某银行和示范农商银行" {
		t.Fatalf("tenant 1 should not mask tenant 2 name, got %q", got)
	}
	if repo.calls.Load() != 1 {
		t.Fatalf("expected 1 repo call for tenant 1 cache hit, got %d", repo.calls.Load())
	}

	// Tenant 2 is cached independently.
	sf2, err := svc.NewStreamFilter(ctx2)
	if err != nil {
		t.Fatalf("NewStreamFilter(tenant 2) err: %v", err)
	}
	out2 := sf2.Push("s", "来自示范农") + sf2.Push("s", "商银行") + sf2.Flush("s")
	if out2 != "来自某银行" {
		t.Fatalf("tenant 2 stream filter = %q, want 来自某银行", out2)
	}
	if repo.calls.Load() != 2 {
		t.Fatalf("expected 2 repo calls across two tenants, got %d", repo.calls.Load())
	}

	// Update tenant 1 bank names and invalidate tenant 1 ONLY.
	repo.mu.Lock()
	repo.byTen[1] = []string{"示例商业银行", "示例银行", "示例农商"}
	repo.mu.Unlock()
	svc.InvalidateTenant(1)

	if got := svc.ScrubText(ctx1, "示例农商账户"); got != "某银行账户" {
		t.Fatalf("after invalidation expected 示例农商 scrubbed, got %q", got)
	}
	if repo.calls.Load() != 3 {
		t.Fatalf("expected 3 repo calls after invalidating tenant 1, got %d", repo.calls.Load())
	}

	// Tenant 2 cache remained warm.
	if got := svc.ScrubText(ctx2, "示范农商银行"); got != "某银行" {
		t.Fatalf("tenant 2 scrub = %q", got)
	}
	if repo.calls.Load() != 3 {
		t.Fatalf("tenant 2 should still be cached (3 calls), got %d", repo.calls.Load())
	}

	// Missing tenant context returns empty no-op Denylist without calling repo.
	dlEmpty, err := svc.Denylist(context.Background())
	if err != nil || !dlEmpty.IsEmpty() {
		t.Fatalf("expected empty denylist without tenant, got dl=%v err=%v", dlEmpty, err)
	}
	if repo.calls.Load() != 3 {
		t.Fatalf("expected no repo call without tenant, got %d", repo.calls.Load())
	}
}

func TestAnonymizeServiceInvalidationDuringInFlightLoadDoesNotCacheStale(t *testing.T) {
	var svc interfaces.AnonymizeService
	var invalidated atomic.Bool
	repo := &stubBankNamesRepo{
		byTen: map[uint64][]string{
			1: {"旧示例银行"},
		},
	}
	repo.onFetch = func() {
		if invalidated.CompareAndSwap(false, true) {
			repo.mu.Lock()
			repo.byTen[1] = []string{"新示例银行"}
			repo.mu.Unlock()
			svc.InvalidateTenant(1)
		}
	}
	svc = NewAnonymizeService(repo)
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(1))

	// First load saw stale "旧示例银行", but InvalidateTenant bumped gen in-flight,
	// so stale value must NOT stick in cache.
	_, err := svc.Denylist(ctx)
	if err != nil {
		t.Fatalf("first Denylist err: %v", err)
	}
	if got := svc.ScrubText(ctx, "新示例银行"); got != "某银行" {
		t.Fatalf("stale value leaked into cache; got %q, want 某银行", got)
	}
}
