package regulation

import (
	"context"
	"errors"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/Tencent/WeKnora/internal/application/repository"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"gorm.io/gorm"
)

const (
	supersedeTitleSimGate                = 0.60
	supersedeTitleSimNoClauseFallback    = 0.75
	supersedeTitleSimKeyOverlapGate      = 0.85
	supersedeSameDocNumAutoDedupTitleSim = 0.90
	supersedeDuplicateOverlapFloor       = 0.98
	supersedeNewVersionOverlapFloor      = 0.30

	// SupersedeResolvedByAutoDedup tags SupersedeCandidate rows automatically
	// resolved after disabling a redundant copy with the same canonical doc_number
	// and title similarity > 90%.
	SupersedeResolvedByAutoDedup = "system:auto_dedup"
)

// DuplicateDocDisabler disables a redundant duplicate copy while keeping
// keeperDoc enabled and retrievable. Implementations should disable the
// Document, its chunks, and its vector/keyword index entries without deleting
// source files or mutating the regulation's legal EffectivenessStatus.
type DuplicateDocDisabler func(ctx context.Context, duplicateDoc, keeperDoc *types.Knowledge) error

// SupersedeDetectOptions configures optional side-effects during
// Supersede Candidate detection.
type SupersedeDetectOptions struct {
	// DisableDuplicate, when non-nil, is invoked for pending pairs that share
	// the same canonical doc_number and have title similarity > 90%.
	DisableDuplicate DuplicateDocDisabler
}

var (
	// Leading numeric list prefixes such as "533-", "01.", "001_", "12、", "[01] ", "（2） ".
	reTitleLeadingNumeric = regexp.MustCompile(`^\s*(?:[\[\(（【]?\d+[\]\)）】]?\s*[-_.、\s]+)+`)

	// Parenthesized year / revision / edition / trial qualifiers such as:
	//   （2019修订）, (2019年修订), （2024版）, （试行）, （暂行）, （征求意见稿）, [2020]
	reTitleParenQualifier = regexp.MustCompile(`[（(\[【][^）)\]】]*(?:19\d{2}|20\d{2}|修订|修正|试行|暂行|版|草案|征求意见|废止)[^）)\]】]*[）)\]】]`)

	// Parenthesized embedded doc numbers such as （银发〔2021〕1号）, (中国银保监会令2019年第6号),
	// or （中国银行业监督管理委员会2007年第4号令）.
	reTitleParenDocNum = regexp.MustCompile(`[（(\[【]\s*(?:[^）)\]】]*?(?:19|20)\d{2}[^）)\]】]*?号\s*令?)\s*[）)\]】]`)

	// Trailing bare year / edition / revision markers.
	reTitleTrailingQualifier = regexp.MustCompile(`(?:(?:19|20)\d{2}\s*年?\s*(?:修订版?|修正版?|版)|修订版?|修正版?|试行|暂行)+$`)

	// Doc number stem normalization: captures prefix, optional year, and sequence number.
	reDocNumberParts = regexp.MustCompile(`^([\p{Han}]+?)(?:令)?[〔\[【(（﹝]?\s*((?:19|20)\d{2})?\s*[〕\]】)）﹞]?\s*年?\s*第?\s*(\d+)\s*号$`)
)

// NormalizeRegulationTitle strips file extensions, leading numeric prefixes
// (e.g. "533-"), embedded document numbers, year/revision/trial qualifiers
// (e.g. "（2019修订）", "（2024版）", "（试行）"), and punctuation/spaces so two
// versions of the same regulation produce high similarity.
func NormalizeRegulationTitle(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	// Strip known document file extensions.
	if ext := strings.ToLower(filepath.Ext(s)); ext != "" {
		switch ext {
		case ".pdf", ".doc", ".docx", ".txt", ".md", ".wps", ".rtf", ".html", ".htm", ".xls", ".xlsx", ".csv":
			s = strings.TrimSuffix(s, filepath.Ext(s))
		}
	}
	s = reTitleLeadingNumeric.ReplaceAllString(s, "")
	// Strip full order/red-header doc numbers BEFORE parenthesized suffixes so
	// titles like "XX办法 中国银行保险监督管理委员会令（2020年第2号）" do not leave
	// a dangling agency+令 prefix behind.
	s = reOrderDocNumber.ReplaceAllString(s, "")
	s = reRedHeaderDocNumber.ReplaceAllString(s, "")
	s = reTitleParenDocNum.ReplaceAllString(s, "")
	s = reTitleParenQualifier.ReplaceAllString(s, "")

	// Strip guillemets, punctuation, and whitespace; lowercase ASCII letters.
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if unicode.IsSpace(r) || unicode.IsPunct(r) || unicode.IsSymbol(r) {
			continue
		}
		b.WriteRune(unicode.ToLower(r))
	}
	cleaned := reTitleTrailingQualifier.ReplaceAllString(b.String(), "")
	return cleaned
}

