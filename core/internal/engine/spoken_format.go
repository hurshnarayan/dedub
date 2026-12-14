package engine

import (
	"strings"
	"unicode"
)

type formatKind int

const (
	fmtBreak formatKind = iota
	fmtOpenQuote
	fmtCloseQuote
)

type formatCommand struct {
	words []string
	kind  formatKind
	text  string
}

var spokenFormatCommands = []formatCommand{
	{words: []string{"new", "paragraph"}, kind: fmtBreak, text: "\n\n"},
	{words: []string{"new", "line"}, kind: fmtBreak, text: "\n"},
	{words: []string{"line", "break"}, kind: fmtBreak, text: "\n"},
	{words: []string{"open", "quote"}, kind: fmtOpenQuote, text: "\""},
	{words: []string{"close", "quote"}, kind: fmtCloseQuote, text: "\""},
	{words: []string{"nuevo", "parrafo"}, kind: fmtBreak, text: "\n\n"},
	{words: []string{"nueva", "linea"}, kind: fmtBreak, text: "\n"},
	{words: []string{"salto", "de", "linea"}, kind: fmtBreak, text: "\n"},
	{words: []string{"abrir", "comillas"}, kind: fmtOpenQuote, text: "\""},
	{words: []string{"abre", "comillas"}, kind: fmtOpenQuote, text: "\""},
	{words: []string{"cerrar", "comillas"}, kind: fmtCloseQuote, text: "\""},
	{words: []string{"cierra", "comillas"}, kind: fmtCloseQuote, text: "\""},
}

type symbolJoin int

const (
	joinNext symbolJoin = iota
	joinBoth
	joinPrev
)

type symbolCommand struct {
	words  []string
	symbol rune
	join   symbolJoin
}

var generalSymbols = []symbolCommand{
	{words: []string{"hashtag"}, symbol: '#', join: joinNext},
	{words: []string{"hash", "sign"}, symbol: '#', join: joinNext},
	{words: []string{"at", "sign"}, symbol: '@', join: joinNext},
	{words: []string{"underscore"}, symbol: '_', join: joinBoth},
	{words: []string{"hyphen"}, symbol: '-', join: joinBoth},
	{words: []string{"slash"}, symbol: '/', join: joinBoth},
	{words: []string{"comma"}, symbol: ',', join: joinPrev},
	{words: []string{"semicolon"}, symbol: ';', join: joinPrev},
	{words: []string{"colon"}, symbol: ':', join: joinPrev},
	{words: []string{"arroba"}, symbol: '@', join: joinNext},
}

var spanishSymbols = []symbolCommand{
	{words: []string{"guion", "bajo"}, symbol: '_', join: joinBoth},
	{words: []string{"guion"}, symbol: '-', join: joinBoth},
	{words: []string{"punto", "y", "coma"}, symbol: ';', join: joinPrev},
	{words: []string{"coma"}, symbol: ',', join: joinPrev},
	{words: []string{"dos", "puntos"}, symbol: ':', join: joinPrev},
}

func foldAccentASCII(r rune) rune {
	switch unicode.ToLower(r) {
	case 'á':
		return 'a'
	case 'é':
		return 'e'
	case 'í':
		return 'i'
	case 'ó':
		return 'o'
	case 'ú', 'ü':
		return 'u'
	default:
		return unicode.ToLower(r)
	}
}

func matchPhraseAt(chars []rune, start int, words []string) (int, bool) {
	i := start
	for wi, w := range words {
		if wi > 0 {
			if i >= len(chars) || chars[i] != ' ' {
				return 0, false
			}
			for i < len(chars) && chars[i] == ' ' {
				i++
			}
		}
		for _, expected := range w {
			if i >= len(chars) || foldAccentASCII(chars[i]) != expected {
				return 0, false
			}
			i++
		}
	}
	if i < len(chars) && (unicode.IsLetter(chars[i]) || unicode.IsDigit(chars[i]) || chars[i] == '-' || chars[i] == '\'' || chars[i] == '’') {
		return 0, false
	}
	return i, true
}

