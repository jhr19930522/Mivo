package basis

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"strings"
	"sync"
	"testing"

	"github.com/Tencent/WeKnora/internal/anonymize"
	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/basisimport"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/testutil/mivosqlite"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
	"github.com/xuri/excelize/v2"
)

// --- Synthetic test doubles for BasisImportService ---

type importTestChatModel struct {
	mu           sync.Mutex
	calls        int
	prompts      []string
	response     string
	finishReason string
	responseErr  error
	handler      func(callIdx int, messages []chat.Message, opts *chat.ChatOptions) (*types.ChatResponse, error)
}

func (m *importTestChatModel) Chat(_ context.Context, messages []chat.Message, opts *chat.ChatOptions) (*types.ChatResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls++
	callIdx := m.calls
	var joined strings.Builder
	for _, msg := range messages {
		joined.WriteString(msg.Role)
		joined.WriteString(": ")
		joined.WriteString(msg.Content)
		joined.WriteByte('\n')
	}
	m.prompts = append(m.prompts, joined.String())
	if m.handler != nil {
		return m.handler(callIdx, messages, opts)
	}
	if m.responseErr != nil {
		return nil, m.responseErr
	}
	return &types.ChatResponse{Content: m.response, FinishReason: m.finishReason}, nil
}

func (m *importTestChatModel) ChatStream(_ context.Context, _ []chat.Message, _ *chat.ChatOptions) (<-chan types.StreamResponse, error) {
	return nil, errors.New("not implemented")
}

func (m *importTestChatModel) GetModelName() string { return "mock-labeling-model" }
func (m *importTestChatModel) GetModelID() string   { return "model-label" }

func (m *importTestChatModel) callCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.calls
}

func (m *importTestChatModel) lastPrompt() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.prompts) == 0 {
		return ""
	}
	return m.prompts[len(m.prompts)-1]
}

type importTestModelService struct {
	interfaces.ModelService
	chatModel chat.Chat
}

func (m *importTestModelService) GetChatModel(_ context.Context, modelID string) (chat.Chat, error) {
	if m.chatModel == nil {
		return nil, fmt.Errorf("model %s not found", modelID)
	}
	return m.chatModel, nil
}

type importTestFileService struct {
	mu    sync.Mutex
	files map[string][]byte
	seq   int
}

func newImportTestFileService() *importTestFileService {
	return &importTestFileService{files: make(map[string][]byte)}
}

func (f *importTestFileService) CheckConnectivity(_ context.Context) error { return nil }
func (f *importTestFileService) SaveFile(_ context.Context, _ *multipart.FileHeader, _ uint64, _ string) (string, error) {
	return "", errors.New("not implemented")
}
func (f *importTestFileService) SaveBytes(_ context.Context, data []byte, tenantID uint64, fileName string, _ bool) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.seq++
	path := fmt.Sprintf("mem://t%d/%d/%s", tenantID, f.seq, fileName)
	cp := make([]byte, len(data))
	copy(cp, data)
	f.files[path] = cp
	return path, nil
}
func (f *importTestFileService) GetFile(_ context.Context, filePath string) (io.ReadCloser, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	data, ok := f.files[filePath]
	if !ok {
		return nil, fmt.Errorf("file not found: %s", filePath)
	}
	return io.NopCloser(bytes.NewReader(data)), nil
}
func (f *importTestFileService) GetFileURL(_ context.Context, filePath string) (string, error) {
	return filePath, nil
}
func (f *importTestFileService) DeleteFile(_ context.Context, filePath string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.files, filePath)
	return nil
}
func (f *importTestFileService) CopyFile(_ context.Context, srcPath string, tenantID uint64, knowledgeID string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	data, ok := f.files[srcPath]
	if !ok {
		return "", fmt.Errorf("file not found: %s", srcPath)
	}
	dst := fmt.Sprintf("mem://t%d/%s/copy", tenantID, knowledgeID)
	f.files[dst] = append([]byte(nil), data...)
	return dst, nil
}

type importTestKnowledgeService struct {
	interfaces.KnowledgeService
	files map[string]struct {
		name string
		data []byte
	}
}

func (k *importTestKnowledgeService) GetKnowledgeFile(_ context.Context, id string) (io.ReadCloser, string, error) {
	entry, ok := k.files[id]
	if !ok {
		return nil, "", fmt.Errorf("knowledge file not found: %s", id)
	}
	return io.NopCloser(bytes.NewReader(entry.data)), entry.name, nil
}

type importTestAnonymizeService struct {
	repo interfaces.ReportingBasisRepository
}