// TitleSimilarity computes normalized character-bigram Dice similarity in [0, 1].
func TitleSimilarity(a, b string) float64 {
	na := NormalizeRegulationTitle(a)
	nb := NormalizeRegulationTitle(b)
	if na == "" || nb == "" {
		return 0
	}
	if na == nb {
		return 1.0
	}
	ra := []rune(na)
	rb := []rune(nb)
	if len(ra) < 2 || len(rb) < 2 {
		return runeSetDice(ra, rb)
	}
	return bigramDice(ra, rb)
}

func runeSetDice(a, b []rune) float64 {
	setA := make(map[rune]struct{}, len(a))
	for _, r := range a {
		setA[r] = struct{}{}
	}
	setB := make(map[rune]struct{}, len(b))
	for _, r := range b {
		setB[r] = struct{}{}
	}
	inter := 0
	for r := range setA {
		if _, ok := setB[r]; ok {
			inter++
		}
	}
	denom := len(setA) + len(setB)
	if denom == 0 {
		return 0
	}
	return 2.0 * float64(inter) / float64(denom)
}

func bigramDice(a, b []rune) float64 {
	gramsA := make(map[string]int, len(a)-1)
	for i := 0; i < len(a)-1; i++ {
		gramsA[string(a[i:i+2])]++
	}
	gramsB := make(map[string]int, len(b)-1)
	for i := 0; i < len(b)-1; i++ {
		gramsB[string(b[i:i+2])]++
	}
	inter := 0
	for gram, countA := range gramsA {
		if countB, ok := gramsB[gram]; ok {
			if countA < countB {
				inter += countA
			} else {
				inter += countB
			}
		}
	}
	total := (len(a) - 1) + (len(b) - 1)
	if total == 0 {
		return 0
	}
	return 2.0 * float64(inter) / float64(total)
}

// NormalizeDocNumberStem reduces bracket/whitespace/agency-alias variations in
// a doc_number into a canonical comparison stem (e.g. "银保监会:2019:6" or "银监发:2006:9").
func NormalizeDocNumberStem(docNumber string) string {
	s := strings.ReplaceAll(compactSpaces(strings.TrimSpace(docNumber)), " ", "")
	if s == "" {
		return ""
	}
	// Trim any trailing revision qualifier appended after "号" (e.g. "银发〔2021〕1号（修订）").
	if idx := strings.LastIndex(s, "号"); idx >= 0 {
		s = s[:idx+len("号")]
	}
	m := reDocNumberParts.FindStringSubmatch(s)
	if len(m) != 4 {
		return ""
	}
	prefix := strings.TrimSuffix(m[1], "令")
	// Normalize full/short agency aliases in ministerial orders.
	switch prefix {
	case "中国银行保险监督管理委员会", "中国银保监会":
		prefix = "银保监会"
	case "中国银行业监督管理委员会", "中国银监会":
		prefix = "银监会"
	case "中国证券监督管理委员会", "中国证监会":
		prefix = "证监会"
	case "国家金融监督管理总局":
		prefix = "金融监管总局"
	}
	return prefix + ":" + m[2] + ":" + strings.TrimLeft(m[3], "0")
}

// DocNumberStemMatch reports whether two non-empty regulatory document numbers
// share the same canonical stem.
func DocNumberStemMatch(a, b string) bool {
	sa := NormalizeDocNumberStem(a)
	sb := NormalizeDocNumberStem(b)
	return sa != "" && sb != "" && sa == sb
}

