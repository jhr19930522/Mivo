package chatpipeline

import (
	"context"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/service/regulation"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPluginIntoChatMessage_RendersRelatedClausesUnderDistinctGroup(t *testing.T) {
	ctx := context.Background()
	em := NewEventManager()
	plugin := NewPluginIntoChatMessage(em, nil, nil)

	cm := &types.ChatManage{
		PipelineRequest: types.PipelineRequest{
			SessionID: "sess-rel",
			Query:     "小微企业债权风险权重是多少？",
			SummaryConfig: types.SummaryConfig{
				ContextTemplate: "参考资料:\n{{contexts}}\n\n问题: {{query}}",
			},
		},
		PipelineState: types.PipelineState{
			MergeResult: []*types.SearchResult{
				{
					ID:             "chk-anchor",
					KnowledgeID:    "doc-1",
					KnowledgeTitle: "商业银行资本管理办法",
					ChunkType:      string(types.ChunkTypeText),
					ClauseKey:      "a20",
					ClauseLabel:    "第二十条",
					Content:        "第二十条 风险权重详见附件1。",
					Score:          0.95,
				},
				{
					ID:             "chk-rel-1",
					KnowledgeID:    "doc-1",
					KnowledgeTitle: "商业银行资本管理办法",
					ChunkType:      string(types.ChunkTypeTableSummary),
					ClauseKey:      "att1",
					ClauseLabel:    "附件1",
					Content:        "附件1风险权重表\n\n| 资产类别 | 权重 |\n| --- | --- |\n| 小微企业 | 75% |",
					Metadata: map[string]string{
						regulation.MetadataRelationContext: regulation.MetadataRelationContextValue,
						regulation.MetadataRelationType:    string(types.ClauseRelationReferences),
						regulation.MetadataRelationFrom:    `第二十条 <a20>`,
						regulation.MetadataRelationHop:     "1",
					},
				},
			},
		},
	}

	err := plugin.OnEvent(ctx, types.INTO_CHAT_MESSAGE, cm, func() *PluginError { return nil })
	require.Nil(t, err)

	rendered := cm.RenderedContexts
	assert.Contains(t, rendered, `<context id="1" clause_key="a20" clause_label="第二十条">第二十条 风险权重详见附件1。</context>`)
	assert.Contains(t, rendered, `<source type="related_clause" label="关联条款">`)
	assert.Contains(t, rendered, `<context id="REL-1" group="关联条款" relation_type="references" relation_from="第二十条 &lt;a20&gt;" relation_hop="1" clause_key="att1" clause_label="附件1">`)
	assert.Contains(t, rendered, "| 小微企业 | 75% |")
	assert.Contains(t, rendered, "</source>")
}

func TestPluginIntoChatMessage_NoRelatedGroupWhenOnlyPrimaryResults(t *testing.T) {
	ctx := context.Background()
	em := NewEventManager()
	plugin := NewPluginIntoChatMessage(em, nil, nil)

	cm := &types.ChatManage{
		PipelineRequest: types.PipelineRequest{
			SessionID: "sess-plain",
			Query:     "合规风险定义是什么？",
			SummaryConfig: types.SummaryConfig{
				ContextTemplate: "{{contexts}}\n{{query}}",
			},
		},
		PipelineState: types.PipelineState{
			MergeResult: []*types.SearchResult{
				{
					ID:             "chk-1",
					KnowledgeID:    "doc-1",
					KnowledgeTitle: "合规指引",
					ChunkType:      string(types.ChunkTypeText),
					Content:        "合规是指经营活动与法律规则一致。",
				},
			},
		},
	}

	err := plugin.OnEvent(ctx, types.INTO_CHAT_MESSAGE, cm, func() *PluginError { return nil })
	require.Nil(t, err)
	assert.False(t, strings.Contains(cm.RenderedContexts, "related_clause"))
	assert.False(t, strings.Contains(cm.RenderedContexts, "关联条款"))
}

func TestPluginIntoChatMessage_FAQPriorityWithRelatedClauses(t *testing.T) {
	ctx := context.Background()
	em := NewEventManager()
	plugin := NewPluginIntoChatMessage(em, nil, nil)

	cm := &types.ChatManage{
		PipelineRequest: types.PipelineRequest{
			SessionID:                "sess-faq-rel",
			Query:                    "例外条款是什么？",
			FAQPriorityEnabled:       true,
			FAQDirectAnswerThreshold: 0.9,
			SummaryConfig: types.SummaryConfig{
				ContextTemplate: "{{contexts}}\n{{query}}",
			},
		},
		PipelineState: types.PipelineState{
			MergeResult: []*types.SearchResult{
				{
					ID:        "faq-1",
					ChunkType: string(types.ChunkTypeFAQ),
					Content:   "FAQ回答",
					Score:     0.95,
				},
				{
					ID:          "doc-c1",
					KnowledgeID: "doc-1",
					ChunkType:   string(types.ChunkTypeText),
					ClauseKey:   "a5",
					Content:     "主条款内容",
					Score:       0.80,
				},
				{
					ID:          "rel-c1",
					KnowledgeID: "doc-2",
					ChunkType:   string(types.ChunkTypeText),
					ClauseKey:   "a6",
					ClauseLabel: "第六条",
					Content:     "但政策性银行除外。",
					Metadata: map[string]string{
						regulation.MetadataRelationContext: regulation.MetadataRelationContextValue,
						regulation.MetadataRelationType:    string(types.ClauseRelationExceptionTo),
						regulation.MetadataRelationFrom:    "a5",
						regulation.MetadataRelationHop:     "1",
					},
				},
			},
		},
	}

	err := plugin.OnEvent(ctx, types.INTO_CHAT_MESSAGE, cm, func() *PluginError { return nil })
	require.Nil(t, err)
	assert.Contains(t, cm.RenderedContexts, `<source type="faq" priority="high">`)
	assert.Contains(t, cm.RenderedContexts, `<source type="document" priority="supplementary">`)
	assert.Contains(t, cm.RenderedContexts, `<source type="related_clause" label="关联条款">`)
	assert.Contains(t, cm.RenderedContexts, `relation_type="exception_to"`)
}
