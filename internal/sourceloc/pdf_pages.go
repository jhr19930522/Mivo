package sourceloc

import (
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/Tencent/WeKnora/internal/types"
)

// PDFPageText holds the extracted text of a single 1-based PDF page.
type PDFPageText struct {
	Page int
	Text string
}

// ExtractPDFPageTexts reconstructs 1-based per-page text in page order from a
// parsed PDF's MarkdownContent and PDF SourceBlocks.
func ExtractPDFPageTexts(markdown string, blocks []types.SourceBlock) []PDFPageText {
	if markdown == "" || len(blocks) == 0 {
		return nil
	}
	runes := []rune(markdown)
	n := len(runes)
	sorted := append([]types.SourceBlock(nil), blocks...)
	SortBlocks(sorted)

	byPage := make(map[int]*strings.Builder)
	pageNums := make([]int, 0)
	for _, b := range sorted {
		if b.Locator.Type != types.SourceLocatorPDF || b.Locator.Page < 1 {
			continue
		}
		lo := max(0, b.Start)
		hi := min(n, b.End)
		if hi <= lo {
			continue
		}
		sb, ok := byPage[b.Locator.Page]
		if !ok {
			sb = &strings.Builder{}
			byPage[b.Locator.Page] = sb
			pageNums = append(pageNums, b.Locator.Page)
		} else if sb.Len() > 0 {
			sb.WriteByte('\n')
		}
		sb.WriteString(string(runes[lo:hi]))
	}
	if len(pageNums) == 0 {
		return nil
	}
	sort.Ints(pageNums)
	pages := make([]PDFPageText, 0, len(pageNums))
	for _, p := range pageNums {
		pages = append(pages, PDFPageText{
			Page: p,
			Text: byPage[p].String(),
		})
	}
	return pages
}

