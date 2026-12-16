package engine

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

var (
	valLineListNumRe = regexp.MustCompile(`^\s*(\d+)[.)]\s+`)
	valCommaIntRe    = regexp.MustCompile(`^\d{1,3}(?:,\d{3})+$`)
	valIndianIntRe   = regexp.MustCompile(`^\d{1,2}(?:,\d{2})*,\d{3}$`)
	valNumberSepRe   = regexp.MustCompile(`[.:/-]+`)
)

// devanagariToASCIIDigits converts Devanagari digits (०-९) to ASCII (0-9).
func devanagariToASCIIDigits(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	changed := false
	for _, r := range s {
		if r >= '०' && r <= '९' {
			b.WriteByte(byte('0' + (r - '०')))
			changed = true
		} else {
			b.WriteRune(r)
		}
	}
	if !changed {
		return s
	}
	return b.String()
}

var valEnCardinals = map[string]int64{
	"zero": 0, "oh": 0, "one": 1, "two": 2, "three": 3, "four": 4,
	"five": 5, "six": 6, "seven": 7, "eight": 8, "nine": 9, "ten": 10,
	"eleven": 11, "twelve": 12, "thirteen": 13, "fourteen": 14, "fifteen": 15,
	"sixteen": 16, "seventeen": 17, "eighteen": 18, "nineteen": 19,
	"twenty": 20, "thirty": 30, "forty": 40, "fifty": 50,
	"sixty": 60, "seventy": 70, "eighty": 80, "ninety": 90,
}

var valEnOrdinals = map[string]int64{
	"first": 1, "third": 3, "fourth": 4, "fifth": 5, "sixth": 6,
	"seventh": 7, "eighth": 8, "ninth": 9, "tenth": 10,
	"eleventh": 11, "twelfth": 12, "thirteenth": 13, "fourteenth": 14,
	"fifteenth": 15, "sixteenth": 16, "seventeenth": 17, "eighteenth": 18,
	"nineteenth": 19, "twentieth": 20, "twenty-first": 21, "thirtieth": 30,
	"thirty-first": 31,
}

