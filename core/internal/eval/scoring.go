package eval

import (
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// EditCounts holds edit distances and denominators for a single scoring mode.
// Characters are Unicode code points, including normalized spaces.
type EditCounts struct {
	WordEdits int
	RefWords  int
	CharEdits int
	RefChars  int
}

func (c EditCounts) WER() float64 { return errorRate(c.WordEdits, c.RefWords) }
func (c EditCounts) CER() float64 { return errorRate(c.CharEdits, c.RefChars) }

func (c *EditCounts) add(other EditCounts) {
	c.WordEdits += other.WordEdits
	c.RefWords += other.RefWords
	c.CharEdits += other.CharEdits
	c.RefChars += other.RefChars
}

func errorRate(edits, reference int) float64 {
	if reference != 0 {
		return float64(edits) / float64(reference)
	}
	if edits != 0 {
		return 1
	}
	return 0
}

// Scores keeps the three methodologies distinct even when their rates agree.
type Scores struct {
	Strict     EditCounts
	Normalized EditCounts
	Legacy     EditCounts
}

func (s *Scores) add(other Scores) {
	s.Strict.add(other.Strict)
	s.Normalized.add(other.Normalized)
	s.Legacy.add(other.Legacy)
}

// DetailedEditCounts extends EditCounts with word-level substitution, insertion,
// deletion, and exact-match decomposition while preserving identical EditCounts.
type DetailedEditCounts struct {
	EditCounts
	Substitutions int `json:"subs"`
	Insertions    int `json:"ins"`
	Deletions     int `json:"dels"`
	ExactMatches  int `json:"exact"`
}

// ReferenceCoverage records alignment positions on the reference without storing
// private reference or hypothesis text.
type ReferenceCoverage struct {
	Exact              int      `json:"exact"`
	ReferenceWords     int      `json:"reference_words"`
	SubstitutedIndices []int    `json:"substituted_indices,omitempty"`
	DeletionSpans      [][2]int `json:"deletion_spans,omitempty"`
	InsertedCount      int      `json:"inserted_count"`
}

// DetailedScores holds decomposed counts for all three scoring methodologies
// plus Normalized reference coverage alignment.
type DetailedScores struct {
	Strict     DetailedEditCounts `json:"strict"`
	Normalized DetailedEditCounts `json:"normalized"`
	Legacy     DetailedEditCounts `json:"legacy"`
	Coverage   ReferenceCoverage  `json:"coverage"`
}

// Compare scores the same transcript pair under each methodology without
// transliterating either string or erasing distinctions within words.
func Compare(reference, hypothesis string) Scores {
	ref := canonicalText(reference)
	hyp := canonicalText(hypothesis)
	return Scores{
		Strict:     countEdits(ref, hyp),
		Normalized: countEdits(normalizedText(ref), normalizedText(hyp)),
		Legacy:     countEdits(legacyText(reference), legacyText(hypothesis)),
	}
}

// CompareDetailed computes strict, normalized, and legacy edit counts together
// with exact S/I/D decomposition and Normalized reference coverage spans.
func CompareDetailed(reference, hypothesis string) DetailedScores {
	ref := canonicalText(reference)
	hyp := canonicalText(hypothesis)
	normRef := normalizedText(ref)
	normHyp := normalizedText(hyp)
	normCounts, cov := countDetailedEdits(normRef, normHyp)
	strictCounts, _ := countDetailedEdits(ref, hyp)
	legacyCounts, _ := countDetailedEdits(legacyText(reference), legacyText(hypothesis))
	return DetailedScores{
		Strict:     strictCounts,
		Normalized: normCounts,
		Legacy:     legacyCounts,
		Coverage:   cov,
	}
}

// NormalizeForEval exposes the canonical Normalized NFC transformation used by
// scoring-v2 for deterministic inspection and unit tests.
func NormalizeForEval(s string) string {
	return normalizedText(canonicalText(s))
}

func countEdits(reference, hypothesis string) EditCounts {
	words := strings.Fields(reference)
	chars := []rune(reference)
	return EditCounts{
		WordEdits: levenshtein(words, strings.Fields(hypothesis)),
		RefWords:  len(words),
		CharEdits: levenshtein(chars, []rune(hypothesis)),
		RefChars:  len(chars),
	}
}

func countDetailedEdits(reference, hypothesis string) (DetailedEditCounts, ReferenceCoverage) {
	refWords := strings.Fields(reference)
	hypWords := strings.Fields(hypothesis)
	refChars := []rune(reference)
	hypChars := []rune(hypothesis)

	subs, ins, dels, exact, subIdx, delSpans := alignTokens(refWords, hypWords)
	charEdits := levenshtein(refChars, hypChars)

	counts := DetailedEditCounts{
		EditCounts: EditCounts{
			WordEdits: subs + ins + dels,
			RefWords:  len(refWords),
			CharEdits: charEdits,
			RefChars:  len(refChars),
		},
		Substitutions: subs,
		Insertions:    ins,
		Deletions:     dels,
		ExactMatches:  exact,
	}
	cov := ReferenceCoverage{
		Exact:              exact,
		ReferenceWords:     len(refWords),
		SubstitutedIndices: subIdx,
		DeletionSpans:      delSpans,
		InsertedCount:      ins,
	}
	return counts, cov
}

func alignTokens[T comparable](ref, hyp []T) (subs, ins, dels, exact int, subIdx []int, delSpans [][2]int) {
	m, n := len(ref), len(hyp)
	dp := make([][]int, m+1)
	for i := range dp {
		dp[i] = make([]int, n+1)
		dp[i][0] = i
	}
	for j := 0; j <= n; j++ {
		dp[0][j] = j
	}
	for i := 1; i <= m; i++ {
		for j := 1; j <= n; j++ {
			cost := 1
			if ref[i-1] == hyp[j-1] {
				cost = 0
			}
			best := dp[i-1][j] + 1
			if dp[i][j-1]+1 < best {
				best = dp[i][j-1] + 1
			}
			if dp[i-1][j-1]+cost < best {
				best = dp[i-1][j-1] + cost
			}
			dp[i][j] = best
		}
	}

	var delIdx []int
	i, j := m, n
	for i > 0 || j > 0 {
		if i > 0 && j > 0 {
			cost := 1
			if ref[i-1] == hyp[j-1] {
				cost = 0
			}
			if dp[i][j] == dp[i-1][j-1]+cost {
				if cost == 0 {
					exact++
				} else {
					subs++
					subIdx = append(subIdx, i-1)
				}
				i--
				j--
				continue
			}
		}
		if i > 0 && dp[i][j] == dp[i-1][j]+1 {
			dels++
			delIdx = append(delIdx, i-1)
			i--
		} else {
			ins++
			j--
		}
	}

	// Reverse indices collected during backwards walk into ascending order.
	for l, r := 0, len(subIdx)-1; l < r; l, r = l+1, r-1 {
		subIdx[l], subIdx[r] = subIdx[r], subIdx[l]
	}
	for l, r := 0, len(delIdx)-1; l < r; l, r = l+1, r-1 {
		delIdx[l], delIdx[r] = delIdx[r], delIdx[l]
	}
	for _, pos := range delIdx {
		if nSpans := len(delSpans); nSpans > 0 && delSpans[nSpans-1][1] == pos {
			delSpans[nSpans-1][1] = pos + 1
		} else {
			delSpans = append(delSpans, [2]int{pos, pos + 1})
		}
	}
	return subs, ins, dels, exact, subIdx, delSpans
}

func canonicalText(s string) string {
	return strings.Join(strings.Fields(norm.NFC.String(s)), " ")
}

// normalizedText ignores sentence punctuation and case. Keep combining marks,
// join controls, and symbols that carry information in text or numeric tokens.
func normalizedText(s string) string {
	runes := []rune(strings.ToLower(s))
	for i, r := range runes {
		if wordRune(r) || unicode.IsSymbol(r) || strings.ContainsRune("#@%\u200c\u200d", r) {
			continue
		}
		if i > 0 && i+1 < len(runes) && tokenPunctuation(r, runes[i-1], runes[i+1]) {
			continue
		}
		runes[i] = ' '
	}
	return canonicalText(string(runes))
}

func wordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r)
}

func tokenPunctuation(r, before, after rune) bool {
	switch r {
	case '\'', '’', '-', '‐', '‑', '.', '_', '/':
		return wordRune(before) && wordRune(after)
	case ',', ':', '٫', '٬':
		return unicode.IsDigit(before) && unicode.IsDigit(after)
	default:
		return false
	}
}

// legacyText reproduces the pre-stabilization tokenization, including its
// treatment of combining marks as separators, for historical comparisons.
func legacyText(s string) string {
	var b strings.Builder
	lastSpace := true
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			lastSpace = false
		} else if !lastSpace {
			b.WriteByte(' ')
			lastSpace = true
		}
	}
	return strings.TrimSpace(b.String())
}
