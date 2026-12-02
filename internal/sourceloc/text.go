package sourceloc

import (
	"strings"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/utils/textencoding"
)

// passThroughTextTypes lists Markdown, plain-text, and code/config extensions
// whose raw text passes through unchanged and can anchor directly onto rune
// offsets and 1-based line numbers.
var passThroughTextTypes = map[string]bool{
	"md": true, "markdown": true, "mdown": true, "mkd": true, "mdx": true,
	"txt": true, "text": true, "log": true, "out": true, "err": true,
	"json": true, "jsonc": true, "json5": true, "geojson": true, "jsonl": true, "ndjson": true,
	"xml": true, "xsl": true, "xsd": true, "dtd": true,
	"html": true, "htm": true, "xhtml": true,
	"css": true, "scss": true, "less": true, "sass": true, "styl": true,
	"js": true, "mjs": true, "cjs": true, "jsx": true,
	"ts": true, "tsx": true, "mts": true, "cts": true,
	"vue": true, "svelte": true, "astro": true,
	"py": true, "pyi": true, "pyw": true,
	"java": true, "kt": true, "kts": true, "scala": true, "groovy": true, "gradle": true,
	"go": true, "rs": true, "rb": true, "php": true, "cs": true, "fs": true, "fsx": true,
	"c": true, "h": true, "cc": true, "cpp": true, "cxx": true, "hpp": true, "hxx": true, "hh": true,
	"swift": true, "mm": true,
	"sh": true, "bash": true, "zsh": true, "fish": true, "ps1": true, "bat": true, "cmd": true,
	"yaml": true, "yml": true, "toml": true, "ini": true, "cfg": true, "conf": true, "config": true,
	"env": true, "properties": true, "editorconfig": true, "gitignore": true, "dockerignore": true,
	"sql": true, "graphql": true, "gql": true, "proto": true, "prisma": true,
	"r": true, "lua": true, "pl": true, "pm": true, "tcl": true,
	"dart": true, "ex": true, "exs": true, "erl": true, "hrl": true, "hs": true, "lhs": true,
	"ml": true, "mli": true, "clj": true, "cljs": true, "cljc": true, "lisp": true, "el": true,
	"vim": true, "diff": true, "patch": true,
	"makefile": true, "mk": true, "cmake": true, "dockerfile": true,
	"tf": true, "hcl": true, "nix": true, "zig": true, "nim": true,
	"rst": true, "adoc": true, "asciidoc": true, "org": true, "tex": true, "latex": true,
	"lock": true, "sum": true, "mod": true,
}

// SupportsPassThroughText reports whether fileType is a Markdown, plain-text,
// or code/config format that can carry verbatim text & line anchors.
func SupportsPassThroughText(fileType string) bool {
	return passThroughTextTypes[normalizeType(fileType)]
}

// PassThroughTextBlocks emits text/line source blocks when a text, Markdown, or
// code file passed through verbatim (tolerating UTF-8 BOM, encoding decode, and
// CRLF-to-LF normalization). Returns nil when the parser rewrote the content or
// fileType is not a text/code format.
func PassThroughTextBlocks(fileType string, rawData []byte, markdownContent string) []types.SourceBlock {
	if !SupportsPassThroughText(fileType) || len(rawData) == 0 || markdownContent == "" {
		return nil
	}
	rawStr := string(rawData)
	if markdownContent == rawStr {
		return passThroughTextBlocksBOM(markdownContent)
	}
	decoded := string(textencoding.Decode(rawData))
	if markdownContent == decoded {
		return passThroughTextBlocksBOM(markdownContent)
	}
	normalizedRaw := strings.ReplaceAll(strings.ReplaceAll(decoded, "\r\n", "\n"), "\r", "\n")
	if markdownContent == normalizedRaw {
		return passThroughTextBlocksBOM(markdownContent)
	}
	return nil
}

// passThroughTextBlocksBOM maps a verbatim text original onto itself. Text
// locators count from after a UTF-8 BOM, since viewers decode the file without
// it; the blocks still cover the markdown, BOM included.
func passThroughTextBlocksBOM(content string) []types.SourceBlock {
	body, hasBOM := strings.CutPrefix(content, "\ufeff")
	blocks := TextBlocks(body)
	if hasBOM {
		for i := range blocks {
			blocks[i].Start++
			blocks[i].End++
		}
	}
	return blocks
}

// TextBlocks splits a plain-text original (Markdown, TXT, source code) that the
// parser passed through unchanged into paragraph blocks whose text locators
// point at the same rune ranges and 1-based line ranges of the original file.
func TextBlocks(content string) []types.SourceBlock {
	var blocks []types.SourceBlock
	start := -1 // rune offset where the current paragraph starts
	startLine := 0
	lastTextLine := 0
	pos := 0
	lineNo := 1
	blankRun := 0
	emit := func(end int) {
		if start >= 0 && end > start {
			lineEnd := lastTextLine
			if lineEnd < startLine {
				lineEnd = startLine
			}
			blocks = append(blocks, types.SourceBlock{
				Start: start, End: end,
				Locator: types.SourceLocator{
					Type:      types.SourceLocatorText,
					Mapping:   "exact",
					Start:     start,
					End:       end,
					LineStart: startLine,
					LineEnd:   lineEnd,
				},
			})
		}
		start = -1
		startLine = 0
		lastTextLine = 0
	}
	lineHasText := false
	lineStart := 0
	for _, r := range content {
		switch r {
		case '\n':
			if !lineHasText {
				blankRun++
				if blankRun == 1 {
					emit(lineStart)
				}
			} else {
				blankRun = 0
			}
			lineHasText = false
			lineNo++
			lineStart = pos + 1
		case ' ', '\t', '\r':
		default:
			if !lineHasText && start < 0 {
				start = lineStart
				startLine = lineNo
			}
			lineHasText = true
			lastTextLine = lineNo
		}
		pos++
	}
	emit(pos)
	return blocks
}
