package regulation

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/application/repository"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

const (
	// DefaultTrainingExportsDir is the container-mounted directory for exported zip bundles.
	DefaultTrainingExportsDir = "/data/files/training_exports"
	// DefaultRerankerModelsDir matches MIVO_RERANKER_MODELS_DIR in docker-compose.mivo.yml.
	DefaultRerankerModelsDir = "/models/reranker"
	// DefaultRerankerBaseModel is the HuggingFace base model targeted in ADR-0007.
	DefaultRerankerBaseModel = "BAAI/bge-reranker-v2-m3"
	// ExportBundleSchemaVersion matches trainer/dataset.py SUPPORTED_SCHEMA_VERSION.
	ExportBundleSchemaVersion = 1

	defaultMaxModelUploadBytes    int64 = 4 << 30 // 4 GiB compressed weights archive
	defaultMaxModelExtractedBytes int64 = 8 << 30 // 8 GiB total extracted files
	maxModelArchiveEntries              = 512
	evalFloatTolerance                  = 1e-9
)

var (
	sha256Hex64RE  = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)
	windowsDriveRE = regexp.MustCompile(`^[A-Za-z]:`)
)

// TrainingConfigResponse matches GET/PUT /api/v1/training/config.
type TrainingConfigResponse struct {
	TeacherModelID           string                     `json:"teacher_model_id"`
	RerankerActiveVersion    string                     `json:"reranker_active_version"`
	RerankerCandidateVersion *string                    `json:"reranker_candidate_version"`
	Stats                    *types.TrainingSampleStats `json:"stats"`
}

// UpdateTrainingConfigRequest matches PUT /api/v1/training/config.
type UpdateTrainingConfigRequest struct {
	TeacherModelID string `json:"teacher_model_id"`
}

// GoldenItemInput matches POST /api/v1/training/golden-items and PUT /api/v1/training/golden-items/:id.
type GoldenItemInput struct {
	Query       string                 `json:"query" binding:"required"`
	Expected    types.ClauseRefList    `json:"expected" binding:"required"`
	Distractors types.ClauseRefList    `json:"distractors,omitempty"`
	IsTrap      bool                   `json:"is_trap"`
	Origin      types.GoldenItemOrigin `json:"origin,omitempty"`
}

// TrainingServiceOption customizes TrainingService paths, clients, or limits.
type TrainingServiceOption func(*TrainingService)

// WithRerankerClient injects a custom RerankerClient (e.g. httptest or mock client).
func WithRerankerClient(client RerankerClient) TrainingServiceOption {
	return func(s *TrainingService) {
		s.rerankerClient = client
	}
}

// WithCandidateRetriever injects a custom CandidateRetriever for mining and evaluation.
func WithCandidateRetriever(retriever CandidateRetriever) TrainingServiceOption {
	return func(s *TrainingService) {
		s.candidateRetriever = retriever
	}
}

// WithExportDir overrides the directory where training export zips are written.
func WithExportDir(dir string) TrainingServiceOption {
	return func(s *TrainingService) {
		if trimmed := strings.TrimSpace(dir); trimmed != "" {
			s.exportDir = trimmed
		}
	}
}

// WithModelsDir overrides the directory where uploaded reranker versions are extracted.
func WithModelsDir(dir string) TrainingServiceOption {
	return func(s *TrainingService) {
		if trimmed := strings.TrimSpace(dir); trimmed != "" {
			s.modelsDir = trimmed
		}
	}
}

// WithModelSizeLimits overrides maximum compressed upload and uncompressed extraction sizes.
func WithModelSizeLimits(maxUploadBytes, maxExtractedBytes int64) TrainingServiceOption {
	return func(s *TrainingService) {
		if maxUploadBytes > 0 {
			s.maxModelUploadBytes = maxUploadBytes
		}
		if maxExtractedBytes > 0 {
			s.maxModelExtractedBytes = maxExtractedBytes
		}
	}
}

// WithNowFunc overrides the wall clock (useful for deterministic unit tests).
func WithNowFunc(fn func() time.Time) TrainingServiceOption {
	return func(s *TrainingService) {
		if fn != nil {
			s.nowFunc = fn
		}
	}
}

// TrainingService implements Wave 2.6 Citation Corrections, Wave 2.7 Teacher
// Synthesis + 3-Layer Hard Negative Mining, and Wave 2.10 Export/Import, Local
// Golden Dataset Gatekeeper Evaluation, Promotion, and Rollback.
type TrainingService struct {
	trainingRepo       interfaces.TrainingRepository
	regRepo            interfaces.RegulationRepository
	knowledgeRepo      interfaces.KnowledgeRepository
	chunkRepo          interfaces.ChunkRepository
	kbRepo             interfaces.KnowledgeBaseRepository
	kbService          interfaces.KnowledgeBaseService
	kbShares           interfaces.KBShareService
	agentShares        interfaces.AgentShareService
	spaceRoles         interfaces.SpaceMemberService
	modelService       interfaces.ModelService
	systemSettingSvc   interfaces.SystemSettingService
	taskEnqueuer       interfaces.TaskEnqueuer
	rerankerClient     RerankerClient
	candidateRetriever CandidateRetriever

	exportDir              string
	modelsDir              string
	maxModelUploadBytes    int64
	maxModelExtractedBytes int64
	nowFunc                func() time.Time
}

// NewTrainingService constructs the dig-wired TrainingService with production defaults.
func NewTrainingService(
	trainingRepo interfaces.TrainingRepository,
	regRepo interfaces.RegulationRepository,
	knowledgeRepo interfaces.KnowledgeRepository,
	chunkRepo interfaces.ChunkRepository,
	kbRepo interfaces.KnowledgeBaseRepository,
	kbService interfaces.KnowledgeBaseService,
	kbShares interfaces.KBShareService,
	agentShares interfaces.AgentShareService,
	spaceRoles interfaces.SpaceMemberService,
	modelService interfaces.ModelService,
	systemSettingSvc interfaces.SystemSettingService,
	taskEnqueuer interfaces.TaskEnqueuer,
) *TrainingService {
	return NewTrainingServiceWithOptions(
		trainingRepo,
		regRepo,
		knowledgeRepo,
		chunkRepo,
		kbRepo,
		kbService,
		kbShares,
		agentShares,
		spaceRoles,
		modelService,
		systemSettingSvc,
		taskEnqueuer,
	)
}

