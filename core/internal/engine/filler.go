package engine

import "unicode"

// fillers are the hesitation words the English models write verbatim.
// Other languages ship their own lists as language-pack data later.
var fillers = []string{"um", "umm", "uh", "uhh", "erm", "er", "ah"}

// StripFillers removes hesitation fillers from a final transcript without
// mangling the surrounding text: it trims the gap a filler leaves behind,
// repairs trailing commas, and carries a sentence-initial capital onto the
// next real word. Line breaks are preserved so multi-line transcripts stay
// multi-line.
func StripFillers(transcript string) string {
	return applyMatching(transcript, isEnglishFiller)
}

// StripFillersForLanguage strips English hesitation fillers on English and
// Hinglish code-switched transcripts. Non-English languages and unresolved
// "auto" output leave words like "er" or "um" intact.
func StripFillersForLanguage(transcript, language string) string {
	norm := NormalizeLanguageCode(language)
	if norm != "en" && norm != "hinglish" {
		return transcript
	}
	return StripFillers(transcript)
}

func applyMatching(transcript string, isFiller func([]rune) bool) string {
	chars := []rune(transcript)
	out := make([]rune, 0, len(chars))
	index := 0
	removed := false
	capitalize := false
	for index < len(chars) {
		if end, ok := fillerAt(chars, index, isFiller); ok {
			out = trimEnd(out, nil)
			if !removed {
				capitalize = unicode.IsUpper(chars[index]) && sentenceStart(out)
			}
			index = afterFiller(chars, end)
			removed = true
			continue
		}
		c := chars[index]
		index++
		if removed {
			if isSpace(c) {
				continue
			}
			if c == '\n' {
				removed = false
				capitalize = false
				out = append(out, c)
				continue
			}
			if (c == '.' || c == '!' || c == '?' || c == ',') && sentenceStart(out) {
				continue
			}
			removed = false
			if closes(c, chars, index) {
				out = trimEnd(out, []rune{','})
				capitalize = false
			} else {
				if needsSpace(out) {
					out = append(out, ' ')
				}
				if capitalize {
					capitalize = false
					out = append(out, unicode.ToUpper(c))
					continue
				}
			}
		}
		out = append(out, c)
	}
	if removed {
		out = trimEnd(out, []rune{','})
	}
	return string(out)
}

// fillerAt checks whether the word starting at index is a filler and
// returns the index just past it. Words are matched whole: a filler glued
// to more letters (as in "UMBRELLA") does not match.
func fillerAt(chars []rune, index int, isFiller func([]rune) bool) (int, bool) {
	if index > 0 && joinsWord(chars[index-1]) {
		return 0, false
	}
	length := 0
	for index+length < len(chars) && joinsWord(chars[index+length]) {
		length++
	}
	if length == 0 {
		return 0, false
	}
	if isFiller(chars[index : index+length]) {
		return index + length, true
	}
	return 0, false
}

// afterFiller skips the punctuation and spacing a filler leaves behind:
// an attached comma or ellipsis goes with it, then any whitespace.
func afterFiller(chars []rune, end int) int {
	index := skipSpaces(chars, end)
	if index < len(chars) {
		switch chars[index] {
		case ',', '…':
			index++
		case '.':
			if index+2 < len(chars) && chars[index+1] == '.' && chars[index+2] == '.' {
				index += 3
			}
		}
	}
	return skipSpaces(chars, index)
}

func isEnglishFiller(word []rune) bool {
	for _, f := range fillers {
		expected := []rune(f)
		if len(word) != len(expected) {
			continue
		}
		ok := true
		for i, c := range word {
			if c == expected[i] {
				continue
			}
			if i == 0 && c == unicode.ToUpper(expected[i]) && unicode.IsLetter(expected[i]) {
				continue
			}
			ok = false
			break
		}
		if ok {
			return true
		}
	}
	return false
}

func joinsWord(c rune) bool {
	return unicode.IsLetter(c) || unicode.IsDigit(c) || c == '-' || c == '\'' || c == '’'
}

func isSpace(c rune) bool {
	return unicode.IsSpace(c) && c != '\n'
}

func skipSpaces(chars []rune, from int) int {
	for from < len(chars) && isSpace(chars[from]) {
		from++
	}
	return from
}

// sentenceStart reports whether the text so far is empty or ends a
// sentence, i.e. the next letter should be capitalized.
func sentenceStart(out []rune) bool {
	if len(out) == 0 {
		return true
	}
	last := out[len(out)-1]
	return last == '.' || last == '!' || last == '?' || last == '\n'
}

// closes reports whether the character just consumed ends a clause, meaning
// a trailing comma left before it can be cleaned up. A straight quote closes
// only when the next character is not alphanumeric, so an opening quote
// before a word does not close. index is the position just past c.
func closes(c rune, chars []rune, index int) bool {
	if c == '.' || c == ',' || c == ';' || c == ':' || c == '!' || c == '?' ||
		c == ')' || c == ']' || c == '}' || c == '”' || c == '’' || c == '…' {
		return true
	}
	if c == '"' {
		return index >= len(chars) ||
			!(unicode.IsLetter(chars[index]) || unicode.IsDigit(chars[index]))
	}
	return false
}

// needsSpace reports whether a space must separate what comes next from
// the text already written.
func needsSpace(out []rune) bool {
	if len(out) == 0 {
		return false
	}
	last := out[len(out)-1]
	switch last {
	case '\n', '(', '[', '{', '“', '‘':
		return false
	case '"':
		if len(out) < 2 {
			return false
		}
		return !unicode.IsSpace(out[len(out)-2])
	}
	return true
}

// trimEnd removes trailing spaces, and any characters in `also`, from the
// end of the accumulated output.
func trimEnd(out []rune, also []rune) []rune {
	for len(out) > 0 {
		last := out[len(out)-1]
		if isSpace(last) || containsRune(also, last) {
			out = out[:len(out)-1]
			continue
		}
		break
	}
	return out
}

func containsRune(set []rune, c rune) bool {
	for _, s := range set {
		if s == c {
			return true
		}
	}
	return false
}