package service

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/application/service/regulation"
	"github.com/Tencent/WeKnora/internal/infrastructure/chunker"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/tracing/langfuse"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/hibiken/asynq"
)

const (
	regulationBackfillPageSize = 200
	regulationMetadataSpanName = "postprocess.regulation_metadata"
	regulationSupersedeSpan    = "postprocess.regulation_supersede"
)

// enqueueRegulationBackfill dispatches an async Space-wide regulation backfill
// task when a Space Admin transitions Regulation Mode from OFF to ON.
func enqueueRegulationBackfill(
	ctx context.Context,
	enqueuer interfaces.TaskEnqueuer,
	kb *types.KnowledgeBase,
) error {
	if enqueuer == nil || kb == nil || kb.Type != types.KnowledgeBaseTypeDocument {
		return nil
	}
	payload := types.RegulationBackfillPayload{
		TenantID:        kb.TenantID,
		KnowledgeBaseID: kb.ID,
		Language:        types.LanguageFromContextOrDefault(ctx),
	}
	langfuse.InjectTracing(ctx, &payload)
	body, err := json.Marshal(payload)
	if err != nil {
		logger.Warnf(ctx, "[RegulationBackfill] Failed to marshal backfill payload for space %s: %v", kb.ID, err)
		return err
	}
	task := asynq.NewTask(
		types.TypeRegulationBackfill,
		body,
		asynq.Queue(types.QueueSummary),
		asynq.MaxRetry(3),
		asynq.Timeout(30*time.Minute),
	)
	if _, err := enqueuer.Enqueue(task); err != nil {
		logger.Warnf(ctx, "[RegulationBackfill] Failed to enqueue backfill for space %s: %v", kb.ID, err)
		return err
	}
	logger.Infof(ctx, "[RegulationBackfill] Enqueued Space-wide Regulation Mode backfill for space %s", kb.ID)
	return nil
}

// enqueueRegulationMetadataTask dispatches a non-blocking regulatory metadata
// extraction task for a single Document.
func enqueueRegulationMetadataTask(
	ctx context.Context,
	enqueuer interfaces.TaskEnqueuer,
	tenantID uint64,
	kbID, knowledgeID, language string,
	attempt int,
) bool {
	if enqueuer == nil || strings.TrimSpace(knowledgeID) == "" || strings.TrimSpace(kbID) == "" {
		return false
	}
	payload := types.RegulationMetadataPayload{
		TenantID:        tenantID,
		KnowledgeBaseID: kbID,
		KnowledgeID:     knowledgeID,
		Language:        language,
		Attempt:         attempt,
	}
	langfuse.InjectTracing(ctx, &payload)
	body, err := json.Marshal(payload)
	if err != nil {
		logger.Warnf(ctx, "[RegulationMetadata] Failed to marshal metadata payload for %s: %v", knowledgeID, err)
		return false
	}
	task := asynq.NewTask(
		types.TypeRegulationMetadata,
		body,
		asynq.Queue(types.QueueSummary),
		asynq.MaxRetry(2),
		asynq.Timeout(2*time.Minute),
	)
	if _, err := enqueuer.Enqueue(task); err != nil {
		logger.Warnf(ctx, "[RegulationMetadata] Failed to enqueue metadata extraction for %s: %v", knowledgeID, err)
		return false
	}
	return true
}

// enqueueRegulationSupersedeTask dispatches a non-blocking same-Space Supersede
// Candidate detection task for a single Document.
func enqueueRegulationSupersedeTask(
	ctx context.Context,
	enqueuer interfaces.TaskEnqueuer,
	tenantID uint64,
	kbID, knowledgeID string,
	attempt int,
) bool {
	if enqueuer == nil || strings.TrimSpace(knowledgeID) == "" || strings.TrimSpace(kbID) == "" {
		return false
	}
	payload := types.RegulationSupersedePayload{
		TenantID:        tenantID,
		KnowledgeBaseID: kbID,
		KnowledgeID:     knowledgeID,
		Attempt:         attempt,
	}
	langfuse.InjectTracing(ctx, &payload)
	body, err := json.Marshal(payload)
	if err != nil {
		logger.Warnf(ctx, "[RegulationSupersede] Failed to marshal supersede payload for %s: %v", knowledgeID, err)
		return false
	}
	task := asynq.NewTask(
		types.TypeRegulationSupersede,
		body,
		asynq.Queue(types.QueueSummary),
		asynq.MaxRetry(2),
		asynq.Timeout(2*time.Minute),
	)
	if _, err := enqueuer.Enqueue(task); err != nil {
		logger.Warnf(ctx, "[RegulationSupersede] Failed to enqueue supersede detection for %s: %v", knowledgeID, err)
		return false
	}
	return true
}

