package engine

import (
	"regexp"
	"sort"
	"strings"
	"unicode"
)

// Vocabulary biases transcription toward custom words, names, and jargon.
// It applies two text passes after the acoustic decoders finish:
//  1. Spelling normalization (case, spaces, and hyphens: "stormy seas" -> "StormySeas").
//  2. Phonetic/fuzzy recovery for multi-character terms slightly misheard by ASR
//     (or spotted by an optional CTC acoustic pass).
type Vocabulary struct {
	words []string
	rules []vocabRule
}

type vocabRule struct {
	term      string
	norm      string
	phonetic  string
	wordCount int
	re        *regexp.Regexp
}

// NewVocabulary compiles matching rules for words (longest terms first).
func NewVocabulary(words []string) *Vocabulary {
	seen := make(map[string]struct{}, len(words))
	clean := make([]string, 0, len(words))
	for _, w := range words {
		w = strings.TrimSpace(w)
		if w == "" || strings.HasPrefix(w, "#") {
			continue
		}
		key := strings.ToLower(w)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		clean = append(clean, w)
	}

	sort.SliceStable(clean, func(i, j int) bool {
		return len([]rune(clean[i])) > len([]rune(clean[j]))
	})

	rules := make([]vocabRule, 0, len(clean))
	for _, w := range clean {
		re := compileTermRegex(w)
		if re == nil {
			continue
		}
		norm := compactAlnum(w)
		rules = append(rules, vocabRule{
			term:      w,
			norm:      norm,
			phonetic:  phoneticKey(norm),
			wordCount: len(strings.Fields(w)),
			re:        re,
		})
	}
	return &Vocabulary{words: clean, rules: rules}
}

// Words returns the deduplicated vocabulary terms.
func (v *Vocabulary) Words() []string {
	if v == nil {
		return nil
	}
	out := make([]string, len(v.words))
	copy(out, v.words)
	return out
}

// Apply normalizes spellings and recovers slightly misheard vocabulary terms.
// If ctcHint is non-empty (from an auxiliary CTC acoustic pass), terms spotted
// there strengthen fuzzy recovery.
func (v *Vocabulary) Apply(text, ctcHint string) string {
	if v == nil || len(v.rules) == 0 || strings.TrimSpace(text) == "" {
		return text
	}

	// Pass 1: exact spelling / spacing / hyphen normalization with word boundaries.
	out := v.applySpelling(text)

	// Pass 2: fuzzy + phonetic recovery for misheard proper nouns / jargon.
	out = v.applyPhonetic(out, strings.ToLower(ctcHint))

	// Re-run spelling once to ensure canonical casing/punctuation if Pass 2 matched.
	return v.applySpelling(out)
}

func (v *Vocabulary) applySpelling(text string) string {
	out := text
	for _, rule := range v.rules {
		out = replaceWithBoundaries(out, rule.re, rule.term)
	}
	return out
}

func (v *Vocabulary) applyPhonetic(text, ctcLower string) string {
	tokens := strings.Fields(text)
	if len(tokens) == 0 {
		return text
	}

	var result []string
	for i := 0; i < len(tokens); {
		replaced := false
		for _, rule := range v.rules {
			// Guard against over-aggressive fuzzy matching on short common words.
			if len([]rune(rule.norm)) < 5 {
				continue
			}
			// Try span sizes matching the vocabulary term (up to +2 when a single
			// multi-syllable word is split into 2-3 words by ASR, like "anti grabber tea").
			maxSpan := rule.wordCount + 2
			if maxSpan > 4 {
				maxSpan = rule.wordCount + 1
			}
			minSpan := rule.wordCount - 1
			if minSpan < 1 {
				minSpan = 1
			}
			for span := maxSpan; span >= minSpan; span-- {
				if i+span > len(tokens) {
					continue
				}
				lead, _, _ := splitPunct(tokens[i])
				_, _, trail := splitPunct(tokens[i+span-1])
				var cores []string
				alreadyExact := false
				for k := 0; k < span; k++ {
					_, core, _ := splitPunct(tokens[i+k])
					if core != "" {
						cores = append(cores, core)
						if span > 1 && v.isExactRule(core) {
							alreadyExact = true
						}
					}
				}
				if len(cores) == 0 {
					continue
				}
				joined := strings.Join(cores, " ")
				if strings.EqualFold(joined, rule.term) {
					break
				}
				// Never overwrite a span that already matches an exact vocab rule,
				// and never swallow an already-matched vocab token into a wider span.
				if alreadyExact || v.isExactRule(joined) {
					continue
				}
				// Adding extra edge words (span > wordCount) must supply consonants
				// missing without them (strictly improving phonetic similarity).
				if span > rule.wordCount && len(cores) >= 2 {
					phonAll := similarity(phoneticKey(compactAlnum(joined)), rule.phonetic)
					withoutFirst := phoneticKey(compactAlnum(strings.Join(cores[1:], " ")))
					withoutLast := phoneticKey(compactAlnum(strings.Join(cores[:len(cores)-1], " ")))
					if similarity(withoutFirst, rule.phonetic) >= phonAll || similarity(withoutLast, rule.phonetic) >= phonAll {
						continue
					}
				}
				if v.shouldPromote(joined, rule, ctcLower) {
					result = append(result, lead+rule.term+trail)
					i += span
					replaced = true
					break
				}
			}
			if replaced {
				break
			}
		}
		if !replaced {
			result = append(result, tokens[i])
			i++
		}
	}
	return strings.Join(result, " ")
}

