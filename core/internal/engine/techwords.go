package engine

import (
	"strings"
	"unicode"
)

type techTermSpec struct {
	written string
	recase  bool
	plural  bool
}

var builtinTechTerms = []techTermSpec{
	{written: "API", recase: true, plural: true},
	{written: "AWS", recase: true, plural: false},
	{written: "AppKit", recase: true, plural: false},
	{written: "CD", recase: false, plural: true},
	{written: "CI", recase: true, plural: false},
	{written: "CI/CD", recase: true, plural: false},
	{written: "CLI", recase: true, plural: true},
	{written: "CPU", recase: true, plural: true},
	{written: "CSS", recase: true, plural: false},
	{written: "ChatGPT", recase: true, plural: false},
	{written: "DNS", recase: true, plural: false},
	{written: "ER", recase: false, plural: false},
	{written: "FastAPI", recase: true, plural: false},
	{written: "GIF", recase: true, plural: true},
	{written: "GPU", recase: true, plural: true},
	{written: "GitHub", recase: true, plural: false},
	{written: "GitLab", recase: true, plural: false},
	{written: "GraphQL", recase: true, plural: false},
	{written: "HTML", recase: true, plural: false},
	{written: "HTTP", recase: true, plural: false},
	{written: "HTTPS", recase: true, plural: false},
	{written: "ID", recase: false, plural: true},
	{written: "IDE", recase: true, plural: false},
	{written: "IP", recase: true, plural: true},
	{written: "JSON", recase: true, plural: false},
	{written: "JWT", recase: true, plural: true},
	{written: "JavaScript", recase: true, plural: false},
	{written: "Kubernetes", recase: true, plural: false},
	{written: "LLM", recase: true, plural: true},
	{written: "MCP", recase: true, plural: false},
	{written: "MySQL", recase: true, plural: false},
	{written: "Next.js", recase: true, plural: false},
	{written: "Node.js", recase: true, plural: false},
	{written: "NumPy", recase: true, plural: false},
	{written: "OAuth", recase: true, plural: false},
	{written: "ONNX", recase: true, plural: false},
	{written: "OS", recase: false, plural: false},
	{written: "OpenAI", recase: true, plural: false},
	{written: "PDF", recase: true, plural: true},
	{written: "PR", recase: true, plural: true},
	{written: "PostgreSQL", recase: true, plural: false},
	{written: "PyTorch", recase: true, plural: false},
	{written: "QA", recase: true, plural: false},
	{written: "RAM", recase: false, plural: false},
	{written: "Redis", recase: true, plural: false},
	{written: "SDK", recase: true, plural: true},
	{written: "SQL", recase: true, plural: false},
	{written: "SQLite", recase: true, plural: false},
	{written: "SSH", recase: true, plural: false},
	{written: "SSL", recase: true, plural: false},
	{written: "SwiftUI", recase: true, plural: false},
	{written: "TCP", recase: true, plural: false},
	{written: "TLS", recase: true, plural: false},
	{written: "TOML", recase: true, plural: false},
	{written: "TUI", recase: true, plural: true},
	{written: "TypeScript", recase: true, plural: false},
	{written: "UDP", recase: true, plural: false},
	{written: "UI", recase: true, plural: true},
	{written: "URL", recase: true, plural: true},
	{written: "UUID", recase: true, plural: true},
	{written: "UX", recase: true, plural: false},
	{written: "VPN", recase: true, plural: true},
	{written: "WebRTC", recase: true, plural: false},
	{written: "WebSocket", recase: true, plural: true},
	{written: "Xcode", recase: true, plural: false},
	{written: "YAML", recase: true, plural: false},
	{written: "gRPC", recase: true, plural: false},
	{written: "iOS", recase: true, plural: false},
	{written: "iPad", recase: true, plural: false},
	{written: "iPadOS", recase: true, plural: false},
	{written: "iPhone", recase: true, plural: false},
	{written: "macOS", recase: true, plural: false},
	{written: "npm", recase: true, plural: false},
}

var spokenTechPairs = [][3]string{
	{"ci", "cd", "CI/CD"},
	{"git", "hub", "GitHub"},
	{"mac", "os", "macOS"},
	{"open", "ai", "OpenAI"},
	{"chat", "gpt", "ChatGPT"},
	{"graph", "ql", "GraphQL"},
	{"fast", "api", "FastAPI"},
	{"next", "js", "Next.js"},
	{"node", "js", "Node.js"},
	{"swift", "ui", "SwiftUI"},
	{"app", "kit", "AppKit"},
}

const (
	maxSpelledLetters = 5
	techOpeners       = "([{\"'“‘"
	techClosers       = ",.?!;:)]}\"'”’…"
)

func techAppliesTo(language string) bool {
	lang := strings.ToLower(strings.TrimSpace(language))
	if lang == "" || lang == "auto" || lang == "hinglish" {
		return true
	}
	primary := strings.Split(strings.ReplaceAll(lang, "_", "-"), "-")[0]
	return primary == "en"
}

