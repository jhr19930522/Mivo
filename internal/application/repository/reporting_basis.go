package repository

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

var (
	// ErrReportingSystemVersionNotFound indicates no active ReportingSystemVersion matched.
	ErrReportingSystemVersionNotFound = fmt.Errorf("reporting system version not found: %w", gorm.ErrRecordNotFound)
	// ErrReportingTableNotFound indicates no active ReportingTable matched.
	ErrReportingTableNotFound = fmt.Errorf("reporting table not found: %w", gorm.ErrRecordNotFound)
	// ErrReportingItemNotFound indicates no active ReportingItem matched.
	ErrReportingItemNotFound = fmt.Errorf("reporting item not found: %w", gorm.ErrRecordNotFound)
	// ErrBankBasisNotFound indicates no active BankBasis matched.
	ErrBankBasisNotFound = fmt.Errorf("bank basis not found: %w", gorm.ErrRecordNotFound)
	// ErrBasisSegmentNotFound indicates no active BasisSegment matched.
	ErrBasisSegmentNotFound = fmt.Errorf("basis segment not found: %w", gorm.ErrRecordNotFound)
	// ErrItemMappingNotFound indicates no active ItemMapping matched.
	ErrItemMappingNotFound = fmt.Errorf("item mapping not found: %w", gorm.ErrRecordNotFound)
	// ErrBasisFormatProfileNotFound indicates no active BasisFormatProfile matched.
	ErrBasisFormatProfileNotFound = fmt.Errorf("basis format profile not found: %w", gorm.ErrRecordNotFound)
	// ErrBasisImportJobNotFound indicates no active BasisImportJob matched.
	ErrBasisImportJobNotFound = fmt.Errorf("basis import job not found: %w", gorm.ErrRecordNotFound)
	// ErrSpaceSourceBankNotFound indicates no SpaceSourceBank record exists for the Space.
	ErrSpaceSourceBankNotFound = fmt.Errorf("space source bank not found: %w", gorm.ErrRecordNotFound)

	// ErrBasisNotDraft indicates a write operation was attempted against a published BankBasis.
	ErrBasisNotDraft = errors.New("bank basis is published and cannot be modified")
	// ErrBasisDraftAlreadyExists indicates a draft BankBasis already exists for (kb, table).
	ErrBasisDraftAlreadyExists = errors.New("a draft bank basis already exists for this reporting table")
	// ErrBasisPeriodOverlap indicates publishing would overlap an existing published effective period.
	ErrBasisPeriodOverlap = errors.New("bank basis effective period overlaps with an existing published version")
)

const (
	defaultBasisSearchLimit = 20
	maxBasisSearchLimit     = 50
	maxBasisSearchTokens    = 5
	defaultImportJobsLimit  = 50
)

type reportingBasisRepository struct {
	db *gorm.DB
}

// NewReportingBasisRepository constructs a GORM-backed ReportingBasisRepository
// compatible with both PostgreSQL and SQLite.
func NewReportingBasisRepository(db *gorm.DB) interfaces.ReportingBasisRepository {
	return &reportingBasisRepository{db: db}
}

func normalizeDateUTC(t time.Time) time.Time {
	u := t.UTC()
	return time.Date(u.Year(), u.Month(), u.Day(), 0, 0, 0, 0, time.UTC)
}

func normalizeDatePtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	d := normalizeDateUTC(*t)
	return &d
}

func dateMatchesRange(target time.Time, from, to *time.Time) bool {
	d := normalizeDateUTC(target)
	if from != nil && d.Before(normalizeDateUTC(*from)) {
		return false
	}
	if to != nil && d.After(normalizeDateUTC(*to)) {
		return false
	}
	return true
}

func dateRangesOverlap(aFrom, aTo, bFrom, bTo *time.Time) bool {
	var af, at, bf, bt *time.Time
	if aFrom != nil {
		v := normalizeDateUTC(*aFrom)
		af = &v
	}
	if aTo != nil {
		v := normalizeDateUTC(*aTo)
		at = &v
	}
	if bFrom != nil {
		v := normalizeDateUTC(*bFrom)
		bf = &v
	}
	if bTo != nil {
		v := normalizeDateUTC(*bTo)
		bt = &v
	}
	if at != nil && bf != nil && at.Before(*bf) {
		return false
	}
	if bt != nil && af != nil && bt.Before(*af) {
		return false
	}
	return true
}

func dedupeStrings(items []string) []string {
	out := make([]string, 0, len(items))
	seen := make(map[string]struct{}, len(items))
	for _, item := range items {
		trimmed := strings.TrimSpace(item)
		if trimmed == "" {
			continue
		}
		if _, ok := seen[trimmed]; ok {
			continue
		}
		seen[trimmed] = struct{}{}
		out = append(out, trimmed)
	}
	return out
}

var basisSearchPunctReplacer = strings.NewReplacer(
	"，", " ", "。", " ", "、", " ", "？", " ", "！", " ",
	"（", " ", "）", " ", "【", " ", "】", " ", "《", " ", "》", " ",
	"“", " ", "”", " ", "：", " ", "；", " ",
	",", " ", "?", " ", "!", " ", "(", " ", ")", " ", "[", " ", "]", " ",
	":", " ", ";", " ", "\"", " ", "/", " ", "|", " ",
)

func tokenizeBasisSearch(q string) []string {
	cleaned := basisSearchPunctReplacer.Replace(strings.ToLower(strings.TrimSpace(q)))
	tokens := strings.Fields(cleaned)
	if len(tokens) > maxBasisSearchTokens {
		tokens = tokens[:maxBasisSearchTokens]
	}
	return tokens
}

func clampBasisSearchLimit(limit int) int {
	if limit <= 0 {
		return defaultBasisSearchLimit
	}
	if limit > maxBasisSearchLimit {
		return maxBasisSearchLimit
	}
	return limit
}

// --- SystemTree / Standard Basis CRUD ---

func (r *reportingBasisRepository) ListSystemTree(
	ctx context.Context,
	kbIDs []string,
) ([]*types.ReportingSystemTreeNode, error) {
	cleanedKBs := dedupeStrings(kbIDs)
	if len(cleanedKBs) == 0 {
		return []*types.ReportingSystemTreeNode{}, nil
	}

	var versions []*types.ReportingSystemVersion
	if err := r.db.WithContext(ctx).
		Where("knowledge_base_id IN ?", cleanedKBs).
		Order("system_code ASC, effective_from DESC, version_label ASC, id ASC").
		Find(&versions).Error; err != nil {
		return nil, err
	}
	if len(versions) == 0 {
		return []*types.ReportingSystemTreeNode{}, nil
	}

	versionIDs := make([]string, len(versions))
	for i, v := range versions {
		versionIDs[i] = v.ID
	}

	var tables []*types.ReportingTable
	if err := r.db.WithContext(ctx).
		Where("system_version_id IN ?", versionIDs).
		Order("seq ASC, code ASC, name ASC, id ASC").
		Find(&tables).Error; err != nil {
		return nil, err
	}

	tablesByVersion := make(map[string][]*types.ReportingTable, len(versions))
	for _, tbl := range tables {
		tablesByVersion[tbl.SystemVersionID] = append(tablesByVersion[tbl.SystemVersionID], tbl)
	}

	nodes := make([]*types.ReportingSystemTreeNode, len(versions))
	for i, v := range versions {
		tList := tablesByVersion[v.ID]
		if tList == nil {
			tList = []*types.ReportingTable{}
		}
		nodes[i] = &types.ReportingSystemTreeNode{
			Version: v,
			Tables:  tList,
		}
	}
	return nodes, nil
}

func (r *reportingBasisRepository) GetSystemVersion(
	ctx context.Context,
	id string,
) (*types.ReportingSystemVersion, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, ErrReportingSystemVersionNotFound
	}
	var v types.ReportingSystemVersion
	err := r.db.WithContext(ctx).Where("id = ?", id).First(&v).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrReportingSystemVersionNotFound
	}
	if err != nil {
		return nil, err
	}
	return &v, nil
}

func (r *reportingBasisRepository) UpsertSystemVersion(
	ctx context.Context,
	v *types.ReportingSystemVersion,
) error {
	if v == nil {
		return errors.New("reporting system version is required")
	}
	v.KnowledgeBaseID = strings.TrimSpace(v.KnowledgeBaseID)
	v.VersionLabel = strings.TrimSpace(v.VersionLabel)
	if v.KnowledgeBaseID == "" || v.VersionLabel == "" {
		return errors.New("knowledge_base_id and version_label are required")
	}
	if !v.SystemCode.IsValid() {
		return fmt.Errorf("invalid reporting system code %q", v.SystemCode)
	}
	v.EffectiveFrom = normalizeDatePtr(v.EffectiveFrom)
	v.EffectiveTo = normalizeDatePtr(v.EffectiveTo)
	if v.SourceKnowledgeIDs == nil {
		v.SourceKnowledgeIDs = types.StringSliceJSON{}
	} else {
		v.SourceKnowledgeIDs = types.StringSliceJSON(dedupeStrings([]string(v.SourceKnowledgeIDs)))
	}

	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		now := time.Now().UTC()
		var existing types.ReportingSystemVersion
		var findErr error

		if strings.TrimSpace(v.ID) != "" {
			findErr = tx.Unscoped().Where("id = ?", strings.TrimSpace(v.ID)).First(&existing).Error
		} else {
			findErr = gorm.ErrRecordNotFound
		}
		if errors.Is(findErr, gorm.ErrRecordNotFound) {
			findErr = tx.Unscoped().
				Where(
					"tenant_id = ? AND knowledge_base_id = ? AND system_code = ? AND version_label = ?",
					v.TenantID, v.KnowledgeBaseID, v.SystemCode, v.VersionLabel,
				).
				First(&existing).Error
		}
		if findErr != nil && !errors.Is(findErr, gorm.ErrRecordNotFound) {
			return findErr
		}

		if findErr == nil {
			v.ID = existing.ID
			v.CreatedAt = existing.CreatedAt
			v.UpdatedAt = now
			return tx.Unscoped().
				Model(&types.ReportingSystemVersion{}).
				Where("id = ?", existing.ID).
				Updates(map[string]any{
					"tenant_id":            v.TenantID,
					"knowledge_base_id":    v.KnowledgeBaseID,
					"system_code":          v.SystemCode,
					"version_label":        v.VersionLabel,
					"effective_from":       v.EffectiveFrom,
					"effective_to":         v.EffectiveTo,
					"source_knowledge_ids": v.SourceKnowledgeIDs,
					"pending_verification": v.PendingVerification,
					"updated_at":           now,
					"deleted_at":           nil,
				}).Error
		}

		if strings.TrimSpace(v.ID) == "" {
			v.ID = uuid.NewString()
		}
		if v.CreatedAt.IsZero() {
			v.CreatedAt = now
		}
		v.UpdatedAt = now
		return tx.Create(v).Error
	})
}

