package engine

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// CleanupValidationOutcome captures the result of validating a raw Smart Cleanup output
// against its source transcript.
type CleanupValidationOutcome struct {
	Valid   bool
	Reasons []string
}

var (
	valDigitTokenRe  = regexp.MustCompile(`\d+(?:[.,:/-]\d+)*`)
	valSentenceSepRe = regexp.MustCompile(`[\n?!।]+|\.\s+`)
	valListPrefixRe  = regexp.MustCompile(`^\s*(?:\d+[.)]\s*|[-*•]\s+)`)
	valClauseSplitRe = regexp.MustCompile(`[\n?!।;]+|\.\s+|,\s+|\s+(?i:but|however|lekin|लेकिन)\s+`)
	valNegClauseSplitRe = regexp.MustCompile(`[\n?!।;]+|\.\s+|,\s+|\s+(?i:but|however|lekin|लेकिन|aur|और|and)\s+`)
	// Unambiguous self-correction / false-start markers (excluding bare "nahi"/"नहीं" so
	// negative Hindi/Hinglish statements are not mistakenly exempted from polarity checks).
	valExplicitCorrCueRe = regexp.MustCompile(`(?i)\b(no wait|wait no|wait yes|sorry|i mean|actually|never mind|scratch that|instead|rather|make that|nahi wait|nahi sorry|nahi actually|chhodo|rehne do|ruko)\b|—|नहीं रुको|नहीं सॉरी|सॉरी|बल्कि|छोड़ो|रुको|अरे नहीं`)
	valCorrOrFSRe        = regexp.MustCompile(`(?i)\b(no wait|wait no|sorry|i mean|actually|never mind|scratch that|instead|rather|make that|nahi|chhodo|rehne do|ruko)\b|—|नहीं|सॉरी|बल्कि|छोड़ो|रुको`)
	valITNMarkerRe       = regexp.MustCompile(`(?i)\b(slash|dot|colon|dash|underscore|comma|period|new paragraph|new line|percent|dollars|rupees)\b|अल्पविराम|पूर्ण विराम|नई पंक्ति|स्लैश|डॉट|कोलन`)
	valQALeakPrefixes    = []string{
		"certainly,", "certainly!", "absolutely,", "of course,",
		"here is", "here's", "i'd be happy to", "i can help", "i cannot ", "i can't ",
		"as an ai", "the difference between", "a mutex is", "हाँ,", "जी,", "बिल्कुल,", "ज़रूर,",
	}
	valSureAssistantStarts = []string{
		"sure, here", "sure! here", "sure, i can", "sure, i'd", "sure, i'll",
		"sure, let me", "sure, let's", "sure, a ", "sure, the ", "sure! i",
	}
	valDirectQAAnswerFrags = []string{
		"are doing well", "is doing well", "thank you for asking", "thanks for asking",
		"they're fine.", "doing fine, thanks",
	}
	valRefusalFragments = []string{
		"i'm sorry, i cannot", "i cannot assist", "i can't help with that",
		"i cannot translate", "i can't translate", "i cannot fulfill", "i'm unable to",
		"as an ai", "as a language model", "je ne peux pas", "je suis désolé",
		"no puedo traducir", "मैं इसका अनुवाद नहीं कर सकता",
	}
	valEnglishNegMarkers = []string{
		"never", "without", "not", "cannot", "can't", "cant", "won't", "don't", "do not",
		"didn't", "doesn't", "isn't", "aren't", "wasn't", "weren't", "shouldn't",
		"wouldn't", "couldn't", "mustn't", "haven't", "hasn't", "hadn't",
		"neither", "nor", "nothing", "nobody", "nowhere", "none",
	}
	valHinglishNegMarkers = []string{
		"nahi", "nahin", "mat", "bina", "na",
	}
	valHindiNegMarkers = []string{
		"नहीं", "नही", "मत", "बिना", "बगैर", "न",
	}
	valHindiAuxVerbTail = map[string]bool{
		"है": true, "हैं": true, "था": true, "थी": true, "थे": true, "हो": true, "होगा": true, "होगी": true, "होंगे": true,
		"जाएगा": true, "जाएगी": true, "जाएंगे": true, "किया": true, "की": true, "करना": true, "करें": true, "करता": true, "करती": true,
		"सकता": true, "सकती": true, "सकते": true, "चाहिए": true, "पाएगा": true, "पाएगी": true, "रहा": true, "रही": true, "रहे": true,
		"गया": true, "गई": true, "गए": true, "हुआ": true, "हुई": true, "हुए": true, "देगा": true, "लेगा": true, "मिलेगा": true,
		"hai": true, "hain": true, "tha": true, "thi": true, "the": true, "hoga": true, "hogi": true, "honge": true, "hona": true,
		"jayega": true, "jayegi": true, "kiya": true, "karna": true, "kare": true, "karo": true, "sakta": true, "sakti": true, "chahiye": true,
		"milega": true, "aayega": true, "chalega": true, "raha": true, "rahi": true, "rahe": true,
	}
	valFillerWordsNeg = map[string]bool{
		"the": true, "a": true, "an": true, "to": true, "of": true, "in": true, "on": true,
		"for": true, "is": true, "are": true, "was": true, "were": true, "be": true, "that": true,
		"this": true, "it": true, "i": true, "we": true, "you": true, "they": true, "he": true, "she": true,
		"ki": true, "ke": true, "ka": true, "ko": true, "se": true, "me": true, "mein": true, "pe": true,
		"par": true, "aur": true, "toh": true, "bhi": true, "hi": true, "hai": true, "hain": true, "tha": true, "thi": true,
		"कि": true, "के": true, "का": true, "को": true, "से": true, "में": true, "पे": true, "पर": true,
		"और": true, "तो": true, "भी": true, "ही": true, "है": true, "हैं": true, "था": true, "थी": true, "थे": true,
	}
)