func (a *importTestAnonymizeService) Denylist(ctx context.Context) (*anonymize.Denylist, error) {
	tenantID, _ := types.TenantIDFromContext(ctx)
	names, err := a.repo.ListAllBankNames(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	return anonymize.NewDenylist(names), nil
}
func (a *importTestAnonymizeService) NewStreamFilter(ctx context.Context) (*anonymize.StreamFilter, error) {
	dl, err := a.Denylist(ctx)
	if err != nil {
		return nil, err
	}
	return anonymize.NewStreamFilter(dl), nil
}
func (a *importTestAnonymizeService) ScrubText(ctx context.Context, text string) string {
	dl, err := a.Denylist(ctx)
	if err != nil {
		return text
	}
	return dl.Filter(text)
}
func (a *importTestAnonymizeService) InvalidateTenant(_ uint64) {}

type importTestKBRepo struct {
	interfaces.KnowledgeBaseRepository
	kbs map[string]*types.KnowledgeBase
}

func (r *importTestKBRepo) GetKnowledgeBaseByID(_ context.Context, id string) (*types.KnowledgeBase, error) {
	kb, ok := r.kbs[id]
	if !ok {
		return nil, fmt.Errorf("kb not found: %s", id)
	}
	return kb, nil
}

func (r *importTestKBRepo) ListKnowledgeBasesByTenantID(_ context.Context, tenantID uint64) ([]*types.KnowledgeBase, error) {
	var out []*types.KnowledgeBase
	for _, kb := range r.kbs {
		if kb.TenantID == tenantID {
			out = append(out, kb)
		}
	}
	return out, nil
}

type importTestKnowledgeRepo struct {
	interfaces.KnowledgeRepository
	docs map[string]*types.Knowledge
}

func (r *importTestKnowledgeRepo) GetKnowledgeByIDOnly(_ context.Context, id string) (*types.Knowledge, error) {
	doc, ok := r.docs[id]
	if !ok {
		return nil, fmt.Errorf("knowledge not found: %s", id)
	}
	return doc, nil
}

// --- Synthetic workbook builders ---

func buildSyntheticBankWideXLSX(t *testing.T, variant string) []byte {
	t.Helper()
	f := excelize.NewFile()
	t.Cleanup(func() { _ = f.Close() })

	sheet := "对公信贷分户账"
	require.NoError(t, f.SetSheetName("Sheet1", sheet))
	require.NoError(t, f.SetCellValue(sheet, "A1", "示例银行对公信贷分户账业务口径-"+variant))
	require.NoError(t, f.MergeCell(sheet, "A1", "V1"))

	segs := []struct {
		startCol int
		name     string
		scope    string
		sys      string
	}{
		{8, "示例银行对公贷款", "表内一般对公贷款", "专属信贷核心"},
		{13, "票据贴现", "表内贴现业务", "票据业务系统"},
		{18, "贸易融资", "进口押汇业务", "国际结算系统"},
	}
	for _, seg := range segs {
		sc := basisimport.IndexToColLetter(seg.startCol)
		ec := basisimport.IndexToColLetter(seg.startCol + 4)
		require.NoError(t, f.SetCellValue(sheet, sc+"2", seg.name))
		require.NoError(t, f.MergeCell(sheet, sc+"2", ec+"2"))
		require.NoError(t, f.SetCellValue(sheet, sc+"3", seg.scope))
		require.NoError(t, f.MergeCell(sheet, sc+"3", ec+"3"))
	}

	leftHeaders := []string{"序号", "报送项名称", "报送项编码", "数据格式", "监管定义", "填报规则", "码值说明"}
	for c, h := range leftHeaders {
		require.NoError(t, f.SetCellValue(sheet, basisimport.IndexToColLetter(c+1)+"4", h))
	}
	subHeaders := []string{"源系统", "界面", "界面字段", "业务口径", "备注"}
	for _, seg := range segs {
		for off, h := range subHeaders {
			require.NoError(t, f.SetCellValue(sheet, basisimport.IndexToColLetter(seg.startCol+off)+"4", h))
		}
	}
	// Person column W ("对接人") that must be dropped before reaching the LLM and DB!
	require.NoError(t, f.SetCellValue(sheet, "W4", "对接人"))

	items := []struct {
		name, code, format, def, rule string
	}{
		{"银行机构代码", "YXJGDM", "C14", "金融机构编码", "按许可证号填报"},
		{"内部机构号", "NBJGH", "C30", "核算机构号", "取放款机构"},
		{"明细科目编号", "MXKMBH", "C20", "会计明细科目", "按科目体系填报"},
		{"贷款借据号", "DKJJH", "C60", "借据唯一标识", "直取主键"},
		{"客户名称", "KHMC", "C100", "借款人全称", "工商登记名称"},
		{"贷款余额", "DKYE", "N18.2", "期末本金及应收利息余额", "按原币折人民币"},
	}
	for i, it := range items {
		r := 5 + i
		require.NoError(t, f.SetCellValue(sheet, fmt.Sprintf("A%d", r), i+1))
		require.NoError(t, f.SetCellValue(sheet, fmt.Sprintf("B%d", r), it.name))
		require.NoError(t, f.SetCellValue(sheet, fmt.Sprintf("C%d", r), it.code))
		require.NoError(t, f.SetCellValue(sheet, fmt.Sprintf("D%d", r), it.format))
		require.NoError(t, f.SetCellValue(sheet, fmt.Sprintf("E%d", r), it.def))
		require.NoError(t, f.SetCellValue(sheet, fmt.Sprintf("F%d", r), it.rule))
		for _, seg := range segs {
			require.NoError(t, f.SetCellValue(sheet, fmt.Sprintf("%s%d", basisimport.IndexToColLetter(seg.startCol+0), r), seg.sys))
			require.NoError(t, f.SetCellValue(sheet, fmt.Sprintf("%s%d", basisimport.IndexToColLetter(seg.startCol+1), r), "台账界面-"+variant))
			require.NoError(t, f.SetCellValue(sheet, fmt.Sprintf("%s%d", basisimport.IndexToColLetter(seg.startCol+2), r), it.code+"_COL"))
			require.NoError(t, f.SetCellValue(sheet, fmt.Sprintf("%s%d", basisimport.IndexToColLetter(seg.startCol+3), r), "示例商业银行规则:"+variant+":"+it.code))
			require.NoError(t, f.SetCellValue(sheet, fmt.Sprintf("%s%d", basisimport.IndexToColLetter(seg.startCol+4), r), "完全满足"))
		}
		require.NoError(t, f.SetCellValue(sheet, fmt.Sprintf("W%d", r), "张三"))
	}

	buf, err := f.WriteToBuffer()
	require.NoError(t, err)
	return buf.Bytes()
}

func buildSyntheticStandardXLSX(t *testing.T) []byte {
	t.Helper()
	f := excelize.NewFile()
	t.Cleanup(func() { _ = f.Close() })
	sheet := "数据结构"
	require.NoError(t, f.SetSheetName("Sheet1", sheet))
	headers := []string{"表号", "表名", "报送项编码", "报送项名称", "数据格式", "监管定义", "填报规则"}
	for c, h := range headers {
		require.NoError(t, f.SetCellValue(sheet, basisimport.IndexToColLetter(c+1)+"1", h))
	}
	rows := [][]string{
		{"EAST_DGXD", "对公信贷分户账", "DKJJH", "贷款借据号", "C60", "借据唯一标识", "直取主键"},
		{"EAST_DGXD", "对公信贷分户账", "DKYE", "贷款余额", "N18.2", "期末贷款本金余额", "保留两位小数"},
		{"EAST_CKFH", "对公存款分户账", "CKZH", "存款账号", "C40", "客户存款账号", "必填"},
		{"EAST_CKFH", "对公存款分户账", "CKYE", "存款余额", "N18.2", "期末存款余额", "保留两位小数"},
	}
	for i, row := range rows {
		r := 2 + i
		for c, v := range row {
			require.NoError(t, f.SetCellValue(sheet, fmt.Sprintf("%s%d", basisimport.IndexToColLetter(c+1), r), v))
		}
	}
	buf, err := f.WriteToBuffer()
	require.NoError(t, err)
	return buf.Bytes()
}

func buildSyntheticPBOCIndicatorXLSX(t *testing.T) []byte {
	t.Helper()
	f := excelize.NewFile()
	t.Cleanup(func() { _ = f.Close() })
	sheet := "A1411"
	require.NoError(t, f.SetSheetName("Sheet1", sheet))
	headers := []string{"指标编码", "指标名称", "数据来源", "统计值", "维度条件", "表内公式", "口径说明"}
	for c, h := range headers {
		require.NoError(t, f.SetCellValue(sheet, basisimport.IndexToColLetter(c+1)+"1", h))
	}
	rows := [][]string{
		{"A1411_01", "短期贷款", "总账系统", "月末余额", "科目='1301'", "", "取总账科目余额"},
		{"A1411_02", "中长期贷款", "总账系统", "月末余额", "科目='1302'", "", "取总账科目余额"},
		{"A1411_03", "各项贷款合计", "", "", "", "A1411_01 + A1411_02", "表内汇总公式"},
	}
	for i, row := range rows {
		r := 2 + i
		for c, v := range row {
			require.NoError(t, f.SetCellValue(sheet, fmt.Sprintf("%s%d", basisimport.IndexToColLetter(c+1), r), v))
		}
	}
	buf, err := f.WriteToBuffer()
	require.NoError(t, err)
	return buf.Bytes()
}

func newWidePlanJSON(t *testing.T) string {
	t.Helper()
	p := basisimport.ExtractionPlan{
		SystemCode:   basisimport.SystemCodeEAST,
		VersionLabel: "EAST5.0",
		Sheets: []basisimport.SheetPlan{
			{
				Sheet:  "对公信贷分户账",
				Layout: basisimport.LayoutColumnBlockSegments,
				Table:  basisimport.TablePlan{NameFrom: basisimport.TableNameFromSheetName, Code: "EAST_DGXD"},
				Items: basisimport.ItemPlan{
					HeaderRow: 4,
					FirstRow:  5,
					Columns: basisimport.ItemColumns{
						Name:        "B",
						Code:        "C",
						Format:      "D",
						Definition:  "E",
						FillingRule: "F",
						CodeValues:  "G",
					},
				},
				Segments: &basisimport.SegmentPlan{
					NameRow:    2,
					ScopeRow:   3,
					StartCol:   "H",
					BlockWidth: 5,
					MaxBlocks:  3,
					BlockColumns: map[string]int{
						"source_system": 0,
						"screen":        1,
						"screen_field":  2,
						"business_rule": 3,
						"satisfaction":  4,
					},
				},
			},
		},
	}
	raw, err := json.Marshal(p)
	require.NoError(t, err)
	return string(raw)
}

// --- Tests ---

func TestImportHappyPathDeidentifyProfileReuseAndStandardNonMutation(t *testing.T) {
	db := mivosqlite.OpenInMemoryDB(t)
	basisRepo := repository.NewReportingBasisRepository(db)
	regRepo := repository.NewRegulationRepository(db)

	const tenantID uint64 = 1001
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, tenantID)

	// Seed Source Bank (ADR-0009) so denylist replaces "示例银行" & "示例商业银行".
	require.NoError(t, basisRepo.UpsertSourceBank(ctx, &types.SpaceSourceBank{
		KnowledgeBaseID: "kb-bank",
		TenantID:        tenantID,
		RealName:        "示例商业银行",
		Aliases:         types.StringSliceJSON{"示例银行"},
	}))

	// Seed Standard Basis Space with EAST 5.0 "对公信贷分户账" (6 items).
	stdVer := &types.ReportingSystemVersion{
		TenantID:        tenantID,
		KnowledgeBaseID: "kb-std",
		SystemCode:      types.SystemCodeEAST,
		VersionLabel:    "EAST5.0",
	}
	require.NoError(t, basisRepo.UpsertSystemVersion(ctx, stdVer))
	stdTbl := &types.ReportingTable{
		TenantID:        tenantID,
		KnowledgeBaseID: "kb-std",
		SystemVersionID: stdVer.ID,
		Code:            "EAST_DGXD",
		Name:            "对公信贷分户账",
	}
	require.NoError(t, basisRepo.UpsertTable(ctx, stdTbl))
	stdItems := []*types.ReportingItem{
		{TenantID: tenantID, KnowledgeBaseID: "kb-std", TableID: stdTbl.ID, Code: "YXJGDM", Name: "银行机构代码", DataFormat: "C14", Definition: "金融机构编码", FillingRule: "按许可证号填报", Seq: 1},
		{TenantID: tenantID, KnowledgeBaseID: "kb-std", TableID: stdTbl.ID, Code: "NBJGH", Name: "内部机构号", DataFormat: "C30", Definition: "核算机构号", FillingRule: "取放款机构", Seq: 2},
		{TenantID: tenantID, KnowledgeBaseID: "kb-std", TableID: stdTbl.ID, Code: "MXKMBH", Name: "明细科目编号", DataFormat: "C20", Definition: "会计明细科目", FillingRule: "按科目体系填报", Seq: 3},
		{TenantID: tenantID, KnowledgeBaseID: "kb-std", TableID: stdTbl.ID, Code: "DKJJH", Name: "贷款借据号", DataFormat: "C60", Definition: "借据唯一标识", FillingRule: "直取主键", Seq: 4},
		{TenantID: tenantID, KnowledgeBaseID: "kb-std", TableID: stdTbl.ID, Code: "KHMC", Name: "客户名称", DataFormat: "C100", Definition: "借款人全称", FillingRule: "工商登记名称", Seq: 5},
		{TenantID: tenantID, KnowledgeBaseID: "kb-std", TableID: stdTbl.ID, Code: "DKYE", Name: "贷款余额", DataFormat: "N18.2", Definition: "期末贷款本金余额", FillingRule: "按原币折人民币", Seq: 6},
	}
	require.NoError(t, basisRepo.UpsertItems(ctx, stdTbl.ID, stdItems))

	kbRepo := &importTestKBRepo{
		kbs: map[string]*types.KnowledgeBase{
			"kb-std": {
				ID:                   "kb-std",
				TenantID:             tenantID,
				SummaryModelID:       "model-label",
				ReportingBasisConfig: &types.ReportingBasisConfig{Role: types.BasisRoleStandard},
			},
			"kb-bank": {
				ID:                   "kb-bank",
				TenantID:             tenantID,
				SummaryModelID:       "model-label",
				ReportingBasisConfig: &types.ReportingBasisConfig{Role: types.BasisRoleBank},
			},
		},
	}

	chatMock := &importTestChatModel{response: newWidePlanJSON(t)}
	fileSvc := newImportTestFileService()
	anonSvc := &importTestAnonymizeService{repo: basisRepo}
	svc := NewBasisImportService(
		basisRepo,
		kbRepo,
		nil,
		nil,
		regRepo,
		fileSvc,
		&importTestModelService{chatModel: chatMock},
		anonSvc,
		nil, // inline analyze
	)

	// 1. First upload: LLM called ONCE with strictly de-identified prompt!
	wb1 := buildSyntheticBankWideXLSX(t, "v1")
	job1, err := svc.CreateImportFromUpload(ctx, "kb-bank", "user-1", "east-v1.xlsx", wb1, types.BasisImportTargetBank, types.SystemCodeEAST, "EAST5.0")
	require.NoError(t, err)
	require.Equal(t, types.BasisImportStatusAwaitingReview, job1.Status)
	require.Equal(t, 1, chatMock.callCount())

	// ADR-0009 Line 1 verification: zero real bank names or person names ever reach the external LLM!
	sentPrompt := chatMock.lastPrompt()
	require.Contains(t, sentPrompt, `<sheet name="对公信贷分户账"`)
	require.Contains(t, sentPrompt, "某银行")
	require.NotContains(t, sentPrompt, "示例银行")
	require.NotContains(t, sentPrompt, "示例商业银行")
	require.NotContains(t, sentPrompt, "张三")
	require.NotContains(t, sentPrompt, "对接人")

	preview1 := decodeBasisImportPreview(job1.Preview)
	require.Equal(t, 1, preview1.Summary.TableCount)
	require.Equal(t, 6, preview1.Summary.ItemCount)
	require.Equal(t, 3, preview1.Summary.SegmentCount)
	require.Equal(t, 18, preview1.Summary.MappingCount)
	require.NotEmpty(t, preview1.DeidentifyHits)
	require.NotEmpty(t, preview1.DroppedColumns)
	require.Equal(t, "对接人", preview1.DroppedColumns[0].Header)
	require.Len(t, preview1.Fingerprint, 64)

	// Q28: Standard Basis wording diff detected on DKYE without mutating standard!
	require.Len(t, preview1.StandardDiffs, 1)
	require.Equal(t, "DKYE", preview1.StandardDiffs[0].ItemCode)
	require.Equal(t, "definition", preview1.StandardDiffs[0].FieldDiffs[0].Field)
	require.Equal(t, "期末贷款本金余额", preview1.StandardDiffs[0].FieldDiffs[0].StandardValue)
	require.Equal(t, "期末本金及应收利息余额", preview1.StandardDiffs[0].FieldDiffs[0].ExtractedValue)

	// 2. User adds custom replacement term ("专属信贷核心") in preview review via UpdateImportPlan.
	updatedJob, err := svc.UpdateImportPlan(ctx, "kb-bank", job1.ID, &types.UpdateBasisImportPlanRequest{
		CustomTerms: []string{"专属信贷核心"},
	})
	require.NoError(t, err)
	require.Equal(t, types.BasisImportStatusAwaitingReview, updatedJob.Status)
	updatedPreview := decodeBasisImportPreview(updatedJob.Preview)
	require.Equal(t, "某银行", updatedPreview.Tables[0].Mappings[0].SourceSystem)

	// 3. Apply writes draft BankBasis + FormatProfile without touching Standard Basis!
	applyRes1, err := svc.ApplyImportJob(ctx, "kb-bank", job1.ID, "user-1", &types.ApplyBasisImportRequest{
		SaveProfileName: "EAST 5.0 宽表格式档案",
	})
	require.NoError(t, err)
	require.Equal(t, types.BasisImportTargetBank, applyRes1.Target)
	require.Equal(t, 1, applyRes1.TablesCount)
	require.Equal(t, 3, applyRes1.SegmentsCount)
	require.Equal(t, 18, applyRes1.MappingsCount)
	require.Len(t, applyRes1.BankBasisIDs, 1)
	require.NotEmpty(t, applyRes1.ProfileID)
	require.False(t, applyRes1.PendingVerification)

	// Verify persisted draft matrix is clean (zero real bank name, custom term scrubbed, zero person names).
	matrix, err := basisRepo.GetBankBasisMatrix(ctx, applyRes1.BankBasisIDs[0])
	require.NoError(t, err)
	require.Equal(t, types.BasisStatusDraft, matrix.BankBasis.Status)
	require.Len(t, matrix.Segments, 3)
	require.Len(t, matrix.Mappings, 18)
	require.Equal(t, "某银行对公贷款", matrix.Segments[0].Name)
	for _, m := range matrix.Mappings {
		require.NotContains(t, m.SourceSystem, "专属信贷核心")
		require.NotContains(t, m.BusinessRule, "示例商业银行")
		require.NotContains(t, m.BusinessRule, "示例银行")
		require.NotContains(t, m.BusinessRule, "张三")
	}

	// Verify Standard Basis item was NEVER overwritten by bank import (ADR-0011).
	reloadedStd, err := basisRepo.GetTableWithItems(ctx, stdTbl.ID)
	require.NoError(t, err)
	require.Equal(t, "期末贷款本金余额", reloadedStd.Items[5].Definition)

	// 4. Second upload with identical header structure and different data rows hits FormatProfile with ZERO LLM calls!
	wb2 := buildSyntheticBankWideXLSX(t, "v2-diff-data")
	job2, err := svc.CreateImportFromUpload(ctx, "kb-bank", "user-1", "east-v2.xlsx", wb2, types.BasisImportTargetBank, types.SystemCodeEAST, "EAST5.0")
	require.NoError(t, err)
	require.Equal(t, types.BasisImportStatusAwaitingReview, job2.Status)
	require.Equal(t, 1, chatMock.callCount(), "second import with matching fingerprint must reuse FormatProfile without calling LLM")
	require.NotNil(t, job2.ProfileID)
	require.Equal(t, applyRes1.ProfileID, *job2.ProfileID)

	applyRes2, err := svc.ApplyImportJob(ctx, "kb-bank", job2.ID, "user-1", nil)
	require.NoError(t, err)
	require.Equal(t, applyRes1.ProfileID, applyRes2.ProfileID)

	profiles, err := basisRepo.FindFormatProfilesByFingerprint(ctx, tenantID, preview1.Fingerprint)
	require.NoError(t, err)
	require.Len(t, profiles, 1)
	require.Equal(t, 2, profiles[0].UseCount)
}

