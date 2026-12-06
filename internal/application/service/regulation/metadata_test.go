package regulation

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stubLabelingChat struct {
	reply string
	err   error
	calls int
}

func (s *stubLabelingChat) Chat(_ context.Context, _ []chat.Message, _ *chat.ChatOptions) (*types.ChatResponse, error) {
	s.calls++
	if s.err != nil {
		return nil, s.err
	}
	return &types.ChatResponse{Content: s.reply}, nil
}

func (s *stubLabelingChat) ChatStream(_ context.Context, _ []chat.Message, _ *chat.ChatOptions) (<-chan types.StreamResponse, error) {
	return nil, errors.New("not implemented")
}

func (s *stubLabelingChat) GetModelName() string { return "stub-labeling" }
func (s *stubLabelingChat) GetModelID() string   { return "stub-labeling-id" }

func TestExtractDeterministicMetadata_ChineseDocNumbersAuthoritiesDatesAndLines(t *testing.T) {
	cases := []struct {
		name             string
		title            string
		fileName         string
		content          string
		wantDocNumber    string
		wantAuthority    string
		wantDate         string
		wantBusinessLine string
	}{
		{
			name:             "CBRC red-header doc number + explicit effective date + compliance",
			title:            "商业银行合规风险管理指引",
			fileName:         "533-银监发〔2006〕9号 商业银行合规风险管理指引.pdf",
			content:          "中国银行业监督管理委员会\n银监发〔2006〕9号\n第一章 总则\n第一条 为规范合规风险管理...\n附则 本指引自2006年10月25日起施行。",
			wantDocNumber:    "银监发〔2006〕9号",
			wantAuthority:    "中国银监会",
			wantDate:         "2006-10-25",
			wantBusinessLine: "公司治理与内控",
		},
		{
			name:             "CBIRC ministerial order + immediate effect anchored to promulgation date",
			title:            "外资银行行政许可事项实施办法",
			fileName:         "外资银行行政许可事项实施办法.docx",
			content:          "中国银保监会令2019年第6号\n2019年11月20日公布\n第一条 ...\n第一百二十条 本办法自公布之日起施行。",
			wantDocNumber:    "中国银保监会令2019年第6号",
			wantAuthority:    "中国银保监会",
			wantDate:         "2019-11-20",
			wantBusinessLine: "",
		},
		{
			name:             "NFRA 2025 doc number + future effective date + capital management",
			title:            "商业银行资本管理办法实施细则",
			fileName:         "金发〔2025〕20号 资本管理.pdf",
			content:          "国家金融监督管理总局\n金发〔2025〕20号\n关于进一步完善商业银行资本充足率权重法计量的通知\n本通知自2026年1月1日起施行。",
			wantDocNumber:    "金发〔2025〕20号",
			wantAuthority:    "国家金融监督管理总局",
			wantDate:         "2026-01-01",
			wantBusinessLine: "资本管理",
		},
		{
			name:             "PBOC general office + payment settlement + Chinese numeral promulgation date",
			title:            "关于进一步加强支付结算管理的通知",
			fileName:         "银办发〔2018〕96号.pdf",
			content:          "中国人民银行办公厅\n银办发〔2018〕96号\n一、加强条码支付和人民币银行结算账户管理...\n本通知自印发之日起施行。\n中国人民银行办公厅\n二〇一八年四月十二日",
			wantDocNumber:    "银办发〔2018〕96号",
			wantAuthority:    "中国人民银行",
			wantDate:         "2018-04-12",
			wantBusinessLine: "支付结算",
		},
		{
			name:             "SAFE FX + AML",
			title:            "外汇业务反洗钱尽职调查指引",
			fileName:         "汇发〔2021〕15号.pdf",
			content:          "国家外汇管理局\n汇发〔2021〕15号\n关于加强结售汇与反洗钱可疑交易监测的通知\n自2021年3月1日起施行。",
			wantDocNumber:    "汇发〔2021〕15号",
			wantAuthority:    "国家外汇管理局",
			wantDate:         "2021-03-01",
			wantBusinessLine: "外汇",
		},
		{
			name:             "1104 filing instruction",
			title:            "G4F报表填报说明",
			fileName:         "1104_G4F填报说明.docx",
			content:          "国家金融监督管理总局\nG4F 信用风险加权资产情况表填报说明\n第一部分 填报要求",
			wantDocNumber:    "",
			wantAuthority:    "国家金融监督管理总局",
			wantDate:         "",
			wantBusinessLine: "1104",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ExtractDeterministicMetadata(tc.title, tc.fileName, tc.content)
			assert.Equal(t, tc.wantDocNumber, got.DocNumber)
			assert.Equal(t, tc.wantAuthority, got.IssuingAuthority)
			if tc.wantDate == "" {
				assert.Nil(t, got.EffectiveDate)
			} else {
				require.NotNil(t, got.EffectiveDate)
				assert.Equal(t, tc.wantDate, got.EffectiveDate.Format("2006-01-02"))
			}
			if tc.wantBusinessLine != "" {
				assert.Contains(t, got.BusinessLines, tc.wantBusinessLine)
			}
		})
	}
}