func (r *reportingBasisRepository) ListSystemVersions(
	ctx context.Context,
	kbIDs []string,
	systemCode types.ReportingSystemCode,
) ([]*types.ReportingSystemVersion, error) {
	cleanedKBs := dedupeStrings(kbIDs)
	if len(cleanedKBs) == 0 {
		return []*types.ReportingSystemVersion{}, nil
	}
	query := r.db.WithContext(ctx).Where("knowledge_base_id IN ?", cleanedKBs)
	if systemCode != "" {
		query = query.Where("system_code = ?", systemCode)
	}
	var versions []*types.ReportingSystemVersion
	if err := query.
		Order("system_code ASC, effective_from DESC, version_label ASC, id ASC").
		Find(&versions).Error; err != nil {
		return nil, err
	}
	return versions, nil
}

func (r *reportingBasisRepository) GetTable(
	ctx context.Context,
	tableID string,
) (*types.ReportingTable, error) {
	tableID = strings.TrimSpace(tableID)
	if tableID == "" {
		return nil, ErrReportingTableNotFound
	}
	var tbl types.ReportingTable
	err := r.db.WithContext(ctx).Where("id = ?", tableID).First(&tbl).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrReportingTableNotFound
	}
	if err != nil {
		return nil, err
	}
	return &tbl, nil
}

func (r *reportingBasisRepository) GetTableByNameOrCode(
	ctx context.Context,
	kbIDs []string,
	systemCode types.ReportingSystemCode,
	nameOrCode string,
) (*types.ReportingTable, error) {
	cleanedKBs := dedupeStrings(kbIDs)
	trimmed := strings.TrimSpace(nameOrCode)
	if len(cleanedKBs) == 0 || trimmed == "" {
		return nil, ErrReportingTableNotFound
	}

	lowerQ := strings.ToLower(trimmed)
	escaped := escapeLikeKeyword(lowerQ)
	prefixPattern := escaped + "%"
	containsPattern := "%" + escaped + "%"

	query := r.db.WithContext(ctx).
		Table("reporting_tables rt").
		Select("rt.*").
		Joins("JOIN reporting_system_versions rsv ON rsv.id = rt.system_version_id AND rsv.deleted_at IS NULL").
		Where("rt.deleted_at IS NULL").
		Where(
			`(rt.knowledge_base_id IN ? OR EXISTS (
				SELECT 1 FROM bank_bases bb
				WHERE bb.reporting_table_id = rt.id
				  AND bb.knowledge_base_id IN ?
				  AND bb.deleted_at IS NULL
			))`,
			cleanedKBs, cleanedKBs,
		).
		Where(
			`(LOWER(COALESCE(rt.code, '')) = ?
				OR LOWER(rt.name) = ?
				OR LOWER(COALESCE(rt.code, '')) LIKE ? ESCAPE ?
				OR LOWER(rt.name) LIKE ? ESCAPE ?)`,
			lowerQ,
			lowerQ,
			containsPattern, likeEscapeChar,
			containsPattern, likeEscapeChar,
		)

	if systemCode != "" {
		query = query.Where("rsv.system_code = ?", systemCode)
	}

	rankExpr := `CASE
		WHEN LOWER(COALESCE(rt.code, '')) = ? THEN 0
		WHEN LOWER(rt.name) = ? THEN 1
		WHEN LOWER(COALESCE(rt.code, '')) LIKE ? ESCAPE ? OR LOWER(rt.name) LIKE ? ESCAPE ? THEN 2
		ELSE 3
	END ASC, rsv.effective_from DESC, rt.seq ASC, rt.id ASC`

	var tbl types.ReportingTable
	err := query.
		Order(gorm.Expr(rankExpr,
			lowerQ,
			lowerQ,
			prefixPattern, likeEscapeChar,
			prefixPattern, likeEscapeChar,
		)).
		Limit(1).
		Take(&tbl).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrReportingTableNotFound
	}
	if err != nil {
		return nil, err
	}
	return &tbl, nil
}

func (r *reportingBasisRepository) GetTableWithItems(
	ctx context.Context,
	tableID string,
) (*types.ReportingTableWithItems, error) {
	tbl, err := r.GetTable(ctx, tableID)
	if err != nil {
		return nil, err
	}

	var ver *types.ReportingSystemVersion
	if v, vErr := r.GetSystemVersion(ctx, tbl.SystemVersionID); vErr == nil {
		ver = v
	} else if !errors.Is(vErr, ErrReportingSystemVersionNotFound) {
		return nil, vErr
	}

	var items []*types.ReportingItem
	if err := r.db.WithContext(ctx).
		Where("table_id = ?", tbl.ID).
		Order("seq ASC, code ASC, name ASC, id ASC").
		Find(&items).Error; err != nil {
		return nil, err
	}
	if items == nil {
		items = []*types.ReportingItem{}
	}

	return &types.ReportingTableWithItems{
		Version: ver,
		Table:   tbl,
		Items:   items,
	}, nil
}

func (r *reportingBasisRepository) UpsertTable(
	ctx context.Context,
	table *types.ReportingTable,
) error {
	if table == nil {
		return errors.New("reporting table is required")
	}
	table.KnowledgeBaseID = strings.TrimSpace(table.KnowledgeBaseID)
	table.SystemVersionID = strings.TrimSpace(table.SystemVersionID)
	table.Code = strings.TrimSpace(table.Code)
	table.Name = strings.TrimSpace(table.Name)
	if table.KnowledgeBaseID == "" || table.SystemVersionID == "" || table.Name == "" {
		return errors.New("knowledge_base_id, system_version_id, and name are required")
	}
	table.EnabledFrom = normalizeDatePtr(table.EnabledFrom)
	table.DisabledFrom = normalizeDatePtr(table.DisabledFrom)
	table.RefreshPinyin()

	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		now := time.Now().UTC()
		var existing types.ReportingTable
		findErr := gorm.ErrRecordNotFound

		if strings.TrimSpace(table.ID) != "" {
			findErr = tx.Unscoped().Where("id = ?", strings.TrimSpace(table.ID)).First(&existing).Error
		}
		if errors.Is(findErr, gorm.ErrRecordNotFound) && table.Code != "" {
			findErr = tx.Unscoped().
				Where("system_version_id = ? AND code = ?", table.SystemVersionID, table.Code).
				First(&existing).Error
		}
		if errors.Is(findErr, gorm.ErrRecordNotFound) && table.Code == "" {
			findErr = tx.Unscoped().
				Where("system_version_id = ? AND name = ?", table.SystemVersionID, table.Name).
				First(&existing).Error
		}
		if findErr != nil && !errors.Is(findErr, gorm.ErrRecordNotFound) {
			return findErr
		}

		if findErr == nil {
			table.ID = existing.ID
			table.CreatedAt = existing.CreatedAt
			table.UpdatedAt = now
			return tx.Unscoped().
				Model(&types.ReportingTable{}).
				Where("id = ?", existing.ID).
				Updates(map[string]any{
					"tenant_id":         table.TenantID,
					"knowledge_base_id": table.KnowledgeBaseID,
					"system_version_id": table.SystemVersionID,
					"code":              table.Code,
					"name":              table.Name,
					"collection_scope":  table.CollectionScope,
					"regulator_notes":   table.RegulatorNotes,
					"frequency":         table.Frequency,
					"load_type":         table.LoadType,
					"enabled_from":      table.EnabledFrom,
					"disabled_from":     table.DisabledFrom,
					"seq":               table.Seq,
					"source_anchor":     table.SourceAnchor,
					"pinyin":            table.Pinyin,
					"pinyin_initials":   table.PinyinInitials,
					"updated_at":        now,
					"deleted_at":        nil,
				}).Error
		}

		if strings.TrimSpace(table.ID) == "" {
			table.ID = uuid.NewString()
		}
		if table.CreatedAt.IsZero() {
			table.CreatedAt = now
		}
		table.UpdatedAt = now
		return tx.Create(table).Error
	})
}