func techLettersKey(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') {
			if c >= 'A' && c <= 'Z' {
				c += 'a' - 'A'
			}
			b.WriteByte(c)
		}
	}
	return b.String()
}

func isASCIIAlphaString(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')) {
			return false
		}
	}
	return true
}

func countASCIIUpper(s string) int {
	n := 0
	for i := 0; i < len(s); i++ {
		if s[i] >= 'A' && s[i] <= 'Z' {
			n++
		}
	}
	return n
}

type techLexicon struct {
	joined  map[string]string
	recased map[string]string
	plurals map[string]string
}

func newTechLexicon(saved []string) *techLexicon {
	own := make(map[string]string)
	for _, raw := range saved {
		term := strings.TrimSpace(raw)
		if term == "" {
			continue
		}
		valid := true
		for i := 0; i < len(term); i++ {
			c := term[i]
			if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '/') {
				valid = false
				break
			}
		}
		if !valid {
			continue
		}
		k := techLettersKey(term)
		if _, exists := own[k]; !exists {
			own[k] = term
		}
	}

	lex := &techLexicon{
		joined:  make(map[string]string),
		recased: make(map[string]string),
		plurals: make(map[string]string),
	}
	for _, spec := range builtinTechTerms {
		written := spec.written
		letters := techLettersKey(written)
		if custom, ok := own[letters]; ok {
			written = custom
		}
		if isASCIIAlphaString(letters) && len(letters) >= 2 && len(letters) <= maxSpelledLetters {
			lex.joined[letters] = written
		}
		if spec.recase {
			lex.recased[strings.ToLower(spec.written)] = written
			if _, ok := lex.recased[letters]; !ok {
				lex.recased[letters] = written
			}
		}
		if spec.plural {
			lex.plurals[letters+"s"] = written + "s"
		}
	}
	for letters, written := range own {
		if isASCIIAlphaString(letters) && len(letters) >= 2 && len(letters) <= maxSpelledLetters && countASCIIUpper(written) >= 2 {
			if _, ok := lex.joined[letters]; !ok {
				lex.joined[letters] = written
			}
		}
	}
	return lex
}

func (l *techLexicon) lookup(letters string) (string, bool) {
	if w, ok := l.joined[letters]; ok {
		return w, true
	}
	if w, ok := l.plurals[letters]; ok {
		return w, true
	}
	return "", false
}

// ApplyTechWords normalizes spoken developer acronyms and brand spellings
// in English/Hinglish transcripts while preserving backtick spans, URLs, and
// real words that happen to collide with abbreviations (ram, cd, id, os).
func ApplyTechWords(text, language string, vocabWords []string) string {
	if !techAppliesTo(language) || strings.TrimSpace(text) == "" {
		return text
	}
	lex := newTechLexicon(vocabWords)
	lines := strings.Split(text, "\n")
	inCode := false
	for i, line := range lines {
		lines[i] = lex.rewriteLine(line, &inCode)
	}
	return strings.Join(lines, "\n")
}

func (l *techLexicon) rewriteLine(line string, inCode *bool) string {
	tokens := strings.Split(line, " ")
	code := make([]bool, len(tokens))
	for i, tok := range tokens {
		ticks := strings.Count(tok, "`")
		code[i] = *inCode || ticks > 0
		if ticks%2 == 1 {
			*inCode = !*inCode
		}
	}

	out := make([]string, 0, len(tokens))
	for i := 0; i < len(tokens); {
		if code[i] {
			out = append(out, tokens[i])
			i++
			continue
		}
		if joined, used, ok := l.lettersAt(tokens, code, i); ok {
			out = append(out, joined)
			i += used
			continue
		}
		if joined, ok := l.pairAt(tokens, code, i); ok {
			out = append(out, joined)
			i += 2
			continue
		}
		out = append(out, l.recaseWord(tokens[i]))
		i++
	}
	return strings.Join(out, " ")
}

type parsedLetter struct {
	lead       string
	letters    string
	possessive string
	closers    string
	dotted     bool
}

func (p parsedLetter) continues() bool {
	return p.possessive == "" && (p.closers == "" || p.closers == ".")
}

func stripTokenEdges(tok string, allowLead bool) (lead, body, possessive, closers string, ok bool) {
	if tok == "" {
		return "", "", "", "", false
	}
	if allowLead {
		trimmed := strings.TrimLeft(tok, techOpeners)
		lead = tok[:len(tok)-len(trimmed)]
		tok = trimmed
	}
	trimmed := strings.TrimRight(tok, techClosers)
	closers = tok[len(trimmed):]
	tok = trimmed
	if strings.HasSuffix(tok, "'s") || strings.HasSuffix(tok, "’s") {
		suffixLen := 2
		if strings.HasSuffix(tok, "’s") {
			suffixLen = len("’s")
		}
		possessive = tok[len(tok)-suffixLen:]
		tok = tok[:len(tok)-suffixLen]
	}
	if tok == "" {
		return "", "", "", "", false
	}
	return lead, tok, possessive, closers, true
}

