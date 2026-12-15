package types

import (
	"github.com/Tencent/WeKnora/internal/anonymize"
	"github.com/Tencent/WeKnora/internal/basisimport"
)

// CreateBasisUploadImportRequest carries form metadata for creating a BasisImportJob
// from a direct spreadsheet upload (.xlsx / .xls).
type CreateBasisUploadImportRequest struct {
	Target       BasisImportTarget   `json:"target"                  form:"target"`
	SystemCode   ReportingSystemCode `json:"system_code,omitempty"   form:"system_code"`
	VersionLabel string              `json:"version_label,omitempty" form:"version_label"`
}

// CreateBasisKnowledgeImportRequest creates a BasisImportJob from an already-ingested
// Document in the Space (e.g. east5-数据结构.xlsx or 一表通-field2.2.xlsx).
type CreateBasisKnowledgeImportRequest struct {
	KnowledgeID  string              `json:"knowledge_id"            binding:"required"`
	Target       BasisImportTarget   `json:"target"`
	SystemCode   ReportingSystemCode `json:"system_code,omitempty"`
	VersionLabel string              `json:"version_label,omitempty"`
}

// UpdateBasisImportPlanRequest lets a Member adjust the AI-generated ExtractionPlan
// and/or add custom de-identification replacement terms during preview review.
type UpdateBasisImportPlanRequest struct {
	Plan        *basisimport.ExtractionPlan `json:"plan,omitempty"`
	CustomTerms []string                    `json:"custom_terms,omitempty"`
}

// ApplyBasisImportRequest confirms a reviewed BasisImportJob to persist into
// Standard Basis or a draft Bank Basis, optionally saving/updating a Format Profile.
type ApplyBasisImportRequest struct {
	SaveProfileName string              `json:"save_profile_name,omitempty"`
	EffectiveFrom   string              `json:"effective_from,omitempty"`
	ChangeNote      string              `json:"change_note,omitempty"`
	SystemCode      ReportingSystemCode `json:"system_code,omitempty"`
	VersionLabel    string              `json:"version_label,omitempty"`
}

// BasisImportApplyResult summarizes the records written when a BasisImportJob is applied.
type BasisImportApplyResult struct {
	Target              BasisImportTarget `json:"target"`
	SystemVersionID     string            `json:"system_version_id,omitempty"`
	TablesCount         int               `json:"tables_count"`
	ItemsCount          int               `json:"items_count"`
	SegmentsCount       int               `json:"segments_count"`
	MappingsCount       int               `json:"mappings_count"`
	BankBasisIDs        []string          `json:"bank_basis_ids,omitempty"`
	ProfileID           string            `json:"profile_id,omitempty"`
	PendingVerification bool              `json:"pending_verification,omitempty"`
}

// BasisImportPreview is persisted in BasisImportJob.Preview for human review before Apply.
type BasisImportPreview struct {
	Summary            basisimport.ImportSummary      `json:"summary"`
	Tables             []basisimport.ExtractedTable   `json:"tables"`
	UnmatchedColumns   []basisimport.UnmatchedColumn  `json:"unmatched_columns,omitempty"`
	Warnings           []string                       `json:"warnings,omitempty"`
	StandardDiffs      []basisimport.StandardItemDiff `json:"standard_diffs,omitempty"`
	DeidentifyHits     []anonymize.DeidentifyHit      `json:"deidentify_hits,omitempty"`
	DroppedColumns     []anonymize.DroppedColumn      `json:"dropped_columns,omitempty"`
	Fingerprint        string                         `json:"fingerprint,omitempty"`
	MatchedProfileID   string                         `json:"matched_profile_id,omitempty"`
	MatchedProfileName string                         `json:"matched_profile_name,omitempty"`
	CustomTerms        []string                       `json:"custom_terms,omitempty"`
	SystemCode         ReportingSystemCode            `json:"system_code,omitempty"`
	VersionLabel       string                         `json:"version_label,omitempty"`
	FileName           string                         `json:"file_name,omitempty"`
}