// Hindi and Hinglish cardinals 0..100 + ordinals.
var valHiCardinals = map[string]int64{
	// Hinglish (Romanized)
	"shunya": 0, "ek": 1, "do": 2, "teen": 3, "char": 4, "chaar": 4,
	"paanch": 5, "panch": 5, "chhe": 6, "chhah": 6, "saat": 7, "aath": 8,
	"nau": 9, "das": 10, "gyarah": 11, "barah": 12, "baara": 12, "terah": 13,
	"chaudah": 14, "pandrah": 15, "solah": 16, "satrah": 17, "atharah": 18,
	"unnis": 19, "bees": 20, "ikkees": 21, "baees": 22, "bais": 22,
	"teis": 23, "chaubees": 24, "pachchees": 25, "pachees": 25, "chhabbees": 26,
	"sattaees": 27, "atthaees": 28, "untees": 29, "tees": 30, "iktees": 31,
	"battees": 32, "taintees": 33, "chautees": 34, "paintees": 35, "chattees": 36,
	"saintees": 37, "adtees": 38, "untalis": 39, "chalis": 40, "iktalis": 41,
	"bayalis": 42, "taintalis": 43, "chawalis": 44, "paitalis": 45, "paintalis": 45,
	"chhiyalis": 46, "saintalis": 47, "adtalis": 48, "unchas": 49, "pachas": 50,
	"ikyawan": 51, "bawan": 52, "tirpan": 53, "chauwan": 54, "pachpan": 55,
	"chhappan": 56, "sattawan": 57, "atthawan": 58, "unsath": 59, "saath": 60,
	"iksath": 61, "basath": 62, "tirsath": 63, "chausath": 64, "painsath": 65,
	"chhiyasath": 66, "sadsath": 67, "adsath": 68, "unhattar": 69, "sattar": 70,
	"ikhattar": 71, "bahattar": 72, "tihattar": 73, "chauhattar": 74, "pachhattar": 75,
	"chhihattar": 76, "sathattar": 77, "athhattar": 78, "unasi": 79, "assi": 80,
	"ikyasi": 81, "bayasi": 82, "tirasi": 83, "chaurasi": 84, "pachasi": 85,
	"chhiyasi": 86, "sattasi": 87, "atthasi": 88, "nawasi": 89, "nabbe": 90,
	"ikyanwe": 91, "banwe": 92, "tiranwe": 93, "chauranwe": 94, "pachanwe": 95,
	"chhiyanwe": 96, "sattanwe": 97, "atthanwe": 98, "ninyanwe": 99,
	// Devanagari
	"शून्य": 0, "एक": 1, "दो": 2, "तीन": 3, "चार": 4, "पाँच": 5, "पांच": 5,
	"छह": 6, "छः": 6, "सात": 7, "आठ": 8, "नौ": 9, "दस": 10,
	"ग्यारह": 11, "बारह": 12, "तेरह": 13, "चौदह": 14, "पंद्रह": 15, "पन्द्रह": 15,
	"सोलह": 16, "सत्रह": 17, "अठारह": 18, "उन्नीस": 19, "बीस": 20,
	"इक्कीस": 21, "बाईस": 22, "तेईस": 23, "चौबीस": 24, "पच्चीस": 25,
	"छब्बीस": 26, "सत्ताईस": 27, "अट्ठाईस": 28, "उनतीस": 29, "तीस": 30,
	"इकतीस": 31, "बत्तीस": 32, "तैंतीस": 33, "चौंतीस": 34, "पैंतीस": 35,
	"छत्तीस": 36, "सैंतीस": 37, "अड़तीस": 38, "उनतालीस": 39, "चालीस": 40,
	"इकतालीस": 41, "बयालीस": 42, "तैंतालीस": 43, "चवालीस": 44, "पैंतालीस": 45,
	"छियालीस": 46, "सैंतालीस": 47, "अड़तालीस": 48, "उनचास": 49, "पचास": 50,
	"इक्यावन": 51, "बावन": 52, "तिरपन": 53, "चौवन": 54, "पचपन": 55,
	"छप्पन": 56, "सत्तावन": 57, "अट्ठावन": 58, "उनसठ": 59, "साठ": 60,
	"इकसठ": 61, "बासठ": 62, "तिरसठ": 63, "चौंसठ": 64, "पैंसठ": 65,
	"छियासठ": 66, "सड़सठ": 67, "अड़सठ": 68, "उनहत्तर": 69, "सत्तर": 70,
	"इकहत्तर": 71, "बहत्तर": 72, "तिहत्तर": 73, "चौहत्तर": 74, "पचहत्तर": 75,
	"छिहत्तर": 76, "सतहत्तर": 77, "अठहत्तर": 78, "उनासी": 79, "अस्सी": 80,
	"इक्यासी": 81, "बयासी": 82, "तिरासी": 83, "चौरासी": 84, "पचासी": 85,
	"छियासी": 86, "सतासी": 87, "अट्ठासी": 88, "नवासी": 89, "नब्बे": 90,
	"इक्यानवे": 91, "बानवे": 92, "तिरानवे": 93, "चौरानवे": 94, "पचानवे": 95,
	"छियानवे": 96, "सत्तानवे": 97, "अट्ठानवे": 98, "निन्यानवे": 99,
}

var valHiOrdinals = map[string]int64{
	"pehla": 1, "pahla": 1, "pehle": 1, "pahle": 1,
	"doosra": 2, "dusra": 2, "doosre": 2, "dusre": 2,
	"teesra": 3, "tisra": 3, "teesre": 3, "tisre": 3,
	"chautha": 4, "chauthe": 4, "paanchva": 5, "panchva": 5,
	"chhatha": 6, "saatva": 7, "aathva": 8, "nauva": 9, "dasva": 10,
	"पहला": 1, "पहले": 1, "पहली": 1,
	"दूसरा": 2, "दूसरे": 2, "दूसरी": 2,
	"तीसरा": 3, "तीसरे": 3, "तीसरी": 3,
	"चौथा": 4, "चौथे": 4, "चौथी": 4,
	"पाँचवाँ": 5, "पांचवां": 5, "पाँचवें": 5,
	"छठा": 6, "सातवाँ": 7, "आठवाँ": 8, "नौवाँ": 9, "दसवाँ": 10,
}