// NewTrainingServiceWithOptions constructs TrainingService with optional test/runtime overrides.
func NewTrainingServiceWithOptions(
	trainingRepo interfaces.TrainingRepository,
	regRepo interfaces.RegulationRepository,
	knowledgeRepo interfaces.KnowledgeRepository,
	chunkRepo interfaces.ChunkRepository,
	kbRepo interfaces.KnowledgeBaseRepository,
	kbService interfaces.KnowledgeBaseService,
	kbShares interfaces.KBShareService,
	agentShares interfaces.AgentShareService,
	spaceRoles interfaces.SpaceMemberService,
	modelService interfaces.ModelService,
	systemSettingSvc interfaces.SystemSettingService,
	taskEnqueuer interfaces.TaskEnqueuer,
	opts ...TrainingServiceOption,
) *TrainingService {
	exportDir := strings.TrimSpace(os.Getenv("MIVO_TRAINING_EXPORTS_DIR"))
	if exportDir == "" {
		exportDir = DefaultTrainingExportsDir
	}
	modelsDir := strings.TrimSpace(os.Getenv("MIVO_RERANKER_MODELS_DIR"))
	if modelsDir == "" {
		modelsDir = DefaultRerankerModelsDir
	}

	svc := &TrainingService{
		trainingRepo:           trainingRepo,
		regRepo:                regRepo,
		knowledgeRepo:          knowledgeRepo,
		chunkRepo:              chunkRepo,
		kbRepo:                 kbRepo,
		kbService:              kbService,
		kbShares:               kbShares,
		agentShares:            agentShares,
		spaceRoles:             spaceRoles,
		modelService:           modelService,
		systemSettingSvc:       systemSettingSvc,
		taskEnqueuer:           taskEnqueuer,
		rerankerClient:         NewRerankerAdminClientFromEnv(),
		candidateRetriever:     NewHybridSearchCandidateRetriever(kbRepo, kbService),
		exportDir:              exportDir,
		modelsDir:              modelsDir,
		maxModelUploadBytes:    defaultMaxModelUploadBytes,
		maxModelExtractedBytes: defaultMaxModelExtractedBytes,
		nowFunc:                time.Now,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(svc)
		}
	}
	return svc
}

func (s *TrainingService) nowUTC() time.Time {
	if s.nowFunc != nil {
		return s.nowFunc().UTC()
	}
	return time.Now().UTC()
}

func (s *TrainingService) resolveSpaceAccess(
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

func (s *TrainingService) resolveTeacherModelID(ctx context.Context) string {
	if s.systemSettingSvc == nil {
		return strings.TrimSpace(os.Getenv("MIVO_REGULATION_TEACHER_MODEL_ID"))
	}
	return strings.TrimSpace(s.systemSettingSvc.GetString(
		ctx,
		types.SystemSettingKeyTeacherModel,
		"MIVO_REGULATION_TEACHER_MODEL_ID",
		"",
	))
}

func actorIDFromContext(ctx context.Context) string {
	if uid, ok := types.UserIDFromContext(ctx); ok && strings.TrimSpace(uid) != "" {
		return strings.TrimSpace(uid)
	}
	if caller := types.CallerFromContext(ctx); strings.TrimSpace(caller.UserID) != "" {
		return strings.TrimSpace(caller.UserID)
	}
	return "system"
}

func isTrainingNotFoundError(err error) bool {
	return isNotFoundError(err) ||
		errors.Is(err, repository.ErrTrainingSampleNotFound) ||
		errors.Is(err, repository.ErrGoldenItemNotFound) ||
		errors.Is(err, repository.ErrTrainingExportNotFound) ||
		errors.Is(err, repository.ErrModelVersionNotFound)
}

// GetConfig returns the global Teacher Model configuration, live reranker
// active/candidate version info, and training corpus + Golden Dataset KPIs.
func (s *TrainingService) GetConfig(ctx context.Context) (*TrainingConfigResponse, error) {
	stats, err := s.trainingRepo.TrainingSampleStats(ctx)
	if err != nil {
		return nil, err
	}
	if stats == nil {
		stats = &types.TrainingSampleStats{}
	}

	activeVersion := ""
	var candidateVersion *string
	if s.rerankerClient != nil {
		infoCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		info, infoErr := s.rerankerClient.Info(infoCtx)
		cancel()
		if infoErr == nil && info != nil {
			activeVersion = strings.TrimSpace(info.ActiveVersion)
			candidateVersion = info.CandidateVersion
		}
	}
	if activeVersion == "" {
		if activeMV, mvErr := s.trainingRepo.GetActiveModelVersion(ctx, types.ModelRoleReranker); mvErr == nil && activeMV != nil {
			activeVersion = activeMV.Version
		} else {
			activeVersion = "base"
		}
	}

	return &TrainingConfigResponse{
		TeacherModelID:           s.resolveTeacherModelID(ctx),
		RerankerActiveVersion:    activeVersion,
		RerankerCandidateVersion: candidateVersion,
		Stats:                    stats,
	}, nil
}

// UpdateConfig persists the platform-wide Teacher Model ID (System Admin only).
func (s *TrainingService) UpdateConfig(
	ctx context.Context,
	req *UpdateTrainingConfigRequest,
) (*TrainingConfigResponse, error) {
	if req == nil {
		return nil, apperrors.NewBadRequestError("training config payload is required")
	}
	if s.systemSettingSvc == nil {
		return nil, apperrors.NewInternalServerError("system settings service is unavailable")
	}
	teacherModelID := strings.TrimSpace(req.TeacherModelID)
	if _, err := s.systemSettingSvc.Update(ctx, types.SystemSettingKeyTeacherModel, teacherModelID); err != nil {
		return nil, err
	}
	return s.GetConfig(ctx)
}

// ListSamples returns paginated TrainingSamples filtered by optional origin & state.
func (s *TrainingService) ListSamples(
	ctx context.Context,
	origin types.TrainingSampleOrigin,
	state types.TrainingSampleState,
	page, pageSize int,
) ([]*types.TrainingSample, int64, error) {
	if origin != "" && !origin.IsValid() {
		return nil, 0, apperrors.NewBadRequestError("invalid origin: must be synthetic or correction")
	}
	if state != "" && !state.IsValid() {
		return nil, 0, apperrors.NewBadRequestError("invalid state: must be active or rejected")
	}
	if page < 1 {
		page = 1
	}
	if pageSize < 1 {
		pageSize = 20
	}
	if pageSize > 200 {
		pageSize = 200
	}

	samples, total, err := s.trainingRepo.ListTrainingSamples(ctx, types.TrainingSampleFilter{
		Origin: origin,
		State:  state,
		Limit:  pageSize,
		Offset: (page - 1) * pageSize,
	})
	if err != nil {
		return nil, 0, err
	}
	if samples == nil {
		samples = []*types.TrainingSample{}
	}
	return samples, total, nil
}

// UpdateSampleState transitions a TrainingSample between active and rejected.
func (s *TrainingService) UpdateSampleState(
	ctx context.Context,
	id string,
	state types.TrainingSampleState,
) (*types.TrainingSample, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, apperrors.NewBadRequestError("sample id is required")
	}
	if !state.IsValid() {
		return nil, apperrors.NewBadRequestError("invalid state: must be active or rejected")
	}
	if err := s.trainingRepo.UpdateTrainingSampleState(ctx, id, state, actorIDFromContext(ctx)); err != nil {
		if isTrainingNotFoundError(err) {
			return nil, apperrors.NewNotFoundError("Training sample not found")
		}
		return nil, err
	}
	return s.trainingRepo.GetTrainingSample(ctx, id)
}