// AlignMarkdownToPDFPages maps paragraphs of an Office Document's parsed
// Markdown (e.g. .doc/.docx/.ppt/.pptx) onto 1-based page numbers of its
// converted preview PDF. Matching normalizes away Markdown markup and
// LibreOffice line wraps while advancing monotonically in document order so
// repeated paragraphs resolve to the right page.
func AlignMarkdownToPDFPages(markdown string, pages []PDFPageText) []types.SourceBlock {
	if markdown == "" || len(pages) == 0 {
		return nil
	}
	orderedPages := make([]PDFPageText, 0, len(pages))
	for _, p := range pages {
		if p.Page >= 1 {
			orderedPages = append(orderedPages, p)
		}
	}
	if len(orderedPages) == 0 {
		return nil
	}
	sort.Slice(orderedPages, func(i, j int) bool { return orderedPages[i].Page < orderedPages[j].Page })

	normPages := make([]string, len(orderedPages))
	for i, p := range orderedPages {
		normPages[i] = normalizeMarkdown(p.Text).text
	}

	paragraphs := TextBlocks(markdown)
	if len(paragraphs) == 0 {
		return nil
	}
	runes := []rune(markdown)
	var out []types.SourceBlock
	curPageIdx := 0
	curOffset := 0

	findForward := func(key string) (pageIdx int, nextOffset int, ok bool) {
		for idx := curPageIdx; idx < len(normPages); idx++ {
			from := 0
			if idx == curPageIdx {
				from = curOffset
			}
			if from > len(normPages[idx]) {
				continue
			}
			if rel := strings.Index(normPages[idx][from:], key); rel >= 0 {
				return idx, from + rel + len(key), true
			}
			// Handle a paragraph that wraps across a page break from idx to idx+1.
			if idx+1 < len(normPages) && normPages[idx] != "" && normPages[idx+1] != "" {
				tailStart := max(from, len(normPages[idx])-len(key))
				if tailStart < len(normPages[idx]) {
					joined := normPages[idx][tailStart:] + normPages[idx+1]
					if rel := strings.Index(joined, key); rel >= 0 && tailStart+rel < len(normPages[idx]) {
						// Paragraph starts on page idx and spills into idx+1.
						spill := (tailStart + rel + len(key)) - len(normPages[idx])
						if spill > 0 {
							return idx, len(normPages[idx]), true
						}
						return idx, tailStart + rel + len(key), true
					}
				}
			}
		}
		return -1, 0, false
	}

	findUniqueAnywhere := func(key string) (pageIdx int, nextOffset int, ok bool) {
		hitIdx := -1
		hitOff := 0
		for idx, np := range normPages {
			at := strings.Index(np, key)
			if at < 0 {
				continue
			}
			if hitIdx >= 0 || strings.Index(np[at+1:], key) >= 0 {
				return -1, 0, false
			}
			hitIdx = idx
			hitOff = at + len(key)
		}
		if hitIdx >= 0 {
			return hitIdx, hitOff, true
		}
		return -1, 0, false
	}

	matchByLines := func(paraText string) (pageIdx int, ok bool) {
		lines := strings.Split(paraText, "\n")
		votes := make(map[int]int)
		bestPage, bestVotes := -1, 0
		for _, ln := range lines {
			key := normalizeMarkdown(ln).text
			if utf8.RuneCountInString(key) < 4 {
				continue
			}
			if idx, _, matched := findForward(key); matched {
				votes[idx]++
				if votes[idx] > bestVotes {
					bestVotes = votes[idx]
					bestPage = idx
				}
			}
		}
		if bestPage >= 0 && bestVotes > 0 {
			return bestPage, true
		}
		return -1, false
	}

	for _, para := range paragraphs {
		paraText := string(runes[para.Start:para.End])
		key := normalizeMarkdown(paraText).text
		if utf8.RuneCountInString(key) < alignMinRunes {
			continue
		}
		matchedIdx, nextOff, ok := findForward(key)
		if !ok {
			if uniqueIdx, uniqueOff, uniqueOK := findUniqueAnywhere(key); uniqueOK {
				matchedIdx, nextOff, ok = uniqueIdx, uniqueOff, true
			}
		}
		if !ok {
			if lineIdx, lineOK := matchByLines(paraText); lineOK {
				matchedIdx, nextOff, ok = lineIdx, 0, true
			}
		}
		if !ok {
			continue
		}
		out = append(out, types.SourceBlock{
			Start: para.Start,
			End:   para.End,
			Locator: types.SourceLocator{
				Type:    types.SourceLocatorPDF,
				Page:    orderedPages[matchedIdx].Page,
				Mapping: "exact",
			},
		})
		if matchedIdx > curPageIdx {
			curPageIdx = matchedIdx
			curOffset = nextOff
		} else if matchedIdx == curPageIdx && nextOff > curOffset {
			curOffset = nextOff
		}
	}
	return out
}

// ConvertSlideBlocksToPDF converts presentation slide blocks (type="slide") into
// 1:1 preview PDF page blocks (type="pdf", page=slide, mapping="exact") since
// LibreOffice exports one presentation slide per PDF page (ADR-0004).
func ConvertSlideBlocksToPDF(blocks []types.SourceBlock) []types.SourceBlock {
	if len(blocks) == 0 {
		return nil
	}
	var out []types.SourceBlock
	for _, b := range blocks {
		if b.Locator.Type != types.SourceLocatorSlide || b.Locator.Slide < 1 {
			continue
		}
		loc := b.Locator
		loc.Type = types.SourceLocatorPDF
		loc.Page = b.Locator.Slide
		loc.Mapping = "exact"
		out = append(out, types.SourceBlock{
			Start:   b.Start,
			End:     b.End,
			Locator: loc,
		})
	}
	return out
}

// NormalizeVerifiedSourceBlocks stamps Mapping="exact" on parser-supplied
// structural locators (such as ExcelParser row blocks) that carry verified
// coordinates without explicitly setting Mapping.
func NormalizeVerifiedSourceBlocks(blocks []types.SourceBlock) {
	for i := range blocks {
		loc := &blocks[i].Locator
		if loc.Mapping == "" && loc.Type == types.SourceLocatorSheet && loc.RowStart > 0 {
			loc.Mapping = "exact"
		}
	}
}
