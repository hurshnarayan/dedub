package engine

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	sherpa "github.com/k2-fsa/sherpa-onnx-go/v2/sherpa_onnx"
)

func TestPaddedOfflineAudioClearsPreviousSamples(t *testing.T) {
	tr := &Transcriber{}
	first := tr.paddedOfflineAudio(synthTone(trailingSilenceSamples, 0.5), 0)
	second := tr.paddedOfflineAudio([]float32{0.25, -0.5}, 2)
	if &first[0] != &second[0] {
		t.Fatal("shorter input allocated a new audio buffer")
	}
	want := make([]float32, 4+trailingSilenceSamples)
	copy(want[2:], []float32{0.25, -0.5})
	if !slices.Equal(second, want) {
		t.Fatal("offline padding retained samples from the previous decode")
	}
}

func TestQwenTokenLimitRejectsIncompleteCommit(t *testing.T) {
	result := &sherpa.OfflineRecognizerResult{
		Text:   "language Hindi<asr_text>आज मौसम अच्छा है",
		Tokens: make([]string, qwenMaxNewTokens),
	}
	if got := qwenTranscript(result, false); got != "" {
		t.Fatalf("token-limited output was accepted as final: %q", got)
	}
	if got := qwenTranscript(result, true); got != "आज मौसम अच्छा है" {
		t.Fatalf("preview text = %q", got)
	}
	result.Tokens = result.Tokens[:qwenMaxNewTokens-1]
	if got := qwenTranscript(result, false); got != "आज मौसम अच्छा है" {
		t.Fatalf("completed transcript = %q", got)
	}
}

func TestOnlineStreamLifetime(t *testing.T) {
	dir := filepath.Join("..", "..", "..", "models", "streaming")
	if _, err := os.Stat(dir); os.IsNotExist(err) {
		t.Skip("streaming model is unavailable")
	}
	online, err := newOnline(dir, 2)
	if err != nil {
		t.Fatal(err)
	}
	tr := &Transcriber{online: online, packLanguage: "en", autoLang: NewAutoLanguageTracker(nil)}
	t.Cleanup(tr.Close)

	// The binding clears impl after it destroys the native stream. Keep the Go
	// wrapper alive to distinguish native deletion from dropping tr.stream.
	requireReleased := func(stream *sherpa.OnlineStream) {
		t.Helper()
		if stream == nil || !reflect.ValueOf(stream).Elem().FieldByName("impl").IsNil() {
			t.Fatal("native stream was not released")
		}
	}

	tr.Begin()
	first := tr.stream
	tr.Begin()
	requireReleased(first)

	second := tr.stream
	tr.Feed(make([]float32, 320), SampleRate)
	tr.Stop()
	requireReleased(second)
	tr.Stop()

	tr.Begin()
	third := tr.stream
	tr.SetSessionVocabulary([]string{"local session term"})
	tr.Cancel()
	requireReleased(third)
	if tr.Feed([]float32{0.1, 0.2}, SampleRate) != "" || len(tr.sessionWords) != 0 {
		t.Fatal("cancelled session accepted audio or kept its vocabulary")
	}
	tr.Cancel()

	tr.Begin()
	last := tr.stream
	tr.Close()
	requireReleased(last)
	tr.Close()
}

func TestReconfigureModelsWithPendingPreview(t *testing.T) {
	models := filepath.Join("..", "..", "..", "models")
	if _, err := os.Stat(filepath.Join(models, "qwen3-asr")); os.IsNotExist(err) {
		t.Skip("Qwen model is unavailable")
	}
	tr, err := New(models)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tr.Close)
	if tr.parakeet != nil && (tr.qwen3.attempted || tr.qwen3Hi.attempted) {
		t.Fatal("English with Parakeet loaded a Qwen fallback")
	}
	if tr.slidAttempted {
		t.Fatal("English loaded a language identification fallback")
	}
	if err := tr.SetLanguage("hi"); err != nil {
		t.Fatal(err)
	}
	if tr.qwen3.dir != "" && tr.qwen3.rec == nil || tr.qwen3Hi.dir != "" && tr.qwen3Hi.rec == nil {
		t.Fatal("selecting Hindi did not warm the installed Qwen models")
	}
	samples, rate := loadTestWAVPCM16(t, filepath.Join("..", "..", "..", "tests", "hi", "dictation-01.wav"))
	tr.Begin()
	tr.Feed(samples, rate)

	tr.SetSessionVocabulary([]string{"Qwen"})
	tr.SetStripFillers(false)
	if err := tr.SetModelQuality("compact"); err != nil {
		t.Fatal(err)
	}
	tr.Cancel()
	if err := tr.SetModelQuality("auto"); err != nil {
		t.Fatal(err)
	}
	text, lang := runAutoClip(tr, samples, rate)
	if !containsDevanagari(text) || lang != "hi" {
		t.Fatalf("expected a Hindi recording after a model change, got %q (%s)", text, lang)
	}
	if tr.parakeet != nil {
		tr.SetAllowedLanguages([]string{"en", "es"})
		if err := tr.SetLanguage("auto"); err != nil {
			t.Fatal(err)
		}
		if tr.slid == nil {
			t.Fatal("selecting European-only Auto did not warm language identification")
		}
	}
}
