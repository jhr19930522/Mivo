package interfaces

import (
	"context"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
)

// ReportingBasisRepository persists Standard Basis (Reporting System versions,
// Reporting Tables, Reporting Items, Item Correspondences), whole-versioned
// Bank Bases (BankBasis, BasisSegment, ItemMapping), Format Profiles,
// Basis Import Jobs, and confidential Source Bank metadata.
type ReportingBasisRepository interface {
	// --- SystemTree / Standard Basis CRUD ---

	// ListSystemTree returns all active ReportingSystemVersions in kbIDs with
	// their ordered ReportingTables.
	ListSystemTree(ctx context.Context, kbIDs []string) ([]*types.ReportingSystemTreeNode, error)

	// GetSystemVersion fetches an active ReportingSystemVersion by ID.
	GetSystemVersion(ctx context.Context, id string) (*types.ReportingSystemVersion, error)

	// UpsertSystemVersion inserts or updates a ReportingSystemVersion keyed by
	// ID or natural key (tenant_id, knowledge_base_id, system_code, version_label).
	UpsertSystemVersion(ctx context.Context, v *types.ReportingSystemVersion) error

	// ListSystemVersions lists active ReportingSystemVersions in kbIDs,
	// optionally filtered by systemCode when non-empty.
	ListSystemVersions(ctx context.Context, kbIDs []string, systemCode types.ReportingSystemCode) ([]*types.ReportingSystemVersion, error)

	// GetTable fetches an active ReportingTable by ID.
	GetTable(ctx context.Context, tableID string) (*types.ReportingTable, error)

	// GetTableByNameOrCode resolves a ReportingTable by code or name (exact match
	// preferred over prefix/substring) within kbIDs (including tables referenced
	// by BankBases in kbIDs), optionally filtered by systemCode.
	GetTableByNameOrCode(ctx context.Context, kbIDs []string, systemCode types.ReportingSystemCode, nameOrCode string) (*types.ReportingTable, error)

	// GetTableWithItems fetches an active ReportingTable together with its parent
	// ReportingSystemVersion and ordered ReportingItems.
	GetTableWithItems(ctx context.Context, tableID string) (*types.ReportingTableWithItems, error)

	// UpsertTable inserts or updates a ReportingTable and refreshes its pinyin fields.
	UpsertTable(ctx context.Context, table *types.ReportingTable) error

	// UpsertItems inserts or updates ReportingItems for tableID inside a transaction
	// and refreshes their pinyin fields.
	UpsertItems(ctx context.Context, tableID string, items []*types.ReportingItem) error

	// ListCorrespondencesForItems returns all active cross-system Item Correspondences
	// where either from_item_id or to_item_id is in itemIDs.
	ListCorrespondencesForItems(ctx context.Context, itemIDs []string) ([]*types.ReportingItemCorrespondence, error)

	// UpsertCorrespondences inserts or updates cross-system Item Correspondences
	// inside a transaction.
	UpsertCorrespondences(ctx context.Context, corrs []*types.ReportingItemCorrespondence) error

	// GetDocumentBasisSummaries returns per-Document Standard Basis summaries
	// (Q46 badge: system version, table count, item count) matched by
	// reporting_system_versions.source_knowledge_ids and source_anchor.knowledge_id.
	GetDocumentBasisSummaries(ctx context.Context, tenantID uint64, kbID string, knowledgeIDs []string) (map[string]*types.DocumentBasisSummary, error)

	// --- BankBasis CRUD & Whole-Versioning (ADR-0011) ---

	// ListBankBasisVersions returns all active BankBasis versions (draft and published)
	// for (kbID, tableID) ordered by version_no DESC.
	ListBankBasisVersions(ctx context.Context, kbID, tableID string) ([]*types.BankBasis, error)

	// GetBankBasis fetches an active BankBasis by ID.
	GetBankBasis(ctx context.Context, id string) (*types.BankBasis, error)

	// ResolveBankBasisAt selects the published BankBasis for (kbID, tableID)
	// whose inclusive effective range covers period (effective_from <= period <= effective_to).
	// When period is nil, it selects the version effective today (UTC) or falls back
	// to the latest published version.
	ResolveBankBasisAt(ctx context.Context, kbID, tableID string, period *time.Time) (*types.BankBasis, error)

	// GetBankBasisMatrix returns a BankBasis with its ordered BasisSegments and all
	// active ItemMappings belonging to those segments.
	GetBankBasisMatrix(ctx context.Context, bankBasisID string) (*types.BankBasisMatrix, error)

	// CreateDraftFrom creates a new draft BankBasis for (kbID, tableID) enforcing
	// at most one active draft per (kb, table). When sourceBankBasisID is non-empty,
	// all active segments and mappings are deep-copied inside a transaction; when
	// empty, a blank draft (starting at next version_no) is created.
	CreateDraftFrom(ctx context.Context, tenantID uint64, kbID, tableID, sourceBankBasisID, createdBy string) (*types.BankBasis, error)

	// UpsertSegment inserts or updates a BasisSegment on a draft BankBasis.
	// Returns ErrBasisNotDraft if the parent BankBasis is already published.
	UpsertSegment(ctx context.Context, seg *types.BasisSegment) error

	// DeleteSegment soft-deletes a BasisSegment and its ItemMappings on a draft BankBasis.
	// Returns ErrBasisNotDraft if the parent BankBasis is already published.
	DeleteSegment(ctx context.Context, bankBasisID, segID string) error

	// UpsertMapping inserts or updates an ItemMapping keyed by (segment_id, reporting_item_id)
	// on a draft BankBasis. Returns ErrBasisNotDraft if the parent BankBasis is published.
	UpsertMapping(ctx context.Context, m *types.ItemMapping) error

	// ReplaceDraftSegmentsAndMappings atomically replaces all BasisSegments and ItemMappings
	// on a draft BankBasis using batched inserts inside a single transaction.
	// Returns ErrBasisNotDraft if the parent BankBasis is published.
	ReplaceDraftSegmentsAndMappings(ctx context.Context, bankBasisID string, segments []*types.BasisSegment, mappings []*types.ItemMapping) error

	// Publish atomically publishes a draft BankBasis: auto-closes any open-ended
	// earlier published version to effectiveFrom - 1 day, validates that effective
	// ranges across all published versions for (kb, table) do not overlap
	// (returning ErrBasisPeriodOverlap otherwise), and stamps published_by & published_at.
	Publish(ctx context.Context, bankBasisID string, effectiveFrom time.Time, changeNote, publishedBy string) (*types.BankBasis, error)

	// ListBankBasisStatusesByKB summarizes, per reporting_table_id in kbID, the
	// latest published BankBasis and whether an active draft exists.
	ListBankBasisStatusesByKB(ctx context.Context, kbID string) (map[string]*types.BankBasisTableStatus, error)

	// --- Search ---

	// SearchItems searches ReportingItems across kbIDs (and tables referenced by
	// BankBases in kbIDs) using tokenized LIKE matching across Chinese name, code,
	// full pinyin, pinyin initials, table name/code, and bank BasisSegment names,
	// returning ranked hits with any matched segment names populated.
	SearchItems(ctx context.Context, kbIDs []string, systemCode types.ReportingSystemCode, q string, limit int) ([]*types.ReportingItemSearchHit, error)

	// SearchSegments searches BasisSegments across bank KBs in kbIDs.
	SearchSegments(ctx context.Context, kbIDs []string, q string, limit int) ([]*types.BasisSegmentSearchHit, error)

	// --- FormatProfile & ImportJob CRUD (ADR-0010) ---

	// FindFormatProfilesByFingerprint returns active FormatProfiles matching
	// (tenantID, fp) ordered by use_count DESC, updated_at DESC.
	FindFormatProfilesByFingerprint(ctx context.Context, tenantID uint64, fp string) ([]*types.BasisFormatProfile, error)

	// UpsertFormatProfile inserts or updates a BasisFormatProfile.
	UpsertFormatProfile(ctx context.Context, profile *types.BasisFormatProfile) error

	// IncrementProfileUseCount increments use_count by 1 for an active profile.
	IncrementProfileUseCount(ctx context.Context, id string) error

	// CreateImportJob inserts a new BasisImportJob.
	CreateImportJob(ctx context.Context, job *types.BasisImportJob) error

	// GetImportJob fetches an active BasisImportJob by ID.
	GetImportJob(ctx context.Context, id string) (*types.BasisImportJob, error)

	// UpdateImportJob updates mutable job fields (status, plan, preview,
	// deidentify_hits, profile_id, error, file_path, knowledge_id).
	UpdateImportJob(ctx context.Context, job *types.BasisImportJob) error

	// ListImportJobs lists recent active BasisImportJobs for kbID ordered by created_at DESC.
	ListImportJobs(ctx context.Context, kbID string, limit int) ([]*types.BasisImportJob, error)

	// --- Confidential Source Bank (ADR-0009) ---

	// GetSourceBank fetches the confidential SpaceSourceBank record for kbID.
	GetSourceBank(ctx context.Context, kbID string) (*types.SpaceSourceBank, error)

	// UpsertSourceBank inserts or updates the SpaceSourceBank record for sb.KnowledgeBaseID.
	UpsertSourceBank(ctx context.Context, sb *types.SpaceSourceBank) error

	// ListAllBankNames returns all deduplicated real names and aliases registered
	// across tenantID for use strictly inside the anonymize denylist filter.
	ListAllBankNames(ctx context.Context, tenantID uint64) ([]string, error)
}