var valScaleMultipliers = map[string]int64{
	"hundred": 100, "sau": 100, "सौ": 100,
	"thousand": 1_000, "hazaar": 1_000, "hazar": 1_000, "हजार": 1_000, "हज़ार": 1_000,
	"lakh": 100_000, "lac": 100_000, "लाख": 100_000,
	"million": 1_000_000,
	"crore":   10_000_000, "करोड़": 10_000_000,
	"billion": 1_000_000_000,
}

var valHindiFractionPrefixes = map[string]float64{
	"sawa": 0.25, "सवा": 0.25,
	"saade": 0.5, "sadhe": 0.5, "साढ़े": 0.5, "साढे": 0.5,
	"paune": -0.25, "पौने": -0.25,
}

var valStandaloneFractions = map[string]float64{
	"dedh": 1.5, "डेढ़": 1.5,
	"dhai": 2.5, "ढाई": 2.5,
}

var valTimeAmPmUnits = map[string]bool{
	"am": true, "pm": true, "a.m": true, "p.m": true, "a.m.": true, "p.m.": true,
	"baje": true, "बजे": true, "o'clock": true,
}

var valConnectorWords = map[string]bool{
	"point": true, "dot": true, "दशमलव": true, "डॉट": true,
	"colon": true, "कोलन": true, "slash": true, "स्लैश": true,
	"dash": true, "hyphen": true,
}

type numTokenKind int

const (
	numTokNone numTokenKind = iota
	numTokValue
	numTokScale
	numTokFracPrefix
	numTokStandaloneFrac
	numTokOrdinal
	numTokAnd
)

type parsedNumToken struct {
	raw     string
	lower   string
	kind    numTokenKind
	val     int64
	fval    float64
	isDigit bool
}

func tokenizeForNumbers(s string) []string {
	s = devanagariToASCIIDigits(s)
	// Split whitespace and hyphens/dashes/slashes so "forty-two" or "75-GB" splits cleanly,
	// while keeping decimal/time/comma tokens intact unless mixed with letters.
	var toks []string
	var cur strings.Builder
	flush := func() {
		if cur.Len() > 0 {
			toks = append(toks, cur.String())
			cur.Reset()
		}
	}
	for _, r := range s {
		if unicode.IsSpace(r) || r == '-' || r == '—' || r == '–' || r == '/' {
			flush()
			continue
		}
		cur.WriteRune(r)
	}
	flush()
	return toks
}

func stripTokenEdgePunct(tok string) string {
	return strings.TrimFunc(tok, func(r rune) bool {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r) {
			return false
		}
		return true
	})
}