func TestImportStandardFromIngestedKnowledgeWithAnchorsAndBadge(t *testing.T) {
	db := mivosqlite.OpenInMemoryDB(t)
	basisRepo := repository.NewReportingBasisRepository(db)
	regRepo := repository.NewRegulationRepository(db)

	const tenantID uint64 = 1002
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, tenantID)

	// Seed a RegulationClause on doc-east5 to test optional Clause anchor linkage.
	require.NoError(t, regRepo.UpsertClauses(ctx, "doc-east5", []*types.RegulationClause{
		{
			TenantID:        tenantID,
			KnowledgeBaseID: "kb-std",
			KnowledgeID:     "doc-east5",
			ClauseKey:       "a1",
			Label:           "第一条 对公信贷分户账",
			Breadcrumb:      "第一章 > 对公信贷分户账",
			ContentHash:     "hash-a1",
			Ordinal:         1,
		},
	}))

	stdPlanJSON, err := json.Marshal(basisimport.ExtractionPlan{
		SystemCode:   basisimport.SystemCodeEAST,
		VersionLabel: "EAST5.0",
		Sheets: []basisimport.SheetPlan{
			{
				Sheet:  "数据结构",
				Layout: basisimport.LayoutStandardOnly,
				Items: basisimport.ItemPlan{
					HeaderRow: 1,
					FirstRow:  2,
					Columns: basisimport.ItemColumns{
						TableCode:   "A",
						TableName:   "B",
						Code:        "C",
						Name:        "D",
						Format:      "E",
						Definition:  "F",
						FillingRule: "G",
					},
				},
			},
		},
	})
	require.NoError(t, err)

	kbRepo := &importTestKBRepo{
		kbs: map[string]*types.KnowledgeBase{
			"kb-std": {
				ID:                   "kb-std",
				TenantID:             tenantID,
				SummaryModelID:       "model-label",
				ReportingBasisConfig: &types.ReportingBasisConfig{Role: types.BasisRoleStandard},
			},
		},
	}
	knowledgeRepo := &importTestKnowledgeRepo{
		docs: map[string]*types.Knowledge{
			"doc-east5": {
				ID:              "doc-east5",
				TenantID:        tenantID,
				KnowledgeBaseID: "kb-std",
				FileName:        "east5-synthetic.xlsx",
			},
		},
	}
	knowledgeSvc := &importTestKnowledgeService{
		files: map[string]struct {
			name string
			data []byte
		}{
			"doc-east5": {name: "east5-synthetic.xlsx", data: buildSyntheticStandardXLSX(t)},
		},
	}

	svc := NewBasisImportService(
		basisRepo,
		kbRepo,
		knowledgeSvc,
		knowledgeRepo,
		regRepo,
		nil,
		&importTestModelService{chatModel: &importTestChatModel{response: string(stdPlanJSON)}},
		&importTestAnonymizeService{repo: basisRepo},
		nil,
	)

	job, err := svc.CreateImportFromKnowledge(ctx, "kb-std", "editor-1", "doc-east5", types.BasisImportTargetStandard, types.SystemCodeEAST, "EAST5.0")
	require.NoError(t, err)
	require.Equal(t, types.BasisImportStatusAwaitingReview, job.Status)

	applyRes, err := svc.ApplyImportJob(ctx, "kb-std", job.ID, "editor-1", &types.ApplyBasisImportRequest{
		EffectiveFrom: "2025-01-01",
	})
	require.NoError(t, err)
	require.Equal(t, types.BasisImportTargetStandard, applyRes.Target)
	require.Equal(t, 2, applyRes.TablesCount)
	require.Equal(t, 4, applyRes.ItemsCount)
	require.False(t, applyRes.PendingVerification)

	// Verify source anchors ({knowledge_id, sheet, row} + clause_id when matched).
	tbl, err := basisRepo.GetTableByNameOrCode(ctx, []string{"kb-std"}, types.SystemCodeEAST, "EAST_DGXD")
	require.NoError(t, err)
	require.NotNil(t, tbl.SourceAnchor)
	require.Equal(t, "doc-east5", tbl.SourceAnchor.KnowledgeID)
	require.Equal(t, "数据结构", tbl.SourceAnchor.Sheet)
	require.Equal(t, 2, tbl.SourceAnchor.Row)
	require.Equal(t, "a1", tbl.SourceAnchor.ClauseKey)
	require.NotEmpty(t, tbl.SourceAnchor.ClauseID)

	withItems, err := basisRepo.GetTableWithItems(ctx, tbl.ID)
	require.NoError(t, err)
	require.Len(t, withItems.Items, 2)
	require.Equal(t, "doc-east5", withItems.Items[0].SourceAnchor.KnowledgeID)
	require.Equal(t, 2, withItems.Items[0].SourceAnchor.Row)
	require.Equal(t, 3, withItems.Items[1].SourceAnchor.Row)

	// Q46 document badge verification.
	summaries, err := basisRepo.GetDocumentBasisSummaries(ctx, tenantID, "kb-std", []string{"doc-east5"})
	require.NoError(t, err)
	require.Contains(t, summaries, "doc-east5")
	require.Equal(t, "EAST5.0", summaries["doc-east5"].VersionLabel)
	require.Equal(t, 2, summaries["doc-east5"].TableCount)
	require.Equal(t, 4, summaries["doc-east5"].ItemCount)
}

