// Package engine implements dedub's two-pass transcription (ARCHITECTURE.md §2):
// a streaming Zipformer recognizer emits live partial text while the user
// speaks, and a best-model commit pass re-decodes the whole utterance on
// stop to produce the final text.
//
// Both recognizers come from sherpa-onnx (k2-fsa). On darwin the Go module
// bundles prebuilt dylibs, so no manual library vendoring is needed.
package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	sherpa "github.com/k2-fsa/sherpa-onnx-go/v2/sherpa_onnx"
)

// SampleRate is what both bundled models expect: 16kHz mono float32.
const SampleRate = 16000

// minCommitSamples is the smallest buffer the Whisper commit pass will
// decode: below it the feature frontend yields too few frames and the
// encoder segfaults in cgo (observed SIGSEGV at 64 samples, clean decode
// from 128 up). Shorter utterances commit empty text.
const minCommitSamples = 128

// trailingSilenceSamples pads the utterance with ~400ms of silence before
// the commit pass, so Whisper decodes audio that ends in a natural pause
// instead of one that cuts off mid-word.
const trailingSilenceSamples = SampleRate * 400 / 1000

// Transcriber owns both recognizer passes (and an optional CTC vocabulary
// spotter) for the lifetime of the process.
type Transcriber struct {
	modelsDir    string
	language     string
	online       *sherpa.OnlineRecognizer
	offline      *sherpa.OfflineRecognizer
	ctc          *sherpa.OfflineRecognizer
	stream       *sherpa.OnlineStream
	committed    string    // text finalized by endpoint rules within the utterance
	buf          []float32 // full utterance audio at SampleRate, for the commit pass
	vocab        *Vocabulary
	stripFillers bool
}

// New loads both recognizers from modelsDir using English defaults.
// Streaming models live in modelsDir/streaming, the commit model in
// modelsDir/whisper, and an optional CTC vocabulary model in modelsDir/ctc.
func New(modelsDir string) (*Transcriber, error) {
	return NewWithLanguage(modelsDir, "en")
}

// NewWithLanguage loads recognizers configured for a language tag (e.g. "en",
// "es", "pt", "hi", or "" for multilingual/code-switching auto-detect).
func NewWithLanguage(modelsDir, language string) (*Transcriber, error) {
	online, err := newOnline(filepath.Join(modelsDir, "streaming"))
	if err != nil {
		return nil, fmt.Errorf("streaming recognizer: %w", err)
	}
	offline, err := newOffline(filepath.Join(modelsDir, "whisper"), whisperLang(language))
	if err != nil {
		sherpa.DeleteOnlineRecognizer(online)
		return nil, fmt.Errorf("commit recognizer: %w", err)
	}
	ctc := tryNewCTC(filepath.Join(modelsDir, "ctc"))
	return &Transcriber{
		modelsDir:    modelsDir,
		language:     whisperLang(language),
		online:       online,
		offline:      offline,
		ctc:          ctc,
		stripFillers: true,
	}, nil
}

func whisperLang(lang string) string {
	l := strings.ToLower(strings.TrimSpace(lang))
	switch l {
	case "", "hinglish", "auto":
		return ""
	default:
		return l
	}
}

func newOnline(dir string) (*sherpa.OnlineRecognizer, error) {
	tokens, err := pickFile(dir, "tokens.txt")
	if err != nil {
		return nil, err
	}
	encoder, err := pickFile(dir, "encoder-*.onnx")
	if err != nil {
		return nil, err
	}
	decoder, err := pickFile(dir, "decoder-*.onnx")
	if err != nil {
		return nil, err
	}
	joiner, err := pickFile(dir, "joiner-*.onnx")
	if err != nil {
		return nil, err
	}
	cfg := sherpa.OnlineRecognizerConfig{
		FeatConfig: sherpa.FeatureConfig{SampleRate: SampleRate, FeatureDim: 80},
		ModelConfig: sherpa.OnlineModelConfig{
			Transducer: sherpa.OnlineTransducerModelConfig{
				Encoder: encoder,
				Decoder: decoder,
				Joiner:  joiner,
			},
			Tokens:     tokens,
			NumThreads: 2,
			Provider:   "cpu",
		},
		DecodingMethod: "greedy_search",
		EnableEndpoint: 1,
		// Endpoint rules: fire after 1.2s trailing silence, or 2.4s of
		// trailing silence within a 15s utterance.
		Rule1MinTrailingSilence: 1.2,
		Rule2MinTrailingSilence: 2.4,
		Rule3MinUtteranceLength: 15,
	}
	return sherpa.NewOnlineRecognizer(&cfg), nil
}