// KnowledgeRegulationService handles asynchronous Regulatory Compliance tasks:
//   - regulation:backfill  (Space-wide Regulation Mode backfill)
//   - regulation:metadata  (deterministic + optional Labeling Model metadata extraction)
//   - regulation:supersede (same-Space Supersede Candidate detection)
type KnowledgeRegulationService struct {
	kbService        interfaces.KnowledgeBaseService
	knowledgeService interfaces.KnowledgeService
	knowledgeRepo    interfaces.KnowledgeRepository
	chunkRepo        interfaces.ChunkRepository
	regRepo          interfaces.RegulationRepository
	modelService     interfaces.ModelService
	taskEnqueuer     interfaces.TaskEnqueuer
	spanTracker      SpanTracker
}

// NewKnowledgeRegulationService constructs the unified Regulation Mode task handler.
func NewKnowledgeRegulationService(
	kbService interfaces.KnowledgeBaseService,
	knowledgeService interfaces.KnowledgeService,
	knowledgeRepo interfaces.KnowledgeRepository,
	chunkRepo interfaces.ChunkRepository,
	regRepo interfaces.RegulationRepository,
	modelService interfaces.ModelService,
	taskEnqueuer interfaces.TaskEnqueuer,
	spanTracker SpanTracker,
) interfaces.TaskHandler {
	return &KnowledgeRegulationService{
		kbService:        kbService,
		knowledgeService: knowledgeService,
		knowledgeRepo:    knowledgeRepo,
		chunkRepo:        chunkRepo,
		regRepo:          regRepo,
		modelService:     modelService,
		taskEnqueuer:     taskEnqueuer,
		spanTracker:      spanTracker,
	}
}

func (s *KnowledgeRegulationService) tracker() SpanTracker {
	if s.spanTracker == nil {
		return noopSpanTracker{}
	}
	return s.spanTracker
}

// Handle dispatches Regulation Mode asynq tasks by task type.
func (s *KnowledgeRegulationService) Handle(ctx context.Context, task *asynq.Task) error {
	if task == nil {
		return nil
	}
	switch task.Type() {
	case types.TypeRegulationBackfill:
		return s.handleBackfill(ctx, task)
	case types.TypeRegulationMetadata:
		return s.handleMetadata(ctx, task)
	case types.TypeRegulationSupersede:
		return s.handleSupersede(ctx, task)
	default:
		return fmt.Errorf("unexpected regulation task type: %s", task.Type())
	}
}