func TestImportColdStartPBOCCentralSetsPendingVerification(t *testing.T) {
	db := mivosqlite.OpenInMemoryDB(t)
	basisRepo := repository.NewReportingBasisRepository(db)

	const tenantID uint64 = 1003
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, tenantID)

	pbocPlanJSON, err := json.Marshal(basisimport.ExtractionPlan{
		SystemCode:   basisimport.SystemCodePBOCCentral,
		VersionLabel: "大集中2025",
		Sheets: []basisimport.SheetPlan{
			{
				Sheet:  "A1411",
				Layout: basisimport.LayoutIndicatorReport,
				Table:  basisimport.TablePlan{NameFrom: basisimport.TableNameFromSheetName, Code: "A1411"},
				Items: basisimport.ItemPlan{
					HeaderRow: 1,
					FirstRow:  2,
					Columns:   basisimport.ItemColumns{Code: "A", Name: "B"},
				},
				Segments: &basisimport.SegmentPlan{
					DefaultName:        "人行大集中汇总口径",
					SourceSystemCol:    "C",
					MeasureCol:         "D",
					DimensionFilterCol: "E",
					FormulaCol:         "F",
					BusinessRuleCol:    "G",
				},
			},
		},
	})
	require.NoError(t, err)

	kbRepo := &importTestKBRepo{
		kbs: map[string]*types.KnowledgeBase{
			"kb-bank": {
				ID:                   "kb-bank",
				TenantID:             tenantID,
				SummaryModelID:       "model-label",
				ReportingBasisConfig: &types.ReportingBasisConfig{Role: types.BasisRoleBank},
			},
		},
	}

	svc := NewBasisImportService(
		basisRepo,
		kbRepo,
		nil,
		nil,
		nil,
		newImportTestFileService(),
		&importTestModelService{chatModel: &importTestChatModel{response: string(pbocPlanJSON)}},
		&importTestAnonymizeService{repo: basisRepo},
		nil,
	)

	job, err := svc.CreateImportFromUpload(ctx, "kb-bank", "user-1", "pboc-a1411.xlsx", buildSyntheticPBOCIndicatorXLSX(t), types.BasisImportTargetBank, types.SystemCodePBOCCentral, "大集中2025")
	require.NoError(t, err)
	require.Equal(t, types.BasisImportStatusAwaitingReview, job.Status)

	applyRes, err := svc.ApplyImportJob(ctx, "kb-bank", job.ID, "user-1", nil)
	require.NoError(t, err)
	require.True(t, applyRes.PendingVerification)
	require.Equal(t, 1, applyRes.TablesCount)
	require.Equal(t, 3, applyRes.ItemsCount)
	require.Equal(t, 1, applyRes.SegmentsCount)
	require.Equal(t, 3, applyRes.MappingsCount)

	ver, err := basisRepo.GetSystemVersion(ctx, applyRes.SystemVersionID)
	require.NoError(t, err)
	require.True(t, ver.PendingVerification)

	tbl, err := basisRepo.GetTableByNameOrCode(ctx, []string{"kb-bank"}, types.SystemCodePBOCCentral, "A1411")
	require.NoError(t, err)
	withItems, err := basisRepo.GetTableWithItems(ctx, tbl.ID)
	require.NoError(t, err)
	require.True(t, withItems.Items[0].PendingVerification)
	require.True(t, withItems.Items[2].IsFormula)
	require.Equal(t, "A1411_01 + A1411_02", withItems.Items[2].Formula)
}