func (r *reportingBasisRepository) UpsertItems(
	ctx context.Context,
	tableID string,
	items []*types.ReportingItem,
) error {
	tableID = strings.TrimSpace(tableID)
	if tableID == "" {
		return errors.New("table_id is required")
	}
	if len(items) == 0 {
		return nil
	}

	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var existing []*types.ReportingItem
		if err := tx.Unscoped().Where("table_id = ?", tableID).Find(&existing).Error; err != nil {
			return err
		}

		byID := make(map[string]*types.ReportingItem, len(existing))
		byCode := make(map[string]*types.ReportingItem, len(existing))
		byName := make(map[string]*types.ReportingItem, len(existing))
		for _, row := range existing {
			byID[row.ID] = row
			if c := strings.TrimSpace(row.Code); c != "" {
				byCode[c] = row
			}
			byName[strings.TrimSpace(row.Name)] = row
		}

		now := time.Now().UTC()
		toInsert := make([]*types.ReportingItem, 0, len(items))
		for _, item := range items {
			if item == nil {
				continue
			}
			item.TableID = tableID
			item.Code = strings.TrimSpace(item.Code)
			item.Name = strings.TrimSpace(item.Name)
			item.KnowledgeBaseID = strings.TrimSpace(item.KnowledgeBaseID)
			if item.Name == "" {
				return errors.New("reporting item name is required")
			}
			item.EnabledFrom = normalizeDatePtr(item.EnabledFrom)
			item.DisabledFrom = normalizeDatePtr(item.DisabledFrom)
			item.RefreshPinyin()

			var prev *types.ReportingItem
			if id := strings.TrimSpace(item.ID); id != "" {
				prev = byID[id]
			}
			if prev == nil && item.Code != "" {
				prev = byCode[item.Code]
			}
			if prev == nil && item.Code == "" {
				prev = byName[item.Name]
			}

			if prev != nil {
				item.ID = prev.ID
				item.CreatedAt = prev.CreatedAt
				item.UpdatedAt = now
				if item.TenantID == 0 {
					item.TenantID = prev.TenantID
				}
				if item.KnowledgeBaseID == "" {
					item.KnowledgeBaseID = prev.KnowledgeBaseID
				}
				if err := tx.Unscoped().
					Model(&types.ReportingItem{}).
					Where("id = ?", prev.ID).
					Updates(map[string]any{
						"tenant_id":            item.TenantID,
						"knowledge_base_id":    item.KnowledgeBaseID,
						"table_id":             tableID,
						"code":                 item.Code,
						"name":                 item.Name,
						"name_en":              item.NameEN,
						"data_format":          item.DataFormat,
						"definition":           item.Definition,
						"filling_rule":         item.FillingRule,
						"code_values":          item.CodeValues,
						"is_formula":           item.IsFormula,
						"formula":              item.Formula,
						"enabled_from":         item.EnabledFrom,
						"disabled_from":        item.DisabledFrom,
						"seq":                  item.Seq,
						"source_anchor":        item.SourceAnchor,
						"pending_verification": item.PendingVerification,
						"pinyin":               item.Pinyin,
						"pinyin_initials":      item.PinyinInitials,
						"updated_at":           now,
						"deleted_at":           nil,
					}).Error; err != nil {
					return err
				}
				byID[item.ID] = item
				if item.Code != "" {
					byCode[item.Code] = item
				}
				byName[item.Name] = item
				continue
			}

			if strings.TrimSpace(item.ID) == "" {
				item.ID = uuid.NewString()
			}
			if item.CreatedAt.IsZero() {
				item.CreatedAt = now
			}
			item.UpdatedAt = now
			toInsert = append(toInsert, item)
			byID[item.ID] = item
			if item.Code != "" {
				byCode[item.Code] = item
			}
			byName[item.Name] = item
		}
		if len(toInsert) > 0 {
			if err := tx.CreateInBatches(toInsert, 200).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

func (r *reportingBasisRepository) ListCorrespondencesForItems(
	ctx context.Context,
	itemIDs []string,
) ([]*types.ReportingItemCorrespondence, error) {
	cleaned := dedupeStrings(itemIDs)
	if len(cleaned) == 0 {
		return []*types.ReportingItemCorrespondence{}, nil
	}
	var corrs []*types.ReportingItemCorrespondence
	if err := r.db.WithContext(ctx).
		Where("from_item_id IN ? OR to_item_id IN ?", cleaned, cleaned).
		Order("created_at ASC, id ASC").
		Find(&corrs).Error; err != nil {
		return nil, err
	}
	return corrs, nil
}

func (r *reportingBasisRepository) UpsertCorrespondences(
	ctx context.Context,
	corrs []*types.ReportingItemCorrespondence,
) error {
	if len(corrs) == 0 {
		return nil
	}

	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		now := time.Now().UTC()
		for _, c := range corrs {
			if c == nil {
				continue
			}
			c.KnowledgeBaseID = strings.TrimSpace(c.KnowledgeBaseID)
			c.FromItemID = strings.TrimSpace(c.FromItemID)
			c.ToItemID = strings.TrimSpace(c.ToItemID)
			c.FromVersionID = strings.TrimSpace(c.FromVersionID)
			c.ToVersionID = strings.TrimSpace(c.ToVersionID)
			if c.KnowledgeBaseID == "" || c.FromItemID == "" || c.ToItemID == "" || c.FromVersionID == "" || c.ToVersionID == "" {
				return errors.New("knowledge_base_id, from_item_id, to_item_id, from_version_id, and to_version_id are required")
			}
			if !c.Relation.IsValid() {
				return fmt.Errorf("invalid item correspondence relation %q", c.Relation)
			}

			var existing types.ReportingItemCorrespondence
			findErr := gorm.ErrRecordNotFound
			if strings.TrimSpace(c.ID) != "" {
				findErr = tx.Unscoped().Where("id = ?", strings.TrimSpace(c.ID)).First(&existing).Error
			}
			if errors.Is(findErr, gorm.ErrRecordNotFound) {
				findErr = tx.Unscoped().
					Where(
						"from_item_id = ? AND to_item_id = ? AND from_version_id = ? AND to_version_id = ?",
						c.FromItemID, c.ToItemID, c.FromVersionID, c.ToVersionID,
					).
					First(&existing).Error
			}
			if findErr != nil && !errors.Is(findErr, gorm.ErrRecordNotFound) {
				return findErr
			}

			if findErr == nil {
				c.ID = existing.ID
				c.CreatedAt = existing.CreatedAt
				c.UpdatedAt = now
				if err := tx.Unscoped().
					Model(&types.ReportingItemCorrespondence{}).
					Where("id = ?", existing.ID).
					Updates(map[string]any{
						"tenant_id":         c.TenantID,
						"knowledge_base_id": c.KnowledgeBaseID,
						"relation":          c.Relation,
						"diff_note":         c.DiffNote,
						"source_note":       c.SourceNote,
						"updated_at":        now,
						"deleted_at":        nil,
					}).Error; err != nil {
					return err
				}
				continue
			}

			if strings.TrimSpace(c.ID) == "" {
				c.ID = uuid.NewString()
			}
			if c.CreatedAt.IsZero() {
				c.CreatedAt = now
			}
			c.UpdatedAt = now
			if err := tx.Create(c).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

func (r *reportingBasisRepository) GetDocumentBasisSummaries(
	ctx context.Context,
	tenantID uint64,
	kbID string,
	knowledgeIDs []string,
) (map[string]*types.DocumentBasisSummary, error) {
	cleanedIDs := dedupeStrings(knowledgeIDs)
	if len(cleanedIDs) == 0 {
		return map[string]*types.DocumentBasisSummary{}, nil
	}
	targetSet := make(map[string]struct{}, len(cleanedIDs))
	for _, id := range cleanedIDs {
		targetSet[id] = struct{}{}
	}

	kbID = strings.TrimSpace(kbID)
	vQuery := r.db.WithContext(ctx).Model(&types.ReportingSystemVersion{})
	tQuery := r.db.WithContext(ctx).Model(&types.ReportingTable{}).Select("id, system_version_id, source_anchor")
	iQuery := r.db.WithContext(ctx).Model(&types.ReportingItem{}).Select("id, table_id, source_anchor")
	if tenantID > 0 {
		vQuery = vQuery.Where("tenant_id = ?", tenantID)
		tQuery = tQuery.Where("tenant_id = ?", tenantID)
		iQuery = iQuery.Where("tenant_id = ?", tenantID)
	}
	if kbID != "" {
		vQuery = vQuery.Where("knowledge_base_id = ?", kbID)
		tQuery = tQuery.Where("knowledge_base_id = ?", kbID)
		iQuery = iQuery.Where("knowledge_base_id = ?", kbID)
	}

	var versions []*types.ReportingSystemVersion
	if err := vQuery.Order("created_at DESC, id ASC").Find(&versions).Error; err != nil {
		return nil, err
	}
	var tables []*types.ReportingTable
	if err := tQuery.Find(&tables).Error; err != nil {
		return nil, err
	}
	var items []*types.ReportingItem
	if err := iQuery.Find(&items).Error; err != nil {
		return nil, err
	}

	versionByID := make(map[string]*types.ReportingSystemVersion, len(versions))
	directVersionByKID := make(map[string]*types.ReportingSystemVersion)
	for _, v := range versions {
		versionByID[v.ID] = v
		for _, kid := range v.SourceKnowledgeIDs {
			kid = strings.TrimSpace(kid)
			if _, ok := targetSet[kid]; !ok {
				continue
			}
			if _, exists := directVersionByKID[kid]; !exists {
				directVersionByKID[kid] = v
			}
		}
	}

	tableVersionByID := make(map[string]string, len(tables))
	unanchoredTablesByVersion := make(map[string][]string)
	anchoredTablesByKID := make(map[string]map[string]struct{})
	anchorVersionByKID := make(map[string]string)

	for _, tbl := range tables {
		tableVersionByID[tbl.ID] = tbl.SystemVersionID
		kid := ""
		if tbl.SourceAnchor != nil {
			kid = strings.TrimSpace(tbl.SourceAnchor.KnowledgeID)
		}
		if kid == "" {
			unanchoredTablesByVersion[tbl.SystemVersionID] = append(unanchoredTablesByVersion[tbl.SystemVersionID], tbl.ID)
			continue
		}
		if _, ok := targetSet[kid]; !ok {
			continue
		}
		if anchoredTablesByKID[kid] == nil {
			anchoredTablesByKID[kid] = make(map[string]struct{})
		}
		anchoredTablesByKID[kid][tbl.ID] = struct{}{}
		if anchorVersionByKID[kid] == "" {
			anchorVersionByKID[kid] = tbl.SystemVersionID
		}
	}

	unanchoredItemsByVersion := make(map[string][]string)
	anchoredItemsByKID := make(map[string]map[string]struct{})
	itemTablesByKID := make(map[string]map[string]struct{})

	for _, it := range items {
		verID := tableVersionByID[it.TableID]
		kid := ""
		if it.SourceAnchor != nil {
			kid = strings.TrimSpace(it.SourceAnchor.KnowledgeID)
		}
		if kid == "" {
			if verID != "" {
				unanchoredItemsByVersion[verID] = append(unanchoredItemsByVersion[verID], it.ID)
			}
			continue
		}
		if _, ok := targetSet[kid]; !ok {
			continue
		}
		if anchoredItemsByKID[kid] == nil {
			anchoredItemsByKID[kid] = make(map[string]struct{})
		}
		anchoredItemsByKID[kid][it.ID] = struct{}{}
		if itemTablesByKID[kid] == nil {
			itemTablesByKID[kid] = make(map[string]struct{})
		}
		itemTablesByKID[kid][it.TableID] = struct{}{}
		if anchorVersionByKID[kid] == "" && verID != "" {
			anchorVersionByKID[kid] = verID
		}
	}

	result := make(map[string]*types.DocumentBasisSummary)
	for _, kid := range cleanedIDs {
		ver := directVersionByKID[kid]
		if ver == nil {
			if vID := anchorVersionByKID[kid]; vID != "" {
				ver = versionByID[vID]
			}
		}

		tableSet := make(map[string]struct{})
		for tid := range anchoredTablesByKID[kid] {
			tableSet[tid] = struct{}{}
		}
		for tid := range itemTablesByKID[kid] {
			tableSet[tid] = struct{}{}
		}
		itemSet := make(map[string]struct{})
		for iid := range anchoredItemsByKID[kid] {
			itemSet[iid] = struct{}{}
		}

		// Fallback for versions linked via source_knowledge_ids whose tables/items
		// carry no per-row source_anchor.knowledge_id.
		if ver != nil && len(tableSet) == 0 && len(itemSet) == 0 && directVersionByKID[kid] != nil {
			for _, tid := range unanchoredTablesByVersion[ver.ID] {
				tableSet[tid] = struct{}{}
			}
			for _, iid := range unanchoredItemsByVersion[ver.ID] {
				itemSet[iid] = struct{}{}
			}
		}

		if ver == nil && len(tableSet) == 0 && len(itemSet) == 0 {
			continue
		}

		summary := &types.DocumentBasisSummary{
			KnowledgeID: kid,
			TableCount:  len(tableSet),
			ItemCount:   len(itemSet),
		}
		if ver != nil {
			summary.SystemVersionID = ver.ID
			summary.SystemCode = ver.SystemCode
			summary.VersionLabel = ver.VersionLabel
			summary.PendingVerification = ver.PendingVerification
		}
		result[kid] = summary
	}

	return result, nil
}

// --- BankBasis CRUD & Whole-Versioning ---

func (r *reportingBasisRepository) ListBankBasisVersions(
	ctx context.Context,
	kbID, tableID string,
) ([]*types.BankBasis, error) {
	kbID = strings.TrimSpace(kbID)
	tableID = strings.TrimSpace(tableID)
	if kbID == "" || tableID == "" {
		return []*types.BankBasis{}, nil
	}
	var versions []*types.BankBasis
	if err := r.db.WithContext(ctx).
		Where("knowledge_base_id = ? AND reporting_table_id = ?", kbID, tableID).
		Order("version_no DESC, id ASC").
		Find(&versions).Error; err != nil {
		return nil, err
	}
	return versions, nil
}

func (r *reportingBasisRepository) GetBankBasis(
	ctx context.Context,
	id string,
) (*types.BankBasis, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, ErrBankBasisNotFound
	}
	var bb types.BankBasis
	err := r.db.WithContext(ctx).Where("id = ?", id).First(&bb).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrBankBasisNotFound
	}
	if err != nil {
		return nil, err
	}
	return &bb, nil
}

func (r *reportingBasisRepository) ResolveBankBasisAt(
	ctx context.Context,
	kbID, tableID string,
	period *time.Time,
) (*types.BankBasis, error) {
	kbID = strings.TrimSpace(kbID)
	tableID = strings.TrimSpace(tableID)
	if kbID == "" || tableID == "" {
		return nil, ErrBankBasisNotFound
	}

	var published []*types.BankBasis
	if err := r.db.WithContext(ctx).
		Where("knowledge_base_id = ? AND reporting_table_id = ? AND status = ?", kbID, tableID, types.BasisStatusPublished).
		Order("version_no DESC, id ASC").
		Find(&published).Error; err != nil {
		return nil, err
	}
	if len(published) == 0 {
		return nil, ErrBankBasisNotFound
	}

	pickBestMatch := func(target time.Time) *types.BankBasis {
		var best *types.BankBasis
		for _, bb := range published {
			if !dateMatchesRange(target, bb.EffectiveFrom, bb.EffectiveTo) {
				continue
			}
			if best == nil {
				best = bb
				continue
			}
			// Prefer the version with the latest effective_from, breaking ties by highest version_no.
			if bb.EffectiveFrom != nil && best.EffectiveFrom != nil {
				bf := normalizeDateUTC(*bb.EffectiveFrom)
				ef := normalizeDateUTC(*best.EffectiveFrom)
				if bf.After(ef) || (bf.Equal(ef) && bb.VersionNo > best.VersionNo) {
					best = bb
				}
			} else if bb.EffectiveFrom != nil && best.EffectiveFrom == nil {
				best = bb
			} else if bb.VersionNo > best.VersionNo {
				best = bb
			}
		}
		return best
	}

	if period != nil {
		if matched := pickBestMatch(*period); matched != nil {
			return matched, nil
		}
		return nil, ErrBankBasisNotFound
	}

	// period == nil: prefer currently effective (today UTC), else fall back to latest published version.
	if matched := pickBestMatch(time.Now().UTC()); matched != nil {
		return matched, nil
	}
	return published[0], nil
}

func (r *reportingBasisRepository) GetBankBasisMatrix(
	ctx context.Context,
	bankBasisID string,
) (*types.BankBasisMatrix, error) {
	bb, err := r.GetBankBasis(ctx, bankBasisID)
	if err != nil {
		return nil, err
	}

	var segments []*types.BasisSegment
	if err := r.db.WithContext(ctx).
		Where("bank_basis_id = ?", bb.ID).
		Order("seq ASC, name ASC, id ASC").
		Find(&segments).Error; err != nil {
		return nil, err
	}
	if segments == nil {
		segments = []*types.BasisSegment{}
	}

	mappings := []*types.ItemMapping{}
	if len(segments) > 0 {
		segIDs := make([]string, len(segments))
		for i, seg := range segments {
			segIDs[i] = seg.ID
		}
		if err := r.db.WithContext(ctx).
			Where("segment_id IN ?", segIDs).
			Order("segment_id ASC, reporting_item_id ASC, id ASC").
			Find(&mappings).Error; err != nil {
			return nil, err
		}
		if mappings == nil {
			mappings = []*types.ItemMapping{}
		}
	}

	return &types.BankBasisMatrix{
		BankBasis: bb,
		Segments:  segments,
		Mappings:  mappings,
	}, nil
}

func (r *reportingBasisRepository) CreateDraftFrom(
	ctx context.Context,
	tenantID uint64,
	kbID, tableID, sourceBankBasisID, createdBy string,
) (*types.BankBasis, error) {
	kbID = strings.TrimSpace(kbID)
	tableID = strings.TrimSpace(tableID)
	sourceBankBasisID = strings.TrimSpace(sourceBankBasisID)
	createdBy = strings.TrimSpace(createdBy)
	if kbID == "" || tableID == "" {
		return nil, errors.New("knowledge_base_id and reporting_table_id are required")
	}

	var draft *types.BankBasis
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var draftCount int64
		if err := tx.Model(&types.BankBasis{}).
			Where("knowledge_base_id = ? AND reporting_table_id = ? AND status = ?", kbID, tableID, types.BasisStatusDraft).
			Count(&draftCount).Error; err != nil {
			return err
		}
		if draftCount > 0 {
			return ErrBasisDraftAlreadyExists
		}

		if sourceBankBasisID != "" {
			var src types.BankBasis
			if err := tx.Where("id = ?", sourceBankBasisID).First(&src).Error; err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return ErrBankBasisNotFound
				}
				return err
			}
			if src.KnowledgeBaseID != kbID || src.ReportingTableID != tableID {
				return errors.New("source bank basis does not belong to the target space and reporting table")
			}
			if tenantID == 0 {
				tenantID = src.TenantID
			}
		}

		var maxVersion int
		if err := tx.Unscoped().
			Model(&types.BankBasis{}).
			Select("COALESCE(MAX(version_no), 0)").
			Where("knowledge_base_id = ? AND reporting_table_id = ?", kbID, tableID).
			Scan(&maxVersion).Error; err != nil {
			return err
		}

		now := time.Now().UTC()
		draft = &types.BankBasis{
			ID:               uuid.NewString(),
			TenantID:         tenantID,
			KnowledgeBaseID:  kbID,
			ReportingTableID: tableID,
			VersionNo:        maxVersion + 1,
			Status:           types.BasisStatusDraft,
			CreatedBy:        createdBy,
			CreatedAt:        now,
			UpdatedAt:        now,
		}
		if err := tx.Create(draft).Error; err != nil {
			if isDraftUniqueConflict(err) {
				return ErrBasisDraftAlreadyExists
			}
			return err
		}

		if sourceBankBasisID == "" {
			return nil
		}

		var srcSegments []*types.BasisSegment
		if err := tx.Where("bank_basis_id = ?", sourceBankBasisID).
			Order("seq ASC, id ASC").
			Find(&srcSegments).Error; err != nil {
			return err
		}
		if len(srcSegments) == 0 {
			return nil
		}

		srcSegIDs := make([]string, len(srcSegments))
		newSegIDByOld := make(map[string]string, len(srcSegments))
		for i, seg := range srcSegments {
			srcSegIDs[i] = seg.ID
			clonedSeg := &types.BasisSegment{
				ID:              uuid.NewString(),
				TenantID:        tenantID,
				KnowledgeBaseID: kbID,
				BankBasisID:     draft.ID,
				Seq:             seg.Seq,
				Name:            seg.Name,
				SourceSystems:   seg.SourceSystems,
				SourceScreens:   seg.SourceScreens,
				CollectionScope: seg.CollectionScope,
				Filters:         seg.Filters,
				BusinessRules:   seg.BusinessRules,
				Remarks:         seg.Remarks,
				TechMainTable:   seg.TechMainTable,
				TechJoins:       seg.TechJoins,
				TechConditions:  seg.TechConditions,
				CreatedAt:       now,
				UpdatedAt:       now,
			}
			if err := tx.Create(clonedSeg).Error; err != nil {
				return err
			}
			newSegIDByOld[seg.ID] = clonedSeg.ID
		}

		var srcMappings []*types.ItemMapping
		if err := tx.Where("segment_id IN ?", srcSegIDs).
			Order("segment_id ASC, reporting_item_id ASC, id ASC").
			Find(&srcMappings).Error; err != nil {
			return err
		}

		for _, m := range srcMappings {
			newSegID, ok := newSegIDByOld[m.SegmentID]
			if !ok {
				continue
			}
			var methodCopy *types.MappingMethod
			if m.MappingMethod != nil {
				v := *m.MappingMethod
				methodCopy = &v
			}
			var satCopy *types.BasisSatisfaction
			if m.Satisfaction != nil {
				v := *m.Satisfaction
				satCopy = &v
			}
			sourceFieldsCopy := make(types.SourceFieldRefList, len(m.SourceFields))
			copy(sourceFieldsCopy, m.SourceFields)

			clonedMap := &types.ItemMapping{
				ID:               uuid.NewString(),
				TenantID:         tenantID,
				KnowledgeBaseID:  kbID,
				SegmentID:        newSegID,
				ReportingItemID:  m.ReportingItemID,
				SourceSystem:     m.SourceSystem,
				Screen:           m.Screen,
				ScreenField:      m.ScreenField,
				BusinessRule:     m.BusinessRule,
				Remarks:          m.Remarks,
				MappingMethod:    methodCopy,
				Expression:       m.Expression,
				SourceFields:     sourceFieldsCopy,
				Measure:          m.Measure,
				DimensionFilter:  m.DimensionFilter,
				Satisfaction:     satCopy,
				SatisfactionNote: m.SatisfactionNote,
				OpenQuestion:     m.OpenQuestion,
				CreatedAt:        now,
				UpdatedAt:        now,
			}
			if err := tx.Create(clonedMap).Error; err != nil {
				return err
			}
		}

		return nil
	})
	if err != nil {
		return nil, err
	}
	return draft, nil
}

