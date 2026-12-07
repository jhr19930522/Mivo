package types

import (
	"database/sql/driver"
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// SystemSettingKeyTeacherModel is the platform-wide System Setting key holding
// the Teacher Model ID configured by a System Admin (GLOSSARY.md).
const SystemSettingKeyTeacherModel = "regulation.teacher_model_id"

// IsValidRegulationClauseEnrichStatus reports whether status is a valid
// RegulationClause.EnrichStatus value.
func IsValidRegulationClauseEnrichStatus(status string) bool {
	switch status {
	case RegulationClauseEnrichNone,
		RegulationClauseEnrichPending,
		RegulationClauseEnrichCompleted,
		RegulationClauseEnrichFailed:
		return true
	default:
		return false
	}
}

// ClauseRelationType classifies a directed Clause Relation (GLOSSARY.md).
type ClauseRelationType string

const (
	ClauseRelationReferences  ClauseRelationType = "references"
	ClauseRelationAmends      ClauseRelationType = "amends"
	ClauseRelationRepeals     ClauseRelationType = "repeals"
	ClauseRelationSupplements ClauseRelationType = "supplements"
	ClauseRelationExceptionTo ClauseRelationType = "exception_to"
)

// IsValid reports whether t is a canonical ClauseRelationType.
func (t ClauseRelationType) IsValid() bool {
	switch t {
	case ClauseRelationReferences,
		ClauseRelationAmends,
		ClauseRelationRepeals,
		ClauseRelationSupplements,
		ClauseRelationExceptionTo:
		return true
	default:
		return false
	}
}

// ClauseRelationExtractor identifies how a Clause Relation was extracted.
type ClauseRelationExtractor string

const (
	ClauseRelationExtractorRegex  ClauseRelationExtractor = "regex"
	ClauseRelationExtractorLLM    ClauseRelationExtractor = "llm"
	ClauseRelationExtractorManual ClauseRelationExtractor = "manual"
)

// IsValid reports whether e is a canonical ClauseRelationExtractor.
func (e ClauseRelationExtractor) IsValid() bool {
	switch e {
	case ClauseRelationExtractorRegex,
		ClauseRelationExtractorLLM,
		ClauseRelationExtractorManual:
		return true
	default:
		return false
	}
}

// ClauseRelationState indicates whether a Clause Relation participates in graph expansion.
type ClauseRelationState string

const (
	ClauseRelationStateActive   ClauseRelationState = "active"
	ClauseRelationStateRejected ClauseRelationState = "rejected"
)

// IsValid reports whether s is a canonical ClauseRelationState.
func (s ClauseRelationState) IsValid() bool {
	return s == ClauseRelationStateActive || s == ClauseRelationStateRejected
}

// TrainingSampleOrigin records whether a training sample was synthesized by the
// Teacher Model or derived from a Member Citation Correction.
type TrainingSampleOrigin string

const (
	TrainingSampleOriginSynthetic  TrainingSampleOrigin = "synthetic"
	TrainingSampleOriginCorrection TrainingSampleOrigin = "correction"
)

// IsValid reports whether o is a canonical TrainingSampleOrigin.
func (o TrainingSampleOrigin) IsValid() bool {
	return o == TrainingSampleOriginSynthetic || o == TrainingSampleOriginCorrection
}

// TrainingSampleState indicates whether a training sample is included in exports.
type TrainingSampleState string

const (
	TrainingSampleStateActive   TrainingSampleState = "active"
	TrainingSampleStateRejected TrainingSampleState = "rejected"
)

// IsValid reports whether s is a canonical TrainingSampleState.
func (s TrainingSampleState) IsValid() bool {
	return s == TrainingSampleStateActive || s == TrainingSampleStateRejected
}

// GoldenItemOrigin records whether a Golden Dataset item was curated manually
// or promoted from a Citation Correction.
type GoldenItemOrigin string

const (
	GoldenItemOriginManual     GoldenItemOrigin = "manual"
	GoldenItemOriginCorrection GoldenItemOrigin = "correction"
)

// IsValid reports whether o is a canonical GoldenItemOrigin.
func (o GoldenItemOrigin) IsValid() bool {
	return o == GoldenItemOriginManual || o == GoldenItemOriginCorrection
}

// ModelRole identifies the serving role of a fine-tuned retrieval model (ADR-0007).
type ModelRole string

const (
	ModelRoleReranker ModelRole = "reranker"
)

// IsValid reports whether r is a canonical ModelRole.
func (r ModelRole) IsValid() bool {
	return r == ModelRoleReranker
}

// ModelVersionState represents the lifecycle state of a fine-tuned model version (ADR-0008).
type ModelVersionState string

const (
	ModelVersionStateUploaded   ModelVersionState = "uploaded"
	ModelVersionStateEvaluating ModelVersionState = "evaluating"
	ModelVersionStateRejected   ModelVersionState = "rejected"
	ModelVersionStateActive     ModelVersionState = "active"
	ModelVersionStateRetired    ModelVersionState = "retired"
)

// IsValid reports whether s is a canonical ModelVersionState.
func (s ModelVersionState) IsValid() bool {
	switch s {
	case ModelVersionStateUploaded,
		ModelVersionStateEvaluating,
		ModelVersionStateRejected,
		ModelVersionStateActive,
		ModelVersionStateRetired:
		return true
	default:
		return false
	}
}

// TrainingNegative is a hard-negative Clause entry attached to a TrainingSample.
type TrainingNegative struct {
	KnowledgeID string `json:"knowledge_id"`
	ClauseKey   string `json:"clause_key"`
	Text        string `json:"text"`
	Origin      string `json:"origin,omitempty"`
}

// TrainingNegativeList stores a slice of TrainingNegative as a non-null JSON array
// ("[]") across PostgreSQL JSONB and SQLite TEXT columns.
type TrainingNegativeList []TrainingNegative

// Value implements driver.Valuer, returning a JSON array string (never NULL or "null").
func (l TrainingNegativeList) Value() (driver.Value, error) {
	if len(l) == 0 {
		return "[]", nil
	}
	b, err := json.Marshal([]TrainingNegative(l))
	if err != nil {
		return nil, err
	}
	return string(b), nil
}

// Scan implements sql.Scanner for TrainingNegativeList.
func (l *TrainingNegativeList) Scan(value interface{}) error {
	if value == nil {
		*l = TrainingNegativeList{}
		return nil
	}
	b, err := toJSONBytes(value, "TrainingNegativeList")
	if err != nil {
		return err
	}
	if len(b) == 0 || string(b) == "null" {
		*l = TrainingNegativeList{}
		return nil
	}
	var out []TrainingNegative
	if err := json.Unmarshal(b, &out); err != nil {
		return err
	}
	if out == nil {
		out = []TrainingNegative{}
	}
	*l = TrainingNegativeList(out)
	return nil
}

// MarshalJSON guarantees a JSON array ("[]") rather than JSON null when nil.
func (l TrainingNegativeList) MarshalJSON() ([]byte, error) {
	if l == nil {
		return []byte("[]"), nil
	}
	return json.Marshal([]TrainingNegative(l))
}

// ClauseRef uniquely addresses a structural Clause within a regulation Document.
type ClauseRef struct {
	KnowledgeID string `json:"knowledge_id"`
	ClauseKey   string `json:"clause_key"`
	Title       string `json:"title,omitempty"`
}

// ClauseRefList stores a slice of ClauseRef as a non-null JSON array ("[]")
// across PostgreSQL JSONB and SQLite TEXT columns.
type ClauseRefList []ClauseRef

// Value implements driver.Valuer, returning a JSON array string (never NULL or "null").
func (l ClauseRefList) Value() (driver.Value, error) {
	if len(l) == 0 {
		return "[]", nil
	}
	b, err := json.Marshal([]ClauseRef(l))
	if err != nil {
		return nil, err
	}
	return string(b), nil
}

// Scan implements sql.Scanner for ClauseRefList.
func (l *ClauseRefList) Scan(value interface{}) error {
	if value == nil {
		*l = ClauseRefList{}
		return nil
	}
	b, err := toJSONBytes(value, "ClauseRefList")
	if err != nil {
		return err
	}
	if len(b) == 0 || string(b) == "null" {
		*l = ClauseRefList{}
		return nil
	}
	var out []ClauseRef
	if err := json.Unmarshal(b, &out); err != nil {
		return err
	}
	if out == nil {
		out = []ClauseRef{}
	}
	*l = ClauseRefList(out)
	return nil
}

// MarshalJSON guarantees a JSON array ("[]") rather than JSON null when nil.
func (l ClauseRefList) MarshalJSON() ([]byte, error) {
	if l == nil {
		return []byte("[]"), nil
	}
	return json.Marshal([]ClauseRef(l))
}

// JSONObjectMap stores an arbitrary JSON object as a non-null JSON string ("{}")
// across PostgreSQL JSONB and SQLite TEXT columns.
type JSONObjectMap map[string]any

// Value implements driver.Valuer, returning a JSON object string (never NULL or "null").
func (m JSONObjectMap) Value() (driver.Value, error) {
	if len(m) == 0 {
		return "{}", nil
	}
	b, err := json.Marshal(map[string]any(m))
	if err != nil {
		return nil, err
	}
	return string(b), nil
}

// Scan implements sql.Scanner for JSONObjectMap.
func (m *JSONObjectMap) Scan(value interface{}) error {
	if value == nil {
		*m = JSONObjectMap{}
		return nil
	}
	b, err := toJSONBytes(value, "JSONObjectMap")
	if err != nil {
		return err
	}
	if len(b) == 0 || string(b) == "null" {
		*m = JSONObjectMap{}
		return nil
	}
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		return err
	}
	if out == nil {
		out = map[string]any{}
	}
	*m = JSONObjectMap(out)
	return nil
}

