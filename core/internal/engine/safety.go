package engine

import (
	"errors"
	"strings"
	"unicode"
)

var protectedNegations = map[string]struct{}{
	"no": {}, "not": {}, "never": {}, "none": {}, "nothing": {},
	"nobody": {}, "cannot": {}, "neither": {}, "nor": {}, "without": {},
}

// IsSurfaceLocked reports whether a token has technical/structured structure
// (URL, path, email, CLI flag, camelCase, dotted identifier, non-pure digit
// numeral, or CJK/Devanagari word) whose casing/deletion must not be altered.
func IsSurfaceLocked(word string) bool {
	if word == "" {
		return false
	}
	if strings.HasPrefix(word, "--") {
		return true
	}
	if strings.ContainsAny(word, "@/\\_`~") {
		return true
	}
	if strings.ContainsRune(word, '-') && !strings.HasSuffix(word, "-") {
		return true
	}
	var prev rune
	hasDigit := false
	onlyDigits := true
	dotSegmentsWithAlnum := 0
	inDotAlnum := false

	for _, r := range word {
		if unicode.Is(unicode.Han, r) || unicode.Is(unicode.Hiragana, r) || unicode.Is(unicode.Katakana, r) || unicode.Is(unicode.Devanagari, r) {
			return true
		}
		if unicode.IsDigit(r) {
			hasDigit = true
		} else if unicode.IsLetter(r) {
			onlyDigits = false
		}
		if unicode.IsLower(prev) && unicode.IsUpper(r) {
			return true
		}
		if r == '.' {
			if inDotAlnum {
				dotSegmentsWithAlnum++
			}
			inDotAlnum = false
		} else if unicode.IsLetter(r) || unicode.IsDigit(r) {
			inDotAlnum = true
		}
		prev = r
	}
	if inDotAlnum {
		dotSegmentsWithAlnum++
	}
	if hasDigit && !onlyDigits {
		return true
	}
	if strings.ContainsRune(word, '.') && dotSegmentsWithAlnum > 1 {
		return true
	}
	return false
}

// IsProtectedNegation reports whether word expresses negation whose deletion
// by any cleanup pass would flip the speaker's meaning.
func IsProtectedNegation(word string) bool {
	_, core, _ := splitPunct(word)
	bare := strings.ToLower(strings.ReplaceAll(core, "’", "'"))
	if _, ok := protectedNegations[bare]; ok {
		return true
	}
	return strings.HasSuffix(bare, "n't") && len(bare) > 3
}

// ValidateCleanupEdit verifies invariants after an LLM or neural cleanup pass:
// it never drops negations, never drops numbers/protected vocabulary, never
// replies conversationally to a question/request, and never balloons length.
func ValidateCleanupEdit(before, after string, protectedTerms []string) error {
	bTrim := strings.TrimSpace(before)
	aTrim := strings.TrimSpace(after)
	if bTrim == "" {
		return nil
	}
	if aTrim == "" {
		return errors.New("cleanup dropped entire transcript")
	}

	// Guard against conversational LLM replies ("Yes, ...", "Sure, ...") to dictated questions.
	if !startsWithConversationalAck(bTrim) && startsWithConversationalAck(aTrim) {
		return errors.New("cleanup answered transcript instead of cleaning it")
	}

	// Reject runaway text generation or hallucinated explanations.
	if len([]rune(aTrim)) > int(float64(len([]rune(bTrim)))*1.45)+24 {
		return errors.New("cleanup expanded transcript disproportionately")
	}

	beforeNeg := countNegations(bTrim)
	afterNeg := countNegations(aTrim)
	if afterNeg < beforeNeg {
		return errors.New("cleanup removed a negation word")
	}

	afterLower := strings.ToLower(aTrim)
	for _, num := range extractDigitTokens(bTrim) {
		if !strings.Contains(afterLower, strings.ToLower(num)) {
			return errors.New("cleanup altered or dropped a numeric token")
		}
	}

	for _, term := range protectedTerms {
		t := strings.TrimSpace(term)
		if t == "" {
			continue
		}
		tl := strings.ToLower(t)
		if strings.Contains(strings.ToLower(bTrim), tl) && !strings.Contains(afterLower, tl) {
			return errors.New("cleanup dropped a protected vocabulary term")
		}
	}
	return nil
}

func countNegations(s string) int {
	n := 0
	for _, tok := range strings.Fields(s) {
		if IsProtectedNegation(tok) {
			n++
		}
	}
	return n
}

func extractDigitTokens(s string) []string {
	var out []string
	for _, tok := range strings.Fields(s) {
		_, core, _ := splitPunct(tok)
		for _, r := range core {
			if unicode.IsDigit(r) {
				out = append(out, core)
				break
			}
		}
	}
	return out
}

func startsWithConversationalAck(s string) bool {
	fields := strings.Fields(strings.ToLower(s))
	if len(fields) == 0 {
		return false
	}
	first := strings.Trim(fields[0], ",.!:;\"'")
	switch first {
	case "sure", "certainly", "absolutely":
		return true
	case "yes", "no", "okay", "ok":
		// When cleanup starts with "Yes," / "No," followed by a second sentence, likely a reply.
		return strings.HasSuffix(fields[0], ",") || strings.HasSuffix(fields[0], ".")
	default:
		return false
	}
}
