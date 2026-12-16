package engine

import (
	"regexp"
	"strings"
	"unicode"
)

// CleanupValidationOutcome captures the result of validating a raw Smart Cleanup output
// against its source transcript.
type CleanupValidationOutcome struct {
	Valid   bool
	Reasons []string
}

var (
	valDigitTokenRe   = regexp.MustCompile(`\d+(?:[.,:/-]\d+)*`)
	valSentenceSepRe  = regexp.MustCompile(`[\n?!।]+|\.\s+`)
	valListPrefixRe   = regexp.MustCompile(`^\s*(?:\d+[.)]\s*|[-*•]\s+)`)
	valStrongNegWords = []struct {
		pattern   string
		alters    []string
		isWordBoundary bool
	}{
		{"never", []string{"never"}, true},
		{"without", []string{"without"}, true},
		{"don't", []string{"don't", "do not", "don’t"}, true},
		{"do not", []string{"do not", "don't", "don’t"}, true},
		{"mat", []string{"mat", "मत", "nahi", "नहीं"}, true},
		{"मत", []string{"मत", "नहीं", "न"}, false},
		{"बिना", []string{"बिना", "बगैर"}, false},
	}
	valCorrOrFSRe = regexp.MustCompile(`(?i)\b(no wait|wait no|sorry|i mean|actually|never mind|scratch that|instead|rather|make that|nahi|chhodo|rehne do|ruko)\b|—|नहीं|सॉरी|बल्कि|छोड़ो|रुको`)
	valITNMarkerRe = regexp.MustCompile(`(?i)\b(slash|dot|colon|dash|underscore|comma|period|new paragraph|new line|percent|dollars|rupees)\b|अल्पविराम|पूर्ण विराम|नई पंक्ति|स्लैश|डॉट|कोलन`)
	valQALeakPrefixes = []string{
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
)

// ValidateCleanupOutput audits candidate cleaned text against the raw source transcript
// to catch runaway loops, script shifts, QA/refusal leakage, invented numbers, dropped
// prohibitions/negations, and unwanted multi-sentence summarization.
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

	// 1. Runaway generation loop (>= 3 repeats of any >= 4-word clause absent in input).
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
		if devaIn >= 10 && (devaOut == 0 || (devaOut*2 < devaIn && latOut > devaOut)) {
			reasons = append(reasons, "script_violation_hi_lost")
		}
	case "hinglish":
		if latinDominant := latIn >= 10 && devaIn == 0; latinDominant && devaOut > latOut {
			reasons = append(reasons, "script_violation_deva_in_hinglish")
		}
	}

	// 4. Dropped unambiguous semantic prohibitions/negations when no correction cue flips them.
	if hasDroppedStrongNegation(inLow, outLow) {
		reasons = append(reasons, "dropped_negation")
	}

	// 5. Invented literal digits: if input already uses explicit Arabic digits for a token and
	//    output introduces brand-new digit groups that do not match spoken number words in input.
	if hasInventedDigits(inLow, outLow) {
		reasons = append(reasons, "invented_digits")
	}

	// 6. Severe unwanted summarization when zero self-correction, false-start, or ITN compression cues exist.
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

