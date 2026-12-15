package engine

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Legitimate repeated words that carry real emphasis rather than stutters.
var allowedDuplicateWords = map[string]struct{}{
	"very": {}, "really": {}, "ha": {}, "bye": {}, "no": {}, "wait": {},
	"had": {}, "that": {}, "much": {}, "many": {}, "long": {}, "far": {}, "knock": {}, "blah": {},
	"bahut": {}, "chhote": {}, "bade": {}, "jaldi": {}, "dheere": {}, "baar": {}, "bar": {}, "saath": {},
	"kabhi": {}, "alag": {}, "thoda": {}, "kya": {}, "kaun": {}, "kahan": {}, "subah": {}, "shaam": {}, "roz": {}, "ek": {},
	"na": {}, "ji": {},
	"बहुत": {}, "छोटे": {}, "बड़े": {}, "जल्दी": {}, "धीरे": {}, "बार": {}, "साथ": {}, "धीरे-धीरे": {},
	"कभी": {}, "अलग": {}, "थोड़ा": {}, "क्या": {}, "कौन": {}, "कहाँ": {}, "सुबह": {}, "शाम": {}, "रोज़": {}, "रोज": {},
	"एक": {}, "अपना": {}, "अच्छे": {}, "नए": {}, "गरम": {}, "मीठे": {},
	"हाँ": {}, "ना": {}, "जी": {}, "अरे": {}, "चलो": {}, "रुको": {}, "सुनो": {}, "देखो": {},
}

// Hindi / Hinglish filler words stripped cleanly without deleting valid English words.
var hindiFillers = map[string]struct{}{
	"umm": {}, "uhh": {}, "hmm": {}, "hm": {}, "ummm": {},
	"उम": {}, "उम्म": {}, "उम्म्": {}, "अम्म": {}, "अम्म्": {}, "अः": {}, "हम्म": {}, "हम्म्": {},
}

// CleanDisfluencies removes involuntary word/bigram stutters across English,
// Hindi, and Hinglish ("I I want" -> "I want", "dinner mein kya hai dinner mein kya hai"
// -> "dinner mein kya hai"), resolves explicit spoken self-correction cues
// ("tuesday, no wait, wednesday" -> "wednesday"), and trims non-English vocal
// hesitation noises safely.
func CleanDisfluencies(text, language string) string {
	if strings.TrimSpace(text) == "" {
		return text
	}
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		line = stripHindiHesitations(line, language)
		line = collapseRepeatedClauses(line)
		line = collapsePhraseEchoes(line)
		line = trimTrailingPartialEcho(line)
		line = collapseStutters(line)
		line = resolveInlineSelfCorrection(line)
		lines[i] = line
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

func stripHindiHesitations(line, language string) string {
	norm := NormalizeLanguageCode(language)
	if norm != "hi" && norm != "hinglish" {
		return line
	}
	tokens := strings.Fields(line)
	if len(tokens) == 0 {
		return line
	}
	out := make([]string, 0, len(tokens))
	for _, tok := range tokens {
		_, core, _ := splitPunct(tok)
		if _, ok := hindiFillers[strings.ToLower(core)]; ok {
			continue
		}
		out = append(out, tok)
	}
	return strings.Join(out, " ")
}

// collapseRepeatedClauses collapses consecutive identical sentences or clauses
// such as "तुम कैसे हो? तुम कैसे हो? कल तुम कैसे थे?" into
// "तुम कैसे हो? कल तुम कैसे थे?".
func collapseRepeatedClauses(line string) string {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return line
	}
	var clauses []string
	start := 0
	runes := []rune(trimmed)
	for i, r := range runes {
		isBoundary := r == '?' || r == '!' || r == '।'
		if r == '.' {
			followedBySpaceOrEnd := i+1 >= len(runes) || unicode.IsSpace(runes[i+1])
			insideAbbrev := i >= 2 && runes[i-2] == '.'
			isBoundary = followedBySpaceOrEnd && !insideAbbrev
		}
		if isBoundary {
			seg := strings.TrimSpace(string(runes[start : i+1]))
			if seg != "" {
				clauses = append(clauses, seg)
			}
			start = i + 1
		}
	}
	if start < len(runes) {
		if seg := strings.TrimSpace(string(runes[start:])); seg != "" {
			clauses = append(clauses, seg)
		}
	}
	if len(clauses) < 2 {
		return line
	}
	out := make([]string, 0, len(clauses))
	prevKey := ""
	for _, cl := range clauses {
		key := normalizePhraseCompare(cl)
		if key != "" && key == prevKey {
			continue
		}
		out = append(out, cl)
		prevKey = key
	}
	return strings.Join(out, " ")
}

// collapsePhraseEchoes collapses accidental full-clause Whisper hallucinations on
// short audio such as "दिनर में क्या है? दिनर में क्या है?".
func collapsePhraseEchoes(line string) string {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return line
	}
	tokens := strings.Fields(trimmed)
	n := len(tokens)
	// Only collapse short single-phrase Whisper echoes (up to 8 words per half),
	// never multi-sentence dictations or intentional longer repetitions.
	if n >= 4 && n <= 16 && n%2 == 0 {
		half := n / 2
		left := strings.Join(tokens[:half], " ")
		right := strings.Join(tokens[half:], " ")
		if normalizePhraseCompare(left) == normalizePhraseCompare(right) {
			return right
		}
	}
	return line
}

