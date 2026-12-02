// Package indexscheduler implements Mivo's per-Space Cron batch indexing
// scheduler, Housekeeping Sweep A exclusion for Cron-scheduled Documents, and
// bounded background auto-retry for transient indexing failures (ADR-0006, Issue #5).
package indexscheduler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/runtime"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/hibiken/asynq"
	"github.com/robfig/cron/v3"
	"gorm.io/gorm"
)

const (
	// MetadataKeyAutoRetryCount tracks bounded background retry attempts in knowledge.metadata.
	MetadataKeyAutoRetryCount = "mivo_auto_retry_count"
	// MetadataKeyLastAutoRetryAt records the RFC3339 timestamp of the most recent background retry.
	MetadataKeyLastAutoRetryAt = "mivo_last_auto_retry_at"

	// DefaultMaxAutoRetries caps automatic background retries for transient indexing failures.
	DefaultMaxAutoRetries = 3
	// DefaultAutoRetryCooldown waits before automatically retrying a failed_index Document.
	DefaultAutoRetryCooldown = 5 * time.Minute
	// defaultDocumentProcessTimeout mirrors service.defaultDocumentProcessTimeout.
	defaultDocumentProcessTimeout = 2 * time.Hour
)

// RetryPolicy bounds background transient-failure auto-retry behavior.
type RetryPolicy struct {
	MaxRetries int
	Cooldown   time.Duration
}

// DefaultRetryPolicy returns the production retry bounds.
func DefaultRetryPolicy() RetryPolicy {
	return RetryPolicy{
		MaxRetries: DefaultMaxAutoRetries,
		Cooldown:   DefaultAutoRetryCooldown,
	}
}

// Scheduler dispatches pending_index Documents for Spaces configured in cron
// indexing schedule mode when their configured Cron window opens.
type Scheduler struct {
	db        *gorm.DB
	cfg       *config.Config
	enqueuer  interfaces.TaskEnqueuer
	inspector interfaces.TaskInspector
	cron      *cron.Cron

	mu      sync.Mutex
	started bool
}

// NewScheduler constructs a Space Cron indexing scheduler. Call Start during
// application bootstrap to begin minute-level Cron window evaluation.
func NewScheduler(
	db *gorm.DB,
	cfg *config.Config,
	enqueuer interfaces.TaskEnqueuer,
	inspector interfaces.TaskInspector,
) *Scheduler {
	return &Scheduler{
		db:        db,
		cfg:       cfg,
		enqueuer:  enqueuer,
		inspector: inspector,
		cron: cron.New(cron.WithSeconds(), cron.WithChain(
			cron.Recover(cron.DefaultLogger),
			cron.SkipIfStillRunning(cron.DefaultLogger),
		)),
	}
}

// Start launches the minute-level Cron window ticker. Idempotent.
func (s *Scheduler) Start(ctx context.Context) error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.started {
		return nil
	}
	if _, err := s.cron.AddFunc("0 * * * * *", func() {
		if _, err := s.Tick(context.Background(), time.Now()); err != nil {
			logger.Warnf(context.Background(), "[IndexScheduler] cron tick failed: %v", err)
		}
	}); err != nil {
		return err
	}
	s.cron.Start()
	s.started = true
	logger.Infof(ctx, "[IndexScheduler] started per-Space Cron indexing scheduler")
	return nil
}

// StopWithin stops the Cron runner, bounding shutdown wait to timeout.
func (s *Scheduler) StopWithin(timeout time.Duration) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.started {
		return
	}
	if !runtime.WaitFor(s.cron.Stop().Done(), timeout) {
		logger.Warnf(context.Background(),
			"[IndexScheduler] in-flight cron dispatch still running after %s; continuing shutdown", timeout)
	}
	s.started = false
}

