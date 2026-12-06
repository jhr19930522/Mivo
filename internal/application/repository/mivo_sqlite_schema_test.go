package repository

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/testutil/mivosqlite"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

type mivoModelSpec struct {
	table string
	model any
}

var mivoCoreModels = []mivoModelSpec{
	{table: "knowledge_bases", model: &types.KnowledgeBase{}},
	{table: "knowledges", model: &types.Knowledge{}},
	{table: "space_members", model: &types.SpaceMember{}},
	{table: "member_api_keys", model: &types.MemberAPIKey{}},
	{table: "global_tag_dictionary", model: &types.GlobalTagDictionaryEntry{}},
	{table: "knowledge_tags", model: &types.KnowledgeTag{}},
	{table: "knowledge_tag_relations", model: &types.KnowledgeTagRelation{}},
	{table: "chunks", model: &types.Chunk{}},
	{table: "regulation_clauses", model: &types.RegulationClause{}},
	{table: "supersede_candidates", model: &types.SupersedeCandidate{}},
	{table: "clause_relations", model: &types.ClauseRelation{}},
	{table: "citation_corrections", model: &types.CitationCorrection{}},
	{table: "training_samples", model: &types.TrainingSample{}},
	{table: "golden_items", model: &types.GoldenItem{}},
	{table: "training_exports", model: &types.TrainingExport{}},
	{table: "model_versions", model: &types.ModelVersion{}},
}

func sqliteTableColumns(t *testing.T, db *gorm.DB, table string) map[string]bool {
	t.Helper()
	type pragmaColumn struct {
		Name string `gorm:"column:name"`
	}
	var cols []pragmaColumn
	require.NoError(t, db.Raw("PRAGMA table_info("+table+")").Scan(&cols).Error)
	set := make(map[string]bool, len(cols))
	for _, c := range cols {
		set[strings.ToLower(c.Name)] = true
	}
	return set
}

func gormModelColumns(t *testing.T, db *gorm.DB, model any) map[string]bool {
	t.Helper()
	parsed, err := schema.Parse(model, &sync.Map{}, db.NamingStrategy)
	require.NoError(t, err)
	set := make(map[string]bool, len(parsed.Fields))
	for _, f := range parsed.Fields {
		if f.DBName == "" {
			continue
		}
		if !f.Readable && !f.Creatable && !f.Updatable {
			continue
		}
		set[strings.ToLower(f.DBName)] = true
	}
	return set
}

func findRepoRootForSchemaTest(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	require.NoError(t, err)
	for {
		if _, statErr := os.Stat(filepath.Join(dir, "go.mod")); statErr == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("could not locate repository root (go.mod)")
		}
		dir = parent
	}
}

