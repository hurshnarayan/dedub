package engine

import (
	"strings"
	"unicode"
)

// subtitleCredits lists broadcast and captioner credits commonly hallucinated
// by Whisper models on trailing breaths or pauses. Only exact token matches
// at the very end of a transcript are removed.
var subtitleCredits = []string{
	"Sous-titrage Société Radio-Canada",
	"Sous-titrage ST' 501",
	"Sous-titres réalisés par la communauté d'Amara.org",
	"Sous-titres par la communauté d'Amara.org",
	"Subtitles by the Amara.org community",
	"Untertitel der Amara.org-Community",
	"İzlediğiniz için teşekkür ederim",
	"Altyazı M.K.",
	"Altyazı M.",
	"Продолжение следует",
	"Субтитры сделал DimaTorzok",
	"Субтитры делал DimaTorzok",
	"Субтитры создавались сообществом Amara.org",
	"Редактор субтитров А.Семкин Корректор А.Егорова",
	"Редактор субтитров А.Синецкая Корректор А.Егорова",
	"谢谢观看",
	"謝謝觀看",
	"感谢观看",
	"感謝觀看",
	"谢谢大家收看",
	"謝謝大家收看",
	"感谢收看",
	"感謝收看",
	"字幕由 Amara.org 社区提供",
	"字幕由 Amara.org 社群提供",
	"请不吝点赞 订阅 转发 打赏支持明镜与点点栏目",
	"請不吝點讚 訂閱 轉發 打賞支持明鏡與點點欄目",
	"未完待续",
	"未完待續",
	"优优独播剧场",
	"優優獨播劇場",
	"Norsk teksting av Nicolai Winther",
	"Teksting av Nicolai Winther",
	"Tekstet av Nicolai Winther",
	"Undertekster av AI-Media",
	"Takk for at du så på",
	"Thank you for watching",
	"Thanks for watching",
}

// silencePhrases lists stock short responses emitted when an ASR decodes
// room tone, clicks, or breathing with no real speech. They are only dropped
// when the voice activity gate confirms no speech was heard.
var silencePhrases = []string{
	"Thank you",
	"Thank you very much",
	"Thank you so much",
	"Thank you for watching",
	"Thanks for watching",
	"Thanks",
	"Okay",
	"OK",
	"Bye",
	"Bye bye",
	"You",
}

var (
	compiledCredits        [][]string
	compiledSilencePhrases [][]string
)

func init() {
	compiledCredits = make([][]string, len(subtitleCredits))
	for i, c := range subtitleCredits {
		compiledCredits[i] = foldTokensOnly(c)
	}
	compiledSilencePhrases = make([][]string, len(silencePhrases))
	for i, p := range silencePhrases {
		compiledSilencePhrases[i] = foldTokensOnly(p)
	}
}

type indexedToken struct {
	byteStart int
	text      string
}

func isCombiningMark(r rune) bool {
	return r >= '\u0300' && r <= '\u036F'
}

func foldToken(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range strings.ToLower(s) {
		if isCombiningMark(r) {
			continue
		}
		if r == 'ı' {
			r = 'i'
		}
		b.WriteRune(r)
	}
	return b.String()
}

func foldTokensOnly(s string) []string {
	toks := foldIndexedTokens(s)
	out := make([]string, len(toks))
	for i, tok := range toks {
		out[i] = tok.text
	}
	return out
}

func foldIndexedTokens(s string) []indexedToken {
	var out []indexedToken
	start := -1
	for idx, r := range s {
		switch {
		case unicode.Is(unicode.Han, r):
			if start >= 0 {
				out = append(out, indexedToken{byteStart: start, text: foldToken(s[start:idx])})
				start = -1
			}
			out = append(out, indexedToken{byteStart: idx, text: string(r)})
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			if start < 0 {
				start = idx
			}
		case isCombiningMark(r) && start >= 0:
			// Combining mark stays attached inside the active word token.
		default:
			if start >= 0 {
				out = append(out, indexedToken{byteStart: start, text: foldToken(s[start:idx])})
				start = -1
			}
		}
	}
	if start >= 0 {
		out = append(out, indexedToken{byteStart: start, text: foldToken(s[start:])})
	}
	return out
}