// MarshalJSON guarantees a JSON object ("{}") rather than JSON null when nil.
func (m JSONObjectMap) MarshalJSON() ([]byte, error) {
	if m == nil {
		return []byte("{}"), nil
	}
	return json.Marshal(map[string]any(m))
}

// ModelEvalItemResult records the active vs. candidate comparison for one GoldenItem.
type ModelEvalItemResult struct {
	GoldenItemID  string `json:"golden_item_id"`
	Query         string `json:"query"`
	IsTrap        bool   `json:"is_trap"`
	ActiveRank    int    `json:"active_rank"`
	CandidateRank int    `json:"candidate_rank"`
	ActiveHit5    bool   `json:"active_hit5"`
	CandidateHit5 bool   `json:"candidate_hit5"`
	Regressed     bool   `json:"regressed"`
	Notes         string `json:"notes,omitempty"`
}

// ModelEvalReport summarizes local Golden Dataset gatekeeper evaluation comparing
// the active reranker version against a candidate version (ADR-0007, ADR-0008).
type ModelEvalReport struct {
	ActiveVersion    string                `json:"active_version"`
	CandidateVersion string                `json:"candidate_version"`
	ActiveMRR10      float64               `json:"active_mrr10"`
	CandidateMRR10   float64               `json:"candidate_mrr10"`
	ActiveRecall5    float64               `json:"active_recall5"`
	CandidateRecall5 float64               `json:"candidate_recall5"`
	TotalItems       int                   `json:"total_items"`
	TrapTotal        int                   `json:"trap_total"`
	TrapRegressions  int                   `json:"trap_regressions"`
	GatePassed       bool                  `json:"gate_passed"`
	FailureReasons   []string              `json:"failure_reasons"`
	ItemResults      []ModelEvalItemResult `json:"item_results,omitempty"`
	EvaluatedAt      time.Time             `json:"evaluated_at"`
}