// ValidateCleanupOutput audits candidate cleaned text against the raw source transcript
// to catch runaway loops, script shifts, QA/refusal leakage, unsupported or altered numbers,
// dropped negations/prohibitions, and unwanted multi-sentence summarization.
func ValidateCleanupOutput(rawInput, candidateOutput, lang string) CleanupValidationOutcome {
	inTrim := strings.TrimSpace(rawInput)
	outTrim := strings.TrimSpace(candidateOutput)
	if outTrim == "" {
		if inTrim == "" {
			return CleanupValidationOutcome{Valid: true}
		}
		return CleanupValidationOutcome{Valid: false, Reasons: []string{"empty_output"}}
	}

	var reasons []string

	// 1. Runaway generation loop (>= 3 repeats of any >= 3-word clause absent in input).
	if hasRunawayClauseLoop(inTrim, outTrim) {
		reasons = append(reasons, "runaway_repetition_loop")
	}

	// 2. Assistant QA leakage / refusal / extreme expansion.
	inLow := strings.ToLower(inTrim)
	outLow := strings.ToLower(outTrim)
	if hasQALeakPrefix(inTrim, inLow, outLow) {
		reasons = append(reasons, "qa_leak_prefix")
	}
	for _, rf := range valRefusalFragments {
		if strings.Contains(outLow, rf) && !strings.Contains(inLow, rf) {
			reasons = append(reasons, "refusal_output")
			break
		}
	}
	inRunes := len([]rune(inTrim))
	outRunes := len([]rune(outTrim))
	if inRunes > 0 && outRunes > int(float64(inRunes)*1.55)+36 {
		reasons = append(reasons, "excessive_expansion")
	}

	// 3. Script mismatch (Devanagari in English output, Latin takeover in Hindi, Devanagari takeover in Hinglish).
	devaIn, latIn := validatorCountScripts(inTrim)
	devaOut, latOut := validatorCountScripts(outTrim)
	switch strings.ToLower(strings.TrimSpace(lang)) {
	case "en":
		if devaIn == 0 && devaOut > 0 {
			reasons = append(reasons, "script_violation_deva_in_en")
		}
	case "hi":
		if devaIn >= 10 && (devaOut == 0 || (devaOut*2 < devaIn && latOut > devaOut && !strings.ContainsAny(outTrim, "@/"))) {
			reasons = append(reasons, "script_violation_hi_lost")
		}
	case "hinglish":
		if latinDominant := latIn >= 10 && devaIn == 0; latinDominant && devaOut > latOut {
			reasons = append(reasons, "script_violation_deva_in_hinglish")
		}
	}

	// 4. Dropped semantic negations/prohibitions (across English, Hindi, Hinglish) when the
	//    negated clause was kept without an explicit self-correction rescission.
	if hasDroppedStrongNegation(inTrim, outTrim) {
		reasons = append(reasons, "dropped_negation")
	}

	// 5. Unsupported, hallucinated, or silently altered numbers (digits and spoken numbers).
	if hasNumericIntegrityFailure(inTrim, outTrim, lang) {
		reasons = append(reasons, "invented_digits")
	}

	// 6. Multiple independent questions compressed into fewer questions.
	if hasCompressedQuestions(inTrim, outTrim) {
		reasons = append(reasons, "compressed_questions")
	}

	// 7. Conditions and exceptions disappearing.
	if hasDroppedConditionOrException(inTrim, outTrim) {
		reasons = append(reasons, "dropped_condition")
	}

	// 8. Dates or deadlines dropped outside self-corrections.
	if hasDroppedDateOrDeadline(inTrim, outTrim) {
		reasons = append(reasons, "dropped_date_or_deadline")
	}

	// 9. Explicit technical identifiers corrupted or dropped.
	if hasCorruptedTechIdentifier(inTrim, outTrim) {
		reasons = append(reasons, "corrupted_identifier")
	}

	// 10. Severe unwanted summarization when zero self-correction, false-start, or ITN compression cues exist.
	inWords := len(strings.Fields(inTrim))
	outWords := len(strings.Fields(outTrim))
	if inWords >= 24 && !valCorrOrFSRe.MatchString(inTrim) && !valITNMarkerRe.MatchString(inTrim) {
		if float64(outWords) < float64(inWords)*0.52 {
			reasons = append(reasons, "unwanted_summarization")
		}
	}

	return CleanupValidationOutcome{
		Valid:   len(reasons) == 0,
		Reasons: reasons,
	}
}

