package regulation

import (
	"context"
	"sort"
	"strings"

	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// CreateCitationCorrectionRequest captures a Member's judgment marking an answer
// citation as mis-retrieved and optionally binding the correct Clause (Wave 2.6).
type CreateCitationCorrectionRequest struct {
	SessionID          string `json:"session_id,omitempty"`
	MessageID          string `json:"message_id,omitempty"`
	Query              string `json:"query" binding:"required"`
	WrongKnowledgeID   string `json:"wrong_knowledge_id" binding:"required"`
	WrongClauseKey     string `json:"wrong_clause_key" binding:"required"`
	CorrectKnowledgeID string `json:"correct_knowledge_id,omitempty"`
	CorrectClauseKey   string `json:"correct_clause_key,omitempty"`
	IsTrapCandidate    bool   `json:"is_trap_candidate,omitempty"`
}

// CreateCitationCorrectionResult is returned by POST /api/v1/citation-corrections.
type CreateCitationCorrectionResult struct {
	Correction       *types.CitationCorrection `json:"correction"`
	TrainingSampleID string                    `json:"training_sample_id,omitempty"`
}

// CreateCitationCorrection enforces fail-closed Space RBAC, records a
// CitationCorrection, and automatically creates an active TrainingSample when
// a correct Clause is bound.
//
// Permission rules (CODING_STANDARDS.md Section 1):
//   - Authenticated human Member only (Member API Keys and Tenant API Keys are rejected).
//   - Caller MUST hold Editor or Space Admin on wrong_knowledge_id's Space
//     (Viewer and Contributor receive 403 Forbidden).
//   - When correct_knowledge_id is provided, caller MUST hold Viewer+ read
//     access on correct_knowledge_id's Space (prevents cross-Space probing).
func (s *TrainingService) CreateCitationCorrection(
	ctx context.Context,
	req *CreateCitationCorrectionRequest,
) (*CreateCitationCorrectionResult, error) {
	if req == nil {
		return nil, apperrors.NewBadRequestError("citation correction payload is required")
	}

	// Reject API key principals fail-closed even if invoked outside the Gin gate.
	if types.IsMemberAPIKeyContext(ctx) {
		return nil, apperrors.NewForbiddenError("Member API keys cannot submit citation corrections")
	}
	if _, isTenantAPIKey := types.TenantAPIKeyScopeFromContext(ctx); isTenantAPIKey {
		return nil, apperrors.NewForbiddenError("API keys cannot submit citation corrections")
	}

	caller := types.CallerFromContext(ctx)
	if strings.TrimSpace(caller.UserID) == "" {
		return nil, apperrors.NewUnauthorizedError("Unauthorized")
	}

	query := strings.TrimSpace(req.Query)
	wrongKID := strings.TrimSpace(req.WrongKnowledgeID)
	wrongClauseKey := strings.TrimSpace(req.WrongClauseKey)
	correctKID := strings.TrimSpace(req.CorrectKnowledgeID)
	correctClauseKey := strings.TrimSpace(req.CorrectClauseKey)

	if query == "" {
		return nil, apperrors.NewBadRequestError("query is required")
	}
	if wrongKID == "" || wrongClauseKey == "" {
		return nil, apperrors.NewBadRequestError("wrong_knowledge_id and wrong_clause_key are required")
	}
	if (correctKID == "") != (correctClauseKey == "") {
		return nil, apperrors.NewBadRequestError("correct_knowledge_id and correct_clause_key must both be provided when binding a correct clause")
	}

	// 1. Resolve wrong document & require Editor+ on its Space.
	wrongDoc, err := s.knowledgeRepo.GetKnowledgeByIDOnly(ctx, wrongKID)
	if err != nil {
		if isNotFoundError(err) {
			return nil, apperrors.NewNotFoundError("Document not found")
		}
		return nil, err
	}
	if wrongDoc == nil {
		return nil, apperrors.NewNotFoundError("Document not found")
	}

	wrongKB, err := s.kbService.GetKnowledgeBaseByIDOnly(ctx, wrongDoc.KnowledgeBaseID)
	if err != nil {
		if isNotFoundError(err) {
			return nil, apperrors.NewNotFoundError("Space not found")
		}
		return nil, err
	}
	if wrongKB == nil {
		return nil, apperrors.NewNotFoundError("Space not found")
	}

	wrongGrant, err := s.resolveSpaceAccess(ctx, wrongKB, types.OrgRoleEditor)
	if err != nil {
		return nil, err
	}
	if !wrongGrant.SpaceRole.HasPermission(types.SpaceRoleEditor) {
		return nil, apperrors.NewForbiddenError("Permission denied: submitting citation corrections requires Editor or Space Admin role on the Space")
	}

	// 2. When binding a correct document, verify Viewer+ read access on its Space
	//    and resolve positive clause text before mutating persistence.
	var correctDoc *types.Knowledge
	var positiveText string
	var wrongText string
	if correctKID != "" {
		correctDoc, err = s.knowledgeRepo.GetKnowledgeByIDOnly(ctx, correctKID)
		if err != nil {
			if isNotFoundError(err) {
				return nil, apperrors.NewNotFoundError("Correct document not found")
			}
			return nil, err
		}
		if correctDoc == nil {
			return nil, apperrors.NewNotFoundError("Correct document not found")
		}

		correctKB, kbErr := s.kbService.GetKnowledgeBaseByIDOnly(ctx, correctDoc.KnowledgeBaseID)
		if kbErr != nil {
			if isNotFoundError(kbErr) {
				return nil, apperrors.NewNotFoundError("Correct document Space not found")
			}
			return nil, kbErr
		}
		if correctKB == nil {
			return nil, apperrors.NewNotFoundError("Correct document Space not found")
		}

		if _, readErr := s.resolveSpaceAccess(ctx, correctKB, types.OrgRoleViewer); readErr != nil {
			return nil, readErr
		}

		positiveText, err = snapshotClauseText(ctx, s.chunkRepo, s.regRepo, correctDoc, correctClauseKey)
		if err != nil {
			return nil, err
		}
		if strings.TrimSpace(positiveText) == "" {
			return nil, apperrors.NewNotFoundError("Correct clause text not found")
		}

		wrongText, err = snapshotClauseText(ctx, s.chunkRepo, s.regRepo, wrongDoc, wrongClauseKey)
		if err != nil {
			return nil, err
		}
	}

	tenantID := wrongDoc.TenantID
	if tenantID == 0 {
		tenantID = wrongGrant.Caller.TenantID
	}

	correction := &types.CitationCorrection{
		TenantID:           tenantID,
		SessionID:          optionalTrimmedPtr(req.SessionID),
		MessageID:          optionalTrimmedPtr(req.MessageID),
		Query:              query,
		WrongKnowledgeID:   &wrongKID,
		WrongClauseKey:     &wrongClauseKey,
		CorrectKnowledgeID: optionalTrimmedPtr(correctKID),
		CorrectClauseKey:   optionalTrimmedPtr(correctClauseKey),
		IsTrapCandidate:    req.IsTrapCandidate,
		CorrectedBy:        wrongGrant.Caller.UserID,
	}
	if err := s.trainingRepo.CreateCitationCorrection(ctx, correction); err != nil {
		return nil, err
	}

	result := &CreateCitationCorrectionResult{
		Correction: correction,
	}

	if correctKID != "" && correctClauseKey != "" {
		negatives := types.TrainingNegativeList{}
		if strings.TrimSpace(wrongText) != "" && !(wrongKID == correctKID && wrongClauseKey == correctClauseKey) {
			negatives = append(negatives, types.TrainingNegative{
				KnowledgeID: wrongKID,
				ClauseKey:   wrongClauseKey,
				Text:        wrongText,
				Origin:      "correction",
			})
		}

		sample := &types.TrainingSample{
			TenantID:            tenantID,
			Query:               query,
			PositiveKnowledgeID: correctKID,
			PositiveClauseKey:   correctClauseKey,
			PositiveText:        positiveText,
			Negatives:           negatives,
			Origin:              types.TrainingSampleOriginCorrection,
			CorrectionID:        &correction.ID,
			State:               types.TrainingSampleStateActive,
		}
		if err := s.trainingRepo.CreateTrainingSample(ctx, sample); err != nil {
			return nil, err
		}
		result.TrainingSampleID = sample.ID
	}

	return result, nil
}

func optionalTrimmedPtr(s string) *string {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return nil
	}
	return &trimmed
}

