package engine

import (
	"regexp"
	"strings"
)

var (
	valTechPathRe  = regexp.MustCompile(`(?:^|[\s(])((?:/[A-Za-z0-9_.-]+)+|(?:[A-Za-z0-9_.-]+/){1,}[A-Za-z0-9_.-]+\.[A-Za-z0-9]{1,8})(?:[\s).,;:!?]|$)`)
	valTechURLRe   = regexp.MustCompile(`https?://[^\s<>()]+`)
	valTechEmailRe = regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`)
	valTechFlagRe  = regexp.MustCompile(`(?:^|[\s(])(--[A-Za-z0-9][A-Za-z0-9-]*)(?:[\s).,;:!?]|$)`)
	valTechCamelRe = regexp.MustCompile(`\b(?:[a-z]+[A-Z][A-Za-z0-9]*|[A-Z][a-z]+[A-Z][A-Za-z0-9]*)\b`)

	valDateWeekdayGroups = map[string]string{
		"monday": "mon", "सोमवार": "mon",
		"tuesday": "tue", "मंगलवार": "tue",
		"wednesday": "wed", "बुधवार": "wed",
		"thursday": "thu", "गुरुवार": "thu",
		"friday": "fri", "शुक्रवार": "fri",
		"saturday": "sat", "शनिवार": "sat",
		"sunday": "sun", "रविवार": "sun",
		"tomorrow": "tomorrow", "कल": "kal", "kal": "kal", "परसों": "parso", "parso": "parso",
		"tonight": "tonight", "deadline": "deadline", "डेडलाइन": "deadline",
		"january": "jan", "जनवरी": "jan",
		"february": "feb", "फरवरी": "feb",
		"march": "mar", "मार्च": "mar",
		"april": "apr", "अप्रैल": "apr",
		"मई": "may",
		"june": "jun", "जून": "jun", "जून.": "jun",
		"july": "jul", "जुलाई": "jul",
		"august": "aug", "अगस्त": "aug",
		"september": "sep", "सितंबर": "sep",
		"october": "oct", "अक्टूबर": "oct",
		"november": "nov", "नवंबर": "nov",
		"december": "dec", "दिसंबर": "dec",
	}
	valDateEnglishTranslit = map[string]string{
		"jan": "january", "feb": "february", "mar": "march", "apr": "april",
		"jun": "june", "jul": "july", "aug": "august", "sep": "september",
		"oct": "october", "nov": "november", "dec": "december",
	}
)

// matchingOutputClauseHasNegation ensures polarity preservation is evaluated per clause
// rather than merely via global negation count across the full transcript.
func matchingOutputClauseHasNegation(inWindowWords []string, candidateOutput string) bool {
	outClauses := splitNegationClauses(candidateOutput)
	if len(outClauses) == 0 {
		return false
	}
	inSet := make(map[string]bool, len(inWindowWords))
	for _, w := range inWindowWords {
		if w != "" && !valFillerWordsNeg[w] && !isNegationWord(w) {
			inSet[w] = true
		}
	}
	if len(inSet) == 0 {
		return true
	}
	bestScore := 0
	anyMatchedNeg := false
	for _, oc := range outClauses {
		oWords, oNegs := extractClauseNegations(oc)
		oNorm := normalizeNegCheckText(oc)
		hasNeg := len(oNegs) > 0 || containsWholeWord(oNorm, "no")
		overlap := 0
		for _, ow := range oWords {
			if inSet[ow] {
				overlap++
			}
		}
		if overlap > bestScore {
			bestScore = overlap
		}
		if overlap >= 1 && hasNeg {
			anyMatchedNeg = true
		}
	}
	return bestScore == 0 || anyMatchedNeg
}

func hasCompressedQuestions(rawInput, candidateOutput string) bool {
	inQ := strings.Count(rawInput, "?")
	if inQ < 2 {
		return false
	}
	outQ := strings.Count(candidateOutput, "?")
	if outQ == 0 {
		return true
	}
	if valExplicitCorrCueRe.MatchString(rawInput) {
		return false
	}
	if inQ <= 4 {
		return outQ < inQ
	}
	return outQ < inQ-1
}

type conditionGroup struct {
	id      string
	markers []string
	// Unless can legitimately paraphrase to "if ... not" / "unless"
	allowIfNot bool
}

var valConditionGroups = []conditionGroup{
	{id: "unless", markers: []string{"unless"}, allowIfNot: true},
	{id: "until", markers: []string{"until", "jab tak", "जब तक"}},
	{id: "except", markers: []string{"except", "सिवाय", "siway", "chhodkar", "छोड़कर"}},
	{id: "provided", markers: []string{"provided that", "बशर्ते", "basharte"}},
	{id: "otherwise", markers: []string{"otherwise", "वरना", "warna"}},
	{id: "if", markers: []string{"agar", "अगर", "यदि", "yadi"}},
}

func hasDroppedConditionOrException(rawInput, candidateOutput string) bool {
	outLow := strings.ToLower(candidateOutput)
	for _, clause := range splitValidatorClauses(rawInput) {
		if valExplicitCorrCueRe.MatchString(clause) || strings.Contains(clause, "—") {
			continue
		}
		cLow := strings.ToLower(clause)
		for _, grp := range valConditionGroups {
			foundIn := false
			for _, m := range grp.markers {
				if matchConditionMarker(cLow, m) {
					foundIn = true
					break
				}
			}
			if !foundIn {
				continue
			}
			foundOut := false
			for _, m := range grp.markers {
				if matchConditionMarker(outLow, m) {
					foundOut = true
					break
				}
			}
			if !foundOut && grp.id == "if" && matchConditionMarker(outLow, "if") {
				foundOut = true
			}
			if !foundOut && grp.allowIfNot && matchConditionMarker(outLow, "if") &&
				(matchConditionMarker(outLow, "not") || strings.Contains(outLow, "n't")) {
				foundOut = true
			}
			if !foundOut {
				return true
			}
		}
	}
	return false
}

func matchConditionMarker(sLow, marker string) bool {
	if strings.Contains(marker, " ") {
		return strings.Contains(sLow, marker)
	}
	return containsWholeWord(sLow, marker)
}

func hasDroppedDateOrDeadline(rawInput, candidateOutput string) bool {
	outLow := strings.ToLower(candidateOutput)
	outToks := make(map[string]string)
	for _, tok := range strings.Fields(outLow) {
		core := stripTokenEdgePunct(tok)
		if grp, ok := valDateWeekdayGroups[core]; ok {
			outToks[grp] = core
		}
	}

	for _, clause := range splitNegationClauses(rawInput) {
		if valExplicitCorrCueRe.MatchString(clause) || strings.Contains(clause, "—") {
			continue
		}
		cLow := strings.ToLower(clause)
		// If clause has contrastive pivot ("Friday no Monday", "not Wednesday Thursday", "अप्रैल में नहीं मई में"),
		// only enforce dates that come AFTER the last contrastive pivot.
		words := strings.Fields(cLow)
		startIdx := 0
		for i, w := range words {
			core := stripTokenEdgePunct(w)
			isDatePivotNo := core == "no" && i > 0 && i+1 < len(words)
			isDatePivotNot := core == "not" && i+2 < len(words)
			if core == "nahi" || core == "nahin" || core == "नहीं" || core == "नही" || core == "mat" || core == "मत" || isDatePivotNo {
				startIdx = i + 1
			} else if isDatePivotNot {
				if _, nextIsDate := valDateWeekdayGroups[stripTokenEdgePunct(words[i+1])]; nextIsDate {
					if _, afterIsDate := valDateWeekdayGroups[stripTokenEdgePunct(words[i+2])]; afterIsDate {
						startIdx = i + 2
					}
				}
			}
		}
		for i := startIdx; i < len(words); i++ {
			core := stripTokenEdgePunct(words[i])
			if grp, ok := valDateWeekdayGroups[core]; ok {
				if _, kept := outToks[grp]; !kept {
					// Check if Hindi month name transliterated into an ITN path/file ("जून" -> "/var/backup/june.tar").
					if enName, okEn := valDateEnglishTranslit[grp]; okEn && strings.Contains(outLow, enName) {
						continue
					}
					return true
				}
			}
		}
	}
	return false
}

func hasCorruptedTechIdentifier(rawInput, candidateOutput string) bool {
	outLow := strings.ToLower(candidateOutput)
	outCollapsed := strings.ReplaceAll(outLow, "-", "")
	inLow := strings.ToLower(rawInput)

	// 1. Non-superseded explicit identifiers in rawInput must not be corrupted or lost.
	for _, clause := range splitNegationClauses(rawInput) {
		if valExplicitCorrCueRe.MatchString(clause) || strings.Contains(clause, "—") {
			continue
		}
		// Skip tokens before a contrastive pivot ("PostgreSQL nahi DuckDB", "FedEx ground no use DHL").
		checkSlice := clause
		for _, piv := range []string{" nahi ", " nahin ", " नहीं ", " नहीं,", " mat ", " मत ", " not ", " no "} {
			if idx := strings.LastIndex(strings.ToLower(checkSlice), piv); idx >= 0 {
				checkSlice = checkSlice[idx+len(piv):]
			}
		}
		for _, m := range valTechURLRe.FindAllString(checkSlice, -1) {
			clean := strings.TrimRight(m, ".,;:!?)")
			if !strings.Contains(outLow, strings.ToLower(clean)) {
				return true
			}
		}
		for _, m := range valTechEmailRe.FindAllString(checkSlice, -1) {
			if !strings.Contains(outLow, strings.ToLower(m)) {
				return true
			}
		}
		for _, sub := range valTechFlagRe.FindAllStringSubmatch(checkSlice, -1) {
			if len(sub) >= 2 && !strings.Contains(outLow, strings.ToLower(sub[1])) {
				return true
			}
		}
		for _, sub := range valTechPathRe.FindAllStringSubmatch(checkSlice, -1) {
			if len(sub) >= 2 && !strings.Contains(outLow, strings.ToLower(sub[1])) {
				return true
			}
		}
		for _, m := range valTechCamelRe.FindAllString(checkSlice, -1) {
			mLow := strings.ToLower(m)
			if !strings.Contains(outLow, mLow) && !strings.Contains(outCollapsed, mLow) {
				return true
			}
		}
	}

	// 2. Reject brand-new hallucinated URLs, emails, or CLI flags absent from rawInput when
	//    no spoken ITN indicator exists.
	hasSpokenTechCue := valITNMarkerRe.MatchString(rawInput) ||
		strings.Contains(inLow, "at ") || strings.Contains(inLow, "dot ") ||
		strings.Contains(inLow, "डॉट") || strings.Contains(inLow, "एट")
	if !hasSpokenTechCue {
		for _, m := range valTechURLRe.FindAllString(candidateOutput, -1) {
			clean := strings.ToLower(strings.TrimRight(m, ".,;:!?)"))
			if !strings.Contains(inLow, clean) {
				return true
			}
		}
		for _, m := range valTechEmailRe.FindAllString(candidateOutput, -1) {
			if !strings.Contains(inLow, strings.ToLower(m)) {
				return true
			}
		}
		for _, sub := range valTechFlagRe.FindAllStringSubmatch(candidateOutput, -1) {
			if len(sub) >= 2 && !strings.Contains(inLow, strings.ToLower(sub[1])) {
				return true
			}
		}
	}
	return false
}
