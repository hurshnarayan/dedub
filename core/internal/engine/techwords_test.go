package engine

import "testing"

func TestApplyTechWords(t *testing.T) {
	cases := []struct {
		name  string
		in    string
		lang  string
		vocab []string
		want  string
	}{
		{
			name: "spelled letters and brands",
			in:   "Push a p r to github for the a p i.",
			lang: "en",
			want: "Push a PR to GitHub for the API.",
		},
		{
			name: "dotted acronyms and plurals",
			in:   "The a.p.i. serves json and multiple apis cleanly.",
			lang: "en",
			want: "The API serves JSON and multiple APIs cleanly.",
		},
		{
			name: "spoken pairs",
			in:   "Run ci cd on mac os tomorrow.",
			lang: "en",
			want: "Run CI/CD on macOS tomorrow.",
		},
		{
			name: "ambiguous words protected unless spelled",
			in:   "Check ram and cd id os, then install npm and c p u.",
			lang: "en",
			want: "Check ram and cd id os, then install npm and CPU.",
		},
		{
			name:  "saved vocabulary overrides spelling",
			in:    "Send requests to the g r p c gateway.",
			lang:  "en",
			vocab: []string{"gRPC"},
			want:  "Send requests to the gRPC gateway.",
		},
		{
			name: "backticks and urls untouched",
			in:   "Run `github api` on https://example.com/api",
			lang: "en",
			want: "Run `github api` on https://example.com/api",
		},
		{
			name: "hinglish supported",
			in:   "github pe a p i push karo",
			lang: "hinglish",
			want: "GitHub pe API push karo",
		},
		{
			name: "spanish skipped",
			in:   "la api esta lista",
			lang: "es",
			want: "la api esta lista",
		},
		{
			name: "ml and infra tech terms",
			in:   "deploy pytorch and onnx on kubernetes with postgresql, graphql, grpc, swift ui, openai, and chat gpt",
			lang: "en",
			want: "deploy PyTorch and ONNX on Kubernetes with PostgreSQL, GraphQL, gRPC, SwiftUI, OpenAI, and ChatGPT",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ApplyTechWords(tc.in, tc.lang, tc.vocab); got != tc.want {
				t.Fatalf("ApplyTechWords(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}
