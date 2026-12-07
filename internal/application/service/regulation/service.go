package regulation

import (
	"context"
	"errors"
	"sort"
	"strings"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/application/repository"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"gorm.io/gorm"
)

// Service implements interfaces.RegulationService with fail-closed Space Role
// enforcement through access.ResolveKB (CODING_STANDARDS.md Section 1).
type Service struct {
	regRepo       interfaces.RegulationRepository
	knowledgeRepo interfaces.KnowledgeRepository
	chunkRepo     interfaces.ChunkRepository
	kbService     interfaces.KnowledgeBaseService
	kbShares      interfaces.KBShareService
	agentShares   interfaces.AgentShareService
	spaceRoles    interfaces.SpaceMemberService
}

// NewService constructs a RegulationService.
func NewService(
	regRepo interfaces.RegulationRepository,
	knowledgeRepo interfaces.KnowledgeRepository,
	chunkRepo interfaces.ChunkRepository,
	kbService interfaces.KnowledgeBaseService,
	kbShares interfaces.KBShareService,
	agentShares interfaces.AgentShareService,
	spaceRoles interfaces.SpaceMemberService,
) interfaces.RegulationService {
	return &Service{
		regRepo:       regRepo,
		knowledgeRepo: knowledgeRepo,
		chunkRepo:     chunkRepo,
		kbService:     kbService,
		kbShares:      kbShares,
		agentShares:   agentShares,
		spaceRoles:    spaceRoles,
	}
}

func (s *Service) resolveSpaceAccess(
	ctx context.Context,
	kb *types.KnowledgeBase,
	required types.OrgMemberRole,
) (*access.KBAccess, error) {
	var spaceRoles access.SpaceRoleLookup
	if s.spaceRoles != nil {
		spaceRoles = s.spaceRoles
	}
	var kbShares access.KBShareLookup
	if s.kbShares != nil {
		kbShares = s.kbShares
	}
	var agentShares access.AgentShareLookup
	if s.agentShares != nil {
		agentShares = s.agentShares
	}
	grant, err := access.ResolveKB(ctx, access.KBRequest{
		Caller:     types.CallerFromContext(ctx),
		SpaceRoles: spaceRoles,
	}, kb, required, kbShares, agentShares)
	if err != nil {
		return nil, mapAccessError(err)
	}
	return grant, nil
}

func mapAccessError(err error) error {
	switch {
	case errors.Is(err, access.ErrUnauthorized):
		return apperrors.NewUnauthorizedError("Unauthorized")
	case errors.Is(err, access.ErrNotFound):
		return apperrors.NewNotFoundError("Space not found")
	case errors.Is(err, access.ErrForbidden):
		return apperrors.NewForbiddenError("Permission denied")
	default:
		if appErr, ok := apperrors.IsAppError(err); ok {
			return appErr
		}
		return err
	}
}

func isNotFoundError(err error) bool {
	return errors.Is(err, gorm.ErrRecordNotFound) ||
		errors.Is(err, repository.ErrKnowledgeNotFound) ||
		errors.Is(err, repository.ErrRegulationClauseNotFound) ||
		errors.Is(err, repository.ErrSupersedeCandidateNotFound) ||
		errors.Is(err, access.ErrNotFound)
}

