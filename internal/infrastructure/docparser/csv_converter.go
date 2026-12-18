package docparser

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Tencent/WeKnora/internal/types"
)

// CSVRowModeOverride switches SimpleFormatReader's CSV output from a GFM
// Markdown table to ExcelParser-compatible "header: value,..." lines (one line
// per data row) with sheet row SourceBlocks for StrategyRow ingestion.
const CSVRowModeOverride = "csv_row_mode"

// Match the maximum size of a single Markdown entry extracted from a parser
// result package. The upload cap alone cannot bound padding of ragged CSV rows.
const maxCSVMarkdownBytes = maxZipEntryBytes

// ErrCSVMarkdownTooLarge marks deterministic CSV expansion failures.
// Callers should report the failure without retrying the same document.
var ErrCSVMarkdownTooLarge = errors.New("CSV conversion exceeds maximum Markdown size")

func csvToMarkdown(data []byte) (string, error) {
	return csvToMarkdownContext(context.Background(), data, maxCSVMarkdownBytes)
}

func csvToMarkdownContext(ctx context.Context, data []byte, limit int) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	// Excel's "CSV UTF-8" export starts with a byte order mark.
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	rows, width, contentBytes := 0, 0, 0
	reader := newCSVReader(ctx, data)
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		record, err := reader.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
		rows++
		width = max(width, len(record))
		for _, cell := range record {
			size, err := csvEscapedSize(ctx, cell, limit-contentBytes)
			if errors.Is(err, ErrCSVMarkdownTooLarge) {
				return "", csvSizeError(limit)
			}
			if err != nil {
				return "", err
			}
			contentBytes += size
		}
		// Check after every row: a late wide row also widens all preceding rows.
		if _, err := csvMarkdownSize(rows, width, contentBytes, limit); err != nil {
			return "", err
		}
	}
	if rows == 0 {
		return "", nil
	}
	size, err := csvMarkdownSize(rows, width, contentBytes, limit)
	if err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}

	// Re-read the input rather than retain every record. Grow only after the
	// entire output has passed preflight; rejected inputs allocate no table.
	var out strings.Builder
	out.Grow(size)
	reader = newCSVReader(ctx, data)
	for row := 0; row < rows; row++ {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		record, err := reader.Read()
		if err != nil {
			return "", err
		}
		out.WriteString("| ")
		for col := 0; col < width; col++ {
			if col%1024 == 0 {
				if err := ctx.Err(); err != nil {
					return "", err
				}
			}
			if col > 0 {
				out.WriteString(" | ")
			}
			if col < len(record) {
				writer := csvContextWriter{ctx: ctx, out: &out}
				if _, err := csvCellReplacer.WriteString(writer, record[col]); err != nil {
					return "", err
				}
			}
		}
		out.WriteString(" |\n")
		if row == 0 {
			out.WriteByte('|')
			for col := 0; col < width; col++ {
				if col%1024 == 0 {
					if err := ctx.Err(); err != nil {
						return "", err
					}
				}
				out.WriteString(" --- |")
			}
			out.WriteByte('\n')
		}
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return out.String(), nil
}

func csvSizeError(limit int) error {
	return fmt.Errorf("%w: table would render beyond the limit (%d bytes); reduce the number of rows or columns",
		ErrCSVMarkdownTooLarge, limit)
}

// A row needs 3*width+2 framing bytes; the separator needs 6*width+2.
// Divide before multiplying so even extreme row/column counts cannot overflow.
func csvMarkdownSize(rows, width, contentBytes, limit int) (int, error) {
	if limit < 2 || width > (limit-2)/6 {
		return 0, csvSizeError(limit)
	}
	size := 6*width + 2
	if contentBytes > limit-size {
		return 0, csvSizeError(limit)
	}
	size += contentBytes
	rowBytes := 3*width + 2
	if rows > (limit-size)/rowBytes {
		return 0, csvSizeError(limit)
	}
	return size + rows*rowBytes, nil
}

// Count the exact bytes csvCellReplacer will emit without allocating the
// escaped string. CRLF is replaced once, matching strings.Replacer's ordering.
func csvEscapedSize(ctx context.Context, cell string, remaining int) (int, error) {
	size := 0
	for i := 0; i < len(cell); i++ {
		if i%4096 == 0 {
			if err := ctx.Err(); err != nil {
				return 0, err
			}
		}
		n := 1
		switch cell[i] {
		case '\\', '|':
			n = 2
		case '\r':
			n = 6
			if i+1 < len(cell) && cell[i+1] == '\n' {
				i++
			}
		case '\n':
			n = 6
		}
		if n > remaining-size {
			return 0, ErrCSVMarkdownTooLarge
		}
		size += n
	}
	return size, nil
}

func newCSVReader(ctx context.Context, data []byte) *csv.Reader {
	reader := csv.NewReader(csvContextReader{ctx: ctx, reader: bytes.NewReader(data)})
	reader.LazyQuotes = true
	reader.TrimLeadingSpace = true
	reader.FieldsPerRecord = -1
	reader.ReuseRecord = true
	return reader
}

type csvContextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r csvContextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(p)
}

type csvContextWriter struct {
	ctx context.Context
	out *strings.Builder
}

func (w csvContextWriter) Write(p []byte) (int, error) {
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}
	return w.out.Write(p)
}

func (w csvContextWriter) WriteString(s string) (int, error) {
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}
	return w.out.WriteString(s)
}

var csvRowLineBreakReplacer = strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ")

func parseBoolOverride(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

// csvToRowKeyValueContext converts CSV bytes into one "header: value,..." line
// per non-empty data row, matching ExcelParser's xlsx_first_row_as_header +
// xlsx_single_line_rows output. Each emitted line gets an exact 1-based sheet
// row SourceBlock.
func csvToRowKeyValueContext(ctx context.Context, data []byte, limit int) (string, []types.SourceBlock, error) {
	if err := ctx.Err(); err != nil {
		return "", nil, err
	}
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	reader := newCSVReader(ctx, data)

	firstRecord, err := reader.Read()
	if err == io.EOF {
		return "", nil, nil
	}
	if err != nil {
		return "", nil, err
	}
	firstRow := append([]string(nil), firstRecord...)

	secondRecord, err := reader.Read()
	if err != nil && err != io.EOF {
		return "", nil, err
	}

	var (
		out      strings.Builder
		blocks   []types.SourceBlock
		runePos  int
		headers  []string
		usedHdrs map[string]struct{}
	)

	emitRow := func(rowNum int, cells []string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		pairs := make([]string, 0, len(cells))
		for col, raw := range cells {
			val := strings.TrimSpace(csvRowLineBreakReplacer.Replace(raw))
			if val == "" {
				continue
			}
			label := csvRowColumnLabel(col, headers, usedHdrs)
			pairs = append(pairs, label+": "+val)
		}
		if len(pairs) == 0 {
			return nil
		}
		line := strings.Join(pairs, ",") + "\n"
		if limit > 0 && out.Len()+len(line) > limit {
			return csvSizeError(limit)
		}
		start := runePos
		lineRunes := utf8.RuneCountInString(line)
		end := start + lineRunes
		out.WriteString(line)
		blocks = append(blocks, types.SourceBlock{
			Start: start,
			End:   end,
			Locator: types.SourceLocator{
				Type:     types.SourceLocatorSheet,
				Mapping:  "exact",
				RowStart: rowNum,
				RowEnd:   rowNum,
			},
		})
		runePos = end
		return nil
	}

	// Single-row CSV: do not consume the only row as headers (matches ExcelParser).
	if err == io.EOF {
		headers = make([]string, len(firstRow))
		for i := range firstRow {
			headers[i] = excelColumnLetter(i + 1)
		}
		if err := emitRow(1, firstRow); err != nil {
			return "", nil, err
		}
		return out.String(), blocks, nil
	}

	headers, usedHdrs = stableCSVHeaderLabels(firstRow)
	if err := emitRow(2, secondRecord); err != nil {
		return "", nil, err
	}

	for rowNum := 3; ; rowNum++ {
		if err := ctx.Err(); err != nil {
			return "", nil, err
		}
		record, err := reader.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", nil, err
		}
		if err := emitRow(rowNum, record); err != nil {
			return "", nil, err
		}
	}

	return out.String(), blocks, nil
}

func stableCSVHeaderLabels(values []string) ([]string, map[string]struct{}) {
	labels := make([]string, 0, len(values))
	used := make(map[string]struct{}, len(values))
	counts := make(map[string]int, len(values))
	for i, raw := range values {
		label := strings.TrimSpace(csvRowLineBreakReplacer.Replace(raw))
		if label == "" {
			label = excelColumnLetter(i + 1)
		}
		count := counts[label] + 1
		unique := label
		if count > 1 {
			unique = label + "_" + strconv.Itoa(count)
		}
		for _, exists := used[unique]; exists; _, exists = used[unique] {
			count++
			unique = label + "_" + strconv.Itoa(count)
		}
		counts[label] = count
		used[unique] = struct{}{}
		labels = append(labels, unique)
	}
	return labels, used
}

func csvRowColumnLabel(col int, headers []string, used map[string]struct{}) string {
	if col < len(headers) {
		return headers[col]
	}
	base := excelColumnLetter(col + 1)
	if used == nil {
		return base
	}
	if _, exists := used[base]; !exists {
		return base
	}
	for suffix := 2; ; suffix++ {
		candidate := base + "_" + strconv.Itoa(suffix)
		if _, exists := used[candidate]; !exists {
			return candidate
		}
	}
}

func excelColumnLetter(index int) string {
	if index <= 0 {
		return "A"
	}
	var buf [8]byte
	pos := len(buf)
	for index > 0 {
		index--
		pos--
		buf[pos] = byte('A' + index%26)
		index /= 26
	}
	return string(buf[pos:])
}