// ClauseContentOverlap computes Jaccard overlap over non-empty Clause ContentHash
// sets. Returns (0, false) when either document has no clauses with a ContentHash.
func ClauseContentOverlap(a, b []*types.RegulationClause) (float64, bool) {
	setA := make(map[string]struct{}, len(a))
	for _, c := range a {
		if c != nil && strings.TrimSpace(c.ContentHash) != "" {
			setA[c.ContentHash] = struct{}{}
		}
	}
	setB := make(map[string]struct{}, len(b))
	for _, c := range b {
		if c != nil && strings.TrimSpace(c.ContentHash) != "" {
			setB[c.ContentHash] = struct{}{}
		}
	}
	if len(setA) == 0 || len(setB) == 0 {
		return 0, false
	}
	inter := 0
	for h := range setA {
		if _, ok := setB[h]; ok {
			inter++
		}
	}
	union := len(setA) + len(setB) - inter
	if union == 0 {
		return 0, false
	}
	return float64(inter) / float64(union), true
}

// ClauseKeyOverlap computes Jaccard overlap over non-empty ClauseKey sets.
// This catches institutional-reform revisions where the same regulation title
// and article structure remain intact while agency names change across clauses.
func ClauseKeyOverlap(a, b []*types.RegulationClause) (float64, bool) {
	setA := make(map[string]struct{}, len(a))
	for _, c := range a {
		if c != nil && strings.TrimSpace(c.ClauseKey) != "" {
			setA[c.ClauseKey] = struct{}{}
		}
	}
	setB := make(map[string]struct{}, len(b))
	for _, c := range b {
		if c != nil && strings.TrimSpace(c.ClauseKey) != "" {
			setB[c.ClauseKey] = struct{}{}
		}
	}
	if len(setA) == 0 || len(setB) == 0 {
		return 0, false
	}
	inter := 0
	for k := range setA {
		if _, ok := setB[k]; ok {
			inter++
		}
	}
	union := len(setA) + len(setB) - inter
	if union == 0 {
		return 0, false
	}
	return float64(inter) / float64(union), true
}

func formatEffectiveDateISO(t *time.Time) string {
	if t == nil || t.IsZero() {
		return ""
	}
	return t.Format("2006-01-02")
}

// orderSupersedePair orders two matched regulation Documents as (newer, older).
// When both Documents carry a calendar EffectiveDate and they differ, the
// strictly later EffectiveDate is always ordered as newer regardless of upload
// order. Otherwise it falls back to CreatedAt (later first), then ID for a
// deterministic tie-break so symmetric detection never emits reversed pairs.
func orderSupersedePair(a, b *types.Knowledge) (newer, older *types.Knowledge) {
	if a == nil {
		return b, nil
	}
	if b == nil {
		return a, nil
	}
	if a.EffectiveDate != nil && b.EffectiveDate != nil {
		if isCalendarDateAfter(*a.EffectiveDate, *b.EffectiveDate) {
			return a, b
		}
		if isCalendarDateAfter(*b.EffectiveDate, *a.EffectiveDate) {
			return b, a
		}
	}
	if a.CreatedAt.After(b.CreatedAt) {
		return a, b
	}
	if b.CreatedAt.After(a.CreatedAt) {
		return b, a
	}
	if a.ID >= b.ID {
		return a, b
	}
	return b, a
}

// recommendSupersedeNewDoc returns the Document ID recommended as the newer
// regulation when both Documents have distinct calendar EffectiveDates.
func recommendSupersedeNewDoc(kind types.SupersedeKind, newID, newEffDate, oldID, oldEffDate string) (string, string) {
	if kind != types.SupersedeKindNewVersion || newEffDate == "" || oldEffDate == "" {
		return "", ""
	}
	if newEffDate > oldEffDate {
		return newID, types.SupersedeRecommendationReasonEffectiveDate
	}
	if oldEffDate > newEffDate {
		return oldID, types.SupersedeRecommendationReasonEffectiveDate
	}
	return "", ""
}