// ListGoldenItems lists local-only Golden Dataset items (optionally trap-only).
func (s *TrainingService) ListGoldenItems(ctx context.Context, trapOnly bool) ([]*types.GoldenItem, error) {
	items, err := s.trainingRepo.ListGoldenItems(ctx, trapOnly)
	if err != nil {
		return nil, err
	}
	if items == nil {
		items = []*types.GoldenItem{}
	}
	return items, nil
}

func validateGoldenItemInput(input *GoldenItemInput) error {
	if input == nil {
		return apperrors.NewBadRequestError("golden item payload is required")
	}
	if strings.TrimSpace(input.Query) == "" {
		return apperrors.NewBadRequestError("query is required")
	}
	if len(input.Expected) == 0 {
		return apperrors.NewBadRequestError("expected must contain at least one clause reference")
	}
	for i, ref := range input.Expected {
		if strings.TrimSpace(ref.KnowledgeID) == "" || strings.TrimSpace(ref.ClauseKey) == "" {
			return apperrors.NewBadRequestError(fmt.Sprintf("expected[%d] requires knowledge_id and clause_key", i))
		}
	}
	for i, ref := range input.Distractors {
		if strings.TrimSpace(ref.KnowledgeID) == "" || strings.TrimSpace(ref.ClauseKey) == "" {
			return apperrors.NewBadRequestError(fmt.Sprintf("distractors[%d] requires knowledge_id and clause_key", i))
		}
	}
	if input.Origin != "" && !input.Origin.IsValid() {
		return apperrors.NewBadRequestError("invalid origin: must be manual or correction")
	}
	return nil
}

func normalizeClauseRefs(refs types.ClauseRefList) types.ClauseRefList {
	if len(refs) == 0 {
		return types.ClauseRefList{}
	}
	out := make(types.ClauseRefList, 0, len(refs))
	for _, r := range refs {
		out = append(out, types.ClauseRef{
			KnowledgeID: strings.TrimSpace(r.KnowledgeID),
			ClauseKey:   strings.TrimSpace(r.ClauseKey),
			Title:       strings.TrimSpace(r.Title),
		})
	}
	return out
}

// CreateGoldenItem creates a new local-only Golden Dataset item.
func (s *TrainingService) CreateGoldenItem(ctx context.Context, input *GoldenItemInput) (*types.GoldenItem, error) {
	if err := validateGoldenItemInput(input); err != nil {
		return nil, err
	}
	origin := input.Origin
	if origin == "" {
		origin = types.GoldenItemOriginManual
	}
	tenantID, _ := types.TenantIDFromContext(ctx)
	if tenantID == 0 {
		tenantID = types.CallerFromContext(ctx).TenantID
	}

	item := &types.GoldenItem{
		TenantID:    tenantID,
		Query:       strings.TrimSpace(input.Query),
		Expected:    normalizeClauseRefs(input.Expected),
		Distractors: normalizeClauseRefs(input.Distractors),
		IsTrap:      input.IsTrap,
		Origin:      origin,
		CreatedBy:   actorIDFromContext(ctx),
	}
	if err := s.trainingRepo.CreateGoldenItem(ctx, item); err != nil {
		return nil, err
	}
	return item, nil
}

// UpdateGoldenItem updates an existing Golden Dataset item.
func (s *TrainingService) UpdateGoldenItem(
	ctx context.Context,
	id string,
	input *GoldenItemInput,
) (*types.GoldenItem, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, apperrors.NewBadRequestError("golden item id is required")
	}
	if err := validateGoldenItemInput(input); err != nil {
		return nil, err
	}
	item := &types.GoldenItem{
		ID:          id,
		Query:       strings.TrimSpace(input.Query),
		Expected:    normalizeClauseRefs(input.Expected),
		Distractors: normalizeClauseRefs(input.Distractors),
		IsTrap:      input.IsTrap,
		Origin:      input.Origin,
	}
	if err := s.trainingRepo.UpdateGoldenItem(ctx, item); err != nil {
		if isTrainingNotFoundError(err) {
			return nil, apperrors.NewNotFoundError("Golden Dataset item not found")
		}
		return nil, err
	}
	return s.trainingRepo.GetGoldenItem(ctx, id)
}

// DeleteGoldenItem soft-deletes a Golden Dataset item.
func (s *TrainingService) DeleteGoldenItem(ctx context.Context, id string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return apperrors.NewBadRequestError("golden item id is required")
	}
	if err := s.trainingRepo.SoftDeleteGoldenItem(ctx, id); err != nil {
		if isTrainingNotFoundError(err) {
			return apperrors.NewNotFoundError("Golden Dataset item not found")
		}
		return err
	}
	return nil
}

type exportSampleRow struct {
	ID     string   `json:"id"`
	Query  string   `json:"query"`
	Pos    []string `json:"pos"`
	Neg    []string `json:"neg"`
	Origin string   `json:"origin"`
}

