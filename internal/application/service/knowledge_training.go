package service

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Tencent/WeKnora/internal/application/service/regulation"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/hibiken/asynq"
)

// KnowledgeTrainingService executes Wave 2.7 asynchronous training pipeline tasks:
//   - regulation:synthesize     (Teacher Model frontline query synthesis)
//   - regulation:mine_negatives (Q19 3-layer false-negative hard-negative mining)
type KnowledgeTrainingService struct {
	trainingService *regulation.TrainingService
}

// NewKnowledgeTrainingService constructs the Asynq TaskHandler for Wave 2.7 training tasks.
func NewKnowledgeTrainingService(trainingService *regulation.TrainingService) interfaces.TaskHandler {
	return &KnowledgeTrainingService{
		trainingService: trainingService,
	}
}

// Handle dispatches regulation training tasks by task type.
func (s *KnowledgeTrainingService) Handle(ctx context.Context, task *asynq.Task) error {
	if task == nil || s.trainingService == nil {
		return nil
	}
	switch task.Type() {
	case types.TypeRegulationSynthesize:
		return s.handleSynthesize(ctx, task)
	case types.TypeRegulationMineNegatives:
		return s.handleMineNegatives(ctx, task)
	default:
		return fmt.Errorf("unexpected regulation training task type: %s", task.Type())
	}
}

func (s *KnowledgeTrainingService) handleSynthesize(ctx context.Context, task *asynq.Task) error {
	var payload types.RegulationSynthesizePayload
	if err := json.Unmarshal(task.Payload(), &payload); err != nil {
		return fmt.Errorf("unmarshal regulation synthesize payload: %w", err)
	}
	if payload.TenantID > 0 {
		ctx = types.WithExecutionTenant(ctx, payload.TenantID)
		ctx = context.WithValue(ctx, types.TenantIDContextKey, payload.TenantID)
	}
	if payload.Language != "" {
		ctx = context.WithValue(ctx, types.LanguageContextKey, payload.Language)
	}

	res, err := s.trainingService.SynthesizeForClauses(ctx, regulation.SynthesizeForClausesInput{
		KnowledgeID:    payload.KnowledgeID,
		ClauseKeys:     payload.ClauseKeys,
		MaxClauses:     payload.MaxClauses,
		TeacherModelID: payload.TeacherModelID,
	})
	if err != nil {
		return err
	}
	logger.Infof(ctx, "[RegulationSynthesize] Document %s processed=%d clauses, created=%d samples, enqueued_mining=%d",
		payload.KnowledgeID, res.ProcessedClauses, res.SamplesCreated, res.EnqueuedMiningTasks)
	return nil
}

func (s *KnowledgeTrainingService) handleMineNegatives(ctx context.Context, task *asynq.Task) error {
	var payload types.RegulationMineNegativesPayload
	if err := json.Unmarshal(task.Payload(), &payload); err != nil {
		return fmt.Errorf("unmarshal regulation mine_negatives payload: %w", err)
	}
	if payload.TenantID > 0 {
		ctx = types.WithExecutionTenant(ctx, payload.TenantID)
		ctx = context.WithValue(ctx, types.TenantIDContextKey, payload.TenantID)
	}

	sampleIDs := make([]string, 0, len(payload.SampleIDs)+1)
	if id := strings.TrimSpace(payload.SampleID); id != "" {
		sampleIDs = append(sampleIDs, id)
	}
	for _, id := range payload.SampleIDs {
		if trimmed := strings.TrimSpace(id); trimmed != "" {
			sampleIDs = append(sampleIDs, trimmed)
		}
	}

	for _, id := range sampleIDs {
		res, err := s.trainingService.MineHardNegatives(ctx, regulation.MineHardNegativesInput{
			SampleID: id,
			TopK:     payload.TopK,
		})
		if err != nil {
			return err
		}
		logger.Infof(ctx, "[RegulationMineNegatives] Sample %s retrieved=%d L1=%d L2=%d L3=%d saved=%d",
			id, res.RetrievedCount, res.AfterLayer1Count, res.AfterLayer2Count, res.AfterLayer3Count, len(res.SavedNegatives))
	}
	return nil
}
