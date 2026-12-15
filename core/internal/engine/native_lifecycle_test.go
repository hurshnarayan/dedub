package engine

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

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

func TestCancelledOptionalModelLoadKeepsRecognizerForNextSession(t *testing.T) {
	model := optionalOfflineModel{dir: "available"}
	preview := &liveSession{notify: make(chan struct{})}
	started := make(chan struct{})
	finish := make(chan struct{})
	loaded := make(chan *sherpa.OfflineRecognizer, 1)
	rec := &sherpa.OfflineRecognizer{}
	go func() {
		loaded <- model.load(1, func(string, int) *sherpa.OfflineRecognizer {
			close(started)
			<-finish
			return rec
		}, preview)
	}()
	<-started
	preview.stopPending()
	close(finish)
	if got := <-loaded; got != nil {
		t.Fatal("cancelled preview received a decoder after model initialization")
	}
	if got := model.load(1, nil, nil); got != rec {
		t.Fatal("later session could not reuse the initialized recognizer")
	}
	var fallback optionalOfflineModel
	fallback.dir = "available"
	if fallback.load(1, nil, preview) != nil || fallback.attempted {
		t.Fatal("cancelled preview initialized an additional fallback")
	}
}

func TestMissingStreamingModelPreservesCurrentPackAndAllowedLanguages(t *testing.T) {
	tr := &Transcriber{
		modelsDir:    t.TempDir(),
		packLanguage: "auto",
		autoLang:     NewAutoLanguageTracker([]string{"en", "hi"}),
	}
	if err := tr.SetLanguage("en"); err == nil || tr.packLanguage != "auto" {
		t.Fatal("failed streaming model load replaced the current pack")
	}
	if err := tr.SetAllowedLanguages([]string{"en", "es"}); err == nil || !slices.Equal(tr.autoLang.Allowed(), []string{"en", "hi"}) {
		t.Fatal("failed streaming model load replaced the current Auto languages")
	}
}

func TestHinglishLaunchWarmsEnglishFallbackAndDefersStreaming(t *testing.T) {
	models := filepath.Join("..", "..", "..", "models")
	if ResolveParakeetDir(models, "auto", DetectHardware()) == "" {
		t.Skip("Parakeet model is unavailable on this host")
	}
	tr, err := NewWithLanguage(models, "hinglish")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tr.Close)
	if tr.parakeet.rec == nil || tr.online != nil || tr.whisper.rec != nil || (tr.qwen3Hi.rec != nil && tr.qwen3.rec != nil) {
		t.Fatalf("Hinglish should warm Parakeet + one Qwen model and defer streaming/Whisper (parakeet=%v online=%v whisper=%v qwen06=%v qwen17=%v)",
			tr.parakeet.rec != nil, tr.online != nil, tr.whisper.rec != nil, tr.qwen3.rec != nil, tr.qwen3Hi.rec != nil)
	}
	tr.Begin()
	if tr.stream != nil {
		t.Fatal("Hinglish allocated a Zipformer stream")
	}
	tr.Cancel()

	// Exercise the same English decoder the last Hinglish fallback uses.
	samples, rate := loadTestWAVPCM16(t, filepath.Join("..", "..", "..", "tests", "auto", "01_en_us_dinner.wav"))
	samples = Resample(samples, rate, SampleRate)
	first := time.Now()
	text, ok := tr.tryParakeet(samples, "en", nil)
	firstElapsed := time.Since(first)
	if !ok || text == "" || tr.parakeet.rec == nil {
		t.Fatal("the deferred English fallback did not decode")
	}
	loaded := tr.parakeet.rec
	warm := time.Now()
	if again, ok := tr.tryParakeet(samples, "en", nil); !ok || again != text || tr.parakeet.rec != loaded {
		t.Fatal("the repeated fallback did not reuse the recognizer and transcript")
	}
	t.Logf("English fallback first=%s repeated=%s", firstElapsed, time.Since(warm))
	if err := tr.SetLanguage("en"); err != nil {
		t.Fatal(err)
	}
	tr.Begin()
	if tr.online == nil || tr.stream == nil || tr.parakeet.rec != loaded {
		t.Fatal("switching to English did not activate streaming and reuse Parakeet")
	}
}

