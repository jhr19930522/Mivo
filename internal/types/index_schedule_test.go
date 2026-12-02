package types

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidateIndexSchedule(t *testing.T) {
	t.Run("default empty mode normalizes to realtime", func(t *testing.T) {
		assert.Equal(t, IndexScheduleModeRealtime, NormalizeIndexScheduleMode(""))
		assert.NoError(t, ValidateIndexSchedule("", ""))
		assert.NoError(t, ValidateIndexSchedule(IndexScheduleModeRealtime, ""))
	})

	t.Run("valid cron expressions accepted in cron mode", func(t *testing.T) {
		for _, expr := range []string{
			"0 2 * * *",
			"*/15 * * * *",
			"0 0 2 * * *",
			"@daily",
			"@hourly",
		} {
			assert.NoError(t, ValidateIndexSchedule(IndexScheduleModeCron, expr), "expr=%q", expr)
		}
	})

	t.Run("cron mode rejects empty or invalid cron expressions", func(t *testing.T) {
		assert.Error(t, ValidateIndexSchedule(IndexScheduleModeCron, ""))
		assert.Error(t, ValidateIndexSchedule(IndexScheduleModeCron, "   "))
		assert.Error(t, ValidateIndexSchedule(IndexScheduleModeCron, "not-a-cron"))
		assert.Error(t, ValidateIndexSchedule(IndexScheduleModeCron, "99 * * * *"))
	})

	t.Run("unknown schedule mode rejected", func(t *testing.T) {
		assert.Error(t, ValidateIndexSchedule(IndexScheduleMode("batch"), "0 2 * * *"))
	})
}

func TestKnowledgeBaseEnsureDefaultsIndexSchedule(t *testing.T) {
	kb := &KnowledgeBase{Name: "Engineering Space"}
	kb.EnsureDefaults()
	assert.Equal(t, IndexScheduleModeRealtime, kb.IndexScheduleMode)
	assert.False(t, kb.IsCronIndexScheduled())

	cronKB := &KnowledgeBase{
		Name:              "Archive Space",
		IndexScheduleMode: IndexScheduleModeCron,
		IndexCronExpr:     "0 2 * * *",
	}
	cronKB.EnsureDefaults()
	assert.Equal(t, IndexScheduleModeCron, cronKB.IndexScheduleMode)
	assert.True(t, cronKB.IsCronIndexScheduled())
}

func TestMivoIndexParseStatusHelpers(t *testing.T) {
	assert.True(t, IsPendingParseStatus(ParseStatusPending))
	assert.True(t, IsPendingParseStatus(ParseStatusPendingIndex))
	assert.False(t, IsPendingParseStatus(ParseStatusCompleted))

	assert.True(t, IsFailedParseStatus(ParseStatusFailed))
	assert.True(t, IsFailedParseStatus(ParseStatusFailedIndex))
	assert.False(t, IsFailedParseStatus(ParseStatusCompleted))

	assert.True(t, IsInFlightParseStatus(ParseStatusPendingIndex))
	assert.True(t, IsInFlightParseStatus(ParseStatusProcessing))
	assert.False(t, IsInFlightParseStatus(ParseStatusFailedIndex))

	fileDoc := &Knowledge{Type: "file", ParseStatus: ParseStatusPendingIndex}
	assert.Equal(t, ParseStatusPendingIndex, PendingParseStatusFor(fileDoc))
	assert.Equal(t, ParseStatusFailedIndex, FailedParseStatusFor(fileDoc))

	legacyDoc := &Knowledge{Type: "manual", ParseStatus: ParseStatusProcessing}
	assert.Equal(t, ParseStatusPending, PendingParseStatusFor(legacyDoc))
	assert.Equal(t, ParseStatusFailed, FailedParseStatusFor(legacyDoc))
}

func TestValidateEmbeddingDimensionLock(t *testing.T) {
	require.NoError(t, ValidateEmbeddingDimension(0))
	require.NoError(t, ValidateEmbeddingDimension(MivoEmbeddingDimension))
	assert.Equal(t, 1024, MivoEmbeddingDimension)

	for _, bad := range []int{384, 768, 1536, 3072} {
		err := ValidateEmbeddingDimension(bad)
		require.Error(t, err, "dimension %d must be rejected to protect 1024-dim vector compatibility", bad)
		assert.Contains(t, err.Error(), "1024")
	}
}