func TestImportInvalidLLMJSONFailsAndRecoversViaUpdatePlan(t *testing.T) {
	db := mivosqlite.OpenInMemoryDB(t)
	basisRepo := repository.NewReportingBasisRepository(db)

	const tenantID uint64 = 1004
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, tenantID)

	kbRepo := &importTestKBRepo{
		kbs: map[string]*types.KnowledgeBase{
			"kb-bank": {
				ID:                   "kb-bank",
				TenantID:             tenantID,
				SummaryModelID:       "model-label",
				ReportingBasisConfig: &types.ReportingBasisConfig{Role: types.BasisRoleBank},
			},
		},
	}

	svc := NewBasisImportService(
		basisRepo,
		kbRepo,
		nil,
		nil,
		nil,
		newImportTestFileService(),
		&importTestModelService{chatModel: &importTestChatModel{response: "sorry, not valid json {{{{"}},
		&importTestAnonymizeService{repo: basisRepo},
		nil,
	)

	job, err := svc.CreateImportFromUpload(ctx, "kb-bank", "user-1", "east-broken-llm.xlsx", buildSyntheticBankWideXLSX(t, "v1"), types.BasisImportTargetBank, types.SystemCodeEAST, "EAST5.0")
	require.NoError(t, err)
	require.Equal(t, types.BasisImportStatusFailed, job.Status)
	require.NotEmpty(t, job.Error)

	// Recover by supplying a valid ExtractionPlan through UpdateImportPlan.
	var validPlan basisimport.ExtractionPlan
	require.NoError(t, json.Unmarshal([]byte(newWidePlanJSON(t)), &validPlan))

	recovered, err := svc.UpdateImportPlan(ctx, "kb-bank", job.ID, &types.UpdateBasisImportPlanRequest{
		Plan: &validPlan,
	})
	require.NoError(t, err)
	require.Equal(t, types.BasisImportStatusAwaitingReview, recovered.Status)
	require.Empty(t, recovered.Error)

	applyRes, err := svc.ApplyImportJob(ctx, "kb-bank", job.ID, "user-1", nil)
	require.NoError(t, err)
	require.Equal(t, 3, applyRes.SegmentsCount)
	require.Equal(t, 18, applyRes.MappingsCount)
}

func TestImportUnconfiguredLabelingModelFailsFastAndTaskQueueRegistration(t *testing.T) {
	// Verify TypeBasisAnalyze is registered in QueueSummary.
	queueName, ok := types.QueueForTaskType(types.TypeBasisAnalyze)
	require.True(t, ok)
	require.Equal(t, types.QueueSummary, queueName)

	db := mivosqlite.OpenInMemoryDB(t)
	basisRepo := repository.NewReportingBasisRepository(db)

	const tenantID uint64 = 1005
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, tenantID)

	kbRepo := &importTestKBRepo{
		kbs: map[string]*types.KnowledgeBase{
			"kb-no-model": {
				ID:                   "kb-no-model",
				TenantID:             tenantID,
				SummaryModelID:       "", // Q-A: unconfigured Labeling Model
				ReportingBasisConfig: &types.ReportingBasisConfig{Role: types.BasisRoleBank},
			},
			"kb-with-model": {
				ID:                   "kb-with-model",
				TenantID:             tenantID,
				SummaryModelID:       "model-label",
				ReportingBasisConfig: &types.ReportingBasisConfig{Role: types.BasisRoleBank},
			},
		},
	}

	svc := NewBasisImportService(
		basisRepo,
		kbRepo,
		nil,
		nil,
		nil,
		newImportTestFileService(),
		&importTestModelService{chatModel: &importTestChatModel{response: newWidePlanJSON(t)}},
		&importTestAnonymizeService{repo: basisRepo},
		nil,
	)

	_, err := svc.CreateImportFromUpload(ctx, "kb-no-model", "user-1", "east.xlsx", buildSyntheticBankWideXLSX(t, "v1"), types.BasisImportTargetBank, types.SystemCodeEAST, "EAST5.0")
	require.Error(t, err)
	require.True(t, errors.Is(err, ErrImportLabelingModelNotConfigured))

	_, err = svc.CreateImportFromKnowledge(ctx, "kb-no-model", "user-1", "doc-1", types.BasisImportTargetBank, types.SystemCodeEAST, "EAST5.0")
	require.Error(t, err)
	require.True(t, errors.Is(err, ErrImportLabelingModelNotConfigured))

	// Zero jobs persisted when failing fast.
	jobs, err := basisRepo.ListImportJobs(ctx, "kb-no-model", 10)
	require.NoError(t, err)
	require.Empty(t, jobs)

	// Verify HandleBasisAnalyzeTask processes an asynq.Task payload end-to-end.
	fileSvc := newImportTestFileService()
	savedPath, err := fileSvc.SaveBytes(ctx, buildSyntheticBankWideXLSX(t, "async"), tenantID, "east-async.xlsx", false)
	require.NoError(t, err)

	asyncJob := &types.BasisImportJob{
		TenantID:        tenantID,
		KnowledgeBaseID: "kb-with-model",
		Source:          types.BasisImportSourceUpload,
		FilePath:        savedPath,
		Target:          types.BasisImportTargetBank,
		Status:          types.BasisImportStatusAnalyzing,
	}
	require.NoError(t, basisRepo.CreateImportJob(ctx, asyncJob))

	asyncSvc := NewBasisImportService(
		basisRepo,
		kbRepo,
		nil,
		nil,
		nil,
		fileSvc,
		&importTestModelService{chatModel: &importTestChatModel{response: newWidePlanJSON(t)}},
		&importTestAnonymizeService{repo: basisRepo},
		nil,
	)
	payloadBytes, err := json.Marshal(types.BasisAnalyzePayload{
		TenantID:        tenantID,
		KnowledgeBaseID: "kb-with-model",
		JobID:           asyncJob.ID,
	})
	require.NoError(t, err)
	task := asynq.NewTask(types.TypeBasisAnalyze, payloadBytes)
	require.NoError(t, asyncSvc.HandleBasisAnalyzeTask(context.Background(), task))

	reloaded, err := basisRepo.GetImportJob(ctx, asyncJob.ID)
	require.NoError(t, err)
	require.Equal(t, types.BasisImportStatusAwaitingReview, reloaded.Status)
}

