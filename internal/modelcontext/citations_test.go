package modelcontext

import (
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCitationExpansionIncludesClauseAttributes(t *testing.T) {
	cases := []struct {
		name string
		ref  ChunkReference
		in   string
		want string
	}{
		{
			name: "clause key and label both included",
			ref: ChunkReference{
				ChunkID:         "chunk-reg-1",
				KnowledgeID:     "doc-reg-1",
				KnowledgeBaseID: "kb-reg-1",
				DocumentTitle:   "外资银行管理条例实施细则",
				ClauseKey:       "a20.k2",
				ClauseLabel:     "第二十条第二款",
			},
			in:   `依据规定<ref id="chunk://1"/>应当报批。`,
			want: `依据规定<kb doc="外资银行管理条例实施细则" chunk_id="chunk-reg-1" kb_id="kb-reg-1" clause_key="a20.k2" clause_label="第二十条第二款" />应当报批。`,
		},
		{
			name: "clause key only omits clause_label",
			ref: ChunkReference{
				ChunkID:         "chunk-reg-2",
				KnowledgeBaseID: "kb-reg-1",
				DocumentTitle:   "G4F填报说明",
				ClauseKey:       "G4F.i1.1.1",
			},
			in:   `见<ref id="chunk://1"/>。`,
			want: `见<kb doc="G4F填报说明" chunk_id="chunk-reg-2" kb_id="kb-reg-1" clause_key="G4F.i1.1.1" />。`,
		},
		{
			name: "empty clause metadata keeps legacy tag unchanged",
			ref: ChunkReference{
				ChunkID:         "chunk-plain",
				KnowledgeBaseID: "kb-plain",
				DocumentTitle:   "普通文档",
			},
			in:   `见<ref id="chunk://1"/>。`,
			want: `见<kb doc="普通文档" chunk_id="chunk-plain" kb_id="kb-plain" />。`,
		},
		{
			name: "xml attribute special characters are escaped",
			ref: ChunkReference{
				ChunkID:         "chunk-esc",
				KnowledgeBaseID: "kb-1",
				DocumentTitle:   `办法 "2024" & <修订>`,
				ClauseKey:       `a1<"x">&'y'`,
				ClauseLabel:     `第一条 "试行" & <补充>`,
			},
			in:   `<ref id="chunk://1"/>`,
			want: `<kb doc="办法 &#34;2024&#34; &amp; &lt;修订&gt;" chunk_id="chunk-esc" kb_id="kb-1" clause_key="a1&lt;&#34;x&#34;&gt;&amp;&#39;y&#39;" clause_label="第一条 &#34;试行&#34; &amp; &lt;补充&gt;" />`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			registry := newSourceRegistry()
			handle := registry.RegisterChunk(tc.ref)
			require.Equal(t, "chunk://1", handle)

			// Non-streaming ExpandText
			assert.Equal(t, tc.want, registry.ExpandText(tc.in))

			// Streaming byte-by-byte through citationStreamExpander
			var byteStream strings.Builder
			expander := newCitationStreamExpander(registry)
			for i := range len(tc.in) {
				byteStream.WriteString(expander.Feed(tc.in[i : i+1]))
			}
			byteStream.WriteString(expander.Flush())
			assert.Equal(t, tc.want, byteStream.String())

			// Streaming across every possible 2-way split boundary
			for split := 0; split <= len(tc.in); split++ {
				dec := newCitationStreamExpander(registry)
				got := dec.Feed(tc.in[:split]) + dec.Feed(tc.in[split:]) + dec.Flush()
				assert.Equal(t, tc.want, got, "split=%d", split)
			}
		})
	}
}

func TestRegisterSearchResultsAndStreamDecoderPreserveClauseMetadata(t *testing.T) {
	reg := NewRegistry(true)
	reg.RegisterSearchResults([]*types.SearchResult{
		{
			ID:              "chunk-10",
			KnowledgeID:     "doc-10",
			KnowledgeBaseID: "kb-10",
			KnowledgeTitle:  "备付金存管办法",
			ChunkIndex:      3,
			ChunkType:       "text",
			ClauseKey:       "a12",
			ClauseLabel:     "第十二条",
		},
	})

	want := `结论<kb doc="备付金存管办法" chunk_id="chunk-10" kb_id="kb-10" clause_key="a12" clause_label="第十二条" />。`
	assert.Equal(t, want, reg.DecodeOutputText(`结论<ref id="chunk://1"/>。`))

	streamDec := reg.StreamDecoder()
	got := streamDec.Feed(`结论<ref id="chu`) + streamDec.Feed(`nk://1"/>。`) + streamDec.Flush()
	assert.Equal(t, want, got)
}

func TestCompactPublicCitationsPreservesClauseMetadata(t *testing.T) {
	reg := newSourceRegistry()
	history := `历史结论<kb doc="管理办法" chunk_id="chunk-hist" kb_id="kb-1" clause_key="a5.k1" clause_label="第五条第一款" />`
	compacted := reg.CompactPublicCitations(history, true)
	assert.Equal(t, `历史结论<ref id="chunk://1"/>`, compacted)

	reexpanded := reg.ExpandText(compacted)
	assert.Equal(t, history, reexpanded)
}

func TestModelToolResultRendersClauseAttributesWhenPresent(t *testing.T) {
	reg := NewRegistry(true)
	rendered := reg.ModelToolResult(&types.ToolResult{
		Success: true,
		Data: map[string]interface{}{
			"display_type": "search_results",
			"results": []map[string]interface{}{
				{
					"chunk_id":          "chunk-reg",
					"knowledge_id":      "doc-reg",
					"knowledge_base_id": "kb-reg",
					"knowledge_title":   "制度A",
					"chunk_index":       1,
					"chunk_type":        "text",
					"clause_key":        "a20.k2",
					"clause_label":      "第二十条第二款",
					"content":           "条款原文",
				},
				{
					"chunk_id":          "chunk-plain",
					"knowledge_id":      "doc-reg",
					"knowledge_base_id": "kb-reg",
					"knowledge_title":   "制度A",
					"chunk_index":       2,
					"chunk_type":        "text",
					"content":           "普通段落",
				},
			},
		},
	})

	assert.Contains(t, rendered, `<chunk id="chunk://1" index="1" view="full" type="text" clause_key="a20.k2" clause_label="第二十条第二款">`)
	assert.Contains(t, rendered, `<chunk id="chunk://2" index="2" view="full" type="text">`)
	assert.Equal(t,
		`<kb doc="制度A" chunk_id="chunk-reg" kb_id="kb-reg" clause_key="a20.k2" clause_label="第二十条第二款" />`,
		reg.DecodeOutputText(`<ref id="chunk://1"/>`),
	)
}
