package service

import (
	"context"
	"sync"

	"github.com/Tencent/WeKnora/internal/anonymize"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// anonymizeService caches per-tenant Source Bank denylists in memory and
// evicts a tenant's entry immediately whenever Source Bank metadata changes
// (ADR-0009 Line 2).
type anonymizeService struct {
	basisRepo interfaces.ReportingBasisRepository

	mu    sync.RWMutex
	cache map[uint64]*anonymize.Denylist
	gen   map[uint64]uint64
}

// NewAnonymizeService constructs a tenant-cached AnonymizeService backed by basisRepo.
func NewAnonymizeService(basisRepo interfaces.ReportingBasisRepository) interfaces.AnonymizeService {
	return &anonymizeService{
		basisRepo: basisRepo,
		cache:     make(map[uint64]*anonymize.Denylist),
		gen:       make(map[uint64]uint64),
	}
}

func resolveAnonymizeTenantID(ctx context.Context) uint64 {
	if ctx == nil {
		return 0
	}
	if tenantID, ok := types.TenantIDFromContext(ctx); ok && tenantID > 0 {
		return tenantID
	}
	if caller := types.CallerFromContext(ctx); caller.TenantID > 0 {
		return caller.TenantID
	}
	return 0
}

// Denylist returns the active Source Bank Denylist for the tenant in ctx.
func (s *anonymizeService) Denylist(ctx context.Context) (*anonymize.Denylist, error) {
	if s == nil || s.basisRepo == nil {
		return anonymize.NewDenylist(nil), nil
	}
	tenantID := resolveAnonymizeTenantID(ctx)
	if tenantID == 0 {
		return anonymize.NewDenylist(nil), nil
	}

	s.mu.RLock()
	if dl, ok := s.cache[tenantID]; ok {
		s.mu.RUnlock()
		return dl, nil
	}
	loadGen := s.gen[tenantID]
	s.mu.RUnlock()

	names, err := s.basisRepo.ListAllBankNames(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	dl := anonymize.NewDenylist(names)

	// Guard against stale repopulation if InvalidateTenant ran while DB read was in flight.
	s.mu.Lock()
	if s.gen[tenantID] == loadGen {
		s.cache[tenantID] = dl
	}
	s.mu.Unlock()

	return dl, nil
}

// NewStreamFilter creates a request-scoped StreamFilter backed by the tenant's Denylist.
func (s *anonymizeService) NewStreamFilter(ctx context.Context) (*anonymize.StreamFilter, error) {
	dl, err := s.Denylist(ctx)
	if err != nil {
		return nil, err
	}
	return anonymize.NewStreamFilter(dl), nil
}

// ScrubText applies the tenant's active Source Bank Denylist to text.
func (s *anonymizeService) ScrubText(ctx context.Context, text string) string {
	if text == "" || s == nil {
		return text
	}
	dl, err := s.Denylist(ctx)
	if err != nil {
		logger.Warnf(ctx, "[AnonymizeService] failed to load denylist for ScrubText: %v", err)
		return text
	}
	return dl.Filter(text)
}

// InvalidateTenant immediately evicts the cached Denylist for tenantID.
func (s *anonymizeService) InvalidateTenant(tenantID uint64) {
	if s == nil || tenantID == 0 {
		return
	}
	s.mu.Lock()
	s.gen[tenantID]++
	delete(s.cache, tenantID)
	s.mu.Unlock()
}