func populateCandidateDocMeta(cand *types.SupersedeCandidate, newer, older *types.Knowledge) {
	if cand == nil {
		return
	}
	newRef, oldRef := newer, older
	if cand.NewKnowledgeID == older.ID && cand.OldKnowledgeID == newer.ID {
		newRef, oldRef = older, newer
	}
	cand.NewTitle = BuildDocumentTitle(newRef.Title, newRef.FileName)
	cand.OldTitle = BuildDocumentTitle(oldRef.Title, oldRef.FileName)
	cand.NewDocNumber = strings.TrimSpace(newRef.DocNumber)
	cand.OldDocNumber = strings.TrimSpace(oldRef.DocNumber)
	cand.NewEffectiveDate = formatEffectiveDateISO(newRef.EffectiveDate)
	cand.OldEffectiveDate = formatEffectiveDateISO(oldRef.EffectiveDate)
	cand.RecommendedNewKnowledgeID, cand.RecommendationReason = recommendSupersedeNewDoc(
		cand.Kind, cand.NewKnowledgeID, cand.NewEffectiveDate, cand.OldKnowledgeID, cand.OldEffectiveDate,
	)
}

func countManualMetaFields(meta types.StringMapJSON) int {
	n := 0
	for _, src := range meta {
		if src == types.RegulationMetaSourceManual {
			n++
		}
	}
	return n
}

func isManualEffectiveness(doc *types.Knowledge) bool {
	return doc != nil && doc.EffectivenessSource != nil && *doc.EffectivenessSource == types.EffectivenessSourceManual
}

// chooseDuplicateKeeper selects (keeper, duplicate) using a strict transitive
// total order so 3+ copy duplicate clusters always converge on one survivor:
//  1. Enabled copy over disabled copy
//  2. Manual effectiveness_status source
//  3. More manual regulatory metadata fields
//  4. Completed parse_status over finalizing/processing
//  5. Completed summary_status
//  6. Present effective_date (and strictly later calendar date when both set,
//     preferring publication/effective date over earlier meeting-approval date)
//  7. Present issuing_authority
//  8. Higher extracted clause count
//  9. Larger file_size
//  10. Earlier created_at (original upload)
//  11. Smaller ID
func chooseDuplicateKeeper(a *types.Knowledge, clausesA int, b *types.Knowledge, clausesB int) (keeper, duplicate *types.Knowledge) {
	if a == nil {
		return b, nil
	}
	if b == nil {
		return a, nil
	}
	aEnabled := a.EnableStatus != "disabled"
	bEnabled := b.EnableStatus != "disabled"
	if aEnabled != bEnabled {
		if aEnabled {
			return a, b
		}
		return b, a
	}
	if ma, mb := isManualEffectiveness(a), isManualEffectiveness(b); ma != mb {
		if ma {
			return a, b
		}
		return b, a
	}
	if ca, cb := countManualMetaFields(a.RegulationMetaSource), countManualMetaFields(b.RegulationMetaSource); ca != cb {
		if ca > cb {
			return a, b
		}
		return b, a
	}
	if pa, pb := a.ParseStatus == types.ParseStatusCompleted, b.ParseStatus == types.ParseStatusCompleted; pa != pb {
		if pa {
			return a, b
		}
		return b, a
	}
	if sa, sb := a.SummaryStatus == types.SummaryStatusCompleted, b.SummaryStatus == types.SummaryStatusCompleted; sa != sb {
		if sa {
			return a, b
		}
		return b, a
	}
	da, db := formatEffectiveDateISO(a.EffectiveDate), formatEffectiveDateISO(b.EffectiveDate)
	if (da != "") != (db != "") {
		if da != "" {
			return a, b
		}
		return b, a
	}
	if da != db {
		if da > db {
			return a, b
		}
		return b, a
	}
	if ia, ib := strings.TrimSpace(a.IssuingAuthority) != "", strings.TrimSpace(b.IssuingAuthority) != ""; ia != ib {
		if ia {
			return a, b
		}
		return b, a
	}
	if clausesA != clausesB {
		if clausesA > clausesB {
			return a, b
		}
		return b, a
	}
	if a.FileSize != b.FileSize {
		if a.FileSize > b.FileSize {
			return a, b
		}
		return b, a
	}
	if !a.CreatedAt.Equal(b.CreatedAt) {
		if a.CreatedAt.Before(b.CreatedAt) {
			return a, b
		}
		return b, a
	}
	if a.ID <= b.ID {
		return a, b
	}
	return b, a
}

func isActiveSupersedePeer(doc *types.Knowledge) bool {
	if doc == nil || strings.TrimSpace(doc.ID) == "" {
		return false
	}
	if doc.EnableStatus == "disabled" {
		return false
	}
	if doc.ParseStatus == types.ParseStatusCancelled ||
		doc.ParseStatus == types.ParseStatusDeleting ||
		types.IsFailedParseStatus(doc.ParseStatus) {
		return false
	}
	return true
}

