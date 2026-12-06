package regulation

import (
	"context"
	"sync"
	"time"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/runtime"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

const (
	// DefaultEffectivenessSweepInterval runs the date-rule transition sweep once per day.
	DefaultEffectivenessSweepInterval = 24 * time.Hour
	defaultEffectivenessSweepTimeout  = 30 * time.Second
)

// SchedulerOption customizes EffectivenessScheduler for production or tests.
type SchedulerOption func(*EffectivenessScheduler)

// WithSweepInterval overrides the ticker interval (must be > 0).
func WithSweepInterval(d time.Duration) SchedulerOption {
	return func(s *EffectivenessScheduler) {
		if d > 0 {
			s.interval = d
		}
	}
}

// WithClock injects a deterministic clock for tests.
func WithClock(fn func() time.Time) SchedulerOption {
	return func(s *EffectivenessScheduler) {
		if fn != nil {
			s.now = fn
		}
	}
}

// WithRunOnStart controls whether Start executes an immediate sweep before
// waiting for the first ticker interval. Defaults to true.
func WithRunOnStart(run bool) SchedulerOption {
	return func(s *EffectivenessScheduler) {
		s.runOnStart = run
	}
}

// EffectivenessScheduler runs a lightweight background ticker that promotes
// non-manual regulation Documents whose effective_date <= today from
// not_yet_effective to effective (GLOSSARY.md: Effectiveness Status).
type EffectivenessScheduler struct {
	regRepo    interfaces.RegulationRepository
	interval   time.Duration
	now        func() time.Time
	runOnStart bool

	mu      sync.Mutex
	started bool
	cancel  context.CancelFunc
	done    chan struct{}
}

// NewEffectivenessScheduler constructs an EffectivenessScheduler.
func NewEffectivenessScheduler(
	regRepo interfaces.RegulationRepository,
	opts ...SchedulerOption,
) *EffectivenessScheduler {
	s := &EffectivenessScheduler{
		regRepo:    regRepo,
		interval:   DefaultEffectivenessSweepInterval,
		now:        time.Now,
		runOnStart: true,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	return s
}

// RunOnce executes a single TransitionDueNotYetEffective pass against the
// current clock timestamp.
func (s *EffectivenessScheduler) RunOnce(ctx context.Context) (int64, error) {
	if s == nil || s.regRepo == nil {
		return 0, nil
	}
	today := s.now()
	n, err := s.regRepo.TransitionDueNotYetEffective(ctx, today)
	if err != nil {
		return 0, err
	}
	if n > 0 {
		logger.Infof(ctx, "[RegulationScheduler] promoted %d due not_yet_effective document(s) to effective", n)
	}
	return n, nil
}

// Start launches the background daily effectiveness transition loop. Idempotent.
// The loop stops cleanly when ctx is cancelled or Stop / StopWithin is called.
func (s *EffectivenessScheduler) Start(ctx context.Context) error {
	if s == nil || s.regRepo == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.started {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	s.cancel = cancel
	s.done = done
	s.started = true

	go s.loop(runCtx, done)
	logger.Infof(ctx, "[RegulationScheduler] started daily effectiveness transition scheduler (interval=%s)", s.interval)
	return nil
}

func (s *EffectivenessScheduler) loop(ctx context.Context, done chan struct{}) {
	defer close(done)
	if s.runOnStart {
		s.sweep(ctx)
	}
	ticker := time.NewTicker(s.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.sweep(ctx)
		}
	}
}

func (s *EffectivenessScheduler) sweep(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	sweepCtx, cancel := context.WithTimeout(ctx, defaultEffectivenessSweepTimeout)
	defer cancel()
	if _, err := s.RunOnce(sweepCtx); err != nil && sweepCtx.Err() == nil {
		logger.Warnf(ctx, "[RegulationScheduler] transition sweep failed: %v", err)
	}
}

// Stop cancels the scheduler loop and waits up to 5 seconds for clean exit.
func (s *EffectivenessScheduler) Stop() {
	s.StopWithin(5 * time.Second)
}

// StopWithin cancels the scheduler loop and waits up to timeout for exit,
// mirroring indexscheduler.Scheduler.StopWithin.
func (s *EffectivenessScheduler) StopWithin(timeout time.Duration) {
	if s == nil {
		return
	}
	s.mu.Lock()
	if !s.started {
		s.mu.Unlock()
		return
	}
	cancel := s.cancel
	done := s.done
	s.started = false
	s.cancel = nil
	s.done = nil
	s.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if done != nil && !runtime.WaitFor(done, timeout) {
		logger.Warnf(context.Background(),
			"[RegulationScheduler] in-flight transition sweep still running after %s; continuing shutdown", timeout)
	}
}
