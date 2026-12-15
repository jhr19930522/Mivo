package types

import (
	"database/sql/driver"
	"encoding/json"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/utils/pinyin"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// ReportingSystemCode identifies a regulatory Reporting System family (GLOSSARY.md).
type ReportingSystemCode string

const (
	SystemCodeEAST        ReportingSystemCode = "east"
	SystemCodeOneTable    ReportingSystemCode = "one_table"
	SystemCode1104        ReportingSystemCode = "r1104"
	SystemCodeFinBaseData ReportingSystemCode = "fin_base_data"
	SystemCodePBOCCentral ReportingSystemCode = "pboc_central"
)

// AllReportingSystemCodes enumerates all supported regulatory Reporting Systems.
var AllReportingSystemCodes = []ReportingSystemCode{
	SystemCodeEAST,
	SystemCodeOneTable,
	SystemCode1104,
	SystemCodeFinBaseData,
	SystemCodePBOCCentral,
}

// IsValid reports whether c is one of the canonical Reporting System codes.
func (c ReportingSystemCode) IsValid() bool {
	switch c {
	case SystemCodeEAST,
		SystemCodeOneTable,
		SystemCode1104,
		SystemCodeFinBaseData,
		SystemCodePBOCCentral:
		return true
	default:
		return false
	}
}

// DisplayName returns the human-readable Chinese label for the Reporting System.
func (c ReportingSystemCode) DisplayName() string {
	switch c {
	case SystemCodeEAST:
		return "EAST"
	case SystemCodeOneTable:
		return "一表通"
	case SystemCode1104:
		return "1104"
	case SystemCodeFinBaseData:
		return "金融基础数据"
	case SystemCodePBOCCentral:
		return "人行大集中"
	default:
		return string(c)
	}
}

// ReportingBasisRole classifies a Space's Reporting Basis role: Standard Basis
// ("standard") or Bank Basis ("bank").
type ReportingBasisRole string

const (
	BasisRoleStandard ReportingBasisRole = "standard"
	BasisRoleBank     ReportingBasisRole = "bank"
)

// IsValid reports whether r is a valid ReportingBasisRole.
func (r ReportingBasisRole) IsValid() bool {
	return r == BasisRoleStandard || r == BasisRoleBank
}

// ReportingBasisConfig controls opt-in Reporting Basis features for a Space.
// Source Bank identity is NEVER stored here — see SpaceSourceBank (ADR-0009).
type ReportingBasisConfig struct {
	// Role designates the Space as a Standard Basis library ("standard") or a Bank Basis library ("bank").
	Role ReportingBasisRole `yaml:"role" json:"role" enums:"standard,bank" extensions:"x-agent=reporting_basis_role"`
}

// IsEnabled reports whether Reporting Basis is enabled with a valid role. Safe on nil receiver.
func (c *ReportingBasisConfig) IsEnabled() bool {
	return c != nil && c.Role.IsValid()
}

// IsStandard reports whether the Space holds a Standard Basis library. Safe on nil receiver.
func (c *ReportingBasisConfig) IsStandard() bool {
	return c != nil && c.Role == BasisRoleStandard
}

// IsBank reports whether the Space holds a Bank Basis library. Safe on nil receiver.
func (c *ReportingBasisConfig) IsBank() bool {
	return c != nil && c.Role == BasisRoleBank
}

// Value serializes ReportingBasisConfig as JSON text for PostgreSQL JSONB and SQLite TEXT columns.
func (c ReportingBasisConfig) Value() (driver.Value, error) {
	b, err := json.Marshal(c)
	if err != nil {
		return nil, err
	}
	return string(b), nil
}

// Scan deserializes ReportingBasisConfig from a database value.
func (c *ReportingBasisConfig) Scan(value interface{}) error {
	if value == nil {
		*c = ReportingBasisConfig{}
		return nil
	}
	b, err := toJSONBytes(value, "ReportingBasisConfig")
	if err != nil {
		return err
	}
	if len(b) == 0 || string(b) == "null" {
		*c = ReportingBasisConfig{}
		return nil
	}
	return json.Unmarshal(b, c)
}

// BankBasisStatus represents the publication lifecycle state of a whole-versioned Bank Basis (ADR-0011).
type BankBasisStatus string

const (
	BasisStatusDraft     BankBasisStatus = "draft"
	BasisStatusPublished BankBasisStatus = "published"
)

// IsValid reports whether s is a valid BankBasisStatus.
func (s BankBasisStatus) IsValid() bool {
	return s == BasisStatusDraft || s == BasisStatusPublished
}

// MappingMethod describes how an Item Mapping produces a Reporting Item's value.
type MappingMethod string

const (
	MappingMethodDirect  MappingMethod = "direct"
	MappingMethodDerived MappingMethod = "derived"
	MappingMethodFixed   MappingMethod = "fixed"
	MappingMethodManual  MappingMethod = "manual"
	MappingMethodFormula MappingMethod = "formula"
	MappingMethodNone    MappingMethod = "none"
)

// IsValid reports whether m is a canonical MappingMethod.
func (m MappingMethod) IsValid() bool {
	switch m {
	case MappingMethodDirect,
		MappingMethodDerived,
		MappingMethodFixed,
		MappingMethodManual,
		MappingMethodFormula,
		MappingMethodNone:
		return true
	default:
		return false
	}
}

// BasisSatisfaction records how far the bank's data currently satisfies a Reporting Item.
type BasisSatisfaction string

const (
	BasisSatisfactionFull    BasisSatisfaction = "full"
	BasisSatisfactionPartial BasisSatisfaction = "partial"
	BasisSatisfactionNone    BasisSatisfaction = "none"
	BasisSatisfactionPending BasisSatisfaction = "pending"
)

// IsValid reports whether s is a canonical BasisSatisfaction value.
func (s BasisSatisfaction) IsValid() bool {
	switch s {
	case BasisSatisfactionFull,
		BasisSatisfactionPartial,
		BasisSatisfactionNone,
		BasisSatisfactionPending:
		return true
	default:
		return false
	}
}

// ItemCorrespondenceRelation characterizes how two cross-system Reporting Items relate.
type ItemCorrespondenceRelation string

const (
	CorrespondenceIdentical ItemCorrespondenceRelation = "identical"
	CorrespondenceDiffers   ItemCorrespondenceRelation = "differs"
)

// IsValid reports whether r is a valid ItemCorrespondenceRelation.
func (r ItemCorrespondenceRelation) IsValid() bool {
	return r == CorrespondenceIdentical || r == CorrespondenceDiffers
}

// BasisImportSource identifies where a BasisImportJob's input file came from.
type BasisImportSource string

const (
	BasisImportSourceUpload    BasisImportSource = "upload"
	BasisImportSourceKnowledge BasisImportSource = "knowledge"
)

// IsValid reports whether s is a valid BasisImportSource.
func (s BasisImportSource) IsValid() bool {
	return s == BasisImportSourceUpload || s == BasisImportSourceKnowledge
}

// BasisImportTarget identifies whether an import writes to Standard Basis or Bank Basis.
type BasisImportTarget string

const (
	BasisImportTargetStandard BasisImportTarget = "standard"
	BasisImportTargetBank     BasisImportTarget = "bank"
)

// IsValid reports whether t is a valid BasisImportTarget.
func (t BasisImportTarget) IsValid() bool {
	return t == BasisImportTargetStandard || t == BasisImportTargetBank
}

// BasisImportJobStatus tracks the async analyze -> review -> apply lifecycle (ADR-0010).
type BasisImportJobStatus string

const (
	BasisImportStatusAnalyzing      BasisImportJobStatus = "analyzing"
	BasisImportStatusAwaitingReview BasisImportJobStatus = "awaiting_review"
	BasisImportStatusApplying       BasisImportJobStatus = "applying"
	BasisImportStatusApplied        BasisImportJobStatus = "applied"
	BasisImportStatusFailed         BasisImportJobStatus = "failed"
)

// IsValid reports whether s is a valid BasisImportJobStatus.
func (s BasisImportJobStatus) IsValid() bool {
	switch s {
	case BasisImportStatusAnalyzing,
		BasisImportStatusAwaitingReview,
		BasisImportStatusApplying,
		BasisImportStatusApplied,
		BasisImportStatusFailed:
		return true
	default:
		return false
	}
}

// BasisSourceAnchor links a Standard Basis ReportingTable or ReportingItem back to
// its originating spreadsheet cell or regulatory Clause (ADR-0011).
type BasisSourceAnchor struct {
	KnowledgeID string `json:"knowledge_id,omitempty"`
	Sheet       string `json:"sheet,omitempty"`
	Row         int    `json:"row,omitempty"`
	ClauseID    string `json:"clause_id,omitempty"`
	ClauseKey   string `json:"clause_key,omitempty"`
}

// Value serializes BasisSourceAnchor as JSON text for PostgreSQL JSONB and SQLite TEXT columns.
func (a BasisSourceAnchor) Value() (driver.Value, error) {
	b, err := json.Marshal(a)
	if err != nil {
		return nil, err
	}
	return string(b), nil
}

// Scan deserializes BasisSourceAnchor from a database value.
func (a *BasisSourceAnchor) Scan(value interface{}) error {
	if value == nil {
		*a = BasisSourceAnchor{}
		return nil
	}
	b, err := toJSONBytes(value, "BasisSourceAnchor")
	if err != nil {
		return err
	}
	if len(b) == 0 || string(b) == "null" {
		*a = BasisSourceAnchor{}
		return nil
	}
	return json.Unmarshal(b, a)
}

// SourceFieldRef references one source table/column used by an ItemMapping's technical facet.
type SourceFieldRef struct {
	Table string `json:"table,omitempty"`
	Field string `json:"field,omitempty"`
	Label string `json:"label,omitempty"`
}

// SourceFieldRefList stores a slice of SourceFieldRef as a non-null JSON array ("[]")
// across PostgreSQL JSONB and SQLite TEXT columns.
type SourceFieldRefList []SourceFieldRef

// Value implements driver.Valuer, returning a JSON array string (never NULL or "null").
func (l SourceFieldRefList) Value() (driver.Value, error) {
	if len(l) == 0 {
		return "[]", nil
	}
	b, err := json.Marshal([]SourceFieldRef(l))
	if err != nil {
		return nil, err
	}
	return string(b), nil
}

// Scan implements sql.Scanner for SourceFieldRefList.
func (l *SourceFieldRefList) Scan(value interface{}) error {
	if value == nil {
		*l = SourceFieldRefList{}
		return nil
	}
	b, err := toJSONBytes(value, "SourceFieldRefList")
	if err != nil {
		return err
	}
	if len(b) == 0 || string(b) == "null" {
		*l = SourceFieldRefList{}
		return nil
	}
	var out []SourceFieldRef
	if err := json.Unmarshal(b, &out); err != nil {
		return err
	}
	if out == nil {
		out = []SourceFieldRef{}
	}
	*l = SourceFieldRefList(out)
	return nil
}

// MarshalJSON guarantees a JSON array ("[]") rather than JSON null when nil.
func (l SourceFieldRefList) MarshalJSON() ([]byte, error) {
	if l == nil {
		return []byte("[]"), nil
	}
	return json.Marshal([]SourceFieldRef(l))
}

// SpaceSourceBank stores the confidential Source Bank identity for a bank Space (ADR-0009).
// It MUST NEVER be attached to or serialized with KnowledgeBase.
type SpaceSourceBank struct {
	KnowledgeBaseID string          `json:"knowledge_base_id" gorm:"column:knowledge_base_id;type:varchar(36);primaryKey"`
	TenantID        uint64          `json:"tenant_id"         gorm:"column:tenant_id;not null"`
	RealName        string          `json:"real_name"         gorm:"column:real_name;type:varchar(255);not null"`
	Aliases         StringSliceJSON `json:"aliases"           gorm:"column:aliases;type:jsonb;not null;default:'[]'"`
	CreatedAt       time.Time       `json:"created_at"        gorm:"column:created_at;not null"`
	UpdatedAt       time.Time       `json:"updated_at"        gorm:"column:updated_at;not null"`
}

// TableName returns the canonical database table name for SpaceSourceBank.
func (SpaceSourceBank) TableName() string { return "space_source_banks" }

// BeforeCreate ensures Aliases is initialized to a non-nil slice.
func (s *SpaceSourceBank) BeforeCreate(_ *gorm.DB) error {
	if s.Aliases == nil {
		s.Aliases = StringSliceJSON{}
	}
	return nil
}

// ReportingSystemVersion represents one numbered regulation version of a Reporting System
// (e.g. EAST 5.0 or 一表通 2.2) holding a shared Standard Basis (GLOSSARY.md, ADR-0011).
type ReportingSystemVersion struct {
	ID                  string              `json:"id"                    gorm:"column:id;type:varchar(36);primaryKey"`
	TenantID            uint64              `json:"tenant_id"             gorm:"column:tenant_id;not null"`
	KnowledgeBaseID     string              `json:"knowledge_base_id"     gorm:"column:knowledge_base_id;type:varchar(36);not null"`
	SystemCode          ReportingSystemCode `json:"system_code"           gorm:"column:system_code;type:varchar(32);not null"`
	VersionLabel        string              `json:"version_label"         gorm:"column:version_label;type:varchar(64);not null"`
	EffectiveFrom       *time.Time          `json:"effective_from,omitempty" gorm:"column:effective_from;type:date"`
	EffectiveTo         *time.Time          `json:"effective_to,omitempty"   gorm:"column:effective_to;type:date"`
	SourceKnowledgeIDs  StringSliceJSON     `json:"source_knowledge_ids"  gorm:"column:source_knowledge_ids;type:jsonb;not null;default:'[]'"`
	PendingVerification bool                `json:"pending_verification"  gorm:"column:pending_verification;not null;default:false"`
	CreatedAt           time.Time           `json:"created_at"            gorm:"column:created_at;not null"`
	UpdatedAt           time.Time           `json:"updated_at"            gorm:"column:updated_at;not null"`
	DeletedAt           gorm.DeletedAt      `json:"deleted_at,omitempty"  gorm:"column:deleted_at;index"`
}

// TableName returns the canonical database table name for ReportingSystemVersion.
func (ReportingSystemVersion) TableName() string { return "reporting_system_versions" }

// BeforeCreate assigns defaults for new ReportingSystemVersion rows.
func (v *ReportingSystemVersion) BeforeCreate(_ *gorm.DB) error {
	if v.ID == "" {
		v.ID = uuid.NewString()
	}
	if v.SourceKnowledgeIDs == nil {
		v.SourceKnowledgeIDs = StringSliceJSON{}
	}
	return nil
}

// ReportingTable represents one table of a Reporting System version (GLOSSARY.md).
type ReportingTable struct {
	ID              string             `json:"id"                        gorm:"column:id;type:varchar(36);primaryKey"`
	TenantID        uint64             `json:"tenant_id"                 gorm:"column:tenant_id;not null"`
	KnowledgeBaseID string             `json:"knowledge_base_id"         gorm:"column:knowledge_base_id;type:varchar(36);not null"`
	SystemVersionID string             `json:"system_version_id"         gorm:"column:system_version_id;type:varchar(36);not null"`
	Code            string             `json:"code,omitempty"            gorm:"column:code;type:varchar(64)"`
	Name            string             `json:"name"                      gorm:"column:name;type:varchar(255);not null"`
	CollectionScope string             `json:"collection_scope,omitempty" gorm:"column:collection_scope;type:text"`
	RegulatorNotes  string             `json:"regulator_notes,omitempty" gorm:"column:regulator_notes;type:text"`
	Frequency       string             `json:"frequency,omitempty"       gorm:"column:frequency;type:varchar(16)"`
	LoadType        string             `json:"load_type,omitempty"       gorm:"column:load_type;type:varchar(16)"`
	EnabledFrom     *time.Time         `json:"enabled_from,omitempty"    gorm:"column:enabled_from;type:date"`
	DisabledFrom    *time.Time         `json:"disabled_from,omitempty"   gorm:"column:disabled_from;type:date"`
	Seq             int                `json:"seq"                       gorm:"column:seq;not null;default:0"`
	SourceAnchor    *BasisSourceAnchor `json:"source_anchor,omitempty"   gorm:"column:source_anchor;type:jsonb"`
	Pinyin          string             `json:"-"                         gorm:"column:pinyin;type:text;not null;default:''"`
	PinyinInitials  string             `json:"-"                         gorm:"column:pinyin_initials;type:varchar(255);not null;default:''"`
	CreatedAt       time.Time          `json:"created_at"                gorm:"column:created_at;not null"`
	UpdatedAt       time.Time          `json:"updated_at"                gorm:"column:updated_at;not null"`
	DeletedAt       gorm.DeletedAt     `json:"deleted_at,omitempty"      gorm:"column:deleted_at;index"`
}

// TableName returns the canonical database table name for ReportingTable.
func (ReportingTable) TableName() string { return "reporting_tables" }

// RefreshPinyin recomputes full Chinese pinyin and pinyin initials from Name and Code.
func (t *ReportingTable) RefreshPinyin() {
	if t == nil {
		return
	}
	t.Pinyin, t.PinyinInitials = pinyin.Compute(strings.TrimSpace(t.Name + " " + t.Code))
}

// BeforeCreate assigns a UUID if ID is unset.
func (t *ReportingTable) BeforeCreate(_ *gorm.DB) error {
	if t.ID == "" {
		t.ID = uuid.NewString()
	}
	return nil
}

// BeforeSave keeps Pinyin and PinyinInitials synchronized on every save.
func (t *ReportingTable) BeforeSave(_ *gorm.DB) error {
	t.RefreshPinyin()
	return nil
}

// ReportingItem represents the smallest reporting unit inside a ReportingTable (GLOSSARY.md).
type ReportingItem struct {
	ID                  string             `json:"id"                         gorm:"column:id;type:varchar(36);primaryKey"`
	TenantID            uint64             `json:"tenant_id"                  gorm:"column:tenant_id;not null"`
	KnowledgeBaseID     string             `json:"knowledge_base_id"          gorm:"column:knowledge_base_id;type:varchar(36);not null"`
	TableID             string             `json:"table_id"                   gorm:"column:table_id;type:varchar(36);not null"`
	Code                string             `json:"code,omitempty"             gorm:"column:code;type:varchar(64)"`
	Name                string             `json:"name"                       gorm:"column:name;type:varchar(255);not null"`
	NameEN              string             `json:"name_en,omitempty"          gorm:"column:name_en;type:varchar(128)"`
	DataFormat          string             `json:"data_format,omitempty"      gorm:"column:data_format;type:varchar(64)"`
	Definition          string             `json:"definition,omitempty"       gorm:"column:definition;type:text"`
	FillingRule         string             `json:"filling_rule,omitempty"     gorm:"column:filling_rule;type:text"`
	CodeValues          string             `json:"code_values,omitempty"      gorm:"column:code_values;type:text"`
	IsFormula           bool               `json:"is_formula"                 gorm:"column:is_formula;not null;default:false"`
	Formula             string             `json:"formula,omitempty"          gorm:"column:formula;type:text"`
	EnabledFrom         *time.Time         `json:"enabled_from,omitempty"     gorm:"column:enabled_from;type:date"`
	DisabledFrom        *time.Time         `json:"disabled_from,omitempty"    gorm:"column:disabled_from;type:date"`
	Seq                 int                `json:"seq"                        gorm:"column:seq;not null;default:0"`
	SourceAnchor        *BasisSourceAnchor `json:"source_anchor,omitempty"    gorm:"column:source_anchor;type:jsonb"`
	PendingVerification bool               `json:"pending_verification"       gorm:"column:pending_verification;not null;default:false"`
	Pinyin              string             `json:"-"                          gorm:"column:pinyin;type:text;not null;default:''"`
	PinyinInitials      string             `json:"-"                          gorm:"column:pinyin_initials;type:varchar(255);not null;default:''"`
	CreatedAt           time.Time          `json:"created_at"                 gorm:"column:created_at;not null"`
	UpdatedAt           time.Time          `json:"updated_at"                 gorm:"column:updated_at;not null"`
	DeletedAt           gorm.DeletedAt     `json:"deleted_at,omitempty"       gorm:"column:deleted_at;index"`
}

// TableName returns the canonical database table name for ReportingItem.
func (ReportingItem) TableName() string { return "reporting_items" }

// RefreshPinyin recomputes full Chinese pinyin and pinyin initials from Name and Code.
func (i *ReportingItem) RefreshPinyin() {
	if i == nil {
		return
	}
	i.Pinyin, i.PinyinInitials = pinyin.Compute(strings.TrimSpace(i.Name + " " + i.Code))
}

// BeforeCreate assigns a UUID if ID is unset.
func (i *ReportingItem) BeforeCreate(_ *gorm.DB) error {
	if i.ID == "" {
		i.ID = uuid.NewString()
	}
	return nil
}

// BeforeSave keeps Pinyin and PinyinInitials synchronized on every save.
func (i *ReportingItem) BeforeSave(_ *gorm.DB) error {
	i.RefreshPinyin()
	return nil
}

// ReportingItemCorrespondence links two ReportingItems from different Reporting Systems,
// bound to the regulation versions on both sides (GLOSSARY.md, ADR-0011).
type ReportingItemCorrespondence struct {
	ID              string                     `json:"id"                    gorm:"column:id;type:varchar(36);primaryKey"`
	TenantID        uint64                     `json:"tenant_id"             gorm:"column:tenant_id;not null"`
	KnowledgeBaseID string                     `json:"knowledge_base_id"     gorm:"column:knowledge_base_id;type:varchar(36);not null"`
	FromItemID      string                     `json:"from_item_id"          gorm:"column:from_item_id;type:varchar(36);not null"`
	ToItemID        string                     `json:"to_item_id"            gorm:"column:to_item_id;type:varchar(36);not null"`
	FromVersionID   string                     `json:"from_version_id"       gorm:"column:from_version_id;type:varchar(36);not null"`
	ToVersionID     string                     `json:"to_version_id"         gorm:"column:to_version_id;type:varchar(36);not null"`
	Relation        ItemCorrespondenceRelation `json:"relation"              gorm:"column:relation;type:varchar(16);not null"`
	DiffNote        string                     `json:"diff_note,omitempty"   gorm:"column:diff_note;type:text"`
	SourceNote      string                     `json:"source_note,omitempty" gorm:"column:source_note;type:text"`
	CreatedAt       time.Time                  `json:"created_at"            gorm:"column:created_at;not null"`
	UpdatedAt       time.Time                  `json:"updated_at"            gorm:"column:updated_at;not null"`
	DeletedAt       gorm.DeletedAt             `json:"deleted_at,omitempty"  gorm:"column:deleted_at;index"`
}

// TableName returns the canonical database table name for ReportingItemCorrespondence.
func (ReportingItemCorrespondence) TableName() string { return "reporting_item_correspondences" }

// BeforeCreate assigns a UUID if ID is unset.
func (c *ReportingItemCorrespondence) BeforeCreate(_ *gorm.DB) error {
	if c.ID == "" {
		c.ID = uuid.NewString()
	}
	return nil
}

// BankBasis represents one immutable published version or in-progress draft of a bank's
// implementation of a ReportingTable (ADR-0011).
type BankBasis struct {
	ID               string          `json:"id"                       gorm:"column:id;type:varchar(36);primaryKey"`
	TenantID         uint64          `json:"tenant_id"                gorm:"column:tenant_id;not null"`
	KnowledgeBaseID  string          `json:"knowledge_base_id"        gorm:"column:knowledge_base_id;type:varchar(36);not null"`
	ReportingTableID string          `json:"reporting_table_id"       gorm:"column:reporting_table_id;type:varchar(36);not null"`
	VersionNo        int             `json:"version_no"               gorm:"column:version_no;not null"`
	Status           BankBasisStatus `json:"status"                   gorm:"column:status;type:varchar(16);not null"`
	EffectiveFrom    *time.Time      `json:"effective_from,omitempty" gorm:"column:effective_from;type:date"`
	EffectiveTo      *time.Time      `json:"effective_to,omitempty"   gorm:"column:effective_to;type:date"`
	ChangeNote       string          `json:"change_note,omitempty"    gorm:"column:change_note;type:text"`
	CreatedBy        string          `json:"created_by,omitempty"     gorm:"column:created_by;type:varchar(36)"`
	PublishedBy      *string         `json:"published_by,omitempty"   gorm:"column:published_by;type:varchar(36)"`
	PublishedAt      *time.Time      `json:"published_at,omitempty"   gorm:"column:published_at"`
	CreatedAt        time.Time       `json:"created_at"               gorm:"column:created_at;not null"`
	UpdatedAt        time.Time       `json:"updated_at"               gorm:"column:updated_at;not null"`
	DeletedAt        gorm.DeletedAt  `json:"deleted_at,omitempty"     gorm:"column:deleted_at;index"`
}

// TableName returns the canonical database table name for BankBasis.
func (BankBasis) TableName() string { return "bank_bases" }

// BeforeCreate assigns defaults for new BankBasis rows.
func (b *BankBasis) BeforeCreate(_ *gorm.DB) error {
	if b.ID == "" {
		b.ID = uuid.NewString()
	}
	if b.Status == "" {
		b.Status = BasisStatusDraft
	}
	return nil
}

// BasisSegment represents one business-line or data-source slice of a BankBasis (ADR-0011).
type BasisSegment struct {
	ID              string         `json:"id"                         gorm:"column:id;type:varchar(36);primaryKey"`
	TenantID        uint64         `json:"tenant_id"                  gorm:"column:tenant_id;not null"`
	KnowledgeBaseID string         `json:"knowledge_base_id"          gorm:"column:knowledge_base_id;type:varchar(36);not null"`
	BankBasisID     string         `json:"bank_basis_id"              gorm:"column:bank_basis_id;type:varchar(36);not null"`
	Seq             int            `json:"seq"                        gorm:"column:seq;not null;default:0"`
	Name            string         `json:"name"                       gorm:"column:name;type:varchar(255);not null"`
	SourceSystems   string         `json:"source_systems,omitempty"   gorm:"column:source_systems;type:text"`
	SourceScreens   string         `json:"source_screens,omitempty"   gorm:"column:source_screens;type:text"`
	CollectionScope string         `json:"collection_scope,omitempty" gorm:"column:collection_scope;type:text"`
	Filters         string         `json:"filters,omitempty"          gorm:"column:filters;type:text"`
	BusinessRules   string         `json:"business_rules,omitempty"   gorm:"column:business_rules;type:text"`
	Remarks         string         `json:"remarks,omitempty"          gorm:"column:remarks;type:text"`
	TechMainTable   string         `json:"tech_main_table,omitempty"  gorm:"column:tech_main_table;type:text"`
	TechJoins       string         `json:"tech_joins,omitempty"       gorm:"column:tech_joins;type:text"`
	TechConditions  string         `json:"tech_conditions,omitempty"  gorm:"column:tech_conditions;type:text"`
	CreatedAt       time.Time      `json:"created_at"                 gorm:"column:created_at;not null"`
	UpdatedAt       time.Time      `json:"updated_at"                 gorm:"column:updated_at;not null"`
	DeletedAt       gorm.DeletedAt `json:"deleted_at,omitempty"       gorm:"column:deleted_at;index"`
}

// TableName returns the canonical database table name for BasisSegment.
func (BasisSegment) TableName() string { return "basis_segments" }

// BeforeCreate assigns a UUID if ID is unset.
func (s *BasisSegment) BeforeCreate(_ *gorm.DB) error {
	if s.ID == "" {
		s.ID = uuid.NewString()
	}
	return nil
}

// ItemMapping specifies how one BasisSegment fills one ReportingItem across both
// business and technical facets (GLOSSARY.md, ADR-0011).
type ItemMapping struct {
	ID               string             `json:"id"                          gorm:"column:id;type:varchar(36);primaryKey"`
	TenantID         uint64             `json:"tenant_id"                   gorm:"column:tenant_id;not null"`
	KnowledgeBaseID  string             `json:"knowledge_base_id"           gorm:"column:knowledge_base_id;type:varchar(36);not null"`
	SegmentID        string             `json:"segment_id"                  gorm:"column:segment_id;type:varchar(36);not null"`
	ReportingItemID  string             `json:"reporting_item_id"           gorm:"column:reporting_item_id;type:varchar(36);not null"`
	SourceSystem     string             `json:"source_system,omitempty"     gorm:"column:source_system;type:text"`
	Screen           string             `json:"screen,omitempty"            gorm:"column:screen;type:text"`
	ScreenField      string             `json:"screen_field,omitempty"      gorm:"column:screen_field;type:text"`
	BusinessRule     string             `json:"business_rule,omitempty"     gorm:"column:business_rule;type:text"`
	Remarks          string             `json:"remarks,omitempty"           gorm:"column:remarks;type:text"`
	MappingMethod    *MappingMethod     `json:"mapping_method,omitempty"    gorm:"column:mapping_method;type:varchar(16)"`
	Expression       string             `json:"expression,omitempty"        gorm:"column:expression;type:text"`
	SourceFields     SourceFieldRefList `json:"source_fields"               gorm:"column:source_fields;type:jsonb;not null;default:'[]'"`
	Measure          string             `json:"measure,omitempty"           gorm:"column:measure;type:text"`
	DimensionFilter  string             `json:"dimension_filter,omitempty"  gorm:"column:dimension_filter;type:text"`
	Satisfaction     *BasisSatisfaction `json:"satisfaction,omitempty"      gorm:"column:satisfaction;type:varchar(16)"`
	SatisfactionNote string             `json:"satisfaction_note,omitempty" gorm:"column:satisfaction_note;type:text"`
	OpenQuestion     string             `json:"open_question,omitempty"     gorm:"column:open_question;type:text"`
	CreatedAt        time.Time          `json:"created_at"                  gorm:"column:created_at;not null"`
	UpdatedAt        time.Time          `json:"updated_at"                  gorm:"column:updated_at;not null"`
	DeletedAt        gorm.DeletedAt     `json:"deleted_at,omitempty"        gorm:"column:deleted_at;index"`
}

// TableName returns the canonical database table name for ItemMapping.
func (ItemMapping) TableName() string { return "item_mappings" }

// BeforeCreate assigns defaults for new ItemMapping rows.
func (m *ItemMapping) BeforeCreate(_ *gorm.DB) error {
	if m.ID == "" {
		m.ID = uuid.NewString()
	}
	if m.SourceFields == nil {
		m.SourceFields = SourceFieldRefList{}
	}
	return nil
}

// BasisFormatProfile stores a confirmed extraction plan keyed by normalized header fingerprint
// for reuse across future spreadsheet imports (GLOSSARY.md, ADR-0010).
type BasisFormatProfile struct {
	ID          string         `json:"id"                   gorm:"column:id;type:varchar(36);primaryKey"`
	TenantID    uint64         `json:"tenant_id"            gorm:"column:tenant_id;not null"`
	Name        string         `json:"name"                 gorm:"column:name;type:varchar(255);not null"`
	Fingerprint string         `json:"fingerprint"          gorm:"column:fingerprint;type:varchar(64);not null"`
	Plan        JSONObjectMap  `json:"plan"                 gorm:"column:plan;type:jsonb;not null;default:'{}'"`
	UseCount    int            `json:"use_count"            gorm:"column:use_count;not null;default:0"`
	CreatedAt   time.Time      `json:"created_at"           gorm:"column:created_at;not null"`
	UpdatedAt   time.Time      `json:"updated_at"           gorm:"column:updated_at;not null"`
	DeletedAt   gorm.DeletedAt `json:"deleted_at,omitempty" gorm:"column:deleted_at;index"`
}

// TableName returns the canonical database table name for BasisFormatProfile.
func (BasisFormatProfile) TableName() string { return "basis_format_profiles" }

// BeforeCreate assigns defaults for new BasisFormatProfile rows.
func (p *BasisFormatProfile) BeforeCreate(_ *gorm.DB) error {
	if p.ID == "" {
		p.ID = uuid.NewString()
	}
	if p.Plan == nil {
		p.Plan = JSONObjectMap{}
	}
	return nil
}

// BasisImportJob records an asynchronous analyze -> preview -> apply basis import run (ADR-0010).
type BasisImportJob struct {
	ID              string               `json:"id"                        gorm:"column:id;type:varchar(36);primaryKey"`
	TenantID        uint64               `json:"tenant_id"                 gorm:"column:tenant_id;not null"`
	KnowledgeBaseID string               `json:"knowledge_base_id"         gorm:"column:knowledge_base_id;type:varchar(36);not null"`
	Source          BasisImportSource    `json:"source"                    gorm:"column:source;type:varchar(16);not null"`
	KnowledgeID     *string              `json:"knowledge_id,omitempty"    gorm:"column:knowledge_id;type:varchar(36)"`
	FilePath        string               `json:"file_path,omitempty"       gorm:"column:file_path;type:text"`
	Target          BasisImportTarget    `json:"target"                    gorm:"column:target;type:varchar(16);not null"`
	Status          BasisImportJobStatus `json:"status"                    gorm:"column:status;type:varchar(24);not null"`
	Plan            *JSONObjectMap       `json:"plan,omitempty"            gorm:"column:plan;type:jsonb"`
	Preview         *JSONObjectMap       `json:"preview,omitempty"         gorm:"column:preview;type:jsonb"`
	DeidentifyHits  JSON                 `json:"deidentify_hits,omitempty" gorm:"column:deidentify_hits;type:jsonb"`
	ProfileID       *string              `json:"profile_id,omitempty"      gorm:"column:profile_id;type:varchar(36)"`
	Error           string               `json:"error,omitempty"           gorm:"column:error;type:text"`
	CreatedBy       string               `json:"created_by,omitempty"      gorm:"column:created_by;type:varchar(36)"`
	CreatedAt       time.Time            `json:"created_at"                gorm:"column:created_at;not null"`
	UpdatedAt       time.Time            `json:"updated_at"                gorm:"column:updated_at;not null"`
	DeletedAt       gorm.DeletedAt       `json:"deleted_at,omitempty"      gorm:"column:deleted_at;index"`
}

// TableName returns the canonical database table name for BasisImportJob.
func (BasisImportJob) TableName() string { return "basis_import_jobs" }

// BeforeCreate assigns defaults for new BasisImportJob rows.
func (j *BasisImportJob) BeforeCreate(_ *gorm.DB) error {
	if j.ID == "" {
		j.ID = uuid.NewString()
	}
	if j.Status == "" {
		j.Status = BasisImportStatusAnalyzing
	}
	return nil
}

// --- Query / Projection DTOs ---

// ReportingSystemTreeNode groups one ReportingSystemVersion with its ordered ReportingTables.
type ReportingSystemTreeNode struct {
	Version *ReportingSystemVersion `json:"version"`
	Tables  []*ReportingTable       `json:"tables"`
}

// ReportingTableWithItems bundles a ReportingTable with its parent version and ordered ReportingItems.
type ReportingTableWithItems struct {
	Version *ReportingSystemVersion `json:"version,omitempty"`
	Table   *ReportingTable         `json:"table"`
	Items   []*ReportingItem        `json:"items"`
}

// BankBasisMatrix represents a whole-versioned BankBasis together with its ordered
// BasisSegments and all ItemMappings belonging to those segments.
type BankBasisMatrix struct {
	BankBasis *BankBasis      `json:"bank_basis"`
	Segments  []*BasisSegment `json:"segments"`
	Mappings  []*ItemMapping  `json:"mappings"`
}

// BankBasisTableStatus summarizes a bank Space's latest published version and
// whether an active draft exists for a given ReportingTable.
type BankBasisTableStatus struct {
	ReportingTableID string     `json:"reporting_table_id"`
	LatestPublished  *BankBasis `json:"latest_published,omitempty"`
	HasDraft         bool       `json:"has_draft"`
	DraftID          string     `json:"draft_id,omitempty"`
	DraftVersionNo   int        `json:"draft_version_no,omitempty"`
	PublishedCount   int        `json:"published_count"`
}

// DocumentBasisSummary aggregates the Standard Basis artifacts generated from one
// ingested regulation Document (Q46 badge: version / table count / item count).
type DocumentBasisSummary struct {
	KnowledgeID         string              `json:"knowledge_id"`
	SystemVersionID     string              `json:"system_version_id,omitempty"`
	SystemCode          ReportingSystemCode `json:"system_code,omitempty"`
	VersionLabel        string              `json:"version_label,omitempty"`
	PendingVerification bool                `json:"pending_verification,omitempty"`
	TableCount          int                 `json:"table_count"`
	ItemCount           int                 `json:"item_count"`
}

// ReportingItemSearchHit represents one ranked candidate returned by SearchItems.
type ReportingItemSearchHit struct {
	SystemCode          ReportingSystemCode `json:"system_code"`
	SystemVersionID     string              `json:"system_version_id"`
	VersionLabel        string              `json:"version_label"`
	TableID             string              `json:"table_id"`
	TableCode           string              `json:"table_code,omitempty"`
	TableName           string              `json:"table_name"`
	ItemID              string              `json:"item_id"`
	ItemCode            string              `json:"item_code,omitempty"`
	ItemName            string              `json:"item_name"`
	KnowledgeBaseID     string              `json:"knowledge_base_id"`
	MatchedSegmentNames []string            `json:"matched_segment_names,omitempty"`
}

// BasisSegmentSearchHit represents one ranked candidate returned by SearchSegments.
type BasisSegmentSearchHit struct {
	SegmentID        string          `json:"segment_id"`
	SegmentName      string          `json:"segment_name"`
	BankBasisID      string          `json:"bank_basis_id"`
	BankBasisVersion int             `json:"bank_basis_version"`
	BankBasisStatus  BankBasisStatus `json:"bank_basis_status"`
	ReportingTableID string          `json:"reporting_table_id"`
	TableCode        string          `json:"table_code,omitempty"`
	TableName        string          `json:"table_name,omitempty"`
	KnowledgeBaseID  string          `json:"knowledge_base_id"`
}
