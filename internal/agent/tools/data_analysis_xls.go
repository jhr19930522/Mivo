package tools

import (
	"os"

	"github.com/Tencent/WeKnora/internal/basisimport"
)

// prepareExcelForDuckDB returns a path DuckDB's read_xlsx can open.
// A legacy OLE workbook is converted to a temporary .xlsx; the cleanup
// function removes that file. Anything else, including a .xls that is
// really a renamed .xlsx, is returned unchanged.
func prepareExcelForDuckDB(filename string) (string, func(), error) {
	noop := func() {}
	ole, err := isOLECompoundFile(filename)
	if err != nil {
		return "", noop, err
	}
	if !ole {
		return filename, noop, nil
	}
	converted, err := convertLegacyXLSToXLSX(filename)
	if err != nil {
		return "", noop, err
	}
	cleanup := func() {
		_ = os.Remove(converted)
	}
	return converted, cleanup, nil
}

func isOLECompoundFile(filename string) (bool, error) {
	return basisimport.IsOLECompoundFile(filename)
}

func convertLegacyXLSToXLSX(filename string) (string, error) {
	return basisimport.ConvertLegacyXLSToXLSX(filename)
}

func uniqueExcelSheetName(name string, index int, used map[string]struct{}) string {
	return basisimport.UniqueExcelSheetName(name, index, used)
}
