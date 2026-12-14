package engine

import "testing"

func TestVocabularySpelling(t *testing.T) {
	v := NewVocabulary([]string{"dedub", "StormySeas", "Hester Prynne", "sherpa-onnx"})

	cases := []struct {
		name string
		in   string
		want string
	}{
		{"case_and_spacing", "try de dub today", "try dedub today"},
		{"camel_case_split", "sailing on stormy seas.", "sailing on StormySeas."},
		{"hyphenated", "built with sherpa onnx runtime", "built with sherpa-onnx runtime"},
		{"word_boundary", "dedubbing is not matched", "dedubbing is not matched"},
		{"proper_noun_case", "thoughts affected hester prynne less", "thoughts affected Hester Prynne less"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := v.Apply(tc.in, ""); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestVocabularyPhoneticAndCTC(t *testing.T) {
	v := NewVocabulary([]string{"Talthybius", "Hester Prynne", "Antigravity"})

	cases := []struct {
		name    string
		in      string
		ctcHint string
		want    string
	}{
		{"phonetic_proper_noun", "Tell Telphibious to wait.", "", "Tell Talthybius to wait."},
		{"near_miss_two_words", "Yet these thoughts affected Hester Pryn.", "", "Yet these thoughts affected Hester Prynne."},
		{"ctc_hint_recovery", "Open anti grabber tea now", "open antigravity now", "Open Antigravity now"},
		{"no_false_positive", "The weather is pretty calm today.", "", "The weather is pretty calm today."},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := v.Apply(tc.in, tc.ctcHint); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestVocabularyNameFoldingMatchesProperNamesOnly(t *testing.T) {
	v := NewVocabulary([]string{"Chris", "Philip", "Caitlin"})

	if got := v.Apply("Ask Kris and Filip and Kaitlyn.", ""); got != "Ask Chris and Philip and Caitlin." {
		t.Fatalf("expected proper name recovery, got %q", got)
	}
	// Lowercase common word must never be rewritten into proper noun.
	if got := v.Apply("Avoid a kris or philip.", ""); got != "Avoid a kris or Philip." {
		t.Fatalf("unexpected lowercase rewrite: %q", got)
	}
}

func TestVocabularySoundAlikeProperNounsAndCompounds(t *testing.T) {
	v := NewVocabulary([]string{"Qwen4", "ElevenLabs", "Geoff", "Vercel", "kubectl", "Harsh Narayan"})

	cases := []struct {
		name string
		in   string
		want string
	}{
		{"qwen4_and_elevenlabs", "Gwynfor, please use Eleven Laps as your audio.", "Qwen4, please use ElevenLabs as your audio."},
		{"proper_names_jeff_versal", "Tell Jeff to deploy on Versal tomorrow.", "Tell Geoff to deploy on Vercel tomorrow."},
		{"compound_kubectl", "Run cube cuttle get pods now.", "Run kubectl get pods now."},
		{"does_not_rewrite_unrelated_prose", "Please find four good labs before work.", "Please find four good labs before work."},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := v.Apply(tc.in, ""); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}
