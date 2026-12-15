package basis

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/basisimport"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

const basisDateLayout = "2006-01-02"

type reportingBasisService struct {
	repo             interfaces.ReportingBasisRepository
	anonymizeService interfaces.AnonymizeService
}

// NewReportingBasisService constructs a ReportingBasisService backed by
// ReportingBasisRepository and AnonymizeService (ADR-0009, ADR-0011).
func NewReportingBasisService(
	repo interfaces.ReportingBasisRepository,
	anonymizeService interfaces.AnonymizeService,
) interfaces.ReportingBasisService {
	return &reportingBasisService{
		repo:             repo,
		anonymizeService: anonymizeService,
	}
}

func (s *reportingBasisService) GetTable(ctx context.Context, tableID string) (*types.ReportingTable, error) {
	return s.repo.GetTable(ctx, tableID)
}

func (s *reportingBasisService) GetTree(
	ctx context.Context,
	tenantID uint64,
	kbID string,
) ([]*interfaces.ReportingBasisTreeNode, error) {
	kbID = strings.TrimSpace(kbID)
	if kbID == "" {
		return []*interfaces.ReportingBasisTreeNode{}, nil
	}

	ownNodes, err := s.repo.ListSystemTree(ctx, []string{kbID})
	if err != nil {
		return nil, err
	}
	statuses, err := s.repo.ListBankBasisStatusesByKB(ctx, kbID)
	if err != nil {
		return nil, err
	}

	nodeByVersion := make(map[string]*interfaces.ReportingBasisTreeNode, len(ownNodes))
	tableSeen := make(map[string]bool)
	versionOrder := make([]string, 0, len(ownNodes))

	for _, n := range ownNodes {
		if n == nil || n.Version == nil {
			continue
		}
		treeTables := make([]*interfaces.ReportingBasisTreeTable, 0, len(n.Tables))
		for _, tbl := range n.Tables {
			if tbl == nil {
				continue
			}
			tableSeen[tbl.ID] = true
			treeTables = append(treeTables, &interfaces.ReportingBasisTreeTable{
				Table: tbl,
			})
		}
		nodeByVersion[n.Version.ID] = &interfaces.ReportingBasisTreeNode{
			Version: n.Version,
			Tables:  treeTables,
		}
		versionOrder = append(versionOrder, n.Version.ID)
	}

	// Include ReportingTables referenced by this bank Space's BankBases even when
	// the Standard Basis table lives in a separate Standard Basis Space.
	extraTableIDs := make([]string, 0, len(statuses))
	for tableID := range statuses {
		if !tableSeen[tableID] {
			extraTableIDs = append(extraTableIDs, tableID)
		}
	}
	sort.Strings(extraTableIDs)

	for _, tableID := range extraTableIDs {
		tbl, tblErr := s.repo.GetTable(ctx, tableID)
		if tblErr != nil {
			if errors.Is(tblErr, repository.ErrReportingTableNotFound) {
				continue
			}
			return nil, tblErr
		}
		if tenantID > 0 && tbl.TenantID != tenantID {
			continue
		}
		node, ok := nodeByVersion[tbl.SystemVersionID]
		if !ok {
			ver, verErr := s.repo.GetSystemVersion(ctx, tbl.SystemVersionID)
			if verErr != nil {
				if errors.Is(verErr, repository.ErrReportingSystemVersionNotFound) {
					continue
				}
				return nil, verErr
			}
			if ver.KnowledgeBaseID != kbID {
				ver = redactStandardVersion(ver)
			}
			node = &interfaces.ReportingBasisTreeNode{
				Version: ver,
				Tables:  []*interfaces.ReportingBasisTreeTable{},
			}
			nodeByVersion[ver.ID] = node
			versionOrder = append(versionOrder, ver.ID)
		}
		// Q-C fail-closed on cross-Space tree projection: strip standard narrative
		// fields; full Standard Basis is gated per-request in GetTableMatrix.
		projected := tbl
		if tbl.KnowledgeBaseID != kbID {
			projected = redactStandardTable(tbl)
		}
		node.Tables = append(node.Tables, &interfaces.ReportingBasisTreeTable{
			Table: projected,
		})
		tableSeen[tbl.ID] = true
	}

	// Attach BankBasisStatus + segment count for every table that has BankBasis rows in kbID.
	nodes := make([]*interfaces.ReportingBasisTreeNode, 0, len(versionOrder))
	for _, verID := range versionOrder {
		node := nodeByVersion[verID]
		sort.Slice(node.Tables, func(i, j int) bool {
			a, b := node.Tables[i].Table, node.Tables[j].Table
			if a.Seq != b.Seq {
				return a.Seq < b.Seq
			}
			if a.Code != b.Code {
				return a.Code < b.Code
			}
			if a.Name != b.Name {
				return a.Name < b.Name
			}
			return a.ID < b.ID
		})
		for _, tt := range node.Tables {
			st, ok := statuses[tt.Table.ID]
			if !ok {
				continue
			}
			tt.BankBasisStatus = st
			activeBasisID := ""
			if st.LatestPublished != nil {
				activeBasisID = st.LatestPublished.ID
			} else if st.HasDraft {
				activeBasisID = st.DraftID
			}
			if activeBasisID != "" {
				if mat, matErr := s.repo.GetBankBasisMatrix(ctx, activeBasisID); matErr == nil && mat != nil {
					tt.SegmentCount = len(mat.Segments)
				}
			}
		}
		nodes = append(nodes, node)
	}

	sort.Slice(nodes, func(i, j int) bool {
		a, b := nodes[i].Version, nodes[j].Version
		if a.SystemCode != b.SystemCode {
			return a.SystemCode < b.SystemCode
		}
		if a.EffectiveFrom != nil && b.EffectiveFrom != nil && !a.EffectiveFrom.Equal(*b.EffectiveFrom) {
			return a.EffectiveFrom.After(*b.EffectiveFrom)
		}
		if a.VersionLabel != b.VersionLabel {
			return a.VersionLabel < b.VersionLabel
		}
		return a.ID < b.ID
	})

	return nodes, nil
}