// Tick evaluates all active Spaces in cron mode against now's 1-minute window
// (now-1m, now] and dispatches pending_index Documents for every due Space.
func (s *Scheduler) Tick(ctx context.Context, now time.Time) (int, error) {
	if s == nil || s.db == nil || s.enqueuer == nil {
		return 0, nil
	}

	var spaces []types.KnowledgeBase
	if err := s.db.WithContext(ctx).
		Where("index_schedule_mode = ? AND index_cron_expr <> ''", types.IndexScheduleModeCron).
		Find(&spaces).Error; err != nil {
		return 0, fmt.Errorf("query cron-scheduled spaces: %w", err)
	}
	if len(spaces) == 0 {
		return 0, nil
	}

	tickTime := now.Truncate(time.Minute)
	windowStart := tickTime.Add(-time.Minute)

	var dueSpaces []types.KnowledgeBase
	for _, kb := range spaces {
		expr := strings.TrimSpace(kb.IndexCronExpr)
		if expr == "" {
			continue
		}
		sched, err := types.IndexScheduleCronParser.Parse(expr)
		if err != nil {
			logger.Warnf(ctx, "[IndexScheduler] skipping space %s with invalid cron expr %q: %v", kb.ID, expr, err)
			continue
		}
		next := sched.Next(windowStart)
		if !next.After(tickTime) {
			dueSpaces = append(dueSpaces, kb)
		}
	}
	if len(dueSpaces) == 0 {
		return 0, nil
	}

	queued := s.queuedKnowledgeIDs(ctx)
	dispatched := 0
	for i := range dueSpaces {
		n, err := s.dispatchPendingForSpace(ctx, &dueSpaces[i], tickTime, queued)
		if err != nil {
			logger.Warnf(ctx, "[IndexScheduler] dispatch space %s failed: %v", dueSpaces[i].ID, err)
			continue
		}
		dispatched += n
	}
	if dispatched > 0 {
		logger.Infof(ctx, "[IndexScheduler] dispatched %d pending_index document(s) across %d due cron space(s)",
			dispatched, len(dueSpaces))
	}
	return dispatched, nil
}

// DispatchSpacePendingDocuments immediately dispatches all pending_index file
// Documents belonging to spaceID (for example when a Space Admin switches a
// Space from cron mode back to realtime mode).
func (s *Scheduler) DispatchSpacePendingDocuments(ctx context.Context, spaceID string, now time.Time) (int, error) {
	if s == nil || s.db == nil || s.enqueuer == nil || strings.TrimSpace(spaceID) == "" {
		return 0, nil
	}
	var kb types.KnowledgeBase
	if err := s.db.WithContext(ctx).Where("id = ?", spaceID).First(&kb).Error; err != nil {
		return 0, fmt.Errorf("load space %s: %w", spaceID, err)
	}
	queued := s.queuedKnowledgeIDs(ctx)
	return s.dispatchPendingForSpace(ctx, &kb, now.Truncate(time.Minute), queued)
}

func (s *Scheduler) queuedKnowledgeIDs(ctx context.Context) map[string]struct{} {
	if s.inspector == nil {
		return nil
	}
	ids, err := s.inspector.QueuedKnowledgeIDs(ctx)
	if err != nil {
		logger.Warnf(ctx, "[IndexScheduler] queue snapshot probe failed (proceeding with deterministic TaskID dedup): %v", err)
		return nil
	}
	return ids
}

func (s *Scheduler) dispatchPendingForSpace(
	ctx context.Context,
	kb *types.KnowledgeBase,
	windowTime time.Time,
	queued map[string]struct{},
) (int, error) {
	var docs []types.Knowledge
	if err := s.db.WithContext(ctx).
		Where("knowledge_base_id = ? AND parse_status IN ? AND file_path <> ''",
			kb.ID, []string{types.ParseStatusPendingIndex, types.ParseStatusPending}).
		Order("created_at ASC").
		Find(&docs).Error; err != nil {
		return 0, fmt.Errorf("list pending documents for space %s: %w", kb.ID, err)
	}

	dispatched := 0
	for i := range docs {
		doc := &docs[i]
		if _, alreadyQueued := queued[doc.ID]; alreadyQueued {
			continue
		}
		taskID := fmt.Sprintf("cron_index:%s:%s", doc.ID, windowTime.UTC().Format("200601021504"))
		if err := enqueueDocumentProcessTask(s.cfg, s.enqueuer, kb, doc, taskID); err != nil {
			if errors.Is(err, asynq.ErrTaskIDConflict) {
				continue
			}
			logger.Warnf(ctx, "[IndexScheduler] failed to enqueue document %s in space %s: %v", doc.ID, kb.ID, err)
			continue
		}
		dispatched++
	}
	return dispatched, nil
}

