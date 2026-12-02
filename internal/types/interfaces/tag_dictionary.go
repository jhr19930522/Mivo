package interfaces

import (
	"context"

	"github.com/Tencent/WeKnora/internal/types"
)

// GlobalTagDictionaryRepository manages persistence for company-wide Tag Dictionary entries.
type GlobalTagDictionaryRepository interface {
	Create(ctx context.Context, entry *types.GlobalTagDictionaryEntry) error
	Update(ctx context.Context, entry *types.GlobalTagDictionaryEntry) error
	Delete(ctx context.Context, id string) error
	GetByID(ctx context.Context, id string) (*types.GlobalTagDictionaryEntry, error)
	GetByName(ctx context.Context, name string) (*types.GlobalTagDictionaryEntry, error)
	List(ctx context.Context, keyword string, category string) ([]*types.GlobalTagDictionaryEntry, error)
}

// TagDictionaryService governs System Admin management of the global Tag Dictionary
// and the single global external OpenAI-compatible LLM credential for AI Auto-Tagging.
type TagDictionaryService interface {
	ListEntries(ctx context.Context, keyword string, category string) ([]*types.GlobalTagDictionaryEntry, error)
	GetEntry(ctx context.Context, id string) (*types.GlobalTagDictionaryEntry, error)
	CreateEntry(ctx context.Context, req *types.CreateTagDictionaryEntryRequest) (*types.GlobalTagDictionaryEntry, error)
	UpdateEntry(ctx context.Context, id string, req *types.UpdateTagDictionaryEntryRequest) (*types.GlobalTagDictionaryEntry, error)
	DeleteEntry(ctx context.Context, id string) error

	GetAutoTagLLMConfig(ctx context.Context) (*types.AutoTagLLMConfig, error)
	UpdateAutoTagLLMConfig(ctx context.Context, req *types.UpdateAutoTagLLMConfigRequest) (*types.AutoTagLLMConfig, error)
	// ResolveAutoTagLLMSettings returns the decrypted global external LLM connection
	// parameters for backend AI Auto-Tagging workers.
	ResolveAutoTagLLMSettings(ctx context.Context) (baseURL, modelName, apiKey string, configured bool, err error)
}