func (s *KnowledgeRegulationService) handleBackfill(ctx context.Context, task *asynq.Task) error {
	var payload types.RegulationBackfillPayload
	if err := json.Unmarshal(task.Payload(), &payload); err != nil {
		return fmt.Errorf("unmarshal regulation backfill payload: %w", err)
	}
	ctx = types.WithExecutionTenant(ctx, payload.TenantID)
	ctx = context.WithValue(ctx, types.TenantIDContextKey, payload.TenantID)
	if payload.Language != "" {
		ctx = context.WithValue(ctx, types.LanguageContextKey, payload.Language)
	}

	kb, err := s.kbService.GetKnowledgeBaseByIDOnly(ctx, payload.KnowledgeBaseID)
	if err != nil {
		return fmt.Errorf("get space for regulation backfill: %w", err)
	}
	if kb == nil || kb.TenantID != payload.TenantID || kb.Type != types.KnowledgeBaseTypeDocument {
		return nil
	}
	if !kb.IsRegulationModeEnabled() {
		logger.Infof(ctx, "[RegulationBackfill] Regulation Mode disabled on space %s; skipping backfill", payload.KnowledgeBaseID)
		return nil
	}
	ctx, err = access.WithKBTaskWrite(ctx, kb, payload.TenantID)
	if err != nil {
		return err
	}

	processedCount := 0
	reparsedCount := 0
	page := 1
	for {
		docs, total, err := s.knowledgeRepo.ListPagedKnowledgeByKnowledgeBaseID(
			ctx,
			payload.TenantID,
			payload.KnowledgeBaseID,
			&types.Pagination{Page: page, PageSize: regulationBackfillPageSize},
			types.KnowledgeListFilter{},
		)
		if err != nil {
			return fmt.Errorf("list documents for regulation backfill (page %d): %w", page, err)
		}
		if len(docs) == 0 {
			break
		}

		for _, doc := range docs {
			if doc == nil {
				continue
			}
			// Backfill only already-parsed Documents; newly uploaded / pending Documents
			// will naturally run StrategyRegulation on their upcoming parse pass.
			if doc.ParseStatus != types.ParseStatusCompleted && doc.ParseStatus != types.ParseStatusFinalizing {
				continue
			}

			// 1. Immediately derive & sync Clauses from stored text chunks so Clause
			// viewing and Supersede overlap work even before full re-parse finishes
			// (or while waiting for a Space's Cron indexing window).
			if err := s.syncClausesFromStoredChunks(ctx, kb, doc); err != nil {
				logger.Warnf(ctx, "[RegulationBackfill] Clause sync from stored chunks failed for %s: %v", doc.ID, err)
			}

			// 2. Re-trigger structure-aware re-parse while respecting Space index schedule:
			//    - cron mode: mark file Documents pending_index for next Cron window
			//    - realtime mode: best-effort ReparseKnowledge (degrades cleanly if parser unavailable)
			if s.retriggerRegulationParse(ctx, kb, doc) {
				reparsedCount++
			}

			// 3. Fan out non-blocking metadata extraction and supersede detection tasks.
			enqueueRegulationMetadataTask(ctx, s.taskEnqueuer, payload.TenantID, payload.KnowledgeBaseID, doc.ID, payload.Language, 0)
			enqueueRegulationSupersedeTask(ctx, s.taskEnqueuer, payload.TenantID, payload.KnowledgeBaseID, doc.ID, 0)
			processedCount++
		}

		if int64(page*regulationBackfillPageSize) >= total {
			break
		}
		page++
	}

	logger.Infof(ctx, "[RegulationBackfill] Backfilled %d document(s) (%d scheduled for re-parse) in space %s",
		processedCount, reparsedCount, payload.KnowledgeBaseID)
	return nil
}

func (s *KnowledgeRegulationService) syncClausesFromStoredChunks(
	ctx context.Context,
	kb *types.KnowledgeBase,
	doc *types.Knowledge,
) error {
	if s.chunkRepo == nil || s.regRepo == nil || doc == nil {
		return nil
	}
	chunks, err := s.chunkRepo.ListChunksByKnowledgeIDAndTypes(
		ctx, doc.TenantID, doc.ID, []types.ChunkType{types.ChunkTypeText},
	)
	if err != nil {
		return err
	}
	fullText := joinOrderedChunkContent(chunks)
	if strings.TrimSpace(fullText) == "" {
		return nil
	}
	processOverrides, _ := doc.ProcessOverrides()
	eff := ResolveProcessConfig(kb, processOverrides)
	regCfg := buildSplitterConfigFromChunking(eff.ChunkingConfig)
	regCfg.Strategy = chunker.StrategyRegulation
	regCfg.DocumentTitle = regulation.BuildDocumentTitle(doc.Title, doc.FileName)

	splitChunks := chunker.Split(fullText, regCfg)
	_, err = regulation.SyncDocumentClauses(ctx, s.regRepo, doc, splitChunks)
	return err
}

func (s *KnowledgeRegulationService) retriggerRegulationParse(
	ctx context.Context,
	kb *types.KnowledgeBase,
	doc *types.Knowledge,
) bool {
	if doc == nil || kb == nil {
		return false
	}
	hasReparseableSource := doc.IsManual() ||
		strings.TrimSpace(doc.FilePath) != "" ||
		(doc.Type == "file_url" && strings.TrimSpace(doc.Source) != "") ||
		(doc.Type == "url" && strings.TrimSpace(doc.Source) != "")
	if !hasReparseableSource {
		return false
	}

	// Respect Space Cron indexing schedule (CODING_STANDARDS.md Section 2):
	// queue file Documents as pending_index for the scheduled Cron window rather
	// than bypassing the window with an immediate DocumentProcess enqueue.
	if kb.IsCronIndexScheduled() {
		if strings.TrimSpace(doc.FilePath) != "" && s.knowledgeRepo != nil {
			if err := s.knowledgeRepo.UpdateKnowledgeColumn(ctx, doc.ID, "parse_status", types.ParseStatusPendingIndex); err != nil {
				logger.Warnf(ctx, "[RegulationBackfill] Failed to mark cron-mode doc %s pending_index: %v", doc.ID, err)
				return false
			}
			return true
		}
		return false
	}

	if s.knowledgeService == nil {
		return false
	}
	if _, err := s.knowledgeService.ReparseKnowledge(ctx, doc.ID, nil); err != nil {
		logger.Warnf(ctx, "[RegulationBackfill] Best-effort reparse skipped for %s: %v", doc.ID, err)
		return false
	}
	return true
}

