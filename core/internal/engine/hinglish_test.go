package engine

import "testing"

func TestTransliterateDevanagariToHinglish(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"dinner_kya_hai", "डिनर में क्या है?", "Dinner mein kya hai?"},
		{"dinr_kya_hai", "दिनर में क्या है?", "Dinner mein kya hai?"},
		{"tum_kaise_ho", "तुम कैसे हो?", "Tum kaise ho?"},
		{"kal_meeting", "कल सुबह 10 बजे मीटिंग है।", "Kal subah 10 baje meeting hai."},
		{"online_vowel_o", "ऑन कॉल है", "On call hai"},
		{"mixed_already_latin", "Check karo आज का code please", "Check karo aaj ka code please"},
		{"pure_latin_untouched", "What is for dinner today?", "What is for dinner today?"},
		{"schwa_syncope_natural", "कितनी बड़ी बात करनी होगी शायद थोड़ी देर में।", "Kitni badi baat karni hogi shayad thodi der mein."},
		{"mixed_tech_deploy", "आज production deploy करने से पहले pull request merge करनी है।", "Aaj production deploy karne se pehle pull request merge karni hai."},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := TransliterateDevanagariToHinglish(tc.in)
			if got != tc.want {
				t.Fatalf("TransliterateDevanagariToHinglish(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}
