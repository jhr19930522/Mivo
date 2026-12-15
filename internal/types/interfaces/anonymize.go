package interfaces

import (
	"context"

	"github.com/Tencent/WeKnora/internal/anonymize"
)

// AnonymizeService resolves per-tenant Source Bank denylists and request-scoped
// streaming filters for ADR-0009 Line 2 output defense.
type AnonymizeService interface {
	// Denylist returns the active Source Bank Denylist for the tenant in ctx.
	// Implementations return an empty (non-nil) Denylist when no Source Banks
	// are registered for that tenant.
	Denylist(ctx context.Context) (*anonymize.Denylist, error)

	// NewStreamFilter creates a fresh per-request StreamFilter backed by the
	// tenant's active Source Bank Denylist.
	NewStreamFilter(ctx context.Context) (*anonymize.StreamFilter, error)

	// ScrubText applies the tenant's active Source Bank Denylist to text.
	ScrubText(ctx context.Context, text string) string

	// InvalidateTenant evicts cached Denylist state for tenantID immediately
	// after any Source Bank create/update/delete.
	InvalidateTenant(tenantID uint64)
}