func TestEuropeanAutoLaunchDefersLargeQwen(t *testing.T) {
	models := filepath.Join("..", "..", "..", "models")
	if ResolveQwen3HiDir(models, "auto", DetectHardware()) == "" {
		t.Skip("large Qwen model is unavailable on this host")
	}
	tr, err := NewWithQualityAndThreads(models, "auto", "auto", 0, []string{"en", "es"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tr.Close)
	if tr.qwen3Hi.attempted || tr.qwen3.attempted || tr.whisper.attempted || tr.slid == nil {
		t.Fatal("European Auto should warm SLID and leave Qwen and Whisper models unloaded")
	}
	samples, rate := loadTestWAVPCM16(t, filepath.Join("..", "..", "..", "tests", "auto", "01_en_us_dinner.wav"))
	samples = Resample(samples, rate, SampleRate)
	for i := 0; i < 3; i++ {
		if lang := tr.detectSpokenLanguage(samples, nil); lang != "en" {
			t.Fatalf("SLID run %d detected %q, want English", i+1, lang)
		}
	}
	if err := tr.SetAllowedLanguages([]string{"en", "hi"}); err != nil {
		t.Fatal(err)
	}
	if tr.qwen3.rec == nil || tr.qwen3Hi.rec != nil {
		t.Fatal("switching Auto to [en, hi] should warm Qwen3-0.6B and defer Qwen3-1.7B until Hindi speech")
	}
	hiProbe, hiProbeRate := loadTestWAVPCM16(t, filepath.Join("..", "..", "..", "tests", "hi", "dictation-01.wav"))
	gotProbe, probeLang := runAutoClip(tr, hiProbe, hiProbeRate)
	if !containsDevanagari(gotProbe) || probeLang != "hi" {
		t.Fatalf("expected Hindi in Auto [en, hi], got %q (%s)", gotProbe, probeLang)
	}
	loaded := tr.qwen3Hi.rec
	if loaded == nil {
		t.Fatal("speaking Hindi in Auto [en, hi] did not load large Qwen on demand")
	}
	if err := tr.SetAllowedLanguages([]string{"en", "hi"}); err != nil {
		t.Fatal(err)
	}
	if tr.qwen3Hi.rec != loaded {
		t.Fatal("reapplying Auto settings replaced a loaded model")
	}
	if err := tr.SetLanguage("en"); err != nil {
		t.Fatal(err)
	}
	if tr.qwen3Hi.rec != nil || tr.qwen3.rec != nil || tr.slid != nil {
		t.Fatal("switching to fixed English did not unload heavy Hindi/SLID models")
	}
	if err := tr.SetLanguage("hi"); err != nil {
		t.Fatal(err)
	}
	if tr.qwen3Hi.rec == nil && tr.qwen3.rec == nil {
		t.Fatal("switching back to Hindi did not reload the active Qwen model")
	}
	hiSamples, hiRate := loadTestWAVPCM16(t, filepath.Join("..", "..", "..", "tests", "hi", "dictation-01.wav"))
	gotHi, _ := runAutoClip(tr, hiSamples, hiRate)
	if !containsDevanagari(gotHi) {
		t.Fatalf("expected Hindi after reload, got %q", gotHi)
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
	if tr.parakeet.rec != nil && (tr.qwen3.attempted || tr.qwen3Hi.attempted) {
		t.Fatal("English with Parakeet loaded a Qwen fallback")
	}
	if tr.slidAttempted {
		t.Fatal("English loaded a language identification fallback")
	}
	if err := tr.SetLanguage("hi"); err != nil {
		t.Fatal(err)
	}
	if tr.qwen3Hi.dir != "" && tr.qwen3Hi.rec == nil {
		t.Fatal("selecting Hindi did not warm Qwen3-1.7B")
	}
	if tr.qwen3Hi.dir == "" && tr.qwen3.dir != "" && tr.qwen3.rec == nil {
		t.Fatal("selecting Hindi did not warm fallback Qwen3-0.6B")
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
	if tr.parakeet.rec != nil {
		if err := tr.SetAllowedLanguages([]string{"en", "es"}); err != nil {
			t.Fatal(err)
		}
		if err := tr.SetLanguage("auto"); err != nil {
			t.Fatal(err)
		}
		if tr.slid == nil {
			t.Fatal("selecting European-only Auto did not warm language identification")
		}
	}
}

func TestIdleUnloadReleasesHeavyModelsAndBeginRewarms(t *testing.T) {
	models := filepath.Join("..", "..", "..", "models")
	if ResolveParakeetDir(models, "auto", DetectHardware()) == "" {
		t.Skip("Parakeet model unavailable")
	}
	tr, err := New(models)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tr.Close)
	if tr.parakeet.rec == nil || tr.whisper.rec != nil || tr.online == nil {
		t.Fatalf("expected English launch to warm Parakeet+online and defer Whisper (parakeet=%v whisper=%v online=%v)",
			tr.parakeet.rec != nil, tr.whisper.rec != nil, tr.online != nil)
	}

	// Light idle unload frees heavy offline models while keeping streaming online preview hot.
	tr.UnloadIdle(false)
	if tr.parakeet.rec != nil || tr.whisper.rec != nil || tr.online == nil {
		t.Fatalf("light idle unload did not release offline models while keeping online preview (parakeet=%v online=%v)",
			tr.parakeet.rec != nil, tr.online != nil)
	}

	// Deep idle unload also releases online recognizer; Begin() rewarms synchronously/async without losing audio.
	tr.UnloadIdle(true)
	if tr.online != nil {
		t.Fatal("deep idle unload did not release online recognizer")
	}

	samples, rate := loadTestWAVPCM16(t, filepath.Join("..", "..", "..", "tests", "en", "0.wav"))
	got, _ := runAutoClip(tr, samples, rate)
	if !strings.Contains(strings.ToLower(got), "yellow lamps") {
		t.Fatalf("post-idle dictation dropped or corrupted speech: %q", got)
	}
	if tr.parakeet.rec == nil || tr.online == nil {
		t.Fatal("Begin/Stop did not rewarm primary English models after deep idle unload")
	}

	// Real timer expiry triggers idle unload safely when inactive.
	tr.SetIdleUnloadDelays(25*time.Millisecond, 60*time.Millisecond)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		tr.offlineMu.Lock()
		parakeetNil := tr.parakeet.rec == nil
		tr.offlineMu.Unlock()
		tr.onlineMu.Lock()
		onlineNil := tr.online == nil
		tr.onlineMu.Unlock()
		if parakeetNil && onlineNil {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatal("inactivity timers did not unload idle models within deadline")
}
