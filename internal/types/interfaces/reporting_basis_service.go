package interfaces

import (
	"context"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
)

// ReportingBasisTreeTable represents one ReportingTable in a Space's basis tree,
// enriched with BankBasis lifecycle status and segment count when viewed from a bank Space.
type ReportingBasisTreeTable struct {
	Table           *types.ReportingTable       `json:"table"`
	BankBasisStatus *types.BankBasisTableStatus `json:"bank_basis_status,omitempty"`
	SegmentCount    int                         `json:"segment_count,omitempty"`
}

// ReportingBasisTreeNode groups one ReportingSystemVersion with its ordered tables.
type ReportingBasisTreeNode struct {
	Version *types.ReportingSystemVersion `json:"version"`
	Tables  []*ReportingBasisTreeTable    `json:"tables"`
}

// ReportingBasisTableMatrix represents the complete table matrix view:
// Standard Basis metadata & items (subject to Q-C redaction when caller lacks read
// permission on a separate Standard Basis Space), resolved BankBasis, ordered
// BasisSegments, ItemMappings, and cross-system ItemCorrespondences.
type ReportingBasisTableMatrix struct {
	Version          *types.ReportingSystemVersion        `json:"version,omitempty"`
	Table            *types.ReportingTable                `json:"table"`
	StandardReadable bool                                 `json:"standard_readable"`
	Items            []*types.ReportingItem               `json:"items"`
	BankBasis        *types.BankBasis                     `json:"bank_basis,omitempty"`
	BankBasisStatus  *types.BankBasisTableStatus          `json:"bank_basis_status,omitempty"`
	Segments         []*types.BasisSegment                `json:"segments"`
	Mappings         []*types.ItemMapping                 `json:"mappings"`
	Correspondences  []*types.ReportingItemCorrespondence `json:"correspondences"`
}

// ReportingBasisSearchResult combines ranked ReportingItem hits and BasisSegment hits.
type ReportingBasisSearchResult struct {
	Items    []*types.ReportingItemSearchHit `json:"items"`
	Segments []*types.BasisSegmentSearchHit  `json:"segments"`
}

// ReportingBasisService implements business logic for querying, authoring drafts,
// publishing versions, searching, and exporting anonymized Reporting Bases.
type ReportingBasisService interface {
	// GetTable fetches an active ReportingTable by ID (used by handlers to resolve
	// owning Standard Basis Space for Q-C access checks).
	GetTable(ctx context.Context, tableID string) (*types.ReportingTable, error)

	// GetTree returns the system-version -> reporting-table tree for kbID, enriched
	// with BankBasis status and segment counts when kbID holds Bank Bases.
	GetTree(ctx context.Context, tenantID uint64, kbID string) ([]*ReportingBasisTreeNode, error)

	// GetTableMatrix returns the ReportingTable, ReportingItems, resolved BankBasis
	// (by versionNo if set, else ResolveBankBasisAt for period, falling back to draft
	// when period is nil and no published version exists), ordered BasisSegments,
	// ItemMappings, and ItemCorrespondences.
	//
	// Q-C fail-closed: when the table belongs to a different Space (Standard Basis Space)
	// and canReadStandard is false, standard definition/filling_rule/code_values/formula/
	// collection_scope/regulator_notes/source_anchor and correspondences are redacted.
	GetTableMatrix(
		ctx context.Context,
		tenantID uint64,
		kbID, tableID string,
		period *time.Time,
		versionNo *int,
		canReadStandard bool,
	) (*ReportingBasisTableMatrix, error)

	// ListTableVersions returns all active BankBasis versions for (kbID, tableID)
	// ordered by version_no DESC.
	ListTableVersions(ctx context.Context, kbID, tableID string) ([]*types.BankBasis, error)

	// CreateDraft creates a new draft BankBasis for (kbID, tableID). When
	// sourceBankBasisID is empty and a published version exists, it copies from the
	// latest published version; otherwise it creates a blank draft.
	CreateDraft(
		ctx context.Context,
		tenantID uint64,
		kbID, tableID, sourceBankBasisID, userID string,
	) (*types.BankBasis, error)

	// UpsertSegment creates or updates a BasisSegment on a draft BankBasis belonging
	// to kbID. Returns ErrBasisNotDraft if the parent BankBasis is published.
	UpsertSegment(
		ctx context.Context,
		tenantID uint64,
		kbID, bankBasisID string,
		seg *types.BasisSegment,
	) (*types.BasisSegment, error)

	// DeleteSegment deletes a BasisSegment and its mappings from a draft BankBasis
	// belonging to kbID. Returns ErrBasisNotDraft if published.
	DeleteSegment(ctx context.Context, kbID, bankBasisID, segID string) error

	// UpsertMapping creates or updates an ItemMapping on a segment belonging to
	// draft bankBasisID in kbID. Returns ErrBasisNotDraft if published.
	UpsertMapping(
		ctx context.Context,
		tenantID uint64,
		kbID, bankBasisID string,
		mapping *types.ItemMapping,
	) (*types.ItemMapping, error)

	// PublishDraft atomically publishes draft bankBasisID in kbID with effectiveFrom
	// and changeNote, auto-closing an earlier open-ended published version and
	// rejecting overlapping periods with ErrBasisPeriodOverlap.
	PublishDraft(
		ctx context.Context,
		kbID, bankBasisID string,
		effectiveFrom time.Time,
		changeNote, userID string,
	) (*types.BankBasis, error)

	// ExportWideExcel renders the specified tables (or all tables in kbID when
	// tableIDs is empty) into an EAST/One-Table wide .xlsx workbook passed through
	// the tenant's Source Bank Denylist (ADR-0009), returning bytes and a safe filename.
	ExportWideExcel(
		ctx context.Context,
		tenantID uint64,
		kbID string,
		tableIDs []string,
		period *time.Time,
		canReadStandard bool,
	) ([]byte, string, error)

	// Search searches ReportingItems and BasisSegments scoped to kbID.
	Search(
		ctx context.Context,
		kbID string,
		systemCode types.ReportingSystemCode,
		q string,
		limit int,
	) (*ReportingBasisSearchResult, error)

	// GetDocumentSummaries returns Q46 document badge summaries for knowledgeIDs in kbID.
	GetDocumentSummaries(
		ctx context.Context,
		tenantID uint64,
		kbID string,
		knowledgeIDs []string,
	) (map[string]*types.DocumentBasisSummary, error)
}