func isDraftUniqueConflict(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "idx_bank_bases_one_draft") ||
		(strings.Contains(msg, "unique constraint failed") && strings.Contains(msg, "bank_bases.knowledge_base_id"))
}

func (r *reportingBasisRepository) UpsertSegment(
	ctx context.Context,
	seg *types.BasisSegment,
) error {
	if seg == nil {
		return errors.New("basis segment is required")
	}
	seg.BankBasisID = strings.TrimSpace(seg.BankBasisID)
	seg.Name = strings.TrimSpace(seg.Name)
	if seg.BankBasisID == "" || seg.Name == "" {
		return errors.New("bank_basis_id and name are required")
	}

	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var bb types.BankBasis
		if err := tx.Where("id = ?", seg.BankBasisID).First(&bb).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrBankBasisNotFound
			}
			return err
		}
		if bb.Status != types.BasisStatusDraft {
			return ErrBasisNotDraft
		}

		if seg.TenantID == 0 {
			seg.TenantID = bb.TenantID
		}
		if strings.TrimSpace(seg.KnowledgeBaseID) == "" {
			seg.KnowledgeBaseID = bb.KnowledgeBaseID
		}

		now := time.Now().UTC()
		if id := strings.TrimSpace(seg.ID); id != "" {
			var existing types.BasisSegment
			err := tx.Unscoped().Where("id = ?", id).First(&existing).Error
			if err == nil {
				if existing.BankBasisID != seg.BankBasisID {
					return errors.New("segment does not belong to the specified bank basis")
				}
				seg.CreatedAt = existing.CreatedAt
				seg.UpdatedAt = now
				return tx.Unscoped().
					Model(&types.BasisSegment{}).
					Where("id = ?", existing.ID).
					Updates(map[string]any{
						"seq":              seg.Seq,
						"name":             seg.Name,
						"source_systems":   seg.SourceSystems,
						"source_screens":   seg.SourceScreens,
						"collection_scope": seg.CollectionScope,
						"filters":          seg.Filters,
						"business_rules":   seg.BusinessRules,
						"remarks":          seg.Remarks,
						"tech_main_table":  seg.TechMainTable,
						"tech_joins":       seg.TechJoins,
						"tech_conditions":  seg.TechConditions,
						"updated_at":       now,
						"deleted_at":       nil,
					}).Error
			}
			if !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}
		} else {
			seg.ID = uuid.NewString()
		}

		if seg.CreatedAt.IsZero() {
			seg.CreatedAt = now
		}
		seg.UpdatedAt = now
		return tx.Create(seg).Error
	})
}