// FilterOutCronScheduledPending excludes pending / pending_index rows whose
// owning Space uses index_schedule_mode = 'cron' from Housekeeping Sweep A
// stall-kill. Rows that are already in processing/finalizing (actively started
// by a worker) or belong to realtime Spaces are retained for normal stall recovery.
func FilterOutCronScheduledPending(
	ctx context.Context,
	db *gorm.DB,
	candidates []types.Knowledge,
) (kept []types.Knowledge, cronSkipped int) {
	if db == nil || len(candidates) == 0 {
		return candidates, 0
	}

	kbIDSet := make(map[string]struct{})
	for _, k := range candidates {
		if types.IsPendingParseStatus(k.ParseStatus) && strings.TrimSpace(k.KnowledgeBaseID) != "" {
			kbIDSet[k.KnowledgeBaseID] = struct{}{}
		}
	}
	if len(kbIDSet) == 0 {
		return candidates, 0
	}

	kbIDs := make([]string, 0, len(kbIDSet))
	for id := range kbIDSet {
		kbIDs = append(kbIDs, id)
	}

	var cronKBIDs []string
	if err := db.WithContext(ctx).
		Model(&types.KnowledgeBase{}).
		Where("id IN ? AND index_schedule_mode = ?", kbIDs, types.IndexScheduleModeCron).
		Pluck("id", &cronKBIDs).Error; err != nil {
		// Fail safe for pending rows when space schedule lookup fails so we never
		// falsely kill a Cron-scheduled Document during a transient DB hiccup.
		logger.Warnf(ctx, "[Housekeeping] cron-schedule probe failed: %v (deferring pending candidates)", err)
		out := make([]types.Knowledge, 0, len(candidates))
		for _, k := range candidates {
			if types.IsPendingParseStatus(k.ParseStatus) && strings.TrimSpace(k.KnowledgeBaseID) != "" {
				cronSkipped++
				continue
			}
			out = append(out, k)
		}
		return out, cronSkipped
	}
	if len(cronKBIDs) == 0 {
		return candidates, 0
	}

	cronSet := make(map[string]struct{}, len(cronKBIDs))
	for _, id := range cronKBIDs {
		cronSet[id] = struct{}{}
	}

	out := make([]types.Knowledge, 0, len(candidates))
	for _, k := range candidates {
		if types.IsPendingParseStatus(k.ParseStatus) {
			if _, isCron := cronSet[k.KnowledgeBaseID]; isCron {
				cronSkipped++
				continue
			}
		}
		out = append(out, k)
	}
	return out, cronSkipped
}