func TestImportScrubsBankNamedFileAndSheetTabFromLLMAndPersistedMetadata(t *testing.T) {
	db := mivosqlite.OpenInMemoryDB(t)
	basisRepo := repository.NewReportingBasisRepository(db)

	const tenantID uint64 = 1006
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, tenantID)

	require.NoError(t, basisRepo.UpsertSourceBank(ctx, &types.SpaceSourceBank{
		KnowledgeBaseID: "kb-bank",
		TenantID:        tenantID,
		RealName:        "示例商业银行",
		Aliases:         types.StringSliceJSON{"示例银行"},
	}))

	// Build a workbook whose sheet tab itself carries a registered Source Bank name!
	f := excelize.NewFile()
	t.Cleanup(func() { _ = f.Close() })
	rawSheet := "示例银行_对公信贷分户账"
	require.NoError(t, f.SetSheetName("Sheet1", rawSheet))
	require.NoError(t, f.SetCellValue(rawSheet, "A1", "报送项编码"))
	require.NoError(t, f.SetCellValue(rawSheet, "B1", "报送项名称"))
	require.NoError(t, f.SetCellValue(rawSheet, "C1", "源系统"))
	require.NoError(t, f.SetCellValue(rawSheet, "D1", "业务口径"))
	require.NoError(t, f.SetCellValue(rawSheet, "E1", "额外列"))
	require.NoError(t, f.SetCellValue(rawSheet, "A2", "DKJJH"))
	require.NoError(t, f.SetCellValue(rawSheet, "B2", "贷款借据号"))
	require.NoError(t, f.SetCellValue(rawSheet, "C2", "信贷系统"))
	require.NoError(t, f.SetCellValue(rawSheet, "D2", "示例银行借据主键"))
	require.NoError(t, f.SetCellValue(rawSheet, "E2", "备用"))
	wbBytes, err := f.WriteToBuffer()
	require.NoError(t, err)

	// Mock LLM only sees the SCRUBBED tab name ("某银行_对公信贷分户账") and outputs it in its plan!
	scrubbedTab := "某银行_对公信贷分户账"
	planResp, err := json.Marshal(basisimport.ExtractionPlan{
		SystemCode:   basisimport.SystemCodeEAST,
		VersionLabel: "某银行EAST5.0",
		Sheets: []basisimport.SheetPlan{
			{
				Sheet:  scrubbedTab,
				Layout: basisimport.LayoutSingleSegment,
				Table:  basisimport.TablePlan{NameFrom: basisimport.TableNameFromSheetName, Code: "EAST_DGXD"},
				Items: basisimport.ItemPlan{
					HeaderRow: 1,
					FirstRow:  2,
					Columns:   basisimport.ItemColumns{Code: "A", Name: "B"},
				},
				Segments: &basisimport.SegmentPlan{
					DefaultName: "全行统一口径",
					MappingColumns: map[string]string{
						"source_system": "C",
						"business_rule": "D",
					},
				},
			},
		},
	})
	require.NoError(t, err)

	kbRepo := &importTestKBRepo{
		kbs: map[string]*types.KnowledgeBase{
			"kb-bank": {
				ID:                   "kb-bank",
				TenantID:             tenantID,
				SummaryModelID:       "model-label",
				ReportingBasisConfig: &types.ReportingBasisConfig{Role: types.BasisRoleBank},
			},
		},
	}

	chatMock := &importTestChatModel{response: string(planResp)}
	fileSvc := newImportTestFileService()
	svc := NewBasisImportService(
		basisRepo,
		kbRepo,
		nil,
		nil,
		nil,
		fileSvc,
		&importTestModelService{chatModel: chatMock},
		&importTestAnonymizeService{repo: basisRepo},
		nil,
	)

	job, err := svc.CreateImportFromUpload(
		ctx,
		"kb-bank",
		"user-1",
		"示例商业银行_EAST5.0口径.xlsx",
		wbBytes.Bytes(),
		types.BasisImportTargetBank,
		types.SystemCodeEAST,
		"示例商业银行EAST5.0",
	)
	require.NoError(t, err)
	require.Equal(t, types.BasisImportStatusAwaitingReview, job.Status)

	// 1. Prompt sent to external LLM MUST NOT contain real bank names from filename, version_label, or sheet tab!
	sentPrompt := chatMock.lastPrompt()
	require.Contains(t, sentPrompt, `<sheet name="某银行_对公信贷分户账"`)
	require.Contains(t, sentPrompt, "某银行_EAST5.0口径.xlsx")
	require.NotContains(t, sentPrompt, "示例商业银行")
	require.NotContains(t, sentPrompt, "示例银行")

	// 2. Stored FilePath, Plan, and Preview MUST NOT leak raw bank names!
	require.NotContains(t, job.FilePath, "示例商业银行")
	require.NotContains(t, job.FilePath, "示例银行")

	planBytes, err := json.Marshal(job.Plan)
	require.NoError(t, err)
	require.NotContains(t, string(planBytes), "示例商业银行")
	require.NotContains(t, string(planBytes), "示例银行")

	preview := decodeBasisImportPreview(job.Preview)
	require.Equal(t, "某银行_EAST5.0口径.xlsx", preview.FileName)
	require.Equal(t, "某银行EAST5.0", preview.VersionLabel)
	require.Len(t, preview.Tables, 1)
	require.Equal(t, scrubbedTab, preview.Tables[0].SourceSheet)
	require.Equal(t, scrubbedTab, preview.Tables[0].Items[0].SourceSheet)
	require.Len(t, preview.UnmatchedColumns, 1)
	require.Equal(t, scrubbedTab, preview.UnmatchedColumns[0].Sheet)

	// 3. Apply succeeds via reverse-mapping and persists ONLY scrubbed SourceAnchor.Sheet!
	applyRes, err := svc.ApplyImportJob(ctx, "kb-bank", job.ID, "user-1", nil)
	require.NoError(t, err)
	require.Equal(t, 1, applyRes.TablesCount)
	require.Equal(t, 1, applyRes.SegmentsCount)
	require.Equal(t, 1, applyRes.MappingsCount)

	tbl, err := basisRepo.GetTableByNameOrCode(ctx, []string{"kb-bank"}, types.SystemCodeEAST, "EAST_DGXD")
	require.NoError(t, err)
	require.NotNil(t, tbl.SourceAnchor)
	require.Equal(t, scrubbedTab, tbl.SourceAnchor.Sheet)
	require.NotContains(t, tbl.Name, "示例银行")
	withItems, err := basisRepo.GetTableWithItems(ctx, tbl.ID)
	require.NoError(t, err)
	require.Equal(t, scrubbedTab, withItems.Items[0].SourceAnchor.Sheet)

	// 4. Second upload with the same bank-named sheet tab reuses the scrubbed FormatProfile with ZERO LLM calls!
	job2, err := svc.CreateImportFromUpload(
		ctx,
		"kb-bank",
		"user-1",
		"示例商业银行_EAST5.0口径_v2.xlsx",
		wbBytes.Bytes(),
		types.BasisImportTargetBank,
		types.SystemCodeEAST,
		"EAST5.0",
	)
	require.NoError(t, err)
	require.Equal(t, types.BasisImportStatusAwaitingReview, job2.Status)
	require.Equal(t, 1, chatMock.callCount(), "scrubbed FormatProfile must match bank-named tab with zero LLM calls")

	// 5. Failure error message containing raw bank sheet name is scrubbed before persisting to job.Error.
	badChatMock := &importTestChatModel{response: `{"sheets":[{"sheet":"示例银行_对公信贷分户账","layout":"bogus"}]}`}
	badSvc := NewBasisImportService(
		basisRepo,
		kbRepo,
		nil,
		nil,
		nil,
		fileSvc,
		&importTestModelService{chatModel: badChatMock},
		&importTestAnonymizeService{repo: basisRepo},
		nil,
	)
	// Build a workbook with a different header so it misses the saved FormatProfile and hits badChatMock.
	fBad := excelize.NewFile()
	t.Cleanup(func() { _ = fBad.Close() })
	require.NoError(t, fBad.SetSheetName("Sheet1", rawSheet))
	require.NoError(t, fBad.SetCellValue(rawSheet, "A1", "新表头列"))
	require.NoError(t, fBad.SetCellValue(rawSheet, "A2", "值"))
	badBytes, err := fBad.WriteToBuffer()
	require.NoError(t, err)

	failedJob, err := badSvc.CreateImportFromUpload(ctx, "kb-bank", "user-1", "示例商业银行_bad.xlsx", badBytes.Bytes(), types.BasisImportTargetBank, types.SystemCodeEAST, "EAST5.0")
	require.NoError(t, err)
	require.Equal(t, types.BasisImportStatusFailed, failedJob.Status)
	require.NotContains(t, failedJob.Error, "示例银行")
	require.NotContains(t, failedJob.Error, "示例商业银行")
}

