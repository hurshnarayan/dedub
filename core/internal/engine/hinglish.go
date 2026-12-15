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
		"क्या": "kya", "क्यों": "kyon", "क्योंकि": "kyunki", "कैसे": "kaise", "कैसा": "kaisa", "कैसी": "kaisi", "कब": "kab", "कहाँ": "kahan", "कहां": "kahan", "कौन": "kaun", "किस": "kis",
		"नहीं": "nahi", "नही": "nahi", "ना": "na", "मत": "mat", "हाँ": "haan", "हां": "haan", "जी": "ji",
		"और": "aur", "या": "ya", "पर": "par", "लेकिन": "lekin", "मगर": "magar", "तो": "toh", "भी": "bhi", "ही": "hi", "से": "se", "को": "ko", "का": "ka", "की": "ki", "के": "ke", "ने": "ne",
		"यह": "yeh", "ये": "ye", "वह": "woh", "वो": "woh", "इस": "is", "उस": "us", "अभी": "abhi", "आज": "aaj", "कल": "kal", "परसों": "parso", "सुबह": "subah", "शाम": "shaam", "रात": "raat",
		"खाना": "khana", "खाने": "khane", "बजे": "baje", "बजी": "baje", "करना": "karna", "करो": "karo", "रहा": "raha", "रही": "rahi", "रहे": "rahe", "था": "tha", "थी": "thi", "थे": "the", "गया": "gaya", "गई": "gayi", "गईं": "gayi", "गए": "gaye",
		"मुझे": "mujhe", "मुझी": "mujhe", "तुझे": "tujhe", "उसे": "use", "हमें": "humein", "कोई": "koi", "कुछ": "kuch", "सब": "sab", "बहुत": "bahut", "अच्छा": "accha", "ठीक": "theek",
		"भाई": "bhai", "यार": "yaar", "दोस्त": "dost", "बात": "baat", "बातें": "baatein", "बाते": "baatein", "यादें": "yaadein", "यादे": "yaadein", "रातें": "raatein", "काम": "kaam", "वक्त": "waqt", "समय": "samay", "नाम": "naam",
		"कृपया": "kripya", "धन्यवाद": "dhanyawad", "नमस्ते": "namaste",
		"पहले": "pehle", "कितने": "kitne", "कितनी": "kitni", "शायद": "shayad", "थोड़ा": "thoda", "थोड़ी": "thodi", "बड़ा": "bada", "बड़ी": "badi",
		"नई": "nayi", "नए": "naye", "शुरू": "shuru", "काफी": "kaafi", "बल्कि": "balki", "चलिए": "chaliye", "चाहिए": "chahiye", "चाहिये": "chahiye",
		"वाली": "wali", "वाला": "wala", "वाले": "wale", "वरना": "warna", "जल्दी": "jaldi", "ताकि": "taaki", "खत्म": "khatam",
		"अपना": "apna", "अपनी": "apni", "अपने": "apne", "उनका": "unka", "उनकी": "unki", "उसके": "uske", "उसकी": "uski", "उसका": "uska", "हमारा": "hamara", "हमारी": "hamari", "हमारे": "hamare",
		"रुपये": "rupaye", "रुपए": "rupaye", "रूपए": "rupaye", "रुपया": "rupaya", "हज़ार": "hazaar", "हजार": "hazaar", "तीन": "teen", "पे": "pe",
		"जाऊँगा": "jaunga", "जाऊंगा": "jaunga", "जाएंगा": "jaunga", "करूँगा": "karunga", "करूंगा": "karunga", "करनगा": "karunga",
		"जाएँगे": "jayenge", "जाएंगे": "jayenge", "मिलेंगे": "milenge", "करेंगे": "karenge", "बनेगा": "banega", "होगा": "hoga", "होगी": "hogi", "होंगे": "honge",
		// High-frequency English loanwords written phonetically in Devanagari by Whisper / Qwen3.
		"डिनर": "dinner", "दिनर": "dinner", "लंच": "lunch", "ब्रेकफास्ट": "breakfast", "पनीर": "paneer",
		"मीटिंग": "meeting", "कॉल": "call", "कोल": "call", "मैसेज": "message", "टेक्स्ट": "text", "मेल": "mail", "ईमेल": "email",
		"व्हाट्सएप": "WhatsApp", "व्हाट्सऐप": "WhatsApp", "यूट्यूब": "YouTube", "गूगल": "Google", "गिटहब": "GitHub",
		"कोड": "code", "टेस्ट": "test", "टेस्ट्स": "tests", "बिल्ड": "build", "फिक्स": "fix", "पुश": "push", "कमिट": "commit", "बग": "bug", "बग्स": "bugs",
		"लैपटॉप": "laptop", "फोन": "phone", "मोबाइल": "mobile", "स्क्रीन": "screen", "ऑफिस": "office", "मार्केट": "market", "बाज़ार": "bazaar", "बाजार": "bazaar",
		"प्रोडक्शन": "production", "डिप्लॉय": "deploy", "डेप्लॉय": "deploy", "मर्ज": "merge", "रिक्वेस्ट": "request", "पुल": "pull", "पिक": "pick",
		"अपलोड": "upload", "डाउनलोड": "download", "बैकअप": "backup", "अपडेट": "update", "अपडेट्स": "updates", "फोकस": "focus",
		"मिनट": "minute", "मिनट्स": "minutes", "मिनूट्स": "minutes", "सेकंड": "second", "सेकंड्स": "seconds", "मिलीसेकंड": "millisecond", "मिलीसेकंड्स": "milliseconds",
		"क्लाइंट": "client", "क्लाइन्ट": "client", "बजट": "budget", "जिम": "gym", "स्टैंडअप": "standup", "स्टैंडर्ड": "standup",
		"प्रेजेंटेशन": "presentation", "ज़ूम": "Zoom", "जूम": "Zoom", "डॉकर": "Docker", "कंटेनर": "container", "सर्वर": "server",
		"डाटाबेस": "database", "डेटाबेस": "database", "ब्रांच": "branch", "इश्यू": "issue", "रिलीज़": "release", "डिज़ाइन": "design",
		"फ़ीचर": "feature", "फीचर": "feature", "प्रोजेक्ट": "project", "टीम": "team", "रिव्यू": "review",
		"लेट": "late", "लेथ": "late", "पीएम": "PM", "पी-एम": "PM", "पीएम्": "PM", "एएम": "AM", "ए-एम": "AM",
		"दिल्ली": "Delhi", "दिली": "Delhi", "दिल्ही": "Delhi", "बेंगलुरु": "Bangalore", "बैंगलोर": "Bangalore", "मुंबई": "Mumbai",
		"कार": "car", "बाइक": "bike", "वीडियो": "video", "वीडियोज": "videos", "विडियोज": "videos", "ऑडियो": "audio", "माइक": "mic",
		"सॉरी": "sorry", "प्लीज़": "please", "प्लीज": "please", "थैंक्स": "thanks", "थैंक्यू": "thank you", "हैलो": "hello", "हेलो": "hello", "ओके": "okay",
		"वेट": "wait", "चेक": "check", "सर्च": "search", "ब्राउज़र": "browser", "टैब": "tab", "टाइम": "time",
		"कंप्यूटर": "computer", "सॉफ्टवेयर": "software", "हार्डवेयर": "hardware", "नेटवर्क": "network", "इंटरनेट": "internet", "वेबसाइट": "website",
		"सर्विस": "service", "सर्विसेज": "services", "एपीआई": "API", "मॉडल": "model", "मॉडल्स": "models", "एजेंट": "agent", "प्रॉम्प्ट": "prompt",
		"टोकन": "token", "टोकन्स": "tokens", "बेंचमार्क": "benchmark", "लेटेंसी": "latency", "मेमोरी": "memory", "लॉग्स": "logs",
		"पाइपलाइन": "pipeline", "मर्जिंग": "merging", "कोडिंग": "coding", "रीसेंट": "recent", "ओपन": "open", "लिस्ट": "list",
		"फाइल": "file", "फाइल्स": "files", "फोल्डर": "folder", "लिंक": "link", "कमेंट": "comment", "कमेंट्स": "comments",
		"नंबर": "number", "अकाउंट": "account", "पासवर्ड": "password", "यूजर": "user", "सिस्टम": "system", "वर्जन": "version",
		"रन": "run", "स्टार्ट": "start", "स्टॉप": "stop", "सेटअप": "setup", "इंस्टॉल": "install", "कॉन्फ़िग": "config",
		"एंड": "and", "फॉर": "for", "बिफोर": "before", "द": "the", "टुडे": "today", "टुमारो": "tomorrow",
		"मॉर्निंग": "morning", "ईवनिंग": "evening", "नाइट": "night", "ऑलरेडी": "already", "एक्चुअली": "actually", "बेसिकली": "basically",
		"प्रॉब्लम": "problem", "सॉल्यूशन": "solution", "ऑप्शन": "option", "प्लान": "plan", "टास्क": "task",
		"कंपनी": "company", "ऑर्डर": "order", "रिपोर्ट": "report", "सपोर्ट": "support", "हेल्प": "help",
	}

	devaConsonants = map[rune]string{
		'क': "k", 'ख': "kh", 'ग': "g", 'घ': "gh", 'ङ': "n",
		'च': "ch", 'छ': "chh", 'ज': "j", 'झ': "jh", 'ञ': "n",
		'ट': "t", 'ठ': "th", 'ड': "d", 'ढ': "dh", 'ण': "n",
		'त': "t", 'थ': "th", 'द': "d", 'ध': "dh", 'न': "n",
		'प': "p", 'फ': "ph", 'ब': "b", 'भ': "bh", 'म': "m",
		'य': "y", 'र': "r", 'ल': "l", 'व': "v", 'श': "sh",
		'ष': "sh", 'स': "s", 'ह': "h",
		'\u0958': "q", '\u0959': "kh", '\u095A': "gh", '\u095B': "z", '\u095C': "d", '\u095D': "dh", '\u095E': "f",
	}

	devaIndepVowels = map[rune]string{
		'अ': "a", 'आ': "aa", 'इ': "i", 'ई': "i", 'उ': "u", 'ऊ': "u",
		'ऋ': "ri", 'ए': "e", 'ऐ': "ai", 'ओ': "o", 'औ': "au",
		'ऑ': "o", 'ऍ': "e", 'ऎ': "e", 'ऒ': "o",
	}

	devaMatras = map[rune]string{
		'ा': "a", 'ि': "i", 'ी': "i", 'ु': "u", 'ू': "oo",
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

func nasalLetterForNext(runes []rune, nasalIdx int) byte {
	if nasalIdx+1 < len(runes) {
		switch runes[nasalIdx+1] {
		case 'प', 'फ', 'ब', 'भ', 'म':
			return 'm'
		}
	}
	return 'n'
}

var commonHinglishLatinWords = map[string]struct{}{
	"aaj": {}, "aur": {}, "bhi": {}, "hai": {}, "hain": {}, "hoon": {},
	"hum": {}, "kaise": {}, "kal": {}, "kar": {}, "karna": {}, "karo": {},
	"kya": {}, "kyon": {}, "kyunki": {}, "lekin": {}, "main": {}, "mein": {},
	"mera": {}, "meri": {}, "mujhe": {}, "nahi": {}, "raha": {}, "rahi": {},
	"rahe": {}, "tha": {}, "thi": {}, "theek": {}, "toh": {}, "tum": {}, "yaar": {},
}

func containsCommonHinglishLatin(text string) bool {
	for _, tok := range strings.Fields(text) {
		_, core, _ := splitPunct(tok)
		if _, ok := commonHinglishLatinWords[strings.ToLower(core)]; ok {
			return true
		}
	}
	return false
}

// englishLoanwordsInDeva lists unambiguous English loanwords written
// phonetically in Devanagari by ASR (excluding native Hindi/Persian words like
// "बाजार", "रुपये", "पनीर", or Indian city names).
var englishLoanwordsInDeva = map[string]struct{}{
	"डिनर": {}, "दिनर": {}, "लंच": {}, "ब्रेकफास्ट": {},
	"मीटिंग": {}, "कॉल": {}, "कोल": {}, "मैसेज": {}, "टेक्स्ट": {}, "ईमेल": {},
	"व्हाट्सएप": {}, "व्हाट्सऐप": {}, "यूट्यूब": {}, "गूगल": {}, "गिटहब": {},
	"कोड": {}, "टेस्ट": {}, "टेस्ट्स": {}, "बिल्ड": {}, "फिक्स": {}, "पुश": {}, "कमिट": {}, "बग": {}, "बग्स": {},
	"लैपटॉप": {}, "फोन": {}, "मोबाइल": {}, "स्क्रीन": {}, "ऑफिस": {},
	"प्रोडक्शन": {}, "डिप्लॉय": {}, "डेप्लॉय": {}, "मर्ज": {}, "रिक्वेस्ट": {},
	"अपलोड": {}, "डाउनलोड": {}, "बैकअप": {}, "अपडेट": {}, "अपडेट्स": {}, "फोकस": {},
	"मिनट": {}, "मिनट्स": {}, "मिनूट्स": {}, "सेकंड": {}, "सेकंड्स": {}, "मिलीसेकंड": {}, "मिलीसेकंड्स": {},
	"क्लाइंट": {}, "क्लाइन्ट": {}, "बजट": {}, "जिम": {}, "स्टैंडअप": {},
	"प्रेजेंटेशन": {}, "ज़ूम": {}, "डॉकर": {}, "कंटेनर": {}, "सर्वर": {},
	"डाटाबेस": {}, "डेटाबेस": {}, "ब्रांच": {}, "इश्यू": {}, "रिलीज़": {}, "डिज़ाइन": {},
	"फ़ीचर": {}, "फीचर": {}, "प्रोजेक्ट": {}, "टीम": {}, "रिव्यू": {},
	"सॉरी": {}, "प्लीज़": {}, "प्लीज": {}, "थैंक्स": {}, "थैंक्यू": {}, "हैलो": {}, "हेलो": {},
	"ब्राउज़र": {}, "टैब": {}, "टाइम": {},
}

func hasUnmistakableEnglishLoanword(text string) bool {
	for _, tok := range strings.Fields(text) {
		_, core, _ := splitPunct(tok)
		if _, ok := englishLoanwordsInDeva[core]; ok {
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
	// prevEmittedVowel tracks whether the last emitted character was a vowel,
	// driving standard Hindi phonological schwa syncope: VC2C3+V drops C2's schwa
	// ("kitne", "karni"), whereas VC2C3# retains C2's schwa before bare final C3
	// ("shayad", "galat", "subah").
	prevEmittedVowel := false

	for i := 0; i < len(runes); i++ {
		r := runes[i]
		if d, ok := devaDigits[r]; ok {
			b.WriteRune(d)
			prevEmittedVowel = false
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
			case 'ड':
				b.WriteString("d")
			case 'ढ':
				b.WriteString("dh")
			default:
				if c, ok := devaConsonants[base]; ok {
					b.WriteString(c)
				}
			}
			if i+1 < len(runes) {
				next := runes[i+1]
				if next == '्' {
					i++
					prevEmittedVowel = false
				} else if m, ok := devaMatras[next]; ok {
					if next == 'ू' && i+1 == len(runes)-1 {
						m = "u"
					}
					b.WriteString(m)
					i++
					prevEmittedVowel = true
				} else if next == 'ं' || next == 'ँ' {
					b.WriteByte('a')
					b.WriteByte(nasalLetterForNext(runes, i+1))
					i++
					prevEmittedVowel = false
				} else if next != 'ः' && i < len(runes)-1 && shouldKeepSchwa(runes, i, prevEmittedVowel) {
					b.WriteByte('a')
					prevEmittedVowel = true
				} else {
					prevEmittedVowel = false
				}
			} else {
				prevEmittedVowel = false
			}
			continue
		}

		if v, ok := devaIndepVowels[r]; ok {
			// Medial/final 'ए' after consonant+vowel or independent 'इ/ई' as 'y'+'e/i' ("चाहिए" -> "chahiye").
			if r == 'ए' && i > 0 && prevEmittedVowel {
				b.WriteString("ye")
			} else {
				b.WriteString(v)
			}
			prevEmittedVowel = true
			continue
		}

		if c, ok := devaConsonants[r]; ok {
			b.WriteString(c)
			if i+1 < len(runes) {
				next := runes[i+1]
				if next == '्' {
					i++
					prevEmittedVowel = false
					continue
				}
				if m, ok := devaMatras[next]; ok {
					if next == 'ू' && i+1 == len(runes)-1 {
						m = "u"
					}
					b.WriteString(m)
					i++
					prevEmittedVowel = true
					continue
				}
				if next == 'ं' || next == 'ँ' {
					b.WriteByte('a')
					b.WriteByte(nasalLetterForNext(runes, i+1))
					i++
					prevEmittedVowel = false
					continue
				}
				if next == 'ः' {
					b.WriteByte('h')
					i++
					prevEmittedVowel = false
					continue
				}
				if shouldKeepSchwa(runes, i, prevEmittedVowel) {
					b.WriteByte('a')
					prevEmittedVowel = true
					continue
				}
			}
			prevEmittedVowel = false
			continue
		}

		if r == 'ं' || r == 'ँ' {
			b.WriteByte(nasalLetterForNext(runes, i))
			prevEmittedVowel = false
			continue
		}
		if r == 'ॅ' || r == 'ॉ' {
			if r == 'ॉ' {
				b.WriteByte('o')
			} else {
				b.WriteByte('e')
			}
			prevEmittedVowel = true
			continue
		}
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			prevEmittedVowel = false
		}
	}
	return b.String()
}

// shouldKeepSchwa decides whether a bare Devanagari consonant at index i takes an
// inherent 'a' using Hindi schwa-syncope rules.
func shouldKeepSchwa(runes []rune, i int, prevEmittedVowel bool) bool {
	if i+1 >= len(runes) {
		return false
	}
	next := runes[i+1]
	if !isDevanagariLetter(next) {
		return i < len(runes)-1
	}
	if _, nextIsIndep := devaIndepVowels[next]; nextIsIndep {
		return true
	}
	_, nextIsCons := devaConsonants[next]
	if !nextIsCons {
		return false
	}
	// Two-letter word with bare final consonant ("कर", "कल"): keep vowel on initial consonant.
	if i == 0 && i+1 == len(runes)-1 {
		return true
	}
	// Word-final consonant cluster is NOT formed if C(i) follows a vowel or nasalized vowel
	// and is followed by a single bare final C(i+1) -> keep 'a' ("shayad", "galat", "sambhav", "jangal").
	if i+1 == len(runes)-1 && (prevEmittedVowel || (i > 0 && (runes[i-1] == 'ं' || runes[i-1] == 'ँ'))) {
		return true
	}
	//VC2C3+V: if C(i) follows an emitted vowel AND next C(i+1) has its own vowel/matra/nasal,
	// drop C(i)'s medial schwa ("कितने" -> "kitne", "करनी" -> "karni", "लगता" -> "lagta").
	if prevEmittedVowel && i+2 < len(runes) {
		afterNext := runes[i+2]
		if _, hasMatra := devaMatras[afterNext]; hasMatra || afterNext == 'ं' || afterNext == 'ँ' || afterNext == '़' {
			return false
		}
	}
	return i+1 < len(runes)-1
}

func isDevanagariLetter(r rune) bool {
	return r >= 0x0904 && r <= 0x0939
}
