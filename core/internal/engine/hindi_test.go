package engine

import "testing"

func TestNormalizeHindiRestoresAnusvaraAndGrammar(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "feminine plural anusvara and copula",
			in:   "उसकी बाते और पुरानी याते आज भी याद आती है.",
			want: "उसकी बातें और पुरानी यादें आज भी याद आती हैं।",
		},
		{
			name: "plural verb agreement and first person hu",
			in:   "लोग मिलते है और मैं अभी जा रहा हूं.",
			want: "लोग मिलते हैं और मैं अभी जा रहा हूँ।",
		},
		{
			name: "feminine plural गई -> गईं agreement",
			in:   "तेरी यादे रह गई.",
			want: "तेरी यादें रह गईं।",
		},
		{
			name: "detached BPE future suffix rejoin",
			in:   "अब तुझे सोच उंगा नहीं.",
			want: "अब तुझे सोचूँगा नहीं।",
		},
		{
			name: "preserve valid singular ke chalte hai",
			in:   "बारिश के चलते काम रुका है.",
			want: "बारिश के चलते काम रुका है।",
		},
		{
			name: "preserve reduplicated Hindi phrases through CleanDisfluencies",
			in:   CleanDisfluencies("हम कभी कभी धीरे धीरे साथ साथ चलते हैं", "hi"),
			want: "हम कभी कभी धीरे धीरे साथ साथ चलते हैं",
		},
		{
			name: "normalize chandrabindu oblique plural and fem",
			in:   "मैं घर जाऊं ढूंढता रहूं और आएंगे लोग किताबो में नहीं बाते पता थी.",
			want: "मैं घर जाऊँ ढूँढता रहूँ और आएँगे लोग किताबों में नहीं बातें पता थीं।",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := NormalizeHindi(tc.in); got != tc.want {
				t.Fatalf("NormalizeHindi(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}