// TestMivoSQLiteSchemaCoversAllGORMModelColumns guarantees that every persisted
// GORM column on Mivo's core models exists in the shared SQLite test DDL and
// round-trips cleanly via GORM Create + First. Adding a column to a model
// without updating internal/testutil/mivosqlite/schema.go fails immediately.
func TestMivoSQLiteSchemaCoversAllGORMModelColumns(t *testing.T) {
	db := mivosqlite.OpenInMemoryDB(t)

	for _, spec := range mivoCoreModels {
		t.Run(spec.table, func(t *testing.T) {
			ddlCols := sqliteTableColumns(t, db, spec.table)
			require.NotEmpty(t, ddlCols, "table %q missing from mivosqlite.CoreDDLs", spec.table)

			modelCols := gormModelColumns(t, db, spec.model)
			var missing []string
			for col := range modelCols {
				if !ddlCols[col] {
					missing = append(missing, col)
				}
			}
			sort.Strings(missing)
			assert.Empty(
				t,
				missing,
				"mivosqlite DDL for %q is missing GORM model column(s): %v; update internal/testutil/mivosqlite/schema.go",
				spec.table,
				missing,
			)
		})
	}

	// Verify live GORM Create + First round-trip for every core model against the shared DDL.
	now := time.Now().UTC().Truncate(time.Second)
	kb := &types.KnowledgeBase{
		ID:                 uuid.NewString(),
		Name:               "Engineering",
		Type:               types.KnowledgeBaseTypeDocument,
		SpaceType:          types.SpaceTypeDepartmentProject,
		ExternalAPIEnabled: true,
		IndexScheduleMode:  types.IndexScheduleModeCron,
		IndexCronExpr:      "0 2 * * *",
		TenantID:           1,
		CreatorID:          "alice",
		EmbeddingModelID:   "mivo-bge-m3-1024",
		SummaryModelID:     "summary-model",
		RegulationConfig:   &types.RegulationConfig{Enabled: true},
		CreatedAt:          now,
		UpdatedAt:          now,
	}
	require.NoError(t, db.Create(kb).Error)
	var gotKB types.KnowledgeBase
	require.NoError(t, db.First(&gotKB, "id = ?", kb.ID).Error)
	assert.Equal(t, kb.SpaceType, gotKB.SpaceType)
	assert.True(t, gotKB.ExternalAPIEnabled)
	assert.Equal(t, kb.IndexScheduleMode, gotKB.IndexScheduleMode)
	assert.Equal(t, kb.IndexCronExpr, gotKB.IndexCronExpr)
	assert.True(t, gotKB.IsRegulationModeEnabled())

	effectiveDate := time.Date(2024, 5, 1, 0, 0, 0, 0, time.UTC)
	effStatus := types.EffectivenessEffective
	effSource := types.EffectivenessSourceManual
	doc := &types.Knowledge{
		ID:                   uuid.NewString(),
		TenantID:             1,
		KnowledgeBaseID:      kb.ID,
		CreatorID:            "alice",
		Type:                 "file",
		Title:                "招聘制度.pdf",
		FileName:             "招聘制度.pdf",
		FolderPath:           "人事/制度",
		Pinyin:               "zhaopinzhidu",
		PinyinInitials:       "zpzd",
		FileType:             "pdf",
		ParseStatus:          types.ParseStatusPendingIndex,
		EnableStatus:         "enabled",
		PreviewPDFPath:       "minio://mivo/preview/1.pdf",
		PreviewStatus:        types.PreviewStatusReady,
		DocNumber:            "银发〔2024〕1号",
		IssuingAuthority:     "中国人民银行",
		EffectiveDate:        &effectiveDate,
		EffectivenessStatus:  &effStatus,
		EffectivenessSource:  &effSource,
		BusinessLines:        types.StringSliceJSON{"零售", "信贷"},
		RegulationMetaSource: types.StringMapJSON{"doc_number": types.RegulationMetaSourceManual},
		CreatedAt:            now,
		UpdatedAt:            now,
	}
	require.NoError(t, db.Create(doc).Error)
	var gotDoc types.Knowledge
	require.NoError(t, db.First(&gotDoc, "id = ?", doc.ID).Error)
	assert.Equal(t, doc.PinyinInitials, gotDoc.PinyinInitials)
	assert.Equal(t, doc.PreviewStatus, gotDoc.PreviewStatus)
	assert.Equal(t, doc.DocNumber, gotDoc.DocNumber)
	assert.Equal(t, doc.IssuingAuthority, gotDoc.IssuingAuthority)
	require.NotNil(t, gotDoc.EffectivenessStatus)
	assert.Equal(t, types.EffectivenessEffective, *gotDoc.EffectivenessStatus)
	require.NotNil(t, gotDoc.EffectivenessSource)
	assert.Equal(t, types.EffectivenessSourceManual, *gotDoc.EffectivenessSource)
	assert.Equal(t, types.StringSliceJSON{"零售", "信贷"}, gotDoc.BusinessLines)
	assert.Equal(t, types.StringMapJSON{"doc_number": types.RegulationMetaSourceManual}, gotDoc.RegulationMetaSource)

	member := &types.SpaceMember{
		SpaceID:   kb.ID,
		UserID:    "alice",
		Role:      types.SpaceRoleSpaceAdmin,
		CreatedAt: now,
		UpdatedAt: now,
	}
	require.NoError(t, db.Create(member).Error)
	require.NotZero(t, member.ID)

	apiKey := &types.MemberAPIKey{
		TenantID:  1,
		UserID:    "alice",
		Name:      "CLI",
		KeyPrefix: "mvk_12345678",
		KeyHash:   strings.Repeat("a", 64),
		CreatedAt: now,
		UpdatedAt: now,
	}
	require.NoError(t, db.Create(apiKey).Error)
	require.NotZero(t, apiKey.ID)

	dictEntry := &types.GlobalTagDictionaryEntry{
		ID:        uuid.NewString(),
		Name:      "Architecture",
		Color:     "#1677ff",
		Category:  "Engineering",
		CreatedBy: "admin",
		CreatedAt: now,
		UpdatedAt: now,
	}
	require.NoError(t, db.Create(dictEntry).Error)

	tag := &types.KnowledgeTag{
		ID:              uuid.NewString(),
		TenantID:        1,
		KnowledgeBaseID: kb.ID,
		Name:            "Architecture",
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	require.NoError(t, db.Create(tag).Error)

	rel := &types.KnowledgeTagRelation{
		KnowledgeID: doc.ID,
		TagID:       tag.ID,
		Source:      types.TagSourceAI,
		CreatedAt:   now,
	}
	require.NoError(t, db.Create(rel).Error)

	chunk := &types.Chunk{
		ID:              uuid.NewString(),
		SeqID:           1,
		TenantID:        1,
		KnowledgeID:     doc.ID,
		KnowledgeBaseID: kb.ID,
		Content:         "第二十条 本办法适用于商业银行。",
		ChunkIndex:      0,
		IsEnabled:       true,
		ClauseKey:       "a20",
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	require.NoError(t, db.Create(chunk).Error)
	var gotChunk types.Chunk
	require.NoError(t, db.First(&gotChunk, "id = ?", chunk.ID).Error)
	assert.Equal(t, "a20", gotChunk.ClauseKey)

	regClause := &types.RegulationClause{
		ID:              uuid.NewString(),
		TenantID:        1,
		KnowledgeBaseID: kb.ID,
		KnowledgeID:     doc.ID,
		ClauseKey:       "a20",
		Label:           "第二十条",
		Breadcrumb:      "第一章 总则 > 第二十条",
		Ordinal:         1,
		ContentHash:     strings.Repeat("b", 64),
		ScenarioTags:    types.StringSliceJSON{"准入", "资本"},
		EnrichStatus:    types.RegulationClauseEnrichNone,
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	require.NoError(t, db.Create(regClause).Error)
	var gotClause types.RegulationClause
	require.NoError(t, db.First(&gotClause, "id = ?", regClause.ID).Error)
	assert.Equal(t, regClause.ClauseKey, gotClause.ClauseKey)
	assert.Equal(t, types.StringSliceJSON{"准入", "资本"}, gotClause.ScenarioTags)

	sim := float32(0.92)
	overlap := float32(0.75)
	cand := &types.SupersedeCandidate{
		ID:              uuid.NewString(),
		TenantID:        1,
		KnowledgeBaseID: kb.ID,
		NewKnowledgeID:  doc.ID,
		OldKnowledgeID:  uuid.NewString(),
		Kind:            types.SupersedeKindNewVersion,
		TitleSimilarity: &sim,
		ClauseOverlap:   &overlap,
		State:           types.SupersedeStatePending,
		CreatedAt:       now,
	}
	require.NoError(t, db.Create(cand).Error)
	var gotCand types.SupersedeCandidate
	require.NoError(t, db.First(&gotCand, "id = ?", cand.ID).Error)
	assert.Equal(t, types.SupersedeKindNewVersion, gotCand.Kind)
	assert.Equal(t, types.SupersedeStatePending, gotCand.State)

	dstKey := "a21"
	conf := float32(0.95)
	clauseRel := &types.ClauseRelation{
		ID:             uuid.NewString(),
		TenantID:       1,
		SrcKnowledgeID: doc.ID,
		SrcClauseKey:   "a20",
		DstKnowledgeID: &doc.ID,
		DstClauseKey:   &dstKey,
		RelationType:   types.ClauseRelationReferences,
		Extractor:      types.ClauseRelationExtractorRegex,
		Confidence:     &conf,
		Evidence:       "依照第二十一条规定",
		State:          types.ClauseRelationStateActive,
		CreatedAt:      now,
	}
	require.NoError(t, db.Create(clauseRel).Error)
	var gotClauseRel types.ClauseRelation
	require.NoError(t, db.First(&gotClauseRel, "id = ?", clauseRel.ID).Error)
	assert.Equal(t, types.ClauseRelationReferences, gotClauseRel.RelationType)
	assert.Equal(t, types.ClauseRelationExtractorRegex, gotClauseRel.Extractor)
	assert.Equal(t, types.ClauseRelationStateActive, gotClauseRel.State)

	wrongKey := "a10"
	correctKey := "a20"
	correction := &types.CitationCorrection{
		ID:                 uuid.NewString(),
		TenantID:           1,
		Query:              "风险参与如何计算资本占用",
		WrongKnowledgeID:   &doc.ID,
		WrongClauseKey:     &wrongKey,
		CorrectKnowledgeID: &doc.ID,
		CorrectClauseKey:   &correctKey,
		IsTrapCandidate:    true,
		CorrectedBy:        "alice",
		CreatedAt:          now,
	}
	require.NoError(t, db.Create(correction).Error)
	var gotCorrection types.CitationCorrection
	require.NoError(t, db.First(&gotCorrection, "id = ?", correction.ID).Error)
	assert.True(t, gotCorrection.IsTrapCandidate)
	assert.Equal(t, "alice", gotCorrection.CorrectedBy)

	sample := &types.TrainingSample{
		ID:                  uuid.NewString(),
		TenantID:            1,
		Query:               "商业银行资本充足率最低标准",
		PositiveKnowledgeID: doc.ID,
		PositiveClauseKey:   "a20",
		PositiveText:        "第二十条 商业银行资本充足率不得低于10.5%。",
		Negatives: types.TrainingNegativeList{
			{KnowledgeID: doc.ID, ClauseKey: "a10", Text: "第十条 拨备覆盖率要求", Origin: "mined"},
		},
		Origin:       types.TrainingSampleOriginCorrection,
		CorrectionID: &correction.ID,
		State:        types.TrainingSampleStateActive,
		CreatedAt:    now,
	}
	require.NoError(t, db.Create(sample).Error)
	var gotSample types.TrainingSample
	require.NoError(t, db.First(&gotSample, "id = ?", sample.ID).Error)
	assert.Equal(t, types.TrainingSampleOriginCorrection, gotSample.Origin)
	require.Len(t, gotSample.Negatives, 1)
	assert.Equal(t, "a10", gotSample.Negatives[0].ClauseKey)

	golden := &types.GoldenItem{
		ID:       uuid.NewString(),
		TenantID: 1,
		Query:    "风险参与是否属于信贷资产转让",
		Expected: types.ClauseRefList{
			{KnowledgeID: doc.ID, ClauseKey: "a20", Title: "第二十条"},
		},
		Distractors: types.ClauseRefList{
			{KnowledgeID: doc.ID, ClauseKey: "a10"},
		},
		IsTrap:    true,
		Origin:    types.GoldenItemOriginManual,
		CreatedBy: "admin",
		CreatedAt: now,
	}
	require.NoError(t, db.Create(golden).Error)
	var gotGolden types.GoldenItem
	require.NoError(t, db.First(&gotGolden, "id = ?", golden.ID).Error)
	assert.True(t, gotGolden.IsTrap)
	require.Len(t, gotGolden.Expected, 1)
	assert.Equal(t, "a20", gotGolden.Expected[0].ClauseKey)

	exp := &types.TrainingExport{
		ID:          uuid.NewString(),
		CreatedBy:   "admin",
		SampleCount: 1,
		Manifest: types.JSONObjectMap{
			"base_model":     "BAAI/bge-reranker-v2-m3",
			"schema_version": float64(1),
		},
		ObjectPath: "training-exports/export-1.zip",
		CreatedAt:  now,
	}
	require.NoError(t, db.Create(exp).Error)
	var gotExp types.TrainingExport
	require.NoError(t, db.First(&gotExp, "id = ?", exp.ID).Error)
	assert.Equal(t, 1, gotExp.SampleCount)
	assert.Equal(t, "BAAI/bge-reranker-v2-m3", gotExp.Manifest["base_model"])

	mv := &types.ModelVersion{
		ID:        uuid.NewString(),
		ModelRole: types.ModelRoleReranker,
		Version:   "reranker-v20261206-100000",
		SHA256:    strings.Repeat("c", 64),
		ExportID:  &exp.ID,
		State:     types.ModelVersionStateActive,
		EvalReport: &types.ModelEvalReportJSON{
			ActiveVersion:    "base",
			CandidateVersion: "reranker-v20261206-100000",
			ActiveMRR10:      0.70,
			CandidateMRR10:   0.85,
			GatePassed:       true,
			EvaluatedAt:      now,
		},
		ActivatedAt: &now,
		CreatedBy:   "admin",
		CreatedAt:   now,
	}
	require.NoError(t, db.Create(mv).Error)
	var gotMV types.ModelVersion
	require.NoError(t, db.First(&gotMV, "id = ?", mv.ID).Error)
	assert.Equal(t, types.ModelVersionStateActive, gotMV.State)
	require.NotNil(t, gotMV.EvalReport)
	assert.True(t, gotMV.EvalReport.GatePassed)
	assert.InDelta(t, 0.85, gotMV.EvalReport.CandidateMRR10, 1e-9)
}

var (
	reSQLDoBlock      = regexp.MustCompile(`(?is)DO\s+\$\$.*?END\s+\$\$\s*;`)
	reSQLBlockComment = regexp.MustCompile(`(?s)/\*.*?\*/`)
	reAlterTableStmt  = regexp.MustCompile(`(?is)ALTER\s+TABLE\s+(?:ONLY\s+)?([a-zA-Z_][a-zA-Z0-9_]*)\s+([^;]+);`)
	reAddColumnClause = regexp.MustCompile(`(?i)\bADD\s+(?:COLUMN\s+)?(?:IF\s+NOT\s+EXISTS\s+)?([a-zA-Z_][a-zA-Z0-9_]*)`)
	reCreateTableHead = regexp.MustCompile(`(?i)CREATE\s+TABLE\s+(?:IF\s+NOT\s+EXISTS\s+)?([a-zA-Z_][a-zA-Z0-9_]*)\s*\(`)
)

func stripSQLComments(sqlText string) string {
	noBlock := reSQLBlockComment.ReplaceAllString(sqlText, "")
	lines := strings.Split(noBlock, "\n")
	for i, line := range lines {
		if idx := strings.Index(line, "--"); idx >= 0 {
			lines[i] = line[:idx]
		}
	}
	cleaned := strings.Join(lines, "\n")
	return reSQLDoBlock.ReplaceAllString(cleaned, "")
}

func extractMigrationTableColumns(sqlText string) map[string][]string {
	cleaned := stripSQLComments(sqlText)
	out := map[string][]string{}
	seen := map[string]map[string]bool{}
	record := func(table, col string) {
		table = strings.ToLower(strings.TrimSpace(table))
		col = strings.ToLower(strings.TrimSpace(col))
		if table == "" || col == "" {
			return
		}
		if seen[table] == nil {
			seen[table] = map[string]bool{}
		}
		if !seen[table][col] {
			seen[table][col] = true
			out[table] = append(out[table], col)
		}
	}

	constraintKeywords := map[string]bool{
		"constraint": true,
		"primary":    true,
		"unique":     true,
		"check":      true,
		"foreign":    true,
		"exclude":    true,
	}

	// 1. Parse ALTER TABLE ... ADD COLUMN ... statements.
	for _, m := range reAlterTableStmt.FindAllStringSubmatch(cleaned, -1) {
		table := m[1]
		body := m[2]
		for _, add := range reAddColumnClause.FindAllStringSubmatch(body, -1) {
			col := strings.ToLower(add[1])
			if constraintKeywords[col] {
				continue
			}
			record(table, col)
		}
	}

	// 2. Parse CREATE TABLE (...) blocks with balanced parentheses.
	locs := reCreateTableHead.FindAllStringSubmatchIndex(cleaned, -1)
	for _, loc := range locs {
		table := cleaned[loc[2]:loc[3]]
		openIdx := loc[1] - 1
		depth := 0
		endIdx := -1
		for i := openIdx; i < len(cleaned); i++ {
			switch cleaned[i] {
			case '(':
				depth++
			case ')':
				depth--
				if depth == 0 {
					endIdx = i
				}
			}
			if endIdx >= 0 {
				break
			}
		}
		if endIdx <= openIdx {
			continue
		}
		body := cleaned[openIdx+1 : endIdx]
		for _, part := range splitTopLevelComma(body) {
			fields := strings.Fields(strings.TrimSpace(part))
			if len(fields) == 0 {
				continue
			}
			col := strings.ToLower(strings.Trim(fields[0], `"`))
			if constraintKeywords[col] {
				continue
			}
			record(table, col)
		}
	}

	return out
}

func splitTopLevelComma(s string) []string {
	var parts []string
	depth := 0
	start := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '(':
			depth++
		case ')':
			if depth > 0 {
				depth--
			}
		case ',':
			if depth == 0 {
				parts = append(parts, s[start:i])
				start = i + 1
			}
		}
	}
	if start < len(s) {
		parts = append(parts, s[start:])
	}
	return parts
}

// TestMivoSQLiteSchemaMatchesMivoMigrations parses Mivo's versioned migrations
// (000138–000143 and any future *_mivo_*.up.sql) and asserts that every table
// and column they introduce is present in BOTH the shared SQLite test DDL and
// the corresponding GORM model struct.
func TestMivoSQLiteSchemaMatchesMivoMigrations(t *testing.T) {
	repoRoot := findRepoRootForSchemaTest(t)
	migrationsDir := filepath.Join(repoRoot, "migrations", "versioned")
	matches, err := filepath.Glob(filepath.Join(migrationsDir, "*_mivo_*.up.sql"))
	require.NoError(t, err)
	sort.Strings(matches)

	// Confirm baseline Mivo migrations 000138..000145 are all inspected.
	requiredPrefixes := []string{"000138_", "000139_", "000140_", "000141_", "000142_", "000143_", "000144_", "000145_"}
	for _, prefix := range requiredPrefixes {
		found := false
		for _, p := range matches {
			if strings.HasPrefix(filepath.Base(p), prefix) {
				found = true
				break
			}
		}
		require.True(t, found, "expected Mivo migration with prefix %q in %s", prefix, migrationsDir)
	}

	db := mivosqlite.OpenInMemoryDB(t)
	modelsByTable := make(map[string]map[string]bool, len(mivoCoreModels))
	for _, spec := range mivoCoreModels {
		modelsByTable[spec.table] = gormModelColumns(t, db, spec.model)
	}

	for _, migPath := range matches {
		base := filepath.Base(migPath)
		raw, readErr := os.ReadFile(migPath)
		require.NoError(t, readErr)

		extracted := extractMigrationTableColumns(string(raw))
		require.NotEmpty(t, extracted, "migration %s produced zero parsed table/column declarations", base)

		for table, cols := range extracted {
			ddlCols := sqliteTableColumns(t, db, table)
			require.NotEmpty(
				t,
				ddlCols,
				"migration %s references table %q which is missing from internal/testutil/mivosqlite/schema.go",
				base,
				table,
			)
			modelCols, hasModel := modelsByTable[table]
			require.True(
				t,
				hasModel,
				"migration %s introduces table %q which is not registered in mivoCoreModels",
				base,
				table,
			)

			for _, col := range cols {
				assert.True(
					t,
					ddlCols[col],
					"migration %s column %s.%s missing from internal/testutil/mivosqlite/schema.go",
					base,
					table,
					col,
				)
				assert.True(
					t,
					modelCols[col],
					"migration %s column %s.%s missing from GORM model for %s",
					base,
					table,
					col,
					table,
				)
			}
		}
	}
}

var reInlineMivoCreateTable = regexp.MustCompile(
	`(?i)CREATE\s+TABLE\s+(?:IF\s+NOT\s+EXISTS\s+)?(knowledge_bases|knowledges|space_members|member_api_keys|global_tag_dictionary|knowledge_tag_relations|regulation_clauses|supersede_candidates|clause_relations|citation_corrections|training_samples|golden_items|training_exports|model_versions)\s*\(`,
)

// TestMivoSQLiteNoDuplicateHandwrittenTestDDLs prevents handwritten SQLite DDL
// copies for Mivo core tables from re-appearing across repository/handler tests
// (PostgreSQL-only integration test fixtures using TIMESTAMPTZ/JSONB are excluded).
func TestMivoSQLiteNoDuplicateHandwrittenTestDDLs(t *testing.T) {
	repoRoot := findRepoRootForSchemaTest(t)
	dirs := []string{
		filepath.Join(repoRoot, "internal", "application", "repository"),
		filepath.Join(repoRoot, "internal", "handler"),
	}

	var violations []string
	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		require.NoError(t, err)
		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), "_test.go") {
				continue
			}
			fullPath := filepath.Join(dir, entry.Name())
			raw, readErr := os.ReadFile(fullPath)
			require.NoError(t, readErr)
			content := string(raw)

			locs := reInlineMivoCreateTable.FindAllStringSubmatchIndex(content, -1)
			for _, loc := range locs {
				// Inspect the surrounding DDL snippet up to 2000 bytes; allow
				// PostgreSQL-specific migration tests (JSONB / TIMESTAMPTZ).
				end := loc[1] + 2000
				if end > len(content) {
					end = len(content)
				}
				snippet := content[loc[0]:end]
				if strings.Contains(snippet, "TIMESTAMPTZ") || strings.Contains(snippet, "JSONB") {
					continue
				}
				table := content[loc[2]:loc[3]]
				rel, _ := filepath.Rel(repoRoot, fullPath)
				violations = append(violations, filepath.ToSlash(rel)+": inline SQLite CREATE TABLE "+table+" (use internal/testutil/mivosqlite)")
			}
		}
	}
	assert.Empty(t, violations, "found duplicated handwritten SQLite DDLs for Mivo core tables:\n%s", strings.Join(violations, "\n"))
}
