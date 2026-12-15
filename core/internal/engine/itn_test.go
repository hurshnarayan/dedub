package engine

import "testing"

func TestApplyInverseTextNormNumbersUnitsAndDev(t *testing.T) {
	tests := []struct {
		name string
		in   string
		lang string
		want string
	}{
		{"mad60he_compound_tens", "MAD sixty HE.", "en", "MAD 60 HE."},
		{"multiword_cardinal", "There are two hundred fifty items and forty two tests.", "en", "There are 250 items and 42 tests."},
		{"hyphenated_compound_currency", "Send twenty-five dollars and check issue three hundred forty-two.", "en", "Send $25 and check issue 342."},
		{"units_and_percent", "Wait two hundred fifty milliseconds at twenty five percent or five gigabytes.", "en", "Wait 250 ms at 25% or 5 GB."},
		{"currencies", "It costs fifty dollars or three hundred rupees.", "en", "It costs $50 or ₹300."},
		{"times", "Meet at two thirty pm or three oh five am.", "en", "Meet at 2:30 pm or 3:05 am."},
		{"dev_tokens_and_email", "Edit main dot go on v zero dot eight and ping alice at example dot com.", "en", "Edit main.go on v0.8 and ping alice@example.com."},
		{"three_part_version_tld_and_decimal", "Upgrade v two dot one dot zero on dedub dot tech with latency three point five ms.", "en", "Upgrade v2.1.0 on dedub.tech with latency 3.5 ms."},
		{"dotted_email_and_at_domain", "Mail john dot doe at gmail dot com right now.", "en", "Mail john.doe@gmail.com right now."},
		{"fused_domain_email", "Send the invoice to harsh.narayan at hotmail.com asap.", "en", "Send the invoice to harsh.narayan@hotmail.com asap."},
		{"preserves_small_prose_numbers", "One day two people waited one second before leaving.", "en", "One day two people waited one second before leaving."},
		{"preserves_non_english", "आज पांच बजे मिलते हैं", "hi", "आज पांच बजे मिलते हैं"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := ApplyInverseTextNorm(tc.in, tc.lang)
			if got != tc.want {
				t.Fatalf("ApplyInverseTextNorm(%q, %q) = %q, want %q", tc.in, tc.lang, got, tc.want)
			}
		})
	}
}