func trimSpacesAndTrailingSep(out []rune, floor int) []rune {
	end := len(out)
	for end > floor && out[end-1] == ' ' {
		end--
	}
	// Drop ASR-inserted comma or period immediately wrapping a spoken command.
	if end > floor && (out[end-1] == ',' || out[end-1] == '.') {
		if end-1 == floor || (end-2 >= floor && out[end-2] != '.') {
			end--
			for end > floor && out[end-1] == ' ' {
				end--
			}
		}
	}
	return out[:end]
}

func skipTrailingCommandPunct(chars []rune, idx int, keepTerminal bool) (int, bool) {
	i := idx
	for i < len(chars) && chars[i] == ' ' {
		i++
	}
	if i < len(chars) && (chars[i] == ',' || chars[i] == '.' || chars[i] == ';' || chars[i] == ':') {
		if keepTerminal && chars[i] == '.' {
			return i, false
		}
		i++
		for i < len(chars) && chars[i] == ' ' {
			i++
		}
		return i, true
	}
	return i, false
}

// ApplySpokenFormatting turns dictated formatting phrases ("new line",
// "new paragraph", "line break", "open quote", "close quote", paired
// "quote ... unquote") into line breaks and quotation marks.
func ApplySpokenFormatting(transcript string) string {
	chars := []rune(transcript)
	if len(chars) == 0 {
		return transcript
	}

	out := make([]rune, 0, len(chars))
	floor := 0
	i := 0
	inQuote := false

	for i < len(chars) {
		wordStart := i == 0 || !(unicode.IsLetter(chars[i-1]) || unicode.IsDigit(chars[i-1]) || chars[i-1] == '-' || chars[i-1] == '\'' || chars[i-1] == '’')
		if wordStart {
			// Check paired "quote" ... "unquote" when closing an open "quote".
			if inQuote {
				if end, ok := matchPhraseAt(chars, i, []string{"unquote"}); ok {
					out = trimSpacesAndTrailingSep(out, floor)
					out = append(out, '"')
					floor = len(out)
					nextIdx, skippedPunct := skipTrailingCommandPunct(chars, end, true)
					if !skippedPunct && nextIdx < len(chars) && chars[nextIdx] != '\n' && chars[nextIdx] != '.' && chars[nextIdx] != ',' {
						out = append(out, ' ')
					} else if skippedPunct && nextIdx < len(chars) && chars[nextIdx] != '\n' {
						out = append(out, ' ')
					}
					i = nextIdx
					inQuote = false
					continue
				}
			}
			// Check standard formatting commands.
			matched := false
			for _, cmd := range spokenFormatCommands {
				if end, ok := matchPhraseAt(chars, i, cmd.words); ok {
					switch cmd.kind {
					case fmtBreak:
						out = trimSpacesAndTrailingSep(out, floor)
						out = append(out, []rune(cmd.text)...)
						floor = len(out)
						nextIdx, _ := skipTrailingCommandPunct(chars, end, false)
						i = nextIdx
					case fmtOpenQuote:
						if len(out) > floor && out[len(out)-1] != ' ' && out[len(out)-1] != '\n' && out[len(out)-1] != '(' {
							out = append(out, ' ')
						}
						out = append(out, '"')
						floor = len(out)
						nextIdx, _ := skipTrailingCommandPunct(chars, end, false)
						i = nextIdx
					case fmtCloseQuote:
						out = trimSpacesAndTrailingSep(out, floor)
						out = append(out, '"')
						floor = len(out)
						nextIdx, _ := skipTrailingCommandPunct(chars, end, true)
						if nextIdx < len(chars) && chars[nextIdx] != '\n' && chars[nextIdx] != '.' && chars[nextIdx] != ',' && chars[nextIdx] != '!' && chars[nextIdx] != '?' {
							out = append(out, ' ')
						}
						i = nextIdx
					}
					matched = true
					break
				}
			}
			if matched {
				continue
			}

			// Lookahead for paired "quote ... unquote" so lone uses of the verb "quote" are untouched.
			if !inQuote {
				if end, ok := matchPhraseAt(chars, i, []string{"quote"}); ok && hasLaterUnquote(chars, end) {
					if len(out) > floor && out[len(out)-1] != ' ' && out[len(out)-1] != '\n' && out[len(out)-1] != '(' {
						out = append(out, ' ')
					}
					out = append(out, '"')
					floor = len(out)
					nextIdx, _ := skipTrailingCommandPunct(chars, end, false)
					i = nextIdx
					inQuote = true
					continue
				}
			}
		}

		out = append(out, chars[i])
		i++
	}
	return strings.TrimRight(string(out), " ")
}