// DetectSupersedeCandidates compares newDoc strictly against active peer
// Documents within the SAME Space (knowledge_base_id) and persists any
// detected duplicate or new_version Supersede Candidates without disabling copies.
//
// It never crosses Space ACL boundaries and never modifies any Document's
// Effectiveness Status.
func DetectSupersedeCandidates(
	ctx context.Context,
	regRepo interfaces.RegulationRepository,
	knowledgeRepo interfaces.KnowledgeRepository,
	newDoc *types.Knowledge,
) ([]*types.SupersedeCandidate, error) {
	return DetectSupersedeCandidatesWithOptions(ctx, regRepo, knowledgeRepo, newDoc, SupersedeDetectOptions{})
}

// DetectSupersedeCandidatesWithOptions compares newDoc strictly against active
// peer Documents in the same Space. Pairs sharing the same canonical doc_number
// (with title similarity >= 60%) are always classified as `duplicate`; when title
// similarity also exceeds 90% and opts.DisableDuplicate is supplied, the less
// complete copy is auto-disabled and the pending candidate is resolved as
// dismissed (`system:auto_dedup`).
func DetectSupersedeCandidatesWithOptions(
	ctx context.Context,
	regRepo interfaces.RegulationRepository,
	knowledgeRepo interfaces.KnowledgeRepository,
	newDoc *types.Knowledge,
	opts SupersedeDetectOptions,
) ([]*types.SupersedeCandidate, error) {
	if regRepo == nil || knowledgeRepo == nil || newDoc == nil ||
		strings.TrimSpace(newDoc.ID) == "" || strings.TrimSpace(newDoc.KnowledgeBaseID) == "" {
		return nil, nil
	}
	if !isActiveSupersedePeer(newDoc) {
		return nil, nil
	}

	peers, err := knowledgeRepo.ListKnowledgeByKnowledgeBaseID(ctx, newDoc.TenantID, newDoc.KnowledgeBaseID)
	if err != nil {
		return nil, err
	}
	if len(peers) == 0 {
		return nil, nil
	}

	newClauses, err := regRepo.ListClausesByKnowledge(ctx, newDoc.ID)
	if err != nil {
		return nil, err
	}

	newTitle := BuildDocumentTitle(newDoc.Title, newDoc.FileName)
	newHash := strings.TrimSpace(newDoc.FileHash)

	var recorded []*types.SupersedeCandidate
	for _, peer := range peers {
		if !isActiveSupersedePeer(peer) {
			continue
		}
		// Enforce strict same-Space / same-Tenant boundary defensively even if a mock
		// repository returns mixed rows.
		if peer.ID == newDoc.ID || peer.KnowledgeBaseID != newDoc.KnowledgeBaseID || peer.TenantID != newDoc.TenantID {
			continue
		}

		peerTitle := BuildDocumentTitle(peer.Title, peer.FileName)
		peerHash := strings.TrimSpace(peer.FileHash)

		sameHash := newHash != "" && peerHash != "" && newHash == peerHash
		titleSim := TitleSimilarity(newTitle, peerTitle)
		docNumMatch := DocNumberStemMatch(newDoc.DocNumber, peer.DocNumber)

		if !sameHash && titleSim < supersedeTitleSimGate && !docNumMatch {
			continue
		}

		peerClauses, err := regRepo.ListClausesByKnowledge(ctx, peer.ID)
		if err != nil {
			return nil, err
		}
		clauseOverlap, hasClauses := ClauseContentOverlap(newClauses, peerClauses)
		clauseKeyOverlap, hasClauseKeys := ClauseKeyOverlap(newClauses, peerClauses)

		var (
			kind      types.SupersedeKind
			autoDedup bool
		)
		switch {
		case sameHash || (hasClauses && clauseOverlap >= supersedeDuplicateOverlapFloor):
			kind = types.SupersedeKindDuplicate
			autoDedup = docNumMatch && titleSim > supersedeSameDocNumAutoDedupTitleSim

		case docNumMatch && titleSim >= supersedeTitleSimGate:
			// Same canonical doc_number with matching title denotes two copies of
			// the same regulation rather than a newer replacing version.
			kind = types.SupersedeKindDuplicate
			autoDedup = titleSim > supersedeSameDocNumAutoDedupTitleSim

		case (hasClauses && clauseOverlap >= supersedeNewVersionOverlapFloor && clauseOverlap < supersedeDuplicateOverlapFloor) ||
			(titleSim >= supersedeTitleSimKeyOverlapGate && hasClauseKeys && clauseKeyOverlap >= supersedeNewVersionOverlapFloor) ||
			(!hasClauses && titleSim >= supersedeTitleSimNoClauseFallback):
			kind = types.SupersedeKindNewVersion

		default:
			continue
		}

		// For auto-dedup same-doc-number duplicates, place the retained copy in
		// new_knowledge_id and the disabled copy in old_knowledge_id so audit
		// trails are unambiguous. Otherwise order symmetrically by strictly later
		// EffectiveDate (falling back to CreatedAt when either date is absent/equal).
		var newerDoc, olderDoc *types.Knowledge
		if autoDedup {
			newerDoc, olderDoc = chooseDuplicateKeeper(newDoc, len(newClauses), peer, len(peerClauses))
		} else {
			newerDoc, olderDoc = orderSupersedePair(newDoc, peer)
		}
		titleSim32 := float32(titleSim)
		cand := &types.SupersedeCandidate{
			TenantID:        newDoc.TenantID,
			KnowledgeBaseID: newDoc.KnowledgeBaseID,
			NewKnowledgeID:  newerDoc.ID,
			OldKnowledgeID:  olderDoc.ID,
			Kind:            kind,
			TitleSimilarity: &titleSim32,
			State:           types.SupersedeStatePending,
		}
		if hasClauses {
			overlap32 := float32(clauseOverlap)
			cand.ClauseOverlap = &overlap32
		}
		if err := regRepo.UpsertSupersedeCandidate(ctx, cand); err != nil {
			return nil, err
		}

		if autoDedup && cand.State == types.SupersedeStatePending && opts.DisableDuplicate != nil {
			if err := opts.DisableDuplicate(ctx, olderDoc, newerDoc); err != nil {
				return nil, err
			}
			olderDoc.EnableStatus = "disabled"
			if err := regRepo.ResolveSupersedeCandidate(
				ctx, cand.ID, types.SupersedeStateDismissed, SupersedeResolvedByAutoDedup,
			); err != nil {
				return nil, err
			}
			resolvedBy := SupersedeResolvedByAutoDedup
			now := time.Now().UTC()
			cand.State = types.SupersedeStateDismissed
			cand.ResolvedBy = &resolvedBy
			cand.ResolvedAt = &now
		}

		populateCandidateDocMeta(cand, newerDoc, olderDoc)
		recorded = append(recorded, cand)
		if !isActiveSupersedePeer(newDoc) {
			break
		}
	}
	return recorded, nil
}

