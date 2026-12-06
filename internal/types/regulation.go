package types

import (
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// RegulationConfig controls opt-in Regulation Mode for a Space (GLOSSARY.md).
// Disabled by default and toggled by a Space Admin.
type RegulationConfig struct {
	// Enabled turns Regulation Mode on for this Space.
	Enabled bool `yaml:"enabled" json:"enabled" extensions:"x-agent=regulation_enabled"`
}

// IsEnabled reports whether Regulation Mode is enabled. Safe to call on a nil receiver.
func (c *RegulationConfig) IsEnabled() bool {
	return c != nil && c.Enabled
}

// Value serializes RegulationConfig as JSON text for PostgreSQL JSONB and SQLite TEXT columns.
func (c RegulationConfig) Value() (driver.Value, error) {
	b, err := json.Marshal(c)
	if err != nil {
		return nil, err
	}
	return string(b), nil
}

// Scan deserializes RegulationConfig from a database value.
func (c *RegulationConfig) Scan(value interface{}) error {
	if value == nil {
		*c = RegulationConfig{}
		return nil
	}
	b, err := toJSONBytes(value, "RegulationConfig")
	if err != nil {
		return err
	}
	if len(b) == 0 || string(b) == "null" {
		*c = RegulationConfig{}
		return nil
	}
	return json.Unmarshal(b, c)
}

// EffectivenessStatus represents the legal validity of a regulation Document (GLOSSARY.md).
type EffectivenessStatus string

const (
	EffectivenessEffective        EffectivenessStatus = "effective"
	EffectivenessPartiallyAmended EffectivenessStatus = "partially_amended"
	EffectivenessRepealed         EffectivenessStatus = "repealed"
	EffectivenessNotYetEffective  EffectivenessStatus = "not_yet_effective"
)

// IsValid reports whether s is one of the canonical Effectiveness Status values.
func (s EffectivenessStatus) IsValid() bool {
	switch s {
	case EffectivenessEffective, EffectivenessPartiallyAmended, EffectivenessRepealed, EffectivenessNotYetEffective:
		return true
	default:
		return false
	}
}

// EffectivenessSource records how a Document's Effectiveness Status was determined.
type EffectivenessSource string

const (
	EffectivenessSourceDefault  EffectivenessSource = "default"
	EffectivenessSourceDateRule EffectivenessSource = "date_rule"
	EffectivenessSourceManual   EffectivenessSource = "manual"
)

// IsValid reports whether s is one of the canonical Effectiveness Source values.
func (s EffectivenessSource) IsValid() bool {
	switch s {
	case EffectivenessSourceDefault, EffectivenessSourceDateRule, EffectivenessSourceManual:
		return true
	default:
		return false
	}
}

// Provenance values recorded in Knowledge.RegulationMetaSource per metadata field.
const (
	RegulationMetaSourceAI     = "ai"
	RegulationMetaSourceManual = "manual"
)

// StringSliceJSON stores a string slice as a non-null JSON array ("[]") across
// PostgreSQL JSONB and SQLite TEXT columns.
type StringSliceJSON []string

// Value implements driver.Valuer, returning a JSON array string (never NULL or "null").
func (s StringSliceJSON) Value() (driver.Value, error) {
	if len(s) == 0 {
		return "[]", nil
	}
	b, err := json.Marshal([]string(s))
	if err != nil {
		return nil, err
	}
	return string(b), nil
}

// Scan implements sql.Scanner for StringSliceJSON.
func (s *StringSliceJSON) Scan(value interface{}) error {
	if value == nil {
		*s = StringSliceJSON{}
		return nil
	}
	b, err := toJSONBytes(value, "StringSliceJSON")
	if err != nil {
		return err
	}
	if len(b) == 0 || string(b) == "null" {
		*s = StringSliceJSON{}
		return nil
	}
	var out []string
	if err := json.Unmarshal(b, &out); err != nil {
		return err
	}
	if out == nil {
		out = []string{}
	}
	*s = StringSliceJSON(out)
	return nil
}

// MarshalJSON guarantees a JSON array ("[]") rather than JSON null when nil.
func (s StringSliceJSON) MarshalJSON() ([]byte, error) {
	if s == nil {
		return []byte("[]"), nil
	}
	return json.Marshal([]string(s))
}

// StringMapJSON stores a string-to-string map as a non-null JSON object ("{}") across
// PostgreSQL JSONB and SQLite TEXT columns.
type StringMapJSON map[string]string

// Value implements driver.Valuer, returning a JSON object string (never NULL or "null").
func (m StringMapJSON) Value() (driver.Value, error) {
	if len(m) == 0 {
		return "{}", nil
	}
	b, err := json.Marshal(map[string]string(m))
	if err != nil {
		return nil, err
	}
	return string(b), nil
}

// Scan implements sql.Scanner for StringMapJSON.
func (m *StringMapJSON) Scan(value interface{}) error {
	if value == nil {
		*m = StringMapJSON{}
		return nil
	}
	b, err := toJSONBytes(value, "StringMapJSON")
	if err != nil {
		return err
	}
	if len(b) == 0 || string(b) == "null" {
		*m = StringMapJSON{}
		return nil
	}
	var out map[string]string
	if err := json.Unmarshal(b, &out); err != nil {
		return err
	}
	if out == nil {
		out = map[string]string{}
	}
	*m = StringMapJSON(out)
	return nil
}

// MarshalJSON guarantees a JSON object ("{}") rather than JSON null when nil.
func (m StringMapJSON) MarshalJSON() ([]byte, error) {
	if m == nil {
		return []byte("{}"), nil
	}
	return json.Marshal(map[string]string(m))
}

func toJSONBytes(value interface{}, target string) ([]byte, error) {
	switch v := value.(type) {
	case []byte:
		return []byte(strings.TrimSpace(string(v))), nil
	case string:
		return []byte(strings.TrimSpace(v)), nil
	default:
		return nil, fmt.Errorf("cannot scan %T into %s", value, target)
	}
}

// RegulationFilter specifies regulatory retrieval filtering options.
// By default, Repealed and Not Yet Effective Documents are excluded from retrieval
// unless explicitly opted in via IncludeRepealed / IncludeNotYetEffective.
type RegulationFilter struct {
	IncludeRepealed        bool     `json:"include_repealed,omitempty"`
	IncludeNotYetEffective bool     `json:"include_not_yet_effective,omitempty"`
	DocNumbers             []string `json:"doc_numbers,omitempty"`
	EffectiveFrom          string   `json:"effective_from,omitempty"`
	EffectiveTo            string   `json:"effective_to,omitempty"`
	BusinessLines          []string `json:"business_lines,omitempty"`
}

// HasExplicitFilters reports whether any explicit metadata narrowing filter
// (doc_numbers, effective_from, effective_to, or business_lines) is active.
func (f *RegulationFilter) HasExplicitFilters() bool {
	if f == nil {
		return false
	}
	for _, dn := range f.DocNumbers {
		if strings.TrimSpace(dn) != "" {
			return true
		}
	}
	if strings.TrimSpace(f.EffectiveFrom) != "" || strings.TrimSpace(f.EffectiveTo) != "" {
		return true
	}
	for _, bl := range f.BusinessLines {
		if strings.TrimSpace(bl) != "" {
			return true
		}
	}
	return false
}

// Clone returns a deep copy of f, or nil when f is nil.
func (f *RegulationFilter) Clone() *RegulationFilter {
	if f == nil {
		return nil
	}
	return &RegulationFilter{
		IncludeRepealed:        f.IncludeRepealed,
		IncludeNotYetEffective: f.IncludeNotYetEffective,
		DocNumbers:             slices.Clone(f.DocNumbers),
		EffectiveFrom:          f.EffectiveFrom,
		EffectiveTo:            f.EffectiveTo,
		BusinessLines:          slices.Clone(f.BusinessLines),
	}
}

// RegulationMetadataUpdate is the PATCH payload for updating a Document's
// regulatory metadata (/api/v1/knowledge/:id/regulation-metadata).
// Pointer fields distinguish omitted keys from explicit updates; EffectiveDateSet
// additionally detects an explicit JSON `"effective_date": null` clear request.
type RegulationMetadataUpdate struct {
	DocNumber           *string              `json:"doc_number,omitempty"`
	IssuingAuthority    *string              `json:"issuing_authority,omitempty"`
	EffectiveDate       *string              `json:"effective_date,omitempty"`
	EffectiveDateSet    bool                 `json:"-"`
	EffectivenessStatus *EffectivenessStatus `json:"effectiveness_status,omitempty"`
	BusinessLines       *[]string            `json:"business_lines,omitempty"`
}

// UnmarshalJSON tracks whether "effective_date" was explicitly present in JSON
// (including when set to null to clear the date).
func (u *RegulationMetadataUpdate) UnmarshalJSON(data []byte) error {
	type alias RegulationMetadataUpdate
	var decoded alias
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*u = RegulationMetadataUpdate(decoded)
	if _, ok := raw["effective_date"]; ok {
		u.EffectiveDateSet = true
	}
	return nil
}

// Enrichment status constants for RegulationClause.EnrichStatus.
const (
	RegulationClauseEnrichNone      = "none"
	RegulationClauseEnrichPending   = "pending"
	RegulationClauseEnrichCompleted = "completed"
	RegulationClauseEnrichFailed    = "failed"
)

// RegulationClause represents a structural Clause within a regulation Document
// whose identity (ID + ClauseKey) remains stable across re-parsing (GLOSSARY.md).
type RegulationClause struct {
	ID                  string          `json:"id"                             gorm:"column:id;type:varchar(36);primaryKey"`
	TenantID            uint64          `json:"tenant_id"                      gorm:"column:tenant_id;not null"`
	KnowledgeBaseID     string          `json:"knowledge_base_id"              gorm:"column:knowledge_base_id;type:varchar(36);not null"`
	KnowledgeID         string          `json:"knowledge_id"                   gorm:"column:knowledge_id;type:varchar(36);not null"`
	ClauseKey           string          `json:"clause_key"                     gorm:"column:clause_key;type:varchar(128);not null"`
	Label               string          `json:"label"                          gorm:"column:label;type:varchar(64);not null"`
	Breadcrumb          string          `json:"breadcrumb"                     gorm:"column:breadcrumb;type:text;not null"`
	Ordinal             int             `json:"ordinal"                        gorm:"column:ordinal;not null"`
	ContentHash         string          `json:"content_hash"                   gorm:"column:content_hash;type:varchar(64);not null"`
	ScenarioTags        StringSliceJSON `json:"scenario_tags"                  gorm:"column:scenario_tags;type:jsonb;not null;default:'[]'"`
	PlainInterpretation string          `json:"plain_interpretation,omitempty" gorm:"column:plain_interpretation;type:text"`
	EnrichStatus        string          `json:"enrich_status"                  gorm:"column:enrich_status;type:varchar(16);not null;default:'none'"`
	CreatedAt           time.Time       `json:"created_at"                     gorm:"column:created_at;not null"`
	UpdatedAt           time.Time       `json:"updated_at"                     gorm:"column:updated_at;not null"`
	DeletedAt           gorm.DeletedAt  `json:"deleted_at,omitempty"           gorm:"column:deleted_at;index"`
}

// TableName returns the canonical database table name for RegulationClause.
func (RegulationClause) TableName() string { return "regulation_clauses" }

// BeforeCreate assigns defaults for new RegulationClause rows.
func (c *RegulationClause) BeforeCreate(_ *gorm.DB) error {
	if c.ID == "" {
		c.ID = uuid.NewString()
	}
	if c.EnrichStatus == "" {
		c.EnrichStatus = RegulationClauseEnrichNone
	}
	if c.ScenarioTags == nil {
		c.ScenarioTags = StringSliceJSON{}
	}
	return nil
}

// SupersedeKind classifies a suspected pairing between two Documents in a Space.
type SupersedeKind string

const (
	SupersedeKindDuplicate  SupersedeKind = "duplicate"
	SupersedeKindNewVersion SupersedeKind = "new_version"
)

// IsValid reports whether k is a valid SupersedeKind.
func (k SupersedeKind) IsValid() bool {
	return k == SupersedeKindDuplicate || k == SupersedeKindNewVersion
}

// SupersedeState represents the resolution lifecycle state of a Supersede Candidate.
type SupersedeState string

const (
	SupersedeStatePending        SupersedeState = "pending"
	SupersedeStateMarkedRepealed SupersedeState = "marked_repealed"
	SupersedeStateMarkedPartial  SupersedeState = "marked_partial"
	SupersedeStateDismissed      SupersedeState = "dismissed"
)

// IsValid reports whether s is a valid SupersedeState.
func (s SupersedeState) IsValid() bool {
	switch s {
	case SupersedeStatePending, SupersedeStateMarkedRepealed, SupersedeStateMarkedPartial, SupersedeStateDismissed:
		return true
	default:
		return false
	}
}

// SupersedeAction represents the Member decision posted to resolve a Supersede Candidate.
type SupersedeAction string

const (
	SupersedeActionMarkRepealed SupersedeAction = "mark_repealed"
	SupersedeActionMarkPartial  SupersedeAction = "mark_partial"
	SupersedeActionDismiss      SupersedeAction = "dismiss"
)

// IsValid reports whether a is a valid SupersedeAction.
func (a SupersedeAction) IsValid() bool {
	switch a {
	case SupersedeActionMarkRepealed, SupersedeActionMarkPartial, SupersedeActionDismiss:
		return true
	default:
		return false
	}
}

// TargetState maps a SupersedeAction to the resulting SupersedeState.
func (a SupersedeAction) TargetState() (SupersedeState, bool) {
	switch a {
	case SupersedeActionMarkRepealed:
		return SupersedeStateMarkedRepealed, true
	case SupersedeActionMarkPartial:
		return SupersedeStateMarkedPartial, true
	case SupersedeActionDismiss:
		return SupersedeStateDismissed, true
	default:
		return "", false
	}
}

// TargetEffectivenessStatus maps a SupersedeAction to the Effectiveness Status
// to apply to the older Document. Returns ("", false) for dismiss or invalid actions.
func (a SupersedeAction) TargetEffectivenessStatus() (EffectivenessStatus, bool) {
	switch a {
	case SupersedeActionMarkRepealed:
		return EffectivenessRepealed, true
	case SupersedeActionMarkPartial:
		return EffectivenessPartiallyAmended, true
	default:
		return "", false
	}
}

// SupersedeRecommendationReasonEffectiveDate marks a candidate whose
// recommended newer Document was chosen by strictly later calendar effective_date.
const SupersedeRecommendationReasonEffectiveDate = "effective_date"

// SupersedeCandidate records a suspected pairing in which a newly added regulation
// Document may supersede or duplicate an older Document in the same Space (GLOSSARY.md).
type SupersedeCandidate struct {
	ID                        string         `json:"id"                                     gorm:"column:id;type:varchar(36);primaryKey"`
	TenantID                  uint64         `json:"tenant_id"                              gorm:"column:tenant_id;not null"`
	KnowledgeBaseID           string         `json:"knowledge_base_id"                      gorm:"column:knowledge_base_id;type:varchar(36);not null"`
	NewKnowledgeID            string         `json:"new_knowledge_id"                       gorm:"column:new_knowledge_id;type:varchar(36);not null"`
	OldKnowledgeID            string         `json:"old_knowledge_id"                       gorm:"column:old_knowledge_id;type:varchar(36);not null"`
	NewTitle                  string         `json:"new_title,omitempty"                    gorm:"-"`
	OldTitle                  string         `json:"old_title,omitempty"                    gorm:"-"`
	NewDocNumber              string         `json:"new_doc_number,omitempty"               gorm:"-"`
	OldDocNumber              string         `json:"old_doc_number,omitempty"               gorm:"-"`
	NewEffectiveDate          string         `json:"new_effective_date,omitempty"           gorm:"-"`
	OldEffectiveDate          string         `json:"old_effective_date,omitempty"           gorm:"-"`
	RecommendedNewKnowledgeID string         `json:"recommended_new_knowledge_id,omitempty" gorm:"-"`
	RecommendationReason      string         `json:"recommendation_reason,omitempty"        gorm:"-"`
	Kind                      SupersedeKind  `json:"kind"                                   gorm:"column:kind;type:varchar(16);not null"`
	TitleSimilarity           *float32       `json:"title_similarity,omitempty"             gorm:"column:title_similarity;type:real"`
	ClauseOverlap             *float32       `json:"clause_overlap,omitempty"               gorm:"column:clause_overlap;type:real"`
	State                     SupersedeState `json:"state"                                  gorm:"column:state;type:varchar(24);not null;default:'pending'"`
	ResolvedBy                *string        `json:"resolved_by,omitempty"                  gorm:"column:resolved_by;type:varchar(36)"`
	ResolvedAt                *time.Time     `json:"resolved_at,omitempty"                  gorm:"column:resolved_at"`
	CreatedAt                 time.Time      `json:"created_at"                             gorm:"column:created_at;not null"`
}

// TableName returns the canonical database table name for SupersedeCandidate.
func (SupersedeCandidate) TableName() string { return "supersede_candidates" }

// BeforeCreate assigns defaults for new SupersedeCandidate rows.
func (c *SupersedeCandidate) BeforeCreate(_ *gorm.DB) error {
	if c.ID == "" {
		c.ID = uuid.NewString()
	}
	if c.State == "" {
		c.State = SupersedeStatePending
	}
	return nil
}

// RegulationClauseChunk is a Chunk projection returned inside RegulationClauseDetail.
type RegulationClauseChunk struct {
	ID             string         `json:"id"`
	Content        string         `json:"content"`
	ContextHeader  string         `json:"context_header,omitempty"`
	SourceLocators SourceLocators `json:"source_locators,omitempty"`
}

// RegulationClauseDetail is the API payload returned by
// GET /api/v1/knowledge/:id/clauses/:clause_key.
type RegulationClauseDetail struct {
	ID              string                  `json:"id"`
	KnowledgeID     string                  `json:"knowledge_id"`
	KnowledgeBaseID string                  `json:"knowledge_base_id"`
	ClauseKey       string                  `json:"clause_key"`
	Label           string                  `json:"label"`
	Breadcrumb      string                  `json:"breadcrumb"`
	Ordinal         int                     `json:"ordinal"`
	Chunks          []RegulationClauseChunk `json:"chunks"`
}
