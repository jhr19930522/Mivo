package service

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

const (
	maxTagDictionaryNameRunes        = 128
	maxTagDictionaryCategoryRunes    = 64
	maxTagDictionaryColorRunes       = 32
	maxTagDictionaryDescriptionRunes = 1000
)

type tagDictionaryService struct {
	repo             interfaces.GlobalTagDictionaryRepository
	systemSettingSvc interfaces.SystemSettingService
}

// NewTagDictionaryService constructs the global Tag Dictionary and external
// AI Auto-Tagging LLM configuration service.
func NewTagDictionaryService(
	repo interfaces.GlobalTagDictionaryRepository,
	systemSettingSvc interfaces.SystemSettingService,
) interfaces.TagDictionaryService {
	return &tagDictionaryService{
		repo:             repo,
		systemSettingSvc: systemSettingSvc,
	}
}

func (s *tagDictionaryService) ListEntries(
	ctx context.Context,
	keyword string,
	category string,
) ([]*types.GlobalTagDictionaryEntry, error) {
	entries, err := s.repo.List(ctx, keyword, category)
	if err != nil {
		return nil, err
	}
	if entries == nil {
		return []*types.GlobalTagDictionaryEntry{}, nil
	}
	return entries, nil
}

func (s *tagDictionaryService) GetEntry(ctx context.Context, id string) (*types.GlobalTagDictionaryEntry, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, apperrors.NewBadRequestError("Tag Dictionary entry ID is required")
	}
	entry, err := s.repo.GetByID(ctx, id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, apperrors.NewNotFoundError("Tag Dictionary entry not found")
		}
		return nil, err
	}
	return entry, nil
}

func (s *tagDictionaryService) CreateEntry(
	ctx context.Context,
	req *types.CreateTagDictionaryEntryRequest,
) (*types.GlobalTagDictionaryEntry, error) {
	if req == nil {
		return nil, apperrors.NewBadRequestError("request body is required")
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return nil, apperrors.NewBadRequestError("Tag name is required")
	}
	if utf8.RuneCountInString(name) > maxTagDictionaryNameRunes {
		return nil, apperrors.NewBadRequestError("Tag name exceeds maximum length of 128 characters")
	}
	color := strings.TrimSpace(req.Color)
	if utf8.RuneCountInString(color) > maxTagDictionaryColorRunes {
		return nil, apperrors.NewBadRequestError("Tag color exceeds maximum length")
	}
	category := strings.TrimSpace(req.Category)
	if utf8.RuneCountInString(category) > maxTagDictionaryCategoryRunes {
		return nil, apperrors.NewBadRequestError("Tag category exceeds maximum length of 64 characters")
	}
	description := strings.TrimSpace(req.Description)
	if utf8.RuneCountInString(description) > maxTagDictionaryDescriptionRunes {
		return nil, apperrors.NewBadRequestError("Tag description exceeds maximum length of 1000 characters")
	}

	existing, err := s.repo.GetByName(ctx, name)
	if err == nil && existing != nil {
		return nil, apperrors.NewConflictError("A Tag Dictionary entry with this name already exists")
	}
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}

	createdBy, _ := types.UserIDFromContext(ctx)
	now := time.Now()
	entry := &types.GlobalTagDictionaryEntry{
		ID:          uuid.New().String(),
		Name:        name,
		Color:       color,
		Category:    category,
		Description: description,
		SortOrder:   req.SortOrder,
		CreatedBy:   createdBy,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if err := s.repo.Create(ctx, entry); err != nil {
		return nil, err
	}
	return entry, nil
}

