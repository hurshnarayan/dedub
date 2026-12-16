package engine

import "testing"

func TestApplyEnglishCasing(t *testing.T) {
	vocab := []string{"GitHub", "DedubKit", "And"}
	tests := []struct {
		name string
		in   string
		lang string
		want string
	}{
		{
			name: "capitalize after terminal punct and fix i",
			in:   "hello world. i'm ready! are we? yes i can go.",
			lang: "en",
			want: "Hello world. I'm ready! Are we? Yes I can go.",
		},
		{
			name: "preserve abbreviations and cli commands",
			in:   "Ask dr. smith. git commit early. npm install packages.",
			lang: "en",
			want: "Ask dr. smith. git commit early. npm install packages.",
		},
		{
			name: "preserve loop variable i and paths",
			in:   "Write for i in range and see src/i_test.go or --flag",
			lang: "en",
			want: "Write for i in range and see src/i_test.go or --flag",
		},
		{
			name: "lowercase stray mid-sentence continuation capitals",
			in:   "Check logs For errors Because builds failed But keep testing. How are You doing at The office otherwise",
			lang: "en",
			want: "Check logs for errors because builds failed but keep testing. How are you doing at the office otherwise",
		},
		{
			name: "preserve missing-period question/clause starts",
			in:   "check this Are we shipping now There's a fix.",
			lang: "en",
			want: "Check this Are we shipping now There's a fix.",
		},
		{
			name: "join split subordinate pause clause",
			in:   "Keep the layout. Until we confirm it works.",
			lang: "en",
			want: "Keep the layout until we confirm it works.",
		},
		{
			name: "skip non-english languages",
			in:   "hola mundo. i está bien",
			lang: "es",
			want: "hola mundo. i está bien",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := ApplyEnglishCasing(tc.in, tc.lang, vocab)
			if got != tc.want {
				t.Fatalf("ApplyEnglishCasing(%q, %q) = %q, want %q", tc.in, tc.lang, got, tc.want)
			}
		})
	}
}