func classifyNumToken(tok, prevLower, nextLower, lang string) parsedNumToken {
	core := stripTokenEdgePunct(tok)
	if core == "" {
		return parsedNumToken{raw: tok}
	}
	low := strings.ToLower(core)
	if low == "and" || low == "aur" || low == "और" {
		return parsedNumToken{raw: tok, lower: low, kind: numTokAnd}
	}
	// "second" is an ordinal ONLY when not used as a time unit ("12 second", "a second", "thirty second cooldown").
	if low == "second" {
		switch prevLower {
		case "a", "per", "every", "one", "ek", "एक":
			return parsedNumToken{raw: tok, lower: low}
		}
		if len(prevLower) > 0 && prevLower[len(prevLower)-1] >= '0' && prevLower[len(prevLower)-1] <= '9' {
			return parsedNumToken{raw: tok, lower: low}
		}
		switch nextLower {
		case "cooldown", "gap", "sleep", "clip", "delay", "timeout", "buffer", "window", "interval", "pause", "timer", "break", "mark", "limit", "threshold":
			return parsedNumToken{raw: tok, lower: low}
		}
		return parsedNumToken{raw: tok, lower: low, kind: numTokOrdinal, val: 2}
	}
	if v, ok := valEnCardinals[low]; ok {
		return parsedNumToken{raw: tok, lower: low, kind: numTokValue, val: v, isDigit: v >= 0 && v <= 9}
	}
	if v, ok := valEnOrdinals[low]; ok {
		return parsedNumToken{raw: tok, lower: low, kind: numTokOrdinal, val: v}
	}
	isEnOnly := strings.EqualFold(strings.TrimSpace(lang), "en")
	if !isEnOnly {
		// Hindi/Hinglish number words ("do", "teen", "saat", "dus", etc.) — never interpret
		// English verbs like "do" as Hindi 2 inside English-only dictations.
		if low == "che" {
			return parsedNumToken{raw: tok, lower: low, kind: numTokValue, val: 6, isDigit: true}
		}
		if low == "dus" {
			return parsedNumToken{raw: tok, lower: low, kind: numTokValue, val: 10}
		}
		if low == "pachaas" {
			return parsedNumToken{raw: tok, lower: low, kind: numTokValue, val: 50}
		}
		if v, ok := valHiCardinals[low]; ok {
			return parsedNumToken{raw: tok, lower: low, kind: numTokValue, val: v, isDigit: v >= 0 && v <= 9}
		}
		if v, ok := valHiOrdinals[low]; ok {
			return parsedNumToken{raw: tok, lower: low, kind: numTokOrdinal, val: v}
		}
	}
	if s, ok := valScaleMultipliers[low]; ok {
		if isEnOnly && (low == "sau" || low == "hazaar" || low == "hazar" || low == "lakh" || low == "lac" || low == "crore") {
			return parsedNumToken{raw: tok, lower: low}
		}
		return parsedNumToken{raw: tok, lower: low, kind: numTokScale, val: s}
	}
	if !isEnOnly {
		if f, ok := valHindiFractionPrefixes[low]; ok {
			return parsedNumToken{raw: tok, lower: low, kind: numTokFracPrefix, fval: f}
		}
		if f, ok := valStandaloneFractions[low]; ok {
			return parsedNumToken{raw: tok, lower: low, kind: numTokStandaloneFrac, fval: f}
		}
	}
	if low == "half" || (!isEnOnly && (low == "aadha" || low == "आधा")) {
		return parsedNumToken{raw: tok, lower: low, kind: numTokStandaloneFrac, fval: 0.5}
	}
	if low == "quarter" {
		return parsedNumToken{raw: tok, lower: low, kind: numTokStandaloneFrac, fval: 0.25}
	}
	if low == "dozen" {
		return parsedNumToken{raw: tok, lower: low, kind: numTokValue, val: 12}
	}
	return parsedNumToken{raw: tok, lower: low}
}

type numberGroundSet struct {
	values map[string]bool
}

func newNumberGroundSet() *numberGroundSet {
	return &numberGroundSet{values: make(map[string]bool)}
}

func (g *numberGroundSet) addInt(v int64) {
	if v >= 0 {
		g.values[strconv.FormatInt(v, 10)] = true
	}
}

func (g *numberGroundSet) addFloat(f float64) {
	s := strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.4f", f), "0"), ".")
	g.values[s] = true
	// Also support clock conversion of Hindi quarter/half fractions (e.g. 3.5 -> 330 for "3:30", 2.25 -> 215, 3.75 -> 345).
	whole := int64(f)
	frac := f - float64(whole)
	if frac > 0.24 && frac < 0.26 {
		g.addInt(whole*100 + 15)
	} else if frac > 0.49 && frac < 0.51 {
		g.addInt(whole*100 + 30)
	} else if frac > 0.74 && frac < 0.76 {
		g.addInt(whole*100 + 45)
	}
}