func (r *reportingBasisRepository) DeleteSegment(
	ctx context.Context,
	bankBasisID, segID string,
) error {
	bankBasisID = strings.TrimSpace(bankBasisID)
	segID = strings.TrimSpace(segID)
	if bankBasisID == "" || segID == "" {
		return errors.New("bank_basis_id and segment id are required")
	}

	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var bb types.BankBasis
		if err := tx.Where("id = ?", bankBasisID).First(&bb).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrBankBasisNotFound
			}
			return err
		}
		if bb.Status != types.BasisStatusDraft {
			return ErrBasisNotDraft
		}

		var seg types.BasisSegment
		if err := tx.Where("id = ? AND bank_basis_id = ?", segID, bankBasisID).First(&seg).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrBasisSegmentNotFound
			}
			return err
		}

		if err := tx.Where("segment_id = ?", segID).Delete(&types.ItemMapping{}).Error; err != nil {
			return err
		}
		return tx.Where("id = ?", segID).Delete(&types.BasisSegment{}).Error
	})
}

func (r *reportingBasisRepository) UpsertMapping(
	ctx context.Context,
	m *types.ItemMapping,
) error {
	if m == nil {
		return errors.New("item mapping is required")
	}
	m.SegmentID = strings.TrimSpace(m.SegmentID)
	m.ReportingItemID = strings.TrimSpace(m.ReportingItemID)
	if m.SegmentID == "" || m.ReportingItemID == "" {
		return errors.New("segment_id and reporting_item_id are required")
	}
	if m.MappingMethod != nil {
		trimmed := types.MappingMethod(strings.TrimSpace(string(*m.MappingMethod)))
		if trimmed == "" {
			m.MappingMethod = nil
		} else if !trimmed.IsValid() {
			return fmt.Errorf("invalid mapping_method %q", trimmed)
		} else {
			m.MappingMethod = &trimmed
		}
	}
	if m.Satisfaction != nil {
		trimmed := types.BasisSatisfaction(strings.TrimSpace(string(*m.Satisfaction)))
		if trimmed == "" {
			m.Satisfaction = nil
		} else if !trimmed.IsValid() {
			return fmt.Errorf("invalid satisfaction %q", trimmed)
		} else {
			m.Satisfaction = &trimmed
		}
	}
	if m.SourceFields == nil {
		m.SourceFields = types.SourceFieldRefList{}
	}

	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var seg types.BasisSegment
		if err := tx.Where("id = ?", m.SegmentID).First(&seg).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrBasisSegmentNotFound
			}
			return err
		}
		var bb types.BankBasis
		if err := tx.Where("id = ?", seg.BankBasisID).First(&bb).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrBankBasisNotFound
			}
			return err
		}
		if bb.Status != types.BasisStatusDraft {
			return ErrBasisNotDraft
		}

		if m.TenantID == 0 {
			m.TenantID = bb.TenantID
		}
		if strings.TrimSpace(m.KnowledgeBaseID) == "" {
			m.KnowledgeBaseID = bb.KnowledgeBaseID
		}

		now := time.Now().UTC()
		var existing types.ItemMapping
		findErr := gorm.ErrRecordNotFound
		if id := strings.TrimSpace(m.ID); id != "" {
			findErr = tx.Unscoped().Where("id = ?", id).First(&existing).Error
			if findErr == nil && existing.SegmentID != m.SegmentID {
				return errors.New("item mapping does not belong to the specified segment")
			}
		}
		if errors.Is(findErr, gorm.ErrRecordNotFound) {
			findErr = tx.Unscoped().
				Where("segment_id = ? AND reporting_item_id = ?", m.SegmentID, m.ReportingItemID).
				First(&existing).Error
		}
		if findErr != nil && !errors.Is(findErr, gorm.ErrRecordNotFound) {
			return findErr
		}

		if findErr == nil {
			m.ID = existing.ID
			m.CreatedAt = existing.CreatedAt
			m.UpdatedAt = now
			return tx.Unscoped().
				Model(&types.ItemMapping{}).
				Where("id = ?", existing.ID).
				Updates(map[string]any{
					"source_system":     m.SourceSystem,
					"screen":            m.Screen,
					"screen_field":      m.ScreenField,
					"business_rule":     m.BusinessRule,
					"remarks":           m.Remarks,
					"mapping_method":    m.MappingMethod,
					"expression":        m.Expression,
					"source_fields":     m.SourceFields,
					"measure":           m.Measure,
					"dimension_filter":  m.DimensionFilter,
					"satisfaction":      m.Satisfaction,
					"satisfaction_note": m.SatisfactionNote,
					"open_question":     m.OpenQuestion,
					"updated_at":        now,
					"deleted_at":        nil,
				}).Error
		}

		if strings.TrimSpace(m.ID) == "" {
			m.ID = uuid.NewString()
		}
		if m.CreatedAt.IsZero() {
			m.CreatedAt = now
		}
		m.UpdatedAt = now
		return tx.Create(m).Error
	})
}