func (s *reportingBasisService) GetTableMatrix(
	ctx context.Context,
	tenantID uint64,
	kbID, tableID string,
	period *time.Time,
	versionNo *int,
	canReadStandard bool,
) (*interfaces.ReportingBasisTableMatrix, error) {
	kbID = strings.TrimSpace(kbID)
	tableID = strings.TrimSpace(tableID)

	tblWithItems, err := s.repo.GetTableWithItems(ctx, tableID)
	if err != nil {
		return nil, err
	}
	if tenantID > 0 && tblWithItems.Table.TenantID != tenantID {
		return nil, repository.ErrReportingTableNotFound
	}

	effectiveCanReadStandard := canReadStandard || tblWithItems.Table.KnowledgeBaseID == kbID

	outVersion := tblWithItems.Version
	outTable := tblWithItems.Table
	outItems := make([]*types.ReportingItem, len(tblWithItems.Items))
	if effectiveCanReadStandard {
		copy(outItems, tblWithItems.Items)
	} else {
		outVersion = redactStandardVersion(tblWithItems.Version)
		outTable = redactStandardTable(tblWithItems.Table)
		for i, it := range tblWithItems.Items {
			outItems[i] = redactStandardItem(it)
		}
	}

	// Load BankBasis versions for (kbID, tableID) to compute status and resolve version.
	versions, err := s.repo.ListBankBasisVersions(ctx, kbID, tableID)
	if err != nil {
		return nil, err
	}
	status := summarizeBankBasisVersions(tableID, versions)

	var resolved *types.BankBasis
	switch {
	case versionNo != nil && *versionNo > 0:
		for _, v := range versions {
			if v.VersionNo == *versionNo {
				resolved = v
				break
			}
		}
		if resolved == nil {
			return nil, repository.ErrBankBasisNotFound
		}
	case period != nil:
		bb, resolveErr := s.repo.ResolveBankBasisAt(ctx, kbID, tableID, period)
		if resolveErr != nil && !errors.Is(resolveErr, repository.ErrBankBasisNotFound) {
			return nil, resolveErr
		}
		resolved = bb
	default:
		bb, resolveErr := s.repo.ResolveBankBasisAt(ctx, kbID, tableID, nil)
		if resolveErr != nil && !errors.Is(resolveErr, repository.ErrBankBasisNotFound) {
			return nil, resolveErr
		}
		resolved = bb
		if resolved == nil && status != nil && status.HasDraft {
			for _, v := range versions {
				if v.ID == status.DraftID {
					resolved = v
					break
				}
			}
		}
	}

	segments := []*types.BasisSegment{}
	mappings := []*types.ItemMapping{}
	if resolved != nil {
		mat, matErr := s.repo.GetBankBasisMatrix(ctx, resolved.ID)
		if matErr != nil {
			return nil, matErr
		}
		segments = mat.Segments
		mappings = mat.Mappings
	}

	correspondences := []*types.ReportingItemCorrespondence{}
	if effectiveCanReadStandard && len(tblWithItems.Items) > 0 {
		itemIDs := make([]string, len(tblWithItems.Items))
		for i, it := range tblWithItems.Items {
			itemIDs[i] = it.ID
		}
		corrs, corrErr := s.repo.ListCorrespondencesForItems(ctx, itemIDs)
		if corrErr != nil {
			return nil, corrErr
		}
		correspondences = corrs
	}

	return &interfaces.ReportingBasisTableMatrix{
		Version:          outVersion,
		Table:            outTable,
		StandardReadable: effectiveCanReadStandard,
		Items:            outItems,
		BankBasis:        resolved,
		BankBasisStatus:  status,
		Segments:         segments,
		Mappings:         mappings,
		Correspondences:  correspondences,
	}, nil
}

