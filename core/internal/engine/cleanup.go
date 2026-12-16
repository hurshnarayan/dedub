package engine

import (
	"math"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Legitimate repeated words that carry real emphasis rather than stutters.
var allowedDuplicateWords = map[string]struct{}{
	"very": {}, "really": {}, "ha": {}, "bye": {}, "no": {}, "wait": {},
	"never": {}, "please": {}, "slowly": {}, "way": {}, "same": {}, "more": {}, "so": {},
	"had": {}, "that": {}, "much": {}, "many": {}, "long": {}, "far": {}, "knock": {}, "blah": {},
	"bahut": {}, "chhote": {}, "bade": {}, "jaldi": {}, "dheere": {}, "baar": {}, "bar": {}, "saath": {},
	"kabhi": {}, "alag": {}, "thoda": {}, "kya": {}, "kaun": {}, "kahan": {}, "subah": {}, "shaam": {}, "roz": {}, "ek": {},
	"na": {}, "ji": {}, "haan": {}, "bilkul": {},
	"बहुत": {}, "छोटे": {}, "बड़े": {}, "जल्दी": {}, "धीरे": {}, "बार": {}, "साथ": {}, "धीरे-धीरे": {},
	"कभी": {}, "अलग": {}, "थोड़ा": {}, "क्या": {}, "कौन": {}, "कहाँ": {}, "सुबह": {}, "शाम": {}, "रोज़": {}, "रोज": {},
	"एक": {}, "अपना": {}, "अच्छे": {}, "नए": {}, "गरम": {}, "मीठे": {}, "सोचो": {}, "अच्छा": {},
	"हाँ": {}, "ना": {}, "जी": {}, "अरे": {}, "चलो": {}, "रुको": {}, "सुनो": {}, "देखो": {},
}

// Hindi / Hinglish filler words stripped cleanly without deleting valid English words.
var hindiFillers = map[string]struct{}{
	"umm": {}, "uhh": {}, "hmm": {}, "hm": {}, "ummm": {},
	"उम": {}, "उम्म": {}, "उम्म्": {}, "अम्म": {}, "अम्म्": {}, "अः": {}, "हम्म": {}, "हम्म्": {},
}

// CleanDisfluencies removes involuntary word stutters across English, Hindi,
// and Hinglish ("I I want" -> "I want"), resolves explicit spoken
// self-correction cues ("tuesday, no wait, wednesday" -> "wednesday"), trims
// truncated partial echoes, and strips non-English vocal hesitation noises
// without collapsing genuinely repeated spoken sentences.
func CleanDisfluencies(text, language string) string {
	if strings.TrimSpace(text) == "" {
		return text
	}
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		line = stripHindiHesitations(line, language)
		line = trimTrailingPartialEcho(line)
		line = collapseStutters(line)
		line = resolveInlineSelfCorrection(line)
		lines[i] = line
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

// speechTimingEvidence estimates active speech seconds and distinct speech
// bursts (separated by >= 100ms quiet gaps) from 16 kHz PCM samples.
func speechTimingEvidence(samples []float32) (activeSec float64, bursts int) {
	rmsDB, quietThresh := computeQuietFrameThreshold(samples)
	if len(rmsDB) == 0 {
		return 0, 0
	}
	activeFrames := 0
	inBurst := false
	quietRun := 0
	for _, db := range rmsDB {
		if db > quietThresh {
			activeFrames++
			if !inBurst {
				bursts++
				inBurst = true
			}
			quietRun = 0
		} else {
			quietRun++
			if quietRun >= 5 { // 100ms quiet gap separates distinct spoken phrases
				inBurst = false
			}
		}
	}
	return float64(activeFrames) * float64(FrameSamples) / float64(SampleRate), bursts
}

// SuppressAIEchoes removes autoregressive decoder repetition loops from a
// single decode output when audio duration, burst count, or decoder token-cap
// evidence proves the repetition is AI-generated rather than genuinely spoken.
func SuppressAIEchoes(text string, samples []float32, tokens, tokenLimit int) string {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return text
	}
	lines := strings.Split(trimmed, "\n")
	activeSec, bursts := speechTimingEvidence(samples)
	for i, line := range lines {
		line = trimTrailingPartialEcho(line)
		collapsed, origClauses, keptClauses, maxRun := collapseClauseAndPhraseEchoes(line)
		if collapsed == line {
			lines[i] = line
			continue
		}
		origWords := len(strings.Fields(line))
		keptWords := len(strings.Fields(collapsed))
		if origWords <= keptWords {
			lines[i] = line
			continue
		}
		// Signal 1: Autoregressive token cap / near-cap loop with >=3 consecutive repeats.
		if tokenLimit > 0 && tokens >= (tokenLimit*85)/100 && maxRun >= 3 {
			lines[i] = collapsed
			continue
		}
		// Signal 2: Acoustic duration / burst count cannot support all repeated clauses.
		if len(samples) > 0 && activeSec > 0 {
			avgWordsPerClause := float64(origWords) / float64(max(1, origClauses))
			minPerClause := 0.70
			if avgWordsPerClause <= 2.2 {
				minPerClause = 0.45
			}
			minPlausibleSec := math.Max(float64(origWords)*0.18, float64(origClauses)*minPerClause)
			if activeSec < minPlausibleSec && (bursts < origClauses || activeSec < float64(origWords)*0.16) {
				lines[i] = collapsed
				continue
			}
		}
		_ = keptClauses
		lines[i] = line
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

func collapseClauseAndPhraseEchoes(line string) (collapsed string, origClauses int, keptClauses int, maxRun int) {
	cLine, orig, kept, run := collapseRepeatedClausesStats(line)
	echoLine := collapsePhraseEchoes(cLine)
	if echoLine != cLine {
		if orig <= 1 {
			orig = 2
			kept = 1
			run = 2
		}
		return echoLine, orig, kept, run
	}
	return cLine, orig, kept, run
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
	out, _, _, _ := collapseRepeatedClausesStats(line)
	return out
}

func collapseRepeatedClausesStats(line string) (string, int, int, int) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return line, 0, 0, 0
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
		return line, len(clauses), len(clauses), len(clauses)
	}
	out := make([]string, 0, len(clauses))
	prevKey := ""
	run := 0
	maxRun := 1
	for _, cl := range clauses {
		key := normalizePhraseCompare(cl)
		if key != "" && key == prevKey {
			run++
			if run > maxRun {
				maxRun = run
			}
			continue
		}
		out = append(out, cl)
		prevKey = key
		run = 1
	}
	return strings.Join(out, " "), len(clauses), len(out), maxRun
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
					// Preserve intentional punctuated triplicates or sentence-separated emphasis
					// (e.g. "Test, test, test" or "Stop. Stop."), while collapsing bare
					// stutters ("the the") and punctuated pronoun stutters ("I, I").
					nextMatches := i+1 < len(tokens) && func() bool {
						_, nextCore, _ := splitPunct(tokens[i+1])
						return strings.EqualFold(nextCore, curCore)
					}()
					prev2Matches := len(out) >= 2 && func() bool {
						_, p2Core, _ := splitPunct(out[len(out)-2])
						return strings.EqualFold(p2Core, curCore)
					}()
					isEmphaticPunct := prevTrail != "" && (prevTrail == "." || prevTrail == "!" || prevTrail == "?" || prevTrail == "।" ||
						nextMatches || prev2Matches)
					if !isEmphaticPunct {
						if prevTrail == "," && curTrail == "" {
							out[len(out)-1] = strings.TrimSuffix(out[len(out)-1], ",")
						} else if curTrail != "" && prevTrail == "" {
							// Preserve any terminal punctuation from the repeated token.
							out[len(out)-1] += curTrail
						}
						continue
					}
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
				// Avoid leaving duplicated context words such as "March twelfth no wait March nineteenth" -> "March March nineteenth".
				if len(prefix) > 0 && len(suffix) > 0 {
					_, prefLastCore, prefLastTrail := splitPunct(prefix[len(prefix)-1])
					_, sufFirstCore, _ := splitPunct(suffix[0])
					if prefLastTrail == "" && prefLastCore != "" && strings.EqualFold(prefLastCore, sufFirstCore) {
						prefix = prefix[:len(prefix)-1]
					}
				}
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
