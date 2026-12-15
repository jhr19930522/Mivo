package anonymize

import (
	"strings"
	"sync"
	"unicode/utf8"
)

// StreamFilter applies a Denylist safely over incremental streaming chunks
// (such as SSE deltas from an LLM or EventBus).
//
// Each streamID keeps an independent holdback buffer of up to maxLen-1
// normalized runes (plus any intervening inline whitespace and trailing
// incomplete UTF-8 bytes) so that a Source Bank name split arbitrarily across
// chunk boundaries can never leak before being matched and replaced.
//
// StreamFilter is safe for concurrent use by multiple goroutines.
type StreamFilter struct {
	dl      *Denylist
	mu      sync.Mutex
	buffers map[string]string
}

// NewStreamFilter creates a StreamFilter backed by dl.
// If dl is nil or empty, StreamFilter operates as a zero-buffering pass-through.
func NewStreamFilter(dl *Denylist) *StreamFilter {
	return &StreamFilter{
		dl:      dl,
		buffers: make(map[string]string),
	}
}

// Denylist returns the underlying Denylist (may be nil).
func (sf *StreamFilter) Denylist() *Denylist {
	if sf == nil {
		return nil
	}
	return sf.dl
}

// IsEmpty reports whether sf is nil or backed by an empty Denylist.
func (sf *StreamFilter) IsEmpty() bool {
	return sf == nil || sf.dl.IsEmpty()
}

// Push appends chunk to streamID's buffer and returns the prefix that is
// guaranteed safe to emit immediately. Any trailing runes that could still
// form the start of a denylist term remain buffered until subsequent Push or
// Flush calls.
func (sf *StreamFilter) Push(streamID, chunk string) string {
	if sf == nil || sf.dl.IsEmpty() {
		return chunk
	}
	if chunk == "" {
		return ""
	}

	sf.mu.Lock()
	defer sf.mu.Unlock()

	buf := sf.buffers[streamID] + chunk
	validBuf, incompleteTail := splitIncompleteUTF8Tail(buf)
	if validBuf == "" {
		sf.buffers[streamID] = incompleteTail
		return ""
	}

	emitted, remaining := sf.dl.filterStreamPrefix(validBuf)
	nextBuf := remaining + incompleteTail
	if nextBuf == "" {
		delete(sf.buffers, streamID)
	} else {
		sf.buffers[streamID] = nextBuf
	}
	return emitted
}

// Flush filters and emits all remaining buffered text for streamID, and
// clears streamID's state.
func (sf *StreamFilter) Flush(streamID string) string {
	if sf == nil || sf.dl.IsEmpty() {
		return ""
	}

	sf.mu.Lock()
	buf, ok := sf.buffers[streamID]
	if ok {
		delete(sf.buffers, streamID)
	}
	sf.mu.Unlock()

	if !ok || buf == "" {
		return ""
	}
	return sf.dl.Filter(buf)
}

// FlushAll filters and emits remaining buffered text for all active streams,
// clearing every buffer. Streams with non-empty filtered output are included
// in the returned map.
func (sf *StreamFilter) FlushAll() map[string]string {
	if sf == nil || sf.dl.IsEmpty() {
		return map[string]string{}
	}

	sf.mu.Lock()
	snapshot := sf.buffers
	sf.buffers = make(map[string]string)
	sf.mu.Unlock()

	out := make(map[string]string, len(snapshot))
	for id, buf := range snapshot {
		if buf == "" {
			continue
		}
		if filtered := sf.dl.Filter(buf); filtered != "" {
			out[id] = filtered
		}
	}
	return out
}

// Reset discards all buffered state for streamID without emitting anything.
// Call this on Replace / reset events so stale partial fragments cannot leak
// or merge with replacement content.
func (sf *StreamFilter) Reset(streamID string) {
	if sf == nil {
		return
	}
	sf.mu.Lock()
	delete(sf.buffers, streamID)
	sf.mu.Unlock()
}

// FilterComplete filters a complete string directly without touching any
// stream buffers.
func (sf *StreamFilter) FilterComplete(text string) string {
	if sf == nil || sf.dl.IsEmpty() {
		return text
	}
	return sf.dl.Filter(text)
}

// filterStreamPrefix processes all normalized positions in validBuf whose match
// decision is completely determined regardless of any future bytes appended
// after validBuf. It returns (safeOutputToEmit, remainingTailToHoldBack).
func (d *Denylist) filterStreamPrefix(validBuf string) (string, string) {
	norms, lastNewline := normalizeInput(validBuf)
	if len(norms) == 0 {
		// Pure inline whitespace / zero-width chars cannot start a match.
		return validBuf, ""
	}

	maxLen := d.maxRuneLen
	var out strings.Builder
	origPos := 0
	i := 0

	for i < len(norms) {
		// Skip sub-runes belonging to an original NFKC-expanded rune already consumed.
		if norms[i].origStart < origPos {
			i++
			continue
		}

		// Position i is completely decided when either:
		// 1) A newline sentinel appears at or after i (no denylist term crosses '\n'), OR
		// 2) At least maxLen normalized runes are already present from i onward.
		if i > lastNewline && len(norms)-i < maxLen {
			break
		}

		entry, matchLen := d.longestMatchAt(norms, i)
		if entry == nil {
			i++
			continue
		}

		matchOrigStart := norms[i].origStart
		matchOrigEnd := norms[i+matchLen-1].origEnd

		out.WriteString(validBuf[origPos:matchOrigStart])
		out.WriteString(d.replacement)
		origPos = matchOrigEnd
		i += matchLen
	}

	if i >= len(norms) {
		// All normalized runes were processed; any trailing whitespace after
		// origPos cannot be the start of a future match, so emit it now.
		out.WriteString(validBuf[origPos:])
		return out.String(), ""
	}

	cutByte := norms[i].origStart
	if cutByte < origPos {
		cutByte = origPos
	}
	out.WriteString(validBuf[origPos:cutByte])
	return out.String(), validBuf[cutByte:]
}

// splitIncompleteUTF8Tail separates a trailing 1..3 byte incomplete UTF-8
// rune prefix (if any) from validBuf so byte-level chunk splits never break
// multi-byte CJK runes.
func splitIncompleteUTF8Tail(s string) (string, string) {
	n := len(s)
	if n == 0 {
		return "", ""
	}
	// Inspect up to the last 3 bytes for a UTF-8 start byte whose rune is incomplete.
	limit := min(n, utf8.UTFMax-1)
	for tailLen := 1; tailLen <= limit; tailLen++ {
		idx := n - tailLen
		b := s[idx]
		if !utf8.RuneStart(b) {
			continue
		}
		if b < 0x80 {
			// Trailing ASCII byte is always a complete rune.
			return s, ""
		}
		if !utf8.FullRuneInString(s[idx:]) {
			return s[:idx], s[idx:]
		}
		return s, ""
	}
	return s, ""
}