func TestImportRejectsSpaceRoleTargetMismatch(t *testing.T) {
	db := mivosqlite.OpenInMemoryDB(t)
	basisRepo := repository.NewReportingBasisRepository(db)

	const tenantID uint64 = 1007
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, tenantID)

	kbRepo := &importTestKBRepo{
		kbs: map[string]*types.KnowledgeBase{
			"kb-bank": {
				ID:                   "kb-bank",
				TenantID:             tenantID,
				SummaryModelID:       "model-label",
				ReportingBasisConfig: &types.ReportingBasisConfig{Role: types.BasisRoleBank},
			},
			"kb-std": {
				ID:                   "kb-std",
				TenantID:             tenantID,
				SummaryModelID:       "model-label",
				ReportingBasisConfig: &types.ReportingBasisConfig{Role: types.BasisRoleStandard},
			},
			"kb-plain": {
				ID:                   "kb-plain",
				TenantID:             tenantID,
				SummaryModelID:       "model-label",
				ReportingBasisConfig: nil,
			},
		},
	}

	svc := NewBasisImportService(
		basisRepo,
		kbRepo,
		nil,
		nil,
		nil,
		newImportTestFileService(),
		&importTestModelService{chatModel: &importTestChatModel{response: newWidePlanJSON(t)}},
		&importTestAnonymizeService{repo: basisRepo},
		nil,
	)
	sample := buildSyntheticBankWideXLSX(t, "mismatch")

	// Bank Space cannot import target=standard (would bypass Q44 pending_verification).
	_, err := svc.CreateImportFromUpload(ctx, "kb-bank", "u1", "a.xlsx", sample, types.BasisImportTargetStandard, types.SystemCodeEAST, "EAST5.0")
	require.Error(t, err)
	require.True(t, errors.Is(err, ErrImportInvalidRequest))

	// Standard Space cannot import target=bank.
	_, err = svc.CreateImportFromUpload(ctx, "kb-std", "u1", "a.xlsx", sample, types.BasisImportTargetBank, types.SystemCodeEAST, "EAST5.0")
	require.Error(t, err)
	require.True(t, errors.Is(err, ErrImportInvalidRequest))

	// Space with no reporting_basis_config.role enabled cannot import either target.
	_, err = svc.CreateImportFromUpload(ctx, "kb-plain", "u1", "a.xlsx", sample, types.BasisImportTargetBank, types.SystemCodeEAST, "EAST5.0")
	require.Error(t, err)
	require.True(t, errors.Is(err, ErrImportInvalidRequest))

	_, err = svc.CreateImportFromUpload(ctx, "kb-plain", "u1", "a.xlsx", sample, "", types.SystemCodeEAST, "EAST5.0")
	require.Error(t, err)
	require.True(t, errors.Is(err, ErrImportInvalidRequest))
}

