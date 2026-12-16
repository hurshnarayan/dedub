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

// DetailedScores holds decomposed counts for all three scoring methodologies,
// Normalized reference coverage alignment, and explicit tokenization/metric labels
// so character-cluster error rates (CCER) are never presented as conventional WER.
type DetailedScores struct {
	Strict           DetailedEditCounts `json:"strict"`
	Normalized       DetailedEditCounts `json:"normalized"`
	Legacy           DetailedEditCounts `json:"legacy"`
	Coverage         ReferenceCoverage  `json:"coverage"`
	TokenizationUnit string             `json:"tokenization_unit"`  // "whitespace", "character_cluster", "mixed_cluster_and_word"
	ErrorMetricLabel string             `json:"error_metric_label"` // "WER", "CCER", "MixedER"
}

// ScoreOptions customizes script-aware tokenization and normalization for
// arbitrary future languages and writing systems.
type ScoreOptions struct {
	Language             string
	TokenizationStrategy string // "", "auto_script", "whitespace", "char_cluster"
}

// Compare scores the same transcript pair under each methodology without
// transliterating either string or erasing distinctions within words.
func Compare(reference, hypothesis string) Scores {
	return CompareWithOptions(reference, hypothesis, ScoreOptions{})
}

// CompareWithOptions scores a transcript pair using configurable tokenization
// (defaulting to auto_script, which preserves whitespace tokens on spaced
// scripts and segments non-space-delimited CJK/Thai/Southeast-Asian clusters).
func CompareWithOptions(reference, hypothesis string, opts ScoreOptions) Scores {
	ref := canonicalText(reference)
	hyp := canonicalText(hypothesis)
	return Scores{
		Strict:     countEditsOpts(ref, hyp, opts),
		Normalized: countEditsOpts(normalizedText(ref), normalizedText(hyp), opts),
		Legacy:     countEditsOpts(legacyText(reference), legacyText(hypothesis), opts),
	}
}

// CompareDetailed computes strict, normalized, and legacy edit counts together
// with exact S/I/D decomposition and Normalized reference coverage spans.
func CompareDetailed(reference, hypothesis string) DetailedScores {
	return CompareDetailedWithOptions(reference, hypothesis, ScoreOptions{})
}

// CompareDetailedWithOptions computes strict, normalized, and legacy edit
// counts using pluggable tokenization/language options.
func CompareDetailedWithOptions(reference, hypothesis string, opts ScoreOptions) DetailedScores {
	ref := canonicalText(reference)
	hyp := canonicalText(hypothesis)
	normRef := normalizedText(ref)
	normHyp := normalizedText(hyp)
	normCounts, cov := countDetailedEditsOpts(normRef, normHyp, opts)
	strictCounts, _ := countDetailedEditsOpts(ref, hyp, opts)
	legacyCounts, _ := countDetailedEditsOpts(legacyText(reference), legacyText(hypothesis), opts)
	unit, label := classifyTokenization(normRef, normHyp, opts)
	return DetailedScores{
		Strict:           strictCounts,
		Normalized:       normCounts,
		Legacy:           legacyCounts,
		Coverage:         cov,
		TokenizationUnit: unit,
		ErrorMetricLabel: label,
	}
}

func classifyTokenization(normRef, normHyp string, opts ScoreOptions) (unit, label string) {
	strategy := strings.ToLower(strings.TrimSpace(opts.TokenizationStrategy))
	switch strategy {
	case "whitespace":
		return "whitespace", "WER"
	case "char_cluster":
		return "character_cluster", "CCER"
	}
	var hasUnspaced, hasSpaced bool
	for _, s := range []string{normRef, normHyp} {
		for _, r := range s {
			if unicode.IsSpace(r) {
				continue
			}
			if isUnspacedScriptRune(r) {
				hasUnspaced = true
			} else if unicode.IsLetter(r) || unicode.IsDigit(r) {
				hasSpaced = true
			}
		}
	}
	switch {
	case hasUnspaced && hasSpaced:
		return "mixed_cluster_and_word", "MixedER"
	case hasUnspaced:
		return "character_cluster", "CCER"
	default:
		return "whitespace", "WER"
	}
}