// extractSupportedNumbers builds the complete set of numeric values justified by rawInput
// from explicit Arabic digit runs and multilingual spoken number spans.
func extractSupportedNumbers(rawInput, lang string) *numberGroundSet {
	g := newNumberGroundSet()
	normIn := devanagariToASCIIDigits(strings.ToLower(rawInput))

	// 1. Explicit Arabic digit runs in rawInput.
	for _, m := range valDigitTokenRe.FindAllString(normIn, -1) {
		addDigitRunTokens(g, m)
	}

	// 2. Spoken number spans (English, Hindi Devanagari, Hinglish).
	rawToks := tokenizeForNumbers(rawInput)
	parsed := make([]parsedNumToken, len(rawToks))
	prevLow := ""
	for i, t := range rawToks {
		nextLow := ""
		if i+1 < len(rawToks) {
			nextLow = strings.ToLower(stripTokenEdgePunct(rawToks[i+1]))
		}
		parsed[i] = classifyNumToken(t, prevLow, nextLow, lang)
		prevLow = parsed[i].lower
	}

	var spanParts [][]string // track consecutive spans separated by "point"/"dot"/"colon"/etc.
	i := 0
	for i < len(parsed) {
		if parsed[i].kind == numTokNone || parsed[i].kind == numTokAnd {
			if !valConnectorWords[parsed[i].lower] {
				addConnectorConcat(g, spanParts)
				spanParts = nil
			}
			i++
			continue
		}

		// Consume a contiguous spoken number span. An ordinal terminates the span
		// and never combines with a preceding number < 20 (so "macOS fourteen second check"
		// yields 14 and 2 separately, while "twenty second" yields 22).
		j := i
		for j < len(parsed) {
			k := parsed[j].kind
			if k == numTokNone {
				break
			}
			if k == numTokOrdinal && j > i {
				prev := parsed[j-1]
				if prev.kind != numTokValue || prev.val < 20 || prev.val%10 != 0 {
					break
				}
			}
			if k == numTokAnd {
				if j+1 < len(parsed) && parsed[j+1].kind != numTokNone && parsed[j+1].kind != numTokAnd {
					j++
					continue
				}
				break
			}
			j++
			if k == numTokOrdinal {
				break
			}
		}

		vals := evalSpokenSpan(parsed[i:j], j < len(parsed) && valTimeAmPmUnits[parsed[j].lower])
		for _, v := range vals {
			g.values[v] = true
		}
		if len(vals) > 0 {
			spanParts = append(spanParts, vals)
		}
		i = j
	}
	addConnectorConcat(g, spanParts)

	// 3. Common scale suffixes in digits ("2B" from "two billion", "300M", "50k").
	if strings.Contains(normIn, "percent") || strings.Contains(normIn, "प्रतिशत") {
		// percentages already match numeric core
	}

	return g
}

func addDigitRunTokens(g *numberGroundSet, m string) {
	if valCommaIntRe.MatchString(m) || valIndianIntRe.MatchString(m) {
		g.values[strings.ReplaceAll(m, ",", "")] = true
		return
	}
	g.values[m] = true
	stripped := strings.NewReplacer(",", "", ":", "", ".", "", "/", "", "-", "").Replace(m)
	if stripped != "" {
		g.values[stripped] = true
	}
	if valNumberSepRe.MatchString(m) {
		for _, part := range valNumberSepRe.Split(m, -1) {
			part = strings.ReplaceAll(part, ",", "")
			if part != "" {
				g.values[part] = true
				if n, err := strconv.ParseInt(part, 10, 64); err == nil {
					g.addInt(n)
				}
			}
		}
	}
	if n, err := strconv.ParseInt(stripped, 10, 64); err == nil {
		g.addInt(n)
	}
}

func addConnectorConcat(g *numberGroundSet, parts [][]string) {
	if len(parts) < 2 {
		return
	}
	// If spans are joined by "point"/"dot"/"colon" (e.g. "three point five" -> "3.5" / "35",
	// "v zero point ten point zero" -> "0100"), allow both decimal and concatenated forms.
	var joined strings.Builder
	for _, p := range parts {
		if len(p) > 0 {
			joined.WriteString(p[0])
		}
	}
	if joined.Len() > 0 {
		g.values[joined.String()] = true
	}
	if len(parts) == 2 && len(parts[0]) > 0 && len(parts[1]) > 0 {
		g.values[parts[0][0]+"."+parts[1][0]] = true
	}
}

