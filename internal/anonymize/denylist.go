package anonymize

import (
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// DefaultReplacement is the canonical placeholder used to mask Source Bank
// names, aliases, and bank-branded product names (ADR-0009).
const DefaultReplacement = "某银行"

// Hit records a denylist match found in a piece of text.
type Hit struct {
	Original    string `json:"original"`
	MatchedTerm string `json:"matched_term"`
	Replacement string `json:"replacement"`
	Count       int    `json:"count"`
}

type denylistEntry struct {
	raw  string
	norm []rune
}

type trieNode struct {
	children map[rune]*trieNode
	entry    *denylistEntry
}

// Denylist is an immutable, concurrency-safe deterministic filter built from
// registered Source Bank names, aliases, and optional custom terms.
//
// Matching is case-insensitive for ASCII/Unicode letters, normalizes
// full-width/half-width compatibility forms (NFKC), ignores inline whitespace
// and zero-width characters inside a matched term while preserving surrounding
// non-matched text verbatim, and resolves overlapping matches at each position
// longest-match-first.
type Denylist struct {
	replacement string
	rawTerms    []string
	entries     []denylistEntry
	root        *trieNode
	maxRuneLen  int
}

// NewDenylist builds a Denylist using DefaultReplacement ("某银行").
func NewDenylist(names []string) *Denylist {
	return NewDenylistWithReplacement(names, DefaultReplacement)
}

// NewDenylistWithReplacement builds a Denylist with a custom replacement string.
// If replacement is empty, DefaultReplacement is used.
func NewDenylistWithReplacement(names []string, replacement string) *Denylist {
	if replacement == "" {
		replacement = DefaultReplacement
	}
	dl := &Denylist{
		replacement: replacement,
		root:        &trieNode{},
	}

	seenNorm := make(map[string]struct{}, len(names))
	entries := make([]denylistEntry, 0, len(names))
	rawTerms := make([]string, 0, len(names))

	for _, name := range names {
		trimmed := strings.TrimSpace(name)
		if trimmed == "" {
			continue
		}
		nr := normalizeTerm(trimmed)
		if len(nr) == 0 {
			continue
		}
		key := string(nr)
		if _, dup := seenNorm[key]; dup {
			continue
		}
		seenNorm[key] = struct{}{}
		rawTerms = append(rawTerms, trimmed)
		entries = append(entries, denylistEntry{
			raw:  trimmed,
			norm: nr,
		})
	}

	// Longest-match-first ordering (with deterministic lexicographical tie-break).
	sort.Slice(entries, func(i, j int) bool {
		if len(entries[i].norm) != len(entries[j].norm) {
			return len(entries[i].norm) > len(entries[j].norm)
		}
		return string(entries[i].norm) < string(entries[j].norm)
	})

	dl.rawTerms = rawTerms
	dl.entries = entries

	for i := range dl.entries {
		e := &dl.entries[i]
		if len(e.norm) > dl.maxRuneLen {
			dl.maxRuneLen = len(e.norm)
		}
		node := dl.root
		for _, r := range e.norm {
			if node.children == nil {
				node.children = make(map[rune]*trieNode)
			}
			next, ok := node.children[r]
			if !ok {
				next = &trieNode{}
				node.children[r] = next
			}
			node = next
		}
		node.entry = e
	}

	return dl
}

// WithExtra returns a new Denylist combining d's terms with extra terms.
// The receiver d is never mutated. Safe to call on a nil Denylist.
func (d *Denylist) WithExtra(extra []string) *Denylist {
	replacement := DefaultReplacement
	if d != nil && d.replacement != "" {
		replacement = d.replacement
	}
	if len(extra) == 0 {
		if d == nil {
			return NewDenylistWithReplacement(nil, replacement)
		}
		return d
	}

	var combined []string
	if d != nil && len(d.rawTerms) > 0 {
		combined = make([]string, 0, len(d.rawTerms)+len(extra))
		combined = append(combined, d.rawTerms...)
		combined = append(combined, extra...)
	} else {
		combined = extra
	}
	return NewDenylistWithReplacement(combined, replacement)
}

// IsEmpty reports whether d is nil or contains no active terms.
func (d *Denylist) IsEmpty() bool {
	return d == nil || len(d.entries) == 0
}

// MaxRuneLen returns the maximum normalized rune length of any term in d,
// or 0 if d is nil or empty.
func (d *Denylist) MaxRuneLen() int {
	if d == nil {
		return 0
	}
	return d.maxRuneLen
}

// Replacement returns the replacement string used by d.
func (d *Denylist) Replacement() string {
	if d == nil || d.replacement == "" {
		return DefaultReplacement
	}
	return d.replacement
}

// Filter replaces all occurrences of denylist terms in s with d.Replacement().
// Safe on nil or empty Denylist (returns s unchanged).
func (d *Denylist) Filter(s string) string {
	if d.IsEmpty() || s == "" {
		return s
	}
	out, _ := d.filterInternal(s, false)
	return out
}

// FindHits returns all denylist matches found in s, aggregated by
// (Original, MatchedTerm) in order of first appearance.
func (d *Denylist) FindHits(s string) []Hit {
	if d.IsEmpty() || s == "" {
		return nil
	}
	_, hits := d.filterInternal(s, true)
	return hits
}

// FilterWithHits filters s and returns the aggregated matches in a single pass.
func (d *Denylist) FilterWithHits(s string) (string, []Hit) {
	if d.IsEmpty() || s == "" {
		return s, nil
	}
	return d.filterInternal(s, true)
}

type normRune struct {
	r         rune
	origStart int
	origEnd   int
}

// normalizeTerm normalizes a denylist term: NFKC + lowercasing, stripping all
// whitespace (including newlines and full-width spaces) and zero-width chars.
func normalizeTerm(s string) []rune {
	out := make([]rune, 0, utf8.RuneCountInString(s))
	for _, r := range s {
		if r < 0x80 {
			if isASCIIInlineSpace(r) || r == '\n' || r == '\r' {
				continue
			}
			if r >= 'A' && r <= 'Z' {
				r += 'a' - 'A'
			}
			out = append(out, r)
			continue
		}
		if r >= 0x4E00 && r <= 0x9FFF {
			out = append(out, r)
			continue
		}
		if isZeroWidth(r) {
			continue
		}
		nfkc := norm.NFKC.String(string(r))
		for _, nr := range nfkc {
			if unicode.IsSpace(nr) || isZeroWidth(nr) {
				continue
			}
			out = append(out, unicode.ToLower(nr))
		}
	}
	return out
}

// normalizeInput normalizes an input string while recording each normalized
// rune's exact byte span [origStart, origEnd) in s. Line breaks ('\n', '\r')
// are preserved as sentinel '\n' runes so matches never cross lines; inline
// whitespace and zero-width characters are omitted from the normalized stream.
// It also returns the index of the last '\n' sentinel (-1 if none).
func normalizeInput(s string) ([]normRune, int) {
	out := make([]normRune, 0, utf8.RuneCountInString(s))
	lastNewline := -1

	for pos := 0; pos < len(s); {
		r, size := utf8.DecodeRuneInString(s[pos:])
		end := pos + size

		if r < 0x80 {
			if r == '\n' || r == '\r' {
				lastNewline = len(out)
				out = append(out, normRune{r: '\n', origStart: pos, origEnd: end})
			} else if !isASCIIInlineSpace(r) {
				if r >= 'A' && r <= 'Z' {
					r += 'a' - 'A'
				}
				out = append(out, normRune{r: r, origStart: pos, origEnd: end})
			}
			pos = end
			continue
		}

		// Fast path for CJK Unified Ideographs: NFKC and ToLower are identity.
		if r >= 0x4E00 && r <= 0x9FFF {
			out = append(out, normRune{r: r, origStart: pos, origEnd: end})
			pos = end
			continue
		}

		if isZeroWidth(r) {
			pos = end
			continue
		}

		nfkc := norm.NFKC.String(s[pos:end])
		for _, nr := range nfkc {
			if nr == '\n' || nr == '\r' {
				lastNewline = len(out)
				out = append(out, normRune{r: '\n', origStart: pos, origEnd: end})
			} else if !unicode.IsSpace(nr) && !isZeroWidth(nr) {
				out = append(out, normRune{r: unicode.ToLower(nr), origStart: pos, origEnd: end})
			}
		}
		pos = end
	}

	return out, lastNewline
}

func isASCIIInlineSpace(r rune) bool {
	return r == ' ' || r == '\t' || r == '\v' || r == '\f'
}

func isZeroWidth(r rune) bool {
	switch r {
	case '\u200B', '\u200C', '\u200D', '\uFEFF', '\u00AD':
		return true
	default:
		return false
	}
}

// longestMatchAt returns the longest matching entry starting at norms[start]
// along with its normalized rune length (0 if no match).
func (d *Denylist) longestMatchAt(norms []normRune, start int) (*denylistEntry, int) {
	node := d.root
	var best *denylistEntry
	bestLen := 0

	for i := start; i < len(norms); i++ {
		if node.children == nil {
			break
		}
		next, ok := node.children[norms[i].r]
		if !ok {
			break
		}
		node = next
		if node.entry != nil {
			best = node.entry
			bestLen = i - start + 1
		}
	}
	return best, bestLen
}

func (d *Denylist) filterInternal(s string, collectHits bool) (string, []Hit) {
	norms, _ := normalizeInput(s)
	if len(norms) == 0 {
		return s, nil
	}

	type hitKey struct {
		original string
		term     string
	}

	var b strings.Builder
	var hits []Hit
	var hitIdx map[hitKey]int
	matchedAny := false
	origPos := 0

	for i := 0; i < len(norms); {
		// Skip sub-runes belonging to an original NFKC-expanded rune already consumed.
		if norms[i].origStart < origPos {
			i++
			continue
		}

		entry, matchLen := d.longestMatchAt(norms, i)
		if entry == nil {
			i++
			continue
		}

		matchOrigStart := norms[i].origStart
		matchOrigEnd := norms[i+matchLen-1].origEnd

		if !matchedAny {
			b.Grow(len(s))
			matchedAny = true
		}
		b.WriteString(s[origPos:matchOrigStart])
		b.WriteString(d.replacement)

		if collectHits {
			origSnippet := s[matchOrigStart:matchOrigEnd]
			if hitIdx == nil {
				hitIdx = make(map[hitKey]int)
			}
			k := hitKey{original: origSnippet, term: entry.raw}
			if idx, ok := hitIdx[k]; ok {
				hits[idx].Count++
			} else {
				hitIdx[k] = len(hits)
				hits = append(hits, Hit{
					Original:    origSnippet,
					MatchedTerm: entry.raw,
					Replacement: d.replacement,
					Count:       1,
				})
			}
		}

		origPos = matchOrigEnd
		i += matchLen
	}

	if !matchedAny {
		return s, nil
	}
	b.WriteString(s[origPos:])
	return b.String(), hits
}
