package repository

import (
	"context"
	"sort"
	"strings"

	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/gorm"
)

const (
	defaultFastMetadataSearchLimit = 20
	maxFastMetadataSearchLimit     = 50
	maxMetadataSearchTokens        = 5
)

// FastMetadataSearch executes Mivo's Everything-style sub-20ms metadata search
// directly in PostgreSQL (ADR-0003), matching filename substring, title,
// extension (file_type), folder path, attached Tag name, full Chinese pinyin,
// and pinyin initials while pre-filtering strictly to authorized Space scopes.
func (r *knowledgeRepository) FastMetadataSearch(
	ctx context.Context,
	scopes []types.KnowledgeSearchScope,
	keyword string,
	limit int,
	fileTypes []string,
) ([]*types.Knowledge, bool, error) {
	trimmed := strings.TrimSpace(keyword)
	if len(scopes) == 0 || trimmed == "" {
		return nil, false, nil
	}
	if limit <= 0 {
		limit = defaultFastMetadataSearchLimit
	}
	if limit > maxFastMetadataSearchLimit {
		limit = maxFastMetadataSearchLimit
	}

	type fastSearchRow struct {
		types.Knowledge
		KnowledgeBaseName string          `gorm:"column:knowledge_base_name"`
		SpaceType         types.SpaceType `gorm:"column:space_type"`
	}

	query := r.db.WithContext(ctx).
		Table("knowledges").
		Select("knowledges.*, knowledge_bases.name AS knowledge_base_name, knowledge_bases.space_type AS space_type").
		Joins("JOIN knowledge_bases ON knowledge_bases.id = knowledges.knowledge_base_id AND knowledge_bases.tenant_id = knowledges.tenant_id").
		Where("knowledge_bases.deleted_at IS NULL").
		Where("knowledge_bases.type = ?", types.KnowledgeBaseTypeDocument).
		Where("knowledges.deleted_at IS NULL").
		Where("knowledges.parse_status <> ?", types.ParseStatusDeleting)

	query = applyKnowledgeSearchScopes(query, scopes)
	query = applyMetadataSearchKeyword(query, trimmed)
	query = applyFileTypeFilter(query, fileTypes)

	lowerQ := strings.ToLower(trimmed)
	escapedQ := escapeLikeKeyword(lowerQ)
	prefixPattern := escapedQ + "%"
	containsPattern := "%" + escapedQ + "%"
	rankExpr := `CASE
		WHEN LOWER(knowledges.file_name) = ? OR LOWER(knowledges.title) = ? THEN 0
		WHEN LOWER(knowledges.file_name) LIKE ? ESCAPE '\' OR LOWER(knowledges.title) LIKE ? ESCAPE '\' THEN 1
		WHEN LOWER(knowledges.pinyin_initials) LIKE ? ESCAPE '\' OR LOWER(knowledges.pinyin) LIKE ? ESCAPE '\' THEN 2
		WHEN LOWER(knowledges.file_name) LIKE ? ESCAPE '\' OR LOWER(knowledges.title) LIKE ? ESCAPE '\' THEN 3
		WHEN LOWER(knowledges.pinyin_initials) LIKE ? ESCAPE '\' OR LOWER(knowledges.pinyin) LIKE ? ESCAPE '\' THEN 4
		ELSE 5
	END ASC, knowledges.updated_at DESC`

	var rows []fastSearchRow
	err := query.
		Order(gorm.Expr(rankExpr,
			lowerQ, lowerQ,
			prefixPattern, prefixPattern,
			prefixPattern, prefixPattern,
			containsPattern, containsPattern,
			containsPattern, containsPattern,
		)).
		Limit(limit + 1).
		Scan(&rows).Error
	if err != nil {
		return nil, false, err
	}

	hasMore := len(rows) > limit
	if hasMore {
		rows = rows[:limit]
	}

	hits := make([]*types.Knowledge, len(rows))
	ids := make([]string, len(rows))
	for i, row := range rows {
		k := row.Knowledge
		k.KnowledgeBaseName = row.KnowledgeBaseName
		k.SpaceType = row.SpaceType
		hits[i] = &k
		ids[i] = k.ID
	}

	if len(ids) > 0 {
		if tagMap, tagErr := r.GetKnowledgeTags(ctx, ids); tagErr == nil {
			for _, hit := range hits {
				if tags, ok := tagMap[hit.ID]; ok {
					hit.Tags = tags
				}
			}
		}
	}

	return hits, hasMore, nil
}