func (v *Vocabulary) isExactRule(s string) bool {
	c := compactAlnum(s)
	for _, r := range v.rules {
		if r.norm == c {
			return true
		}
	}
	return false
}

func (v *Vocabulary) shouldPromote(candidate string, rule vocabRule, ctcLower string) bool {
	candNorm := compactAlnum(candidate)
	if len([]rune(candNorm)) < 4 {
		return false
	}
	sim := similarity(candNorm, rule.norm)
	phonSim := similarity(phoneticKey(candNorm), rule.phonetic)

	// If an auxiliary CTC acoustic pass spotted the term, accept a looser phonetic match.
	if ctcLower != "" && strings.Contains(ctcLower, strings.ToLower(rule.term)) {
		if phonSim >= 0.70 && sim >= 0.55 {
			return true
		}
		if sim >= 0.68 {
			return true
		}
	}

	if phonSim >= 0.80 && sim >= 0.63 {
		return true
	}
	return sim >= 0.78
}

func compileTermRegex(word string) *regexp.Regexp {
	var parts []string
	for _, r := range word {
		if unicode.IsSpace(r) || r == '-' {
			continue
		}
		parts = append(parts, regexp.QuoteMeta(string(r)))
	}
	if len(parts) == 0 {
		return nil
	}
	pattern := `(?i)` + strings.Join(parts, `[\s\-]?`)
	re, err := regexp.Compile(pattern)
	if err != nil {
		return nil
	}
	return re
}

func replaceWithBoundaries(s string, re *regexp.Regexp, replacement string) string {
	matches := re.FindAllStringIndex(s, -1)
	if len(matches) == 0 {
		return s
	}
	var b strings.Builder
	last := 0
	for _, m := range matches {
		start, end := m[0], m[1]
		if !hasWordBoundaryBefore(s, start) || !hasWordBoundaryAfter(s, end) {
			continue
		}
		b.WriteString(s[last:start])
		b.WriteString(replacement)
		last = end
	}
	b.WriteString(s[last:])
	return b.String()
}

func hasWordBoundaryBefore(s string, idx int) bool {
	if idx <= 0 {
		return true
	}
	for _, r := range s[:idx] {
		_ = r
	}
	prev := lastRune(s[:idx])
	return !unicode.IsLetter(prev) && !unicode.IsDigit(prev)
}

func hasWordBoundaryAfter(s string, idx int) bool {
	if idx >= len(s) {
		return true
	}
	next := firstRune(s[idx:])
	return !unicode.IsLetter(next) && !unicode.IsDigit(next)
}

func firstRune(s string) rune {
	for _, r := range s {
		return r
	}
	return 0
}

func lastRune(s string) rune {
	var last rune
	for _, r := range s {
		last = r
	}
	return last
}

func splitPunct(tok string) (lead, core, trail string) {
	runes := []rune(tok)
	start := 0
	for start < len(runes) && !unicode.IsLetter(runes[start]) && !unicode.IsDigit(runes[start]) {
		start++
	}
	end := len(runes)
	for end > start && !unicode.IsLetter(runes[end-1]) && !unicode.IsDigit(runes[end-1]) {
		end--
	}
	return string(runes[:start]), string(runes[start:end]), string(runes[end:])
}

func compactAlnum(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// phoneticKey produces a lightweight consonant-skeleton key (handling common
// English digraphs like ph->f, ck->k, qu->k, th->t, sh->s) for proper-noun matching.
func phoneticKey(s string) string {
	s = compactAlnum(s)
	if s == "" {
		return ""
	}
	replacer := strings.NewReplacer(
		"ph", "f",
		"ck", "k",
		"qu", "k",
		"ch", "c",
		"sh", "s",
		"th", "t",
		"wh", "w",
		"wr", "r",
		"kn", "n",
		"gh", "",
	)
	s = replacer.Replace(s)
	runes := []rune(s)
	var b strings.Builder
	var prev rune
	for i, r := range runes {
		if i > 0 && isVowel(r) {
			continue
		}
		mapped := r
		switch r {
		case 'c', 'q':
			mapped = 'k'
		case 'z':
			mapped = 's'
		case 'j':
			mapped = 'g'
		case 'v':
			mapped = 'f'
		}
		if mapped == prev {
			continue
		}
		b.WriteRune(mapped)
		prev = mapped
	}
	return b.String()
}

func isVowel(r rune) bool {
	switch r {
	case 'a', 'e', 'i', 'o', 'u', 'y':
		return true
	default:
		return false
	}
}

func similarity(a, b string) float64 {
	ra, rb := []rune(a), []rune(b)
	maxLen := len(ra)
	if len(rb) > maxLen {
		maxLen = len(rb)
	}
	if maxLen == 0 {
		return 1
	}
	d := levenshteinRunes(ra, rb)
	return 1.0 - float64(d)/float64(maxLen)
}

func levenshteinRunes(a, b []rune) int {
	if len(a) == 0 {
		return len(b)
	}
	if len(b) == 0 {
		return len(a)
	}
	prev := make([]int, len(b)+1)
	curr := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i, ca := range a {
		curr[0] = i + 1
		for j, cb := range b {
			cost := 1
			if ca == cb {
				cost = 0
			}
			ins := curr[j] + 1
			del := prev[j+1] + 1
			sub := prev[j] + cost
			m := ins
			if del < m {
				m = del
			}
			if sub < m {
				m = sub
			}
			curr[j+1] = m
		}
		prev, curr = curr, prev
	}
	return prev[len(b)]
}