func (r *reportingBasisRepository) ReplaceDraftSegmentsAndMappings(
	ctx context.Context,
	bankBasisID string,
	segments []*types.BasisSegment,
	mappings []*types.ItemMapping,
) error {
	bankBasisID = strings.TrimSpace(bankBasisID)
	if bankBasisID == "" {
		return errors.New("bank_basis_id is required")
	}

	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var bb types.BankBasis
		if err := tx.Where("id = ?", bankBasisID).First(&bb).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrBankBasisNotFound
			}
			return err
		}
		if bb.Status != types.BasisStatusDraft {
			return ErrBasisNotDraft
		}

		// Soft-delete previous segments and their mappings in 2 bulk statements.
		if err := tx.Where("segment_id IN (SELECT id FROM basis_segments WHERE bank_basis_id = ?)", bankBasisID).
			Delete(&types.ItemMapping{}).Error; err != nil {
			return err
		}
		if err := tx.Where("bank_basis_id = ?", bankBasisID).
			Delete(&types.BasisSegment{}).Error; err != nil {
			return err
		}

		now := time.Now().UTC()
		segIDSet := make(map[string]struct{}, len(segments))
		cleanSegs := make([]*types.BasisSegment, 0, len(segments))
		for _, seg := range segments {
			if seg == nil {
				continue
			}
			if strings.TrimSpace(seg.ID) == "" {
				seg.ID = uuid.NewString()
			}
			seg.BankBasisID = bankBasisID
			if seg.TenantID == 0 {
				seg.TenantID = bb.TenantID
			}
			if strings.TrimSpace(seg.KnowledgeBaseID) == "" {
				seg.KnowledgeBaseID = bb.KnowledgeBaseID
			}
			seg.Name = strings.TrimSpace(seg.Name)
			if seg.Name == "" {
				seg.Name = fmt.Sprintf("口径段%d", seg.Seq)
			}
			if seg.CreatedAt.IsZero() {
				seg.CreatedAt = now
			}
			seg.UpdatedAt = now
			segIDSet[seg.ID] = struct{}{}
			cleanSegs = append(cleanSegs, seg)
		}
		if len(cleanSegs) > 0 {
			if err := tx.CreateInBatches(cleanSegs, 200).Error; err != nil {
				return err
			}
		}

		// Validate & deduplicate mappings by (segment_id, reporting_item_id) (last-write-wins).
		cleanMaps := make([]*types.ItemMapping, 0, len(mappings))
		indexByKey := make(map[string]int, len(mappings))
		for _, m := range mappings {
			if m == nil {
				continue
			}
			m.SegmentID = strings.TrimSpace(m.SegmentID)
			m.ReportingItemID = strings.TrimSpace(m.ReportingItemID)
			if m.SegmentID == "" || m.ReportingItemID == "" {
				continue
			}
			if _, ok := segIDSet[m.SegmentID]; !ok {
				continue
			}
			if m.MappingMethod != nil {
				trimmed := types.MappingMethod(strings.TrimSpace(string(*m.MappingMethod)))
				if trimmed == "" {
					m.MappingMethod = nil
				} else if !trimmed.IsValid() {
					return fmt.Errorf("invalid mapping_method %q", trimmed)
				} else {
					m.MappingMethod = &trimmed
				}
			}
			if m.Satisfaction != nil {
				trimmed := types.BasisSatisfaction(strings.TrimSpace(string(*m.Satisfaction)))
				if trimmed == "" {
					m.Satisfaction = nil
				} else if !trimmed.IsValid() {
					return fmt.Errorf("invalid satisfaction %q", trimmed)
				} else {
					m.Satisfaction = &trimmed
				}
			}
			if m.SourceFields == nil {
				m.SourceFields = types.SourceFieldRefList{}
			}
			if m.TenantID == 0 {
				m.TenantID = bb.TenantID
			}
			if strings.TrimSpace(m.KnowledgeBaseID) == "" {
				m.KnowledgeBaseID = bb.KnowledgeBaseID
			}
			if strings.TrimSpace(m.ID) == "" {
				m.ID = uuid.NewString()
			}
			if m.CreatedAt.IsZero() {
				m.CreatedAt = now
			}
			m.UpdatedAt = now

			key := m.SegmentID + "\x00" + m.ReportingItemID
			if idx, dup := indexByKey[key]; dup {
				cleanMaps[idx] = m
			} else {
				indexByKey[key] = len(cleanMaps)
				cleanMaps = append(cleanMaps, m)
			}
		}
		if len(cleanMaps) > 0 {
			if err := tx.CreateInBatches(cleanMaps, 200).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

func (r *reportingBasisRepository) Publish(
	ctx context.Context,
	bankBasisID string,
	effectiveFrom time.Time,
	changeNote, publishedBy string,
) (*types.BankBasis, error) {
	bankBasisID = strings.TrimSpace(bankBasisID)
	if bankBasisID == "" {
		return nil, ErrBankBasisNotFound
	}
	if effectiveFrom.IsZero() {
		return nil, errors.New("effective_from is required")
	}
	newFrom := normalizeDateUTC(effectiveFrom)
	publishedBy = strings.TrimSpace(publishedBy)

	var published *types.BankBasis
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var draft types.BankBasis
		if err := tx.Where("id = ?", bankBasisID).First(&draft).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrBankBasisNotFound
			}
			return err
		}
		if draft.Status != types.BasisStatusDraft {
			return ErrBasisNotDraft
		}

		newTo := normalizeDatePtr(draft.EffectiveTo)
		if newTo != nil && newTo.Before(newFrom) {
			return errors.New("effective_to cannot precede effective_from")
		}

		var others []*types.BankBasis
		if err := tx.Where(
			"knowledge_base_id = ? AND reporting_table_id = ? AND status = ? AND id <> ?",
			draft.KnowledgeBaseID, draft.ReportingTableID, types.BasisStatusPublished, draft.ID,
		).Order("version_no ASC, id ASC").Find(&others).Error; err != nil {
			return err
		}

		now := time.Now().UTC()
		type autoClose struct {
			id          string
			effectiveTo time.Time
		}
		var toClose []autoClose

		// Auto-close any open-ended earlier published version to effectiveFrom - 1 day.
		// Only close if the earlier version started strictly before newFrom so we never
		// manufacture an inverted interval (effective_to < effective_from).
		closedDate := newFrom.AddDate(0, 0, -1)
		for _, prev := range others {
			if prev.EffectiveTo == nil {
				if prev.EffectiveFrom == nil || normalizeDateUTC(*prev.EffectiveFrom).Before(newFrom) {
					c := closedDate
					prev.EffectiveTo = &c
					toClose = append(toClose, autoClose{id: prev.ID, effectiveTo: c})
				}
			}
		}

		// Verify non-overlapping effective ranges between the candidate and all published versions.
		for _, prev := range others {
			if dateRangesOverlap(&newFrom, newTo, prev.EffectiveFrom, prev.EffectiveTo) {
				return ErrBasisPeriodOverlap
			}
		}
		// Also verify pairwise non-overlap among existing published versions after auto-close.
		for i := 0; i < len(others); i++ {
			for j := i + 1; j < len(others); j++ {
				if dateRangesOverlap(others[i].EffectiveFrom, others[i].EffectiveTo, others[j].EffectiveFrom, others[j].EffectiveTo) {
					return ErrBasisPeriodOverlap
				}
			}
		}

		for _, c := range toClose {
			if err := tx.Model(&types.BankBasis{}).
				Where("id = ?", c.id).
				Updates(map[string]any{
					"effective_to": c.effectiveTo,
					"updated_at":   now,
				}).Error; err != nil {
				return err
			}
		}

		var pubByPtr *string
		if publishedBy != "" {
			pubByPtr = &publishedBy
		}
		if err := tx.Model(&types.BankBasis{}).
			Where("id = ?", draft.ID).
			Updates(map[string]any{
				"status":         types.BasisStatusPublished,
				"effective_from": newFrom,
				"effective_to":   newTo,
				"change_note":    changeNote,
				"published_by":   pubByPtr,
				"published_at":   &now,
				"updated_at":     now,
			}).Error; err != nil {
			return err
		}

		draft.Status = types.BasisStatusPublished
		draft.EffectiveFrom = &newFrom
		draft.EffectiveTo = newTo
		draft.ChangeNote = changeNote
		draft.PublishedBy = pubByPtr
		draft.PublishedAt = &now
		draft.UpdatedAt = now
		published = &draft
		return nil
	})
	if err != nil {
		return nil, err
	}
	return published, nil
}

