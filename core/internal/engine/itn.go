package engine

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"
)

var itnOnes = map[string]int64{
	"zero": 0, "oh": 0, "one": 1, "two": 2, "three": 3, "four": 4,
	"five": 5, "six": 6, "seven": 7, "eight": 8, "nine": 9, "ten": 10,
	"eleven": 11, "twelve": 12, "thirteen": 13, "fourteen": 14, "fifteen": 15,
	"sixteen": 16, "seventeen": 17, "eighteen": 18, "nineteen": 19,
}

var itnTens = map[string]int64{
	"twenty": 20, "thirty": 30, "forty": 40, "fifty": 50,
	"sixty": 60, "seventy": 70, "eighty": 80, "ninety": 90,
}

var itnScales = map[string]int64{
	"thousand": 1_000,
	"million":  1_000_000,
	"billion":  1_000_000_000,
}

var itnUnits = map[string]string{
	"percent": "%", "percentage": "%",
	"millisecond": "ms", "milliseconds": "ms",
	"second": "s", "seconds": "s",
	"kilometer": "km", "kilometers": "km",
	"kilogram": "kg", "kilograms": "kg",
	"meter": "m", "meters": "m",
	"centimeter": "cm", "centimeters": "cm",
	"millimeter": "mm", "millimeters": "mm",
	"byte": "B", "bytes": "B",
	"kilobyte": "KB", "kilobytes": "KB",
	"megabyte": "MB", "megabytes": "MB", "meg": "MB", "megs": "MB",
	"gigabyte": "GB", "gigabytes": "GB", "gig": "GB", "gigs": "GB",
	"terabyte": "TB", "terabytes": "TB",
	"hertz": "Hz", "kilohertz": "kHz", "megahertz": "MHz", "gigahertz": "GHz",
	"pixel": "px", "pixels": "px",
}

var itnCurrencies = map[string]string{
	"dollar": "$", "dollars": "$",
	"euro": "€", "euros": "€",
	"pound": "£", "pounds": "£",
	"rupee": "₹", "rupees": "₹",
}

var devFileExtensions = map[string]struct{}{
	"c": {}, "cpp": {}, "css": {}, "env": {}, "gguf": {}, "go": {}, "graphql": {},
	"h": {}, "hpp": {}, "html": {}, "java": {}, "js": {}, "json": {}, "jsonl": {},
	"jsx": {}, "kt": {}, "lock": {}, "lua": {}, "md": {}, "mdx": {}, "nix": {},
	"onnx": {}, "plist": {}, "proto": {}, "py": {}, "rb": {}, "rs": {}, "scss": {},
	"sh": {}, "sql": {}, "swift": {}, "tf": {}, "toml": {}, "ts": {}, "tsx": {},
	"yaml": {}, "yml": {}, "zig": {}, "zsh": {},
}

var domainDotTLDs = map[string]struct{}{
	"com": {}, "org": {}, "net": {}, "io": {}, "dev": {}, "ai": {},
	"app": {}, "edu": {}, "gov": {}, "tech": {}, "xyz": {}, "info": {},
}

var emailTLDs = map[string]struct{}{
	"com": {}, "org": {}, "net": {}, "io": {}, "dev": {}, "ai": {}, "co": {},
	"app": {}, "edu": {}, "gov": {}, "in": {}, "uk": {}, "ca": {}, "de": {},
	"fr": {}, "jp": {}, "us": {}, "au": {}, "eu": {}, "me": {}, "xyz": {},
	"tech": {}, "sh": {}, "info": {}, "gg": {},
}

var proseStopStems = map[string]struct{}{
	"a": {}, "an": {}, "and": {}, "as": {}, "at": {}, "by": {}, "do": {},
	"for": {}, "from": {}, "he": {}, "in": {}, "is": {}, "it": {}, "my": {},
	"no": {}, "of": {}, "on": {}, "or": {}, "so": {}, "the": {}, "to": {},
	"up": {}, "we": {},
}

// ApplyInverseTextNorm converts spoken numbers, percentages, currencies,
// technical units, times, emails, versions, and code file extensions into
// concise written forms while preserving ordinary prose ("one day", "a line").
func ApplyInverseTextNorm(text, language string) string {
	norm := NormalizeLanguageCode(language)
	if norm != "" && norm != "en" && norm != "hinglish" {
		return text
	}
	if strings.TrimSpace(text) == "" {
		return text
	}

	lines := strings.Split(text, "\n")
	for i, line := range lines {
		lines[i] = applyITNLine(line)
	}
	return strings.Join(lines, "\n")
}