func (s *KnowledgeRegulationService) handleMetadata(ctx context.Context, task *asynq.Task) error {
	var payload types.RegulationMetadataPayload
	if err := json.Unmarshal(task.Payload(), &payload); err != nil {
		return fmt.Errorf("unmarshal regulation metadata payload: %w", err)
	}
	ctx = types.WithExecutionTenant(ctx, payload.TenantID)
	if payload.Language != "" {
		ctx = context.WithValue(ctx, types.LanguageContextKey, payload.Language)
	}

	parent := s.tracker().LookupStage(ctx, payload.KnowledgeID, payload.Attempt, types.StagePostProcess)
	span := s.tracker().BeginSubSpan(ctx, parent, regulationMetadataSpanName, types.SpanKindSubSpan, types.JSONMap{
		"knowledge_base_id": payload.KnowledgeBaseID,
	})
	skip := func(reason string) error {
		s.tracker().EndSpan(ctx, span, types.JSONMap{"skipped": reason})
		return nil
	}

	if s.regRepo == nil {
		return skip("regulation_repo_unwired")
	}

	doc, err := s.knowledgeRepo.GetKnowledgeByIDOnly(ctx, payload.KnowledgeID)
	if err != nil {
		s.tracker().FailSpan(ctx, span, "REG_META_LOAD_FAILED", err.Error(), err)
		return fmt.Errorf("get knowledge for regulation metadata: %w", err)
	}
	if doc == nil || doc.TenantID != payload.TenantID || doc.KnowledgeBaseID != payload.KnowledgeBaseID {
		return skip("knowledge_not_in_scope")
	}
	if doc.ParseStatus == types.ParseStatusCancelled ||
		doc.ParseStatus == types.ParseStatusDeleting ||
		types.IsFailedParseStatus(doc.ParseStatus) {
		return skip("knowledge_not_active")
	}

	kb, err := s.kbService.GetKnowledgeBaseByIDOnly(ctx, payload.KnowledgeBaseID)
	if err != nil {
		s.tracker().FailSpan(ctx, span, "REG_META_KB_LOAD_FAILED", err.Error(), err)
		return fmt.Errorf("get space for regulation metadata: %w", err)
	}
	if kb == nil || kb.TenantID != payload.TenantID || kb.Type != types.KnowledgeBaseTypeDocument || !kb.IsRegulationModeEnabled() {
		return skip("regulation_mode_disabled")
	}

	var content string
	if s.chunkRepo != nil {
		chunks, chunkErr := s.chunkRepo.ListChunksByKnowledgeIDAndTypes(
			ctx, payload.TenantID, payload.KnowledgeID,
			[]types.ChunkType{types.ChunkTypeText, types.ChunkTypeImageOCR, types.ChunkTypeImageCaption},
		)
		if chunkErr != nil {
			s.tracker().FailSpan(ctx, span, "REG_META_CHUNKS_FAILED", chunkErr.Error(), chunkErr)
			return fmt.Errorf("list chunks for regulation metadata: %w", chunkErr)
		}
		inheritParentStartAt(chunks)
		content = joinOrderedChunkContent(chunks)
	}

	// Optional Labeling Model (Space SummaryModelID): graceful nil fallback when unset or unavailable.
	var labelingModel chat.Chat
	if s.modelService != nil && strings.TrimSpace(kb.SummaryModelID) != "" {
		if m, mErr := s.modelService.GetChatModel(ctx, strings.TrimSpace(kb.SummaryModelID)); mErr != nil {
			logger.Warnf(ctx, "[RegulationMetadata] Labeling model %s unavailable for %s, continuing deterministically: %v",
				kb.SummaryModelID, doc.ID, mErr)
		} else {
			labelingModel = m
		}
	}

	res, err := regulation.ExtractAndPersistMetadata(ctx, s.regRepo, doc, content, labelingModel, time.Now())
	if err != nil {
		s.tracker().FailSpan(ctx, span, "REG_META_PERSIST_FAILED", err.Error(), err)
		return fmt.Errorf("extract regulation metadata for %s: %w", doc.ID, err)
	}

	s.tracker().EndSpan(ctx, span, types.JSONMap{
		"used_llm":       res.UsedLLM,
		"updated_fields": res.UpdatedFields,
	})
	return nil
}