func (s *reportingBasisService) ListTableVersions(
	ctx context.Context,
	kbID, tableID string,
) ([]*types.BankBasis, error) {
	return s.repo.ListBankBasisVersions(ctx, kbID, tableID)
}

func (s *reportingBasisService) CreateDraft(
	ctx context.Context,
	tenantID uint64,
	kbID, tableID, sourceBankBasisID, userID string,
) (*types.BankBasis, error) {
	tbl, err := s.repo.GetTable(ctx, tableID)
	if err != nil {
		return nil, err
	}
	if tenantID > 0 && tbl.TenantID != tenantID {
		return nil, repository.ErrReportingTableNotFound
	}
	sourceBankBasisID = strings.TrimSpace(sourceBankBasisID)
	if sourceBankBasisID == "" {
		versions, err := s.repo.ListBankBasisVersions(ctx, kbID, tableID)
		if err != nil {
			return nil, err
		}
		for _, v := range versions {
			if v.Status == types.BasisStatusPublished {
				sourceBankBasisID = v.ID
				break
			}
		}
	}
	return s.repo.CreateDraftFrom(ctx, tenantID, kbID, tableID, sourceBankBasisID, userID)
}

func (s *reportingBasisService) UpsertSegment(
	ctx context.Context,
	tenantID uint64,
	kbID, bankBasisID string,
	seg *types.BasisSegment,
) (*types.BasisSegment, error) {
	if seg == nil {
		return nil, errors.New("basis segment is required")
	}
	bb, err := s.requireOwnedDraft(ctx, kbID, bankBasisID)
	if err != nil {
		return nil, err
	}
	seg.TenantID = bb.TenantID
	if seg.TenantID == 0 {
		seg.TenantID = tenantID
	}
	seg.KnowledgeBaseID = bb.KnowledgeBaseID
	seg.BankBasisID = bb.ID
	if err := s.repo.UpsertSegment(ctx, seg); err != nil {
		return nil, err
	}
	return seg, nil
}

func (s *reportingBasisService) DeleteSegment(
	ctx context.Context,
	kbID, bankBasisID, segID string,
) error {
	if _, err := s.requireOwnedDraft(ctx, kbID, bankBasisID); err != nil {
		return err
	}
	return s.repo.DeleteSegment(ctx, bankBasisID, segID)
}

