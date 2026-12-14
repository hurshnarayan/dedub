package engine

import (
	"strings"
	"unicode"
)

var (
	// Common Hindi / Hinglish words whose Devanagari spellings get fixed schwa-aware Romanization.
	hinglishLexicon = map[string]string{
		"मैं": "main", "में": "mein", "मे": "mein", "मेरा": "mera", "मेरी": "meri", "मेरे": "mere",
		"तुम": "tum", "तुम्हें": "tumhein", "तुम्हारा": "tumhara", "आप": "aap", "हम": "hum", "हैं": "hain", "है": "hai", "हो": "ho", "हूँ": "hoon", "हूं": "hoon",
		"क्या": "kya", "क्यों": "kyon", "कैसे": "kaise", "कैसा": "kaisa", "कैसी": "kaisi", "कब": "kab", "कहाँ": "kahan", "कहां": "kahan", "कौन": "kaun", "किस": "kis",
		"नहीं": "nahin", "नही": "nahin", "ना": "na", "मत": "mat", "हाँ": "haan", "हां": "haan", "जी": "ji",
		"और": "aur", "या": "ya", "पर": "par", "लेकिन": "lekin", "मगर": "magar", "तो": "toh", "भी": "bhi", "ही": "hi", "से": "se", "को": "ko", "का": "ka", "की": "ki", "के": "ke", "ने": "ne",
		"यह": "yeh", "ये": "ye", "वह": "woh", "वो": "woh", "इस": "is", "उस": "us", "अभी": "abhi", "आज": "aaj", "कल": "kal", "परसों": "parso", "सुबह": "subah", "शाम": "shaam", "रात": "raat",
		"खाना": "khana", "खाने": "khane", "बजे": "baje", "करना": "karna", "करो": "karo", "रहा": "raha", "रही": "rahi", "रहे": "rahe", "था": "tha", "थी": "thi", "थे": "the", "गया": "gaya", "गई": "gayi", "गए": "gaye",
		"मुझे": "mujhe", "तुझे": "tujhe", "उसे": "use", "हमें": "humein", "कोई": "koi", "कुछ": "kuch", "सब": "sab", "बहुत": "bahut", "अच्छा": "accha", "ठीक": "theek",
		"भाई": "bhai", "यार": "yaar", "दोस्त": "dost", "बात": "baat", "काम": "kaam", "वक्त": "waqt", "समय": "samay", "नाम": "naam",
		"कृपया": "kripya", "धन्यवाद": "dhanyawad", "नमस्ते": "namaste",
		// High-frequency English loanwords written phonetically in Devanagari by Whisper.
		"डिनर": "dinner", "दिनर": "dinner", "लंच": "lunch", "ब्रेकफास्ट": "breakfast",
		"मीटिंग": "meeting", "कॉल": "call", "मैसेज": "message", "टेक्स्ट": "text", "मेल": "mail", "ईमेल": "email",
		"व्हाट्सएप": "WhatsApp", "व्हाट्सऐप": "WhatsApp", "यूट्यूब": "YouTube", "गूगल": "Google",
		"कोड": "code", "टेस्ट": "test", "बिल्ड": "build", "फिक्स": "fix", "पुश": "push", "कमिट": "commit", "बग": "bug",
		"लैपटॉप": "laptop", "फोन": "phone", "मोबाइल": "mobile", "स्क्रीन": "screen", "ऑफिस": "office", "मार्केट": "market", "बाज़ार": "bazaar", "बाजार": "bazaar",
		"कार": "car", "बाइक": "bike", "वीडियो": "video", "ऑडियो": "audio", "माइक": "mic",
		"सॉरी": "sorry", "प्लीज़": "please", "प्लीज": "please", "थैंक्स": "thanks", "थैंक्यू": "thank you", "हैलो": "hello", "हेलो": "hello", "ओके": "okay",
		"वेट": "wait", "चेक": "check", "सर्च": "search", "ब्राउज़र": "browser", "टैब": "tab", "टाइम": "time",
	}

	devaConsonants = map[rune]string{
		'क': "k", 'ख': "kh", 'ग': "g", 'घ': "gh", 'ङ': "n",
		'च': "ch", 'छ': "chh", 'ज': "j", 'झ': "jh", 'ञ': "n",
		'ट': "t", 'ठ': "th", 'ड': "d", 'ढ': "dh", 'ण': "n",
		'त': "t", 'थ': "th", 'द': "d", 'ध': "dh", 'न': "n",
		'प': "p", 'फ': "ph", 'ब': "b", 'भ': "bh", 'म': "m",
		'य': "y", 'र': "r", 'ल': "l", 'व': "v", 'श': "sh",
		'ष': "sh", 'स': "s", 'ह': "h",
		'\u0958': "q", '\u0959': "kh", '\u095A': "gh", '\u095B': "z", '\u095C': "r", '\u095D': "rh", '\u095E': "f",
	}

	devaIndepVowels = map[rune]string{
		'अ': "a", 'आ': "aa", 'इ': "i", 'ई': "ee", 'उ': "u", 'ऊ': "oo",
		'ऋ': "ri", 'ए': "e", 'ऐ': "ai", 'ओ': "o", 'औ': "au",
		'ऑ': "o", 'ऍ': "e", 'ऎ': "e", 'ऒ': "o",
	}

	devaMatras = map[rune]string{
		'ा': "a", 'ि': "i", 'ी': "ee", 'ु': "u", 'ू': "oo",
		'ृ': "ri", 'े': "e", 'ै': "ai", 'ो': "o", 'ौ': "au",
	}

	devaDigits = map[rune]rune{
		'०': '0', '१': '1', '२': '2', '३': '3', '४': '4',
		'५': '5', '६': '6', '७': '7', '८': '8', '९': '9',
	}
)