// UpdateKnowledgeRegulationMetadata patches a Document's regulatory metadata
// after enforcing fail-closed Space Role ownership:
//   - Space Admin / Editor: any Document in the Space
//   - Contributor: only Documents uploaded by the caller (doc.CreatorID == caller.UserID)
//   - Viewer / non-members: 403 Forbidden
//
// Stamps "manual" on every updated field in regulation_meta_source and sets
// effectiveness_source = "manual" whenever effectiveness_status is patched.
func (s *Service) UpdateKnowledgeRegulationMetadata(
	ctx context.Context,
	knowledgeID string,
	patch *types.RegulationMetadataUpdate,
) (*types.Knowledge, error) {
	knowledgeID = strings.TrimSpace(knowledgeID)
	if knowledgeID == "" {
		return nil, apperrors.NewBadRequestError("knowledge id is required")
	}
	if patch == nil {
		return nil, apperrors.NewBadRequestError("metadata update payload is required")
	}

	doc, err := s.knowledgeRepo.GetKnowledgeByIDOnly(ctx, knowledgeID)
	if err != nil {
		if isNotFoundError(err) {
			return nil, apperrors.NewNotFoundError("Document not found")
		}
		return nil, err
	}
	if doc == nil {
		return nil, apperrors.NewNotFoundError("Document not found")
	}

	kb, err := s.kbService.GetKnowledgeBaseByIDOnly(ctx, doc.KnowledgeBaseID)
	if err != nil {
		if isNotFoundError(err) {
			return nil, apperrors.NewNotFoundError("Space not found")
		}
		return nil, err
	}
	if kb == nil {
		return nil, apperrors.NewNotFoundError("Space not found")
	}

	grant, err := s.resolveSpaceAccess(ctx, kb, types.OrgRoleEditor)
	if err != nil {
		return nil, err
	}
	if _, isAPIKey := types.TenantAPIKeyScopeFromContext(ctx); !isAPIKey {
		if !grant.SpaceRole.CanMutateDocument(doc.CreatorID, grant.Caller.UserID) {
			return nil, apperrors.NewForbiddenError("Permission denied: contributors can only edit regulatory metadata on documents they uploaded")
		}
	}

	updates := make(map[string]any)
	metaSource := cloneMetaSource(doc.RegulationMetaSource)

	if patch.DocNumber != nil {
		updates["doc_number"] = strings.TrimSpace(*patch.DocNumber)
		metaSource["doc_number"] = types.RegulationMetaSourceManual
	}
	if patch.IssuingAuthority != nil {
		updates["issuing_authority"] = strings.TrimSpace(*patch.IssuingAuthority)
		metaSource["issuing_authority"] = types.RegulationMetaSourceManual
	}
	if patch.EffectiveDateSet {
		if patch.EffectiveDate == nil || strings.TrimSpace(*patch.EffectiveDate) == "" {
			updates["effective_date"] = nil
		} else {
			dt, parseErr := ParseISODateStrict(*patch.EffectiveDate)
			if parseErr != nil {
				return nil, apperrors.NewBadRequestError(parseErr.Error())
			}
			updates["effective_date"] = dt
		}
		metaSource["effective_date"] = types.RegulationMetaSourceManual
	}
	if patch.EffectivenessStatus != nil {
		if !patch.EffectivenessStatus.IsValid() {
			return nil, apperrors.NewBadRequestError("invalid effectiveness_status: must be effective, partially_amended, repealed, or not_yet_effective")
		}
		updates["effectiveness_status"] = *patch.EffectivenessStatus
		updates["effectiveness_source"] = types.EffectivenessSourceManual
		metaSource["effectiveness_status"] = types.RegulationMetaSourceManual
	}
	if patch.BusinessLines != nil {
		updates["business_lines"] = types.StringSliceJSON(CleanStringList(*patch.BusinessLines))
		metaSource["business_lines"] = types.RegulationMetaSourceManual
	}

	if len(updates) == 0 {
		return doc, nil
	}
	updates["regulation_meta_source"] = types.StringMapJSON(metaSource)

	if err := s.regRepo.UpdateKnowledgeRegulationMeta(ctx, doc.ID, updates); err != nil {
		if isNotFoundError(err) {
			return nil, apperrors.NewNotFoundError("Document not found")
		}
		return nil, err
	}

	if patch.EffectiveDateSet {
		// Best-effort re-orientation of pending new_version candidates touching this Document
		// so updated effective_date metadata is immediately reflected in stored ordering.
		_ = ReorientPendingSupersedeCandidatesForDoc(ctx, s.regRepo, doc.KnowledgeBaseID, doc.ID)
	}

	updated, err := s.knowledgeRepo.GetKnowledgeByIDOnly(ctx, doc.ID)
	if err != nil {
		return nil, err
	}
	return updated, nil
}

// ListSupersedeCandidates lists Supersede Candidates in kbID (Viewer+ required).
func (s *Service) ListSupersedeCandidates(
	ctx context.Context,
	kbID string,
	state types.SupersedeState,
) ([]*types.SupersedeCandidate, error) {
	kbID = strings.TrimSpace(kbID)
	if kbID == "" {
		return nil, apperrors.NewBadRequestError("space id is required")
	}
	if state != "" && !state.IsValid() {
		return nil, apperrors.NewBadRequestError("invalid state filter: must be pending, marked_repealed, marked_partial, or dismissed")
	}

	kb, err := s.kbService.GetKnowledgeBaseByIDOnly(ctx, kbID)
	if err != nil {
		if isNotFoundError(err) {
			return nil, apperrors.NewNotFoundError("Space not found")
		}
		return nil, err
	}
	if kb == nil {
		return nil, apperrors.NewNotFoundError("Space not found")
	}

	if _, err := s.resolveSpaceAccess(ctx, kb, types.OrgRoleViewer); err != nil {
		return nil, err
	}

	items, err := s.regRepo.ListSupersedeCandidatesByKB(ctx, kb.ID, state)
	if err != nil {
		return nil, err
	}
	if items == nil {
		items = []*types.SupersedeCandidate{}
	}
	return items, nil
}