func (s *reportingBasisService) UpsertMapping(
	ctx context.Context,
	tenantID uint64,
	kbID, bankBasisID string,
	mapping *types.ItemMapping,
) (*types.ItemMapping, error) {
	if mapping == nil {
		return nil, errors.New("item mapping is required")
	}
	bb, err := s.requireOwnedDraft(ctx, kbID, bankBasisID)
	if err != nil {
		return nil, err
	}
	mat, err := s.repo.GetBankBasisMatrix(ctx, bb.ID)
	if err != nil {
		return nil, err
	}
	segBelongs := false
	for _, seg := range mat.Segments {
		if seg.ID == strings.TrimSpace(mapping.SegmentID) {
			segBelongs = true
			break
		}
	}
	if !segBelongs {
		return nil, repository.ErrBasisSegmentNotFound
	}
	mapping.TenantID = bb.TenantID
	if mapping.TenantID == 0 {
		mapping.TenantID = tenantID
	}
	mapping.KnowledgeBaseID = bb.KnowledgeBaseID
	if err := s.repo.UpsertMapping(ctx, mapping); err != nil {
		return nil, err
	}
	return mapping, nil
}

func (s *reportingBasisService) PublishDraft(
	ctx context.Context,
	kbID, bankBasisID string,
	effectiveFrom time.Time,
	changeNote, userID string,
) (*types.BankBasis, error) {
	if _, err := s.requireOwnedDraft(ctx, kbID, bankBasisID); err != nil {
		return nil, err
	}
	return s.repo.Publish(ctx, bankBasisID, effectiveFrom, changeNote, userID)
}

func (s *reportingBasisService) ExportWideExcel(
	ctx context.Context,
	tenantID uint64,
	kbID string,
	tableIDs []string,
	period *time.Time,
	canReadStandard bool,
) ([]byte, string, error) {
	kbID = strings.TrimSpace(kbID)
	if kbID == "" {
		return nil, "", errors.New("knowledge_base_id is required")
	}

	// ADR-0009 Line 2: resolve tenant Source Bank Denylist fail-closed before rendering,
	// bound to the Space's owning tenantID so cross-tenant System Admin exports use
	// the owning tenant's denylist rather than the caller's tenant.
	var filterText func(string) string
	if s.anonymizeService != nil {
		anonCtx := ctx
		if tenantID > 0 {
			anonCtx = context.WithValue(ctx, types.TenantIDContextKey, tenantID)
		}
		dl, err := s.anonymizeService.Denylist(anonCtx)
		if err != nil {
			return nil, "", fmt.Errorf("resolve source bank denylist for export: %w", err)
		}
		if dl != nil && !dl.IsEmpty() {
			filterText = dl.Filter
		}
	}

	targetIDs := dedupeTrimmed(tableIDs)
	if len(targetIDs) == 0 {
		tree, err := s.GetTree(ctx, tenantID, kbID)
		if err != nil {
			return nil, "", err
		}
		for _, node := range tree {
			for _, tt := range node.Tables {
				if tt != nil && tt.Table != nil {
					targetIDs = append(targetIDs, tt.Table.ID)
				}
			}
		}
		targetIDs = dedupeTrimmed(targetIDs)
	}
	if len(targetIDs) == 0 {
		return nil, "", repository.ErrReportingTableNotFound
	}

	exportTables := make([]basisimport.ExportTableData, 0, len(targetIDs))
	for _, tid := range targetIDs {
		mat, err := s.GetTableMatrix(ctx, tenantID, kbID, tid, period, nil, canReadStandard)
		if err != nil {
			return nil, "", err
		}
		exportTables = append(exportTables, buildExportTableData(mat))
	}

	rawXLSX, err := basisimport.ExportEastWide(exportTables, filterText)
	if err != nil {
		return nil, "", err
	}

	fileBase := "reporting-basis-wide"
	if len(exportTables) == 1 {
		name := strings.TrimSpace(exportTables[0].Name)
		if name == "" {
			name = strings.TrimSpace(exportTables[0].Code)
		}
		if name != "" {
			fileBase = name
		}
	}
	if filterText != nil {
		fileBase = strings.TrimSpace(filterText(fileBase))
	}
	fileBase = sanitizeExportFilename(fileBase)
	if fileBase == "" {
		fileBase = "reporting-basis-wide"
	}
	return rawXLSX, fileBase + ".xlsx", nil
}

