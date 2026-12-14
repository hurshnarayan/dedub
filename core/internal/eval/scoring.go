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