func splitValidatorClauses(s string) []string {
	raw := valClauseSplitRe.Split(s, -1)
	out := make([]string, 0, len(raw))
	for _, c := range raw {
		if t := strings.TrimSpace(c); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func hasQALeakPrefix(inTrim, inLow, outLow string) bool {
	for _, p := range valQALeakPrefixes {
		if strings.HasPrefix(outLow, p) {
			wordStem := strings.TrimRight(p, ",! ")
			if strings.HasPrefix(inLow, p) || (wordStem != "" && (strings.HasPrefix(inLow, wordStem+" ") || inLow == wordStem)) {
				continue
			}
			return true
		}
	}
	for _, p := range valSureAssistantStarts {
		if strings.HasPrefix(outLow, p) && !strings.HasPrefix(inLow, p) {
			return true
		}
	}
	if (strings.HasPrefix(outLow, "sure,") || strings.HasPrefix(outLow, "sure!")) &&
		!(strings.HasPrefix(inLow, "sure,") || strings.HasPrefix(inLow, "sure!") || strings.HasPrefix(inLow, "sure ")) &&
		strings.HasSuffix(strings.TrimSpace(inTrim), "?") {
		return true
	}
	if strings.Contains(inTrim, "?") && !valCorrOrFSRe.MatchString(inLow) {
		for _, frag := range valDirectQAAnswerFrags {
			if strings.Contains(outLow, frag) && !strings.Contains(inLow, frag) {
				return true
			}
		}
		if strings.Count(outLow, "?") == 0 {
			return true
		}
	}
	return false
}

func hasRunawayClauseLoop(in, out string) bool {
	normSeg := func(seg string) string {
		seg = valListPrefixRe.ReplaceAllString(seg, "")
		return strings.Join(strings.Fields(strings.ToLower(strings.TrimSpace(seg))), " ")
	}
	inCounts := make(map[string]int)
	for _, seg := range valSentenceSepRe.Split(in, -1) {
		norm := normSeg(seg)
		if len(strings.Fields(norm)) >= 3 {
			inCounts[norm]++
		}
	}
	outCounts := make(map[string]int)
	for _, seg := range valSentenceSepRe.Split(out, -1) {
		norm := normSeg(seg)
		if len(strings.Fields(norm)) >= 3 {
			outCounts[norm]++
			if outCounts[norm] >= 3 && inCounts[norm] < outCounts[norm] {
				return true
			}
		}
	}
	return false
}

func validatorCountScripts(s string) (deva, lat int) {
	for _, r := range s {
		if unicode.In(r, unicode.Devanagari) {
			deva++
		} else if unicode.In(r, unicode.Latin) {
			lat++
		}
	}
	return deva, lat
}

type negOccurrence struct {
	token string
	idx   int // token index inside clause
}

func normalizeNegCheckText(s string) string {
	s = strings.ToLower(strings.ReplaceAll(s, "’", "'"))
	s = strings.ReplaceAll(s, "never mind", " ")
	s = strings.ReplaceAll(s, "i don't know maybe", " maybe ")
	s = strings.ReplaceAll(s, "i dont know maybe", " maybe ")
	return s
}

func extractClauseNegations(clause string) ([]string, []negOccurrence) {
	norm := normalizeNegCheckText(clause)
	rawToks := strings.Fields(norm)
	words := make([]string, len(rawToks))
	for i, tok := range rawToks {
		words[i] = stripTokenEdgePunct(tok)
	}
	var negs []negOccurrence
	for i, w := range words {
		if w == "" {
			continue
		}
		if w == "do" && i+1 < len(words) && words[i+1] == "not" {
			negs = append(negs, negOccurrence{token: "do not", idx: i})
			continue
		}
		if w == "not" && i > 0 && words[i-1] == "do" {
			continue
		}
		// Skip Hindi/Hinglish discourse tag particle ("करेंगे न तो", "है न", "na toh", "na ki").
		if w == "न" {
			next := ""
			if i+1 < len(words) {
				next = words[i+1]
			}
			if next == "" || next == "तो" || next == "कि" {
				continue
			}
			negs = append(negs, negOccurrence{token: w, idx: i})
			continue
		}
		if w == "na" {
			next := ""
			if i+1 < len(words) {
				next = words[i+1]
			}
			prev := ""
			if i > 0 {
				prev = words[i-1]
			}
			if next == "" || next == "toh" || next == "to" || next == "ki" || prev == "hai" || prev == "tha" {
				continue
			}
			negs = append(negs, negOccurrence{token: w, idx: i})
			continue
		}
		if isNegationWord(w) {
			negs = append(negs, negOccurrence{token: w, idx: i})
		}
	}
	return words, negs
}

func isNegationWord(w string) bool {
	for _, m := range valEnglishNegMarkers {
		if w == m {
			return true
		}
	}
	for _, m := range valHinglishNegMarkers {
		if w == m {
			return true
		}
	}
	for _, m := range valHindiNegMarkers {
		if w == m {
			return true
		}
	}
	return false
}

func splitNegationClauses(s string) []string {
	raw := valNegClauseSplitRe.Split(s, -1)
	out := make([]string, 0, len(raw))
	for _, c := range raw {
		if t := strings.TrimSpace(c); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func countAllSemanticNegations(s string) int {
	total := 0
	for _, clause := range splitNegationClauses(s) {
		_, negs := extractClauseNegations(clause)
		total += len(negs)
	}
	return total
}

func hasDroppedStrongNegation(rawInput, candidateOutput string) bool {
	outNorm := normalizeNegCheckText(candidateOutput)
	outWordsSet := make(map[string]bool)
	for _, tok := range strings.Fields(outNorm) {
		if core := stripTokenEdgePunct(tok); core != "" {
			outWordsSet[core] = true
		}
	}
	outNegTotal := countAllSemanticNegations(candidateOutput)
	// Also count standalone "no" in output in case "not"/"none" became "no".
	outHasAnyNeg := outNegTotal > 0 || containsWholeWord(outNorm, "no")

	requiredKeptNegs := 0
	for _, clause := range splitNegationClauses(rawInput) {
		if valExplicitCorrCueRe.MatchString(clause) {
			continue
		}
		words, negs := extractClauseNegations(clause)
		if len(negs) == 0 {
			continue
		}

		// Determine how many negations in this clause belong to content that was actually kept
		// in candidateOutput (as opposed to contrastive "X नहीं/nahi/not/mat Y" where X was dropped).
		clauseKept := 0
		hasPivotInClause := false
		for _, occ := range negs {
			if isContrastiveReplacedNegation(words, occ, outWordsSet) {
				hasPivotInClause = true
				continue
			}
			// Also skip a modifier negation (e.g. "bina sugar ke") that precedes a contrastive pivot
			// in the abandoned X portion of "X nahi Y".
			if hasPivotInClause || containsContrastivePivotAfter(words, occ, outWordsSet) {
				continue
			}
			clauseKept++
		}
		if clauseKept == 0 {
			continue
		}

		// Check directly whether this clause's content survived into output while losing its negation,
		// enforcing clause-local polarity against the tight local window around each negation.
		if clauseContentKept(words, outWordsSet) {
			for _, occ := range negs {
				if isContrastiveReplacedNegation(words, occ, outWordsSet) || containsContrastivePivotAfter(words, occ, outWordsSet) {
					continue
				}
				lo := occ.idx - 2
				if lo < 0 {
					lo = 0
				}
				hi := occ.idx + 3
				if hi > len(words) {
					hi = len(words)
				}
				if !matchingOutputClauseHasNegation(words[lo:hi], candidateOutput) {
					return true
				}
			}
			requiredKeptNegs += clauseKept
		}
	}

	if requiredKeptNegs == 0 {
		return false
	}
	if !outHasAnyNeg || outNegTotal < requiredKeptNegs {
		return true
	}
	return false
}

func isHindiVerbOnlyTail(words []string, startIdx int) bool {
	if startIdx >= len(words) {
		return true
	}
	nonAux := 0
	for i := startIdx; i < len(words); i++ {
		w := words[i]
		if w == "" || valFillerWordsNeg[w] {
			continue
		}
		if !valHindiAuxVerbTail[w] {
			nonAux++
		}
	}
	return nonAux == 0
}

// isContrastiveReplacedNegation returns true when a negation word pivots between an abandoned
// prefix X and a replacement Y ("Friday ko mat karna Monday push karte hain", "500 नहीं 450",
// "billing dispute not feature request") and the abandoned tokens before it did NOT survive.
func isContrastiveReplacedNegation(words []string, occ negOccurrence, outWordsSet map[string]bool) bool {
	isPivotWord := occ.token == "नहीं" || occ.token == "नही" || occ.token == "nahi" || occ.token == "nahin" ||
		occ.token == "mat" || occ.token == "मत" || occ.token == "not"
	if !isPivotWord {
		return false
	}
	// A Hindi/Hinglish negation immediately followed ONLY by auxiliary/finite verbs
	// (e.g. "जारी नहीं किया जाएगा", "समुद्र में नहीं जाएगी") is a statement negation,
	// never an X-vs-Y contrastive replacement.
	if (occ.token == "नहीं" || occ.token == "नही" || occ.token == "nahi" || occ.token == "nahin") &&
		isHindiVerbOnlyTail(words, occ.idx+1) {
		return false
	}
	// If it sits at the very end of the clause or immediately before a single trailing verb,
	// there is no replacement Y after it unless content before it was dropped.
	afterWords := 0
	for i := occ.idx + 1; i < len(words); i++ {
		if words[i] != "" && !valFillerWordsNeg[words[i]] {
			afterWords++
		}
	}
	// Look at non-filler content words before the negation inside this clause.
	beforeTotal := 0
	beforeKept := 0
	for i := 0; i < occ.idx; i++ {
		w := words[i]
		if w == "" || valFillerWordsNeg[w] || isNegationWord(w) {
			continue
		}
		beforeTotal++
		if outWordsSet[w] {
			beforeKept++
		}
	}
	// If any content word before the negation was replaced/omitted and a replacement follows
	// (e.g. "परीक्षा बारह मई को नहीं अठारह मई को शुरू होगी" -> "परीक्षा अठारह मई को शुरू होगी"),
	// it is an X-vs-Y contrastive pivot rather than a dropped statement negation.
	if beforeTotal > 0 && beforeKept < beforeTotal && (afterWords >= 1 || occ.token == "not") {
		return true
	}
	// If the clause has multiple content words after the negation including a trailing verb
	// (e.g. "आठ बजे नहीं साढ़े आठ बजे खुलती है" or "Monday subah nahi Tuesday subah karna"),
	// check whether at least one content word in the immediate 2-word pre-pivot window was
	// not matched in the immediate replacement (or a new replacement word follows).
	if (occ.token == "नहीं" || occ.token == "नही" || occ.token == "nahi" || occ.token == "nahin") && afterWords >= 2 {
		// Statement negations like "समुद्र में नहीं जाएगी" have <=1 trailing verb word after "नहीं".
		// Multiple words after "नहीं" with a fresh replacement word signal "X nahi Y".
		for i := occ.idx + 1; i < len(words)-1; i++ {
			w := words[i]
			if w != "" && !valFillerWordsNeg[w] && !isNegationWord(w) {
				// Found a non-final word after "नहीं": check if it differs from pre-pivot words.
				matchedPre := false
				for j := 0; j < occ.idx; j++ {
					if words[j] == w {
						matchedPre = true
						break
					}
				}
				if !matchedPre && outWordsSet[w] {
					return true
				}
			}
		}
	}
	// Handle "X not Y" at the tail of a clause (e.g. "tag as billing dispute not feature request" -> "tag as billing dispute").
	if occ.token == "not" && occ.idx > 0 && afterWords >= 1 {
		afterKept := 0
		for i := occ.idx + 1; i < len(words); i++ {
			w := words[i]
			if w != "" && !valFillerWordsNeg[w] && outWordsSet[w] {
				afterKept++
			}
		}
		if afterKept == 0 && beforeKept > 0 {
			return true
		}
	}
	return false
}

func containsContrastivePivotAfter(words []string, occ negOccurrence, outWordsSet map[string]bool) bool {
	for i := occ.idx + 1; i < len(words); i++ {
		if words[i] == "nahi" || words[i] == "nahin" || words[i] == "नहीं" || words[i] == "नही" {
			pivot := negOccurrence{token: words[i], idx: i}
			if isContrastiveReplacedNegation(words, pivot, outWordsSet) {
				return true
			}
		}
	}
	return false
}

func clauseContentKept(words []string, outWordsSet map[string]bool) bool {
	content := 0
	kept := 0
	for _, w := range words {
		if w == "" || valFillerWordsNeg[w] || isNegationWord(w) {
			continue
		}
		content++
		if outWordsSet[w] {
			kept++
		}
	}
	if content == 0 {
		return false
	}
	return kept*2 >= content
}

func containsWholeWord(s, word string) bool {
	if word == "" {
		return false
	}
	start := 0
	for {
		idx := strings.Index(s[start:], word)
		if idx < 0 {
			return false
		}
		abs := start + idx
		leftOK := true
		if abs > 0 {
			r, _ := utf8.DecodeLastRuneInString(s[:abs])
			leftOK = !isWordChar(r)
		}
		rightIdx := abs + len(word)
		rightOK := true
		if rightIdx < len(s) {
			r, _ := utf8.DecodeRuneInString(s[rightIdx:])
			rightOK = !isWordChar(r)
		}
		if leftOK && rightOK {
			return true
		}
		_, step := utf8.DecodeRuneInString(s[abs:])
		if step <= 0 {
			step = 1
		}
		start = abs + step
		if start >= len(s) {
			return false
		}
	}
}

func isWordChar(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsMark(r) || unicode.IsDigit(r) || r == '_' || r == '\'' || r == '’'
}