func (s *KnowledgeRegulationService) handleSupersede(ctx context.Context, task *asynq.Task) error {
	var payload types.RegulationSupersedePayload
	if err := json.Unmarshal(task.Payload(), &payload); err != nil {
		return fmt.Errorf("unmarshal regulation supersede payload: %w", err)
	}
	ctx = types.WithExecutionTenant(ctx, payload.TenantID)

	parent := s.tracker().LookupStage(ctx, payload.KnowledgeID, payload.Attempt, types.StagePostProcess)
	span := s.tracker().BeginSubSpan(ctx, parent, regulationSupersedeSpan, types.SpanKindSubSpan, types.JSONMap{
		"knowledge_base_id": payload.KnowledgeBaseID,
	})
	skip := func(reason string) error {
		s.tracker().EndSpan(ctx, span, types.JSONMap{"skipped": reason})
		return nil
	}

	if s.regRepo == nil {
		return skip("regulation_repo_unwired")
	}

	doc, err := s.knowledgeRepo.GetKnowledgeByIDOnly(ctx, payload.KnowledgeID)
	if err != nil {
		s.tracker().FailSpan(ctx, span, "REG_SUPERSEDE_LOAD_FAILED", err.Error(), err)
		return fmt.Errorf("get knowledge for regulation supersede: %w", err)
	}
	if doc == nil || doc.TenantID != payload.TenantID || doc.KnowledgeBaseID != payload.KnowledgeBaseID {
		return skip("knowledge_not_in_scope")
	}
	if doc.ParseStatus == types.ParseStatusCancelled ||
		doc.ParseStatus == types.ParseStatusDeleting ||
		types.IsFailedParseStatus(doc.ParseStatus) {
		return skip("knowledge_not_active")
	}

	kb, err := s.kbService.GetKnowledgeBaseByIDOnly(ctx, payload.KnowledgeBaseID)
	if err != nil {
		s.tracker().FailSpan(ctx, span, "REG_SUPERSEDE_KB_LOAD_FAILED", err.Error(), err)
		return fmt.Errorf("get space for regulation supersede: %w", err)
	}
	if kb == nil || kb.TenantID != payload.TenantID || kb.Type != types.KnowledgeBaseTypeDocument || !kb.IsRegulationModeEnabled() {
		return skip("regulation_mode_disabled")
	}

	cands, err := regulation.DetectSupersedeCandidates(ctx, s.regRepo, s.knowledgeRepo, doc)
	if err != nil {
		s.tracker().FailSpan(ctx, span, "REG_SUPERSEDE_DETECT_FAILED", err.Error(), err)
		return fmt.Errorf("detect supersede candidates for %s: %w", doc.ID, err)
	}

	s.tracker().EndSpan(ctx, span, types.JSONMap{
		"detected_count": len(cands),
	})
	return nil
}

func joinOrderedChunkContent(chunks []*types.Chunk) string {
	if len(chunks) == 0 {
		return ""
	}
	ordered := make([]*types.Chunk, 0, len(chunks))
	for _, c := range chunks {
		if c != nil && strings.TrimSpace(c.Content) != "" {
			ordered = append(ordered, c)
		}
	}
	sort.SliceStable(ordered, func(i, j int) bool {
		if ordered[i].StartAt != ordered[j].StartAt {
			return ordered[i].StartAt < ordered[j].StartAt
		}
		return ordered[i].ChunkIndex < ordered[j].ChunkIndex
	})
	parts := make([]string, 0, len(ordered))
	for _, c := range ordered {
		parts = append(parts, strings.TrimSpace(c.Content))
	}
	return strings.Join(parts, "\n\n")
}
