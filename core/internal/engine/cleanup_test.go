package engine

import "testing"

func TestCleanDisfluenciesAndScriptGuards(t *testing.T) {
	tests := []struct {
		name string
		in   string
		lang string
		want string
	}{
		{"english_stutter", "Open the the search bar and and wait.", "en", "Open the search bar and wait."},
		{"english_self_correction", "Meet tuesday, no wait, wednesday morning.", "en", "Meet wednesday morning."},
		{"english_pause_period_self_correction", "Schedule the stand-up for Tuesday. No wait, Wednesday at 9:30 A.M.", "en", "Schedule the stand-up for Wednesday at 9:30 A.M."},
		{"english_i_mean_and_chained", "Meet Monday, I mean Tuesday, no wait, Wednesday.", "en", "Meet Wednesday."},
		{"english_keeps_emphasis", "That is very very clear, no, do not stop.", "en", "That is very very clear, no, do not stop."},
		{"english_keeps_never_repetition", "Never, never, never share the API key.", "en", "Never, never, never share the API key."},
		{"english_keeps_punctuated_triplicate", "Test, test, test every edge case.", "en", "Test, test, test every edge case."},
		{"english_collapses_pronoun_comma_stutter", "I, I want to check.", "en", "I want to check."},
		{"english_context_word_self_correction", "March twelfth no wait March nineteenth.", "en", "March nineteenth."},
		{"hindi_preserves_spoken_repeated_clauses", "तुम कैसे हो? तुम कैसे हो? कल तुम कैसे थे?", "hi", "तुम कैसे हो? तुम कैसे हो? कल तुम कैसे थे?"},
		{"hinglish_preserves_spoken_repeated_clauses", "Dinner mein kya hai? Dinner mein kya hai? Dinner mein kya hai?", "hinglish", "Dinner mein kya hai? Dinner mein kya hai? Dinner mein kya hai?"},
		{"hindi_hesitation_strip", "उम कल कल मिलते हैं", "hi", "कल मिलते हैं"},
		{"hindi_keeps_reduplication", "बहुत बहुत धन्यवाद", "hi", "बहुत बहुत धन्यवाद"},
		{"english_keeps_longer_repetition", "Check the pipeline logs before merging. Open YouTube and search for recent coding videos. Check the pipeline logs before merging. Open YouTube and search for recent coding videos.", "en", "Check the pipeline logs before merging. Open YouTube and search for recent coding videos. Check the pipeline logs before merging. Open YouTube and search for recent coding videos."},
		{"english_keeps_what_i_mean", "What I mean is the model works.", "en", "What I mean is the model works."},
		{"english_keeps_had_had", "If he had had time, he would have helped.", "en", "If he had had time, he would have helped."},
		{"hinglish_self_correction", "Dinner kal, nahi wait, aaj rakhte hain", "hinglish", "Dinner aaj rakhte hain"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := CleanDisfluencies(tc.in, tc.lang)
			if got != tc.want {
				t.Fatalf("CleanDisfluencies(%q, %q) = %q, want %q", tc.in, tc.lang, got, tc.want)
			}
		})
	}

	// Arabic / Urdu script must NEVER pass as Hindi or English.
	if !hasUnexpectedArabic("تم کیسے ہو", "hi") {
		t.Fatal("expected Arabic/Urdu script in hi to fail guard")
	}
	if !hasScriptMismatch("تم کیسے ہو", "hi") {
		t.Fatal("expected Arabic/Urdu text tagged hi to trigger script mismatch")
	}
	if !hasScriptMismatch("Dinner me kee he", "hi") {
		t.Fatal("expected pure Latin text tagged hi to trigger script mismatch")
	}
	if hasScriptMismatch("तुम कैसे हो?", "hi") {
		t.Fatal("expected Devanagari text tagged hi to pass script check")
	}

	// Thai, Korean Hangul, and CJK must be rejected for en/hi and stripped when mixed.
	if !hasScriptMismatch("벌소 개새들.", "en") {
		t.Fatal("expected Korean Hangul tagged en to fail script check")
	}
	if !hasScriptMismatch("ก็ลีกเข้าสืบเท่", "hi") {
		t.Fatal("expected Thai script tagged hi to fail script check")
	}
	if got := stripDisallowedScriptTokens("तुम कैसे हो? ก็ลีกเข้าสืบเท่", []string{"en", "hi"}); got != "तुम कैसे हो?" {
		t.Fatalf("expected Thai tail stripped, got %q", got)
	}
	if got := stripDisallowedScriptTokens("तुम कैसे हो? कल तुम कैसे थे? 벌소 개새들.", []string{"en", "hi"}); got != "तुम कैसे हो? कल तुम कैसे थे?" {
		t.Fatalf("expected Hangul tail stripped, got %q", got)
	}
	if got := inferQwenAutoLang("ก็ลีกเข้าสืบเท่", []string{"en", "hi"}); got != "" {
		t.Fatalf("expected pure Thai to yield empty auto lang for [en hi], got %q", got)
	}
}

