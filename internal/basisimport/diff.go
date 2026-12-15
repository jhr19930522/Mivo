package basisimport

import "strings"

// StandardItemSnapshot is a read-only view of an existing Standard Basis Reporting Item
// used to compare regulator-column wording extracted from a bank document (ADR-0011, Q28).
type StandardItemSnapshot struct {
	ID          string `json:"id,omitempty"`
	Code        string `json:"code,omitempty"`
	Name        string `json:"name"`
	DataFormat  string `json:"data_format,omitempty"`
	Definition  string `json:"definition,omitempty"`
	FillingRule string `json:"filling_rule,omitempty"`
	CodeValues  string `json:"code_values,omitempty"`
}

// FieldTextDiff describes a single field-level wording difference between the Standard Basis
// and the bank document's copy of a Reporting Item.
type FieldTextDiff struct {
	Field          string `json:"field"` // "data_format" | "definition" | "filling_rule" | "code_values"
	StandardValue  string `json:"standard_value"`
	ExtractedValue string `json:"extracted_value"`
}

// StandardItemDiff aggregates all field-level wording diffs for one matched Reporting Item.
type StandardItemDiff struct {
	StandardItemID string          `json:"standard_item_id,omitempty"`
	ItemCode       string          `json:"item_code,omitempty"`
	ItemName       string          `json:"item_name"`
	MatchedBy      string          `json:"matched_by"` // "code" | "name"
	FieldDiffs     []FieldTextDiff `json:"field_diffs"`
}

// DiffStandardItems compares regulator-column fields on extracted items against existing
// Standard Basis snapshots without mutating either slice (ADR-0011, Q28).
//
// Matching prefers Reporting Item code (normalized) and falls back to normalized name.
// For each matched item, non-empty extracted values of data_format, definition,
// filling_rule, and code_values are compared against the standard snapshot after
// normalizing whitespace; identical items are omitted from the returned slice.
func DiffStandardItems(extracted []ExtractedItem, existing []StandardItemSnapshot) []StandardItemDiff {
	if len(extracted) == 0 || len(existing) == 0 {
		return nil
	}

	byCode := make(map[string]StandardItemSnapshot, len(existing))
	byName := make(map[string]StandardItemSnapshot, len(existing))
	for _, std := range existing {
		if key := normalizeMatchKey(std.Code); key != "" {
			if _, exists := byCode[key]; !exists {
				byCode[key] = std
			}
		}
		if key := normalizeMatchKey(std.Name); key != "" {
			if _, exists := byName[key]; !exists {
				byName[key] = std
			}
		}
	}

	var diffs []StandardItemDiff
	for _, ext := range extracted {
		var (
			std       StandardItemSnapshot
			matchedBy string
			found     bool
		)
		if key := normalizeMatchKey(ext.Code); key != "" {
			if s, ok := byCode[key]; ok {
				std = s
				matchedBy = "code"
				found = true
			}
		}
		if !found {
			if key := normalizeMatchKey(ext.Name); key != "" {
				if s, ok := byName[key]; ok {
					std = s
					matchedBy = "name"
					found = true
				}
			}
		}
		if !found {
			continue
		}

		fieldChecks := []struct {
			name string
			std  string
			ext  string
		}{
			{"data_format", std.DataFormat, ext.DataFormat},
			{"definition", std.Definition, ext.Definition},
			{"filling_rule", std.FillingRule, ext.FillingRule},
			{"code_values", std.CodeValues, ext.CodeValues},
		}

		var fieldDiffs []FieldTextDiff
		for _, fc := range fieldChecks {
			extNorm := normalizeDiffText(fc.ext)
			if extNorm == "" {
				// Bank spreadsheet omitted this regulator column; do not report a spurious diff.
				continue
			}
			stdNorm := normalizeDiffText(fc.std)
			if extNorm != stdNorm {
				fieldDiffs = append(fieldDiffs, FieldTextDiff{
					Field:          fc.name,
					StandardValue:  strings.TrimSpace(fc.std),
					ExtractedValue: strings.TrimSpace(fc.ext),
				})
			}
		}

		if len(fieldDiffs) == 0 {
			continue
		}
		code := ext.Code
		if code == "" {
			code = std.Code
		}
		name := ext.Name
		if name == "" {
			name = std.Name
		}
		diffs = append(diffs, StandardItemDiff{
			StandardItemID: std.ID,
			ItemCode:       code,
			ItemName:       name,
			MatchedBy:      matchedBy,
			FieldDiffs:     fieldDiffs,
		})
	}
	return diffs
}

func normalizeDiffText(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	lines := strings.Split(s, "\n")
	cleaned := make([]string, 0, len(lines))
	for _, line := range lines {
		norm := normalizeFingerprintToken(line)
		if norm != "" {
			cleaned = append(cleaned, norm)
		}
	}
	return strings.Join(cleaned, "\n")
}