// RetryTransientFailedDocuments scans failed_index / failed file Documents whose
// error looks transient, have waited past policy.Cooldown, and are still within
// policy.MaxRetries. Eligible Documents transition back to pending_index; realtime
// Spaces dispatch immediately while cron Spaces wait for the next Cron window.
func RetryTransientFailedDocuments(
	ctx context.Context,
	db *gorm.DB,
	cfg *config.Config,
	enqueuer interfaces.TaskEnqueuer,
	inspector interfaces.TaskInspector,
	policy RetryPolicy,
) int {
	if db == nil {
		return 0
	}
	if policy.MaxRetries <= 0 {
		policy.MaxRetries = DefaultMaxAutoRetries
	}
	if policy.Cooldown <= 0 {
		policy.Cooldown = DefaultAutoRetryCooldown
	}

	cutoff := time.Now().Add(-policy.Cooldown)
	var failedDocs []types.Knowledge
	if err := db.WithContext(ctx).
		Where("parse_status IN ? AND type = ? AND file_path <> '' AND updated_at < ?",
			[]string{types.ParseStatusFailedIndex, types.ParseStatusFailed}, "file", cutoff).
		Order("updated_at ASC").
		Limit(50).
		Find(&failedDocs).Error; err != nil {
		logger.Warnf(ctx, "[Housekeeping] transient retry query failed: %v", err)
		return 0
	}
	if len(failedDocs) == 0 {
		return 0
	}

	var queued map[string]struct{}
	if inspector != nil {
		if ids, err := inspector.QueuedKnowledgeIDs(ctx); err == nil {
			queued = ids
		}
	}

	kbCache := make(map[string]*types.KnowledgeBase)
	loadSpace := func(kbID string) *types.KnowledgeBase {
		if kb, ok := kbCache[kbID]; ok {
			return kb
		}
		var kb types.KnowledgeBase
		if err := db.WithContext(ctx).Where("id = ?", kbID).First(&kb).Error; err != nil {
			kbCache[kbID] = nil
			return nil
		}
		kb.EnsureDefaults()
		kbCache[kbID] = &kb
		return &kb
	}

	retried := 0
	now := time.Now().UTC()
	for i := range failedDocs {
		doc := &failedDocs[i]
		if _, isQueued := queued[doc.ID]; isQueued {
			continue
		}
		if !IsTransientIndexingError(doc.ErrorMessage) {
			continue
		}
		attempts := AutoRetryCount(doc)
		if attempts >= policy.MaxRetries {
			continue
		}
		kb := loadSpace(doc.KnowledgeBaseID)
		if kb == nil {
			continue
		}
		if !kb.IsCronIndexScheduled() && enqueuer == nil {
			continue
		}

		nextCount := attempts + 1
		metaJSON := withAutoRetryMetadata(doc, nextCount, now)
		nextStatus := types.PendingParseStatusFor(doc)
		res := db.WithContext(ctx).Model(&types.Knowledge{}).
			Where("id = ? AND parse_status IN ?", doc.ID, []string{types.ParseStatusFailedIndex, types.ParseStatusFailed}).
			Updates(map[string]interface{}{
				"parse_status":  nextStatus,
				"error_message": "",
				"metadata":      metaJSON,
				"updated_at":    now,
			})
		if res.Error != nil || res.RowsAffected == 0 {
			continue
		}

		if !kb.IsCronIndexScheduled() {
			taskID := fmt.Sprintf("auto_retry:%s:%d", doc.ID, nextCount)
			if err := enqueueDocumentProcessTask(cfg, enqueuer, kb, doc, taskID); err != nil && !errors.Is(err, asynq.ErrTaskIDConflict) {
				logger.Warnf(ctx, "[Housekeeping] auto-retry enqueue failed for %s: %v", doc.ID, err)
				_ = db.WithContext(ctx).Model(&types.Knowledge{}).
					Where("id = ? AND parse_status = ?", doc.ID, nextStatus).
					Updates(map[string]interface{}{
						"parse_status":  types.FailedParseStatusFor(doc),
						"error_message": fmt.Sprintf("auto-retry enqueue failed: %v", err),
						"updated_at":    time.Now().UTC(),
					})
				continue
			}
		}

		retried++
	}
	if retried > 0 {
		logger.Infof(ctx, "[Housekeeping] scheduled %d transient failed_index document(s) for automatic retry", retried)
	}
	return retried
}

// IsTransientIndexingError distinguishes temporary parser/OCR/embedding/network
// failures that deserve automatic background retry from permanent document errors.
func IsTransientIndexingError(errMsg string) bool {
	msg := strings.ToLower(strings.TrimSpace(errMsg))
	if msg == "" {
		return false
	}

	permanentNeedles := []string{
		"unsupported file type",
		"暂不支持视频文件",
		"no parseable content",
		"file url is not allowed",
		"ssrf",
		"unresolved inline image",
		"需要设置asr",
		"without enable multimodel",
		"knowledge base not found",
		"failed to get knowledge base",
		"corrupt",
		"password protected",
		"encrypted pdf",
	}
	for _, needle := range permanentNeedles {
		if strings.Contains(msg, needle) {
			return false
		}
	}

	transientNeedles := []string{
		"timeout",
		"timed out",
		"deadline exceeded",
		"connection refused",
		"connection reset",
		"temporary",
		"unavailable",
		"502",
		"503",
		"504",
		"429",
		"rate limit",
		"too many requests",
		"oom",
		"out of memory",
		"eof",
		"broken pipe",
		"docreader",
		"embedding",
		"ocr",
		"failed to enqueue",
		"stuck in",
		"exhausted retries",
		"network",
	}
	for _, needle := range transientNeedles {
		if strings.Contains(msg, needle) {
			return true
		}
	}
	return false
}