// applyKnowledgeSearchScopes restricts a knowledges query to the exact
// (tenant_id, knowledge_base_id) pairs grouped by tenant so PostgreSQL uses the
// composite B-tree index cleanly and SQLite behaves identically.
func applyKnowledgeSearchScopes(query *gorm.DB, scopes []types.KnowledgeSearchScope) *gorm.DB {
	byTenant := make(map[uint64][]string)
	seen := make(map[uint64]map[string]struct{})
	for _, s := range scopes {
		if s.TenantID == 0 || s.KBID == "" {
			continue
		}
		if seen[s.TenantID] == nil {
			seen[s.TenantID] = make(map[string]struct{})
		}
		if _, dup := seen[s.TenantID][s.KBID]; dup {
			continue
		}
		seen[s.TenantID][s.KBID] = struct{}{}
		byTenant[s.TenantID] = append(byTenant[s.TenantID], s.KBID)
	}
	if len(byTenant) == 0 {
		return query.Where("1 = 0")
	}

	tenantIDs := make([]uint64, 0, len(byTenant))
	for tid := range byTenant {
		tenantIDs = append(tenantIDs, tid)
	}
	sort.Slice(tenantIDs, func(i, j int) bool { return tenantIDs[i] < tenantIDs[j] })

	if len(tenantIDs) == 1 {
		tid := tenantIDs[0]
		return query.Where("knowledges.tenant_id = ? AND knowledges.knowledge_base_id IN ?", tid, byTenant[tid])
	}

	clauses := make([]string, 0, len(tenantIDs))
	args := make([]interface{}, 0, len(tenantIDs)*2)
	for _, tid := range tenantIDs {
		clauses = append(clauses, "(knowledges.tenant_id = ? AND knowledges.knowledge_base_id IN ?)")
		args = append(args, tid, byTenant[tid])
	}
	return query.Where("("+strings.Join(clauses, " OR ")+")", args...)
}

// applyMetadataSearchKeyword requires every whitespace-separated token (up to 5)
// to match at least one indexed metadata column or attached Tag name.
func applyMetadataSearchKeyword(query *gorm.DB, keyword string) *gorm.DB {
	tokens := strings.Fields(strings.ToLower(strings.TrimSpace(keyword)))
	if len(tokens) == 0 {
		return query
	}
	if len(tokens) > maxMetadataSearchTokens {
		tokens = tokens[:maxMetadataSearchTokens]
	}

	for _, tok := range tokens {
		escaped := escapeLikeKeyword(tok)
		pattern := "%" + escaped + "%"
		extToken := strings.TrimPrefix(tok, ".")
		extPattern := "%" + escapeLikeKeyword(extToken) + "%"

		query = query.Where(
			`(LOWER(knowledges.file_name) LIKE ? ESCAPE ?
				OR LOWER(knowledges.title) LIKE ? ESCAPE ?
				OR LOWER(knowledges.file_type) = ?
				OR LOWER(knowledges.file_type) LIKE ? ESCAPE ?
				OR LOWER(knowledges.folder_path) LIKE ? ESCAPE ?
				OR LOWER(knowledges.pinyin) LIKE ? ESCAPE ?
				OR LOWER(knowledges.pinyin_initials) LIKE ? ESCAPE ?
				OR EXISTS (
					SELECT 1
					FROM knowledge_tag_relations ktr
					JOIN knowledge_tags kt ON kt.id = ktr.tag_id
					WHERE ktr.knowledge_id = knowledges.id
					  AND kt.tenant_id = knowledges.tenant_id
					  AND LOWER(kt.name) LIKE ? ESCAPE ?
				))`,
			pattern, likeEscapeChar,
			pattern, likeEscapeChar,
			extToken,
			extPattern, likeEscapeChar,
			pattern, likeEscapeChar,
			pattern, likeEscapeChar,
			pattern, likeEscapeChar,
			pattern, likeEscapeChar,
		)
	}
	return query
}

func applyFileTypeFilter(query *gorm.DB, fileTypes []string) *gorm.DB {
	if len(fileTypes) == 0 {
		return query
	}
	seen := make(map[string]bool)
	var uniquePatterns []string
	includeURL := false
	for _, ft := range fileTypes {
		ft = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(ft), "."))
		if ft == "" {
			continue
		}
		if ft == "url" || ft == "html" {
			includeURL = true
			continue
		}
		pattern := "%." + ft
		if !seen[pattern] {
			seen[pattern] = true
			uniquePatterns = append(uniquePatterns, pattern)
		}
		var aliases []string
		switch ft {
		case "xlsx":
			aliases = []string{"%.xls"}
		case "xls":
			aliases = []string{"%.xlsx"}
		case "docx":
			aliases = []string{"%.doc"}
		case "doc":
			aliases = []string{"%.docx"}
		case "jpg":
			aliases = []string{"%.jpeg", "%.png"}
		case "jpeg":
			aliases = []string{"%.jpg", "%.png"}
		case "png":
			aliases = []string{"%.jpg", "%.jpeg"}
		}
		for _, alias := range aliases {
			if !seen[alias] {
				seen[alias] = true
				uniquePatterns = append(uniquePatterns, alias)
			}
		}
	}
	var orConditions []string
	var ftArgs []interface{}
	for _, p := range uniquePatterns {
		orConditions = append(orConditions, "LOWER(knowledges.file_name) LIKE ?")
		ftArgs = append(ftArgs, p)
	}
	if includeURL {
		orConditions = append(orConditions, "knowledges.type = ?")
		ftArgs = append(ftArgs, "url")
	}
	if len(orConditions) > 0 {
		query = query.Where("("+strings.Join(orConditions, " OR ")+")", ftArgs...)
	}
	return query
}
