package regulation

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEffectivenessScheduler_RunOnceAndLifecycle(t *testing.T) {
	ctx := context.Background()
	db := newTestRegulationDB(t)
	regRepo := repository.NewRegulationRepository(db)

	dueDate := time.Date(2025, 6, 1, 0, 0, 0, 0, time.UTC)
	futureDate := time.Date(2025, 12, 1, 0, 0, 0, 0, time.UTC)
	notYet := types.EffectivenessNotYetEffective
	dateRule := types.EffectivenessSourceDateRule
	manualSrc := types.EffectivenessSourceManual

	docs := []*types.Knowledge{
		{
			ID:                  "doc-due-auto",
			TenantID:            1,
			KnowledgeBaseID:     "kb-1",
			EffectiveDate:       &dueDate,
			EffectivenessStatus: &notYet,
			EffectivenessSource: &dateRule,
		},
		{
			ID:                  "doc-due-manual",
			TenantID:            1,
			KnowledgeBaseID:     "kb-1",
			EffectiveDate:       &dueDate,
			EffectivenessStatus: &notYet,
			EffectivenessSource: &manualSrc,
		},
		{
			ID:                  "doc-future",
			TenantID:            1,
			KnowledgeBaseID:     "kb-1",
			EffectiveDate:       &futureDate,
			EffectivenessStatus: &notYet,
			EffectivenessSource: &dateRule,
		},
	}
	for _, d := range docs {
		require.NoError(t, db.Create(d).Error)
	}

	fixedToday := time.Date(2025, 6, 15, 0, 0, 0, 0, time.UTC)
	var ticks atomic.Int32
	sched := NewEffectivenessScheduler(
		regRepo,
		WithSweepInterval(15*time.Millisecond),
		WithClock(func() time.Time {
			ticks.Add(1)
			return fixedToday
		}),
	)

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	require.NoError(t, sched.Start(runCtx))
	// Idempotent second Start must not spawn duplicate loops.
	require.NoError(t, sched.Start(runCtx))

	require.Eventually(t, func() bool {
		return ticks.Load() >= 2
	}, time.Second, 10*time.Millisecond)

	sched.StopWithin(time.Second)
	// Idempotent second StopWithin must not block or panic.
	sched.StopWithin(time.Second)

	var autoDoc, manualDoc, futureDoc types.Knowledge
	require.NoError(t, db.First(&autoDoc, "id = ?", "doc-due-auto").Error)
	require.NoError(t, db.First(&manualDoc, "id = ?", "doc-due-manual").Error)
	require.NoError(t, db.First(&futureDoc, "id = ?", "doc-future").Error)

	require.NotNil(t, autoDoc.EffectivenessStatus)
	assert.Equal(t, types.EffectivenessEffective, *autoDoc.EffectivenessStatus)
	require.NotNil(t, autoDoc.EffectivenessSource)
	assert.Equal(t, types.EffectivenessSourceDateRule, *autoDoc.EffectivenessSource)

	require.NotNil(t, manualDoc.EffectivenessStatus)
	assert.Equal(t, types.EffectivenessNotYetEffective, *manualDoc.EffectivenessStatus, "manual status must not be overridden")

	require.NotNil(t, futureDoc.EffectivenessStatus)
	assert.Equal(t, types.EffectivenessNotYetEffective, *futureDoc.EffectivenessStatus, "future doc must stay not_yet_effective")
}
