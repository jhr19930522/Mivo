package types

import (
	"fmt"
	"strings"

	"github.com/robfig/cron/v3"
)

// IndexScheduleMode controls how newly uploaded Documents in a Space are
// dispatched to the asynchronous parsing/indexing pipeline (ADR-0006, Issue #5).
type IndexScheduleMode string

const (
	// IndexScheduleModeRealtime dispatches indexing immediately upon upload (default).
	IndexScheduleModeRealtime IndexScheduleMode = "realtime"
	// IndexScheduleModeCron keeps uploaded Documents in pending_index until the
	// Space's scheduled Cron batch window opens.
	IndexScheduleModeCron IndexScheduleMode = "cron"

	// DefaultIndexScheduleMode is applied whenever a Space does not specify a mode.
	DefaultIndexScheduleMode = IndexScheduleModeRealtime

	// MivoEmbeddingDimension locks Mivo Phase 1 corpus embeddings to BAAI/bge-m3
	// (1024-dim, FP16) for zero-re-embedding migration across hardware upgrades (ADR-0006).
	MivoEmbeddingDimension = 1024
)

// IndexScheduleCronParser accepts standard 5-field Unix cron expressions
// (e.g. "0 2 * * *"), optional 6-field expressions with seconds ("0 0 2 * * *"),
// and standard descriptors ("@daily", "@hourly", "@every 30m").
var IndexScheduleCronParser = cron.NewParser(
	cron.SecondOptional | cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow | cron.Descriptor,
)

// IsValid reports whether m is a recognized Mivo indexing schedule mode.
func (m IndexScheduleMode) IsValid() bool {
	return m == IndexScheduleModeRealtime || m == IndexScheduleModeCron
}

// NormalizeIndexScheduleMode trims, lowercases, and defaults empty values to realtime.
func NormalizeIndexScheduleMode(raw IndexScheduleMode) IndexScheduleMode {
	normalized := IndexScheduleMode(strings.ToLower(strings.TrimSpace(string(raw))))
	if normalized == "" {
		return DefaultIndexScheduleMode
	}
	return normalized
}

// ValidateIndexSchedule verifies that the Space's indexing schedule mode and
// Cron expression form a valid configuration.
func ValidateIndexSchedule(mode IndexScheduleMode, cronExpr string) error {
	normalized := NormalizeIndexScheduleMode(mode)
	if !normalized.IsValid() {
		return fmt.Errorf("invalid index_schedule_mode %q: must be realtime or cron", mode)
	}
	expr := strings.TrimSpace(cronExpr)
	if normalized == IndexScheduleModeCron {
		if expr == "" {
			return fmt.Errorf("index_cron_expr is required when index_schedule_mode is cron")
		}
		if _, err := IndexScheduleCronParser.Parse(expr); err != nil {
			return fmt.Errorf("invalid index_cron_expr %q: %w", expr, err)
		}
		return nil
	}
	if expr != "" {
		if _, err := IndexScheduleCronParser.Parse(expr); err != nil {
			return fmt.Errorf("invalid index_cron_expr %q: %w", expr, err)
		}
	}
	return nil
}

// ValidateEmbeddingDimension enforces Mivo's 1024-dim BAAI/bge-m3 vector
// compatibility lock whenever a model declares an explicit embedding dimension.
func ValidateEmbeddingDimension(dim int) error {
	if dim > 0 && dim != MivoEmbeddingDimension {
		return fmt.Errorf(
			"embedding model dimension %d is incompatible with Mivo's locked %d-dim vector index (BAAI/bge-m3)",
			dim, MivoEmbeddingDimension,
		)
	}
	return nil
}