func newOffline(dir, language string) (*sherpa.OfflineRecognizer, error) {
	tokens, err := pickFile(dir, "*-tokens.txt")
	if err != nil {
		return nil, err
	}
	encoder, err := pickFile(dir, "*-encoder.onnx")
	if err != nil {
		return nil, err
	}
	decoder, err := pickFile(dir, "*-decoder.onnx")
	if err != nil {
		return nil, err
	}
	cfg := sherpa.OfflineRecognizerConfig{
		FeatConfig: sherpa.FeatureConfig{SampleRate: SampleRate, FeatureDim: 80},
		ModelConfig: sherpa.OfflineModelConfig{
			Whisper: sherpa.OfflineWhisperModelConfig{
				Encoder:  encoder,
				Decoder:  decoder,
				Language: language,
				Task:     "transcribe",
			},
			Tokens:     tokens,
			NumThreads: 2,
			Provider:   "cpu",
		},
		DecodingMethod: "greedy_search",
	}
	return sherpa.NewOfflineRecognizer(&cfg), nil
}

// tryNewCTC loads an optional second-pass CTC recognizer from modelsDir/ctc
// when present on disk (NeMo CTC or Zipformer CTC). Returns nil if absent.
func tryNewCTC(dir string) *sherpa.OfflineRecognizer {
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return nil
	}
	tokens, err := pickFile(dir, "*tokens.txt")
	if err != nil {
		return nil
	}
	model, err := pickFile(dir, "*.onnx")
	if err != nil {
		return nil
	}
	cfg := sherpa.OfflineRecognizerConfig{
		FeatConfig: sherpa.FeatureConfig{SampleRate: SampleRate, FeatureDim: 80},
		ModelConfig: sherpa.OfflineModelConfig{
			Tokens:     tokens,
			NumThreads: 2,
			Provider:   "cpu",
		},
		DecodingMethod: "greedy_search",
	}
	base := strings.ToLower(filepath.Base(model))
	if strings.Contains(base, "zipformer") {
		cfg.ModelConfig.ZipformerCtc = sherpa.OfflineZipformerCtcModelConfig{Model: model}
	} else {
		cfg.ModelConfig.NemoCTC = sherpa.OfflineNemoEncDecCtcModelConfig{Model: model}
	}
	return sherpa.NewOfflineRecognizer(&cfg)
}

// pickFile returns the first file in dir matching pattern, preferring the
// non-int8 variant when both exist.
func pickFile(dir, pattern string) (string, error) {
	matches, err := filepath.Glob(filepath.Join(dir, pattern))
	if err != nil {
		return "", fmt.Errorf("%s: %w", pattern, err)
	}
	if len(matches) == 0 {
		return "", fmt.Errorf("no file matching %q in %s (run `just models`?)", pattern, dir)
	}
	for _, m := range matches {
		if !strings.HasSuffix(m, ".int8.onnx") {
			return m, nil
		}
	}
	return matches[0], nil
}

// Begin starts a new utterance: a fresh online stream and an empty buffer.
func (t *Transcriber) Begin() {
	t.stream = sherpa.NewOnlineStream(t.online)
	t.committed = ""
	t.buf = t.buf[:0]
}