// ModelEvalReportJSON is the PostgreSQL JSONB / SQLite TEXT scan/value alias for ModelEvalReport.
type ModelEvalReportJSON = ModelEvalReport

// MarshalJSON guarantees FailureReasons is emitted as a JSON array ("[]") rather than null.
func (r ModelEvalReport) MarshalJSON() ([]byte, error) {
	type alias ModelEvalReport
	out := alias(r)
	if out.FailureReasons == nil {
		out.FailureReasons = []string{}
	}
	return json.Marshal(out)
}

// Value implements driver.Valuer, serializing ModelEvalReport as JSON text.
func (r ModelEvalReport) Value() (driver.Value, error) {
	b, err := json.Marshal(r)
	if err != nil {
		return nil, err
	}
	return string(b), nil
}

// Scan implements sql.Scanner for ModelEvalReport.
func (r *ModelEvalReport) Scan(value interface{}) error {
	if value == nil {
		*r = ModelEvalReport{FailureReasons: []string{}}
		return nil
	}
	b, err := toJSONBytes(value, "ModelEvalReport")
	if err != nil {
		return err
	}
	if len(b) == 0 || string(b) == "null" {
		*r = ModelEvalReport{FailureReasons: []string{}}
		return nil
	}
	type alias ModelEvalReport
	var decoded alias
	if err := json.Unmarshal(b, &decoded); err != nil {
		return err
	}
	if decoded.FailureReasons == nil {
		decoded.FailureReasons = []string{}
	}
	*r = ModelEvalReport(decoded)
	return nil
}

