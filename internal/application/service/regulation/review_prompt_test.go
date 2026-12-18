package regulation

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReviewModePromptContainsRequiredSectionsAndCitationRules(t *testing.T) {
	prompt := ReviewModePrompt()
	require.NotEmpty(t, prompt)

	// General review template must lead with ## 结论 before the remaining 4 headings.
	require.Equal(t, ReviewSectionConclusion, ReviewModeSectionHeadings[0])
	_, generalTemplate, found := strings.Cut(prompt, "【通用合规审查】")
	require.True(t, found)
	lastIdx := -1
	for _, heading := range ReviewModeSectionHeadings {
		idx := strings.Index(generalTemplate, heading)
		require.Greater(t, idx, lastIdx, "heading %q must appear in conclusion-first canonical order", heading)
		lastIdx = idx
	}

	assert.Contains(t, prompt, "结论先行")
	assert.Contains(t, prompt, `<ref id="chunk://N"/>`)
	assert.Contains(t, prompt, "首句结论句尾直接紧跟对应的")
	assert.Contains(t, prompt, "严禁编造引用")
	assert.Contains(t, prompt, "最小充分检索原则")
	assert.Contains(t, prompt, "不要直接输出 <kb")
}

func TestReportingReviewTemplate(t *testing.T) {
	_, templates, found := strings.Cut(ReviewModePrompt(), "【口径认定与填报规则】")
	require.True(t, found)
	reporting, _, found := strings.Cut(templates, "【通用合规审查】")
	require.True(t, found)
	var headings []string
	for _, line := range strings.Split(reporting, "\n") {
		if strings.HasPrefix(line, "## ") {
			headings = append(headings, line)
		}
	}
	assert.Equal(t, []string{"## 核心结论", "## 填报细则", "## 监管依据"}, headings)
	assert.Contains(t, reporting, "**纳入范围**")
	assert.Contains(t, reporting, "**剔除例外**")
	assert.Contains(t, reporting, "不得猜测栏位")
}

func TestAppendReviewModePrompt(t *testing.T) {
	t.Run("appends cleanly to existing system prompt", func(t *testing.T) {
		got := AppendReviewModePrompt("Base system prompt.   \n\n")
		assert.True(t, strings.HasPrefix(got, "Base system prompt.\n\n"))
		for _, heading := range ReviewModeSectionHeadings {
			assert.Contains(t, got, heading)
		}
	})

	t.Run("handles empty base prompt", func(t *testing.T) {
		got := AppendReviewModePrompt("   \n")
		assert.Equal(t, ReviewModePrompt(), got)
	})

	t.Run("is idempotent", func(t *testing.T) {
		once := AppendReviewModePrompt("System prompt")
		twice := AppendReviewModePrompt(once)
		assert.Equal(t, once, twice)
	})
}
