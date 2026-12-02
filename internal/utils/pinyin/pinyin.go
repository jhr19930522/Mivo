// Package pinyin pre-computes lowercase full Chinese pinyin and pinyin initials
// for Mivo's sub-20ms PostgreSQL pg_trgm metadata search (ADR-0003).
package pinyin

import (
	"path"
	"strings"
	"unicode"

	gopinyin "github.com/mozillazg/go-pinyin"
)

// MaxInitialsLength matches knowledges.pinyin_initials VARCHAR(255).
const MaxInitialsLength = 255

var defaultArgs = func() gopinyin.Args {
	args := gopinyin.NewArgs()
	args.Style = gopinyin.Normal
	args.Heteronym = false
	return args
}()

// Compute converts Chinese text (including mixed ASCII/Chinese tokens and
// slash-delimited folder paths) into space-separated lowercase full pinyin and
// pinyin initials. Pure ASCII/non-Han strings return ("", "") so pg_trgm indexes
// remain compact and avoid duplicating plain filenames.
func Compute(text string) (full string, initials string) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return "", ""
	}

	var fullTokens []string
	var initTokens []string
	seenFull := make(map[string]struct{})
	seenInit := make(map[string]struct{})

	appendUnique := func(dst *[]string, seen map[string]struct{}, token string) {
		if token == "" {
			return
		}
		if _, exists := seen[token]; exists {
			return
		}
		seen[token] = struct{}{}
		*dst = append(*dst, token)
	}

	segments := splitSegments(trimmed)
	for _, seg := range segments {
		segFull, segInit, hanOnlyFull, hanOnlyInit, hasHan := computeSegment(seg)
		if !hasHan {
			continue
		}
		appendUnique(&fullTokens, seenFull, segFull)
		if hanOnlyFull != "" && hanOnlyFull != segFull {
			appendUnique(&fullTokens, seenFull, hanOnlyFull)
		}
		appendUnique(&initTokens, seenInit, segInit)
		if hanOnlyInit != "" && hanOnlyInit != segInit {
			appendUnique(&initTokens, seenInit, hanOnlyInit)
		}
	}

	return strings.Join(fullTokens, " "), capASCII(strings.Join(initTokens, " "), MaxInitialsLength)
}

// ForDocument computes the persisted full pinyin and pinyin initials for a
// Document from its fileName, title, and folderPath (ADR-0003).
// Common ASCII file extensions are stripped from fileName/title before
// conversion because extension matching is handled directly on file_name and
// file_type.
func ForDocument(fileName, title, folderPath string) (full string, initials string) {
	var fullTokens []string
	var initTokens []string
	seenFull := make(map[string]struct{})
	seenInit := make(map[string]struct{})

	addSource := func(raw string, stripExt bool) {
		if stripExt {
			raw = stripASCIIExtension(raw)
		}
		f, init := Compute(raw)
		for _, tok := range strings.Fields(f) {
			if _, ok := seenFull[tok]; !ok {
				seenFull[tok] = struct{}{}
				fullTokens = append(fullTokens, tok)
			}
		}
		for _, tok := range strings.Fields(init) {
			if _, ok := seenInit[tok]; !ok {
				seenInit[tok] = struct{}{}
				initTokens = append(initTokens, tok)
			}
		}
	}

	addSource(fileName, true)
	addSource(title, true)
	addSource(folderPath, false)

	return strings.Join(fullTokens, " "), capASCII(strings.Join(initTokens, " "), MaxInitialsLength)
}

func splitSegments(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool {
		if unicode.Is(unicode.Han, r) {
			return false
		}
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			return false
		}
		return true
	})
}

func computeSegment(seg string) (full, init, hanFull, hanInit string, hasHan bool) {
	var fullBuf, initBuf, hanFullBuf, hanInitBuf strings.Builder
	for _, r := range seg {
		if unicode.Is(unicode.Han, r) {
			pys := gopinyin.SinglePinyin(r, defaultArgs)
			if len(pys) == 0 || pys[0] == "" {
				continue
			}
			py := strings.ToLower(pys[0])
			hasHan = true
			fullBuf.WriteString(py)
			initBuf.WriteByte(py[0])
			hanFullBuf.WriteString(py)
			hanInitBuf.WriteByte(py[0])
			continue
		}
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			lower := byte(unicode.ToLower(r))
			fullBuf.WriteByte(lower)
			initBuf.WriteByte(lower)
		}
	}
	return fullBuf.String(), initBuf.String(), hanFullBuf.String(), hanInitBuf.String(), hasHan
}

// stripASCIIExtension removes a trailing file extension such as ".pdf" or
// ".docx" while leaving dotted Chinese phrases untouched.
func stripASCIIExtension(name string) string {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return ""
	}
	ext := path.Ext(trimmed)
	if ext == "" || len(ext) == len(trimmed) || len(ext) > 12 {
		return trimmed
	}
	for i := 1; i < len(ext); i++ {
		c := ext[i]
		isAlphaNum := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
		if !isAlphaNum {
			return trimmed
		}
	}
	return trimmed[:len(trimmed)-len(ext)]
}

func capASCII(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	cut := s[:maxLen]
	if idx := strings.LastIndexByte(cut, ' '); idx > 0 {
		return strings.TrimSpace(cut[:idx])
	}
	return cut
}