func (s *reportingBasisService) Search(
	ctx context.Context,
	kbID string,
	systemCode types.ReportingSystemCode,
	q string,
	limit int,
) (*interfaces.ReportingBasisSearchResult, error) {
	kbID = strings.TrimSpace(kbID)
	if kbID == "" || strings.TrimSpace(q) == "" {
		return &interfaces.ReportingBasisSearchResult{
			Items:    []*types.ReportingItemSearchHit{},
			Segments: []*types.BasisSegmentSearchHit{},
		}, nil
	}
	items, err := s.repo.SearchItems(ctx, []string{kbID}, systemCode, q, limit)
	if err != nil {
		return nil, err
	}
	segments, err := s.repo.SearchSegments(ctx, []string{kbID}, q, limit)
	if err != nil {
		return nil, err
	}
	if items == nil {
		items = []*types.ReportingItemSearchHit{}
	}
	if segments == nil {
		segments = []*types.BasisSegmentSearchHit{}
	}
	return &interfaces.ReportingBasisSearchResult{
		Items:    items,
		Segments: segments,
	}, nil
}

func (s *reportingBasisService) GetDocumentSummaries(
	ctx context.Context,
	tenantID uint64,
	kbID string,
	knowledgeIDs []string,
) (map[string]*types.DocumentBasisSummary, error) {
	return s.repo.GetDocumentBasisSummaries(ctx, tenantID, kbID, knowledgeIDs)
}

func (s *reportingBasisService) requireOwnedDraft(
	ctx context.Context,
	kbID, bankBasisID string,
) (*types.BankBasis, error) {
	bb, err := s.repo.GetBankBasis(ctx, bankBasisID)
	if err != nil {
		return nil, err
	}
	if bb.KnowledgeBaseID != strings.TrimSpace(kbID) {
		return nil, repository.ErrBankBasisNotFound
	}
	if bb.Status != types.BasisStatusDraft {
		return nil, repository.ErrBasisNotDraft
	}
	return bb, nil
}

func redactStandardVersion(v *types.ReportingSystemVersion) *types.ReportingSystemVersion {
	if v == nil {
		return nil
	}
	cp := *v
	cp.SourceKnowledgeIDs = types.StringSliceJSON{}
	return &cp
}

func redactStandardTable(tbl *types.ReportingTable) *types.ReportingTable {
	if tbl == nil {
		return nil
	}
	return &types.ReportingTable{
		ID:              tbl.ID,
		TenantID:        tbl.TenantID,
		KnowledgeBaseID: tbl.KnowledgeBaseID,
		SystemVersionID: tbl.SystemVersionID,
		Code:            tbl.Code,
		Name:            tbl.Name,
		Frequency:       tbl.Frequency,
		LoadType:        tbl.LoadType,
		EnabledFrom:     tbl.EnabledFrom,
		DisabledFrom:    tbl.DisabledFrom,
		Seq:             tbl.Seq,
		CreatedAt:       tbl.CreatedAt,
		UpdatedAt:       tbl.UpdatedAt,
	}
}

func redactStandardItem(it *types.ReportingItem) *types.ReportingItem {
	if it == nil {
		return nil
	}
	return &types.ReportingItem{
		ID:                  it.ID,
		TenantID:            it.TenantID,
		KnowledgeBaseID:     it.KnowledgeBaseID,
		TableID:             it.TableID,
		Code:                it.Code,
		Name:                it.Name,
		NameEN:              it.NameEN,
		DataFormat:          it.DataFormat,
		IsFormula:           it.IsFormula,
		EnabledFrom:         it.EnabledFrom,
		DisabledFrom:        it.DisabledFrom,
		Seq:                 it.Seq,
		PendingVerification: it.PendingVerification,
		CreatedAt:           it.CreatedAt,
		UpdatedAt:           it.UpdatedAt,
	}
}