// CreateExport packages ONLY active training_samples (NEVER Golden Dataset rows,
// Decision C / ADR-0007) into a zip archive matching trainer/dataset.py's locked
// schema (samples.jsonl + manifest.json), writes it atomically to exportDir,
// records a training_exports row, and stamps last_export_id on exported samples.
func (s *TrainingService) CreateExport(ctx context.Context) (*types.TrainingExport, error) {
	samples, err := s.trainingRepo.ListActiveSamplesForExport(ctx)
	if err != nil {
		return nil, err
	}

	var jsonlBuf bytes.Buffer
	exportedIDs := make([]string, 0, len(samples))
	for _, sample := range samples {
		if sample == nil {
			continue
		}
		q := strings.TrimSpace(sample.Query)
		pos := strings.TrimSpace(sample.PositiveText)
		if q == "" || pos == "" {
			continue
		}
		negs := make([]string, 0, len(sample.Negatives))
		for _, n := range sample.Negatives {
			if txt := strings.TrimSpace(n.Text); txt != "" {
				negs = append(negs, txt)
			}
		}
		origin := string(sample.Origin)
		if !sample.Origin.IsValid() {
			origin = string(types.TrainingSampleOriginSynthetic)
		}
		rowBytes, mErr := json.Marshal(exportSampleRow{
			ID:     sample.ID,
			Query:  q,
			Pos:    []string{pos},
			Neg:    negs,
			Origin: origin,
		})
		if mErr != nil {
			return nil, fmt.Errorf("marshal export sample %s: %w", sample.ID, mErr)
		}
		jsonlBuf.Write(rowBytes)
		jsonlBuf.WriteByte('\n')
		exportedIDs = append(exportedIDs, sample.ID)
	}

	samplesBytes := jsonlBuf.Bytes()
	sum := sha256.Sum256(samplesBytes)
	samplesSHA256 := hex.EncodeToString(sum[:])

	exportID := uuid.NewString()
	createdAt := s.nowUTC()
	manifestMap := types.JSONObjectMap{
		"export_id":      exportID,
		"created_at":     createdAt.Format(time.RFC3339),
		"sample_count":   len(exportedIDs),
		"base_model":     DefaultRerankerBaseModel,
		"schema_version": ExportBundleSchemaVersion,
		"sha256_samples": samplesSHA256,
	}
	manifestBytes, err := json.MarshalIndent(manifestMap, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("marshal export manifest: %w", err)
	}
	manifestBytes = append(manifestBytes, '\n')

	if err := os.MkdirAll(s.exportDir, 0o755); err != nil {
		return nil, fmt.Errorf("create training export directory: %w", err)
	}
	finalPath := filepath.Join(s.exportDir, exportID+".zip")
	tmpPath := filepath.Join(s.exportDir, "."+exportID+".zip.tmp")

	if err := writeTrainingExportZip(tmpPath, manifestBytes, samplesBytes); err != nil {
		_ = os.Remove(tmpPath)
		return nil, err
	}
	if err := os.Rename(tmpPath, finalPath); err != nil {
		_ = os.Remove(tmpPath)
		return nil, fmt.Errorf("finalize training export archive: %w", err)
	}

	exp := &types.TrainingExport{
		ID:          exportID,
		CreatedBy:   actorIDFromContext(ctx),
		SampleCount: len(exportedIDs),
		Manifest:    manifestMap,
		ObjectPath:  finalPath,
		CreatedAt:   createdAt,
	}
	if err := s.trainingRepo.CreateTrainingExport(ctx, exp); err != nil {
		_ = os.Remove(finalPath)
		return nil, err
	}
	if len(exportedIDs) > 0 {
		if err := s.trainingRepo.MarkSamplesExported(ctx, exportedIDs, exp.ID); err != nil {
			logger.Warnf(ctx, "[TrainingExport] Failed to mark samples exported for %s: %v", exp.ID, err)
		}
	}
	return exp, nil
}

func writeTrainingExportZip(dstPath string, manifestBytes, samplesBytes []byte) error {
	f, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return fmt.Errorf("open export zip %s: %w", dstPath, err)
	}
	zw := zip.NewWriter(f)

	writeEntry := func(name string, data []byte) error {
		w, err := zw.Create(name)
		if err != nil {
			return fmt.Errorf("create zip entry %s: %w", name, err)
		}
		if _, err := w.Write(data); err != nil {
			return fmt.Errorf("write zip entry %s: %w", name, err)
		}
		return nil
	}

	if err := writeEntry("manifest.json", manifestBytes); err != nil {
		_ = zw.Close()
		_ = f.Close()
		return err
	}
	if err := writeEntry("samples.jsonl", samplesBytes); err != nil {
		_ = zw.Close()
		_ = f.Close()
		return err
	}
	if err := zw.Close(); err != nil {
		_ = f.Close()
		return fmt.Errorf("close export zip writer: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("close export zip file: %w", err)
	}
	return nil
}

// ListExports returns recent training export records.
func (s *TrainingService) ListExports(ctx context.Context, limit int) ([]*types.TrainingExport, error) {
	if limit <= 0 {
		limit = 100
	}
	exports, err := s.trainingRepo.ListTrainingExports(ctx, limit)
	if err != nil {
		return nil, err
	}
	if exports == nil {
		exports = []*types.TrainingExport{}
	}
	return exports, nil
}

// ResolveExportArchive validates that an export record exists and its zip archive
// resolves safely inside exportDir before serving a binary download.
func (s *TrainingService) ResolveExportArchive(ctx context.Context, id string) (*types.TrainingExport, string, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, "", apperrors.NewBadRequestError("export id is required")
	}
	exp, err := s.trainingRepo.GetTrainingExport(ctx, id)
	if err != nil {
		if isTrainingNotFoundError(err) {
			return nil, "", apperrors.NewNotFoundError("Training export not found")
		}
		return nil, "", err
	}

	absRoot, err := filepath.Abs(s.exportDir)
	if err != nil {
		return nil, "", err
	}
	absTarget, err := filepath.Abs(exp.ObjectPath)
	if err != nil {
		return nil, "", err
	}
	rel, err := filepath.Rel(absRoot, absTarget)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) || filepath.IsAbs(rel) {
		return nil, "", apperrors.NewForbiddenError("Export archive path escapes export directory")
	}
	info, err := os.Stat(absTarget)
	if err != nil || info.IsDir() {
		return nil, "", apperrors.NewNotFoundError("Export archive file not found on disk")
	}
	return exp, absTarget, nil
}

