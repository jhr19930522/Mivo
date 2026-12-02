package types

import (
	"database/sql/driver"
	"encoding/json"
	"errors"
)

// Source locator types. A locator points from a chunk back into the original
// uploaded file so a citation can open the file at the cited place. Every
// ordinal (page, slide, block, section, row) is 1-based.
const (
	// SourceLocatorPDF is a PDF page, optionally narrowed to a region.
	SourceLocatorPDF = "pdf"
	// SourceLocatorDocx is the Nth body-level paragraph or table of a Word file.
	SourceLocatorDocx = "docx"
	// SourceLocatorSlide is a presentation slide.
	SourceLocatorSlide = "slide"
	// SourceLocatorSheet is a row range of a spreadsheet sheet.
	SourceLocatorSheet = "sheet"
	// SourceLocatorText is a rune range of a plain-text original (md, txt, json).
	SourceLocatorText = "text"
	// SourceLocatorTime is a time range of an audio original.
	SourceLocatorTime = "time"
	// SourceLocatorSection is an EPUB spine item.
	SourceLocatorSection = "section"
)

// SourceLocatorQuoteMax caps display snippets, not stored source evidence.
const SourceLocatorQuoteMax = 300

// SourceLocator is one position in an original file. Only the fields of its
// Type are set; zero values are omitted from JSON and read back as zero.
type SourceLocator struct {
	Type string `json:"type"`
	// Mapping records verified text-to-source alignment. Empty means legacy.
	Mapping string `json:"mapping,omitempty"`
	// Partial means some of the chunk has no source mapping.
	Partial bool `json:"partial,omitempty"`
	// SourceID identifies a block within the parser result, not a rendered item.
	SourceID string `json:"source_id,omitempty"`
	// SourceHash binds the locator to the knowledge record’s source revision hash.
	SourceHash string `json:"source_hash,omitempty"`
	// Page is the 1-based PDF page.
	Page int `json:"page,omitempty"`
	// BBox is [x0, y0, x1, y1] as fractions of the page width and height,
	// origin at the top-left corner of the rendered page.
	BBox []float64 `json:"bbox,omitempty"`
	// Block is the 1-based index among a Word file's body paragraphs and tables.
	Block int `json:"block,omitempty"`
	// Slide is the 1-based slide number in presentation order.
	Slide int `json:"slide,omitempty"`
	// Sheet is the spreadsheet sheet name; RowStart/RowEnd are its 1-based
	// row numbers as shown by spreadsheet applications.
	Sheet    string `json:"sheet,omitempty"`
	RowStart int    `json:"row_start,omitempty"`
	RowEnd   int    `json:"row_end,omitempty"`
	// Start/End are rune offsets into the original text file.
	Start int `json:"start,omitempty"`
	End   int `json:"end,omitempty"`
	// LineStart/LineEnd are 1-based inclusive line numbers for Markdown, TXT,
	// and source code files.
	LineStart int `json:"line_start,omitempty"`
	LineEnd   int `json:"line_end,omitempty"`
	// StartMs/EndMs bound an audio segment.
	StartMs int64 `json:"start_ms,omitempty"`
	EndMs   int64 `json:"end_ms,omitempty"`
	// Section is the 1-based EPUB spine index.
	Section int `json:"section,omitempty"`
	// Title names the section or slide when the source has one.
	Title string `json:"title,omitempty"`
	// Quote is the complete cited overlap as parsed. Viewers match it
	// inside the rendered original and against the
	// answer sentence that cites the chunk.
	Quote string `json:"quote,omitempty"`
}

// SourceBlock ties a rune range of a parser's Markdown output to the place in
// the original file it came from.
type SourceBlock struct {
	Start   int
	End     int
	Locator SourceLocator
}

// SearchHitAnchor summarizes the primary jump/highlight coordinates for a
// retrieved Chunk so search UIs can display location badges and anchor the
// slide-over reading drawer directly without an extra chunk round-trip.
type SearchHitAnchor struct {
	Type      string `json:"type,omitempty"`
	PageNo    int    `json:"page_no,omitempty"`
	Sheet     string `json:"sheet,omitempty"`
	RowStart  int    `json:"row_start,omitempty"`
	RowEnd    int    `json:"row_end,omitempty"`
	LineStart int    `json:"line_start,omitempty"`
	LineEnd   int    `json:"line_end,omitempty"`
	CharStart int    `json:"char_start,omitempty"`
	CharEnd   int    `json:"char_end,omitempty"`
	Excerpt   string `json:"excerpt,omitempty"`
}

