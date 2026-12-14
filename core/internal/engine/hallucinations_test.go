package engine

import "testing"

func TestStripSubtitleCredits(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "plain sentence untouched",
			in:   "Send the build logs to Harsh.",
			want: "Send the build logs to Harsh.",
		},
		{
			name: "english amara credit stripped at end",
			in:   "Meet me at five. Subtitles by the Amara.org community!",
			want: "Meet me at five.",
		},
		{
			name: "thanks for watching stripped at end only",
			in:   "Thanks for watching the demo tomorrow. Thanks for watching!",
			want: "Thanks for watching the demo tomorrow.",
		},
		{
			name: "russian and turkish credits stripped with unicode folding",
			in:   "Toplantı yarın. İzlediğiniz için teşekkür ederim.",
			want: "Toplantı yarın.",
		},
		{
			name: "chinese credit stripped without spaces",
			in:   "我们明天继续谢谢观看。",
			want: "我们明天继续",
		},
		{
			name: "stacked credits stripped repeatedly",
			in:   "Ship the release, Undertekster av AI-Media, Takk for at du så på",
			want: "Ship the release",
		},
		{
			name: "mid-sentence mention preserved",
			in:   "The phrase Thanks for watching appeared in my notes.",
			want: "The phrase Thanks for watching appeared in my notes.",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := StripSubtitleCredits(tc.in); got != tc.want {
				t.Fatalf("StripSubtitleCredits(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestSilencePhrases(t *testing.T) {
	if !IsSilencePhrase(" Thank you.") {
		t.Fatal("expected Thank you to match silence phrase")
	}
	if !IsSilencePhrase("Okay!") {
		t.Fatal("expected Okay to match silence phrase")
	}
	if !IsSilencePhrase("You.") {
		t.Fatal("expected You to match silence phrase")
	}
	if IsSilencePhrase("Thank you for sending the file.") {
		t.Fatal("real sentence should not be flagged as silence phrase")
	}
	if got := DropSilencePhrase(true, " Thank you."); got != "" {
		t.Fatalf("expected unheard phrase dropped, got %q", got)
	}
	if got := DropSilencePhrase(false, "Thank you."); got != "Thank you." {
		t.Fatalf("expected heard phrase preserved, got %q", got)
	}
}

func TestStripStageTags(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"(singing in foreign language)", ""},
		{"[BLANK_AUDIO]", ""},
		{"Hello there (music) how are you", "Hello there how are you"},
		{"Meet at noon (see notes) today", "Meet at noon (see notes) today"},
		{"♪ la la la ♪", ""},
		{"(speaking in foreign language) Let us begin.", "Let us begin."},
	}
	for _, tc := range cases {
		if got := StripStageTags(tc.in); got != tc.want {
			t.Fatalf("StripStageTags(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