func containsDevanagari(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Devanagari, r) {
			return true
		}
	}
	return false
}

// TransliterateDevanagariToHinglish turns Devanagari words cleanly into natural
// Romanized Hinglish while preserving punctuation, numbers, and any existing
// English/Latin words verbatim.
func TransliterateDevanagariToHinglish(text string) string {
	if !containsDevanagari(text) {
		return text
	}
	tokens := strings.Fields(text)
	for i, tok := range tokens {
		lead, core, trail := splitPunct(tok)
		if core == "" {
			continue
		}
		// Convert Devanagari sentence danda ('।') in trailing punct cleanly into period.
		trail = strings.ReplaceAll(trail, "।", ".")
		if !containsDevanagari(core) {
			tokens[i] = lead + core + trail
			continue
		}
		roman := romanizeDevaWord(core)
		if i == 0 && len(roman) > 0 {
			roman = capitalizeFirstRune(roman)
		}
		tokens[i] = lead + roman + trail
	}
	out := strings.Join(tokens, " ")
	return strings.ReplaceAll(out, "।", ".")
}

func romanizeDevaWord(word string) string {
	if mapped, ok := hinglishLexicon[word]; ok {
		return mapped
	}
	runes := []rune(word)
	var b strings.Builder

	for i := 0; i < len(runes); i++ {
		r := runes[i]
		if d, ok := devaDigits[r]; ok {
			b.WriteRune(d)
			continue
		}
		// Handle nukta combos: base consonant + U+093C.
		if i+1 < len(runes) && runes[i+1] == '़' {
			base := r
			i++
			switch base {
			case 'क':
				b.WriteString("q")
			case 'ख':
				b.WriteString("kh")
			case 'ग':
				b.WriteString("gh")
			case 'ज':
				b.WriteString("z")
			case 'फ':
				b.WriteString("f")
			case 'ड', 'ढ':
				b.WriteString("r")
			default:
				if c, ok := devaConsonants[base]; ok {
					b.WriteString(c)
				}
			}
			// Check vowel/halant right after nukta.
			if i+1 < len(runes) {
				next := runes[i+1]
				if next == '्' {
					i++
				} else if m, ok := devaMatras[next]; ok {
					b.WriteString(m)
					i++
				} else if next != 'ं' && next != 'ँ' && i < len(runes)-1 {
					b.WriteByte('a')
				}
			}
			continue
		}

		if v, ok := devaIndepVowels[r]; ok {
			b.WriteString(v)
			continue
		}

		if c, ok := devaConsonants[r]; ok {
			b.WriteString(c)
			if i+1 < len(runes) {
				next := runes[i+1]
				if next == '्' {
					i++
					continue
				}
				if m, ok := devaMatras[next]; ok {
					b.WriteString(m)
					i++
					continue
				}
				if next == 'ं' || next == 'ँ' {
					b.WriteString("an")
					i++
					continue
				}
				if next == 'ः' {
					b.WriteByte('h')
					i++
					continue
				}
				// Apply Hindi schwa deletion on final consonant; keep 'a' internally.
				if _, nextIsDeva := devaConsonants[next]; nextIsDeva && i+1 < len(runes)-1 {
					b.WriteByte('a')
				} else if !isDevanagariLetter(next) && i < len(runes)-1 {
					b.WriteByte('a')
				} else if _, nextIsIndep := devaIndepVowels[next]; nextIsIndep {
					b.WriteByte('a')
				} else if i+1 == len(runes)-1 && len(runes) == 2 && r != 'ह' {
					// Keep schwa for short two-consonant words? e.g. "कर" -> "kar", "जब" -> "jab" already drops final schwa if first had 'a'!
				}
				// Notice for 2-consonant words like "कल" ('क'+'ल'), i=0 has next='ल' and i+1 == len-1: give first consonant 'a'!
				if i == 0 && i+1 == len(runes)-1 {
					if _, nextIsCons := devaConsonants[next]; nextIsCons {
						b.WriteByte('a')
					}
				}
			}
			continue
		}

		if r == 'ं' || r == 'ँ' {
			b.WriteByte('n')
			continue
		}
		if r == 'ॅ' || r == 'ॉ' {
			if r == 'ॉ' {
				b.WriteByte('o')
			} else {
				b.WriteByte('e')
			}
			continue
		}
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func isDevanagariLetter(r rune) bool {
	return r >= 0x0904 && r <= 0x0939
}
