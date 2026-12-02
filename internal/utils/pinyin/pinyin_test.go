package pinyin

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestComputeChineseFilenameAndMixedStrings(t *testing.T) {
	tests := []struct {
		name             string
		input            string
		wantFull         string
		wantInitials     string
		wantFullContains []string
		wantInitContains []string
	}{
		{
			name:         "pure chinese document title",
			input:        "招聘制度",
			wantFull:     "zhaopinzhidu",
			wantInitials: "zpzd",
		},
		{
			name:             "mixed english prefix and chinese",
			input:            "HR招聘制度",
			wantFullContains: []string{"hrzhaopinzhidu", "zhaopinzhidu"},
			wantInitContains: []string{"hrzpzd", "zpzd"},
		},
		{
			name:             "mixed digits and chinese",
			input:            "2025年财务报销规范",
			wantFullContains: []string{"2025niancaiwubaoxiaoguifan", "niancaiwubaoxiaoguifan"},
			wantInitContains: []string{"2025ncwbxgf", "ncwbxgf"},
		},
		{
			name:         "slash separated chinese folder path",
			input:        "人事部/入职流程",
			wantFull:     "renshibu ruzhiliucheng",
			wantInitials: "rsb rzlc",
		},
		{
			name:         "pure ascii returns empty pinyin",
			input:        "architecture-design",
			wantFull:     "",
			wantInitials: "",
		},
		{
			name:         "empty string",
			input:        "   ",
			wantFull:     "",
			wantInitials: "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gotFull, gotInit := Compute(tc.input)
			if tc.wantFull != "" || tc.wantFullContains == nil {
				assert.Equal(t, tc.wantFull, gotFull)
			}
			if tc.wantInitials != "" || tc.wantInitContains == nil {
				assert.Equal(t, tc.wantInitials, gotInit)
			}
			for _, sub := range tc.wantFullContains {
				assert.Contains(t, gotFull, sub)
			}
			for _, sub := range tc.wantInitContains {
				assert.Contains(t, gotInit, sub)
			}
		})
	}
}

func TestForDocumentStripsExtensionDeduplicatesAndIncludesFolder(t *testing.T) {
	t.Run("identical filename and title deduplicates tokens", func(t *testing.T) {
		full, init := ForDocument("招聘制度.pdf", "招聘制度.pdf", "")
		assert.Equal(t, "zhaopinzhidu", full)
		assert.Equal(t, "zpzd", init)
	})

	t.Run("combines filename title and chinese folder path", func(t *testing.T) {
		full, init := ForDocument("招聘制度.pdf", "2025员工招聘规范", "人事部/入职")
		assert.Contains(t, full, "zhaopinzhidu")
		assert.Contains(t, full, "2025yuangongzhaopinguifan")
		assert.Contains(t, full, "renshibu")
		assert.Contains(t, full, "ruzhi")

		assert.Contains(t, init, "zpzd")
		assert.Contains(t, init, "2025ygzpgf")
		assert.Contains(t, init, "rsb")
		assert.Contains(t, init, "rz")
	})

	t.Run("pure ascii file in chinese folder gets folder pinyin", func(t *testing.T) {
		full, init := ForDocument("README.md", "README.md", "技术文档/架构设计")
		assert.Equal(t, "jishuwendang jiagousheji", full)
		assert.Equal(t, "jswd jgsj", init)
	})

	t.Run("pure ascii file in ascii folder produces empty pinyin", func(t *testing.T) {
		full, init := ForDocument("README.md", "README.md", "docs/architecture")
		assert.Equal(t, "", full)
		assert.Equal(t, "", init)
	})

	t.Run("caps pinyin_initials at 255 bytes for VARCHAR(255) safety", func(t *testing.T) {
		longTitle := strings.Repeat("招聘制度规范文档", 60)
		full, init := ForDocument(longTitle+".pdf", longTitle, "人事部门/招聘流程管理目录")
		assert.NotEmpty(t, full)
		assert.LessOrEqual(t, len(init), MaxInitialsLength)
		assert.NotEmpty(t, init)
	})
}
