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

	// All 5 canonical Review Mode headings must appear in exact order.
	lastIdx := -1
	for _, heading := range ReviewModeSectionHeadings {
		idx := strings.Index(prompt, heading)
		require.Greater(t, idx, lastIdx, "heading %q must appear in canonical order", heading)
		lastIdx = idx
	}

	assert.Contains(t, prompt, `<ref id="chunk://N"/>`)
	assert.Contains(t, prompt, "严禁编造引用")
	assert.Contains(t, prompt, "最小充分检索原则")
	assert.Contains(t, prompt, "不要直接输出 <kb")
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