// AutoRetryCount reads the recorded background retry count from knowledge.metadata.
func AutoRetryCount(k *types.Knowledge) int {
	if k == nil || len(k.Metadata) == 0 {
		return 0
	}
	meta, err := k.Metadata.Map()
	if err != nil || meta == nil {
		return 0
	}
	raw, ok := meta[MetadataKeyAutoRetryCount]
	if !ok || raw == nil {
		return 0
	}
	switch v := raw.(type) {
	case float64:
		return int(v)
	case int:
		return v
	case string:
		n, _ := strconv.Atoi(strings.TrimSpace(v))
		return n
	default:
		n, _ := strconv.Atoi(strings.TrimSpace(fmt.Sprint(v)))
		return n
	}
}

// ResetAutoRetryMetadata clears background retry counters when a Member triggers
// manual one-click re-indexing.
func ResetAutoRetryMetadata(k *types.Knowledge) {
	if k == nil || len(k.Metadata) == 0 {
		return
	}
	meta, err := k.Metadata.Map()
	if err != nil || meta == nil {
		return
	}
	_, hasCount := meta[MetadataKeyAutoRetryCount]
	_, hasAt := meta[MetadataKeyLastAutoRetryAt]
	if !hasCount && !hasAt {
		return
	}
	delete(meta, MetadataKeyAutoRetryCount)
	delete(meta, MetadataKeyLastAutoRetryAt)
	if raw, err := json.Marshal(meta); err == nil {
		k.Metadata = types.JSON(raw)
	}
}

func withAutoRetryMetadata(k *types.Knowledge, count int, now time.Time) types.JSON {
	meta := make(map[string]interface{})
	if k != nil && len(k.Metadata) > 0 {
		if existing, err := k.Metadata.Map(); err == nil && existing != nil {
			for key, val := range existing {
				meta[key] = val
			}
		}
	}
	meta[MetadataKeyAutoRetryCount] = strconv.Itoa(count)
	meta[MetadataKeyLastAutoRetryAt] = now.UTC().Format(time.RFC3339)
	raw, err := json.Marshal(meta)
	if err != nil {
		return k.Metadata
	}
	return types.JSON(raw)
}

func enqueueDocumentProcessTask(
	cfg *config.Config,
	enqueuer interfaces.TaskEnqueuer,
	kb *types.KnowledgeBase,
	doc *types.Knowledge,
	taskID string,
) error {
	if enqueuer == nil {
		return errors.New("task enqueuer is not configured")
	}
	enableMultimodel := kb.IsMultimodalEnabled()
	enableQuestionGeneration := kb.QuestionGenerationConfig != nil && kb.QuestionGenerationConfig.Enabled
	questionCount := 3
	if kb.QuestionGenerationConfig != nil && kb.QuestionGenerationConfig.QuestionCount > 0 {
		questionCount = kb.QuestionGenerationConfig.QuestionCount
	}
	if overrides, err := doc.ProcessOverrides(); err == nil && overrides != nil {
		if overrides.EnableMultimodel != nil {
			enableMultimodel = *overrides.EnableMultimodel
		}
		if overrides.QuestionGenerationConfig != nil {
			enableQuestionGeneration = overrides.QuestionGenerationConfig.Enabled
			if overrides.QuestionGenerationConfig.QuestionCount > 0 {
				questionCount = overrides.QuestionGenerationConfig.QuestionCount
			}
		}
	}

	payload := types.DocumentProcessPayload{
		TenantID:                 doc.TenantID,
		KnowledgeID:              doc.ID,
		KnowledgeBaseID:          doc.KnowledgeBaseID,
		FilePath:                 doc.FilePath,
		FileName:                 doc.FileName,
		FileType:                 doc.FileType,
		EnableMultimodel:         enableMultimodel,
		EnableQuestionGeneration: enableQuestionGeneration,
		QuestionCount:            questionCount,
	}
	payloadBytes, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	timeout := defaultDocumentProcessTimeout
	if cfg != nil && cfg.KnowledgeBase != nil && cfg.KnowledgeBase.DocumentProcessTimeout > 0 {
		timeout = cfg.KnowledgeBase.DocumentProcessTimeout
	}

	opts := []asynq.Option{
		asynq.Queue(types.QueueDefault),
		asynq.MaxRetry(3),
		asynq.Timeout(timeout),
	}
	if taskID != "" {
		opts = append(opts, asynq.TaskID(taskID))
	}
	_, err = enqueuer.Enqueue(asynq.NewTask(types.TypeDocumentProcess, payloadBytes, opts...))
	return err
}