// ListModelVersions returns all fine-tuned reranker model versions.
func (s *TrainingService) ListModelVersions(ctx context.Context) ([]*types.ModelVersion, error) {
	versions, err := s.trainingRepo.ListModelVersions(ctx, types.ModelRoleReranker)
	if err != nil {
		return nil, err
	}
	if versions == nil {
		versions = []*types.ModelVersion{}
	}
	return versions, nil
}

// ImportModelVersion validates version tag & SHA-256 checksum (constant-time),
// safely extracts weights.tar.gz into <modelsDir>/<version>/ rejecting traversal,
// symlinks, and oversized archives, verifies config.json exists, and persists a
// ModelVersion row with state="uploaded".
func (s *TrainingService) ImportModelVersion(
	ctx context.Context,
	version, expectedSHA256, exportID string,
	archiveReader io.Reader,
) (*types.ModelVersion, error) {
	safeVersion, err := ValidateModelVersionTag(version)
	if err != nil {
		return nil, apperrors.NewBadRequestError(err.Error())
	}
	if archiveReader == nil {
		return nil, apperrors.NewBadRequestError("weights archive file is required")
	}

	expectedSHA256 = strings.ToLower(strings.TrimSpace(expectedSHA256))
	if expectedSHA256 != "" && !sha256Hex64RE.MatchString(expectedSHA256) {
		return nil, apperrors.NewBadRequestError("sha256 must be a 64-character hex digest")
	}

	if existing, lookupErr := s.trainingRepo.GetModelVersionByTag(ctx, safeVersion); lookupErr == nil && existing != nil {
		return nil, apperrors.NewConflictError(fmt.Sprintf("model version %q already exists", safeVersion))
	} else if lookupErr != nil && !isTrainingNotFoundError(lookupErr) {
		return nil, lookupErr
	}

	if err := os.MkdirAll(s.modelsDir, 0o755); err != nil {
		return nil, fmt.Errorf("create models directory: %w", err)
	}

	// Stream upload to a temporary file while hashing and enforcing max compressed size.
	tmpFile, err := os.CreateTemp(s.modelsDir, ".upload-"+safeVersion+"-*.tar.gz")
	if err != nil {
		return nil, fmt.Errorf("create temp upload file: %w", err)
	}
	tmpPath := tmpFile.Name()
	defer func() {
		_ = tmpFile.Close()
		_ = os.Remove(tmpPath)
	}()

	hasher := sha256.New()
	limited := io.LimitReader(archiveReader, s.maxModelUploadBytes+1)
	written, err := io.Copy(io.MultiWriter(tmpFile, hasher), limited)
	if err != nil {
		return nil, apperrors.NewBadRequestError("failed to read weights archive").WithDetails(err.Error())
	}
	if written == 0 {
		return nil, apperrors.NewBadRequestError("weights archive is empty")
	}
	if written > s.maxModelUploadBytes {
		return nil, apperrors.NewBadRequestError(fmt.Sprintf("weights archive exceeds maximum size of %d bytes", s.maxModelUploadBytes))
	}
	if err := tmpFile.Close(); err != nil {
		return nil, fmt.Errorf("close temp upload file: %w", err)
	}

	actualSHA256 := strings.ToLower(hex.EncodeToString(hasher.Sum(nil)))
	if expectedSHA256 != "" {
		if subtle.ConstantTimeCompare([]byte(actualSHA256), []byte(expectedSHA256)) != 1 {
			return nil, apperrors.NewBadRequestError(fmt.Sprintf("sha256 mismatch: expected %s, got %s", expectedSHA256, actualSHA256))
		}
	}

	destDir := filepath.Join(s.modelsDir, safeVersion)
	if _, statErr := os.Stat(destDir); statErr == nil {
		return nil, apperrors.NewConflictError(fmt.Sprintf("model directory for version %q already exists", safeVersion))
	}

	stagingDir, err := os.MkdirTemp(s.modelsDir, ".staging-"+safeVersion+"-*")
	if err != nil {
		return nil, fmt.Errorf("create staging directory: %w", err)
	}
	cleanupStaging := true
	defer func() {
		if cleanupStaging {
			_ = os.RemoveAll(stagingDir)
		}
	}()

	if err := safeExtractTarGz(tmpPath, stagingDir, s.maxModelExtractedBytes); err != nil {
		return nil, apperrors.NewBadRequestError("invalid weights archive: " + err.Error())
	}

	if err := verifyExtractedRerankerDir(stagingDir); err != nil {
		return nil, apperrors.NewBadRequestError(err.Error())
	}

	// os.MkdirTemp creates stagingDir with mode 0700; relax to 0755 before rename so
	// non-root mivo-reranker (USER mivo, separate UID in Docker) can read the version dir.
	if err := os.Chmod(stagingDir, 0o755); err != nil {
		return nil, fmt.Errorf("chmod extracted model directory: %w", err)
	}

	if err := os.Rename(stagingDir, destDir); err != nil {
		return nil, fmt.Errorf("publish extracted model directory: %w", err)
	}
	cleanupStaging = false

	mv := &types.ModelVersion{
		ModelRole: types.ModelRoleReranker,
		Version:   safeVersion,
		SHA256:    actualSHA256,
		ExportID:  optionalTrimmedPtr(exportID),
		State:     types.ModelVersionStateUploaded,
		CreatedBy: actorIDFromContext(ctx),
	}
	if err := s.trainingRepo.CreateModelVersion(ctx, mv); err != nil {
		_ = os.RemoveAll(destDir)
		return nil, err
	}
	return mv, nil
}

