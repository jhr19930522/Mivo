package basisimport

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/shakinm/xlsReader/xls"
	"github.com/xuri/excelize/v2"
)

var oleCompoundHeader = []byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1}

// IsOLECompoundBytes reports whether data begins with the legacy OLE Compound File
// magic header used by BIFF .xls workbooks.
func IsOLECompoundBytes(data []byte) bool {
	if len(data) < len(oleCompoundHeader) {
		return false
	}
	return bytes.Equal(data[:len(oleCompoundHeader)], oleCompoundHeader)
}

// IsOLECompoundFile reports whether the file at filename begins with the legacy
// OLE Compound File magic header used by BIFF .xls workbooks.
func IsOLECompoundFile(filename string) (bool, error) {
	f, err := os.Open(filename)
	if err != nil {
		return false, err
	}
	defer func() { _ = f.Close() }()
	header := make([]byte, len(oleCompoundHeader))
	if _, err := io.ReadFull(f, header); err != nil {
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			return false, nil
		}
		return false, err
	}
	return bytes.Equal(header, oleCompoundHeader), nil
}

// ConvertLegacyXLSToXLSX converts a legacy BIFF .xls file on disk into a temporary
// .xlsx file and returns its path. The caller is responsible for removing the file.
func ConvertLegacyXLSToXLSX(filename string) (string, error) {
	workbook, err := xls.OpenFile(filename)
	if err != nil {
		return "", fmt.Errorf("read xls workbook: %w", err)
	}
	out, err := convertXLSWorkbookToExcelize(workbook, filename)
	if err != nil {
		return "", err
	}
	defer func() { _ = out.Close() }()

	tmp, err := os.CreateTemp("", "weknora-xls-*.xlsx")
	if err != nil {
		return "", err
	}
	tmpPath := tmp.Name()
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return "", err
	}
	if err := out.SaveAs(tmpPath); err != nil {
		_ = os.Remove(tmpPath)
		return "", err
	}
	return tmpPath, nil
}

// ConvertLegacyXLSBytesToXLSX converts legacy BIFF .xls bytes in memory into
// OOXML .xlsx bytes without writing temporary files.
func ConvertLegacyXLSBytesToXLSX(data []byte) ([]byte, error) {
	workbook, err := xls.OpenReader(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("read xls workbook: %w", err)
	}
	out, err := convertXLSWorkbookToExcelize(workbook, "<bytes>")
	if err != nil {
		return nil, err
	}
	defer func() { _ = out.Close() }()

	buf, err := out.WriteToBuffer()
	if err != nil {
		return nil, fmt.Errorf("encode converted xlsx: %w", err)
	}
	return buf.Bytes(), nil
}

// OpenWorkbook opens either a modern .xlsx workbook (including a renamed .xls that is
// really OOXML) or a legacy BIFF .xls workbook from disk. Calling cleanup closes the
// excelize file and removes any temporary converted file.
func OpenWorkbook(path string) (*excelize.File, func(), error) {
	noop := func() {}
	ole, err := IsOLECompoundFile(path)
	if err != nil {
		return nil, noop, err
	}
	target := path
	var tmpPath string
	if ole {
		converted, err := ConvertLegacyXLSToXLSX(path)
		if err != nil {
			return nil, noop, err
		}
		target = converted
		tmpPath = converted
	}
	f, err := excelize.OpenFile(target)
	if err != nil {
		if tmpPath != "" {
			_ = os.Remove(tmpPath)
		}
		return nil, noop, fmt.Errorf("open workbook %s: %w", path, err)
	}
	cleanup := func() {
		_ = f.Close()
		if tmpPath != "" {
			_ = os.Remove(tmpPath)
		}
	}
	return f, cleanup, nil
}

// OpenWorkbookReader opens either a modern .xlsx workbook or a legacy BIFF .xls workbook
// from an io.Reader. Calling cleanup closes the returned excelize file.
func OpenWorkbookReader(name string, r io.Reader) (*excelize.File, func(), error) {
	noop := func() {}
	if r == nil {
		return nil, noop, fmt.Errorf("open workbook %s: nil reader", name)
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, noop, fmt.Errorf("read workbook %s: %w", name, err)
	}
	if len(data) == 0 {
		return nil, noop, fmt.Errorf("open workbook %s: empty workbook", name)
	}
	if IsOLECompoundBytes(data) {
		converted, err := ConvertLegacyXLSBytesToXLSX(data)
		if err != nil {
			return nil, noop, fmt.Errorf("convert legacy xls %s: %w", name, err)
		}
		data = converted
	}
	f, err := excelize.OpenReader(bytes.NewReader(data))
	if err != nil {
		return nil, noop, fmt.Errorf("open workbook %s: %w", name, err)
	}
	cleanup := func() {
		_ = f.Close()
	}
	return f, cleanup, nil
}

func convertXLSWorkbookToExcelize(workbook xls.Workbook, source string) (*excelize.File, error) {
	out := excelize.NewFile()
	used := map[string]struct{}{}
	wrote := false
	for i := 0; i < workbook.GetNumberSheets(); i++ {
		sheet, err := workbook.GetSheet(i)
		if err != nil || sheet == nil {
			continue
		}
		name := UniqueExcelSheetName(sheet.GetName(), i, used)
		if !wrote {
			if err := out.SetSheetName("Sheet1", name); err != nil {
				_ = out.Close()
				return nil, err
			}
			wrote = true
		} else if _, err := out.NewSheet(name); err != nil {
			_ = out.Close()
			return nil, err
		}
		for r := 0; r < sheet.GetNumberRows(); r++ {
			row, err := sheet.GetRow(r)
			if err != nil || row == nil {
				continue
			}
			for c, col := range row.GetCols() {
				if col == nil {
					continue
				}
				value := col.GetString()
				if value == "" {
					continue
				}
				cell, err := excelize.CoordinatesToCellName(c+1, r+1)
				if err != nil {
					_ = out.Close()
					return nil, err
				}
				if err := out.SetCellValue(name, cell, value); err != nil {
					_ = out.Close()
					return nil, err
				}
			}
		}
	}
	if !wrote {
		_ = out.Close()
		return nil, fmt.Errorf("xls workbook %s has no sheets", source)
	}
	return out, nil
}

// UniqueExcelSheetName sanitizes an Excel sheet name (stripping reserved characters,
// truncating to 31 runes, and deduplicating against used).
func UniqueExcelSheetName(name string, index int, used map[string]struct{}) string {
	name = strings.Map(func(r rune) rune {
		switch r {
		case ':', '\\', '/', '?', '*', '[', ']':
			return '_'
		default:
			return r
		}
	}, strings.TrimSpace(name))
	if name == "" {
		name = fmt.Sprintf("Sheet%d", index+1)
	}
	name = trimRunes(name, 31)
	base := name
	for n := 2; ; n++ {
		if _, ok := used[name]; !ok {
			used[name] = struct{}{}
			return name
		}
		suffix := fmt.Sprintf("_%d", n)
		name = trimRunes(base, 31-utf8.RuneCountInString(suffix)) + suffix
	}
}

func trimRunes(s string, n int) string {
	if n <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	return string(runes[:n])
}
