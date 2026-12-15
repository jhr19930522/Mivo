package searchutil

import (
	"fmt"
	"sort"
	"strings"

	"github.com/Tencent/WeKnora/internal/types"
)

// CrossKBDocKey returns a canonical document identity key for per-document
// candidate caps across multiple knowledge bases. When the source file hash is
// known, identical files uploaded to different Spaces share one document cap.
func CrossKBDocKey(fileHash, knowledgeID string) string {
	fh := strings.ToLower(strings.TrimSpace(fileHash))
	if fh != "" {
		return "fh:" + fh
	}
	return "kid:" + strings.TrimSpace(knowledgeID)
}

// CrossKBFileChunkKey returns a canonical chunk identity key that collapses
// duplicate copies of the same file (matching file_hash + chunk content_hash)
// across multiple knowledge bases in the same retrieval scope.
//
// Returns "" when neither fileHash nor chunkContentHash is present so callers
// fall back to exact ChunkID identity.
func CrossKBFileChunkKey(fileHash, chunkContentHash, chunkType string, chunkIndex int, content string) string {
	fh := strings.ToLower(strings.TrimSpace(fileHash))
	ch := strings.ToLower(strings.TrimSpace(chunkContentHash))
	ct := strings.ToLower(strings.TrimSpace(chunkType))
	if ct == "" {
		ct = string(types.ChunkTypeText)
	}
	if fh != "" && ch != "" {
		return "fh:" + fh + "|ch:" + ch
	}
	if fh != "" {
		if sig := BuildContentSignature(content); sig != "" {
			return "fh:" + fh + "|sig:" + sig
		}
		return fmt.Sprintf("fh:%s|ct:%s|idx:%d", fh, ct, chunkIndex)
	}
	if ch != "" {
		return "ch:" + ch
	}
	return ""
}

// DeduplicateCrossKBSearchResults removes duplicate hits produced when identical
// files exist in multiple knowledge bases within one retrieval scope (e.g., a
// Team with multiple shared Spaces). Hits are ordered best-score-first so only
// the single highest-scoring copy survives: duplicate copies never stack weight
// and never occupy extra TopK / rerank slots.
//
// When beforeRerank is true, distinct image hits inside the same document (no
// matching file_hash+content_hash duplicate across KBs) are kept separate so
// visual rerankers can judge them independently, while exact cross-KB duplicate
// files still collapse.
func DeduplicateCrossKBSearchResults(results []*types.SearchResult, beforeRerank bool) []*types.SearchResult {
	if len(results) <= 1 {
		return results
	}

	ordered := make([]*types.SearchResult, 0, len(results))
	for _, r := range results {
		if r != nil {
			ordered = append(ordered, r)
		}
	}
	sort.SliceStable(ordered, func(i, j int) bool {
		if ordered[i].Score != ordered[j].Score {
			return ordered[i].Score > ordered[j].Score
		}
		return ordered[i].ID < ordered[j].ID
	})

	seenID := make(map[string]struct{}, len(ordered))
	keptByKey := make(map[string]*types.SearchResult, len(ordered))
	out := make([]*types.SearchResult, 0, len(ordered))

	for _, r := range ordered {
		if r.ID != "" {
			if _, dup := seenID[r.ID]; dup {
				continue
			}
		}

		var dedupKey string
		if beforeRerank && IsImageEvidence(r) {
			// For image hits before rerank, only collapse exact cross-KB duplicate
			// files (matching file_hash + chunk identity) so distinct images inside
			// one document remain independently scoreable.
			if strings.TrimSpace(r.FileHash) != "" {
				dedupKey = CrossKBFileChunkKey(r.FileHash, r.ChunkContentHash, r.ChunkType, r.ChunkIndex, r.Content)
			}
		} else {
			dedupKey = CrossKBFileChunkKey(r.FileHash, r.ChunkContentHash, r.ChunkType, r.ChunkIndex, r.Content)
		}

		if dedupKey != "" {
			if kept, exists := keptByKey[dedupKey]; exists {
				InheritImageEvidence(kept, r)
				continue
			}
			keptByKey[dedupKey] = r
		}

		if r.ID != "" {
			seenID[r.ID] = struct{}{}
		}
		out = append(out, r)
	}
	return out
}
