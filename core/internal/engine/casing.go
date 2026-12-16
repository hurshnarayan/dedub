package engine

import (
	"slices"
	"strings"
	"unicode"
)

var casingAbbreviations = map[string]struct{}{
	"al": {}, "am": {}, "approx": {}, "apr": {}, "apt": {}, "assn": {}, "aug": {}, "ave": {},
	"bldg": {}, "blvd": {}, "bros": {}, "ca": {}, "capt": {}, "cf": {}, "ch": {}, "cm": {},
	"co": {}, "col": {}, "corp": {}, "ct": {}, "dec": {}, "dept": {}, "dr": {}, "ed": {},
	"eds": {}, "eg": {}, "e.g": {}, "est": {}, "et": {}, "etc": {}, "ext": {}, "feb": {},
	"fig": {}, "figs": {}, "fl": {}, "fri": {}, "ft": {}, "gen": {}, "gov": {}, "hon": {},
	"hr": {}, "hrs": {}, "ibid": {}, "ie": {}, "i.e": {}, "inc": {}, "jan": {}, "jr": {},
	"jul": {}, "jun": {}, "kg": {}, "km": {}, "lb": {}, "lbs": {}, "llc": {}, "ln": {},
	"lt": {}, "ltd": {}, "mar": {}, "max": {}, "mg": {}, "mi": {}, "min": {}, "mm": {},
	"mon": {}, "mr": {}, "mrs": {}, "ms": {}, "mt": {}, "mx": {}, "no": {}, "nos": {},
	"nov": {}, "oct": {}, "oz": {}, "plc": {}, "pm": {}, "pp": {}, "prof": {}, "pt": {},
	"rd": {}, "rep": {}, "rev": {}, "sat": {}, "sc": {}, "sec": {}, "sen": {}, "sep": {},
	"sept": {}, "seq": {}, "sgt": {}, "sq": {}, "sr": {}, "st": {}, "ste": {}, "sun": {},
	"thu": {}, "thur": {}, "thurs": {}, "tue": {}, "tues": {}, "v": {}, "viz": {}, "vol": {},
	"vols": {}, "vs": {}, "wed": {},
}

var cliOnlyCommands = map[string]struct{}{
	"bunx": {}, "chmod": {}, "chown": {}, "journalctl": {}, "kubectl": {}, "mkdir": {},
	"npm": {}, "npx": {}, "pnpm": {}, "podman": {}, "pytest": {}, "rustc": {},
	"rustup": {}, "sudo": {}, "systemctl": {},
}

var cliSubcommands = map[string]struct{}{
	"branch": {}, "build": {}, "check": {}, "checkout": {}, "clippy": {}, "clone": {},
	"commit": {}, "diff": {}, "fetch": {}, "fmt": {}, "install": {}, "log": {}, "merge": {},
	"nextest": {}, "pull": {}, "push": {}, "rebase": {}, "run": {}, "stash": {}, "status": {},
	"test": {},
}

var nonPronounIPredecessors = map[string]struct{}{
	"appendix": {}, "chapter": {}, "char": {}, "const": {}, "f32": {}, "f64": {},
	"flag": {}, "for": {}, "i16": {}, "i32": {}, "i64": {}, "i8": {}, "idx": {},
	"index": {}, "int": {}, "isize": {}, "item": {}, "let": {}, "letter": {},
	"mut": {}, "option": {}, "param": {}, "parameter": {}, "part": {}, "section": {},
	"size_t": {}, "u16": {}, "u32": {}, "u64": {}, "u8": {}, "uint": {}, "usize": {},
	"var": {}, "variable": {}, "vol.": {}, "volume": {},
}