// NormalizeForEval exposes the canonical Normalized NFC transformation used by
// scoring-v2 for deterministic inspection and unit tests.
func NormalizeForEval(s string) string {
	return normalizedText(canonicalText(s))
}

// TokenizeForEval returns canonical Normalized NFC tokens using auto_script
// segmentation (space-delimited words + cluster segmentation for unspaced scripts).
func TokenizeForEval(s string) []string {
	return tokenizeForWER(NormalizeForEval(s), ScoreOptions{})
}

func countEditsOpts(reference, hypothesis string, opts ScoreOptions) EditCounts {
	words := tokenizeForWER(reference, opts)
	chars := []rune(reference)
	return EditCounts{
		WordEdits: levenshtein(words, tokenizeForWER(hypothesis, opts)),
		RefWords:  len(words),
		CharEdits: levenshtein(chars, []rune(hypothesis)),
		RefChars:  len(chars),
	}
}

func countDetailedEditsOpts(reference, hypothesis string, opts ScoreOptions) (DetailedEditCounts, ReferenceCoverage) {
	refWords := tokenizeForWER(reference, opts)
	hypWords := tokenizeForWER(hypothesis, opts)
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

// TokenizeForWER splits canonical/normalized text according to strategy
// ("auto_script" default, "whitespace", or "char_cluster"). In auto_script
// mode, spaced scripts behave identically to strings.Fields while unspaced
// scripts (CJK Han, Hiragana, Katakana, Thai, Lao, Khmer, Myanmar) segment into
// base+mark clusters so mixed and non-space languages score accurately.
func TokenizeForWER(s string, strategy string) []string {
	return tokenizeForWER(s, ScoreOptions{TokenizationStrategy: strategy})
}

func tokenizeForWER(s string, opts ScoreOptions) []string {
	strategy := strings.ToLower(strings.TrimSpace(opts.TokenizationStrategy))
	if strategy == "whitespace" {
		return strings.Fields(s)
	}
	if strategy == "char_cluster" {
		return splitClusters(s, false)
	}
	// Default: "auto_script" (also checks unspaced language codes cleanly).
	fields := strings.Fields(s)
	hasUnspaced := false
	for _, f := range fields {
		for _, r := range f {
			if isUnspacedScriptRune(r) {
				hasUnspaced = true
				break
			}
		}
		if hasUnspaced {
			break
		}
	}
	if !hasUnspaced {
		return fields
	}
	var out []string
	for _, f := range fields {
		out = append(out, splitClusters(f, true)...)
	}
	return out
}

func isUnspacedScriptRune(r rune) bool {
	return unicode.In(r,
		unicode.Han,
		unicode.Hiragana,
		unicode.Katakana,
		unicode.Thai,
		unicode.Lao,
		unicode.Khmer,
		unicode.Myanmar,
	)
}

func splitClusters(s string, keepSpacedRuns bool) []string {
	var tokens []string
	var buf strings.Builder
	flushBuf := func() {
		if buf.Len() > 0 {
			tokens = append(tokens, buf.String())
			buf.Reset()
		}
	}
	runes := []rune(s)
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		if unicode.IsSpace(r) {
			flushBuf()
			continue
		}
		if !keepSpacedRuns || isUnspacedScriptRune(r) {
			flushBuf()
			var cl strings.Builder
			cl.WriteRune(r)
			for i+1 < len(runes) && (unicode.IsMark(runes[i+1]) || runes[i+1] == '\u200c' || runes[i+1] == '\u200d') {
				i++
				cl.WriteRune(runes[i])
			}
			tokens = append(tokens, cl.String())
		} else {
			buf.WriteRune(r)
		}
	}
	flushBuf()
	return tokens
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