// snapshotClauseText resolves the canonical text snapshot for (doc, clauseKey)
// by joining ordered text chunks matching clauseKey, falling back to direct
// chunk ID match (for legacy chunk-id citations) and then RegulationClause metadata.
func snapshotClauseText(
	ctx context.Context,
	chunkRepo interfaces.ChunkRepository,
	regRepo interfaces.RegulationRepository,
	doc *types.Knowledge,
	clauseKey string,
) (string, error) {
	if doc == nil {
		return "", nil
	}
	clauseKey = strings.TrimSpace(clauseKey)
	if clauseKey == "" {
		return "", nil
	}

	if chunkRepo != nil {
		chunks, err := chunkRepo.ListChunksByKnowledgeID(ctx, doc.TenantID, doc.ID)
		if err != nil {
			return "", err
		}
		matched := make([]*types.Chunk, 0, 4)
		for _, c := range chunks {
			if c != nil && c.ClauseKey == clauseKey && strings.TrimSpace(c.Content) != "" {
				matched = append(matched, c)
			}
		}
		if len(matched) == 0 {
			// Fallback when caller passed a chunk ID label instead of a structural clause key.
			for _, c := range chunks {
				if c != nil && c.ID == clauseKey && strings.TrimSpace(c.Content) != "" {
					matched = append(matched, c)
					break
				}
			}
		}
		if len(matched) > 0 {
			sort.SliceStable(matched, func(i, j int) bool {
				if matched[i].ChunkIndex != matched[j].ChunkIndex {
					return matched[i].ChunkIndex < matched[j].ChunkIndex
				}
				return matched[i].StartAt < matched[j].StartAt
			})
			parts := make([]string, 0, len(matched))
			for _, c := range matched {
				parts = append(parts, strings.TrimSpace(c.Content))
			}
			return strings.Join(parts, "\n"), nil
		}
	}

	if regRepo != nil {
		clause, err := regRepo.GetClauseByKey(ctx, doc.ID, clauseKey)
		if err == nil && clause != nil {
			parts := make([]string, 0, 3)
			if b := strings.TrimSpace(clause.Breadcrumb); b != "" {
				parts = append(parts, b)
			}
			if l := strings.TrimSpace(clause.Label); l != "" {
				parts = append(parts, l)
			}
			if p := strings.TrimSpace(clause.PlainInterpretation); p != "" {
				parts = append(parts, p)
			}
			return strings.Join(parts, "\n"), nil
		}
		if err != nil && !isNotFoundError(err) {
			return "", err
		}
	}

	return "", nil
}