// ReorientPendingSupersedeCandidatesForDoc inspects pending new_version
// Supersede Candidates in kbID involving knowledgeID and flips any row whose
// hydrated effective_date values are now reversed (old_effective_date >
// new_effective_date). Already-resolved candidates are never touched.
func ReorientPendingSupersedeCandidatesForDoc(
	ctx context.Context,
	regRepo interfaces.RegulationRepository,
	kbID, knowledgeID string,
) error {
	if regRepo == nil || strings.TrimSpace(kbID) == "" || strings.TrimSpace(knowledgeID) == "" {
		return nil
	}
	pending, err := regRepo.ListSupersedeCandidatesByKB(ctx, kbID, types.SupersedeStatePending)
	if err != nil {
		return err
	}
	for _, cand := range pending {
		if cand == nil || cand.Kind != types.SupersedeKindNewVersion {
			continue
		}
		if cand.NewKnowledgeID != knowledgeID && cand.OldKnowledgeID != knowledgeID {
			continue
		}
		if cand.RecommendedNewKnowledgeID == cand.OldKnowledgeID {
			if _, orientErr := regRepo.OrientSupersedeCandidate(
				ctx, cand.ID, cand.OldKnowledgeID, cand.NewKnowledgeID,
			); orientErr != nil &&
				!errors.Is(orientErr, repository.ErrSupersedeCandidateAlreadyResolved) &&
				!errors.Is(orientErr, repository.ErrSupersedeCandidateConflict) &&
				!errors.Is(orientErr, repository.ErrSupersedeCandidateNotFound) {
				return orientErr
			}
		}
	}
	return nil
}