func (s *tagDictionaryService) UpdateEntry(
	ctx context.Context,
	id string,
	req *types.UpdateTagDictionaryEntryRequest,
) (*types.GlobalTagDictionaryEntry, error) {
	if req == nil {
		return nil, apperrors.NewBadRequestError("request body is required")
	}
	entry, err := s.GetEntry(ctx, id)
	if err != nil {
		return nil, err
	}

	if req.Name != nil {
		name := strings.TrimSpace(*req.Name)
		if name == "" {
			return nil, apperrors.NewBadRequestError("Tag name cannot be empty")
		}
		if utf8.RuneCountInString(name) > maxTagDictionaryNameRunes {
			return nil, apperrors.NewBadRequestError("Tag name exceeds maximum length of 128 characters")
		}
		if !strings.EqualFold(name, entry.Name) {
			dup, lookupErr := s.repo.GetByName(ctx, name)
			if lookupErr == nil && dup != nil && dup.ID != entry.ID {
				return nil, apperrors.NewConflictError("A Tag Dictionary entry with this name already exists")
			}
			if lookupErr != nil && !errors.Is(lookupErr, gorm.ErrRecordNotFound) {
				return nil, lookupErr
			}
		}
		entry.Name = name
	}
	if req.Color != nil {
		color := strings.TrimSpace(*req.Color)
		if utf8.RuneCountInString(color) > maxTagDictionaryColorRunes {
			return nil, apperrors.NewBadRequestError("Tag color exceeds maximum length")
		}
		entry.Color = color
	}
	if req.Category != nil {
		category := strings.TrimSpace(*req.Category)
		if utf8.RuneCountInString(category) > maxTagDictionaryCategoryRunes {
			return nil, apperrors.NewBadRequestError("Tag category exceeds maximum length of 64 characters")
		}
		entry.Category = category
	}
	if req.Description != nil {
		description := strings.TrimSpace(*req.Description)
		if utf8.RuneCountInString(description) > maxTagDictionaryDescriptionRunes {
			return nil, apperrors.NewBadRequestError("Tag description exceeds maximum length of 1000 characters")
		}
		entry.Description = description
	}
	if req.SortOrder != nil {
		entry.SortOrder = *req.SortOrder
	}
	entry.UpdatedAt = time.Now()
	if err := s.repo.Update(ctx, entry); err != nil {
		return nil, err
	}
	return entry, nil
}

func (s *tagDictionaryService) DeleteEntry(ctx context.Context, id string) error {
	if _, err := s.GetEntry(ctx, id); err != nil {
		return err
	}
	return s.repo.Delete(ctx, strings.TrimSpace(id))
}

func (s *tagDictionaryService) GetAutoTagLLMConfig(ctx context.Context) (*types.AutoTagLLMConfig, error) {
	baseURL, modelName, apiKey, configured, err := s.ResolveAutoTagLLMSettings(ctx)
	if err != nil {
		return nil, err
	}
	return &types.AutoTagLLMConfig{
		BaseURL:    baseURL,
		ModelName:  modelName,
		APIKey:     MaskSecretValue(apiKey),
		HasAPIKey:  apiKey != "",
		Configured: configured,
	}, nil
}

func (s *tagDictionaryService) UpdateAutoTagLLMConfig(
	ctx context.Context,
	req *types.UpdateAutoTagLLMConfigRequest,
) (*types.AutoTagLLMConfig, error) {
	if req == nil {
		return nil, apperrors.NewBadRequestError("request body is required")
	}
	if s.systemSettingSvc == nil {
		return nil, apperrors.NewInternalServerError("system settings service is unavailable")
	}

	baseURL := strings.TrimSpace(req.BaseURL)
	if baseURL != "" {
		parsed, err := url.Parse(baseURL)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
			return nil, apperrors.NewBadRequestError("base_url must be a valid http or https URL")
		}
	}
	modelName := strings.TrimSpace(req.ModelName)

	if _, err := s.systemSettingSvc.Update(ctx, SettingKeyAutoTagLLMBaseURL, baseURL); err != nil {
		return nil, err
	}
	if _, err := s.systemSettingSvc.Update(ctx, SettingKeyAutoTagLLMModelName, modelName); err != nil {
		return nil, err
	}
	if req.ClearAPIKey {
		if _, err := s.systemSettingSvc.Update(ctx, SettingKeyAutoTagLLMAPIKey, ""); err != nil {
			return nil, err
		}
	} else if req.APIKey != nil {
		candidate := strings.TrimSpace(*req.APIKey)
		if candidate != "" {
			if _, err := s.systemSettingSvc.Update(ctx, SettingKeyAutoTagLLMAPIKey, candidate); err != nil {
				return nil, err
			}
		}
	}

	return s.GetAutoTagLLMConfig(ctx)
}

func (s *tagDictionaryService) ResolveAutoTagLLMSettings(
	ctx context.Context,
) (baseURL, modelName, apiKey string, configured bool, err error) {
	if s.systemSettingSvc == nil {
		return "", "", "", false, nil
	}
	baseURL = strings.TrimSpace(s.systemSettingSvc.GetString(ctx, SettingKeyAutoTagLLMBaseURL, "MIVO_AUTO_TAG_LLM_BASE_URL", ""))
	modelName = strings.TrimSpace(s.systemSettingSvc.GetString(ctx, SettingKeyAutoTagLLMModelName, "MIVO_AUTO_TAG_LLM_MODEL_NAME", ""))
	apiKey = strings.TrimSpace(s.systemSettingSvc.GetString(ctx, SettingKeyAutoTagLLMAPIKey, "MIVO_AUTO_TAG_LLM_API_KEY", ""))
	configured = baseURL != "" && modelName != "" && apiKey != ""
	return baseURL, modelName, apiKey, configured, nil
}