func applyITNLine(line string) string {
	tokens := strings.Fields(line)
	if len(tokens) == 0 {
		return line
	}

	out := make([]string, 0, len(tokens))
	for i := 0; i < len(tokens); {
		// 1. Developer file & version tokens: "v two dot one" -> "v2.1", "main dot go" -> "main.go"
		if repl, consumed, ok := matchDevDotAt(tokens, i); ok {
			out = append(out, repl)
			i += consumed
			continue
		}
		// 2. Spoken email: "alice at example dot com" -> "alice@example.com"
		if repl, consumed, ok := matchSpokenEmailAt(tokens, i); ok {
			out = append(out, repl)
			i += consumed
			continue
		}
		// 3. Spoken time: "two thirty pm" / "three oh five am" -> "2:30 pm" / "3:05 am"
		if repl, consumed, ok := matchSpokenTimeAt(tokens, i); ok {
			out = append(out, repl)
			i += consumed
			continue
		}
		// 4. Number + unit / currency / percent, or multi-digit / tens ("sixty" -> "60")
		if repl, consumed, ok := matchSpokenNumberOrUnitAt(tokens, i); ok {
			out = append(out, repl)
			i += consumed
			continue
		}
		out = append(out, tokens[i])
		i++
	}
	return strings.Join(out, " ")
}

func matchDevDotAt(tokens []string, i int) (string, int, bool) {
	// "v two dot one dot zero" or "v two dot one"
	if i+3 < len(tokens) {
		_, c0, _ := splitPunct(tokens[i])
		_, c1, _ := splitPunct(tokens[i+1])
		_, c2, _ := splitPunct(tokens[i+2])
		_, c3, trail3 := splitPunct(tokens[i+3])
		if strings.EqualFold(c0, "v") && strings.EqualFold(c2, "dot") {
			if d1, ok1 := parseSingleIntOrDigit(c1); ok1 {
				if d2, ok2 := parseSingleIntOrDigit(c3); ok2 {
					if i+5 < len(tokens) && trail3 == "" {
						_, c4, _ := splitPunct(tokens[i+4])
						_, c5, trail5 := splitPunct(tokens[i+5])
						if strings.EqualFold(c4, "dot") {
							if d3, ok3 := parseSingleIntOrDigit(c5); ok3 {
								return fmt.Sprintf("v%d.%d.%d%s", d1, d2, d3, trail5), 6, true
							}
						}
					}
					return fmt.Sprintf("v%d.%d%s", d1, d2, trail3), 4, true
				}
			}
		}
	}
	// "<stem> dot <ext>"
	if i+2 < len(tokens) {
		lead0, stem, trail0 := splitPunct(tokens[i])
		_, dotWord, _ := splitPunct(tokens[i+1])
		_, ext, trail2 := splitPunct(tokens[i+2])
		if trail0 == "" && strings.EqualFold(dotWord, "dot") && isASCIIIdentifier(stem) {
			stemLower := strings.ToLower(stem)
			extLower := strings.ToLower(ext)
			if _, banned := proseStopStems[stemLower]; !banned {
				_, validExt := devFileExtensions[extLower]
				_, validDomainTLD := domainDotTLDs[extLower]
				if validExt || validDomainTLD {
					return lead0 + stem + "." + extLower + trail2, 3, true
				}
			}
		}
	}
	return "", 0, false
}