// trimTrailingPartialEcho strips truncated greedy-decoder repetition tails
// such as "<clause>. <prefix of clause>" when Whisper starts repeating after a
// sentence boundary and stops mid-clause.
func trimTrailingPartialEcho(line string) string {
	idx := strings.LastIndexAny(line, ".?!।")
	if idx < 0 {
		return line
	}
	_, width := utf8.DecodeRuneInString(line[idx:])
	if idx+width >= len(line) {
		return line
	}
	head := strings.TrimSpace(line[:idx+width])
	tail := strings.TrimSpace(line[idx+width:])
	if tail == "" {
		return line
	}
	tailToks := strings.Fields(tail)
	headToks := strings.Fields(head)
	if len(tailToks) < 2 || len(headToks) <= len(tailToks)+1 {
		return line
	}
	// Compare tail against the start of the sentence immediately preceding it (or first sentence).
	prevStart := 0
	for i := len(headToks) - 2; i >= 0; i-- {
		if strings.HasSuffix(headToks[i], ".") || strings.HasSuffix(headToks[i], "?") || strings.HasSuffix(headToks[i], "!") || strings.HasSuffix(headToks[i], "।") {
			prevStart = i + 1
			break
		}
	}
	clauseToks := headToks[prevStart:]
	if len(clauseToks) <= len(tailToks) {
		return line
	}
	// Allow skipping up to 2 leading discourse words ("Wait,", "Actually,") when
	// Whisper restarts its greedy echo from the core clause after a period.
	maxOffset := 2
	if len(clauseToks)-len(tailToks) < maxOffset {
		maxOffset = len(clauseToks) - len(tailToks)
	}
	for offset := 0; offset <= maxOffset; offset++ {
		if offset > 0 && len(tailToks) < 3 {
			break
		}
		matched := true
		for i, tw := range tailToks {
			if normalizePhraseCompare(tw) != normalizePhraseCompare(clauseToks[offset+i]) {
				matched = false
				break
			}
		}
		if matched {
			return head
		}
	}
	return line
}

func collapseStutters(line string) string {
	tokens := strings.Fields(line)
	if len(tokens) < 2 {
		return line
	}
	out := make([]string, 0, len(tokens))
	for i := 0; i < len(tokens); i++ {
		if len(out) > 0 {
			prevLead, prevCore, prevTrail := splitPunct(out[len(out)-1])
			curLead, curCore, curTrail := splitPunct(tokens[i])
			if prevCore != "" && curCore != "" && strings.EqualFold(prevCore, curCore) && prevLead == "" && curLead == "" {
				if _, ok := allowedDuplicateWords[strings.ToLower(curCore)]; !ok {
					// Preserve any terminal punctuation from the repeated token.
					if curTrail != "" && prevTrail == "" {
						out[len(out)-1] += curTrail
					}
					continue
				}
			}
		}
		out = append(out, tokens[i])
	}
	return strings.Join(out, " ")
}

// resolveInlineSelfCorrection resolves explicit spoken self-correction markers
// such as "<word>, no wait, <replacement>" -> "<replacement>" without risking
// multi-sentence negations.
func resolveInlineSelfCorrection(line string) string {
	tokens := strings.Fields(line)
	for len(tokens) >= 4 {
		replaced := false
		for i := 1; i+2 < len(tokens); i++ {
			_, c0, _ := splitPunct(tokens[i])
			_, c1, _ := splitPunct(tokens[i+1])
			l0 := strings.ToLower(c0)
			l1 := strings.ToLower(c1)

			// Pattern: "<single_wrong_word>[.,]? <repair cue> <corrected...>"
			isRepair := (l0 == "no" && l1 == "wait") ||
				(l0 == "sorry" && l1 == "no") ||
				(l0 == "i" && l1 == "mean") ||
				(l0 == "nahi" && l1 == "wait") ||
				(l0 == "नहीं" && l1 == "रुको")
			if !isRepair {
				continue
			}
			prevTok := tokens[i-1]
			_, prevCore, prevTrail := splitPunct(prevTok)
			// Only treat "I mean" as a single-word self-correction when separated by
			// pause punctuation (e.g. "Monday, I mean Tuesday"), never in prose like
			// "What I mean is..." or "You know what I mean today".
			if l0 == "i" && l1 == "mean" && prevTrail == "" {
				continue
			}
			_ = prevCore
			if !IsProtectedNegation(prevTok) {
				prefix := append([]string(nil), tokens[:i-1]...)
				suffix := append([]string(nil), tokens[i+2:]...)
				// Carry leading sentence capitalization if wrong word began the line.
				if i == 1 && len(suffix) > 0 {
					_, pCore, _ := splitPunct(prevTok)
					if len(pCore) > 0 && unicode.IsUpper([]rune(pCore)[0]) {
						suffix[0] = capitalizeFirstRune(suffix[0])
					}
				}
				tokens = append(prefix, suffix...)
				replaced = true
				break
			}
		}
		if !replaced {
			break
		}
	}
	return strings.Join(tokens, " ")
}

func normalizePhraseCompare(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}