func TestTrimTrailingPartialEcho(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{
			in:   "Wait, pehle check kar lo ki docker container chal raha hai ya nahi. Pehle check kar lo ki docker",
			want: "Wait, pehle check kar lo ki docker container chal raha hai ya nahi.",
		},
		{
			in:   "आज मौसम अच्छा है। आज मौसम",
			want: "आज मौसम अच्छा है।",
		},
		{
			in:   "Go home. Stay safe.",
			want: "Go home. Stay safe.",
		},
	}
	for _, tc := range cases {
		if got := CleanDisfluencies(tc.in, "hinglish"); got != tc.want {
			t.Fatalf("CleanDisfluencies(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestSuppressAIEchoesWithAudioEvidence(t *testing.T) {
	// Single 1.1s speech burst: 8 words ("दिनर में क्या है? दिनर में क्या है?") cannot physically fit -> AI echo.
	shortBurst := append(make([]float32, SampleRate/10), synthTone(SampleRate*11/10, 0.2)...)
	shortBurst = append(shortBurst, make([]float32, SampleRate/10)...)
	if got := SuppressAIEchoes("दिनर में क्या है? दिनर में क्या है?", shortBurst, 30, 224); got != "दिनर में क्या है?" {
		t.Fatalf("expected 1.1s single-burst AI echo collapsed, got %q", got)
	}

	// Single 1.8s clip with 2 bursts ("तुम कैसे हो? कल तुम कैसे थे?" spoken once, AI duplicated first clause).
	twoBurst := append(make([]float32, SampleRate/10), synthTone(SampleRate*8/10, 0.2)...)
	twoBurst = append(twoBurst, make([]float32, SampleRate/4)...)
	twoBurst = append(twoBurst, synthTone(SampleRate*8/10, 0.2)...)
	if got := SuppressAIEchoes("तुम कैसे हो? तुम कैसे हो? कल तुम कैसे थे?", twoBurst, 40, 224); got != "तुम कैसे हो? कल तुम कैसे थे?" {
		t.Fatalf("expected AI inserted duplicate clause collapsed, got %q", got)
	}

	// Token-cap runaway loop (>= 85% of 512 tokens with 3+ repeats) collapses even on longer audio.
	longSpeech := make([]float32, 0, SampleRate*8)
	for i := 0; i < 4; i++ {
		longSpeech = append(longSpeech, synthTone(SampleRate*12/10, 0.2)...)
		longSpeech = append(longSpeech, make([]float32, SampleRate/2)...)
	}
	loopText := "दिनर में क्या है? दिनर में क्या है? दिनर में क्या है? दिनर में क्या है?"
	if got := SuppressAIEchoes(loopText, longSpeech, 480, 512); got != "दिनर में क्या है?" {
		t.Fatalf("expected near-cap greedy loop collapsed, got %q", got)
	}

	// Genuine 4x spoken repetition across 4 distinct bursts (4.8s active speech, normal token count) stays intact.
	if got := SuppressAIEchoes(loopText, longSpeech, 63, 512); got != loopText {
		t.Fatalf("expected genuine 4x spoken repetition preserved, got %q", got)
	}
}