func matchSpokenEmailAt(tokens []string, i int) (string, int, bool) {
	// Handle "<part1> dot <part2> at <host> dot <tld>" (e.g., "john dot doe at gmail dot com")
	if i+6 < len(tokens) {
		lead0, p1, trail0 := splitPunct(tokens[i])
		_, dot1, _ := splitPunct(tokens[i+1])
		_, p2, trail2 := splitPunct(tokens[i+2])
		_, atWord, _ := splitPunct(tokens[i+3])
		_, host, trail4 := splitPunct(tokens[i+4])
		_, dot2, _ := splitPunct(tokens[i+5])
		_, tld, trail6 := splitPunct(tokens[i+6])
		if trail0 == "" && trail2 == "" && trail4 == "" &&
			strings.EqualFold(dot1, "dot") && strings.EqualFold(atWord, "at") && strings.EqualFold(dot2, "dot") &&
			isEmailPart(p1) && isEmailPart(p2) && isEmailPart(host) {
			if _, ok := emailTLDs[strings.ToLower(tld)]; ok {
				return fmt.Sprintf("%s%s.%s@%s.%s%s", lead0, strings.ToLower(p1), strings.ToLower(p2), strings.ToLower(host), strings.ToLower(tld), trail6), 7, true
			}
		}
	}
	// Handle "<part1> dot <part2> at <domain>" (e.g., "john dot doe at gmail.com")
	if i+4 < len(tokens) {
		lead0, p1, trail0 := splitPunct(tokens[i])
		_, dotWord, _ := splitPunct(tokens[i+1])
		_, p2, trail2 := splitPunct(tokens[i+2])
		_, atWord, _ := splitPunct(tokens[i+3])
		_, domain, trail4 := splitPunct(tokens[i+4])
		if trail0 == "" && trail2 == "" && strings.EqualFold(dotWord, "dot") && strings.EqualFold(atWord, "at") &&
			isEmailPart(p1) && isEmailPart(p2) {
			if lastDot := strings.LastIndexByte(domain, '.'); lastDot > 0 && lastDot < len(domain)-1 {
				host := domain[:lastDot]
				tld := strings.ToLower(domain[lastDot+1:])
				if _, ok := emailTLDs[tld]; ok && isEmailPart(host) {
					return fmt.Sprintf("%s%s.%s@%s%s", lead0, strings.ToLower(p1), strings.ToLower(p2), strings.ToLower(domain), trail4), 5, true
				}
			}
		}
	}
	// Handle 3-token form where ASR already fused dot ("harsh.narayan at hotmail.com")
	if i+2 < len(tokens) {
		lead0, local, trail0 := splitPunct(tokens[i])
		_, atWord, _ := splitPunct(tokens[i+1])
		_, domain, trail2 := splitPunct(tokens[i+2])
		if trail0 == "" && strings.EqualFold(atWord, "at") && isEmailPart(local) && !strings.Contains(local, "@") {
			if lastDot := strings.LastIndexByte(domain, '.'); lastDot > 0 && lastDot < len(domain)-1 {
				host := domain[:lastDot]
				tld := strings.ToLower(domain[lastDot+1:])
				if _, ok := emailTLDs[tld]; ok && isEmailPart(host) {
					return fmt.Sprintf("%s%s@%s%s", lead0, strings.ToLower(local), strings.ToLower(domain), trail2), 3, true
				}
			}
		}
	}
	// Handle "<local> at <host> dot <tld>"
	if i+4 >= len(tokens) {
		return "", 0, false
	}
	lead0, local, trail0 := splitPunct(tokens[i])
	_, atWord, _ := splitPunct(tokens[i+1])
	_, host, _ := splitPunct(tokens[i+2])
	_, dotWord, _ := splitPunct(tokens[i+3])
	_, tld, trail4 := splitPunct(tokens[i+4])

	if trail0 != "" || !strings.EqualFold(atWord, "at") || !strings.EqualFold(dotWord, "dot") {
		return "", 0, false
	}
	if !isEmailPart(local) || !isEmailPart(host) {
		return "", 0, false
	}
	if _, ok := emailTLDs[strings.ToLower(tld)]; !ok {
		return "", 0, false
	}
	return fmt.Sprintf("%s%s@%s.%s%s", lead0, strings.ToLower(local), strings.ToLower(host), strings.ToLower(tld), trail4), 5, true
}

func matchSpokenTimeAt(tokens []string, i int) (string, int, bool) {
	// Look for "<hour(1..12)> <minute(10..59 or 'oh' digit)> <am/pm>"
	if i+2 >= len(tokens) {
		return "", 0, false
	}
	lead0, c0, trail0 := splitPunct(tokens[i])
	if trail0 != "" {
		return "", 0, false
	}
	hour, okH := parseSingleIntOrDigit(c0)
	if !okH || hour < 1 || hour > 23 {
		return "", 0, false
	}

	// Pattern: "<hour> oh <digit> <am/pm>"
	if i+3 < len(tokens) && strings.EqualFold(tokens[i+1], "oh") {
		_, c2, _ := splitPunct(tokens[i+2])
		_, c3, trail3 := splitPunct(tokens[i+3])
		if minDigit, ok := parseSingleIntOrDigit(c2); ok && minDigit >= 0 && minDigit <= 9 && isAmPm(c3) {
			return fmt.Sprintf("%s%d:0%d %s%s", lead0, hour, minDigit, strings.ToLower(strings.ReplaceAll(c3, ".", "")), trail3), 4, true
		}
	}

	// Pattern: "<hour> <tens/teens> <am/pm>" (e.g. "two thirty pm")
	_, c1, trail1 := splitPunct(tokens[i+1])
	_, c2, trail2 := splitPunct(tokens[i+2])
	if trail1 == "" && isAmPm(c2) {
		if mins, ok := parseSingleIntOrDigit(c1); ok && mins >= 10 && mins <= 59 {
			return fmt.Sprintf("%s%d:%d %s%s", lead0, hour, mins, strings.ToLower(strings.ReplaceAll(c2, ".", "")), trail2), 3, true
		}
	}
	if i+3 < len(tokens) {
		_, c2Num, trail2Num := splitPunct(tokens[i+2])
		_, c3AmPm, trail3AmPm := splitPunct(tokens[i+3])
		if trail1 == "" && trail2Num == "" && isAmPm(c3AmPm) {
			if tVal, okT := itnTens[strings.ToLower(c1)]; okT {
				if oVal, okO := itnOnes[strings.ToLower(c2Num)]; okO && oVal >= 1 && oVal <= 9 {
					return fmt.Sprintf("%s%d:%d %s%s", lead0, hour, tVal+oVal, strings.ToLower(strings.ReplaceAll(c3AmPm, ".", "")), trail3AmPm), 4, true
				}
			}
		}
	}
	return "", 0, false
}