// evalSpokenSpan evaluates a contiguous sequence of spoken number tokens into exact numeric representations.
// Crucially, compound expressions like "do sau" (200), "teen sau" (300), and "one fifty" (150)
// do NOT leak sub-tokens like 20, 30, or 50.
func evalSpokenSpan(span []parsedNumToken, followedByTimeUnit bool) []string {
	var out []string
	addStr := func(s string) {
		for _, ex := range out {
			if ex == s {
				return
			}
		}
		out = append(out, s)
	}
	addInt := func(v int64) {
		if v >= 0 {
			addStr(strconv.FormatInt(v, 10))
		}
	}
	addFloat := func(f float64) {
		tmp := newNumberGroundSet()
		tmp.addFloat(f)
		for k := range tmp.values {
			addStr(k)
		}
	}

	// Single ordinal ("first", "pehla", "nineteenth").
	if len(span) == 1 && span[0].kind == numTokOrdinal {
		addInt(span[0].val)
		return out
	}

	// Hindi fraction prefix: "saade teen" (3.5 / 3:30), "sawa do" (2.25 / 2:15), "paune char" (3.75 / 3:45),
	// or "dhai hazaar" (2500), "dedh sau" (150).
	if span[0].kind == numTokFracPrefix || span[0].kind == numTokStandaloneFrac {
		if span[0].kind == numTokFracPrefix && len(span) >= 2 && span[1].kind == numTokValue {
			base := float64(span[1].val) + span[0].fval
			if len(span) >= 3 && span[2].kind == numTokScale {
				addInt(int64(base * float64(span[2].val)))
			} else {
				addFloat(base)
				addInt(span[1].val)
			}
			return out
		}
		if span[0].kind == numTokStandaloneFrac {
			if len(span) >= 2 && span[1].kind == numTokScale {
				addInt(int64(span[0].fval * float64(span[1].val)))
			} else {
				addFloat(span[0].fval)
			}
			return out
		}
	}

	// Check for inline Hindi standalone fraction + scale or remaining tokens ("dhai hazaar").
	// Check if all tokens are single digits (digit-by-digit: "four zero one", "nine zero nine two", "चार पाँच दो एक").
	allSingleDigits := len(span) >= 2
	for _, t := range span {
		if t.kind != numTokValue || !t.isDigit {
			allSingleDigits = false
			break
		}
	}
	if allSingleDigits {
		var cat strings.Builder
		for _, t := range span {
			cat.WriteString(strconv.FormatInt(t.val, 10))
		}
		addStr(cat.String())
		// In time phrases like "nine oh five", 9:05 -> "905" (already added!) plus 9 and 5.
		if followedByTimeUnit && len(span) == 3 && span[1].val == 0 {
			addInt(span[0].val)
			addInt(span[2].val)
		}
		return out
	}

	// Colloquial 2-part hundreds / years / clock times:
	// - "one fifty" -> 150 (NOT 50!)
	// - "seven fifty" -> 750
	// - "two thirty pm" -> 2:30 -> "230" (and 2, 30 when followed by am/pm/baje)
	// - "twenty twenty seven" -> 2027
	// - "forty ninety six" -> 4096
	// - "one twenty six" -> 126 (also covers "1.26" stripped)
	if len(span) == 2 && span[0].kind == numTokValue && span[1].kind == numTokValue {
		a, b := span[0].val, span[1].val
		if a >= 1 && a <= 9 && b >= 10 && b <= 99 {
			addInt(a*100 + b)
			if followedByTimeUnit {
				addInt(a)
				addInt(b)
			}
			return out
		}
		if a >= 10 && a <= 99 && b >= 10 && b <= 99 && a%10 == 0 && b < 10 {
			// Wait: "twenty two" -> 22
			addInt(a + b)
			return out
		}
		if a >= 10 && a <= 99 && b >= 10 && b <= 99 && !(a%10 == 0 && b < 10) {
			// "twenty sixty" (ASR stutter/list of two tens multiples) -> allow 20 and 60,
			// while "twenty twenty" -> 2020 and "forty ninety" -> 4090.
			if a%10 == 0 && b%10 == 0 && a != 20 {
				addInt(a)
				addInt(b)
				return out
			}
			if a == 20 && b%10 == 0 && b > 20 {
				addInt(a)
				addInt(b)
			}
			addInt(a*100 + b)
			return out
		}
	}
	if len(span) == 3 && span[0].kind == numTokValue && span[1].kind == numTokValue && span[2].kind == numTokValue {
		a, b, c := span[0].val, span[1].val, span[2].val
		// "one twenty six" -> 126
		if a >= 1 && a <= 9 && b >= 20 && b <= 90 && b%10 == 0 && c >= 1 && c <= 9 {
			addInt(a*100 + b + c)
			if followedByTimeUnit {
				addInt(a)
				addInt(b + c)
			}
			return out
		}
		// "twenty twenty seven" -> 2027, "forty ninety six" -> 4096
		if a >= 10 && a <= 99 && b >= 20 && b <= 90 && b%10 == 0 && c >= 1 && c <= 9 {
			addInt(a*100 + b + c)
			return out
		}
	}

	// Standard compositional number parsing (hundred / thousand / million / billion / lakh / crore).
	var total int64
	var current int64
	usedLargeScale := false
	var headBeforeLargeScale int64
	for idx, t := range span {
		switch t.kind {
		case numTokValue:
			// Phonetic Hinglish ASR: "saath" (60) right before "sau"/"hazaar" ("saath sau pachaas" -> 750)
			// represents "saat" (7), as "60 hundred" is non-standard in Hindi.
			val := t.val
			if t.lower == "saath" && idx+1 < len(span) && span[idx+1].kind == numTokScale && span[idx+1].val >= 100 {
				val = 7
			}
			current += val
		case numTokOrdinal:
			current += t.val
		case numTokScale:
			if current == 0 {
				current = 1
			}
			if t.val >= 1000 {
				if !usedLargeScale && idx == len(span)-1 {
					headBeforeLargeScale = current
				}
				usedLargeScale = true
				total += current * t.val
				current = 0
			} else {
				// 100 ("hundred" / "sau" / "सौ"): never expose the multiplier head alone.
				current *= t.val
			}
		}
	}
	total += current
	addInt(total)
	if headBeforeLargeScale > 0 {
		// Allows "two billion" -> "2B", "fifty thousand" -> "50k", "twenty lakh" -> "20L".
		addInt(headBeforeLargeScale)
	}
	return out
}