func (r *reportingBasisRepository) ListBankBasisStatusesByKB(
	ctx context.Context,
	kbID string,
) (map[string]*types.BankBasisTableStatus, error) {
	kbID = strings.TrimSpace(kbID)
	if kbID == "" {
		return map[string]*types.BankBasisTableStatus{}, nil
	}

	var rows []*types.BankBasis
	if err := r.db.WithContext(ctx).
		Where("knowledge_base_id = ?", kbID).
		Order("version_no DESC, id ASC").
		Find(&rows).Error; err != nil {
		return nil, err
	}

	statuses := make(map[string]*types.BankBasisTableStatus)
	for _, bb := range rows {
		st, ok := statuses[bb.ReportingTableID]
		if !ok {
			st = &types.BankBasisTableStatus{
				ReportingTableID: bb.ReportingTableID,
			}
			statuses[bb.ReportingTableID] = st
		}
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
	return statuses, nil
}

// --- Search ---

func (r *reportingBasisRepository) SearchItems(
	ctx context.Context,
	kbIDs []string,
	systemCode types.ReportingSystemCode,
	q string,
	limit int,
) ([]*types.ReportingItemSearchHit, error) {
	cleanedKBs := dedupeStrings(kbIDs)
	trimmed := strings.TrimSpace(q)
	if len(cleanedKBs) == 0 || trimmed == "" {
		return []*types.ReportingItemSearchHit{}, nil
	}
	limit = clampBasisSearchLimit(limit)
	tokens := tokenizeBasisSearch(trimmed)
	if len(tokens) == 0 {
		return []*types.ReportingItemSearchHit{}, nil
	}

	buildBaseQuery := func() *gorm.DB {
		q := r.db.WithContext(ctx).
			Table("reporting_items ri").
			Select(`
				rsv.system_code AS system_code,
				rsv.id AS system_version_id,
				rsv.version_label AS version_label,
				rt.id AS table_id,
				COALESCE(rt.code, '') AS table_code,
				rt.name AS table_name,
				ri.id AS item_id,
				COALESCE(ri.code, '') AS item_code,
				ri.name AS item_name,
				ri.knowledge_base_id AS knowledge_base_id
			`).
			Joins("JOIN reporting_tables rt ON rt.id = ri.table_id AND rt.deleted_at IS NULL").
			Joins("JOIN reporting_system_versions rsv ON rsv.id = rt.system_version_id AND rsv.deleted_at IS NULL").
			Where("ri.deleted_at IS NULL").
			Where(
				`(ri.knowledge_base_id IN ? OR EXISTS (
					SELECT 1 FROM bank_bases bb
					WHERE bb.reporting_table_id = ri.table_id
					  AND bb.knowledge_base_id IN ?
					  AND bb.deleted_at IS NULL
				))`,
				cleanedKBs, cleanedKBs,
			)
		if systemCode != "" {
			q = q.Where("rsv.system_code = ?", systemCode)
		}
		return q
	}

	tokenPredicate := `(LOWER(ri.name) LIKE ? ESCAPE ?
		OR LOWER(COALESCE(ri.code, '')) LIKE ? ESCAPE ?
		OR LOWER(COALESCE(ri.name_en, '')) LIKE ? ESCAPE ?
		OR LOWER(ri.pinyin) LIKE ? ESCAPE ?
		OR LOWER(ri.pinyin_initials) LIKE ? ESCAPE ?
		OR LOWER(COALESCE(ri.definition, '')) LIKE ? ESCAPE ?
		OR LOWER(COALESCE(ri.filling_rule, '')) LIKE ? ESCAPE ?
		OR LOWER(rt.name) LIKE ? ESCAPE ?
		OR LOWER(COALESCE(rt.code, '')) LIKE ? ESCAPE ?
		OR LOWER(rt.pinyin) LIKE ? ESCAPE ?
		OR LOWER(rt.pinyin_initials) LIKE ? ESCAPE ?
		OR EXISTS (
			SELECT 1
			FROM basis_segments bs
			JOIN bank_bases bb ON bb.id = bs.bank_basis_id
			WHERE bb.reporting_table_id = ri.table_id
			  AND bb.knowledge_base_id IN ?
			  AND bb.deleted_at IS NULL
			  AND bs.deleted_at IS NULL
			  AND LOWER(bs.name) LIKE ? ESCAPE ?
		))`
	tokenArgs := func(tok string) []interface{} {
		pattern := "%" + escapeLikeKeyword(tok) + "%"
		return []interface{}{
			pattern, likeEscapeChar,
			pattern, likeEscapeChar,
			pattern, likeEscapeChar,
			pattern, likeEscapeChar,
			pattern, likeEscapeChar,
			pattern, likeEscapeChar,
			pattern, likeEscapeChar,
			pattern, likeEscapeChar,
			pattern, likeEscapeChar,
			pattern, likeEscapeChar,
			pattern, likeEscapeChar,
			cleanedKBs,
			pattern, likeEscapeChar,
		}
	}

	query := buildBaseQuery()
	for _, tok := range tokens {
		query = query.Where(tokenPredicate, tokenArgs(tok)...)
	}

	lowerQ := strings.ToLower(trimmed)
	escapedQ := escapeLikeKeyword(lowerQ)
	prefixPattern := escapedQ + "%"
	containsPattern := "%" + escapedQ + "%"

	rankExpr := `CASE
		WHEN LOWER(ri.name) = ? OR LOWER(COALESCE(ri.code, '')) = ? THEN 0
		WHEN LOWER(ri.name) LIKE ? ESCAPE ? OR LOWER(COALESCE(ri.code, '')) LIKE ? ESCAPE ? THEN 1
		WHEN LOWER(ri.pinyin_initials) LIKE ? ESCAPE ? OR LOWER(ri.pinyin) LIKE ? ESCAPE ? THEN 2
		WHEN LOWER(ri.name) LIKE ? ESCAPE ? OR LOWER(COALESCE(ri.code, '')) LIKE ? ESCAPE ? THEN 3
		WHEN LOWER(ri.pinyin_initials) LIKE ? ESCAPE ? OR LOWER(ri.pinyin) LIKE ? ESCAPE ? THEN 4
		WHEN LOWER(rt.name) LIKE ? ESCAPE ? OR LOWER(COALESCE(rt.code, '')) LIKE ? ESCAPE ? OR LOWER(rt.pinyin) LIKE ? ESCAPE ? OR LOWER(rt.pinyin_initials) LIKE ? ESCAPE ? THEN 5
		ELSE 6
	END ASC, ri.seq ASC, ri.id ASC`

	type searchRow struct {
		SystemCode      types.ReportingSystemCode `gorm:"column:system_code"`
		SystemVersionID string                    `gorm:"column:system_version_id"`
		VersionLabel    string                    `gorm:"column:version_label"`
		TableID         string                    `gorm:"column:table_id"`
		TableCode       string                    `gorm:"column:table_code"`
		TableName       string                    `gorm:"column:table_name"`
		ItemID          string                    `gorm:"column:item_id"`
		ItemCode        string                    `gorm:"column:item_code"`
		ItemName        string                    `gorm:"column:item_name"`
		KnowledgeBaseID string                    `gorm:"column:knowledge_base_id"`
	}

	rankArgs := []interface{}{
		lowerQ, lowerQ,
		prefixPattern, likeEscapeChar, prefixPattern, likeEscapeChar,
		prefixPattern, likeEscapeChar, prefixPattern, likeEscapeChar,
		containsPattern, likeEscapeChar, containsPattern, likeEscapeChar,
		containsPattern, likeEscapeChar, containsPattern, likeEscapeChar,
		containsPattern, likeEscapeChar, containsPattern, likeEscapeChar, containsPattern, likeEscapeChar, containsPattern, likeEscapeChar,
	}

	var rows []searchRow
	if err := query.
		Order(gorm.Expr(rankExpr, rankArgs...)).
		Limit(limit).
		Scan(&rows).Error; err != nil {
		return nil, err
	}
	// If strict AND over multi-word natural language returned 0 rows, run a
	// relaxed OR fallback ranked by matched-token count so composite queries
	// (e.g. "票据贴现 交易单据") still surface the closest reporting items.
	if len(rows) == 0 && len(tokens) > 1 {
		orParts := make([]string, 0, len(tokens))
		orArgs := make([]interface{}, 0, len(tokens)*24)
		scoreParts := make([]string, 0, len(tokens))
		scoreArgs := make([]interface{}, 0, len(tokens)*24)
		for _, tok := range tokens {
			args := tokenArgs(tok)
			orParts = append(orParts, tokenPredicate)
			orArgs = append(orArgs, args...)
			scoreParts = append(scoreParts, "CASE WHEN "+tokenPredicate+" THEN 1 ELSE 0 END")
			scoreArgs = append(scoreArgs, args...)
		}
		relaxedOrder := "(" + strings.Join(scoreParts, " + ") + ") DESC, " + rankExpr
		relaxedOrderArgs := append(scoreArgs, rankArgs...)
		if err := buildBaseQuery().
			Where("("+strings.Join(orParts, " OR ")+")", orArgs...).
			Order(gorm.Expr(relaxedOrder, relaxedOrderArgs...)).
			Limit(limit).
			Scan(&rows).Error; err != nil {
			return nil, err
		}
	}
	if len(rows) == 0 {
		return []*types.ReportingItemSearchHit{}, nil
	}

	hitTableIDSet := make(map[string]struct{}, len(rows))
	hitTableIDs := make([]string, 0, len(rows))
	for _, row := range rows {
		if _, ok := hitTableIDSet[row.TableID]; !ok {
			hitTableIDSet[row.TableID] = struct{}{}
			hitTableIDs = append(hitTableIDs, row.TableID)
		}
	}

	type segMatchRow struct {
		ReportingTableID string `gorm:"column:reporting_table_id"`
		SegmentName      string `gorm:"column:segment_name"`
	}
	var segRows []segMatchRow
	if err := r.db.WithContext(ctx).
		Table("basis_segments bs").
		Select("bb.reporting_table_id AS reporting_table_id, bs.name AS segment_name").
		Joins("JOIN bank_bases bb ON bb.id = bs.bank_basis_id AND bb.deleted_at IS NULL").
		Where("bs.deleted_at IS NULL").
		Where("bb.knowledge_base_id IN ? AND bb.reporting_table_id IN ?", cleanedKBs, hitTableIDs).
		Order("bs.seq ASC, bs.name ASC").
		Scan(&segRows).Error; err != nil {
		return nil, err
	}

	matchedSegsByTable := make(map[string][]string)
	seenSegByTable := make(map[string]map[string]struct{})
	for _, sr := range segRows {
		lowerName := strings.ToLower(sr.SegmentName)
		matched := false
		for _, tok := range tokens {
			if strings.Contains(lowerName, tok) {
				matched = true
				break
			}
		}
		if !matched {
			continue
		}
		if seenSegByTable[sr.ReportingTableID] == nil {
			seenSegByTable[sr.ReportingTableID] = make(map[string]struct{})
		}
		if _, dup := seenSegByTable[sr.ReportingTableID][sr.SegmentName]; dup {
			continue
		}
		seenSegByTable[sr.ReportingTableID][sr.SegmentName] = struct{}{}
		matchedSegsByTable[sr.ReportingTableID] = append(matchedSegsByTable[sr.ReportingTableID], sr.SegmentName)
	}

	hits := make([]*types.ReportingItemSearchHit, len(rows))
	for i, row := range rows {
		hits[i] = &types.ReportingItemSearchHit{
			SystemCode:          row.SystemCode,
			SystemVersionID:     row.SystemVersionID,
			VersionLabel:        row.VersionLabel,
			TableID:             row.TableID,
			TableCode:           row.TableCode,
			TableName:           row.TableName,
			ItemID:              row.ItemID,
			ItemCode:            row.ItemCode,
			ItemName:            row.ItemName,
			KnowledgeBaseID:     row.KnowledgeBaseID,
			MatchedSegmentNames: matchedSegsByTable[row.TableID],
		}
	}
	return hits, nil
}

func (r *reportingBasisRepository) SearchSegments(
	ctx context.Context,
	kbIDs []string,
	q string,
	limit int,
) ([]*types.BasisSegmentSearchHit, error) {
	cleanedKBs := dedupeStrings(kbIDs)
	trimmed := strings.TrimSpace(q)
	if len(cleanedKBs) == 0 || trimmed == "" {
		return []*types.BasisSegmentSearchHit{}, nil
	}
	limit = clampBasisSearchLimit(limit)
	tokens := tokenizeBasisSearch(trimmed)
	if len(tokens) == 0 {
		return []*types.BasisSegmentSearchHit{}, nil
	}

	query := r.db.WithContext(ctx).
		Table("basis_segments bs").
		Select(`
			bs.id AS segment_id,
			bs.name AS segment_name,
			bb.id AS bank_basis_id,
			bb.version_no AS bank_basis_version,
			bb.status AS bank_basis_status,
			bb.reporting_table_id AS reporting_table_id,
			COALESCE(rt.code, '') AS table_code,
			COALESCE(rt.name, '') AS table_name,
			bs.knowledge_base_id AS knowledge_base_id
		`).
		Joins("JOIN bank_bases bb ON bb.id = bs.bank_basis_id AND bb.deleted_at IS NULL").
		Joins("LEFT JOIN reporting_tables rt ON rt.id = bb.reporting_table_id AND rt.deleted_at IS NULL").
		Where("bs.deleted_at IS NULL").
		Where("bs.knowledge_base_id IN ?", cleanedKBs)

	for _, tok := range tokens {
		pattern := "%" + escapeLikeKeyword(tok) + "%"
		query = query.Where(
			`(LOWER(bs.name) LIKE ? ESCAPE ?
				OR LOWER(COALESCE(bs.source_systems, '')) LIKE ? ESCAPE ?
				OR LOWER(COALESCE(bs.collection_scope, '')) LIKE ? ESCAPE ?
				OR LOWER(COALESCE(bs.business_rules, '')) LIKE ? ESCAPE ?)`,
			pattern, likeEscapeChar,
			pattern, likeEscapeChar,
			pattern, likeEscapeChar,
			pattern, likeEscapeChar,
		)
	}

	lowerQ := strings.ToLower(trimmed)
	escapedQ := escapeLikeKeyword(lowerQ)
	prefixPattern := escapedQ + "%"
	containsPattern := "%" + escapedQ + "%"

	rankExpr := `CASE
		WHEN LOWER(bs.name) = ? THEN 0
		WHEN LOWER(bs.name) LIKE ? ESCAPE ? THEN 1
		WHEN LOWER(bs.name) LIKE ? ESCAPE ? THEN 2
		ELSE 3
	END ASC, bb.version_no DESC, bs.seq ASC, bs.id ASC`

	var hits []*types.BasisSegmentSearchHit
	if err := query.
		Order(gorm.Expr(rankExpr,
			lowerQ,
			prefixPattern, likeEscapeChar,
			containsPattern, likeEscapeChar,
		)).
		Limit(limit).
		Scan(&hits).Error; err != nil {
		return nil, err
	}
	if hits == nil {
		hits = []*types.BasisSegmentSearchHit{}
	}
	return hits, nil
}

// --- FormatProfile & ImportJob CRUD ---

func (r *reportingBasisRepository) FindFormatProfilesByFingerprint(
	ctx context.Context,
	tenantID uint64,
	fp string,
) ([]*types.BasisFormatProfile, error) {
	fp = strings.TrimSpace(fp)
	if fp == "" {
		return []*types.BasisFormatProfile{}, nil
	}
	var profiles []*types.BasisFormatProfile
	if err := r.db.WithContext(ctx).
		Where("tenant_id = ? AND fingerprint = ?", tenantID, fp).
		Order("use_count DESC, updated_at DESC, id ASC").
		Find(&profiles).Error; err != nil {
		return nil, err
	}
	return profiles, nil
}

func (r *reportingBasisRepository) UpsertFormatProfile(
	ctx context.Context,
	profile *types.BasisFormatProfile,
) error {
	if profile == nil {
		return errors.New("basis format profile is required")
	}
	profile.Name = strings.TrimSpace(profile.Name)
	profile.Fingerprint = strings.TrimSpace(profile.Fingerprint)
	if profile.Name == "" || profile.Fingerprint == "" {
		return errors.New("name and fingerprint are required")
	}
	if profile.Plan == nil {
		profile.Plan = types.JSONObjectMap{}
	}

	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		now := time.Now().UTC()
		if id := strings.TrimSpace(profile.ID); id != "" {
			var existing types.BasisFormatProfile
			err := tx.Unscoped().Where("id = ?", id).First(&existing).Error
			if err == nil {
				profile.CreatedAt = existing.CreatedAt
				profile.UpdatedAt = now
				return tx.Unscoped().
					Model(&types.BasisFormatProfile{}).
					Where("id = ?", existing.ID).
					Updates(map[string]any{
						"tenant_id":   profile.TenantID,
						"name":        profile.Name,
						"fingerprint": profile.Fingerprint,
						"plan":        profile.Plan,
						"use_count":   profile.UseCount,
						"updated_at":  now,
						"deleted_at":  nil,
					}).Error
			}
			if !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}
		} else {
			profile.ID = uuid.NewString()
		}

		if profile.CreatedAt.IsZero() {
			profile.CreatedAt = now
		}
		profile.UpdatedAt = now
		return tx.Create(profile).Error
	})
}