// Feed accepts one chunk of microphone audio captured at srcRate, buffers it,
// decodes it on the streaming recognizer, and returns the live partial text
// (endpoint-finalized segments plus the current segment).
func (t *Transcriber) Feed(samples []float32, srcRate int) string {
	if t.stream == nil {
		return ""
	}
	rs := Resample(samples, srcRate, SampleRate)
	t.buf = append(t.buf, rs...)
	t.stream.AcceptWaveform(SampleRate, rs)
	for t.online.IsReady(t.stream) {
		t.online.Decode(t.stream)
	}
	if t.online.IsEndpoint(t.stream) {
		t.committed = strings.TrimSpace(t.committed + " " + t.online.GetResult(t.stream).Text)
		t.online.Reset(t.stream)
	}
	return strings.TrimSpace(t.committed + " " + t.online.GetResult(t.stream).Text)
}

// SetStripFillers enables or disables verbal filler removal on commit.
func (t *Transcriber) SetStripFillers(enabled bool) {
	t.stripFillers = enabled
}

// SetVocabulary updates the active boosting dictionary (pass nil/empty to clear).
func (t *Transcriber) SetVocabulary(words []string) {
	if len(words) == 0 {
		t.vocab = nil
		return
	}
	t.vocab = NewVocabulary(words)
}

// SetLanguage switches the Whisper commit recognizer language if changed.
func (t *Transcriber) SetLanguage(language string) error {
	target := whisperLang(language)
	if target == t.language && t.offline != nil {
		return nil
	}
	next, err := newOffline(filepath.Join(t.modelsDir, "whisper"), target)
	if err != nil {
		return err
	}
	if t.offline != nil {
		sherpa.DeleteOfflineRecognizer(t.offline)
	}
	t.offline = next
	t.language = target
	return nil
}

// Stop runs the commit pass: the best model re-decodes the whole utterance,
// with ~400ms of silence padded onto the end, runs an optional CTC pass when
// vocabulary words are active, strips filler words, and applies vocabulary
// normalization. Call after Begin, once per utterance.
func (t *Transcriber) Stop() string {
	t.stream = nil
	t.committed = ""
	buf := t.buf
	t.buf = t.buf[:0]
	if len(buf) < minCommitSamples {
		return ""
	}
	padded := make([]float32, len(buf)+trailingSilenceSamples)
	copy(padded, buf)
	s := sherpa.NewOfflineStream(t.offline)
	defer sherpa.DeleteOfflineStream(s)
	s.AcceptWaveform(SampleRate, padded)
	t.offline.Decode(s)
	text := s.GetResult().Text
	if t.stripFillers {
		text = StripFillers(text)
	}
	text = strings.TrimSpace(text)

	var ctcHint string
	if t.ctc != nil && t.vocab != nil && len(t.vocab.Words()) > 0 {
		cs := sherpa.NewOfflineStream(t.ctc)
		cs.AcceptWaveform(SampleRate, padded)
		t.ctc.Decode(cs)
		ctcHint = cs.GetResult().Text
		sherpa.DeleteOfflineStream(cs)
	}
	if t.vocab != nil {
		text = t.vocab.Apply(text, ctcHint)
	}
	return strings.TrimSpace(text)
}

// Close releases all recognizers.
func (t *Transcriber) Close() {
	if t.online != nil {
		sherpa.DeleteOnlineRecognizer(t.online)
		t.online = nil
	}
	if t.offline != nil {
		sherpa.DeleteOfflineRecognizer(t.offline)
		t.offline = nil
	}
	if t.ctc != nil {
		sherpa.DeleteOfflineRecognizer(t.ctc)
		t.ctc = nil
	}
}

// Resample converts samples from srcRate to dstRate with linear
// interpolation. Fine for speech features; exact filters are not needed.
func Resample(samples []float32, srcRate, dstRate int) []float32 {
	if srcRate <= 0 || srcRate == dstRate || len(samples) == 0 {
		return samples
	}
	ratio := float64(srcRate) / float64(dstRate)
	n := int(float64(len(samples)) / ratio)
	if n <= 0 {
		return nil
	}
	out := make([]float32, n)
	for i := range out {
		pos := float64(i) * ratio
		idx := int(pos)
		if idx >= len(samples)-1 {
			out[i] = samples[len(samples)-1]
			continue
		}
		frac := float32(pos - float64(idx))
		out[i] = samples[idx]*(1-frac) + samples[idx+1]*frac
	}
	return out
}