// sequentialListLineNumbers returns the set of line indices (0-based) whose leading
// "N. " or "N) " prefix is part of a valid 1-based sequential numbered list (1., 2., 3., ...).
func sequentialListLineNumbers(lines []string) map[int]bool {
	type item struct {
		lineIdx int
		num     int
	}
	var seq []item
	for i, ln := range lines {
		m := valLineListNumRe.FindStringSubmatch(ln)
		if len(m) == 2 {
			if n, err := strconv.Atoi(m[1]); err == nil {
				seq = append(seq, item{lineIdx: i, num: n})
			}
		}
	}
	exempt := make(map[int]bool)
	if len(seq) < 2 {
		return exempt
	}
	expected := 1
	var run []int
	flushRun := func() {
		if len(run) >= 2 {
			for _, idx := range run {
				exempt[idx] = true
			}
		}
		run = nil
		expected = 1
	}
	for _, it := range seq {
		if it.num == expected && expected <= 30 {
			run = append(run, it.lineIdx)
			expected++
		} else {
			flushRun()
			if it.num == 1 {
				run = []int{it.lineIdx}
				expected = 2
			}
		}
	}
	flushRun()
	return exempt
}

// hasNumericIntegrityFailure verifies that:
//  1. Every numeric value in candidateOutput (digits or spoken number words >= 2) is
//     supported by an explicit digit token or spoken number expression in rawInput.
//  2. Explicit Arabic digit tokens in non-correction clauses of rawInput are not altered
//     or dropped into incompatible numbers.
func hasNumericIntegrityFailure(rawInput, candidateOutput, lang string) bool {
	supported := extractSupportedNumbers(rawInput, lang)
	outLines := strings.Split(candidateOutput, "\n")
	exemptListLines := sequentialListLineNumbers(outLines)

	// 1. Check all explicit Arabic digit runs in candidateOutput.
	for li, ln := range outLines {
		checkLine := devanagariToASCIIDigits(strings.ToLower(ln))
		if exemptListLines[li] {
			checkLine = valLineListNumRe.ReplaceAllString(checkLine, "")
		}
		for _, m := range valDigitTokenRe.FindAllString(checkLine, -1) {
			if !isDigitTokenSupported(m, supported) {
				return true
			}
		}
	}

	// 2. Check spoken number spans >= 2 (or 0) in candidateOutput in case an LLM wrote
	//    an invented number as words (e.g. "sixty seconds" or "one hundred") instead of digits.
	outToks := tokenizeForNumbers(candidateOutput)
	outParsed := make([]parsedNumToken, len(outToks))
	prevLow := ""
	for i, t := range outToks {
		nextLow := ""
		if i+1 < len(outToks) {
			nextLow = strings.ToLower(stripTokenEdgePunct(outToks[i+1]))
		}
		outParsed[i] = classifyNumToken(t, prevLow, nextLow, lang)
		prevLow = outParsed[i].lower
	}
	inLow := strings.ToLower(rawInput)
	i := 0
	for i < len(outParsed) {
		if outParsed[i].kind == numTokNone || outParsed[i].kind == numTokAnd {
			i++
			continue
		}
		j := i
		for j < len(outParsed) {
			k := outParsed[j].kind
			if k == numTokNone {
				break
			}
			if k == numTokOrdinal && j > i {
				prev := outParsed[j-1]
				if prev.kind != numTokValue || prev.val < 20 || prev.val%10 != 0 {
					break
				}
			}
			if k == numTokAnd {
				if j+1 < len(outParsed) && outParsed[j+1].kind != numTokNone && outParsed[j+1].kind != numTokAnd {
					j++
					continue
				}
				break
			}
			j++
			if k == numTokOrdinal {
				break
			}
		}
		// Ignore single-word "one"/"first"/"ek"/"एक" prose usages and "a"/"dozen".
		if j-i == 1 && (outParsed[i].val == 1 || outParsed[i].kind == numTokOrdinal || outParsed[i].kind == numTokStandaloneFrac) {
			i = j
			continue
		}
		vals := evalSpokenSpan(outParsed[i:j], j < len(outParsed) && valTimeAmPmUnits[outParsed[j].lower])
		if len(vals) > 0 {
			// Check if any evaluated value is supported (or token itself literally appeared in rawInput).
			anyOK := false
			for _, v := range vals {
				if supported.values[v] {
					anyOK = true
					break
				}
			}
			if !anyOK {
				// Allow if exact spoken phrase appeared verbatim in rawInput (e.g. idiomatic "do chaar").
				var phrase strings.Builder
				for k := i; k < j; k++ {
					if k > i {
						phrase.WriteByte(' ')
					}
					phrase.WriteString(outParsed[k].lower)
				}
				if !strings.Contains(inLow, phrase.String()) {
					return true
				}
			}
		}
		i = j
	}

	// 3. Verify explicit Arabic digit runs in non-correction clauses of rawInput aren't silently lost.
	outSupported := extractSupportedNumbers(candidateOutput, lang)
	for _, clause := range splitValidatorClauses(rawInput) {
		if valCorrOrFSRe.MatchString(clause) {
			continue
		}
		normClause := devanagariToASCIIDigits(strings.ToLower(clause))
		for _, m := range valDigitTokenRe.FindAllString(normClause, -1) {
			if !isDigitTokenSupported(m, outSupported) {
				return true
			}
		}
	}

	return false
}

