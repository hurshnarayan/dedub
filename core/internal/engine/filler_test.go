package engine

import "testing"

func TestStripFillersCommasAndSpaces(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"So, um, we should go.", "So, we should go."},
		{"I think uh we should go.", "I think we should go."},
		{"I think, um.", "I think."},
		{"Well umm... maybe", "Well maybe"},
		{"It was, er, erm, fine", "It was, fine"},
		{"Done, uh", "Done"},
		{"(um, aside)", "(aside)"},
	} {
		if got := StripFillers(tc.in); got != tc.want {
			t.Errorf("StripFillers(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestStripFillersHandsOnCapitals(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"Um, please send the draft.", "Please send the draft."},
		{"Um, so I think", "So I think"},
		{"Hello. Uh, we left. Ah. Then", "Hello. We left. Then"},
		{"Uh, um, okay", "Okay"},
	} {
		if got := StripFillers(tc.in); got != tc.want {
			t.Errorf("StripFillers(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestStripFillersKeepsLineBreaks(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"First line.\nUm, second", "First line.\nSecond"},
		{"one um\ntwo", "one\ntwo"},
	} {
		if got := StripFillers(tc.in); got != tc.want {
			t.Errorf("StripFillers(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestStripFillersLeavesOtherWordsAlone(t *testing.T) {
	for _, text := range []string{
		"The umbrella is ahead of the error.",
		"Uhura said uh-huh.",
		"Take him to the ER.",
		"UM is a university.",
		"drum, Ahab, ermine",
		"Plain text, nothing to do.",
		"",
	} {
		if got := StripFillers(text); got != text {
			t.Errorf("StripFillers(%q) = %q, want unchanged", text, got)
		}
	}
}

func TestStripFillersClauseClosersCleanUpTrailingCommas(t *testing.T) {
	// A filler removed before a clause closer must not leave a dangling
	// comma behind, for every character that can close a clause.
	for _, tc := range []struct{ in, want string }{
		{"So, um, we go; done.", "So, we go; done."},
		{"Done, uh)", "Done)"},
		{"Done, uh]", "Done]"},
		{"Done, uh}", "Done}"},
		{"Done, uh”", "Done”"},
		// A curly apostrophe glues to the word before it, so it only reaches
		// the closer check after a space.
		{"Done, uh ’", "Done’"},
		// The ellipsis travels with the filler, leaving nothing behind.
		{"Done, uh…", "Done"},
		// A straight quote closes only when the next char is not alphanumeric.
		{`Done, uh" ok`, `Done" ok`},
		{`Done, uh"word`, `Done, "word`},
	} {
		if got := StripFillers(tc.in); got != tc.want {
			t.Errorf("StripFillers(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestStripFillersCurlyApostropheJoinsWords(t *testing.T) {
	// A curly apostrophe glues a filler to the word after it, so "d'uh"
	// is one word and not a filler at all.
	for _, text := range []string{
		"She said d’uh, meaningfully.",
		"uh’course it works.",
	} {
		if got := StripFillers(text); got != text {
			t.Errorf("StripFillers(%q) = %q, want unchanged", text, got)
		}
	}
}

func TestStripFillersForLanguageOnlyRunsOnEnglish(t *testing.T) {
	if got := StripFillersForLanguage("So, um, we go.", "en"); got != "So, we go." {
		t.Fatalf("expected English filler strip, got %q", got)
	}
	if got := StripFillersForLanguage("Um, dinner mein kya hai", "hinglish"); got != "Dinner mein kya hai" {
		t.Fatalf("expected Hinglish English-filler strip, got %q", got)
	}
	for _, lang := range []string{"hi", "es", "fr", "auto", ""} {
		in := "er um uh test"
		if got := StripFillersForLanguage(in, lang); got != in {
			t.Fatalf("lang %q should not strip fillers, got %q", lang, got)
		}
	}
}