func matchSpokenNumberOrUnitAt(tokens []string, i int) (string, int, bool) {
	lead, firstCore, _ := splitPunct(tokens[i])
	if firstCore == "" {
		return "", 0, false
	}

	val, span, trail, multiWord, hasLargeOrTens := parseNumberSpan(tokens, i)
	if span == 0 {
		return "", 0, false
	}

	// Spoken decimal: "<int> point <digit> [<digit>...]" (e.g., "three point five percent" -> "3.5%")
	if trail == "" && i+span+1 < len(tokens) {
		_, ptCore, ptTrail := splitPunct(tokens[i+span])
		if ptTrail == "" && strings.EqualFold(ptCore, "point") {
			var frac strings.Builder
			fracSpan := 0
			lastFracTrail := ""
			for j := i + span + 1; j < len(tokens); j++ {
				fLead, fCore, fTrail := splitPunct(tokens[j])
				if fLead != "" {
					break
				}
				if d, ok := itnOnes[strings.ToLower(fCore)]; ok && d >= 0 && d <= 9 {
					frac.WriteByte(byte('0' + d))
					fracSpan++
					lastFracTrail = fTrail
					if fTrail != "" {
						break
					}
					continue
				}
				break
			}
			if fracSpan > 0 {
				numStr := fmt.Sprintf("%d.%s", val, frac.String())
				totalSpan := span + 1 + fracSpan
				if i+totalSpan < len(tokens) && lastFracTrail == "" {
					_, nextCore, nextTrail := splitPunct(tokens[i+totalSpan])
					nextLower := strings.ToLower(nextCore)
					if nextLower == "percent" || nextLower == "percentage" {
						return fmt.Sprintf("%s%s%%%s", lead, numStr, nextTrail), totalSpan + 1, true
					}
					if cur, ok := itnCurrencies[nextLower]; ok {
						return fmt.Sprintf("%s%s%s%s", lead, cur, numStr, nextTrail), totalSpan + 1, true
					}
					if unitSym, ok := itnUnits[nextLower]; ok {
						return fmt.Sprintf("%s%s %s%s", lead, numStr, unitSym, nextTrail), totalSpan + 1, true
					}
				}
				return fmt.Sprintf("%s%s%s", lead, numStr, lastFracTrail), totalSpan, true
			}
		}
	}

	// Check following unit or currency word.
	if i+span < len(tokens) {
		_, nextCore, nextTrail := splitPunct(tokens[i+span])
		nextLower := strings.ToLower(nextCore)
		if nextLower == "percent" || nextLower == "percentage" {
			return fmt.Sprintf("%s%d%%%s", lead, val, nextTrail), span + 1, true
		}
		if cur, ok := itnCurrencies[nextLower]; ok {
			return fmt.Sprintf("%s%s%d%s", lead, cur, val, nextTrail), span + 1, true
		}
		if unitSym, ok := itnUnits[nextLower]; ok {
			// Avoid breaking idioms like "one second" / "two seconds" unless clearly quantitative or >= 10?
			// Keep "one second" / "a second" intact unless "milliseconds", "kilometers", "MB", "GB", etc., or val >= 2.
			if (nextLower == "second" || nextLower == "seconds") && val == 1 {
				return "", 0, false
			}
			return fmt.Sprintf("%s%d %s%s", lead, val, unitSym, nextTrail), span + 1, true
		}
	}

	// Convert standalone spoken numbers when multi-word ("twenty five" -> "25", "two hundred" -> "200")
	// OR tens ("twenty".."ninety", e.g., "sixty" -> "60"). Leave bare small prose words ("one", "two", "ten") intact.
	if hasLargeOrTens || multiWord && val >= 20 {
		// Guard against trailing punctuation split mid-phrase; keep last token's trail.
		return fmt.Sprintf("%s%d%s", lead, val, trail), span, true
	}
	return "", 0, false
}