var pureContinuationWords = map[string]struct{}{
	"about": {}, "above": {}, "across": {}, "against": {}, "along": {}, "although": {},
	"among": {}, "and": {}, "around": {}, "at": {}, "because": {}, "before": {},
	"behind": {}, "below": {}, "beneath": {}, "beside": {}, "besides": {}, "between": {},
	"beyond": {}, "but": {}, "by": {}, "despite": {}, "during": {}, "except": {},
	"for": {}, "from": {}, "her": {}, "him": {}, "in": {}, "inside": {}, "into": {}, "just": {}, "me": {}, "my": {}, "near": {},
	"nor": {}, "of": {}, "off": {}, "on": {}, "onto": {}, "or": {}, "otherwise": {}, "our": {}, "outside": {},
	"over": {}, "per": {}, "since": {}, "the": {}, "their": {}, "them": {}, "though": {}, "through": {}, "throughout": {},
	"to": {}, "toward": {}, "towards": {}, "under": {}, "underneath": {}, "unless": {},
	"unlike": {}, "until": {}, "unto": {}, "upon": {}, "us": {}, "via": {}, "whereas": {},
	"while": {}, "with": {}, "without": {}, "yet": {}, "you": {}, "your": {},
}

var joinSubordinateClauseWords = map[string]struct{}{
	"because": {}, "since": {}, "unless": {}, "until": {}, "whereas": {}, "while": {},
}

// ApplyEnglishCasing repairs common ASR casing artifacts on English dictations:
//  1. lowercase prose words directly after sentence-ending . ? ! (respecting
//     abbreviations and CLI command invocations);
//  2. lowercase standalone pronoun "i" and contractions ("i'm", "i'll", "i've", "i'd")
//     outside code loops/sections/paths/flags;
//  3. stray mid-sentence capitals on continuation conjunctions/prepositions after
//     unpunctuated lowercase words;
//  4. split subordinate pause clauses ("keep the layout. Until we confirm" -> "keep the layout until we confirm").
func ApplyEnglishCasing(text, language string, vocabWords []string) string {
	normLang := NormalizeLanguageCode(language)
	if normLang != "" && normLang != "en" && normLang != "hinglish" {
		return text
	}
	if strings.TrimSpace(text) == "" {
		return text
	}

	vocabSet := make(map[string]struct{}, len(vocabWords))
	for _, w := range vocabWords {
		vocabSet[strings.ToLower(strings.TrimSpace(w))] = struct{}{}
	}

	lines := strings.Split(text, "\n")
	for li, line := range lines {
		lines[li] = repairEnglishCasingLine(line, vocabSet)
	}
	return strings.Join(lines, "\n")
}

func repairEnglishCasingLine(line string, vocabSet map[string]struct{}) string {
	tokens := strings.Fields(line)
	if len(tokens) == 0 {
		return line
	}

	// Pass 1: join trailing subordinate clause falsely split by a pause period.
	joined := make([]string, 0, len(tokens))
	for i := 0; i < len(tokens); i++ {
		tok := tokens[i]
		if i+1 < len(tokens) && strings.HasSuffix(tok, ".") && !isAbbreviationToken(tok) && !IsSurfaceLocked(tok) {
			nextTok := tokens[i+1]
			_, core, _ := splitPunct(nextTok)
			if len(core) > 0 && unicode.IsUpper([]rune(core)[0]) {
				if _, ok := joinSubordinateClauseWords[strings.ToLower(core)]; ok && !inVocabSet(core, vocabSet) {
					tok = strings.TrimSuffix(tok, ".")
					tokens[i+1] = lowercaseFirstAlpha(nextTok)
				}
			}
		}
		joined = append(joined, tok)
	}
	tokens = joined

	// Pass 2: fix sentence starts, pronoun "I", and stray mid-sentence continuation capitals.
	atSentenceStart := true
	prevLowerUnpunctuated := false
	for i := 0; i < len(tokens); i++ {
		tok := tokens[i]
		lead, core, trail := splitPunct(tok)
		if core == "" {
			continue
		}
		lowerCore := strings.ToLower(core)
		locked := IsSurfaceLocked(tok) || inVocabSet(core, vocabSet)

		// Fix standalone "i" / "i'm" / "i'll" / "i've" / "i'd" outside code predecessors.
		if !locked && isLowercasePronounI(core) {
			prevLower := ""
			if i > 0 {
				_, pCore, pTrail := splitPunct(tokens[i-1])
				prevLower = strings.ToLower(pCore + pTrail)
			}
			_, isNonPronoun := nonPronounIPredecessors[prevLower]
			if !isNonPronoun && !strings.HasPrefix(tok, "-") {
				core = capitalizeFirstRune(core)
				tok = lead + core + trail
			}
		} else if !locked && atSentenceStart {
			if startsLowercaseRune(core) && !isCLICall(lowerCore, tokens, i) {
				core = capitalizeFirstRune(core)
				tok = lead + core + trail
			}
		} else if !locked && prevLowerUnpunctuated && i > 0 {
			if isSingleCapitalTitleCase(core) {
				if _, isCont := pureContinuationWords[lowerCore]; isCont {
					core = lowercaseFirstAlpha(core)
					tok = lead + core + trail
				}
			}
		}

		tokens[i] = tok

		endsTerm := endsTerminalPunct(trail) && !isAbbreviationToken(tok)
		atSentenceStart = endsTerm
		prevLowerUnpunctuated = !endsTerm &&
			!strings.ContainsAny(trail, ",;:") &&
			startsLowercaseRune(core) &&
			len(core) > 1
	}

	return strings.Join(tokens, " ")
}

