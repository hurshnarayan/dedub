package engine

import (
	"strings"
	"unicode"
)

// NormalizeHindi applies general Hindi Devanagari normalization and dictation cleanup:
//   - rejoins detached Qwen3 BPE vowel suffixes ("सोच उंगा" -> "सोचूँगा")
//   - restores standard anusvara / chandrabindu morphology ("बाते" -> "बातें",
//     "याते"/"यादे" -> "यादें", "हूं" -> "हूँ", plural "-ते है" -> "-ते हैं",
//     plural feminine "... गई" after plural -ें nouns -> "गईं")
//   - normalizes Devanagari punctuation spacing and sentence-final "." -> "।"
func NormalizeHindi(text string) string {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return text
	}
	lines := strings.Split(trimmed, "\n")
	for i, line := range lines {
		lines[i] = normalizeHindiLine(line)
	}
	return strings.Join(lines, "\n")
}

func isDevanagari(r rune) bool {
	return r >= 0x0900 && r <= 0x097F
}

func containsDevanagariWord(tok string) bool {
	for _, r := range tok {
		if isDevanagari(r) {
			return true
		}
	}
	return false
}

// Unambiguous Hindi feminine plural nouns in -ें whose bare -े form is not a valid word.
var hindiFemPluralAnusvara = map[string]string{
	"बाते":     "बातें",
	"यादे":     "यादें",
	"याते":     "यादें",
	"राते":     "रातें",
	"आंखे":     "आँखें",
	"आँखे":     "आँखें",
	"सांसे":     "साँसें",
	"साँसे":     "साँसें",
	"चीजे":     "चीज़ें",
	"चीज़े":     "चीज़ें",
	"किताबे":    "किताबें",
	"खबरे":     "खबरें",
	"लहरे":     "लहरें",
	"तस्वीरे":   "तस्वीरें",
	"दीवारे":    "दीवारें",
	"सड़के":     "सड़कें",
	"दुकाने":    "दुकानें",
	"आदते":     "आदतें",
	"मुलाकाते":  "मुलाकातें",
	"गलतिया":    "गलतियाँ",
	"खुशिया":    "खुशियाँ",
	"कहानिया":   "कहानियाँ",
	"छुट्टिया":  "छुट्टियाँ",
	"बधाइया":    "बधाइयाँ",
}

// Standard chandrabindu spellings often flattened to anusvara or omitted by ASR.
var hindiChandrabinduForms = map[string]string{
	"हूं":   "हूँ",
	"हुं":   "हूँ",
	"जाउं":  "जाऊँ",
	"जाऊं":  "जाऊँ",
	"आऊं":   "आऊँ",
	"पाऊं":  "पाऊँ",
	"गाऊं":  "गाऊँ",
	"लाऊं":  "लाऊँ",
	"खाऊं":  "खाऊँ",
	"करूं":  "करूँ",
	"कहूं":  "कहूँ",
	"रहूं":  "रहूँ",
	"दूं":   "दूँ",
	"लूं":   "लूँ",
	"यूं":   "यूँ",
	"नही":   "नहीं",
	"जहां":  "जहाँ",
	"यहां":  "यहाँ",
	"वहां":  "वहाँ",
	"कहां":  "कहाँ",
	"तहां":  "तहाँ",
	"चांद":  "चाँद",
	"आंख":   "आँख",
	"पांव":  "पाँव",
	"गांव":  "गाँव",
	"सांस":  "साँस",
	"मां":   "माँ",
	"मुंह":  "मुँह",
	"बांध":  "बाँध",
	"आएंगे":  "आएँगे",
	"जाएंगे":  "जाएँगे",
	"पाएंगे":  "पाएँगे",
	"लाएंगे":  "लाएँगे",
	"खाएंगे":  "खाएँगे",
	"बताएंगे": "बताएँगे",
	"बनाएंगे": "बनाएँगे",
	"दिखाएंगे": "दिखाएँगे",
	"आएंगी":  "आएँगी",
	"जाएंगी":  "जाएँगी",
	"पाएंगी":  "पाएँगी",
	"आएं":   "आएँ",
	"जाएं":  "जाएँ",
	"पाएं":  "पाएँ",
	"लाएं":  "लाएँ",
}

var hindiPostpositions = map[string]struct{}{
	"में": {}, "से": {}, "को": {}, "के": {}, "की": {}, "का": {}, "पर": {}, "तक": {}, "ने": {},
}