func parseNumberSpan(tokens []string, start int) (val int64, span int, lastTrail string, multiWord bool, hasLargeOrTens bool) {
	var total int64
	var current int64
	count := 0

	for i := start; i < len(tokens); i++ {
		lead, core, trail := splitPunct(tokens[i])
		if i > start && lead != "" {
			break
		}
		lower := strings.ToLower(core)
		if lower == "and" && count > 0 && current > 0 {
			// Allow "one hundred and fifty" if another number token follows.
			if i+1 < len(tokens) {
				_, nextCore, _ := splitPunct(tokens[i+1])
				if isNumberWord(strings.ToLower(nextCore)) {
					count++
					continue
				}
			}
			break
		}

		// Accept plain digit prefix ("60 million").
		if d, err := strconv.ParseInt(lower, 10, 64); err == nil && i == start {
			current = d
			count++
			lastTrail = trail
			if trail != "" {
				break
			}
			continue
		}

		if onesVal, ok := itnOnes[lower]; ok && lower != "oh" {
			if current%100 == 0 || (current%10 == 0 && onesVal < 10 && current >= 20 && current%100 < 100) {
				current += onesVal
				count++
				lastTrail = trail
				if trail != "" {
					break
				}
				continue
			}
			break
		}
		if hyVal, ok := parseHyphenatedCompound(lower); ok {
			if current%100 == 0 {
				current += hyVal
				hasLargeOrTens = true
				count++
				lastTrail = trail
				if trail != "" {
					break
				}
				continue
			}
			break
		}
		if tensVal, ok := itnTens[lower]; ok {
			if current%100 == 0 {
				current += tensVal
				hasLargeOrTens = true
				count++
				lastTrail = trail
				if trail != "" {
					break
				}
				continue
			}
			break
		}
		if lower == "hundred" {
			if current == 0 {
				current = 1
			}
			current *= 100
			hasLargeOrTens = true
			count++
			lastTrail = trail
			if trail != "" {
				break
			}
			continue
		}
		if scaleVal, ok := itnScales[lower]; ok {
			if current == 0 {
				current = 1
			}
			total += current * scaleVal
			current = 0
			hasLargeOrTens = true
			count++
			lastTrail = trail
			if trail != "" {
				break
			}
			continue
		}
		break
	}

	if count == 0 {
		return 0, 0, "", false, false
	}
	return total + current, count, lastTrail, count > 1, hasLargeOrTens
}

func isNumberWord(lower string) bool {
	if _, ok := itnOnes[lower]; ok {
		return true
	}
	if _, ok := itnTens[lower]; ok {
		return true
	}
	if _, ok := parseHyphenatedCompound(lower); ok {
		return true
	}
	if _, ok := itnScales[lower]; ok {
		return true
	}
	return lower == "hundred"
}

func parseHyphenatedCompound(lower string) (int64, bool) {
	left, right, ok := strings.Cut(lower, "-")
	if !ok {
		return 0, false
	}
	tensVal, okT := itnTens[left]
	onesVal, okO := itnOnes[right]
	if !okT || !okO || onesVal < 1 || onesVal > 9 {
		return 0, false
	}
	return tensVal + onesVal, true
}

func parseSingleIntOrDigit(s string) (int64, bool) {
	lower := strings.ToLower(s)
	if v, err := strconv.ParseInt(lower, 10, 64); err == nil {
		return v, true
	}
	if v, ok := itnOnes[lower]; ok {
		return v, true
	}
	if v, ok := itnTens[lower]; ok {
		return v, true
	}
	return 0, false
}

func isAmPm(s string) bool {
	clean := strings.ToLower(strings.ReplaceAll(s, ".", ""))
	return clean == "am" || clean == "pm"
}

func isASCIIIdentifier(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !(unicode.IsLetter(r) && r <= unicode.MaxASCII) && !unicode.IsDigit(r) && r != '_' && r != '-' {
			return false
		}
	}
	return true
}

func isEmailPart(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !(unicode.IsLetter(r) && r <= unicode.MaxASCII) && !unicode.IsDigit(r) && r != '.' && r != '_' && r != '-' && r != '+' {
			return false
		}
	}
	return true
}