// ApplySupersedeResolution executes a Member's resolution decision on a
// Supersede Candidate:
//   - mark_repealed: old Document -> repealed (manual), candidate -> marked_repealed
//   - mark_partial:  old Document -> partially_amended (manual), candidate -> marked_partial
//   - dismiss:       candidate -> dismissed (old Document untouched)
//
// When oldKnowledgeID is non-empty it must match either document in the pair;
// if it matches cand.NewKnowledgeID the pending candidate is atomically flipped
// before applying the action (race-proof against concurrent metadata re-ordering).
// Rejects mark_repealed / mark_partial on duplicate candidates with 400 Bad Request.
func ApplySupersedeResolution(
	ctx context.Context,
	regRepo interfaces.RegulationRepository,
	candidateID string,
	action types.SupersedeAction,
	resolvedBy string,
	oldKnowledgeID string,
) (*types.SupersedeCandidate, error) {
	candidateID = strings.TrimSpace(candidateID)
	oldKnowledgeID = strings.TrimSpace(oldKnowledgeID)
	if candidateID == "" {
		return nil, apperrors.NewBadRequestError("candidate id is required")
	}
	if !action.IsValid() {
		return nil, apperrors.NewBadRequestError("invalid supersede action: must be mark_repealed, mark_partial, or dismiss")
	}

	cand, err := regRepo.GetSupersedeCandidate(ctx, candidateID)
	if err != nil {
		if errors.Is(err, repository.ErrSupersedeCandidateNotFound) || errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, apperrors.NewNotFoundError("Supersede candidate not found")
		}
		return nil, err
	}

	if cand.Kind == types.SupersedeKindDuplicate && action != types.SupersedeActionDismiss {
		return nil, apperrors.NewBadRequestError("duplicate candidates cannot mark the older document repealed or partially amended; only dismiss is allowed")
	}

	if oldKnowledgeID != "" {
		var desiredNew, desiredOld string
		switch oldKnowledgeID {
		case cand.OldKnowledgeID:
			desiredNew, desiredOld = cand.NewKnowledgeID, cand.OldKnowledgeID
		case cand.NewKnowledgeID:
			desiredNew, desiredOld = cand.OldKnowledgeID, cand.NewKnowledgeID
		default:
			return nil, apperrors.NewBadRequestError("old_knowledge_id must match one of the documents in the supersede candidate")
		}
		oriented, orientErr := regRepo.OrientSupersedeCandidate(ctx, cand.ID, desiredNew, desiredOld)
		if orientErr != nil {
			switch {
			case errors.Is(orientErr, repository.ErrSupersedeCandidateNotFound) || errors.Is(orientErr, gorm.ErrRecordNotFound):
				return nil, apperrors.NewNotFoundError("Supersede candidate not found")
			case errors.Is(orientErr, repository.ErrSupersedeCandidateMemberMismatch):
				return nil, apperrors.NewBadRequestError("old_knowledge_id must match one of the documents in the supersede candidate")
			case errors.Is(orientErr, repository.ErrSupersedeCandidateAlreadyResolved),
				errors.Is(orientErr, repository.ErrSupersedeCandidateConflict):
				return nil, apperrors.NewConflictError(orientErr.Error())
			default:
				return nil, orientErr
			}
		}
		cand = oriented
	}

	if targetStatus, ok := action.TargetEffectivenessStatus(); ok {
		if err := regRepo.UpdateKnowledgeRegulationMeta(ctx, cand.OldKnowledgeID, map[string]any{
			"effectiveness_status": targetStatus,
			"effectiveness_source": types.EffectivenessSourceManual,
		}); err != nil {
			if errors.Is(err, repository.ErrKnowledgeNotFound) || errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, apperrors.NewNotFoundError("Target regulation document not found")
			}
			return nil, err
		}
	}

	targetState, _ := action.TargetState()
	if err := regRepo.ResolveSupersedeCandidate(ctx, cand.ID, targetState, resolvedBy); err != nil {
		if errors.Is(err, repository.ErrSupersedeCandidateNotFound) || errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, apperrors.NewNotFoundError("Supersede candidate not found")
		}
		return nil, err
	}

	return regRepo.GetSupersedeCandidate(ctx, cand.ID)
}