var hindiObliquePluralBeforePostposition = map[string]string{
	"किताबो": "किताबों",
	"बातो":   "बातों",
	"यादो":   "यादों",
	"रातो":   "रातों",
	"आंखो":  "आँखों",
	"आँखो":  "आँखों",
	"दोस्तो": "दोस्तों",
	"बच्चो":  "बच्चों",
	"घरो":    "घरों",
	"शहरो":   "शहरों",
	"गांवो":  "गाँवों",
	"गाँवो":  "गाँवों",
	"दिनो":   "दिनों",
	"सालो":   "सालों",
	"महीनो":  "महीनों",
	"हाथो":   "हाथों",
	"पैरो":   "पैरों",
	"तरीको":  "तरीकों",
	"चीजो":   "चीज़ों",
	"चीज़ो":  "चीज़ों",
	"जगहो":   "जगहों",
}

func normalizeHindiWordNasal(core string) string {
	if repl, ok := hindiFemPluralAnusvara[core]; ok {
		return repl
	}
	if repl, ok := hindiChandrabinduForms[core]; ok {
		return repl
	}
	// First-person / standard long-u words ending in -ऊं / -ूं always take chandrabindu.
	if strings.HasSuffix(core, "ऊं") {
		return strings.TrimSuffix(core, "ऊं") + "ऊँ"
	}
	if strings.HasSuffix(core, "ूं") {
		return strings.TrimSuffix(core, "ूं") + "ूँ"
	}
	// "ढूंढ-" verb stem always takes chandrabindu ("ढूँढता", "ढूँढना", "ढूँढते").
	if strings.HasPrefix(core, "ढूंढ") {
		return "ढूँढ" + strings.TrimPrefix(core, "ढूंढ")
	}
	return core
}

// Common Hindi masculine-plural / honorific imperfective verbs ending in -ते
// which require plural auxiliary "हैं" rather than singular "है" (excluding nouns
// like "रास्ते", "खाते", "नेते" or postpositional "के चलते").
var hindiPluralTeVerbs = map[string]struct{}{
	"करते": {}, "होते": {}, "मिलते": {}, "चलते": {}, "पीते": {}, "कहते": {},
	"आते": {}, "जाते": {}, "रहते": {}, "सोचते": {}, "लेते": {}, "देते": {},
	"देखते": {}, "लिखते": {}, "पढ़ते": {}, "सुनते": {}, "बोलते": {}, "चाहते": {},
	"सकते": {}, "बनते": {}, "समझते": {}, "जानते": {}, "मानते": {}, "लगते": {},
	"रखते": {}, "बताते": {}, "खेलते": {}, "पहनते": {}, "उठते": {}, "बैठते": {},
	"सोते": {}, "भागते": {}, "पूछते": {}, "समझाते": {}, "मनाते": {}, "गाते": {},
}

// Detached BPE future/subjunctive suffixes emitted as standalone tokens after a verb stem.
var detachedVowelSuffixes = map[string]struct {
	matra string
	indep string
}{
	"उंगा":  {"ूँगा", "ऊँगा"},
	"ऊंगा":  {"ूँगा", "ऊँगा"},
	"ऊँगा":  {"ूँगा", "ऊँगा"},
	"उंगी":  {"ूँगी", "ऊँगी"},
	"ऊंगी":  {"ूँगी", "ऊँगी"},
	"ऊँगी":  {"ूँगी", "ऊँगी"},
	"एंगे":  {"ेंगे", "एँगे"},
	"एँगे":  {"ेंगे", "एँगे"},
	"एंगी":  {"ेंगी", "एँगी"},
	"एँगी":  {"ेंगी", "एँगी"},
	"एगा":   {"ेगा", "एगा"},
	"एगी":   {"ेगी", "एगी"},
	"ओगे":   {"ोगे", "ओगे"},
	"ओगी":   {"ोगी", "ओगी"},
}

func joinDetachedSuffix(prevCore, suffixCore string) (string, bool) {
	spec, ok := detachedVowelSuffixes[suffixCore]
	if !ok || prevCore == "" {
		return "", false
	}
	runes := []rune(prevCore)
	last := runes[len(runes)-1]
	// Consonant (क..ह, ड़..य़) with inherent schwa takes matra; independent/matra vowels keep independent form.
	if (last >= 0x0915 && last <= 0x0939) || (last >= 0x0958 && last <= 0x095F) {
		return prevCore + spec.matra, true
	}
	if last == 0x094D { // virama/halant
		return string(runes[:len(runes)-1]) + spec.matra, true
	}
	if (last >= 0x0904 && last <= 0x0914) || (last >= 0x093E && last <= 0x094C) {
		return prevCore + spec.indep, true
	}
	return "", false
}

