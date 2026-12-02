package service

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/tracing/langfuse"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/hibiken/asynq"
)

const spaceAutoTagBackfillPageSize = 200

// enqueueSpaceAutoTagBackfill dispatches an async Space-wide backfill task when
// a Space Admin transitions AI Auto-Tagging from OFF to ON.
func enqueueSpaceAutoTagBackfill(
	ctx context.Context,
	enqueuer interfaces.TaskEnqueuer,
	kb *types.KnowledgeBase,
) error {
	if enqueuer == nil || kb == nil || kb.Type != types.KnowledgeBaseTypeDocument {
		return nil
	}
	payload := types.SpaceAutoTagBackfillPayload{
		TenantID:        kb.TenantID,
		KnowledgeBaseID: kb.ID,
		Language:        types.LanguageFromContextOrDefault(ctx),
	}
	langfuse.InjectTracing(ctx, &payload)
	payloadBytes, err := json.Marshal(payload)
	if err != nil {
		logger.Warnf(ctx, "[SpaceAutoTagBackfill] Failed to marshal backfill payload for space %s: %v", kb.ID, err)
		return err
	}
	task := asynq.NewTask(
		types.TypeSpaceAutoTagBackfill,
		payloadBytes,
		asynq.Queue(types.QueueSummary),
		asynq.MaxRetry(3),
		asynq.Timeout(30*time.Minute),
	)
	if _, err := enqueuer.Enqueue(task); err != nil {
		logger.Warnf(ctx, "[SpaceAutoTagBackfill] Failed to enqueue backfill for space %s: %v", kb.ID, err)
		return err
	}
	logger.Infof(ctx, "[SpaceAutoTagBackfill] Enqueued Space-wide AI Auto-Tagging backfill for space %s", kb.ID)
	return nil
}

// SpaceAutoTagBackfillService iterates over all already-parsed Documents in a
// Space when AI Auto-Tagging is enabled and fans out per-Document tagging tasks.
type SpaceAutoTagBackfillService struct {
	kbService     interfaces.KnowledgeBaseService
	knowledgeRepo interfaces.KnowledgeRepository
	taskEnqueuer  interfaces.TaskEnqueuer
}

// NewSpaceAutoTagBackfillService creates the async Space-wide backfill task handler.
func NewSpaceAutoTagBackfillService(
	kbService interfaces.KnowledgeBaseService,
	knowledgeRepo interfaces.KnowledgeRepository,
	taskEnqueuer interfaces.TaskEnqueuer,
) interfaces.TaskHandler {
	return &SpaceAutoTagBackfillService{
		kbService:     kbService,
		knowledgeRepo: knowledgeRepo,
		taskEnqueuer:  taskEnqueuer,
	}
}

// Handle processes one space:auto_tag_backfill task by fanning out
// knowledge:auto_tag tasks for every already-parsed Document in the Space.
func (s *SpaceAutoTagBackfillService) Handle(ctx context.Context, task *asynq.Task) error {
	var payload types.SpaceAutoTagBackfillPayload
	if err := json.Unmarshal(task.Payload(), &payload); err != nil {
		return fmt.Errorf("unmarshal space auto tag backfill payload: %w", err)
	}
	ctx = types.WithExecutionTenant(ctx, payload.TenantID)
	if payload.Language != "" {
		ctx = context.WithValue(ctx, types.LanguageContextKey, payload.Language)
	}

	if s.taskEnqueuer == nil {
		return nil
	}

	kb, err := s.kbService.GetKnowledgeBaseByIDOnly(ctx, payload.KnowledgeBaseID)
	if err != nil {
		return fmt.Errorf("get space for auto tag backfill: %w", err)
	}
	if kb == nil || kb.TenantID != payload.TenantID || kb.Type != types.KnowledgeBaseTypeDocument {
		return nil
	}
	if kb.AutoTagConfig == nil || !kb.AutoTagConfig.Enabled {
		logger.Infof(ctx, "[SpaceAutoTagBackfill] AI Auto-Tagging disabled on space %s; skipping backfill", payload.KnowledgeBaseID)
		return nil
	}

	enqueuedCount := 0
	page := 1
	for {
		docs, total, err := s.knowledgeRepo.ListPagedKnowledgeByKnowledgeBaseID(
			ctx,
			payload.TenantID,
			payload.KnowledgeBaseID,
			&types.Pagination{Page: page, PageSize: spaceAutoTagBackfillPageSize},
			types.KnowledgeListFilter{},
		)
		if err != nil {
			return fmt.Errorf("list documents for space auto tag backfill (page %d): %w", page, err)
		}
		if len(docs) == 0 {
			break
		}
		for _, doc := range docs {
			if doc == nil {
				continue
			}
			// Backfill only already-parsed Documents; newly uploaded/pending Documents
			// will trigger AI Auto-Tagging automatically upon post-process completion.
			if doc.ParseStatus != types.ParseStatusCompleted && doc.ParseStatus != types.ParseStatusFinalizing {
				continue
			}
			autoTagPayload := types.KnowledgeAutoTagPayload{
				TenantID:        payload.TenantID,
				KnowledgeBaseID: payload.KnowledgeBaseID,
				KnowledgeID:     doc.ID,
				Language:        payload.Language,
			}
			langfuse.InjectTracing(ctx, &autoTagPayload)
			body, mErr := json.Marshal(autoTagPayload)
			if mErr != nil {
				logger.Warnf(ctx, "[SpaceAutoTagBackfill] Failed to marshal auto tag payload for doc %s: %v", doc.ID, mErr)
				continue
			}
			child := asynq.NewTask(
				types.TypeKnowledgeAutoTag,
				body,
				asynq.Queue(types.QueueSummary),
				asynq.MaxRetry(2),
				asynq.Timeout(2*time.Minute),
			)
			if _, eErr := s.taskEnqueuer.Enqueue(child); eErr != nil {
				return fmt.Errorf("enqueue auto tag backfill task for doc %s: %w", doc.ID, eErr)
			}
			enqueuedCount++
		}
		if int64(page*spaceAutoTagBackfillPageSize) >= total {
			break
		}
		page++
	}

	logger.Infof(ctx, "[SpaceAutoTagBackfill] Enqueued %d document auto-tag task(s) for space %s", enqueuedCount, payload.KnowledgeBaseID)
	return nil
}