func inVocabSet(word string, vocabSet map[string]struct{}) bool {
	if len(vocabSet) == 0 {
		return false
	}
	_, ok := vocabSet[strings.ToLower(word)]
	return ok
}

func isLowercasePronounI(core string) bool {
	switch core {
	case "i", "i'm", "i’m", "i'll", "i’ll", "i've", "i’ve", "i'd", "i’d":
		return true
	default:
		return false
	}
}

func isCLICall(lowerCore string, tokens []string, idx int) bool {
	if _, ok := cliOnlyCommands[lowerCore]; ok {
		return true
	}
	if (lowerCore == "git" || lowerCore == "cargo") && idx+1 < len(tokens) {
		_, nextCore, _ := splitPunct(tokens[idx+1])
		_, isSub := cliSubcommands[strings.ToLower(nextCore)]
		return isSub
	}
	return false
}

func isAbbreviationToken(tok string) bool {
	trimmed := strings.TrimRight(tok, `"'”’)]}`)
	trimmed = strings.TrimLeft(trimmed, `"'“‘([{`)
	if !strings.HasSuffix(trimmed, ".") {
		return false
	}
	stem := strings.ToLower(strings.TrimSuffix(trimmed, "."))
	_, ok := casingAbbreviations[stem]
	return ok
}

func endsTerminalPunct(trail string) bool {
	trimmed := strings.TrimRight(trail, `"'”’)]}»`)
	return strings.HasSuffix(trimmed, ".") || strings.HasSuffix(trimmed, "?") || strings.HasSuffix(trimmed, "!")
}

func startsLowercaseRune(s string) bool {
	for _, r := range s {
		return unicode.IsLower(r)
	}
	return false
}

func isSingleCapitalTitleCase(core string) bool {
	runes := []rune(core)
	if len(runes) < 2 || !unicode.IsUpper(runes[0]) {
		return false
	}
	return slices.IndexFunc(runes[1:], unicode.IsUpper) == -1
}

func capitalizeFirstRune(s string) string {
	runes := []rune(s)
	for i, r := range runes {
		if unicode.IsLetter(r) {
			runes[i] = unicode.ToUpper(r)
			break
		}
	}
	return string(runes)
}

func lowercaseFirstAlpha(s string) string {
	runes := []rune(s)
	for i, r := range runes {
		if unicode.IsLetter(r) {
			runes[i] = unicode.ToLower(r)
			break
		}
	}
	return string(runes)
}
