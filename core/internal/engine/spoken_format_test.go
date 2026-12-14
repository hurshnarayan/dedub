package engine

import "testing"

func TestSpokenFormattingCommandsAndQuotes(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"new line", "First line, new line, second line", "First line\nsecond line"},
		{"new paragraph", "Para one. New paragraph. Para two.", "Para one\n\nPara two."},
		{"line break", "Item one line break item two", "Item one\nitem two"},
		{"no partial word match", "Add a newline character here", "Add a newline character here"},
		{"open and close quote", "She said open quote hello world close quote.", "She said \"hello world\"."},
		{"paired quote unquote", "He asked quote why now unquote yesterday", "He asked \"why now\" yesterday"},
		{"lone quote untouched", "Can you quote that line", "Can you quote that line"},
		{"spanish breaks and quotes", "Hola, nuevo párrafo, abrir comillas bien cerrar comillas", "Hola\n\n\"bien\""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := ApplySpokenFormatting(tc.in)
			if got != tc.want {
				t.Fatalf("ApplySpokenFormatting(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestSpokenSymbolsJoiningAndSpanishGuard(t *testing.T) {
	tests := []struct {
		name string
		in   string
		lang string
		want string
	}{
		{"hashtag", "Deploy hashtag release today", "en", "Deploy #release today"},
		{"hash sign", "Use hash sign v2", "en", "Use #v2"},
		{"at sign", "Ping at sign alice", "en", "Ping @alice"},
		{"underscore hyphen slash", "my underscore variable and foo hyphen bar slash baz", "en", "my_variable and foo-bar/baz"},
		{"punctuation words", "Done comma thanks semicolon next colon item", "en", "Done, thanks; next: item"},
		{"plural stays word", "Watch out for commas and hashtags", "en", "Watch out for commas and hashtags"},
		{"spanish coma in es", "Hola coma gracias", "es", "Hola, gracias"},
		{"italian coma preserved", "Era in coma ieri", "it", "Era in coma ieri"},
		{"arroba in any lang", "Ping arroba juan", "en", "Ping @juan"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := ApplySpokenSymbols(tc.in, tc.lang)
			if got != tc.want {
				t.Fatalf("ApplySpokenSymbols(%q, %q) = %q, want %q", tc.in, tc.lang, got, tc.want)
			}
		})
	}
}