func (r *reportingBasisRepository) IncrementProfileUseCount(
	ctx context.Context,
	id string,
) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return ErrBasisFormatProfileNotFound
	}
	res := r.db.WithContext(ctx).
		Model(&types.BasisFormatProfile{}).
		Where("id = ?", id).
		Updates(map[string]any{
			"use_count":  gorm.Expr("use_count + 1"),
			"updated_at": time.Now().UTC(),
		})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrBasisFormatProfileNotFound
	}
	return nil
}

func (r *reportingBasisRepository) CreateImportJob(
	ctx context.Context,
	job *types.BasisImportJob,
) error {
	if job == nil {
		return errors.New("basis import job is required")
	}
	job.KnowledgeBaseID = strings.TrimSpace(job.KnowledgeBaseID)
	if job.KnowledgeBaseID == "" {
		return errors.New("knowledge_base_id is required")
	}
	if !job.Source.IsValid() {
		return fmt.Errorf("invalid import source %q", job.Source)
	}
	if !job.Target.IsValid() {
		return fmt.Errorf("invalid import target %q", job.Target)
	}
	if job.Status == "" {
		job.Status = types.BasisImportStatusAnalyzing
	}
	if !job.Status.IsValid() {
		return fmt.Errorf("invalid import status %q", job.Status)
	}

	now := time.Now().UTC()
	if strings.TrimSpace(job.ID) == "" {
		job.ID = uuid.NewString()
	}
	if job.CreatedAt.IsZero() {
		job.CreatedAt = now
	}
	job.UpdatedAt = now
	return r.db.WithContext(ctx).Create(job).Error
}

func (r *reportingBasisRepository) GetImportJob(
	ctx context.Context,
	id string,
) (*types.BasisImportJob, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, ErrBasisImportJobNotFound
	}
	var job types.BasisImportJob
	err := r.db.WithContext(ctx).Where("id = ?", id).First(&job).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrBasisImportJobNotFound
	}
	if err != nil {
		return nil, err
	}
	return &job, nil
}

func (r *reportingBasisRepository) UpdateImportJob(
	ctx context.Context,
	job *types.BasisImportJob,
) error {
	if job == nil {
		return errors.New("basis import job is required")
	}
	job.ID = strings.TrimSpace(job.ID)
	if job.ID == "" {
		return ErrBasisImportJobNotFound
	}
	if !job.Status.IsValid() {
		return fmt.Errorf("invalid import status %q", job.Status)
	}

	now := time.Now().UTC()
	res := r.db.WithContext(ctx).
		Model(&types.BasisImportJob{}).
		Where("id = ?", job.ID).
		Updates(map[string]any{
			"status":          job.Status,
			"knowledge_id":    job.KnowledgeID,
			"file_path":       job.FilePath,
			"plan":            job.Plan,
			"preview":         job.Preview,
			"deidentify_hits": job.DeidentifyHits,
			"profile_id":      job.ProfileID,
			"error":           job.Error,
			"updated_at":      now,
		})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrBasisImportJobNotFound
	}
	job.UpdatedAt = now
	return nil
}

func (r *reportingBasisRepository) ListImportJobs(
	ctx context.Context,
	kbID string,
	limit int,
) ([]*types.BasisImportJob, error) {
	kbID = strings.TrimSpace(kbID)
	if kbID == "" {
		return []*types.BasisImportJob{}, nil
	}
	if limit <= 0 {
		limit = defaultImportJobsLimit
	}
	var jobs []*types.BasisImportJob
	if err := r.db.WithContext(ctx).
		Where("knowledge_base_id = ?", kbID).
		Order("created_at DESC, id ASC").
		Limit(limit).
		Find(&jobs).Error; err != nil {
		return nil, err
	}
	return jobs, nil
}

// --- Confidential Source Bank (ADR-0009) ---

func (r *reportingBasisRepository) GetSourceBank(
	ctx context.Context,
	kbID string,
) (*types.SpaceSourceBank, error) {
	kbID = strings.TrimSpace(kbID)
	if kbID == "" {
		return nil, ErrSpaceSourceBankNotFound
	}
	var sb types.SpaceSourceBank
	err := r.db.WithContext(ctx).Where("knowledge_base_id = ?", kbID).First(&sb).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrSpaceSourceBankNotFound
	}
	if err != nil {
		return nil, err
	}
	return &sb, nil
}

func (r *reportingBasisRepository) UpsertSourceBank(
	ctx context.Context,
	sb *types.SpaceSourceBank,
) error {
	if sb == nil {
		return errors.New("space source bank is required")
	}
	sb.KnowledgeBaseID = strings.TrimSpace(sb.KnowledgeBaseID)
	sb.RealName = strings.TrimSpace(sb.RealName)
	if sb.KnowledgeBaseID == "" || sb.RealName == "" {
		return errors.New("knowledge_base_id and real_name are required")
	}
	sb.Aliases = types.StringSliceJSON(dedupeStrings([]string(sb.Aliases)))

	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		now := time.Now().UTC()
		var existing types.SpaceSourceBank
		err := tx.Where("knowledge_base_id = ?", sb.KnowledgeBaseID).First(&existing).Error
		if err == nil {
			sb.CreatedAt = existing.CreatedAt
			sb.UpdatedAt = now
			return tx.Model(&types.SpaceSourceBank{}).
				Where("knowledge_base_id = ?", existing.KnowledgeBaseID).
				Updates(map[string]any{
					"tenant_id":  sb.TenantID,
					"real_name":  sb.RealName,
					"aliases":    sb.Aliases,
					"updated_at": now,
				}).Error
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}

		if sb.CreatedAt.IsZero() {
			sb.CreatedAt = now
		}
		sb.UpdatedAt = now
		return tx.Create(sb).Error
	})
}

func (r *reportingBasisRepository) ListAllBankNames(
	ctx context.Context,
	tenantID uint64,
) ([]string, error) {
	var rows []*types.SpaceSourceBank
	if err := r.db.WithContext(ctx).
		Where("tenant_id = ?", tenantID).
		Order("knowledge_base_id ASC").
		Find(&rows).Error; err != nil {
		return nil, err
	}
	seen := make(map[string]struct{})
	names := make([]string, 0, len(rows)*2)
	add := func(s string) {
		trimmed := strings.TrimSpace(s)
		if trimmed == "" {
			return
		}
		if _, ok := seen[trimmed]; ok {
			return
		}
		seen[trimmed] = struct{}{}
		names = append(names, trimmed)
	}
	for _, row := range rows {
		add(row.RealName)
		for _, alias := range row.Aliases {
			add(alias)
		}
	}
	sort.Strings(names)
	return names, nil
}