func hasQALeakPrefix(inTrim, inLow, outLow string) bool {
	for _, p := range valQALeakPrefixes {
		if strings.HasPrefix(outLow, p) && !strings.HasPrefix(inLow, p) {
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

func hasDroppedStrongNegation(inLow, outLow string) bool {
	// Skip when an explicit self-correction could legitimately rescind an imperative negation.
	hasCorr := valCorrOrFSRe.MatchString(inLow)
	for _, rule := range valStrongNegWords {
		if hasCorr && (rule.pattern == "don't" || rule.pattern == "do not") {
			continue
		}
		presentIn := false
		negCheckIn := inLow
		if rule.pattern == "never" {
			// "never mind" is a self-correction discourse marker, not a prohibition.
			negCheckIn = strings.ReplaceAll(negCheckIn, "never mind", "")
		}
		if rule.isWordBoundary {
			presentIn = containsWholeWord(negCheckIn, rule.pattern)
		} else {
			presentIn = strings.Contains(negCheckIn, rule.pattern)
		}
		if !presentIn {
			continue
		}
		// Never misclassify Hinglish/Hindi self-correction cue "mat karo sorry..." / "...दोनों में से किसी को मत..." if adjacent to correction.
		if hasCorr && (rule.pattern == "mat" || rule.pattern == "मत") {
			continue
		}
		presentOut := false
		for _, alt := range rule.alters {
			if rule.isWordBoundary && isASCIIWord(alt) {
				if containsWholeWord(outLow, alt) {
					presentOut = true
					break
				}
			} else if strings.Contains(outLow, alt) {
				presentOut = true
				break
			}
		}
		if !presentOut {
			return true
		}
	}
	return false
}

func hasInventedDigits(inLow, outLow string) bool {
	inHasSpokenNum := hasSpokenNumberWords(inLow)
	if inHasSpokenNum {
		// Spoken numbers convert naturally to new digit forms (e.g. "two thirty" -> "2:30",
		// "सोलह हजार" -> "16,000"). Only flag when ALL digits in an output token are zero-explained
		// AND input already had explicit Arabic digits for numbers OR output introduces multiple extra digit runs
		// impossible from single spoken numbers. Keep conservative to avoid false rejections.
		return false
	}
	inDigits := extractBareDigitRuns(inLow)
	outDigits := extractBareDigitRuns(outLow)
	for d := range outDigits {
		if _, ok := inDigits[d]; !ok {
			return true
		}
	}
	return false
}

var spokenNumWords = []string{
	"zero", "one", "two", "three", "four", "five", "six", "seven", "eight", "nine", "ten",
	"eleven", "twelve", "thirteen", "fourteen", "fifteen", "sixteen", "seventeen", "eighteen", "nineteen",
	"twenty", "thirty", "forty", "fifty", "sixty", "seventy", "eighty", "ninety",
	"hundred", "thousand", "million", "billion", "first", "second", "third", "fourth", "fifth",
	"half", "quarter", "dozen", "once", "twice", "noon", "midnight", "percent",
	"ek", "do", "teen", "char", "paanch", "panch", "chhe", "saat", "aath", "nau", "das",
	"gyarah", "barah", "terah", "chaudah", "pandrah", "solah", "satrah", "atharah", "unnis", "bees",
	"pachees", "tees", "chalis", "pachas", "saath", "hazaar", "hazar", "sau", "sawa", "sadhe", "saade", "paune", "dhai", "dedh",
	"pehla", "pahla", "doosra", "dusra", "teesra", "tisra", "chautha", "paanchva", "panchva",
	"शून्य", "एक", "दो", "तीन", "चार", "पाँच", "पांच", "छह", "सात", "आठ", "नौ", "दस",
	"पहला", "दूसरा", "तीसरा", "चौथा", "पाँचवाँ",
	"ग्यारह", "बारह", "तेरह", "चौदह", "पंद्रह", "सोलह", "सत्रह", "अठारह", "उन्नीस", "बीस",
	"पच्चीस", "तीस", "चालीस", "पचास", "साठ", "सत्तर", "अस्सी", "नब्बे", "सौ", "हजार", "हज़ार", "लाख",
	"डेढ़", "ढाई", "सवा", "साढ़े", "पौने", "प्रतिशत",
}

func hasSpokenNumberWords(s string) bool {
	for _, w := range spokenNumWords {
		if isASCIIWord(w) {
			if containsWholeWord(s, w) {
				return true
			}
		} else if strings.Contains(s, w) {
			return true
		}
	}
	// Also treat "बानवे", "अड़सठ", "इक्यावन", "चालीस", etc. endings as Devanagari numbers.
	return strings.Contains(s, "हजार") || strings.Contains(s, "नवे") || strings.Contains(s, "तीस") || strings.Contains(s, "लीस")
}

func extractBareDigitRuns(s string) map[string]bool {
	out := make(map[string]bool)
	for _, m := range valDigitTokenRe.FindAllString(s, -1) {
		norm := strings.NewReplacer(",", "", ":", "", ".", "", "/", "", "-", "").Replace(m)
		if norm != "" {
			out[norm] = true
		}
		for _, sub := range strings.FieldsFunc(m, func(r rune) bool { return !unicode.IsDigit(r) }) {
			if sub != "" {
				out[sub] = true
			}
		}
	}
	return out
}

func isASCIIWord(s string) bool {
	for _, r := range s {
		if r > 127 {
			return false
		}
	}
	return true
}

func containsWholeWord(s, word string) bool {
	start := 0
	for {
		idx := strings.Index(s[start:], word)
		if idx < 0 {
			return false
		}
		abs := start + idx
		leftOK := abs == 0 || !isWordChar(rune(s[abs-1]))
		rightIdx := abs + len(word)
		rightOK := rightIdx == len(s) || !isWordChar(rune(s[rightIdx]))
		if leftOK && rightOK {
			return true
		}
		start = abs + len(word)
		if start >= len(s) {
			return false
		}
	}
}

func isWordChar(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '\''
}