func isDevanagariFemPluralNoun(core string) bool {
	return strings.HasSuffix(core, "ें") || strings.HasSuffix(core, "एँ") || strings.HasSuffix(core, "याँ")
}

func normalizeHindiLine(line string) string {
	tokens := strings.Fields(line)
	if len(tokens) == 0 {
		return ""
	}

	// Pass 1: Rejoin detached BPE Devanagari vowel suffixes.
	joined := make([]string, 0, len(tokens))
	for _, tok := range tokens {
		lead, core, trail := splitPunct(tok)
		if lead == "" && len(joined) > 0 {
			pLead, pCore, pTrail := splitPunct(joined[len(joined)-1])
			if pTrail == "" {
				if merged, ok := joinDetachedSuffix(pCore, core); ok {
					joined[len(joined)-1] = pLead + merged + trail
					continue
				}
			}
		}
		joined = append(joined, tok)
	}

	// Pass 2: Lexical anusvara/chandrabindu restoration and clause agreement.
	pluralFemInClause := false
	for i := 0; i < len(joined); i++ {
		lead, core, trail := splitPunct(joined[i])
		if core == "" {
			continue
		}
		core = normalizeHindiWordNasal(core)
		// Oblique plural nouns before a Hindi postposition take anusvara (-ओं / -ाओं).
		if trail == "" && i+1 < len(joined) {
			_, nextCore, _ := splitPunct(joined[i+1])
			if _, isPost := hindiPostpositions[nextCore]; isPost {
				if repl, ok := hindiObliquePluralBeforePostposition[core]; ok {
					core = repl
				} else if strings.HasSuffix(core, "ाओ") && nextCore != "पर" && len([]rune(core)) >= 5 {
					core += "ं"
				}
			}
		}

		if isDevanagariFemPluralNoun(core) {
			pluralFemInClause = true
		}

		// Plural auxiliary agreement: "<verb-ते> है" -> "<verb-ते> हैं" (except "के चलते").
		if core == "है" && i > 0 {
			_, prevCore, prevTrail := splitPunct(joined[i-1])
			if prevTrail == "" {
				if _, isVerb := hindiPluralTeVerbs[prevCore]; isVerb {
					prev2Core := ""
					if i >= 2 {
						_, prev2Core, _ = splitPunct(joined[i-2])
					}
					if !(prevCore == "चलते" && prev2Core == "के") {
						core = "हैं"
					}
				} else if pluralFemInClause && strings.HasSuffix(prevCore, "ती") {
					core = "हैं"
				}
			}
		}

		// Plural feminine past participle / auxiliary: "<plural noun> ... गई/रही/हुई/थी" -> nasality.
		if pluralFemInClause {
			switch core {
			case "गई":
				core = "गईं"
			case "रही":
				core = "रहीं"
			case "हुई":
				core = "हुईं"
			case "थी":
				core = "थीं"
			}
		}

		// Sentence-final ASCII "." directly after a Devanagari word -> Devanagari "।".
		if trail == "." && containsDevanagariWord(core) {
			trail = "।"
		}
		joined[i] = lead + core + trail

		if strings.ContainsAny(trail, "।,.?!;") {
			pluralFemInClause = false
		}
	}

	// Pass 3: Re-glue stray standalone punctuation tokens left by tokenizer ("हम , आप" -> "हम, आप").
	out := make([]string, 0, len(joined))
	for _, tok := range joined {
		if len(out) > 0 && isPunctOnlyToken(tok) {
			if tok == "." && containsDevanagariWord(out[len(out)-1]) {
				tok = "।"
			}
			out[len(out)-1] += tok
			continue
		}
		out = append(out, tok)
	}
	return strings.Join(out, " ")
}

func isPunctOnlyToken(tok string) bool {
	if tok == "" {
		return false
	}
	for _, r := range tok {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r) {
			return false
		}
		if !strings.ContainsRune("।,.?!;:", r) {
			return false
		}
	}
	return true
}