// StripSubtitleCredits removes any known subtitle credit hallucinated at the
// very end of text. Identical words earlier in the dictation stay untouched.
func StripSubtitleCredits(text string) string {
	toks := foldIndexedTokens(text)
	end := len(toks)
	for {
		matched := false
		for _, credit := range compiledCredits {
			n := len(credit)
			if n == 0 || n > end {
				continue
			}
			ok := true
			for i := 0; i < n; i++ {
				if toks[end-n+i].text != credit[i] {
					ok = false
					break
				}
			}
			if ok {
				end -= n
				matched = true
				break
			}
		}
		if !matched {
			break
		}
	}
	if end == len(toks) {
		return text
	}
	kept := text[:toks[end].byteStart]
	return strings.TrimRightFunc(kept, func(r rune) bool {
		return unicode.IsSpace(r) || strings.ContainsRune(",;:-–—，；：、", r)
	})
}

// IsSilencePhrase reports whether the entire transcript matches one of the
// short stock phrases Whisper emits over non-speech audio.
func IsSilencePhrase(text string) bool {
	toks := foldTokensOnly(text)
	if len(toks) == 0 {
		return false
	}
	for _, phrase := range compiledSilencePhrases {
		if len(phrase) != len(toks) {
			continue
		}
		same := true
		for i := range toks {
			if toks[i] != phrase[i] {
				same = false
				break
			}
		}
		if same {
			return true
		}
	}
	return false
}

// DropSilencePhrase clears hallucinated stock phrases when speech detection
// confirms a segment held no audible speech.
func DropSilencePhrase(unheard bool, text string) string {
	if unheard && IsSilencePhrase(text) {
		return ""
	}
	return text
}

var stageTagCues = []string{
	"singing",
	"speaking",
	"foreign language",
	"music",
	"applause",
	"laughter",
	"laughing",
	"cough",
	"coughing",
	"sigh",
	"sighing",
	"cheering",
	"blank_audio",
	"blank audio",
	"inaudible",
	"silence",
	"noise",
	"no audio",
	"unintelligible",
	"whispering",
	"groan",
	"gasp",
	"snicker",
	"chuckle",
	"applauding",
	"bell",
	"beep",
}

// StripStageTags removes Whisper non-speech stage cues such as
// "(singing in foreign language)", "[BLANK_AUDIO]", "[Music]", or "♪ ... ♪"
// while leaving normal parenthetical prose untouched.
func StripStageTags(text string) string {
	if text == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(text))
	i := 0
	for i < len(text) {
		ch := text[i]
		if ch == '(' || ch == '[' {
			closeCh := byte(')')
			if ch == '[' {
				closeCh = ']'
			}
			relEnd := strings.IndexByte(text[i+1:], closeCh)
			if relEnd >= 0 {
				inner := text[i+1 : i+1+relEnd]
				if isStageTag(inner) {
					i += relEnd + 2
					continue
				}
			}
		}
		if strings.HasPrefix(text[i:], "♪") {
			rest := text[i+len("♪"):]
			if end := strings.Index(rest, "♪"); end >= 0 {
				i += len("♪") + end + len("♪")
				continue
			}
			i += len("♪")
			continue
		}
		b.WriteByte(ch)
		i++
	}
	return collapseSpaces(b.String())
}

func isStageTag(inner string) bool {
	s := strings.ToLower(strings.TrimSpace(inner))
	if s == "" {
		return false
	}
	s = strings.ReplaceAll(s, "_", " ")
	for _, cue := range stageTagCues {
		if strings.Contains(s, cue) {
			return true
		}
	}
	return false
}

func collapseSpaces(s string) string {
	fields := strings.Fields(s)
	return strings.Join(fields, " ")
}
