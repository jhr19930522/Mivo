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
	"github.com/Tencent/WeKnora/internal/application/service/retriever"
	"github.com/Tencent/WeKnora/internal/infrastructure/chunker"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/models/embedding"
	"github.com/Tencent/WeKnora/internal/tracing/langfuse"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/hibiken/asynq"
)

const (
	regulationBackfillPageSize  = 200
	regulationMetadataSpanName  = "postprocess.regulation_metadata"
	regulationSupersedeSpan     = "postprocess.regulation_supersede"
	regulationEnrichSpanName    = "postprocess.regulation_enrich"
	regulationTablesSpanName    = "postprocess.regulation_tables"
	regulationRelationsSpanName = "postprocess.regulation_relations"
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

// enqueueRegulationEnrichTask dispatches a non-blocking Clause semantic
// enrichment task (`regulation:enrich`) for a single regulation Document.
func enqueueRegulationEnrichTask(
	ctx context.Context,
	enqueuer interfaces.TaskEnqueuer,
	tenantID uint64,
	kbID, knowledgeID, language string,
	attempt int,
) bool {
	if enqueuer == nil || strings.TrimSpace(knowledgeID) == "" || strings.TrimSpace(kbID) == "" {
		return false
	}
	payload := types.RegulationEnrichPayload{
		TenantID:        tenantID,
		KnowledgeBaseID: kbID,
		KnowledgeID:     knowledgeID,
		Language:        language,
		Attempt:         attempt,
	}
	langfuse.InjectTracing(ctx, &payload)
	body, err := json.Marshal(payload)
	if err != nil {
		logger.Warnf(ctx, "[RegulationEnrich] Failed to marshal enrich payload for %s: %v", knowledgeID, err)
		return false
	}
	task := asynq.NewTask(
		types.TypeRegulationEnrich,
		body,
		asynq.Queue(types.QueueSummary),
		asynq.MaxRetry(2),
		asynq.Timeout(10*time.Minute),
	)
	if _, err := enqueuer.Enqueue(task); err != nil {
		logger.Warnf(ctx, "[RegulationEnrich] Failed to enqueue clause enrichment for %s: %v", knowledgeID, err)
		return false
	}
	return true
}

// enqueueRegulationTablesTask dispatches a non-blocking attachment table
// dual-layer storage & summarization task (`regulation:tables`) for a Document.
func enqueueRegulationTablesTask(
	ctx context.Context,
	enqueuer interfaces.TaskEnqueuer,
	tenantID uint64,
	kbID, knowledgeID, language string,
	attempt int,
) bool {
	if enqueuer == nil || strings.TrimSpace(knowledgeID) == "" || strings.TrimSpace(kbID) == "" {
		return false
	}
	payload := types.RegulationTablesPayload{
		TenantID:        tenantID,
		KnowledgeBaseID: kbID,
		KnowledgeID:     knowledgeID,
		Language:        language,
		Attempt:         attempt,
	}
	langfuse.InjectTracing(ctx, &payload)
	body, err := json.Marshal(payload)
	if err != nil {
		logger.Warnf(ctx, "[RegulationTables] Failed to marshal tables payload for %s: %v", knowledgeID, err)
		return false
	}
	task := asynq.NewTask(
		types.TypeRegulationTables,
		body,
		asynq.Queue(types.QueueSummary),
		asynq.MaxRetry(2),
		asynq.Timeout(5*time.Minute),
	)
	if _, err := enqueuer.Enqueue(task); err != nil {
		logger.Warnf(ctx, "[RegulationTables] Failed to enqueue attachment table task for %s: %v", knowledgeID, err)
		return false
	}
	return true
}

// enqueueRegulationRelationsTask dispatches a non-blocking Clause Relation
// extraction task (`regulation:relations`) for a single regulation Document.
func enqueueRegulationRelationsTask(
	ctx context.Context,
	enqueuer interfaces.TaskEnqueuer,
	tenantID uint64,
	kbID, knowledgeID, language string,
	attempt int,
	useLLM bool,
) bool {
	if enqueuer == nil || strings.TrimSpace(knowledgeID) == "" || strings.TrimSpace(kbID) == "" {
		return false
	}
	payload := types.RegulationRelationsPayload{
		TenantID:        tenantID,
		KnowledgeBaseID: kbID,
		KnowledgeID:     knowledgeID,
		UseLLM:          useLLM,
		Language:        language,
		Attempt:         attempt,
	}
	langfuse.InjectTracing(ctx, &payload)
	body, err := json.Marshal(payload)
	if err != nil {
		logger.Warnf(ctx, "[RegulationRelations] Failed to marshal relations payload for %s: %v", knowledgeID, err)
		return false
	}
	task := asynq.NewTask(
		types.TypeRegulationRelations,
		body,
		asynq.Queue(types.QueueSummary),
		asynq.MaxRetry(2),
		asynq.Timeout(5*time.Minute),
	)
	if _, err := enqueuer.Enqueue(task); err != nil {
		logger.Warnf(ctx, "[RegulationRelations] Failed to enqueue clause relations for %s: %v", knowledgeID, err)
		return false
	}
	return true
}

// KnowledgeRegulationService handles asynchronous Regulatory Compliance tasks:
//   - regulation:backfill  (Space-wide Regulation Mode backfill)
//   - regulation:metadata  (deterministic + optional Labeling Model metadata extraction)
//   - regulation:supersede (same-Space Supersede Candidate detection)
//   - regulation:enrich    (async Clause semantic enrichment via Labeling Model)
//   - regulation:tables    (attachment table dual-layer storage + table_summary indexing)
//   - regulation:relations (Tier 1 regex + Tier 2 LLM Clause Relation extraction)
type KnowledgeRegulationService struct {
	kbService        interfaces.KnowledgeBaseService
	knowledgeService interfaces.KnowledgeService
	knowledgeRepo    interfaces.KnowledgeRepository
	chunkRepo        interfaces.ChunkRepository
	regRepo          interfaces.RegulationRepository
	clauseRelRepo    interfaces.ClauseRelationRepository
	modelService     interfaces.ModelService
	taskEnqueuer     interfaces.TaskEnqueuer
	spanTracker      SpanTracker
	retrieveEngine   interfaces.RetrieveEngineRegistry
	ownership        retriever.TenantStoreOwnership
	tenantRepo       interfaces.TenantRepository
	tableIndexer     regulation.TableChunkIndexer
}

// SetClauseRelationRepository wires the optional ClauseRelationRepository used
// by `regulation:relations` tasks. Nil-safe for DI container wiring and tests.
func (s *KnowledgeRegulationService) SetClauseRelationRepository(repo interfaces.ClauseRelationRepository) {
	if s == nil {
		return
	}
	s.clauseRelRepo = repo
}

// SetTableIndexDependencies wires optional retrieval engine dependencies used
// to index `table_summary` chunks during `regulation:tables` tasks. When unset,
// the handler falls back to resolving them from the sibling KnowledgeBaseService
// or KnowledgeService instance automatically.
func (s *KnowledgeRegulationService) SetTableIndexDependencies(
	registry interfaces.RetrieveEngineRegistry,
	ownership retriever.TenantStoreOwnership,
	tenantRepo interfaces.TenantRepository,
) {
	if s == nil {
		return
	}
	s.retrieveEngine = registry
	s.ownership = ownership
	s.tenantRepo = tenantRepo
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
	case types.TypeRegulationEnrich:
		return s.handleEnrich(ctx, task)
	case types.TypeRegulationTables:
		return s.handleTables(ctx, task)
	case types.TypeRegulationRelations:
		return s.handleRelations(ctx, task)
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

			// 3. Fan out non-blocking regulatory sidecar tasks (metadata chains supersede after extraction).
			enqueueRegulationMetadataTask(ctx, s.taskEnqueuer, payload.TenantID, payload.KnowledgeBaseID, doc.ID, payload.Language, 0)
			enqueueRegulationTablesTask(ctx, s.taskEnqueuer, payload.TenantID, payload.KnowledgeBaseID, doc.ID, payload.Language, 0)
			enqueueRegulationRelationsTask(ctx, s.taskEnqueuer, payload.TenantID, payload.KnowledgeBaseID, doc.ID, payload.Language, 0, true)
			enqueueRegulationEnrichTask(ctx, s.taskEnqueuer, payload.TenantID, payload.KnowledgeBaseID, doc.ID, payload.Language, 0)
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

	// Chain supersede detection strictly after metadata extraction persists
	// effective_date and doc_number so new/old orientation uses legal dates
	// rather than racing against upload timestamps.
	enqueuedSupersede := enqueueRegulationSupersedeTask(
		ctx, s.taskEnqueuer, payload.TenantID, payload.KnowledgeBaseID, doc.ID, payload.Attempt,
	)

	s.tracker().EndSpan(ctx, span, types.JSONMap{
		"used_llm":           res.UsedLLM,
		"updated_fields":     res.UpdatedFields,
		"enqueued_supersede": enqueuedSupersede,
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

	autoDisabledCount := 0
	cands, err := regulation.DetectSupersedeCandidatesWithOptions(
		ctx,
		s.regRepo,
		s.knowledgeRepo,
		doc,
		regulation.SupersedeDetectOptions{
			DisableDuplicate: func(cbCtx context.Context, duplicateDoc, keeperDoc *types.Knowledge) error {
				if err := s.disableDuplicateDocument(cbCtx, kb, duplicateDoc, keeperDoc); err != nil {
					return err
				}
				autoDisabledCount++
				return nil
			},
		},
	)
	if err != nil {
		s.tracker().FailSpan(ctx, span, "REG_SUPERSEDE_DETECT_FAILED", err.Error(), err)
		return fmt.Errorf("detect supersede candidates for %s: %w", doc.ID, err)
	}

	s.tracker().EndSpan(ctx, span, types.JSONMap{
		"detected_count":      len(cands),
		"auto_disabled_count": autoDisabledCount,
	})
	return nil
}

// disableDuplicateDocument deactivates a redundant same-doc-number copy across
// knowledges, chunks, and the space's retrieve engine index without deleting
// the source file or mutating its legal EffectivenessStatus.
func (s *KnowledgeRegulationService) disableDuplicateDocument(
	ctx context.Context,
	kb *types.KnowledgeBase,
	duplicateDoc, keeperDoc *types.Knowledge,
) error {
	if duplicateDoc == nil || strings.TrimSpace(duplicateDoc.ID) == "" || duplicateDoc.EnableStatus == "disabled" {
		return nil
	}
	if s.knowledgeRepo != nil {
		if err := s.knowledgeRepo.UpdateKnowledgeColumn(ctx, duplicateDoc.ID, "enable_status", "disabled"); err != nil {
			return fmt.Errorf("disable duplicate knowledge %s: %w", duplicateDoc.ID, err)
		}
	}
	disabledChunks := 0
	if s.chunkRepo != nil {
		chunks, err := s.chunkRepo.ListChunksByKnowledgeID(ctx, duplicateDoc.TenantID, duplicateDoc.ID)
		if err != nil {
			return fmt.Errorf("list chunks for duplicate knowledge %s: %w", duplicateDoc.ID, err)
		}
		if len(chunks) > 0 {
			chunkIDs := make([]string, 0, len(chunks))
			chunkStatusMap := make(map[string]bool, len(chunks))
			for _, c := range chunks {
				if c == nil || strings.TrimSpace(c.ID) == "" {
					continue
				}
				chunkIDs = append(chunkIDs, c.ID)
				chunkStatusMap[c.ID] = false
			}
			if len(chunkIDs) > 0 {
				if err := s.chunkRepo.UpdateChunkFieldsByIDs(
					ctx,
					duplicateDoc.TenantID,
					chunkIDs,
					map[string]any{"is_enabled": false},
				); err != nil {
					return fmt.Errorf("disable chunks for duplicate knowledge %s: %w", duplicateDoc.ID, err)
				}
				if engine := s.resolveRetrieveEngine(ctx, kb); engine != nil {
					if err := engine.BatchUpdateChunkEnabledStatus(ctx, chunkStatusMap); err != nil {
						return fmt.Errorf("disable indexed chunks for duplicate knowledge %s: %w", duplicateDoc.ID, err)
					}
				}
				disabledChunks = len(chunkIDs)
			}
		}
	}
	keeperID := ""
	if keeperDoc != nil {
		keeperID = keeperDoc.ID
	}
	logger.Infof(ctx, "[RegulationSupersede] Auto-disabled duplicate document %s (doc_number=%q, chunks=%d), keeping %s in space %s",
		duplicateDoc.ID, duplicateDoc.DocNumber, disabledChunks, keeperID, duplicateDoc.KnowledgeBaseID)
	return nil
}

func (s *KnowledgeRegulationService) handleEnrich(ctx context.Context, task *asynq.Task) error {
	var payload types.RegulationEnrichPayload
	if err := json.Unmarshal(task.Payload(), &payload); err != nil {
		return fmt.Errorf("unmarshal regulation enrich payload: %w", err)
	}
	ctx = types.WithExecutionTenant(ctx, payload.TenantID)
	if payload.Language != "" {
		ctx = context.WithValue(ctx, types.LanguageContextKey, payload.Language)
	}

	parent := s.tracker().LookupStage(ctx, payload.KnowledgeID, payload.Attempt, types.StagePostProcess)
	span := s.tracker().BeginSubSpan(ctx, parent, regulationEnrichSpanName, types.SpanKindSubSpan, types.JSONMap{
		"knowledge_base_id": payload.KnowledgeBaseID,
	})
	skip := func(reason string) error {
		s.tracker().EndSpan(ctx, span, types.JSONMap{"skipped": reason})
		return nil
	}

	if s.regRepo == nil {
		return skip("regulation_repo_unwired")
	}

	doc, kb, skipReason, err := s.loadActiveRegulationDocAndKB(ctx, payload.TenantID, payload.KnowledgeBaseID, payload.KnowledgeID)
	if err != nil {
		s.tracker().FailSpan(ctx, span, "REG_ENRICH_LOAD_FAILED", err.Error(), err)
		return fmt.Errorf("load doc/space for regulation enrich: %w", err)
	}
	if skipReason != "" {
		return skip(skipReason)
	}

	labelingModel := s.resolveLabelingModel(ctx, kb, doc.ID, "RegulationEnrich")
	if labelingModel == nil {
		return skip("no_labeling_model")
	}

	res, err := regulation.EnrichDocumentClauses(ctx, s.regRepo, s.chunkRepo, doc, labelingModel, regulation.EnrichOptions{
		ClauseKeys: payload.ClauseKeys,
		Force:      payload.Force,
	})
	if err != nil {
		s.tracker().FailSpan(ctx, span, "REG_ENRICH_FAILED", err.Error(), err)
		return fmt.Errorf("enrich regulation clauses for %s: %w", doc.ID, err)
	}

	s.tracker().EndSpan(ctx, span, types.JSONMap{
		"total_clauses":  res.TotalClauses,
		"processed":      res.Processed,
		"succeeded":      res.Succeeded,
		"failed":         res.Failed,
		"skipped":        res.Skipped,
		"skipped_reason": res.SkippedReason,
	})
	return nil
}

func (s *KnowledgeRegulationService) handleTables(ctx context.Context, task *asynq.Task) error {
	var payload types.RegulationTablesPayload
	if err := json.Unmarshal(task.Payload(), &payload); err != nil {
		return fmt.Errorf("unmarshal regulation tables payload: %w", err)
	}
	ctx = types.WithExecutionTenant(ctx, payload.TenantID)
	if payload.Language != "" {
		ctx = context.WithValue(ctx, types.LanguageContextKey, payload.Language)
	}

	parent := s.tracker().LookupStage(ctx, payload.KnowledgeID, payload.Attempt, types.StagePostProcess)
	span := s.tracker().BeginSubSpan(ctx, parent, regulationTablesSpanName, types.SpanKindSubSpan, types.JSONMap{
		"knowledge_base_id": payload.KnowledgeBaseID,
	})
	skip := func(reason string) error {
		s.tracker().EndSpan(ctx, span, types.JSONMap{"skipped": reason})
		return nil
	}

	if s.chunkRepo == nil {
		return skip("chunk_repo_unwired")
	}

	doc, kb, skipReason, err := s.loadActiveRegulationDocAndKB(ctx, payload.TenantID, payload.KnowledgeBaseID, payload.KnowledgeID)
	if err != nil {
		s.tracker().FailSpan(ctx, span, "REG_TABLES_LOAD_FAILED", err.Error(), err)
		return fmt.Errorf("load doc/space for regulation tables: %w", err)
	}
	if skipReason != "" {
		return skip(skipReason)
	}

	labelingModel := s.resolveLabelingModel(ctx, kb, doc.ID, "RegulationTables")
	indexer := s.resolveTableIndexer(ctx, kb)

	res, err := regulation.ExtractAndIndexAttachmentTables(ctx, s.chunkRepo, doc, labelingModel, indexer)
	if err != nil {
		s.tracker().FailSpan(ctx, span, "REG_TABLES_FAILED", err.Error(), err)
		return fmt.Errorf("extract regulation attachment tables for %s: %w", doc.ID, err)
	}

	s.tracker().EndSpan(ctx, span, types.JSONMap{
		"tables_found":      res.TablesFound,
		"raw_chunks_saved":  res.RawChunksSaved,
		"summary_chunks":    res.SummaryChunks,
		"summary_indexed":   res.SummaryIndexed,
		"used_llm_count":    res.UsedLLMCount,
		"fallback_count":    res.FallbackCount,
		"replaced_old_rows": res.ReplacedOldRows,
	})
	return nil
}

func (s *KnowledgeRegulationService) handleRelations(ctx context.Context, task *asynq.Task) error {
	var payload types.RegulationRelationsPayload
	if err := json.Unmarshal(task.Payload(), &payload); err != nil {
		return fmt.Errorf("unmarshal regulation relations payload: %w", err)
	}
	ctx = types.WithExecutionTenant(ctx, payload.TenantID)
	if payload.Language != "" {
		ctx = context.WithValue(ctx, types.LanguageContextKey, payload.Language)
	}

	parent := s.tracker().LookupStage(ctx, payload.KnowledgeID, payload.Attempt, types.StagePostProcess)
	span := s.tracker().BeginSubSpan(ctx, parent, regulationRelationsSpanName, types.SpanKindSubSpan, types.JSONMap{
		"knowledge_base_id": payload.KnowledgeBaseID,
	})
	skip := func(reason string) error {
		s.tracker().EndSpan(ctx, span, types.JSONMap{"skipped": reason})
		return nil
	}

	if s.clauseRelRepo == nil {
		return skip("clause_relation_repo_unwired")
	}
	if s.chunkRepo == nil {
		return skip("chunk_repo_unwired")
	}

	doc, kb, skipReason, err := s.loadActiveRegulationDocAndKB(ctx, payload.TenantID, payload.KnowledgeBaseID, payload.KnowledgeID)
	if err != nil {
		s.tracker().FailSpan(ctx, span, "REG_RELATIONS_LOAD_FAILED", err.Error(), err)
		return fmt.Errorf("load doc/space for regulation relations: %w", err)
	}
	if skipReason != "" {
		return skip(skipReason)
	}

	tenantPeers := s.listTenantDocumentPeers(ctx, payload.TenantID, kb)
	var labelingModel chat.Chat
	if payload.UseLLM {
		labelingModel = s.resolveLabelingModel(ctx, kb, doc.ID, "RegulationRelations")
	}

	res, err := regulation.ExtractAndPersistClauseRelations(
		ctx, s.clauseRelRepo, s.regRepo, s.chunkRepo, doc, tenantPeers, labelingModel,
	)
	if err != nil {
		s.tracker().FailSpan(ctx, span, "REG_RELATIONS_FAILED", err.Error(), err)
		return fmt.Errorf("extract clause relations for %s: %w", doc.ID, err)
	}

	s.tracker().EndSpan(ctx, span, types.JSONMap{
		"regex_edges": res.RegexEdges,
		"llm_edges":   res.LLMEdges,
		"used_llm":    res.UsedLLM,
	})
	return nil
}

func (s *KnowledgeRegulationService) loadActiveRegulationDocAndKB(
	ctx context.Context,
	tenantID uint64,
	kbID, knowledgeID string,
) (*types.Knowledge, *types.KnowledgeBase, string, error) {
	if s.knowledgeRepo == nil || s.kbService == nil {
		return nil, nil, "dependencies_unwired", nil
	}
	doc, err := s.knowledgeRepo.GetKnowledgeByIDOnly(ctx, knowledgeID)
	if err != nil {
		return nil, nil, "", err
	}
	if doc == nil || doc.TenantID != tenantID || doc.KnowledgeBaseID != kbID {
		return nil, nil, "knowledge_not_in_scope", nil
	}
	if doc.ParseStatus == types.ParseStatusCancelled ||
		doc.ParseStatus == types.ParseStatusDeleting ||
		types.IsFailedParseStatus(doc.ParseStatus) {
		return nil, nil, "knowledge_not_active", nil
	}

	kb, err := s.kbService.GetKnowledgeBaseByIDOnly(ctx, kbID)
	if err != nil {
		return nil, nil, "", err
	}
	if kb == nil || kb.TenantID != tenantID || kb.Type != types.KnowledgeBaseTypeDocument || !kb.IsRegulationModeEnabled() {
		return nil, nil, "regulation_mode_disabled", nil
	}
	return doc, kb, "", nil
}

func (s *KnowledgeRegulationService) resolveLabelingModel(
	ctx context.Context,
	kb *types.KnowledgeBase,
	docID string,
	logTag string,
) chat.Chat {
	if s.modelService == nil || kb == nil || strings.TrimSpace(kb.SummaryModelID) == "" {
		return nil
	}
	m, err := s.modelService.GetChatModel(ctx, strings.TrimSpace(kb.SummaryModelID))
	if err != nil {
		logger.Warnf(ctx, "[%s] Labeling model %s unavailable for %s, continuing without LLM: %v",
			logTag, kb.SummaryModelID, docID, err)
		return nil
	}
	return m
}

func (s *KnowledgeRegulationService) listTenantDocumentPeers(
	ctx context.Context,
	tenantID uint64,
	currentKB *types.KnowledgeBase,
) []*types.Knowledge {
	if s.knowledgeRepo == nil {
		return nil
	}
	var kbIDs []string
	seenKB := make(map[string]struct{})
	if s.kbService != nil {
		if kbs, err := s.kbService.ListKnowledgeBasesByTenantID(ctx, tenantID); err == nil {
			for _, kb := range kbs {
				if kb == nil || kb.Type != types.KnowledgeBaseTypeDocument || kb.ID == "" {
					continue
				}
				if _, ok := seenKB[kb.ID]; !ok {
					seenKB[kb.ID] = struct{}{}
					kbIDs = append(kbIDs, kb.ID)
				}
			}
		}
	}
	if currentKB != nil && currentKB.ID != "" {
		if _, ok := seenKB[currentKB.ID]; !ok {
			kbIDs = append(kbIDs, currentKB.ID)
		}
	}

	var peers []*types.Knowledge
	for _, kbID := range kbIDs {
		docs, err := s.knowledgeRepo.ListKnowledgeByKnowledgeBaseID(ctx, tenantID, kbID)
		if err != nil {
			logger.Warnf(ctx, "[RegulationRelations] Failed to list peer documents in space %s: %v", kbID, err)
			continue
		}
		peers = append(peers, docs...)
	}
	return peers
}

type compositeTableIndexer struct {
	engine   *retriever.CompositeRetrieveEngine
	embedder embedding.Embedder
	kbType   string
}

func (c *compositeTableIndexer) BatchIndex(ctx context.Context, indexInfoList []*types.IndexInfo) error {
	if c == nil || c.engine == nil || len(indexInfoList) == 0 {
		return nil
	}
	return c.engine.BatchIndex(ctx, c.embedder, indexInfoList)
}

func (c *compositeTableIndexer) DeleteByChunkIDList(ctx context.Context, chunkIDs []string) error {
	if c == nil || c.engine == nil || len(chunkIDs) == 0 {
		return nil
	}
	dim := 0
	if c.embedder != nil {
		dim = c.embedder.GetDimensions()
	}
	return c.engine.DeleteByChunkIDList(ctx, chunkIDs, dim, c.kbType)
}

func (s *KnowledgeRegulationService) resolveRetrieveEngine(
	ctx context.Context,
	kb *types.KnowledgeBase,
) *retriever.CompositeRetrieveEngine {
	if kb == nil || (!kb.IsVectorEnabled() && !kb.IsKeywordEnabled()) {
		return nil
	}
	registry, ownership, tenantRepo := s.retrieveEngine, s.ownership, s.tenantRepo
	if registry == nil || tenantRepo == nil {
		if kbs, ok := s.kbService.(*knowledgeBaseService); ok && kbs != nil {
			if registry == nil {
				registry = kbs.retrieveEngine
			}
			if ownership == nil {
				ownership = kbs.ownership
			}
			if tenantRepo == nil {
				tenantRepo = kbs.tenantRepo
			}
		}
	}
	if registry == nil || tenantRepo == nil {
		if ks, ok := s.knowledgeService.(*knowledgeService); ok && ks != nil {
			if registry == nil {
				registry = ks.retrieveEngine
			}
			if ownership == nil {
				ownership = ks.ownership
			}
			if tenantRepo == nil {
				tenantRepo = ks.tenantRepo
			}
		}
	}
	if registry == nil {
		return nil
	}
	indexCtx := ctx
	if tenantRepo != nil {
		if tenantInfo, err := tenantRepo.GetTenantByID(ctx, kb.TenantID); err == nil && tenantInfo != nil {
			indexCtx = context.WithValue(indexCtx, types.TenantInfoContextKey, tenantInfo)
		}
	}
	engine, err := retriever.CreateRetrieveEngineForKB(indexCtx, registry, ownership, kb.TenantID, kb.VectorStoreID)
	if err != nil {
		logger.Warnf(ctx, "[Regulation] Failed to resolve retrieve engine for space %s: %v", kb.ID, err)
		return nil
	}
	return engine
}

func (s *KnowledgeRegulationService) resolveTableIndexer(
	ctx context.Context,
	kb *types.KnowledgeBase,
) regulation.TableChunkIndexer {
	if s.tableIndexer != nil {
		return s.tableIndexer
	}
	if kb == nil || (!kb.IsVectorEnabled() && !kb.IsKeywordEnabled()) {
		return nil
	}

	var embedder embedding.Embedder
	if kb.NeedsEmbeddingModel() {
		if s.modelService == nil || strings.TrimSpace(kb.EmbeddingModelID) == "" {
			return nil
		}
		var err error
		embedder, err = s.modelService.GetEmbeddingModel(ctx, strings.TrimSpace(kb.EmbeddingModelID))
		if err != nil {
			logger.Warnf(ctx, "[RegulationTables] Embedding model %s unavailable for space %s, saving table chunks without vector index: %v",
				kb.EmbeddingModelID, kb.ID, err)
			return nil
		}
	}

	engine := s.resolveRetrieveEngine(ctx, kb)
	if engine == nil {
		return nil
	}
	return &compositeTableIndexer{
		engine:   engine,
		embedder: embedder,
		kbType:   kb.Type,
	}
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