func summarizeBankBasisVersions(tableID string, versions []*types.BankBasis) *types.BankBasisTableStatus {
	if len(versions) == 0 {
		return nil
	}
	st := &types.BankBasisTableStatus{
		ReportingTableID: tableID,
	}
	for _, bb := range versions {
		switch bb.Status {
		case types.BasisStatusDraft:
			st.HasDraft = true
			st.DraftID = bb.ID
			st.DraftVersionNo = bb.VersionNo
		case types.BasisStatusPublished:
			st.PublishedCount++
			if st.LatestPublished == nil || bb.VersionNo > st.LatestPublished.VersionNo {
				st.LatestPublished = bb
			}
		}
	}
	return st
}

func buildExportTableData(mat *interfaces.ReportingBasisTableMatrix) basisimport.ExportTableData {
	out := basisimport.ExportTableData{
		Code:            mat.Table.Code,
		Name:            mat.Table.Name,
		CollectionScope: mat.Table.CollectionScope,
		RegulatorNotes:  mat.Table.RegulatorNotes,
		Frequency:       mat.Table.Frequency,
		LoadType:        mat.Table.LoadType,
		Items:           make([]basisimport.ExportItemData, 0, len(mat.Items)),
		Segments:        make([]basisimport.ExportSegmentData, 0, len(mat.Segments)),
		Mappings:        make([]basisimport.ExportMappingData, 0, len(mat.Mappings)),
	}
	if mat.Version != nil {
		out.SystemCode = string(mat.Version.SystemCode)
		out.VersionLabel = mat.Version.VersionLabel
	}
	if mat.BankBasis != nil {
		out.BankVersionNo = mat.BankBasis.VersionNo
		if mat.BankBasis.EffectiveFrom != nil {
			out.EffectiveFrom = mat.BankBasis.EffectiveFrom.UTC().Format(basisDateLayout)
		}
	}
	for _, it := range mat.Items {
		out.Items = append(out.Items, basisimport.ExportItemData{
			ID:          it.ID,
			Seq:         it.Seq,
			Code:        it.Code,
			Name:        it.Name,
			DataFormat:  it.DataFormat,
			Definition:  it.Definition,
			FillingRule: it.FillingRule,
			CodeValues:  it.CodeValues,
			Formula:     it.Formula,
		})
	}
	for _, seg := range mat.Segments {
		out.Segments = append(out.Segments, basisimport.ExportSegmentData{
			ID:              seg.ID,
			Seq:             seg.Seq,
			Name:            seg.Name,
			CollectionScope: seg.CollectionScope,
			Filters:         seg.Filters,
			BusinessRules:   seg.BusinessRules,
			Remarks:         seg.Remarks,
		})
	}
	for _, m := range mat.Mappings {
		method := ""
		if m.MappingMethod != nil {
			method = string(*m.MappingMethod)
		}
		sat := ""
		if m.Satisfaction != nil {
			sat = string(*m.Satisfaction)
		}
		out.Mappings = append(out.Mappings, basisimport.ExportMappingData{
			SegmentID:        m.SegmentID,
			ItemID:           m.ReportingItemID,
			SourceSystem:     m.SourceSystem,
			Screen:           m.Screen,
			ScreenField:      m.ScreenField,
			BusinessRule:     m.BusinessRule,
			MappingMethod:    method,
			Expression:       m.Expression,
			Measure:          m.Measure,
			DimensionFilter:  m.DimensionFilter,
			Remarks:          m.Remarks,
			Satisfaction:     sat,
			SatisfactionNote: m.SatisfactionNote,
			OpenQuestion:     m.OpenQuestion,
		})
	}
	return out
}

func dedupeTrimmed(items []string) []string {
	out := make([]string, 0, len(items))
	seen := make(map[string]struct{}, len(items))
	for _, item := range items {
		t := strings.TrimSpace(item)
		if t == "" {
			continue
		}
		if _, ok := seen[t]; ok {
			continue
		}
		seen[t] = struct{}{}
		out = append(out, t)
	}
	return out
}

func sanitizeExportFilename(name string) string {
	replacer := strings.NewReplacer(
		"/", "_",
		"\\", "_",
		":", "_",
		"*", "_",
		"?", "_",
		"\"", "",
		"<", "_",
		">", "_",
		"|", "_",
		"\r", "",
		"\n", "",
	)
	return strings.TrimSpace(replacer.Replace(name))
}