func TestExtractAndPersistMetadata_DateRulesAndManualProvenance(t *testing.T) {
	ctx := context.Background()
	db := newTestRegulationDB(t)
	regRepo := repository.NewRegulationRepository(db)
	today := time.Date(2025, 6, 15, 10, 0, 0, 0, time.UTC)

	t.Run("future effective_date sets not_yet_effective with date_rule", func(t *testing.T) {
		doc := &types.Knowledge{
			ID:              "doc-future",
			TenantID:        1,
			KnowledgeBaseID: "kb-1",
			Title:           "存款保险新规",
			FileName:        "金发〔2025〕20号 存款保险新规.pdf",
		}
		require.NoError(t, db.Create(doc).Error)

		content := "国家金融监督管理总局\n金发〔2025〕20号\n存款保险费率管理办法\n本办法自2025年12月1日起施行。"
		res, err := ExtractAndPersistMetadata(ctx, regRepo, doc, content, nil, today)
		require.NoError(t, err)
		assert.False(t, res.UsedLLM)

		var reloaded types.Knowledge
		require.NoError(t, db.First(&reloaded, "id = ?", doc.ID).Error)
		assert.Equal(t, "金发〔2025〕20号", reloaded.DocNumber)
		assert.Equal(t, "国家金融监督管理总局", reloaded.IssuingAuthority)
		require.NotNil(t, reloaded.EffectiveDate)
		assert.Equal(t, "2025-12-01", reloaded.EffectiveDate.Format("2006-01-02"))
		require.NotNil(t, reloaded.EffectivenessStatus)
		assert.Equal(t, types.EffectivenessNotYetEffective, *reloaded.EffectivenessStatus)
		require.NotNil(t, reloaded.EffectivenessSource)
		assert.Equal(t, types.EffectivenessSourceDateRule, *reloaded.EffectivenessSource)
		assert.Contains(t, []string(reloaded.BusinessLines), "存款保险")
		assert.Equal(t, types.RegulationMetaSourceAI, reloaded.RegulationMetaSource["doc_number"])
		assert.Equal(t, types.RegulationMetaSourceAI, reloaded.RegulationMetaSource["issuing_authority"])
		assert.Equal(t, types.RegulationMetaSourceAI, reloaded.RegulationMetaSource["effective_date"])
		assert.Equal(t, types.RegulationMetaSourceAI, reloaded.RegulationMetaSource["business_lines"])
	})

	t.Run("past or missing effective_date defaults empty status to effective/default", func(t *testing.T) {
		doc := &types.Knowledge{
			ID:              "doc-default-eff",
			TenantID:        1,
			KnowledgeBaseID: "kb-1",
			Title:           "EAST报送规范",
			FileName:        "EAST规范.pdf",
		}
		require.NoError(t, db.Create(doc).Error)

		_, err := ExtractAndPersistMetadata(ctx, regRepo, doc, "国家金融监督管理总局 EAST 监管数据标准化规范", nil, today)
		require.NoError(t, err)

		var reloaded types.Knowledge
		require.NoError(t, db.First(&reloaded, "id = ?", doc.ID).Error)
		require.NotNil(t, reloaded.EffectivenessStatus)
		assert.Equal(t, types.EffectivenessEffective, *reloaded.EffectivenessStatus)
		require.NotNil(t, reloaded.EffectivenessSource)
		assert.Equal(t, types.EffectivenessSourceDefault, *reloaded.EffectivenessSource)
		assert.Contains(t, []string(reloaded.BusinessLines), "EAST")
	})

	t.Run("never overwrites manual metadata or manual effectiveness_status", func(t *testing.T) {
		manualStatus := types.EffectivenessRepealed
		manualSource := types.EffectivenessSourceManual
		manualDate := time.Date(2018, 1, 1, 0, 0, 0, 0, time.UTC)
		doc := &types.Knowledge{
			ID:                  "doc-manual-lock",
			TenantID:            1,
			KnowledgeBaseID:     "kb-1",
			Title:               "商业银行贷款管理规定",
			DocNumber:           "人工修订文号-001",
			EffectiveDate:       &manualDate,
			EffectivenessStatus: &manualStatus,
			EffectivenessSource: &manualSource,
			RegulationMetaSource: types.StringMapJSON{
				"doc_number":     types.RegulationMetaSourceManual,
				"effective_date": types.RegulationMetaSourceManual,
			},
		}
		require.NoError(t, db.Create(doc).Error)

		content := "国家金融监督管理总局\n金发〔2025〕99号\n关于流动资金贷款管理的通知\n本通知自2026年6月1日起施行。"
		_, err := ExtractAndPersistMetadata(ctx, regRepo, doc, content, nil, today)
		require.NoError(t, err)

		var reloaded types.Knowledge
		require.NoError(t, db.First(&reloaded, "id = ?", doc.ID).Error)
		// Manual fields preserved verbatim
		assert.Equal(t, "人工修订文号-001", reloaded.DocNumber)
		require.NotNil(t, reloaded.EffectiveDate)
		assert.Equal(t, "2018-01-01", reloaded.EffectiveDate.Format("2006-01-02"))
		require.NotNil(t, reloaded.EffectivenessStatus)
		assert.Equal(t, types.EffectivenessRepealed, *reloaded.EffectivenessStatus)
		require.NotNil(t, reloaded.EffectivenessSource)
		assert.Equal(t, types.EffectivenessSourceManual, *reloaded.EffectivenessSource)
		assert.Equal(t, types.RegulationMetaSourceManual, reloaded.RegulationMetaSource["doc_number"])
		assert.Equal(t, types.RegulationMetaSourceManual, reloaded.RegulationMetaSource["effective_date"])

		// Unlocked fields still enriched and stamped "ai"
		assert.Equal(t, "国家金融监督管理总局", reloaded.IssuingAuthority)
		assert.Equal(t, types.RegulationMetaSourceAI, reloaded.RegulationMetaSource["issuing_authority"])
		assert.Contains(t, []string(reloaded.BusinessLines), "信贷")
		assert.Equal(t, types.RegulationMetaSourceAI, reloaded.RegulationMetaSource["business_lines"])
	})

	t.Run("optional Labeling Model fills gaps and falls back gracefully on error", func(t *testing.T) {
		doc1 := &types.Knowledge{
			ID:              "doc-llm-ok",
			TenantID:        1,
			KnowledgeBaseID: "kb-1",
			Title:           "内部补充通知",
		}
		require.NoError(t, db.Create(doc1).Error)

		okModel := &stubLabelingChat{
			reply: `{"doc_number":"银发〔2024〕88号","issuing_authority":"中国人民银行","effective_date":"2026-03-15","business_lines":["反洗钱"]}`,
		}
		res, err := ExtractAndPersistMetadata(ctx, regRepo, doc1, "这是一份内部政策原文，不含明确正则格式。", okModel, today)
		require.NoError(t, err)
		assert.True(t, res.UsedLLM)
		assert.Equal(t, 1, okModel.calls)

		var reloaded1 types.Knowledge
		require.NoError(t, db.First(&reloaded1, "id = ?", doc1.ID).Error)
		assert.Equal(t, "银发〔2024〕88号", reloaded1.DocNumber)
		assert.Equal(t, "中国人民银行", reloaded1.IssuingAuthority)
		require.NotNil(t, reloaded1.EffectivenessStatus)
		assert.Equal(t, types.EffectivenessNotYetEffective, *reloaded1.EffectivenessStatus)

		// LLM error must degrade cleanly to deterministic extraction without error.
		doc2 := &types.Knowledge{
			ID:              "doc-llm-fail",
			TenantID:        1,
			KnowledgeBaseID: "kb-1",
			Title:           "银监发〔2006〕9号 商业银行合规指引",
		}
		require.NoError(t, db.Create(doc2).Error)

		failModel := &stubLabelingChat{err: errors.New("upstream 503")}
		res2, err := ExtractAndPersistMetadata(ctx, regRepo, doc2, "中国银监会\n银监发〔2006〕9号\n本指引自2006年10月25日起施行。", failModel, today)
		require.NoError(t, err)
		assert.False(t, res2.UsedLLM)
		assert.NotEmpty(t, res2.LLMFallbackReason)

		var reloaded2 types.Knowledge
		require.NoError(t, db.First(&reloaded2, "id = ?", doc2.ID).Error)
		assert.Equal(t, "银监发〔2006〕9号", reloaded2.DocNumber)
		assert.Equal(t, "中国银监会", reloaded2.IssuingAuthority)
	})
}