func isDigitTokenSupported(m string, supported *numberGroundSet) bool {
	if valCommaIntRe.MatchString(m) || valIndianIntRe.MatchString(m) {
		clean := strings.ReplaceAll(m, ",", "")
		if supported.values[clean] {
			return true
		}
		if n, err := strconv.ParseInt(clean, 10, 64); err == nil {
			if supported.values[strconv.FormatInt(n, 10)] {
				return true
			}
		}
		return false
	}
	if supported.values[m] {
		return true
	}
	stripped := strings.NewReplacer(",", "", ":", "", ".", "", "/", "", "-", "").Replace(m)
	if stripped != "" && supported.values[stripped] {
		return true
	}
	if n, err := strconv.ParseInt(stripped, 10, 64); err == nil {
		if supported.values[strconv.FormatInt(n, 10)] {
			return true
		}
	}
	// Composite separated numbers like "192.168.1.10", "v0.10.0", "2:30", "8:00", "3.5" ->
	// valid when EVERY separator-split component is supported (or ":00" minute on valid clock hour).
	if valNumberSepRe.MatchString(m) {
		if strings.Contains(m, ":") {
			parts := strings.Split(m, ":")
			if len(parts) == 2 && parts[1] == "00" && supported.values[parts[0]] {
				return true
			}
		}
		parts := valNumberSepRe.Split(m, -1)
		allOK := len(parts) > 0
		for _, part := range parts {
			part = strings.ReplaceAll(part, ",", "")
			if part == "" {
				continue
			}
			partOK := supported.values[part]
			if !partOK {
				if n, err := strconv.ParseInt(part, 10, 64); err == nil {
					partOK = supported.values[strconv.FormatInt(n, 10)]
				}
			}
			if !partOK {
				allOK = false
				break
			}
		}
		if allOK {
			return true
		}
	}
	return false
}
