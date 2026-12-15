package anonymize

import (
	"strings"
	"sync"
)

const (
	// SelfBankLabel is used when a single bank is in scope (or designated primary).
	SelfBankLabel = "本行"
	// GenericBankLabel is the fallback anonymous bank label.
	GenericBankLabel = DefaultReplacement
)

// AliasEntry represents a single bank key -> display alias mapping within a
// request-scoped AliasBook.
type AliasEntry struct {
	Key   string `json:"key"`
	Alias string `json:"alias"`
}

// AliasBook binds KnowledgeBase IDs (or bank keys) to ephemeral display labels
// valid strictly within a single request/answer (ADR-0009).
//
// Rules:
//   - Single bank in scope: "本行"
//   - Multiple banks in scope: "某银行A", "某银行B", ...
//   - Optional designated primary bank + others: "本行", "某银行A", "某银行B", ...
//   - Never persisted or shared across requests; deterministic within one request.
//
// AliasBook is safe for concurrent use by parallel tools within one request.
type AliasBook struct {
	mu      sync.Mutex
	aliases map[string]string
	order   []string
	nextIdx int
}

// NewAliasBook creates a request-scoped AliasBook for inScopeBankKBIDs.
// Duplicate or blank IDs are ignored while preserving order.
// When exactly one bank is in scope it receives "本行"; when multiple banks
// are in scope they receive "某银行A", "某银行B", etc.
func NewAliasBook(inScopeBankKBIDs []string) *AliasBook {
	unique := dedupeKeys(inScopeBankKBIDs)
	b := &AliasBook{
		aliases: make(map[string]string, len(unique)),
		order:   make([]string, 0, len(unique)),
	}

	if len(unique) == 1 {
		b.aliases[unique[0]] = SelfBankLabel
		b.order = append(b.order, unique[0])
		return b
	}

	for _, id := range unique {
		b.assignNextLocked(id)
	}
	return b
}

// NewAliasBookWithPrimary creates a request-scoped AliasBook where primaryKBID
// (if non-empty) receives "本行" and any other bank IDs receive "某银行A",
// "某银行B", etc.
func NewAliasBookWithPrimary(primaryKBID string, otherKBIDs []string) *AliasBook {
	b := &AliasBook{
		aliases: make(map[string]string, len(otherKBIDs)+1),
		order:   make([]string, 0, len(otherKBIDs)+1),
	}

	primary := strings.TrimSpace(primaryKBID)
	if primary != "" {
		b.aliases[primary] = SelfBankLabel
		b.order = append(b.order, primary)
	}

	for _, id := range dedupeKeys(otherKBIDs) {
		if id == primary {
			continue
		}
		b.assignNextLocked(id)
	}
	return b
}

// Resolve returns the display alias for kbID within this request, assigning a
// new sequential label ("某银行A", "某银行B", ...) if kbID has not been seen yet.
// Repeated calls for the same kbID always return the same alias.
func (b *AliasBook) Resolve(kbID string) string {
	id := strings.TrimSpace(kbID)
	if b == nil || id == "" {
		return GenericBankLabel
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	if alias, ok := b.aliases[id]; ok {
		return alias
	}
	return b.assignNextLocked(id)
}

// Lookup returns the alias already assigned to kbID without creating one.
func (b *AliasBook) Lookup(kbID string) (string, bool) {
	id := strings.TrimSpace(kbID)
	if b == nil || id == "" {
		return "", false
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	alias, ok := b.aliases[id]
	return alias, ok
}

// Entries returns a copy of all kbID -> alias bindings in this book.
func (b *AliasBook) Entries() map[string]string {
	if b == nil {
		return map[string]string{}
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	out := make(map[string]string, len(b.aliases))
	for k, v := range b.aliases {
		out[k] = v
	}
	return out
}

// OrderedEntries returns all bindings in deterministic assignment order.
func (b *AliasBook) OrderedEntries() []AliasEntry {
	if b == nil {
		return []AliasEntry{}
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	out := make([]AliasEntry, 0, len(b.order))
	for _, k := range b.order {
		out = append(out, AliasEntry{
			Key:   k,
			Alias: b.aliases[k],
		})
	}
	return out
}

// Len returns the number of banks currently bound in the book.
func (b *AliasBook) Len() int {
	if b == nil {
		return 0
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.aliases)
}

// IsMultiBank reports whether more than one bank is bound in this book.
func (b *AliasBook) IsMultiBank() bool {
	return b.Len() > 1
}

func (b *AliasBook) assignNextLocked(id string) string {
	alias := GenericBankLabel + ColIndexToLetter(b.nextIdx)
	b.nextIdx++
	b.aliases[id] = alias
	b.order = append(b.order, id)
	return alias
}

func dedupeKeys(ids []string) []string {
	seen := make(map[string]struct{}, len(ids))
	out := make([]string, 0, len(ids))
	for _, raw := range ids {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}