func hasLaterUnquote(chars []rune, from int) bool {
	for i := from; i < len(chars); i++ {
		if i == 0 || !unicode.IsLetter(chars[i-1]) {
			if _, ok := matchPhraseAt(chars, i, []string{"unquote"}); ok {
				return true
			}
		}
	}
	return false
}

func readsSpanishSymbols(lang string) bool {
	l := strings.ToLower(strings.TrimSpace(lang))
	if l == "" || l == "auto" {
		return true
	}
	primary := strings.Split(strings.ReplaceAll(l, "_", "-"), "-")[0]
	return primary == "es"
}

// ApplySpokenSymbols converts spoken symbol words ("hashtag", "at sign",
// "underscore", "hyphen", "slash", "comma", "semicolon", "colon") into
// joined punctuation characters.
func ApplySpokenSymbols(transcript, language string) string {
	chars := []rune(transcript)
	if len(chars) == 0 {
		return transcript
	}
	spanish := readsSpanishSymbols(language)
	out := make([]rune, 0, len(chars))
	floor := 0
	i := 0

	for i < len(chars) {
		wordStart := i == 0 || !(unicode.IsLetter(chars[i-1]) || unicode.IsDigit(chars[i-1]))
		if wordStart {
			if sym, join, end, ok := matchSymbolAt(chars, i, spanish); ok {
				i = emitSymbol(&out, &floor, sym, join, chars, end)
				continue
			}
		}
		out = append(out, chars[i])
		i++
	}
	return string(out)
}

func matchSymbolAt(chars []rune, start int, spanish bool) (rune, symbolJoin, int, bool) {
	for _, cmd := range generalSymbols {
		if end, ok := matchPhraseAt(chars, start, cmd.words); ok {
			return cmd.symbol, cmd.join, end, true
		}
	}
	if spanish {
		for _, cmd := range spanishSymbols {
			if end, ok := matchPhraseAt(chars, start, cmd.words); ok {
				return cmd.symbol, cmd.join, end, true
			}
		}
	}
	return 0, joinBoth, 0, false
}

func emitSymbol(out *[]rune, floor *int, sym rune, join symbolJoin, chars []rune, end int) int {
	// Trim spaces before Previous / Both symbols; strip ASR comma/period right before command.
	switch join {
	case joinPrev, joinBoth:
		*out = trimSpacesAndTrailingSep(*out, *floor)
	case joinNext:
		*out = trimSpacesAndTrailingSep(*out, *floor)
		if len(*out) > *floor && (*out)[len(*out)-1] != '\n' && (*out)[len(*out)-1] != '(' && (*out)[len(*out)-1] != '"' {
			*out = append(*out, ' ')
		}
	}

	*out = append(*out, sym)
	*floor = len(*out)

	next := end
	for next < len(chars) && chars[next] == ' ' {
		next++
	}
	if next < len(chars) && (chars[next] == ',' || chars[next] == '.') {
		next++
		for next < len(chars) && chars[next] == ' ' {
			next++
		}
	}

	if join == joinPrev && next < len(chars) && chars[next] != '\n' {
		*out = append(*out, ' ')
	}
	return next
}