func TestImportLargeWorkbookGroupingAndTruncationRetry(t *testing.T) {
	db := mivosqlite.OpenInMemoryDB(t)
	basisRepo := repository.NewReportingBasisRepository(db)

	const tenantID uint64 = 1008
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, tenantID)
	require.NoError(t, basisRepo.UpsertSourceBank(ctx, &types.SpaceSourceBank{
		KnowledgeBaseID: "kb-bank",
		TenantID:        tenantID,
		RealName:        "示例商业银行",
		Aliases:         types.StringSliceJSON{"示例银行"},
	}))

	// Build a 32-sheet synthetic 一表通 workbook: 版本记录 + 需求分工表 + 30 wide data sheets.
	f := excelize.NewFile()
	t.Cleanup(func() { _ = f.Close() })
	require.NoError(t, f.SetSheetName("Sheet1", "版本记录"))
	require.NoError(t, f.SetCellValue("版本记录", "A1", "日期"))
	require.NoError(t, f.SetCellValue("版本记录", "B1", "修改内容"))
	require.NoError(t, f.SetCellValue("版本记录", "A2", "2026-10-01"))
	require.NoError(t, f.SetCellValue("版本记录", "B2", "示例银行初始化"))

	_, err := f.NewSheet("需求分工表")
	require.NoError(t, err)
	require.NoError(t, f.SetCellValue("需求分工表", "A1", "表名"))
	require.NoError(t, f.SetCellValue("需求分工表", "B1", "表号"))

	for i := 1; i <= 30; i++ {
		sh := fmt.Sprintf("T_%02d_贷款表", i)
		_, err := f.NewSheet(sh)
		require.NoError(t, err)
		require.NoError(t, f.SetCellValue("需求分工表", fmt.Sprintf("A%d", i+1), sh))
		require.NoError(t, f.SetCellValue("需求分工表", fmt.Sprintf("B%d", i+1), fmt.Sprintf("T%02d", i)))

		stdHeaders := []string{"序号", "报送项名称", "报送项编码", "数据格式", "定义"}
		for c, h := range stdHeaders {
			require.NoError(t, f.SetCellValue(sh, fmt.Sprintf("%s4", basisimport.IndexToColLetter(c+1)), h))
		}
		segCount := 1 + (i % 3)
		for s := 0; s < segCount; s++ {
			sc := 6 + s*4 // F=6
			require.NoError(t, f.MergeCell(sh, fmt.Sprintf("%s2", basisimport.IndexToColLetter(sc)), fmt.Sprintf("%s2", basisimport.IndexToColLetter(sc+3))))
			require.NoError(t, f.SetCellValue(sh, fmt.Sprintf("%s2", basisimport.IndexToColLetter(sc)), fmt.Sprintf("口径段%d", s+1)))
			for off, shdr := range []string{"源系统", "界面", "业务规则", "备注"} {
				require.NoError(t, f.SetCellValue(sh, fmt.Sprintf("%s4", basisimport.IndexToColLetter(sc+off)), shdr))
			}
		}
		require.NoError(t, f.SetCellValue(sh, "A5", 1))
		require.NoError(t, f.SetCellValue(sh, "B5", "借据号"))
		require.NoError(t, f.SetCellValue(sh, "C5", "JJH"))
		require.NoError(t, f.SetCellValue(sh, "D5", "C32"))
		require.NoError(t, f.SetCellValue(sh, "E5", "贷款借据唯一编码"))
		require.NoError(t, f.SetCellValue(sh, "F5", "核心系统"))
		require.NoError(t, f.SetCellValue(sh, "H5", "示例银行核心直取"))
	}
	wbBuf, err := f.WriteToBuffer()
	require.NoError(t, err)

	// Simulate first multi-group batch hitting max_completion_tokens truncation (finish_reason="length"),
	// forcing automatic batch halving until each smaller batch returns valid JSON!
	chatMock := &importTestChatModel{
		handler: func(callIdx int, messages []chat.Message, opts *chat.ChatOptions) (*types.ChatResponse, error) {
			require.GreaterOrEqual(t, opts.MaxTokens, 8192)
			userMsg := messages[len(messages)-1].Content
			require.NotContains(t, userMsg, "示例商业银行")
			require.NotContains(t, userMsg, "示例银行")
			require.Less(t, len(userMsg), 25000, "grouped prompt must stay compact")

			if callIdx == 1 {
				return &types.ChatResponse{
					Content:      `{"system_code":"one_table","sheets":[{"sheet":"版本记录","layout":`,
					FinishReason: "length",
				}, nil
			}
			var sheets []basisimport.SheetPlan
			if strings.Contains(userMsg, `<sheet name="版本记录"`) {
				sheets = append(sheets, basisimport.SheetPlan{Sheet: "版本记录", Layout: basisimport.LayoutIgnore})
			}
			if strings.Contains(userMsg, `<sheet name="需求分工表"`) {
				sheets = append(sheets, basisimport.SheetPlan{Sheet: "需求分工表", Layout: basisimport.LayoutIgnore})
			}
			for i := 1; i <= 30; i++ {
				sh := fmt.Sprintf("T_%02d_贷款表", i)
				if strings.Contains(userMsg, fmt.Sprintf(`<sheet name="%s"`, sh)) {
					sheets = append(sheets, basisimport.SheetPlan{
						Sheet:  sh,
						Layout: basisimport.LayoutColumnBlockSegments,
						Table:  basisimport.TablePlan{NameFrom: basisimport.TableNameFromSheetName},
						Items: basisimport.ItemPlan{
							HeaderRow: 4,
							FirstRow:  5,
							Columns:   basisimport.ItemColumns{Name: "B", Code: "C", Format: "D", Definition: "E"},
						},
						Segments: &basisimport.SegmentPlan{
							NameRow:    2,
							StartCol:   "F",
							BlockWidth: 4,
							BlockColumns: map[string]int{
								"source_system": 0,
								"screen":        1,
								"business_rule": 2,
								"remarks":       3,
							},
						},
					})
				}
			}
			out, marshalErr := json.Marshal(&basisimport.ExtractionPlan{
				SystemCode:   basisimport.SystemCodeOneTable,
				VersionLabel: "一表通2.0",
				Sheets:       sheets,
			})
			require.NoError(t, marshalErr)
			return &types.ChatResponse{Content: string(out), FinishReason: "stop"}, nil
		},
	}

	kbRepo := &importTestKBRepo{
		kbs: map[string]*types.KnowledgeBase{
			"kb-bank": {
				ID:                   "kb-bank",
				TenantID:             tenantID,
				SummaryModelID:       "model-label",
				ReportingBasisConfig: &types.ReportingBasisConfig{Role: types.BasisRoleBank},
			},
		},
	}

	svc := NewBasisImportService(
		basisRepo,
		kbRepo,
		nil,
		nil,
		nil,
		newImportTestFileService(),
		&importTestModelService{chatModel: chatMock},
		&importTestAnonymizeService{repo: basisRepo},
		nil,
	)

	job, err := svc.CreateImportFromUpload(ctx, "kb-bank", "u1", "示例商业银行-一表通.xlsx", wbBuf.Bytes(), types.BasisImportTargetBank, types.SystemCodeOneTable, "一表通2.0")
	require.NoError(t, err)
	require.Equal(t, types.BasisImportStatusAwaitingReview, job.Status, "job error: %s", job.Error)
	require.Equal(t, 3, chatMock.callCount(), "expected 1 truncated multi-group call + 2 halved recovery calls")

	preview := decodeBasisImportPreview(job.Preview)
	require.Equal(t, 30, preview.Summary.TableCount, "all 30 grouped sibling sheets must expand and extract")
	require.Equal(t, 30, preview.Summary.ItemCount)
	require.GreaterOrEqual(t, preview.Summary.SegmentCount, 60)
}

func TestFitItemAndTableVarcharFieldsRespectPostgresLimits(t *testing.T) {
	longCode := strings.Repeat("码", 90)
	longName := strings.Repeat("名", 300)
	longNameEN := strings.Repeat("a", 180)
	longFmt := "是指凭跟单汇票或仅凭单据付款的信用证。" + strings.Repeat("说明", 60)
	longFreq := strings.Repeat("月度频次说明", 5)

	tblCode, tblName, tblFreq, tblLoad := fitTableVarcharFields(basisimport.ExtractedTable{
		Code:      longCode,
		Name:      longName,
		Frequency: longFreq,
		LoadType:  longFreq,
	})
	require.LessOrEqual(t, len([]rune(tblCode)), basisMaxCodeLen)
	require.LessOrEqual(t, len([]rune(tblName)), basisMaxNameLen)
	require.LessOrEqual(t, len([]rune(tblFreq)), basisMaxShortAttrLen)
	require.LessOrEqual(t, len([]rune(tblLoad)), basisMaxShortAttrLen)

	itemCode, itemName, itemNameEN, itemFmt, itemDef := fitItemVarcharFields(basisimport.ExtractedItem{
		Code:       longCode,
		Name:       longName,
		NameEN:     longNameEN,
		DataFormat: longFmt,
		Definition: "原有定义",
	})
	require.LessOrEqual(t, len([]rune(itemCode)), basisMaxCodeLen)
	require.LessOrEqual(t, len([]rune(itemName)), basisMaxNameLen)
	require.LessOrEqual(t, len([]rune(itemNameEN)), basisMaxNameENLen)
	require.LessOrEqual(t, len([]rune(itemFmt)), basisMaxFormatLen)
	require.Contains(t, itemDef, "原有定义")
	require.Contains(t, itemDef, longFmt, "oversized DataFormat prose must be preserved in Definition")
}