func parseSpokenLetter(tok string, allowLead bool) (parsedLetter, bool) {
	if strings.ContainsAny(tok, "@/\\") {
		return parsedLetter{}, false
	}
	lead, core, possessive, closers, ok := stripTokenEdges(tok, allowLead)
	if !ok {
		return parsedLetter{}, false
	}
	dotted := strings.Contains(core, ".") || strings.Contains(closers, ".")
	if len(core) == 1 && isASCIIAlphaString(core) {
		return parsedLetter{
			lead:       lead,
			letters:    strings.ToLower(core),
			possessive: possessive,
			closers:    closers,
			dotted:     dotted,
		}, true
	}
	// Dotted acronym inside one token: "a.p.i" or "A.P.I."
	if strings.Contains(core, ".") {
		parts := strings.Split(core, ".")
		var letters strings.Builder
		for _, part := range parts {
			if len(part) != 1 || !isASCIIAlphaString(part) {
				return parsedLetter{}, false
			}
			letters.WriteString(strings.ToLower(part))
		}
		if letters.Len() >= 2 && letters.Len() <= maxSpelledLetters {
			return parsedLetter{
				lead:       lead,
				letters:    letters.String(),
				possessive: possessive,
				closers:    closers,
				dotted:     true,
			}, true
		}
	}
	return parsedLetter{}, false
}

func allLettersAOrI(run []parsedLetter) bool {
	for _, p := range run {
		if p.letters != "a" && p.letters != "i" {
			return false
		}
	}
	return true
}

func nextStartsSentence(tok string) bool {
	trimmed := strings.TrimLeft(tok, techOpeners)
	for _, r := range trimmed {
		return unicode.IsUpper(r)
	}
	return false
}

func cleanLetterClosers(letters []parsedLetter, nextTok string, hadNext bool) string {
	last := letters[len(letters)-1]
	c := last.closers
	if c == "." && last.dotted && hadNext && !nextStartsSentence(nextTok) {
		return ""
	}
	return c
}

func (l *techLexicon) lettersAt(tokens []string, code []bool, start int) (string, int, bool) {
	first, ok := parseSpokenLetter(tokens[start], true)
	if !ok {
		return "", 0, false
	}
	if len(first.letters) >= 2 {
		written, found := l.lookup(first.letters)
		if !found {
			return "", 0, false
		}
		next := ""
		if start+1 < len(tokens) {
			next = tokens[start+1]
		}
		closers := cleanLetterClosers([]parsedLetter{first}, next, start+1 < len(tokens))
		return first.lead + written + first.possessive + closers, 1, true
	}

	run := []parsedLetter{first}
	for len(run) < maxSpelledLetters &&
		start+len(run) < len(tokens) &&
		!code[start+len(run)] &&
		run[len(run)-1].continues() {
		next, ok := parseSpokenLetter(tokens[start+len(run)], false)
		if !ok || len(next.letters) != 1 {
			break
		}
		run = append(run, next)
	}

	// Longest matching run wins ("a p r" -> keep "a", join "PR").
	for n := len(run); n >= 2; n-- {
		sub := run[:n]
		if allLettersAOrI(sub) {
			continue
		}
		var joinedLetters strings.Builder
		for _, p := range sub {
			joinedLetters.WriteString(p.letters)
		}
		written, found := l.lookup(joinedLetters.String())
		if !found {
			continue
		}
		next := ""
		if start+n < len(tokens) {
			next = tokens[start+n]
		}
		closers := cleanLetterClosers(sub, next, start+n < len(tokens))
		last := sub[n-1]
		return first.lead + written + last.possessive + closers, n, true
	}
	return "", 0, false
}

func (l *techLexicon) pairAt(tokens []string, code []bool, start int) (string, bool) {
	if start+1 >= len(tokens) || code[start+1] {
		return "", false
	}
	lead1, core1, poss1, close1, ok1 := stripTokenEdges(tokens[start], true)
	_, core2, poss2, close2, ok2 := stripTokenEdges(tokens[start+1], false)
	if !ok1 || !ok2 || poss1 != "" || close1 != "" {
		return "", false
	}
	w1 := strings.ToLower(core1)
	w2 := strings.ToLower(core2)
	for _, pair := range spokenTechPairs {
		if w1 == pair[0] && w2 == pair[1] {
			return lead1 + pair[2] + poss2 + close2, true
		}
	}
	return "", false
}

func (l *techLexicon) recaseWord(tok string) string {
	if strings.ContainsAny(tok, "@/\\.") {
		return tok
	}
	lead, core, poss, closers, ok := stripTokenEdges(tok, true)
	if !ok {
		return tok
	}
	lower := strings.ToLower(core)
	if written, found := l.recased[lower]; found {
		return lead + written + poss + closers
	}
	if written, found := l.plurals[lower]; found {
		return lead + written + poss + closers
	}
	return tok
}