func validateTarEntryName(raw string) (string, error) {
	if raw == "" || strings.ContainsRune(raw, '\x00') {
		return "", fmt.Errorf("unsafe empty or NUL tar entry name %q", raw)
	}
	if strings.Contains(raw, `\`) {
		return "", fmt.Errorf("backslash rejected in tar entry %q", raw)
	}
	if strings.HasPrefix(raw, "/") || windowsDriveRE.MatchString(raw) {
		return "", fmt.Errorf("absolute path rejected in tar entry %q", raw)
	}
	trimmed := strings.TrimPrefix(raw, "./")
	if trimmed == "" || trimmed == "." {
		return ".", nil
	}
	for _, seg := range strings.Split(trimmed, "/") {
		if seg == ".." {
			return "", fmt.Errorf("path traversal rejected in tar entry %q", raw)
		}
	}
	cleaned := path.Clean(trimmed)
	if cleaned == "" || cleaned == "." {
		return ".", nil
	}
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") {
		return "", fmt.Errorf("normalized tar entry escapes root: %q", raw)
	}
	return cleaned, nil
}

func safeExtractTarGz(archivePath, destDir string, maxExtractedBytes int64) error {
	f, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer f.Close()

	gzr, err := gzip.NewReader(f)
	if err != nil {
		return fmt.Errorf("not a valid gzip archive: %w", err)
	}
	defer gzr.Close()

	absDest, err := filepath.Abs(destDir)
	if err != nil {
		return err
	}

	tr := tar.NewReader(gzr)
	var totalBytes int64
	entryCount := 0
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("corrupt tar stream: %w", err)
		}

		entryCount++
		if entryCount > maxModelArchiveEntries {
			return fmt.Errorf("archive exceeds maximum entry count (%d)", maxModelArchiveEntries)
		}

		switch hdr.Typeflag {
		case tar.TypeSymlink, tar.TypeLink:
			return fmt.Errorf("symlink/hardlink tar entry rejected: %q", hdr.Name)
		case tar.TypeXHeader, tar.TypeXGlobalHeader, tar.TypeGNULongName, tar.TypeGNULongLink:
			continue
		case tar.TypeDir:
			cleanRel, vErr := validateTarEntryName(hdr.Name)
			if vErr != nil {
				return vErr
			}
			if cleanRel == "." {
				continue
			}
			target := filepath.Join(absDest, filepath.FromSlash(cleanRel))
			if !isSubpath(absDest, target) {
				return fmt.Errorf("directory entry escapes destination: %q", hdr.Name)
			}
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
			continue
		case tar.TypeReg, tar.TypeRegA:
			// Regular file handled below.
		default:
			return fmt.Errorf("unsupported non-regular tar entry %q (type=%d)", hdr.Name, hdr.Typeflag)
		}

		if hdr.Size < 0 {
			return fmt.Errorf("negative file size for tar entry %q", hdr.Name)
		}
		if hdr.Size > maxExtractedBytes || totalBytes+hdr.Size > maxExtractedBytes {
			return fmt.Errorf("extracted archive size exceeds maximum limit (%d bytes)", maxExtractedBytes)
		}

		cleanRel, vErr := validateTarEntryName(hdr.Name)
		if vErr != nil {
			return vErr
		}
		if cleanRel == "." {
			return fmt.Errorf("invalid file tar entry name %q", hdr.Name)
		}
		target := filepath.Join(absDest, filepath.FromSlash(cleanRel))
		if !isSubpath(absDest, target) {
			return fmt.Errorf("file entry escapes destination: %q", hdr.Name)
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}

		remaining := maxExtractedBytes - totalBytes
		outFile, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
		if err != nil {
			return err
		}
		n, copyErr := io.Copy(outFile, io.LimitReader(tr, remaining+1))
		closeErr := outFile.Close()
		if copyErr != nil {
			return fmt.Errorf("extract %q: %w", cleanRel, copyErr)
		}
		if closeErr != nil {
			return fmt.Errorf("close %q: %w", cleanRel, closeErr)
		}
		totalBytes += n
		if totalBytes > maxExtractedBytes {
			return fmt.Errorf("extracted archive size exceeds maximum limit (%d bytes)", maxExtractedBytes)
		}
	}
	return nil
}

func isSubpath(baseDir, candidate string) bool {
	rel, err := filepath.Rel(baseDir, candidate)
	if err != nil {
		return false
	}
	if rel == "." || rel == ".." {
		return false
	}
	if strings.HasPrefix(rel, ".."+string(os.PathSeparator)) || filepath.IsAbs(rel) {
		return false
	}
	return true
}

func verifyExtractedRerankerDir(dir string) error {
	cfgPath := filepath.Join(dir, "config.json")
	info, err := os.Lstat(cfgPath)
	if err != nil {
		return errors.New("weights archive missing required config.json")
	}
	if !info.Mode().IsRegular() {
		return errors.New("config.json must be a regular file")
	}
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		return fmt.Errorf("read config.json: %w", err)
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
		return errors.New("config.json must be a valid JSON object")
	}
	return nil
}

// EvaluateModelVersion runs the local Golden Dataset Gatekeeper comparing the
// live active reranker slot against the candidate model version (ADR-0007, ADR-0008).
//
// Gate passes iff:
//   - trap_regressions == 0 (no is_trap=true item ranked #1 by active drops from #1 on candidate)
//   - candidate_mrr10 >= active_mrr10
//   - candidate_recall5 >= active_recall5
//
// Failed candidates are unloaded from the candidate slot and marked state="rejected".
// Passing candidates remain loaded in the candidate slot ready for zero-downtime Activate.
func (s *TrainingService) EvaluateModelVersion(ctx context.Context, id string) (*types.ModelVersion, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, apperrors.NewBadRequestError("model version id is required")
	}
	if s.rerankerClient == nil {
		return nil, apperrors.NewInternalServerError("reranker admin client is not configured")
	}

	mv, err := s.trainingRepo.GetModelVersion(ctx, id)
	if err != nil {
		if isTrainingNotFoundError(err) {
			return nil, apperrors.NewNotFoundError("Model version not found")
		}
		return nil, err
	}
	if mv.State == types.ModelVersionStateActive {
		return nil, apperrors.NewBadRequestError("cannot evaluate model version: version is already active")
	}

	goldenItems, err := s.trainingRepo.ListGoldenItems(ctx, false)
	if err != nil {
		return nil, err
	}
	if len(goldenItems) == 0 {
		return nil, apperrors.NewBadRequestError("cannot evaluate model version: Golden Dataset has no active items")
	}

	prevState := mv.State
	if err := s.trainingRepo.UpdateModelVersionEval(ctx, mv.ID, types.ModelVersionStateEvaluating, mv.EvalReport); err != nil {
		return nil, err
	}

	activeVersion := "base"
	if info, infoErr := s.rerankerClient.Info(ctx); infoErr == nil && info != nil && strings.TrimSpace(info.ActiveVersion) != "" {
		activeVersion = strings.TrimSpace(info.ActiveVersion)
	} else if activeMV, mvErr := s.trainingRepo.GetActiveModelVersion(ctx, types.ModelRoleReranker); mvErr == nil && activeMV != nil {
		activeVersion = activeMV.Version
	}

	if err := s.rerankerClient.Load(ctx, mv.Version, "candidate"); err != nil {
		_ = s.trainingRepo.UpdateModelVersionEval(ctx, mv.ID, prevState, mv.EvalReport)
		return nil, apperrors.NewBadRequestError("failed to load candidate model into reranker").WithDetails(err.Error())
	}

	var (
		sumActiveMRR10      float64
		sumCandidateMRR10   float64
		sumActiveRecall5    float64
		sumCandidateRecall5 float64
		evaluatedItems      int
		trapTotal           int
		trapRegressions     int
	)
	itemResults := make([]types.ModelEvalItemResult, 0, len(goldenItems))

	for _, item := range goldenItems {
		if item == nil {
			continue
		}
		if item.IsTrap {
			trapTotal++
		}

		poolTexts, expectedIndices := s.buildGoldenEvalPool(ctx, item)
		if len(poolTexts) == 0 || len(expectedIndices) == 0 {
			itemResults = append(itemResults, types.ModelEvalItemResult{
				GoldenItemID: item.ID,
				Query:        item.Query,
				IsTrap:       item.IsTrap,
				Notes:        "no resolvable expected clause texts available",
			})
			continue
		}
		evaluatedItems++

		activeRanked, activeErr := s.rerankerClient.RerankSlot(ctx, "active", item.Query, poolTexts)
		if activeErr != nil {
			_ = s.rerankerClient.Unload(ctx, "candidate")
			_ = s.trainingRepo.UpdateModelVersionEval(ctx, mv.ID, prevState, mv.EvalReport)
			return nil, fmt.Errorf("rerank active slot for golden item %s: %w", item.ID, activeErr)
		}
		candRanked, candErr := s.rerankerClient.RerankSlot(ctx, "candidate", item.Query, poolTexts)
		if candErr != nil {
			_ = s.rerankerClient.Unload(ctx, "candidate")
			_ = s.trainingRepo.UpdateModelVersionEval(ctx, mv.ID, prevState, mv.EvalReport)
			return nil, fmt.Errorf("rerank candidate slot for golden item %s: %w", item.ID, candErr)
		}

		totalExpected := len(expectedIndices)
		activeRank, activeMRR, activeRec5, activeHit5 := computeRankingMetrics(activeRanked, expectedIndices, totalExpected)
		candRank, candMRR, candRec5, candHit5 := computeRankingMetrics(candRanked, expectedIndices, totalExpected)

		sumActiveMRR10 += activeMRR
		sumCandidateMRR10 += candMRR
		sumActiveRecall5 += activeRec5
		sumCandidateRecall5 += candRec5

		regressed := item.IsTrap && activeRank == 1 && candRank != 1
		if regressed {
			trapRegressions++
		}

		itemResults = append(itemResults, types.ModelEvalItemResult{
			GoldenItemID:  item.ID,
			Query:         item.Query,
			IsTrap:        item.IsTrap,
			ActiveRank:    activeRank,
			CandidateRank: candRank,
			ActiveHit5:    activeHit5,
			CandidateHit5: candHit5,
			Regressed:     regressed,
		})
	}

	if evaluatedItems == 0 {
		_ = s.rerankerClient.Unload(ctx, "candidate")
		_ = s.trainingRepo.UpdateModelVersionEval(ctx, mv.ID, prevState, mv.EvalReport)
		return nil, apperrors.NewBadRequestError("cannot evaluate model version: no Golden Dataset items had resolvable expected clause texts")
	}

	denom := float64(evaluatedItems)
	activeMRR10 := sumActiveMRR10 / denom
	candidateMRR10 := sumCandidateMRR10 / denom
	activeRecall5 := sumActiveRecall5 / denom
	candidateRecall5 := sumCandidateRecall5 / denom
	totalItems := len(itemResults)

	failureReasons := make([]string, 0, 3)
	if trapRegressions > 0 {
		failureReasons = append(failureReasons, fmt.Sprintf("trap_regressions=%d (zero trap regressions required)", trapRegressions))
	}
	if candidateMRR10+evalFloatTolerance < activeMRR10 {
		failureReasons = append(failureReasons, fmt.Sprintf("candidate_mrr10 (%.4f) < active_mrr10 (%.4f)", candidateMRR10, activeMRR10))
	}
	if candidateRecall5+evalFloatTolerance < activeRecall5 {
		failureReasons = append(failureReasons, fmt.Sprintf("candidate_recall5 (%.4f) < active_recall5 (%.4f)", candidateRecall5, activeRecall5))
	}
	gatePassed := len(failureReasons) == 0

	report := &types.ModelEvalReport{
		ActiveVersion:    activeVersion,
		CandidateVersion: mv.Version,
		ActiveMRR10:      activeMRR10,
		CandidateMRR10:   candidateMRR10,
		ActiveRecall5:    activeRecall5,
		CandidateRecall5: candidateRecall5,
		TotalItems:       totalItems,
		TrapTotal:        trapTotal,
		TrapRegressions:  trapRegressions,
		GatePassed:       gatePassed,
		FailureReasons:   failureReasons,
		ItemResults:      itemResults,
		EvaluatedAt:      s.nowUTC(),
	}

	nextState := types.ModelVersionStateUploaded
	if prevState == types.ModelVersionStateRetired {
		nextState = prevState
	}
	if !gatePassed {
		nextState = types.ModelVersionStateRejected
		if unloadErr := s.rerankerClient.Unload(ctx, "candidate"); unloadErr != nil {
			logger.Warnf(ctx, "[TrainingEval] Failed to unload rejected candidate %s: %v", mv.Version, unloadErr)
		}
	}

	if err := s.trainingRepo.UpdateModelVersionEval(ctx, mv.ID, nextState, report); err != nil {
		return nil, err
	}
	return s.trainingRepo.GetModelVersion(ctx, mv.ID)
}

func (s *TrainingService) buildGoldenEvalPool(
	ctx context.Context,
	item *types.GoldenItem,
) (poolTexts []string, expectedIndices map[int]bool) {
	expectedIndices = make(map[int]bool)
	type refKey struct {
		knowledgeID string
		clauseKey   string
	}
	seen := make(map[refKey]int)

	resolveRefText := func(ref types.ClauseRef) string {
		if s.knowledgeRepo != nil {
			doc, err := s.knowledgeRepo.GetKnowledgeByIDOnly(ctx, ref.KnowledgeID)
			if err == nil && doc != nil {
				if txt, tErr := snapshotClauseText(ctx, s.chunkRepo, s.regRepo, doc, ref.ClauseKey); tErr == nil && strings.TrimSpace(txt) != "" {
					return strings.TrimSpace(txt)
				}
			}
		}
		if title := strings.TrimSpace(ref.Title); title != "" {
			return title
		}
		return ""
	}

	addPassage := func(kid, ck, text string, isExpected bool) {
		kid = strings.TrimSpace(kid)
		ck = strings.TrimSpace(ck)
		text = strings.TrimSpace(text)
		if kid == "" || ck == "" || text == "" {
			return
		}
		k := refKey{knowledgeID: kid, clauseKey: ck}
		if existingIdx, ok := seen[k]; ok {
			if isExpected {
				expectedIndices[existingIdx] = true
			}
			return
		}
		idx := len(poolTexts)
		seen[k] = idx
		poolTexts = append(poolTexts, text)
		if isExpected {
			expectedIndices[idx] = true
		}
	}

	for _, ref := range item.Expected {
		addPassage(ref.KnowledgeID, ref.ClauseKey, resolveRefText(ref), true)
	}
	for _, ref := range item.Distractors {
		addPassage(ref.KnowledgeID, ref.ClauseKey, resolveRefText(ref), false)
	}
	if s.candidateRetriever != nil {
		if retrieved, err := s.candidateRetriever.RetrieveCandidates(ctx, item.Query, DefaultMineNegativesTopK); err == nil {
			for _, cand := range retrieved {
				addPassage(cand.KnowledgeID, cand.ClauseKey, cand.Text, false)
			}
		}
	}
	return poolTexts, expectedIndices
}

func computeRankingMetrics(
	ranked []RerankerScoreItem,
	expectedIndices map[int]bool,
	totalExpected int,
) (bestRank int, mrr10 float64, recall5 float64, hit5 bool) {
	if totalExpected <= 0 || len(ranked) == 0 {
		return 0, 0, 0, false
	}
	matchedTop5 := 0
	for pos, entry := range ranked {
		rank := pos + 1
		if !expectedIndices[entry.Index] {
			continue
		}
		if bestRank == 0 {
			bestRank = rank
			if rank <= 10 {
				mrr10 = 1.0 / float64(rank)
			}
		}
		if rank <= 5 {
			matchedTop5++
		}
	}
	recall5 = float64(matchedTop5) / float64(totalExpected)
	hit5 = matchedTop5 > 0
	return bestRank, mrr10, recall5, hit5
}

// ActivateModelVersion promotes a gate-passed candidate model to live active
// serving with zero downtime (ADR-0008). Rejects versions that have not passed
// Golden Dataset Gatekeeper evaluation.
func (s *TrainingService) ActivateModelVersion(ctx context.Context, id string) (*types.ModelVersion, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, apperrors.NewBadRequestError("model version id is required")
	}
	if s.rerankerClient == nil {
		return nil, apperrors.NewInternalServerError("reranker admin client is not configured")
	}

	mv, err := s.trainingRepo.GetModelVersion(ctx, id)
	if err != nil {
		if isTrainingNotFoundError(err) {
			return nil, apperrors.NewNotFoundError("Model version not found")
		}
		return nil, err
	}
	if mv.State == types.ModelVersionStateActive {
		return nil, apperrors.NewBadRequestError("cannot evaluate model version: version is already active")
	}
	if mv.State == types.ModelVersionStateRejected || mv.EvalReport == nil || !mv.EvalReport.GatePassed {
		return nil, apperrors.NewBadRequestError("model version must pass Golden Dataset gatekeeper evaluation before activation")
	}

	// Ensure candidate slot holds mv.Version before promoting.
	needLoad := true
	if info, infoErr := s.rerankerClient.Info(ctx); infoErr == nil && info != nil {
		if info.CandidateVersion != nil && strings.TrimSpace(*info.CandidateVersion) == mv.Version {
			needLoad = false
		}
	}
	if needLoad {
		if err := s.rerankerClient.Load(ctx, mv.Version, "candidate"); err != nil {
			return nil, apperrors.NewBadRequestError("failed to load candidate model before promotion").WithDetails(err.Error())
		}
	}

	if err := s.rerankerClient.Promote(ctx); err != nil {
		return nil, fmt.Errorf("promote reranker candidate %s: %w", mv.Version, err)
	}
	if err := s.trainingRepo.ActivateModelVersion(ctx, types.ModelRoleReranker, mv.ID); err != nil {
		return nil, err
	}
	return s.trainingRepo.GetModelVersion(ctx, mv.ID)
}

// RollbackModelVersion reloads any retired (or previously gate-passed) model
// version back into the active serving slot and updates model_versions state.
func (s *TrainingService) RollbackModelVersion(ctx context.Context, id string) (*types.ModelVersion, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, apperrors.NewBadRequestError("model version id is required")
	}
	if s.rerankerClient == nil {
		return nil, apperrors.NewInternalServerError("reranker admin client is not configured")
	}

	mv, err := s.trainingRepo.GetModelVersion(ctx, id)
	if err != nil {
		if isTrainingNotFoundError(err) {
			return nil, apperrors.NewNotFoundError("Model version not found")
		}
		return nil, err
	}
	if mv.State == types.ModelVersionStateActive {
		return nil, apperrors.NewBadRequestError("cannot evaluate model version: version is already active")
	}

	eligible := mv.State == types.ModelVersionStateRetired ||
		mv.State == types.ModelVersionStateActive ||
		(mv.State != types.ModelVersionStateRejected && mv.EvalReport != nil && mv.EvalReport.GatePassed)
	if !eligible {
		return nil, apperrors.NewBadRequestError("rollback is only allowed to a retired or gate-passed model version")
	}

	if err := s.rerankerClient.Reload(ctx, mv.Version); err != nil {
		return nil, fmt.Errorf("reload reranker version %s during rollback: %w", mv.Version, err)
	}
	if err := s.trainingRepo.ActivateModelVersion(ctx, types.ModelRoleReranker, mv.ID); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, apperrors.NewNotFoundError("Model version not found")
		}
		return nil, err
	}
	return s.trainingRepo.GetModelVersion(ctx, mv.ID)
}
