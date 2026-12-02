package types

import (
	"time"

	"gorm.io/gorm"
)

// Tag provenance constants distinguish human-assigned Tags from AI Auto-Tagging Tags.
const (
	TagSourceManual = "manual"
	TagSourceAI     = "ai"
)

// IsValidTagSource reports whether source is a valid tag provenance value.
func IsValidTagSource(source string) bool {
	return source == TagSourceManual || source == TagSourceAI
}

// KnowledgeTag represents a tag (category) under a specific knowledge base.
// Tags are scoped by knowledge base (and tenant) and are used to categorize
// Knowledge (documents) and FAQ Chunks.
type KnowledgeTag struct {
	// Unique identifier of the tag (UUID)
	ID string `json:"id"                gorm:"type:varchar(36);primaryKey" extensions:"x-agent=tag_id"`
	// SeqID is an auto-increment integer ID for external API usage
	SeqID int64 `json:"seq_id"            gorm:"type:bigint;uniqueIndex;autoIncrement" extensions:"x-agent=tag_seq_id"`
	// Workspace ID
	TenantID uint64 `json:"tenant_id"`
	// Knowledge base ID that this tag belongs to
	KnowledgeBaseID string `json:"knowledge_base_id" gorm:"type:varchar(36);index"`
	// Tag name, unique within the same knowledge base
	Name string `json:"name"              gorm:"type:varchar(128);not null" extensions:"x-agent"`
	// Optional display color
	Color string `json:"color"             gorm:"type:varchar(32)"`
	// Sort order within the same knowledge base
	SortOrder int `json:"sort_order"        gorm:"default:0"`
	// Source holds relation provenance ("manual" | "ai") when attached to a Document.
	// Not stored on knowledge_tags itself; populated from knowledge_tag_relations.source.
	Source string `json:"source,omitempty"  gorm:"-"`
	// Creation time
	CreatedAt time.Time `json:"created_at"`
	// Last updated time
	UpdatedAt time.Time `json:"updated_at"`
}

// BeforeCreate ensures SeqID is populated for databases that don't support
// autoIncrement on non-primary-key columns (e.g. SQLite).
// On PostgreSQL/MySQL the DB sequence handles this, so we skip to avoid
// duplicate key races under concurrent inserts.
func (t *KnowledgeTag) BeforeCreate(tx *gorm.DB) error {
	if tx.Dialector.Name() != "sqlite" {
		return nil
	}
	if t.SeqID == 0 {
		var maxSeqID *int64
		tx.Unscoped().Model(&KnowledgeTag{}).
			Select("MAX(seq_id)").
			Scan(&maxSeqID)
		if maxSeqID != nil {
			t.SeqID = *maxSeqID + 1
		} else {
			t.SeqID = 1
		}
	}
	return nil
}

// KnowledgeTagWithStats represents tag information along with usage statistics.
type KnowledgeTagWithStats struct {
	KnowledgeTag
	KnowledgeCount int64 `json:"knowledge_count" extensions:"x-agent"`
	ChunkCount     int64 `json:"chunk_count"`
}

// TagReferenceCounts holds the reference counts for a tag.
type TagReferenceCounts struct {
	KnowledgeCount int64
	ChunkCount     int64
}

// KnowledgeTagRelation represents a many-to-many association between
// a document knowledge entry and a tag in the knowledge_tag_relations table.
type KnowledgeTagRelation struct {
	KnowledgeID string    `gorm:"type:varchar(36);primaryKey"`
	TagID       string    `gorm:"type:varchar(36);primaryKey"`
	Source      string    `gorm:"type:varchar(16);not null;default:'manual'"`
	CreatedAt   time.Time `gorm:"autoCreateTime"`
}

// TableName overrides the default table name.
func (KnowledgeTagRelation) TableName() string {
	return "knowledge_tag_relations"
}

// GlobalTagDictionaryEntry represents one company-wide standard Tag maintained
// by a System Admin for consistent AI Auto-Tagging and manual tagging across Spaces.
type GlobalTagDictionaryEntry struct {
	ID          string         `json:"id"          gorm:"type:varchar(36);primaryKey"`
	Name        string         `json:"name"        gorm:"type:varchar(128);not null"`
	Color       string         `json:"color"       gorm:"type:varchar(32);not null;default:''"`
	Category    string         `json:"category"    gorm:"type:varchar(64);not null;default:''"`
	Description string         `json:"description" gorm:"type:text;not null;default:''"`
	SortOrder   int            `json:"sort_order"  gorm:"not null;default:0"`
	CreatedBy   string         `json:"created_by"  gorm:"type:varchar(36);not null;default:''"`
	CreatedAt   time.Time      `json:"created_at"`
	UpdatedAt   time.Time      `json:"updated_at"`
	DeletedAt   gorm.DeletedAt `json:"deleted_at,omitempty" gorm:"index"`
}

// TableName pins the GORM table name to global_tag_dictionary.
func (GlobalTagDictionaryEntry) TableName() string {
	return "global_tag_dictionary"
}

// CreateTagDictionaryEntryRequest defines the System Admin payload to create a global Tag Dictionary entry.
type CreateTagDictionaryEntryRequest struct {
	Name        string `json:"name"`
	Color       string `json:"color"`
	Category    string `json:"category"`
	Description string `json:"description"`
	SortOrder   int    `json:"sort_order"`
}

// UpdateTagDictionaryEntryRequest defines the System Admin payload to update a global Tag Dictionary entry.
type UpdateTagDictionaryEntryRequest struct {
	Name        *string `json:"name,omitempty"`
	Color       *string `json:"color,omitempty"`
	Category    *string `json:"category,omitempty"`
	Description *string `json:"description,omitempty"`
	SortOrder   *int    `json:"sort_order,omitempty"`
}

// AutoTagLLMConfig represents the single global external OpenAI-compatible LLM
// configuration maintained by a System Admin for Space-level AI Auto-Tagging.
type AutoTagLLMConfig struct {
	BaseURL    string `json:"base_url"`
	ModelName  string `json:"model_name"`
	APIKey     string `json:"api_key,omitempty"`
	HasAPIKey  bool   `json:"has_api_key"`
	Configured bool   `json:"configured"`
}

// UpdateAutoTagLLMConfigRequest defines the System Admin payload to configure the global AI Auto-Tagging LLM.
type UpdateAutoTagLLMConfigRequest struct {
	BaseURL     string  `json:"base_url"`
	ModelName   string  `json:"model_name"`
	APIKey      *string `json:"api_key,omitempty"`
	ClearAPIKey bool    `json:"clear_api_key,omitempty"`
}