// RegulationTablePayload is the structured JSON representation stored in a
// ChunkTypeRegulationTable chunk for raw regulation attachment tables.
type RegulationTablePayload struct {
	Caption  string     `json:"caption,omitempty"`
	Headers  []string   `json:"headers"`
	Rows     [][]string `json:"rows"`
	Markdown string     `json:"markdown,omitempty"`
}

// MarshalJSON guarantees Headers and Rows are emitted as JSON arrays ("[]") rather than null.
func (p RegulationTablePayload) MarshalJSON() ([]byte, error) {
	type alias RegulationTablePayload
	out := alias(p)
	if out.Headers == nil {
		out.Headers = []string{}
	}
	if out.Rows == nil {
		out.Rows = [][]string{}
	}
	return json.Marshal(out)
}

// Value implements driver.Valuer, serializing RegulationTablePayload as JSON text.
func (p RegulationTablePayload) Value() (driver.Value, error) {
	b, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	return string(b), nil
}

// Scan implements sql.Scanner for RegulationTablePayload.
func (p *RegulationTablePayload) Scan(value interface{}) error {
	if value == nil {
		*p = RegulationTablePayload{Headers: []string{}, Rows: [][]string{}}
		return nil
	}
	b, err := toJSONBytes(value, "RegulationTablePayload")
	if err != nil {
		return err
	}
	if len(b) == 0 || string(b) == "null" {
		*p = RegulationTablePayload{Headers: []string{}, Rows: [][]string{}}
		return nil
	}
	type alias RegulationTablePayload
	var decoded alias
	if err := json.Unmarshal(b, &decoded); err != nil {
		return err
	}
	if decoded.Headers == nil {
		decoded.Headers = []string{}
	}
	if decoded.Rows == nil {
		decoded.Rows = [][]string{}
	}
	*p = RegulationTablePayload(decoded)
	return nil
}