// BuildSearchHitAnchor derives a primary SearchHitAnchor from a chunk's
// SourceLocators and matched excerpt. Returns nil when no structural locator
// is present.
func BuildSearchHitAnchor(locators SourceLocators, matchedContent, content string) *SearchHitAnchor {
	if len(locators) == 0 {
		return nil
	}
	primary := locators[0]
	for _, loc := range locators {
		if loc.Mapping == "exact" {
			primary = loc
			break
		}
	}
	anchor := &SearchHitAnchor{
		Type:      primary.Type,
		PageNo:    primary.Page,
		Sheet:     primary.Sheet,
		RowStart:  primary.RowStart,
		RowEnd:    primary.RowEnd,
		LineStart: primary.LineStart,
		LineEnd:   primary.LineEnd,
		CharStart: primary.Start,
		CharEnd:   primary.End,
	}
	if anchor.PageNo == 0 && primary.Type == SourceLocatorSlide && primary.Slide > 0 {
		anchor.PageNo = primary.Slide
	}
	if anchor.RowStart > 0 && anchor.RowEnd < anchor.RowStart {
		anchor.RowEnd = anchor.RowStart
	}
	if anchor.LineStart > 0 && anchor.LineEnd < anchor.LineStart {
		anchor.LineEnd = anchor.LineStart
	}
	for _, candidate := range []string{matchedContent, primary.Quote, content} {
		if trimmed := trimAnchorExcerpt(candidate); trimmed != "" {
			anchor.Excerpt = trimmed
			break
		}
	}
	if anchor.PageNo == 0 && anchor.Sheet == "" && anchor.RowStart == 0 &&
		anchor.LineStart == 0 && anchor.CharEnd == 0 && anchor.Excerpt == "" {
		return nil
	}
	return anchor
}

func trimAnchorExcerpt(s string) string {
	var b []rune
	prevSpace := true
	for _, r := range s {
		if r == ' ' || r == '\t' || r == '\n' || r == '\r' {
			if !prevSpace {
				b = append(b, ' ')
				prevSpace = true
			}
			continue
		}
		b = append(b, r)
		prevSpace = false
		if len(b) >= SourceLocatorQuoteMax {
			break
		}
	}
	for len(b) > 0 && b[len(b)-1] == ' ' {
		b = b[:len(b)-1]
	}
	return string(b)
}

// EnrichSearchResultAnchors returns a slice where every result carrying
// SourceLocators has its derived Anchor populated without mutating input
// pointers.
func EnrichSearchResultAnchors(results []*SearchResult) []*SearchResult {
	if len(results) == 0 {
		return results
	}
	out := make([]*SearchResult, len(results))
	for i, r := range results {
		if r == nil {
			continue
		}
		if r.Anchor != nil || len(r.SourceLocators) == 0 {
			out[i] = r
			continue
		}
		cp := *r
		cp.Anchor = BuildSearchHitAnchor(r.SourceLocators, r.MatchedContent, r.Content)
		out[i] = &cp
	}
	return out
}

// SourceLocators is the per-chunk locator list, stored as a JSON column.
type SourceLocators []SourceLocator

// Scan implements sql.Scanner.
func (s *SourceLocators) Scan(value interface{}) error {
	if value == nil {
		*s = nil
		return nil
	}
	var raw []byte
	switch v := value.(type) {
	case []byte:
		raw = v
	case string:
		raw = []byte(v)
	default:
		return errors.New("SourceLocators: type assertion to []byte or string failed")
	}
	if len(raw) == 0 || string(raw) == "null" {
		*s = nil
		return nil
	}
	return json.Unmarshal(raw, s)
}

// Value implements driver.Valuer. An empty list is stored as NULL.
func (s SourceLocators) Value() (driver.Value, error) {
	if len(s) == 0 {
		return nil, nil
	}
	b, err := json.Marshal([]SourceLocator(s))
	if err != nil {
		return nil, err
	}
	return string(b), nil
}