// ResolveSupersedeCandidate resolves a Supersede Candidate (Editor+ ONLY:
// SpaceAdmin or Editor; rejects Viewer and Contributor with 403 Forbidden).
func (s *Service) ResolveSupersedeCandidate(
	ctx context.Context,
	candidateID string,
	action types.SupersedeAction,
	oldKnowledgeID string,
) (*types.SupersedeCandidate, error) {
	candidateID = strings.TrimSpace(candidateID)
	if candidateID == "" {
		return nil, apperrors.NewBadRequestError("candidate id is required")
	}
	if !action.IsValid() {
		return nil, apperrors.NewBadRequestError("invalid supersede action: must be mark_repealed, mark_partial, or dismiss")
	}

	cand, err := s.regRepo.GetSupersedeCandidate(ctx, candidateID)
	if err != nil {
		if isNotFoundError(err) {
			return nil, apperrors.NewNotFoundError("Supersede candidate not found")
		}
		return nil, err
	}

	kb, err := s.kbService.GetKnowledgeBaseByIDOnly(ctx, cand.KnowledgeBaseID)
	if err != nil {
		if isNotFoundError(err) {
			return nil, apperrors.NewNotFoundError("Space not found")
		}
		return nil, err
	}
	if kb == nil {
		return nil, apperrors.NewNotFoundError("Space not found")
	}

	grant, err := s.resolveSpaceAccess(ctx, kb, types.OrgRoleEditor)
	if err != nil {
		return nil, err
	}
	if !grant.SpaceRole.HasPermission(types.SpaceRoleEditor) {
		return nil, apperrors.NewForbiddenError("Permission denied: resolving supersede candidates requires Editor or Space Admin role")
	}

	return ApplySupersedeResolution(ctx, s.regRepo, cand.ID, action, grant.Caller.UserID, oldKnowledgeID)
}

// GetRegulationClause returns a single Clause and its backing text Chunks for
// knowledgeID + clauseKey (Viewer+ required).
func (s *Service) GetRegulationClause(
	ctx context.Context,
	knowledgeID, clauseKey string,
) (*types.RegulationClauseDetail, error) {
	knowledgeID = strings.TrimSpace(knowledgeID)
	clauseKey = strings.TrimSpace(clauseKey)
	if knowledgeID == "" || clauseKey == "" {
		return nil, apperrors.NewBadRequestError("knowledge id and clause key are required")
	}

	doc, err := s.knowledgeRepo.GetKnowledgeByIDOnly(ctx, knowledgeID)
	if err != nil {
		if isNotFoundError(err) {
			return nil, apperrors.NewNotFoundError("Document not found")
		}
		return nil, err
	}
	if doc == nil {
		return nil, apperrors.NewNotFoundError("Document not found")
	}

	kb, err := s.kbService.GetKnowledgeBaseByIDOnly(ctx, doc.KnowledgeBaseID)
	if err != nil {
		if isNotFoundError(err) {
			return nil, apperrors.NewNotFoundError("Space not found")
		}
		return nil, err
	}
	if kb == nil {
		return nil, apperrors.NewNotFoundError("Space not found")
	}

	if _, err := s.resolveSpaceAccess(ctx, kb, types.OrgRoleViewer); err != nil {
		return nil, err
	}

	clause, err := s.regRepo.GetClauseByKey(ctx, doc.ID, clauseKey)
	if err != nil {
		if isNotFoundError(err) {
			return nil, apperrors.NewNotFoundError("Regulation clause not found")
		}
		return nil, err
	}

	chunks, err := s.chunkRepo.ListChunksByKnowledgeID(ctx, doc.TenantID, doc.ID)
	if err != nil {
		return nil, err
	}

	matched := make([]*types.Chunk, 0)
	for _, c := range chunks {
		if c != nil && c.ClauseKey == clause.ClauseKey {
			matched = append(matched, c)
		}
	}
	sort.SliceStable(matched, func(i, j int) bool {
		if matched[i].ChunkIndex != matched[j].ChunkIndex {
			return matched[i].ChunkIndex < matched[j].ChunkIndex
		}
		return matched[i].StartAt < matched[j].StartAt
	})

	projections := make([]types.RegulationClauseChunk, 0, len(matched))
	for _, c := range matched {
		projections = append(projections, types.RegulationClauseChunk{
			ID:             c.ID,
			Content:        c.Content,
			ContextHeader:  c.ContextHeader,
			SourceLocators: c.SourceLocators,
		})
	}

	return &types.RegulationClauseDetail{
		ID:              clause.ID,
		KnowledgeID:     clause.KnowledgeID,
		KnowledgeBaseID: clause.KnowledgeBaseID,
		ClauseKey:       clause.ClauseKey,
		Label:           clause.Label,
		Breadcrumb:      clause.Breadcrumb,
		Ordinal:         clause.Ordinal,
		Chunks:          projections,
	}, nil
}