// Encode serializes RegulationTablePayload into a JSON string suitable for chunk storage.
func (p RegulationTablePayload) Encode() (string, error) {
	b, err := json.Marshal(p)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// DecodeRegulationTablePayload parses a JSON-encoded RegulationTablePayload string.
func DecodeRegulationTablePayload(raw string) (*RegulationTablePayload, error) {
	var payload RegulationTablePayload
	if err := payload.Scan(raw); err != nil {
		return nil, err
	}
	return &payload, nil
}

// ClauseRelation records a directed link from one Clause to another Clause or
// to an external regulation (GLOSSARY.md).
type ClauseRelation struct {
	ID             string                  `json:"id"                         gorm:"column:id;type:varchar(36);primaryKey"`
	TenantID       uint64                  `json:"tenant_id"                  gorm:"column:tenant_id;not null"`
	SrcKnowledgeID string                  `json:"src_knowledge_id"           gorm:"column:src_knowledge_id;type:varchar(36);not null"`
	SrcClauseKey   string                  `json:"src_clause_key"             gorm:"column:src_clause_key;type:varchar(128);not null"`
	DstKnowledgeID *string                 `json:"dst_knowledge_id,omitempty" gorm:"column:dst_knowledge_id;type:varchar(36)"`
	DstClauseKey   *string                 `json:"dst_clause_key,omitempty"   gorm:"column:dst_clause_key;type:varchar(128)"`
	DstExternalRef *string                 `json:"dst_external_ref,omitempty" gorm:"column:dst_external_ref;type:text"`
	RelationType   ClauseRelationType      `json:"relation_type"              gorm:"column:relation_type;type:varchar(16);not null"`
	Extractor      ClauseRelationExtractor `json:"extractor"                  gorm:"column:extractor;type:varchar(8);not null"`
	Confidence     *float32                `json:"confidence,omitempty"       gorm:"column:confidence;type:real"`
	Evidence       string                  `json:"evidence,omitempty"         gorm:"column:evidence;type:text"`
	State          ClauseRelationState     `json:"state"                      gorm:"column:state;type:varchar(12);not null;default:'active'"`
	CreatedAt      time.Time               `json:"created_at"                 gorm:"column:created_at;not null"`
}

// TableName returns the canonical database table name for ClauseRelation.
func (ClauseRelation) TableName() string { return "clause_relations" }

// BeforeCreate assigns defaults for new ClauseRelation rows.
func (r *ClauseRelation) BeforeCreate(_ *gorm.DB) error {
	if r.ID == "" {
		r.ID = uuid.NewString()
	}
	if r.State == "" {
		r.State = ClauseRelationStateActive
	}
	return nil
}

// CitationCorrection records a Member's judgment marking an answer citation as
// wrongly retrieved and optionally binding the correct Clause (GLOSSARY.md).
type CitationCorrection struct {
	ID                 string    `json:"id"                             gorm:"column:id;type:varchar(36);primaryKey"`
	TenantID           uint64    `json:"tenant_id"                      gorm:"column:tenant_id;not null"`
	SessionID          *string   `json:"session_id,omitempty"           gorm:"column:session_id;type:varchar(36)"`
	MessageID          *string   `json:"message_id,omitempty"           gorm:"column:message_id;type:varchar(36)"`
	Query              string    `json:"query"                          gorm:"column:query;type:text;not null"`
	WrongKnowledgeID   *string   `json:"wrong_knowledge_id,omitempty"   gorm:"column:wrong_knowledge_id;type:varchar(36)"`
	WrongClauseKey     *string   `json:"wrong_clause_key,omitempty"     gorm:"column:wrong_clause_key;type:varchar(128)"`
	CorrectKnowledgeID *string   `json:"correct_knowledge_id,omitempty" gorm:"column:correct_knowledge_id;type:varchar(36)"`
	CorrectClauseKey   *string   `json:"correct_clause_key,omitempty"   gorm:"column:correct_clause_key;type:varchar(128)"`
	IsTrapCandidate    bool      `json:"is_trap_candidate"              gorm:"column:is_trap_candidate;not null;default:false"`
	CorrectedBy        string    `json:"corrected_by"                   gorm:"column:corrected_by;type:varchar(36);not null"`
	CreatedAt          time.Time `json:"created_at"                     gorm:"column:created_at;not null"`
}

// TableName returns the canonical database table name for CitationCorrection.
func (CitationCorrection) TableName() string { return "citation_corrections" }

// BeforeCreate assigns defaults for new CitationCorrection rows.
func (c *CitationCorrection) BeforeCreate(_ *gorm.DB) error {
	if c.ID == "" {
		c.ID = uuid.NewString()
	}
	return nil
}

// TrainingSample holds a query, positive Clause text, and mined hard negatives
// used to fine-tune the shared reranker (ADR-0007).
type TrainingSample struct {
	ID                  string               `json:"id"                         gorm:"column:id;type:varchar(36);primaryKey"`
	TenantID            uint64               `json:"tenant_id"                  gorm:"column:tenant_id;not null"`
	Query               string               `json:"query"                      gorm:"column:query;type:text;not null"`
	PositiveKnowledgeID string               `json:"positive_knowledge_id"      gorm:"column:positive_knowledge_id;type:varchar(36);not null"`
	PositiveClauseKey   string               `json:"positive_clause_key"        gorm:"column:positive_clause_key;type:varchar(128);not null"`
	PositiveText        string               `json:"positive_text"              gorm:"column:positive_text;type:text;not null"`
	Negatives           TrainingNegativeList `json:"negatives"                  gorm:"column:negatives;type:jsonb;not null;default:'[]'"`
	Origin              TrainingSampleOrigin `json:"origin"                     gorm:"column:origin;type:varchar(12);not null"`
	CorrectionID        *string              `json:"correction_id,omitempty"    gorm:"column:correction_id;type:varchar(36)"`
	TeacherModelID      *string              `json:"teacher_model_id,omitempty" gorm:"column:teacher_model_id;type:varchar(64)"`
	State               TrainingSampleState  `json:"state"                      gorm:"column:state;type:varchar(12);not null;default:'active'"`
	RejectedBy          *string              `json:"rejected_by,omitempty"      gorm:"column:rejected_by;type:varchar(36)"`
	LastExportID        *string              `json:"last_export_id,omitempty"   gorm:"column:last_export_id;type:varchar(36)"`
	CreatedAt           time.Time            `json:"created_at"                 gorm:"column:created_at;not null"`
}

// TableName returns the canonical database table name for TrainingSample.
func (TrainingSample) TableName() string { return "training_samples" }

// BeforeCreate assigns defaults for new TrainingSample rows.
func (s *TrainingSample) BeforeCreate(_ *gorm.DB) error {
	if s.ID == "" {
		s.ID = uuid.NewString()
	}
	if s.State == "" {
		s.State = TrainingSampleStateActive
	}
	if s.Negatives == nil {
		s.Negatives = TrainingNegativeList{}
	}
	return nil
}

// GoldenItem is a System Admin-curated local evaluation query with expected
// Clauses and optional confusable distractors (GLOSSARY.md). Never exported.
type GoldenItem struct {
	ID          string           `json:"id"                   gorm:"column:id;type:varchar(36);primaryKey"`
	TenantID    uint64           `json:"tenant_id"            gorm:"column:tenant_id;not null"`
	Query       string           `json:"query"                gorm:"column:query;type:text;not null"`
	Expected    ClauseRefList    `json:"expected"             gorm:"column:expected;type:jsonb;not null;default:'[]'"`
	Distractors ClauseRefList    `json:"distractors"          gorm:"column:distractors;type:jsonb;not null;default:'[]'"`
	IsTrap      bool             `json:"is_trap"              gorm:"column:is_trap;not null;default:false"`
	Origin      GoldenItemOrigin `json:"origin"               gorm:"column:origin;type:varchar(12);not null"`
	CreatedBy   string           `json:"created_by"           gorm:"column:created_by;type:varchar(36);not null"`
	CreatedAt   time.Time        `json:"created_at"           gorm:"column:created_at;not null"`
	DeletedAt   gorm.DeletedAt   `json:"deleted_at,omitempty" gorm:"column:deleted_at;index"`
}

// TableName returns the canonical database table name for GoldenItem.
func (GoldenItem) TableName() string { return "golden_items" }

// BeforeCreate assigns defaults for new GoldenItem rows.
func (g *GoldenItem) BeforeCreate(_ *gorm.DB) error {
	if g.ID == "" {
		g.ID = uuid.NewString()
	}
	if g.Origin == "" {
		g.Origin = GoldenItemOriginManual
	}
	if g.Expected == nil {
		g.Expected = ClauseRefList{}
	}
	if g.Distractors == nil {
		g.Distractors = ClauseRefList{}
	}
	return nil
}

// TrainingExport records an exported training bundle archive stored for cloud GPU training.
type TrainingExport struct {
	ID          string        `json:"id"           gorm:"column:id;type:varchar(36);primaryKey"`
	CreatedBy   string        `json:"created_by"   gorm:"column:created_by;type:varchar(36);not null"`
	SampleCount int           `json:"sample_count" gorm:"column:sample_count;not null"`
	Manifest    JSONObjectMap `json:"manifest"     gorm:"column:manifest;type:jsonb;not null;default:'{}'"`
	ObjectPath  string        `json:"object_path"  gorm:"column:object_path;type:text;not null"`
	CreatedAt   time.Time     `json:"created_at"   gorm:"column:created_at;not null"`
}

// TableName returns the canonical database table name for TrainingExport.
func (TrainingExport) TableName() string { return "training_exports" }

// BeforeCreate assigns defaults for new TrainingExport rows.
func (e *TrainingExport) BeforeCreate(_ *gorm.DB) error {
	if e.ID == "" {
		e.ID = uuid.NewString()
	}
	if e.Manifest == nil {
		e.Manifest = JSONObjectMap{}
	}
	return nil
}

// ModelVersion tracks an uploaded, evaluated, active, or retired fine-tuned
// retrieval model artifact (ADR-0007, ADR-0008).
type ModelVersion struct {
	ID          string               `json:"id"                     gorm:"column:id;type:varchar(36);primaryKey"`
	ModelRole   ModelRole            `json:"model_role"             gorm:"column:model_role;type:varchar(16);not null"`
	Version     string               `json:"version"                gorm:"column:version;type:varchar(64);uniqueIndex;not null"`
	SHA256      string               `json:"sha256"                 gorm:"column:sha256;type:varchar(64);not null"`
	ExportID    *string              `json:"export_id,omitempty"    gorm:"column:export_id;type:varchar(36)"`
	State       ModelVersionState    `json:"state"                  gorm:"column:state;type:varchar(12);not null"`
	EvalReport  *ModelEvalReportJSON `json:"eval_report,omitempty"  gorm:"column:eval_report;type:jsonb"`
	ActivatedAt *time.Time           `json:"activated_at,omitempty" gorm:"column:activated_at"`
	CreatedBy   string               `json:"created_by"             gorm:"column:created_by;type:varchar(36);not null"`
	CreatedAt   time.Time            `json:"created_at"             gorm:"column:created_at;not null"`
}

// TableName returns the canonical database table name for ModelVersion.
func (ModelVersion) TableName() string { return "model_versions" }

// BeforeCreate assigns defaults for new ModelVersion rows.
func (m *ModelVersion) BeforeCreate(_ *gorm.DB) error {
	if m.ID == "" {
		m.ID = uuid.NewString()
	}
	if m.ModelRole == "" {
		m.ModelRole = ModelRoleReranker
	}
	if m.State == "" {
		m.State = ModelVersionStateUploaded
	}
	return nil
}

// TrainingSampleFilter narrows ListTrainingSamples queries by origin, state,
// optional tenant scope, and pagination offsets.
type TrainingSampleFilter struct {
	TenantID uint64
	Origin   TrainingSampleOrigin
	State    TrainingSampleState
	Limit    int
	Offset   int
}

// TrainingSampleStats summarizes company-wide training corpus and Golden Dataset counts.
type TrainingSampleStats struct {
	TotalSamples      int64 `json:"total_samples"`
	ActiveSamples     int64 `json:"active_samples"`
	RejectedSamples   int64 `json:"rejected_samples"`
	SyntheticSamples  int64 `json:"synthetic_samples"`
	CorrectionSamples int64 `json:"correction_samples"`
	GoldenCount       int64 `json:"golden_count"`
	TrapCount         int64 `json:"trap_count"`
}
