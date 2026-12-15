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
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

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

const qwenMaxNewTokens = 512

// Transcriber owns the recognizers for the lifetime of the process. Its caller
// serializes session and configuration changes. The preview and chunk workers
// take their own snapshots of settings and share the locked offline decoders.
type Transcriber struct {
	modelsDir     string
	whisperDir    string
	hw            HardwareProfile
	qualityMode   string
	language      string
	packLanguage  string
	recordingPack string
	autoLang      *AutoLanguageTracker
	online        *sherpa.OnlineRecognizer
	native        *nativeThread
	offlineMu     sync.Mutex
	offlineAudio  []float32 // reusable padded input, owned by offlineMu
	offline       *sherpa.OfflineRecognizer
	parakeet      optionalOfflineModel
	qwen3         optionalOfflineModel
	qwen3Hi       optionalOfflineModel
	ctc           *sherpa.OfflineRecognizer
	slidMu        sync.Mutex
	slid          *nativeSLID
	slidAttempted bool
	vad           *SpeechDetector
	stream        *sherpa.OnlineStream
	closed        bool
	committed     string    // text finalized by endpoint rules within the utterance
	buf           []float32 // full utterance audio at SampleRate, for commit/seam passes
	chunks        *chunkSession
	live          *liveSession
	sessionLang   string
	sessionFell   bool
	vocab         *Vocabulary
	sessionWords  []string
	mergedVocab   atomic.Pointer[Vocabulary]
	stripFillers  atomic.Bool
	metrics       atomic.Pointer[metricsCollector]
	lastRawText   string
}

const (
	livePreviewMinSamples      = SampleRate * 8 / 10  // 800ms before first non-English/Auto preview
	livePreviewStepSamples     = SampleRate * 12 / 10 // re-decode tail every ~1.2s of new speech
	livePreviewMaxWindowSample = SampleRate * 12      // cap live tail preview window at 12s
	lidPrefixMaxSamples        = SampleRate * 4       // use up to 4s of speech for language ID
)

type liveSession struct {
	mu           sync.Mutex
	closed       atomic.Bool
	pending      []float32
	pendingStart int
	hasPending   bool
	lastTrigLen  int
	notify       chan struct{}
	wg           sync.WaitGroup
	tailText     string
	tailStart    int
	detectedLang string
	fellBack     bool
}

type chunkJob struct {
	index   int
	start   int
	end     int
	samples []float32
}

type chunkResult struct {
	index    int
	start    int
	end      int
	text     string
	lang     string
	fellBack bool
	unheard  bool
}

type chunkSession struct {
	segmenter   *PauseSegmenter
	sealedEnd   int
	pendingCuts []int
	nextIndex   int
	jobs        chan chunkJob
	inFlight    atomic.Int32
	cancelled   atomic.Bool
	mu          sync.Mutex
	results     []chunkResult
	closed      bool
	wg          sync.WaitGroup
}

// New loads the English defaults from modelsDir.
func New(modelsDir string) (*Transcriber, error) {
	return NewWithLanguage(modelsDir, "en")
}

// NewWithLanguage loads recognizers configured for a language tag (e.g. "en",
// "es", "pt", "hi", "hinglish", or "auto").
func NewWithLanguage(modelsDir, language string) (*Transcriber, error) {
	return NewWithQuality(modelsDir, language, "auto")
}

// NewWithQuality loads the requested model tier directly at startup.
func NewWithQuality(modelsDir, language, qualityMode string) (*Transcriber, error) {
	return NewWithQualityAndThreads(modelsDir, language, qualityMode, 0, nil)
}

// NewWithQualityAndThreads loads the requested model tier with an optional
// thread-count override (threadsOverride > 0) for controlled benchmarking.
func NewWithQualityAndThreads(modelsDir, language, qualityMode string, threadsOverride int, allowedLanguages []string) (*Transcriber, error) {
	hw := DetectHardware()
	if threadsOverride > 0 {
		if threadsOverride > 16 {
			threadsOverride = 16
		}
		hw.Threads = threadsOverride
	}
	qualityMode = NormalizeQualityMode(qualityMode)
	whisperDir := ResolveWhisperDir(modelsDir, qualityMode, hw)
	t := &Transcriber{
		modelsDir:    modelsDir,
		whisperDir:   whisperDir,
		hw:           hw,
		qualityMode:  qualityMode,
		language:     whisperLang(language),
		packLanguage: language,
		autoLang:     NewAutoLanguageTracker(allowedLanguages),
		native:       newNativeThread(),
		parakeet:     optionalOfflineModel{dir: ResolveParakeetDir(modelsDir, qualityMode, hw)},
		qwen3:        optionalOfflineModel{dir: ResolveQwen3Dir(modelsDir, qualityMode, hw)},
		qwen3Hi:      optionalOfflineModel{dir: ResolveQwen3HiDir(modelsDir, qualityMode, hw)},
	}
	if err := t.warmOnlineForPack(language, t.autoLang.Allowed()); err != nil {
		t.native.close()
		return nil, err
	}
	var offline *sherpa.OfflineRecognizer
	var err error
	t.native.do(func() {
		offline, err = newOffline(whisperDir, hw.Threads)
	})
	if err != nil {
		if t.online != nil {
			sherpa.DeleteOnlineRecognizer(t.online)
		}
		t.native.close()
		return nil, fmt.Errorf("commit recognizer: %w", err)
	}
	t.offline = offline
	t.native.do(func() {
		t.ctc = tryNewCTC(filepath.Join(modelsDir, "ctc"), hw.Threads)
	})
	t.vad = tryNewSpeechDetector(modelsDir)
	t.warmPackModels()
	t.stripFillers.Store(true)
	return t, nil
}

func needsEnglishStreaming(pack string, allowed []string) bool {
	pack = strings.TrimSpace(pack)
	return strings.EqualFold(pack, "en") || strings.EqualFold(pack, "auto") && AllParakeetEuropean(allowed)
}

func (t *Transcriber) warmOnlineForPack(pack string, allowed []string) error {
	if t.closed {
		return fmt.Errorf("transcriber is closed")
	}
	needsStreaming := needsEnglishStreaming(pack, allowed)
	if !needsStreaming {
		if t.online != nil && t.chunks == nil && t.stream == nil {
			sherpa.DeleteOnlineRecognizer(t.online)
			t.online = nil
		}
		return nil
	}
	if t.online != nil {
		return nil
	}
	online, err := newOnline(filepath.Join(t.modelsDir, "streaming"), t.hw.Threads)
	if err != nil {
		return fmt.Errorf("streaming recognizer: %w", err)
	}
	t.online = online
	return nil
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

func newOnline(dir string, threads int) (*sherpa.OnlineRecognizer, error) {
	if threads < 2 {
		threads = 2
	}
	if threads > 4 {
		threads = 4
	}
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
			NumThreads: threads,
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
	recognizer := sherpa.NewOnlineRecognizer(&cfg)
	if recognizer == nil {
		return nil, fmt.Errorf("could not load online recognizer from %s", dir)
	}
	return recognizer, nil
}

func newOffline(dir string, threads int) (*sherpa.OfflineRecognizer, error) {
	if threads < 2 {
		threads = 2
	}
	tokens, err := pickFile(dir, "*tokens.txt")
	if err != nil {
		return nil, err
	}
	encoder, err := pickFile(dir, "*encoder*.onnx")
	if err != nil {
		return nil, err
	}
	decoder, err := pickFile(dir, "*decoder*.onnx")
	if err != nil {
		return nil, err
	}
	cfg := sherpa.OfflineRecognizerConfig{
		FeatConfig: sherpa.FeatureConfig{SampleRate: SampleRate, FeatureDim: 80},
		ModelConfig: sherpa.OfflineModelConfig{
			Whisper: sherpa.OfflineWhisperModelConfig{
				Encoder:  encoder,
				Decoder:  decoder,
				Language: "",
				Task:     "transcribe",
			},
			Tokens:     tokens,
			NumThreads: threads,
			Provider:   "cpu",
		},
		DecodingMethod: "greedy_search",
	}
	recognizer := sherpa.NewOfflineRecognizer(&cfg)
	if recognizer == nil {
		return nil, fmt.Errorf("could not load offline recognizer from %s", dir)
	}
	return recognizer, nil
}

func tryNewParakeet(dir string, threads int) *sherpa.OfflineRecognizer {
	if dir == "" {
		return nil
	}
	if threads < 2 {
		threads = 2
	}
	tokens, err := pickFile(dir, "tokens.txt")
	if err != nil {
		return nil
	}
	encoder, err := pickFile(dir, "encoder*.onnx")
	if err != nil {
		return nil
	}
	decoder, err := pickFile(dir, "decoder*.onnx")
	if err != nil {
		return nil
	}
	joiner, err := pickFile(dir, "joiner*.onnx")
	if err != nil {
		return nil
	}
	cfg := sherpa.OfflineRecognizerConfig{
		FeatConfig: sherpa.FeatureConfig{SampleRate: SampleRate, FeatureDim: 80},
		ModelConfig: sherpa.OfflineModelConfig{
			Transducer: sherpa.OfflineTransducerModelConfig{
				Encoder: encoder,
				Decoder: decoder,
				Joiner:  joiner,
			},
			Tokens:     tokens,
			NumThreads: threads,
			Provider:   "cpu",
			ModelType:  "nemo_transducer",
		},
		DecodingMethod: "greedy_search",
	}
	return sherpa.NewOfflineRecognizer(&cfg)
}

// optionalOfflineModel remembers a recognizer's load result for the current
// model directory. Access is serialized by Transcriber.offlineMu.
type optionalOfflineModel struct {
	dir       string
	attempted bool
	rec       *sherpa.OfflineRecognizer
}

func (m *optionalOfflineModel) available() bool {
	return m.dir != "" && (!m.attempted || m.rec != nil)
}

func (m *optionalOfflineModel) load(threads int, open func(string, int) *sherpa.OfflineRecognizer, preview *liveSession) *sherpa.OfflineRecognizer {
	return m.loadOn(nil, threads, open, preview)
}

func (m *optionalOfflineModel) loadOn(native *nativeThread, threads int, open func(string, int) *sherpa.OfflineRecognizer, preview *liveSession) *sherpa.OfflineRecognizer {
	if preview.stopped() {
		return nil
	}
	if m.dir != "" && !m.attempted {
		m.attempted = true
		native.do(func() {
			m.rec = open(m.dir, threads)
		})
	}
	if preview.stopped() {
		return nil
	}
	return m.rec
}

func (m *optionalOfflineModel) unloadOn(native *nativeThread) {
	if m.rec != nil {
		rec := m.rec
		native.do(func() {
			sherpa.DeleteOfflineRecognizer(rec)
		})
	}
	m.rec = nil
	m.attempted = false
}

func (m *optionalOfflineModel) setDirOn(native *nativeThread, dir string) {
	if m.dir == dir {
		return
	}
	m.unloadOn(native)
	*m = optionalOfflineModel{dir: dir}
}

func (t *Transcriber) unloadSLID() {
	t.slidMu.Lock()
	if t.slid != nil {
		slid := t.slid
		t.native.do(func() {
			slid.close()
		})
		t.slid = nil
	}
	t.slidAttempted = false
	t.slidMu.Unlock()
}

// Warm primary and preview models before acknowledging a pack change. Fallback
// models remain available and load on their first decode, while models outside
// the active route are released safely.
func (t *Transcriber) warmPackModels() {
	pack := NormalizeLanguageCode(t.packLanguage)
	if strings.EqualFold(strings.TrimSpace(t.packLanguage), "auto") {
		allowed := t.autoLang.Allowed()
		if len(allowed) == 1 {
			pack = allowed[0]
		} else {
			if len(allowed) == 0 || slices.ContainsFunc(allowed, IsParakeetEuropean) || slicesContains(allowed, "hinglish") {
				t.parakeet.loadOn(t.native, t.hw.Threads, tryNewParakeet, nil)
			}
			if t.parakeet.rec != nil && AllParakeetEuropean(allowed) {
				t.qwen3Hi.unloadOn(t.native)
				t.qwen3.unloadOn(t.native)
				t.slidMu.Lock()
				t.loadSLID()
				t.slidMu.Unlock()
				return
			}
			t.qwen3.loadOn(t.native, t.hw.Threads, tryNewQwen3, nil)
			if len(allowed) == 0 || slicesContains(allowed, "hi") || slicesContains(allowed, "hinglish") {
				t.qwen3Hi.loadOn(t.native, t.hw.Threads, tryNewQwen3, nil)
			} else {
				t.qwen3Hi.unloadOn(t.native)
			}
			return
		}
	}
	if IsParakeetEuropean(pack) || pack == "hinglish" {
		t.parakeet.loadOn(t.native, t.hw.Threads, tryNewParakeet, nil)
	}
	switch pack {
	case "hi":
		t.qwen3.loadOn(t.native, t.hw.Threads, tryNewQwen3, nil)
		t.qwen3Hi.loadOn(t.native, t.hw.Threads, tryNewQwen3, nil)
		t.unloadSLID()
	case "hinglish":
		t.qwen3.loadOn(t.native, t.hw.Threads, tryNewQwen3, nil)
		if !strings.Contains(filepath.Base(t.whisperDir), "turbo") {
			t.qwen3Hi.loadOn(t.native, t.hw.Threads, tryNewQwen3, nil)
		}
	case "en":
		t.unloadSLID()
		if t.parakeet.rec == nil {
			t.qwen3.loadOn(t.native, t.hw.Threads, tryNewQwen3, nil)
		} else {
			t.qwen3Hi.unloadOn(t.native)
			t.qwen3.unloadOn(t.native)
		}
	default:
		if IsParakeetEuropean(pack) && t.parakeet.rec != nil {
			t.qwen3Hi.unloadOn(t.native)
			t.qwen3.unloadOn(t.native)
		}
	}
}

func tryNewQwen3(dir string, threads int) *sherpa.OfflineRecognizer {
	if dir == "" {
		return nil
	}
	if threads < 2 {
		threads = 2
	}
	conv, err := pickFile(dir, "conv_frontend.onnx")
	if err != nil {
		return nil
	}
	enc, err := pickFile(dir, "encoder*.onnx")
	if err != nil {
		return nil
	}
	dec, err := pickFile(dir, "decoder*.onnx")
	if err != nil {
		return nil
	}
	tokDir := filepath.Join(dir, "tokenizer")
	cfg := sherpa.OfflineRecognizerConfig{
		FeatConfig: sherpa.FeatureConfig{SampleRate: SampleRate, FeatureDim: 80},
		ModelConfig: sherpa.OfflineModelConfig{
			Qwen3ASR: sherpa.OfflineQwen3ASRModelConfig{
				ConvFrontend: conv,
				Encoder:      enc,
				Decoder:      dec,
				Tokenizer:    tokDir,
				MaxTotalLen:  1024,
				MaxNewTokens: qwenMaxNewTokens,
				Temperature:  1e-6,
				TopP:         0.8,
				Seed:         42,
			},
			NumThreads: threads,
			Provider:   "cpu",
		},
		DecodingMethod: "greedy_search",
	}
	return sherpa.NewOfflineRecognizer(&cfg)
}

func tryNewSLID(primaryDir, fallbackDir string, threads int) *nativeSLID {
	if threads < 2 {
		threads = 2
	}
	if threads > 4 {
		threads = 4
	}
	for _, dir := range []string{primaryDir, fallbackDir} {
		if dir == "" {
			continue
		}
		enc, err1 := pickFilePreferInt8(dir, "*encoder*.onnx")
		dec, err2 := pickFilePreferInt8(dir, "*decoder*.onnx")
		if err1 != nil || err2 != nil {
			continue
		}
		if slid := newNativeSLID(enc, dec, threads); slid != nil {
			return slid
		}
	}
	return nil
}

// tryNewCTC loads an optional second-pass CTC recognizer from modelsDir/ctc
// when present on disk (NeMo CTC or Zipformer CTC). Returns nil if absent.
func tryNewCTC(dir string, threads int) *sherpa.OfflineRecognizer {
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
	if threads < 2 {
		threads = 2
	}
	cfg := sherpa.OfflineRecognizerConfig{
		FeatConfig: sherpa.FeatureConfig{SampleRate: SampleRate, FeatureDim: 80},
		ModelConfig: sherpa.OfflineModelConfig{
			Tokens:     tokens,
			NumThreads: threads,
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
	sort.Strings(matches)
	for _, m := range matches {
		if !strings.HasSuffix(m, ".int8.onnx") {
			return m, nil
		}
	}
	return matches[0], nil
}

// pickFilePreferInt8 prefers the quantized .int8.onnx variant when present
// for faster loading and spoken language detection.
func pickFilePreferInt8(dir, pattern string) (string, error) {
	matches, err := filepath.Glob(filepath.Join(dir, pattern))
	if err != nil {
		return "", fmt.Errorf("%s: %w", pattern, err)
	}
	if len(matches) == 0 {
		return "", fmt.Errorf("no file matching %q in %s", pattern, dir)
	}
	sort.Strings(matches)
	for _, m := range matches {
		if strings.HasSuffix(m, ".int8.onnx") {
			return m, nil
		}
	}
	return matches[0], nil
}

// Begin starts a new utterance with a fresh English stream when needed, an empty buffer,
// cleared temporary screen vocabulary, and background live-preview + pause-chunk workers.
func (t *Transcriber) Begin() {
	t.Cancel()
	if m := t.metrics.Load(); m != nil {
		m.reset()
		t.lastRawText = ""
		m.recordTrace(TraceEvent{Event: "begin", RequestedLang: t.packLanguage})
	}
	if t.closed {
		return
	}
	t.recordingPack = t.packLanguage
	t.sessionLang = NormalizeLanguageCode(t.recordingPack)
	t.chunks = t.newChunkSession()
	t.live = t.newLiveSession()
	if t.online != nil && t.useFastEnglishStream() {
		t.stream = sherpa.NewOnlineStream(t.online)
	}
}

// Cancel discards recording work and joins workers before releasing session
// resources. A decode already inside sherpa-onnx must return on its own.
func (t *Transcriber) Cancel() {
	if t.live != nil {
		t.live.stopPending()
	}
	if t.chunks != nil {
		t.chunks.cancelled.Store(true)
	}
	if t.live != nil {
		t.live.finish()
		t.live = nil
	}
	if t.chunks != nil {
		t.chunks.finish()
		t.chunks = nil
	}
	t.releaseOnlineStream()
	t.sessionLang = ""
	t.sessionFell = false
	t.buf = t.buf[:0]
	if len(t.sessionWords) > 0 {
		t.SetSessionVocabulary(nil)
	}
}

func (t *Transcriber) releaseOnlineStream() {
	if t.stream != nil {
		sherpa.DeleteOnlineStream(t.stream)
		t.stream = nil
	}
	t.committed = ""
}

// Feed accepts one chunk of microphone audio captured at srcRate, buffers it,
// drives fast streaming when English is active, queues background strong-model
// live previews and pause chunks, and returns polished live partial text.
func (t *Transcriber) Feed(samples []float32, srcRate int) string {
	if t.chunks == nil {
		return ""
	}
	rs := Resample(samples, srcRate, SampleRate)
	if len(rs) == 0 {
		return t.currentPartialText()
	}
	t.buf = append(t.buf, rs...)

	if t.online != nil && t.useFastEnglishStream() {
		if t.stream == nil {
			t.stream = sherpa.NewOnlineStream(t.online)
		}
		for start := 0; start < len(rs); start += SampleRate {
			t.stream.AcceptWaveform(SampleRate, rs[start:min(start+SampleRate, len(rs))])
			for t.online.IsReady(t.stream) {
				t.online.Decode(t.stream)
			}
			if t.online.IsEndpoint(t.stream) {
				t.committed = strings.TrimSpace(t.committed + " " + t.online.GetResult(t.stream).Text)
				t.online.Reset(t.stream)
			}
		}
	}

	t.observePauseChunks(rs)
	t.scheduleLivePreview()
	return t.currentPartialText()
}

func (t *Transcriber) useFastEnglishStream() bool {
	if strings.EqualFold(strings.TrimSpace(t.recordingPack), "en") {
		return true
	}
	if strings.EqualFold(strings.TrimSpace(t.recordingPack), "auto") {
		allowed := t.autoLang.Allowed()
		if len(allowed) == 1 && allowed[0] == "en" {
			return true
		}
		if t.live != nil {
			t.live.mu.Lock()
			lang := t.live.detectedLang
			t.live.mu.Unlock()
			if lang == "en" && AllParakeetEuropean(allowed) {
				return true
			}
		}
		return false
	}
	return false
}

func (t *Transcriber) scheduleLivePreview() {
	l := t.live
	if l == nil {
		return
	}
	sealedEnd := 0
	if t.chunks != nil {
		sealedEnd = t.chunks.sealedEnd
	}
	if sealedEnd > len(t.buf) {
		sealedEnd = len(t.buf)
	}
	tailLen := len(t.buf) - sealedEnd
	if tailLen < livePreviewMinSamples {
		return
	}

	l.mu.Lock()
	closed := l.stopped()
	shouldTrigger := !closed && (l.lastTrigLen == 0 || len(t.buf)-l.lastTrigLen >= livePreviewStepSamples)
	if shouldTrigger {
		sliceStart := sealedEnd
		if tailLen > livePreviewMaxWindowSample {
			sliceStart = len(t.buf) - livePreviewMaxWindowSample
		}
		if !DigitalSilence(t.buf[sliceStart:]) {
			snap := make([]float32, len(t.buf)-sliceStart)
			copy(snap, t.buf[sliceStart:])
			l.pending = snap
			l.pendingStart = sealedEnd
			l.hasPending = true
			l.lastTrigLen = len(t.buf)
			l.mu.Unlock()
			select {
			case l.notify <- struct{}{}:
			default:
			}
			return
		}
		l.lastTrigLen = len(t.buf)
	}
	l.mu.Unlock()
}

func (t *Transcriber) newLiveSession() *liveSession {
	language := t.recordingPack
	l := &liveSession{
		notify: make(chan struct{}, 1),
	}
	l.wg.Add(1)
	go func() {
		defer l.wg.Done()
		for {
			l.mu.Lock()
			for !l.hasPending && !l.stopped() {
				l.mu.Unlock()
				if _, ok := <-l.notify; !ok {
					return
				}
				l.mu.Lock()
			}
			if l.stopped() {
				l.mu.Unlock()
				return
			}
			samples := l.pending
			tailStart := l.pendingStart
			l.pending = nil
			l.hasPending = false
			l.mu.Unlock()

			if l.stopped() {
				return
			}
			samples = NormalizeSpeech(samples)
			trimmed, heard := t.vad.TrimWhisperEdges(samples)
			raw := ""
			resolved := NormalizeLanguageCode(language)
			fellBack := false
			if heard && len(trimmed) >= minCommitSamples {
				raw, resolved, fellBack = t.decodeLivePreview(trimmed, language, l)
				raw = DropSilencePhrase(!heard, raw)
			}
			if l.stopped() {
				return
			}
			polishLanguage := resolved
			if polishLanguage == "" {
				polishLanguage = language
			}
			polished := t.polishPartial(raw, polishLanguage)

			l.mu.Lock()
			if resolved != "" {
				l.detectedLang = resolved
				l.fellBack = fellBack
			}
			if polished != "" || !heard {
				l.tailText = polished
				l.tailStart = tailStart
			}
			l.mu.Unlock()
		}
	}()
	return l
}

// A nil session denotes final or chunk inference, which is not provisional.
func (l *liveSession) stopped() bool {
	return l != nil && l.closed.Load()
}

func (l *liveSession) stopPending() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.closed.Swap(true) {
		l.pending = nil
		l.hasPending = false
		close(l.notify)
	}
}

func (l *liveSession) finish() {
	l.stopPending()
	l.wg.Wait()
}

func (t *Transcriber) currentPartialText() string {
	var parts []string
	sealedEnd := 0
	if t.chunks != nil {
		sealedEnd = t.chunks.sealedEnd
		t.chunks.mu.Lock()
		ordered := append([]chunkResult(nil), t.chunks.results...)
		t.chunks.mu.Unlock()
		sort.Slice(ordered, func(i, j int) bool { return ordered[i].index < ordered[j].index })
		for _, ch := range ordered {
			if s := strings.TrimSpace(ch.text); s != "" {
				parts = append(parts, s)
			}
		}
	}

	var liveTail string
	if t.live != nil {
		t.live.mu.Lock()
		if t.live.tailStart >= sealedEnd {
			liveTail = t.live.tailText
		}
		if t.live.detectedLang != "" {
			t.sessionLang = t.live.detectedLang
			t.sessionFell = t.live.fellBack
		}
		t.live.mu.Unlock()
	}

	if liveTail == "" && t.useFastEnglishStream() && t.stream != nil {
		rawFast := strings.TrimSpace(t.committed + " " + t.online.GetResult(t.stream).Text)
		if rawFast != "" {
			liveTail = t.polishPartial(formatZipformerLive(rawFast), "en")
		}
	}
	if s := strings.TrimSpace(liveTail); s != "" {
		parts = append(parts, s)
	}
	return joinNonEmpty(parts)
}

func formatZipformerLive(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return ""
	}
	runes := []rune(s)
	runes[0] = unicode.ToUpper(runes[0])
	return string(runes)
}

func (t *Transcriber) observePauseChunks(rs []float32) {
	s := t.chunks
	if s == nil || len(rs) == 0 {
		return
	}
	// Keep undelivered cuts while the worker is full. The PCM remains in t.buf
	// until it is copied for a job or decoded as part of the final tail.
	s.pendingCuts = append(s.pendingCuts, s.segmenter.Push(rs)...)
	for len(s.pendingCuts) > 0 && s.inFlight.Load() < maxInFlightChunks {
		cut := s.pendingCuts[0]
		chunk := make([]float32, cut-s.sealedEnd)
		copy(chunk, t.buf[s.sealedEnd:cut])
		trimmed := TrimChunkEdges(chunk)
		if len(trimmed) < minCommitSamples {
			idx := s.nextIndex
			s.nextIndex++
			s.record(chunkResult{index: idx, start: s.sealedEnd, end: cut, text: "", unheard: true})
			s.sealedEnd = cut
			s.pendingCuts = s.pendingCuts[1:]
			continue
		}
		idx := s.nextIndex
		job := chunkJob{index: idx, start: s.sealedEnd, end: cut, samples: trimmed}
		if m := t.metrics.Load(); m != nil && m.trace {
			m.recordTrace(TraceEvent{
				Event:       "candidate",
				ChunkIndex:  idx,
				StartSample: s.sealedEnd,
				EndSample:   cut,
				Samples:     len(trimmed),
			})
		}
		s.inFlight.Add(1)
		if s.enqueue(job) {
			if m := t.metrics.Load(); m != nil && m.trace {
				m.recordTrace(TraceEvent{
					Event:       "enqueued",
					ChunkIndex:  idx,
					StartSample: job.start,
					EndSample:   job.end,
					Samples:     len(job.samples),
				})
			}
			s.nextIndex++
			s.sealedEnd = cut
			s.pendingCuts = s.pendingCuts[1:]
		} else {
			s.inFlight.Add(-1)
			break
		}
	}
}

func (t *Transcriber) newChunkSession() *chunkSession {
	language := t.recordingPack
	s := &chunkSession{
		segmenter: NewDictationSegmenter(),
		jobs:      make(chan chunkJob, maxInFlightChunks),
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		for job := range s.jobs {
			if s.cancelled.Load() {
				return
			}
			var jobStart time.Time
			if m := t.metrics.Load(); m != nil && m.trace {
				jobStart = time.Now()
				m.recordTrace(TraceEvent{
					Event:       "job_begin",
					Stage:       "chunk",
					ChunkIndex:  job.index,
					StartSample: job.start,
					EndSample:   job.end,
					Samples:     len(job.samples),
				})
			}
			trimmed, heard := t.vad.TrimWhisperEdges(NormalizeSpeech(job.samples))
			text := ""
			lang := NormalizeLanguageCode(language)
			fellBack := false
			if len(trimmed) >= minCommitSamples {
				if strings.EqualFold(strings.TrimSpace(language), "auto") {
					text, lang, fellBack = t.decodeAutoConstrained(trimmed, nil)
				} else {
					text, _ = t.decodeCommitIn(trimmed, language, nil)
				}
				text = DropSilencePhrase(!heard, text)
				text = StripStageTags(text)
			}
			trimmedText := strings.TrimSpace(text)
			if m := t.metrics.Load(); m != nil && m.trace {
				m.recordTrace(TraceEvent{
					Event:        "job_end",
					Stage:        "chunk",
					ChunkIndex:   job.index,
					StartSample:  job.start,
					EndSample:    job.end,
					Samples:      len(trimmed),
					ElapsedMS:    msSince(jobStart),
					DetectedLang: lang,
					OutputRunes:  len([]rune(trimmedText)),
					Accepted:     boolPtr(heard),
				})
			}
			s.record(chunkResult{
				index:    job.index,
				start:    job.start,
				end:      job.end,
				text:     trimmedText,
				lang:     lang,
				fellBack: fellBack,
				unheard:  !heard,
			})
			s.inFlight.Add(-1)
		}
	}()
	return s
}

func (s *chunkSession) enqueue(job chunkJob) (sent bool) {
	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	if closed {
		return false
	}
	select {
	case s.jobs <- job:
		return true
	default:
		return false
	}
}

func (s *chunkSession) record(res chunkResult) {
	s.mu.Lock()
	s.results = append(s.results, res)
	s.mu.Unlock()
}

func (s *chunkSession) finish() []chunkResult {
	s.mu.Lock()
	if !s.closed {
		s.closed = true
		close(s.jobs)
	}
	s.mu.Unlock()
	s.wg.Wait()
	out := append([]chunkResult(nil), s.results...)
	sort.Slice(out, func(i, j int) bool { return out[i].index < out[j].index })
	return out
}

// SetStripFillers enables or disables verbal filler removal on commit.
func (t *Transcriber) SetStripFillers(enabled bool) {
	t.stripFillers.Store(enabled)
}

// SetAllowedLanguages sets the subset of languages Auto mode is permitted to infer.
func (t *Transcriber) SetAllowedLanguages(codes []string) error {
	if err := t.warmOnlineForPack(t.packLanguage, normalizeLanguageList(codes)); err != nil {
		return err
	}
	t.autoLang.SetAllowed(codes)
	if strings.EqualFold(strings.TrimSpace(t.packLanguage), "auto") {
		t.offlineMu.Lock()
		t.warmPackModels()
		t.offlineMu.Unlock()
	}
	return nil
}

// Hardware returns the detected host hardware profile.
func (t *Transcriber) Hardware() HardwareProfile {
	return t.hw
}

// ActiveModelName returns a human-readable label for the available commit models.
func (t *Transcriber) ActiveModelName() string {
	t.offlineMu.Lock()
	defer t.offlineMu.Unlock()
	hasTurbo := strings.Contains(filepath.Base(t.whisperDir), "turbo")
	qwenLabel := "Qwen3-ASR 0.6B"
	if t.qwen3Hi.available() && t.qwen3.available() {
		qwenLabel = "Qwen3-ASR 0.6B/1.7B"
	} else if t.qwen3Hi.available() {
		qwenLabel = "Qwen3-ASR 1.7B"
	}
	hasQwen := t.qwen3.available() || t.qwen3Hi.available()
	switch {
	case hasQwen && t.parakeet.available() && hasTurbo:
		return qwenLabel + " + Parakeet v3 + Whisper Turbo"
	case hasQwen && t.parakeet.available():
		return qwenLabel + " + Parakeet v3"
	case hasQwen:
		return qwenLabel
	case hasTurbo && t.parakeet.available():
		return "Whisper Turbo + Parakeet v3"
	case hasTurbo:
		return "Whisper Large v3 Turbo"
	case t.parakeet.available():
		return "Whisper Small + Parakeet v3"
	default:
		return "Whisper Small"
	}
}

// SetMetricsEnabled turns optional per-session timing and model-call metrics
// collection on or off. When disabled (production default), hot paths pay only
// an atomic pointer nil check with zero allocations.
func (t *Transcriber) SetMetricsEnabled(enabled bool) {
	if enabled {
		cur := t.metrics.Load()
		if cur == nil {
			t.metrics.Store(&metricsCollector{enabled: true})
		}
		return
	}
	t.metrics.Store(nil)
	t.lastRawText = ""
}

// SetTraceEnabled turns detailed privacy-safe per-chunk and per-stage trace
// events on or off (implies metrics collection when enabled).
func (t *Transcriber) SetTraceEnabled(enabled bool) {
	if enabled {
		cur := t.metrics.Load()
		if cur == nil {
			t.metrics.Store(&metricsCollector{enabled: true, trace: true})
			return
		}
		cur.mu.Lock()
		cur.trace = true
		cur.mu.Unlock()
		return
	}
	if cur := t.metrics.Load(); cur != nil {
		cur.mu.Lock()
		cur.trace = false
		cur.current.Traces = nil
		cur.mu.Unlock()
	}
}

// LastMetrics returns the collected metrics and pre-postProcess raw commit text
// for the most recent Stop() when metrics collection is enabled.
func (t *Transcriber) LastMetrics() (SessionMetrics, string, bool) {
	m := t.metrics.Load()
	if m == nil {
		return SessionMetrics{}, "", false
	}
	return m.snapshot(), t.lastRawText, true
}

// ResolvedConfig returns the active configuration and resolved model artifact
// labels currently held by this Transcriber.
func (t *Transcriber) ResolvedConfig() ResolvedConfig {
	t.offlineMu.Lock()
	cfg := ResolvedConfig{
		PackLanguage:            t.packLanguage,
		AllowedLanguages:        t.autoLang.Allowed(),
		QualityMode:             t.qualityMode,
		ModelPolicy:             t.hw.ModelPolicy(t.qualityMode),
		Threads:                 t.hw.Threads,
		StripFillers:            t.stripFillers.Load(),
		StreamingModel:          modelLabelFromDir(filepath.Join(t.modelsDir, "streaming")),
		WhisperModel:            modelLabelFromDir(t.whisperDir),
		ParakeetModel:           modelLabelFromDir(t.parakeet.dir),
		Qwen3Model:              modelLabelFromDir(t.qwen3.dir),
		Qwen3HiModel:            modelLabelFromDir(t.qwen3Hi.dir),
		SileroVADLoaded:         t.vad != nil && t.vad.vad != nil,
		SileroThreshold:         sileroThreshold,
		MaxOfflineSeconds:       maxOfflineSeconds,
		QwenMaxTotalLen:         1024,
		QwenMaxNewTokens:        qwenMaxNewTokens,
		WhisperMaxContextTokens: 224,
		LIDPrefixMaxSeconds:     float64(lidPrefixMaxSamples) / float64(SampleRate),
	}
	t.offlineMu.Unlock()
	return cfg
}

// LastDetectedLanguage returns the language resolved during the active/last utterance.
func (t *Transcriber) LastDetectedLanguage() string {
	return t.sessionLang
}

// SetModelQuality switches between "auto", "quality", and "compact" model tiers,
// reloading commit models only if the resolved model directories change.
func (t *Transcriber) SetModelQuality(mode string) error {
	norm := NormalizeQualityMode(mode)
	nextWhisper := ResolveWhisperDir(t.modelsDir, norm, t.hw)
	nextParakeet := ResolveParakeetDir(t.modelsDir, norm, t.hw)
	nextQwen3 := ResolveQwen3Dir(t.modelsDir, norm, t.hw)
	nextQwen3Hi := ResolveQwen3HiDir(t.modelsDir, norm, t.hw)

	t.offlineMu.Lock()
	defer t.offlineMu.Unlock()

	if nextWhisper != t.whisperDir {
		var next *sherpa.OfflineRecognizer
		var err error
		t.native.do(func() {
			next, err = newOffline(nextWhisper, t.hw.Threads)
		})
		if err != nil {
			return err
		}
		if t.offline != nil {
			prev := t.offline
			t.native.do(func() {
				sherpa.DeleteOfflineRecognizer(prev)
			})
		}
		t.offline = next
		t.slidMu.Lock()
		if t.slid != nil {
			slid := t.slid
			t.native.do(func() {
				slid.close()
			})
			t.slid = nil
		}
		t.whisperDir = nextWhisper
		t.slidAttempted = false
		t.slidMu.Unlock()
	}

	t.parakeet.setDirOn(t.native, nextParakeet)
	t.qwen3.setDirOn(t.native, nextQwen3)
	t.qwen3Hi.setDirOn(t.native, nextQwen3Hi)
	t.qualityMode = norm
	t.warmPackModels()
	return nil
}

// SetVocabulary updates the active boosting dictionary (pass nil/empty to clear).
func (t *Transcriber) SetVocabulary(words []string) {
	if len(words) == 0 {
		t.vocab = nil
	} else {
		t.vocab = NewVocabulary(words)
	}
	t.rebuildMergedVocab()
}

// SetSessionVocabulary attaches temporary per-utterance vocabulary terms (for
// example words visible in the focused window). Cleared on next Begin/Stop.
func (t *Transcriber) SetSessionVocabulary(words []string) {
	if len(words) == 0 {
		t.sessionWords = nil
	} else {
		t.sessionWords = append([]string(nil), words...)
	}
	t.rebuildMergedVocab()
}

func (t *Transcriber) rebuildMergedVocab() {
	var merged []string
	seen := make(map[string]struct{})
	add := func(w string) {
		k := strings.ToLower(strings.TrimSpace(w))
		if k == "" {
			return
		}
		if _, ok := seen[k]; ok {
			return
		}
		seen[k] = struct{}{}
		merged = append(merged, w)
	}
	if t.vocab != nil {
		for _, w := range t.vocab.Words() {
			add(w)
		}
	}
	for _, w := range t.sessionWords {
		add(w)
	}
	if len(merged) == 0 {
		t.mergedVocab.Store(nil)
		return
	}
	t.mergedVocab.Store(NewVocabulary(merged))
}

// SetLanguage updates the active language pack and warms its regular decoders.
func (t *Transcriber) SetLanguage(language string) error {
	if err := t.warmOnlineForPack(language, t.autoLang.Allowed()); err != nil {
		return err
	}
	t.offlineMu.Lock()
	defer t.offlineMu.Unlock()
	t.packLanguage = language
	t.language = whisperLang(language)
	t.warmPackModels()
	return nil
}

func (t *Transcriber) loadSLID() {
	if !t.slidAttempted {
		t.slidAttempted = true
		// SLID prefers the 80-mel Whisper Small models. Turbo uses 128 mel bins.
		t.native.do(func() {
			t.slid = tryNewSLID(filepath.Join(t.modelsDir, "whisper"), t.whisperDir, t.hw.Threads)
		})
	}
}

func (t *Transcriber) detectSpokenLanguage(samples []float32, preview *liveSession) string {
	if len(samples) < minCommitSamples || preview.stopped() {
		return ""
	}
	m := t.metrics.Load()
	var lockStart time.Time
	if m != nil {
		lockStart = time.Now()
	}
	t.slidMu.Lock()
	defer t.slidMu.Unlock()
	var lockWaitMS float64
	if m != nil {
		lockWaitMS = msSince(lockStart)
	}
	if preview.stopped() {
		return ""
	}
	t.loadSLID()
	if t.slid == nil || preview.stopped() {
		return ""
	}
	clip := samples
	if len(clip) > lidPrefixMaxSamples {
		clip = clip[:lidPrefixMaxSamples]
	}
	var decodeStart time.Time
	if m != nil {
		decodeStart = time.Now()
	}
	var rawLang string
	slid := t.slid
	t.native.do(func() {
		s := slid.newStream(clip)
		if s == nil {
			return
		}
		defer destroySLIDStream(s)
		rawLang = slid.compute(s)
	})
	lang := NormalizeLanguageCode(rawLang)
	var decodeMS float64
	if m != nil {
		decodeMS = msSince(decodeStart)
	}
	if m != nil {
		var ev *TraceEvent
		if m.trace {
			st := inferTraceStage(preview != nil)
			ev = &TraceEvent{
				Event:        "native_decode",
				Stage:        st,
				Model:        "slid",
				Samples:      len(clip),
				DurationS:    float64(len(clip)) / float64(SampleRate),
				LockWaitMS:   lockWaitMS,
				DecodeMS:     decodeMS,
				Provisional:  preview != nil,
				DetectedLang: lang,
				Accepted:     boolPtr(lang != ""),
			}
		}
		m.recordCall(ModelCallMetric{
			Model:        "slid",
			Stage:        "lid",
			Samples:      len(clip),
			LockWaitMS:   lockWaitMS,
			DecodeMS:     decodeMS,
			Provisional:  preview != nil,
			DetectedLang: lang,
		}, ev)
	}
	return lang
}

func (t *Transcriber) detectAndResolveLanguage(samples []float32) (string, bool) {
	allowed := t.autoLang.Allowed()
	if len(allowed) == 1 {
		return allowed[0], false
	}
	raw := t.detectSpokenLanguage(samples, nil)
	resolved, _, fellBack := t.autoLang.Resolve(raw)
	return resolved, fellBack
}

func (t *Transcriber) resolveActiveSessionLang(samples []float32) string {
	if !strings.EqualFold(strings.TrimSpace(t.packLanguage), "auto") {
		return t.packLanguage
	}
	if t.live != nil {
		t.live.mu.Lock()
		cached := t.live.detectedLang
		t.live.mu.Unlock()
		if cached != "" {
			return cached
		}
	}
	resolved, fellBack := t.detectAndResolveLanguage(samples)
	if t.live != nil && resolved != "" {
		t.live.mu.Lock()
		if t.live.detectedLang == "" {
			t.live.detectedLang = resolved
			t.live.fellBack = fellBack
		}
		t.live.mu.Unlock()
	}
	return resolved
}

func hasUnexpectedCyrillic(text, lang string) bool {
	norm := NormalizeLanguageCode(lang)
	switch norm {
	case "", "ru", "uk", "bg", "be", "mk", "sr", "kk", "mn", "ky", "tg", "uz", "tt", "ba":
		return false
	}
	for _, r := range text {
		if unicode.Is(unicode.Cyrillic, r) {
			return true
		}
	}
	return false
}

func hasUnexpectedDevanagari(text, lang string) bool {
	norm := NormalizeLanguageCode(lang)
	switch norm {
	case "", "hi", "hinglish", "mr", "ne", "sa", "bh", "bho", "mai":
		return false
	}
	for _, r := range text {
		if unicode.Is(unicode.Devanagari, r) {
			return true
		}
	}
	return false
}

func hasOnlyLatinLetters(text string) bool {
	hasLetter := false
	for _, r := range text {
		if unicode.IsLetter(r) {
			hasLetter = true
			if r > unicode.MaxASCII {
				return false
			}
		}
	}
	return hasLetter
}

func hasUnexpectedArabic(text, lang string) bool {
	norm := NormalizeLanguageCode(lang)
	switch norm {
	case "", "ar", "fa", "ur", "ps", "sd", "ug", "ks", "ku":
		return false
	}
	for _, r := range text {
		if unicode.Is(unicode.Arabic, r) {
			return true
		}
	}
	return false
}

// hasUnexpectedScript reports whether text contains any non-Latin/non-ASCII letter
// from a script incompatible with lang (such as Thai, Korean Hangul, CJK,
// Arabic/Urdu, Cyrillic, or Devanagari when not allowed).
func hasUnexpectedScript(text, lang string) bool {
	norm := NormalizeLanguageCode(lang)
	if norm == "" {
		return false
	}
	for _, r := range text {
		if !unicode.IsLetter(r) {
			continue
		}
		if !isRuneAllowedForLang(r, norm) {
			return true
		}
	}
	return false
}

func isRuneAllowedForLang(r rune, norm string) bool {
	if !unicode.IsLetter(r) {
		return true
	}
	if unicode.Is(unicode.Latin, r) {
		return true
	}
	switch {
	case unicode.Is(unicode.Devanagari, r):
		switch norm {
		case "hi", "hinglish", "mr", "ne", "sa", "bh", "bho", "mai":
			return true
		}
	case unicode.Is(unicode.Arabic, r):
		switch norm {
		case "ar", "fa", "ur", "ps", "sd", "ug", "ks", "ku":
			return true
		}
	case unicode.Is(unicode.Cyrillic, r):
		switch norm {
		case "ru", "uk", "bg", "be", "mk", "sr", "kk", "mn", "ky", "tg", "uz", "tt", "ba":
			return true
		}
	case unicode.Is(unicode.Thai, r):
		return norm == "th"
	case unicode.Is(unicode.Hangul, r):
		return norm == "ko"
	case unicode.Is(unicode.Han, r):
		return norm == "zh" || norm == "ja" || norm == "yue" || norm == "ko"
	case unicode.Is(unicode.Hiragana, r) || unicode.Is(unicode.Katakana, r):
		return norm == "ja"
	case unicode.Is(unicode.Bengali, r):
		return norm == "bn" || norm == "as"
	case unicode.Is(unicode.Tamil, r):
		return norm == "ta"
	case unicode.Is(unicode.Telugu, r):
		return norm == "te"
	case unicode.Is(unicode.Gujarati, r):
		return norm == "gu"
	case unicode.Is(unicode.Gurmukhi, r):
		return norm == "pa"
	case unicode.Is(unicode.Kannada, r):
		return norm == "kn"
	case unicode.Is(unicode.Malayalam, r):
		return norm == "ml"
	case unicode.Is(unicode.Oriya, r):
		return norm == "or"
	case unicode.Is(unicode.Greek, r):
		return norm == "el"
	case unicode.Is(unicode.Hebrew, r):
		return norm == "he" || norm == "iw"
	}
	return false
}

// stripDisallowedScriptTokens removes whitespace-separated tokens that contain
// letters outside all languages in allowed (for instance stray Thai or Hangul
// tail hallucinations appended after a valid Hindi or English sentence).
func stripDisallowedScriptTokens(text string, allowed []string) string {
	if len(allowed) == 0 || strings.TrimSpace(text) == "" {
		return text
	}
	norms := make([]string, 0, len(allowed))
	for _, a := range allowed {
		if n := NormalizeLanguageCode(a); n != "" && n != "auto" {
			norms = append(norms, n)
		}
	}
	if len(norms) == 0 {
		return text
	}
	tokens := strings.Fields(text)
	kept := make([]string, 0, len(tokens))
	for _, tok := range tokens {
		tokenOK := true
		for _, r := range tok {
			if !unicode.IsLetter(r) {
				continue
			}
			allowedSomewhere := false
			for _, n := range norms {
				if isRuneAllowedForLang(r, n) {
					allowedSomewhere = true
					break
				}
			}
			if !allowedSomewhere {
				tokenOK = false
				break
			}
		}
		if tokenOK {
			kept = append(kept, tok)
		}
	}
	return strings.TrimSpace(strings.Join(kept, " "))
}

func containsLatinLetter(text string) bool {
	for _, r := range text {
		if unicode.Is(unicode.Latin, r) {
			return true
		}
	}
	return false
}

func hasScriptMismatch(text, lang string) bool {
	norm := NormalizeLanguageCode(lang)
	if hasUnexpectedScript(text, norm) {
		return true
	}
	// When Hindi Devanagari is selected, non-empty output lacking any
	// Devanagari rune (e.g., Arabic/Urdu or stray non-Indic script) must be re-decoded.
	if norm == "hi" && strings.TrimSpace(text) != "" && !containsDevanagari(text) {
		return true
	}
	return false
}

func (t *Transcriber) decodeWhisperRaw(samples []float32, langOpt string, preview *liveSession) (string, string) {
	return t.decodeWhisperWithCap(samples, langOpt, "40", preview)
}

func boundedOfflineInput(samples []float32) bool {
	return len(samples) >= minCommitSamples && len(samples) <= maxOfflineSamples
}

// Recheck after taking the native lock because Stop may have arrived while
// the preview waited for a chunk's inference call to finish.
func (t *Transcriber) lockOfflineFor(preview *liveSession) bool {
	if preview.stopped() {
		return false
	}
	t.offlineMu.Lock()
	if preview.stopped() {
		t.offlineMu.Unlock()
		return false
	}
	return true
}

// paddedOfflineAudio borrows scratch space until the caller releases offlineMu.
func (t *Transcriber) paddedOfflineAudio(samples []float32, leading int) []float32 {
	end := leading + len(samples)
	size := end + trailingSilenceSamples
	if cap(t.offlineAudio) < size {
		t.offlineAudio = make([]float32, size)
	}
	padded := t.offlineAudio[:size]
	clear(padded[:leading])
	copy(padded[leading:end], samples)
	clear(padded[end:])
	return padded
}

func (t *Transcriber) decodeWhisperWithCap(samples []float32, langOpt, maxTokPerSec string, preview *liveSession) (string, string) {
	if !boundedOfflineInput(samples) || preview.stopped() {
		return "", ""
	}
	m := t.metrics.Load()
	var lockStart time.Time
	if m != nil {
		lockStart = time.Now()
	}
	if !t.lockOfflineFor(preview) {
		return "", ""
	}
	defer t.offlineMu.Unlock()
	var lockWaitMS float64
	if m != nil {
		lockWaitMS = msSince(lockStart)
	}
	if t.offline == nil {
		return "", ""
	}
	padded := t.paddedOfflineAudio(samples, SampleRate/100)
	var decodeStart time.Time
	if m != nil {
		decodeStart = time.Now()
	}
	var r *sherpa.OfflineRecognizerResult
	t.native.do(func() {
		s := sherpa.NewOfflineStream(t.offline)
		defer sherpa.DeleteOfflineStream(s)
		if langOpt != "" {
			s.SetOption("language", langOpt)
		}
		// Devanagari, CJK, and rapid speech exceed Whisper's default 6 tokens/sec cap.
		s.SetOption("max_tokens_per_second", maxTokPerSec)
		s.SetOption("max_context_tokens", "224")
		// Ten milliseconds of leading silence preserve onset alignment.
		s.AcceptWaveform(SampleRate, padded)
		t.offline.Decode(s)
		r = s.GetResult()
	})
	lang := NormalizeLanguageCode(r.Lang)
	if m != nil {
		stage := "commit"
		if preview != nil {
			stage = "preview"
		} else if m.trace {
			stage = inferTraceStage(false)
		}
		decMS := msSince(decodeStart)
		modelName := modelLabelFromDir(t.whisperDir)
		var ev *TraceEvent
		if m.trace {
			ev = &TraceEvent{
				Event:         "native_decode",
				Stage:         stage,
				Model:         modelName,
				RequestedLang: langOpt,
				DetectedLang:  lang,
				Samples:       len(samples),
				DurationS:     float64(len(samples)) / float64(SampleRate),
				LockWaitMS:    lockWaitMS,
				DecodeMS:      decMS,
				Tokens:        len(r.Tokens),
				DecoderLimit:  224,
				OutputRunes:   len([]rune(strings.TrimSpace(r.Text))),
				Provisional:   preview != nil,
				Accepted:      boolPtr(strings.TrimSpace(r.Text) != ""),
			}
		}
		m.recordCall(ModelCallMetric{
			Model:        modelName,
			Stage:        stage,
			Samples:      len(samples),
			LockWaitMS:   lockWaitMS,
			DecodeMS:     decMS,
			Tokens:       len(r.Tokens),
			Provisional:  preview != nil,
			DetectedLang: lang,
		}, ev)
	}
	return strings.TrimSpace(r.Text), lang
}

func (t *Transcriber) decodeAutoConstrained(samples []float32, preview *liveSession) (string, string, bool) {
	if len(samples) < minCommitSamples || preview.stopped() {
		return "", "", false
	}
	allowed := t.autoLang.Allowed()
	if len(allowed) == 1 {
		txt, _ := t.decodeCommitIn(samples, allowed[0], preview)
		return txt, allowed[0], false
	}
	models := t.availableCommitModels(preview)
	if len(allowed) >= 2 && AllParakeetEuropean(allowed) && models.parakeet {
		rawLang := t.detectSpokenLanguage(samples, preview)
		resolved, _, fellBack := t.autoLang.Resolve(rawLang)
		txt, _ := t.decodeCommitIn(samples, resolved, preview)
		return txt, resolved, fellBack
	}

	// For multilingual sets including Hindi, Hinglish, or Asian scripts, prefer
	// Qwen3-ASR when present on disk: it avoids Whisper's Urdu/Spanish/Cyrillic
	// script drift and transcribes Indian English and Hindi accurately in ~200ms.
	if models.qwen {
		// On utterances > 3.5s, probe only the first 3.0s with 0.6B for fast
		// language identification whenever we will route to Parakeet or 1.7B anyway.
		probe := samples
		probedPrefix := false
		if len(samples) > 3*SampleRate+SampleRate/2 {
			probe = samples[:3*SampleRate]
			probedPrefix = true
		}
		if qTxt := t.decodeQwen3(probe, preview); qTxt != "" {
			qTxt = stripDisallowedScriptTokens(qTxt, allowed)
			if qLang := inferQwenAutoLang(qTxt, allowed); qLang != "" && !hasScriptMismatch(qTxt, qLang) {
				if (qLang == "hi" || qLang == "hinglish") && models.qwenHi {
					hiClean := stripDisallowedScriptTokens(t.decodeQwen3Hindi(samples, preview), allowed)
					if hiClean != "" && !hasScriptMismatch(hiClean, qLang) {
						qTxt = hiClean
					} else if probedPrefix {
						// The prefix identifies a language. A rejected commit
						// must retry the full piece before it can return text.
						qTxt = stripDisallowedScriptTokens(t.decodeQwen3(samples, preview), allowed)
					}
				} else if qLang == "hi" && probedPrefix {
					qTxt = stripDisallowedScriptTokens(t.decodeQwen3(samples, preview), allowed)
				} else if IsParakeetEuropean(qLang) {
					if pTxt, ok := t.tryParakeet(samples, qLang, preview); ok {
						return pTxt, qLang, false
					}
					if probedPrefix {
						qTxt = stripDisallowedScriptTokens(t.decodeQwen3(samples, preview), allowed)
					}
				} else if probedPrefix {
					qTxt = stripDisallowedScriptTokens(t.decodeQwen3(samples, preview), allowed)
				}
				if qTxt != "" && !hasScriptMismatch(qTxt, qLang) {
					if qLang == "hinglish" {
						qTxt = TransliterateDevanagariToHinglish(qTxt)
					}
					return qTxt, qLang, false
				}
			}
			// If Qwen3 emitted unexpected script while Hindi is allowed, re-decode forced Hindi cleanly.
			if (hasUnexpectedArabic(qTxt, "hi") || qTxt == "") && slicesContains(allowed, "hi") {
				hiTxt, _ := t.decodeWhisperRaw(samples, "hi", preview)
				hiTxt = stripDisallowedScriptTokens(hiTxt, allowed)
				if hiTxt != "" && !hasScriptMismatch(hiTxt, "hi") {
					return hiTxt, "hi", false
				}
			}
		} else if probedPrefix {
			if fullTxt := stripDisallowedScriptTokens(t.decodeQwen3(samples, preview), allowed); fullTxt != "" {
				if qLang := inferQwenAutoLang(fullTxt, allowed); qLang != "" && !hasScriptMismatch(fullTxt, qLang) {
					if IsParakeetEuropean(qLang) {
						if pTxt, ok := t.tryParakeet(samples, qLang, preview); ok {
							return pTxt, qLang, false
						}
					}
					if (qLang == "hi" || qLang == "hinglish") && models.qwenHi {
						if hiTxt := stripDisallowedScriptTokens(t.decodeQwen3Hindi(samples, preview), allowed); hiTxt != "" && !hasScriptMismatch(hiTxt, qLang) {
							fullTxt = hiTxt
						}
					}
					if qLang == "hinglish" {
						return TransliterateDevanagariToHinglish(fullTxt), "hinglish", false
					}
					return fullTxt, qLang, false
				}
			}
		}
	}

	// Fallback when Qwen3-ASR is unavailable (e.g., compact tier): let
	// Whisper Large v3 Turbo detect and decode directly in one pass. Never run
	// the weaker 80-mel whisper-small SLID to override a confident in-list match;
	// consult SLID only when Turbo picks an out-of-list language, produces a
	// script mismatch, or yields empty output.
	text, heardLang := t.decodeWhisperRaw(samples, "", preview)
	resolved, opt, fellBack := t.autoLang.Resolve(heardLang)

	// If Whisper labeled pure ASCII English text as "hi", align resolved tag with
	// the script actually emitted when English is allowed so we never lock Hindi
	// fallback on an English utterance.
	if resolved == "hi" && slicesContains(allowed, "en") && hasOnlyLatinLetters(text) {
		if pTxt, ok := t.tryParakeet(samples, "en", preview); ok {
			return pTxt, "en", false
		}
		return text, "en", false
	}

	remapped := resolved != "" && resolved != heardLang
	scriptMismatch := text != "" && hasScriptMismatch(text, resolved)

	// Any cross-language remap (such as Urdu -> Hindi) must always re-decode
	// in the resolved target language so Arabic/Urdu script never leaks into Hindi.
	if remapped && opt != "" {
		redecoded, _ := t.decodeCommitIn(samples, opt, preview)
		if redecoded != "" && !hasScriptMismatch(redecoded, resolved) {
			return redecoded, resolved, false
		}
	}

	if fellBack || text == "" || scriptMismatch {
		if slidLang := t.detectSpokenLanguage(samples, preview); slidLang != "" {
			sResolved, sOpt, sFell := t.autoLang.Resolve(slidLang)
			if !sFell && sResolved != "" {
				redecoded, _ := t.decodeCommitIn(samples, sOpt, preview)
				if redecoded != "" && !hasScriptMismatch(redecoded, sResolved) {
					return redecoded, sResolved, false
				}
			}
		}
	}

	if !fellBack && !scriptMismatch && !remapped && resolved != "" {
		if IsParakeetEuropean(resolved) && !strings.EqualFold(resolved, "hinglish") {
			if pTxt, ok := t.tryParakeet(samples, resolved, preview); ok {
				return pTxt, resolved, false
			}
		}
		return text, resolved, false
	}
	if opt != "" || resolved != "" {
		redecoded, _ := t.decodeCommitIn(samples, opt, preview)
		if redecoded != "" && !hasScriptMismatch(redecoded, resolved) {
			return redecoded, resolved, fellBack || scriptMismatch
		}
		// Never return text with a mismatched script (such as Arabic/Urdu for Hindi).
		if hasScriptMismatch(text, resolved) {
			return "", resolved, true
		}
	}
	return text, resolved, fellBack
}

func slicesContains(list []string, target string) bool {
	for _, item := range list {
		if item == target {
			return true
		}
	}
	return false
}

type commitModelAvailability struct {
	parakeet, qwen, qwenHi, turbo bool
}

// Routing can use this snapshot to decide which decoder to try. The decoder
// always checks and holds the actual recognizer while using it.
func (t *Transcriber) availableCommitModels(preview *liveSession) commitModelAvailability {
	if !t.lockOfflineFor(preview) {
		return commitModelAvailability{}
	}
	defer t.offlineMu.Unlock()
	return commitModelAvailability{
		parakeet: t.parakeet.available(),
		qwen:     t.qwen3.available(),
		qwenHi:   t.qwen3Hi.available(),
		turbo:    t.offline != nil && strings.Contains(strings.ToLower(t.whisperDir), "turbo"),
	}
}

func (t *Transcriber) decodeQwen3(samples []float32, preview *liveSession) string {
	return t.decodeQwen3With(samples, false, preview)
}

func (t *Transcriber) decodeQwen3Hindi(samples []float32, preview *liveSession) string {
	return t.decodeQwen3With(samples, true, preview)
}

func stripQwenASRPrefix(text string) string {
	const tag = "<asr_text>"
	if idx := strings.Index(text, tag); idx >= 0 {
		text = text[idx+len(tag):]
	}
	return strings.TrimSpace(text)
}

func qwenTranscript(result *sherpa.OfflineRecognizerResult, provisional bool) string {
	// The native recognizer returns partial text at its generation limit.
	// Let the existing fallback decode this span for the final transcript.
	if !provisional && len(result.Tokens) >= qwenMaxNewTokens {
		return ""
	}
	return stripQwenASRPrefix(result.Text)
}

func (t *Transcriber) decodeQwen3With(samples []float32, preferLarge bool, preview *liveSession) string {
	if !boundedOfflineInput(samples) || preview.stopped() {
		return ""
	}
	m := t.metrics.Load()
	var lockStart time.Time
	if m != nil {
		lockStart = time.Now()
	}
	if !t.lockOfflineFor(preview) {
		return ""
	}
	defer t.offlineMu.Unlock()
	var lockWaitMS float64
	if m != nil {
		lockWaitMS = msSince(lockStart)
	}
	primary, fallback := &t.qwen3, &t.qwen3Hi
	if preferLarge {
		primary, fallback = fallback, primary
	}
	rec := primary.loadOn(t.native, t.hw.Threads, tryNewQwen3, preview)
	modelDir := primary.dir
	if rec == nil {
		rec = fallback.loadOn(t.native, t.hw.Threads, tryNewQwen3, preview)
		modelDir = fallback.dir
	}
	if rec == nil || preview.stopped() {
		return ""
	}
	// Prepend one 10 ms STFT frame so abrupt onsets align on clean mel frames.
	padded := t.paddedOfflineAudio(samples, SampleRate/100)
	var decodeStart time.Time
	if m != nil {
		decodeStart = time.Now()
	}
	var r *sherpa.OfflineRecognizerResult
	t.native.do(func() {
		s := sherpa.NewOfflineStream(rec)
		defer sherpa.DeleteOfflineStream(s)
		s.AcceptWaveform(SampleRate, padded)
		rec.Decode(s)
		r = s.GetResult()
	})
	if m != nil {
		stage := "commit"
		if preview != nil {
			stage = "preview"
		} else if m.trace {
			stage = inferTraceStage(false)
		}
		decMS := msSince(decodeStart)
		modelName := modelLabelFromDir(modelDir)
		trunc := len(r.Tokens) >= qwenMaxNewTokens
		outText := qwenTranscript(r, preview != nil)
		var ev *TraceEvent
		if m.trace {
			reason := ""
			if trunc && preview == nil {
				reason = "qwen_512_cap"
			}
			ev = &TraceEvent{
				Event:             "native_decode",
				Stage:             stage,
				Model:             modelName,
				Samples:           len(samples),
				DurationS:         float64(len(samples)) / float64(SampleRate),
				LockWaitMS:        lockWaitMS,
				DecodeMS:          decMS,
				Tokens:            len(r.Tokens),
				DecoderLimit:      qwenMaxNewTokens,
				OutputRunes:       len([]rune(r.Text)),
				TruncationWarning: trunc,
				Provisional:       preview != nil,
				Accepted:          boolPtr(outText != ""),
				Reason:            reason,
			}
		}
		m.recordCall(ModelCallMetric{
			Model:          modelName,
			Stage:          stage,
			Samples:        len(samples),
			LockWaitMS:     lockWaitMS,
			DecodeMS:       decMS,
			Tokens:         len(r.Tokens),
			TruncationWarn: trunc,
			Provisional:    preview != nil,
		}, ev)
	}
	return qwenTranscript(r, preview != nil)
}

func inferQwenAutoLang(text string, allowed []string) string {
	if containsDevanagari(text) {
		if slicesContains(allowed, "hi") {
			return "hi"
		}
		if slicesContains(allowed, "hinglish") {
			return "hinglish"
		}
		return "hi"
	}
	if hasUnexpectedCyrillic(text, "en") {
		for _, a := range allowed {
			if a == "ru" || a == "uk" || a == "bg" || a == "sr" {
				return a
			}
		}
		return ""
	}
	if hasUnexpectedArabic(text, "en") {
		for _, a := range allowed {
			if a == "ar" || a == "ur" || a == "fa" {
				return a
			}
		}
		return ""
	}
	if hasOnlyLatinLetters(text) || containsLatinLetter(text) {
		if slicesContains(allowed, "en") {
			return "en"
		}
		if slicesContains(allowed, "hinglish") {
			return "hinglish"
		}
		for _, a := range allowed {
			if IsParakeetEuropean(a) {
				return a
			}
		}
	}
	return ""
}

func (t *Transcriber) tryParakeet(samples []float32, lang string, preview *liveSession) (string, bool) {
	if !boundedOfflineInput(samples) || preview.stopped() {
		return "", false
	}
	m := t.metrics.Load()
	var lockStart time.Time
	if m != nil {
		lockStart = time.Now()
	}
	if !t.lockOfflineFor(preview) {
		return "", false
	}
	defer t.offlineMu.Unlock()
	var lockWaitMS float64
	if m != nil {
		lockWaitMS = msSince(lockStart)
	}
	parakeet := t.parakeet.loadOn(t.native, t.hw.Threads, tryNewParakeet, preview)
	if parakeet == nil || preview.stopped() {
		return "", false
	}
	padded := t.paddedOfflineAudio(samples, 0)
	var decodeStart time.Time
	if m != nil {
		decodeStart = time.Now()
	}
	var r *sherpa.OfflineRecognizerResult
	t.native.do(func() {
		s := sherpa.NewOfflineStream(parakeet)
		defer sherpa.DeleteOfflineStream(s)
		s.AcceptWaveform(SampleRate, padded)
		parakeet.Decode(s)
		r = s.GetResult()
	})
	if m != nil {
		stage := "commit"
		if preview != nil {
			stage = "preview"
		} else if m.trace {
			stage = inferTraceStage(false)
		}
		decMS := msSince(decodeStart)
		modelName := modelLabelFromDir(t.parakeet.dir)
		var ev *TraceEvent
		if m.trace {
			ev = &TraceEvent{
				Event:        "native_decode",
				Stage:        stage,
				Model:        modelName,
				DetectedLang: NormalizeLanguageCode(lang),
				Samples:      len(samples),
				DurationS:    float64(len(samples)) / float64(SampleRate),
				LockWaitMS:   lockWaitMS,
				DecodeMS:     decMS,
				Tokens:       len(r.Tokens),
				OutputRunes:  len([]rune(strings.TrimSpace(r.Text))),
				Provisional:  preview != nil,
				Accepted:     boolPtr(strings.TrimSpace(r.Text) != "" && !hasUnexpectedCyrillic(strings.TrimSpace(r.Text), lang)),
			}
		}
		m.recordCall(ModelCallMetric{
			Model:        modelName,
			Stage:        stage,
			Samples:      len(samples),
			LockWaitMS:   lockWaitMS,
			DecodeMS:     decMS,
			Tokens:       len(r.Tokens),
			Provisional:  preview != nil,
			DetectedLang: NormalizeLanguageCode(lang),
		}, ev)
	}
	txt := strings.TrimSpace(r.Text)
	if txt == "" || hasUnexpectedCyrillic(txt, lang) {
		return "", false
	}
	return txt, true
}

// decodeLivePreview runs fast models (0.6B / Parakeet) for streaming live
// previews so Stop() never blocks behind a heavyweight 1.7B or Whisper Turbo pass.
func (t *Transcriber) decodeLivePreview(samples []float32, language string, preview *liveSession) (string, string, bool) {
	models := t.availableCommitModels(preview)
	rawPack := strings.TrimSpace(language)
	norm := NormalizeLanguageCode(rawPack)
	if strings.EqualFold(rawPack, "auto") {
		allowed := t.autoLang.Allowed()
		if len(allowed) == 1 {
			norm = allowed[0]
		} else {
			if AllParakeetEuropean(allowed) && models.parakeet {
				langHint, resolved := allowed[0], allowed[0]
				if slicesContains(allowed, "bg") || slicesContains(allowed, "ru") || slicesContains(allowed, "uk") {
					langHint, resolved = "ru", ""
				}
				if pTxt, ok := t.tryParakeet(samples, langHint, preview); ok {
					return pTxt, resolved, false
				}
			}
			if models.qwen {
				probe := samples
				if len(probe) > 3*SampleRate {
					probe = probe[:3*SampleRate]
				}
				if qTxt := stripDisallowedScriptTokens(t.decodeQwen3(probe, preview), allowed); qTxt != "" {
					if qLang := inferQwenAutoLang(qTxt, allowed); qLang != "" && !hasScriptMismatch(qTxt, qLang) {
						if IsParakeetEuropean(qLang) {
							if pTxt, ok := t.tryParakeet(samples, qLang, preview); ok {
								return pTxt, qLang, false
							}
						}
						if len(probe) < len(samples) {
							qTxt = stripDisallowedScriptTokens(t.decodeQwen3(samples, preview), allowed)
						}
						return qTxt, qLang, false
					}
				}
			}
			return t.decodeAutoConstrained(samples, preview)
		}
	}
	if IsParakeetEuropean(norm) {
		if pTxt, ok := t.tryParakeet(samples, norm, preview); ok {
			return pTxt, norm, false
		}
	}
	if (norm == "hi" || norm == "hinglish") && models.qwen {
		allowed := []string{norm}
		if norm == "hinglish" {
			allowed = []string{"hi", "en"}
		}
		if qTxt := stripDisallowedScriptTokens(t.decodeQwen3(samples, preview), allowed); qTxt != "" {
			return qTxt, norm, false
		}
	}
	txt, _ := t.decodeCommitIn(samples, norm, preview)
	return txt, norm, false
}

func (t *Transcriber) decodeCommitIn(samples []float32, lang string, preview *liveSession) (string, string) {
	if len(samples) < minCommitSamples || preview.stopped() {
		return "", ""
	}
	norm := NormalizeLanguageCode(lang)
	if norm == "hinglish" {
		return t.decodeHinglish(samples, preview)
	}
	models := t.availableCommitModels(preview)
	if norm == "hi" && (models.qwenHi || models.qwen) {
		if qTxt := stripDisallowedScriptTokens(t.decodeQwen3Hindi(samples, preview), []string{"hi"}); qTxt != "" && !hasScriptMismatch(qTxt, "hi") {
			return qTxt, "hi"
		}
	}
	if IsParakeetEuropean(lang) {
		if txt, ok := t.tryParakeet(samples, lang, preview); ok {
			return txt, ""
		}
	}
	if norm == "en" && models.qwen {
		if qTxt := stripDisallowedScriptTokens(t.decodeQwen3(samples, preview), []string{"en"}); qTxt != "" && !hasScriptMismatch(qTxt, "en") {
			return qTxt, "en"
		}
	}
	out, heard := t.decodeWhisperRaw(samples, whisperLang(lang), preview)
	if norm != "" && norm != "auto" {
		out = stripDisallowedScriptTokens(out, []string{norm})
	}
	return out, heard
}

func (t *Transcriber) decodeHinglish(samples []float32, preview *liveSession) (string, string) {
	// Route code-switched Hinglish through Whisper Large v3 Turbo (auto language)
	// first when a Turbo model is loaded: benchmarked at 31.9% -> ~15% WER vs
	// Qwen3-1.7B's 36.9% WER because Turbo keeps English tech words ("Kubernetes",
	// "API latency", "production deploy") and digits verbatim in Latin script
	// inside Hindi sentences. Fall back to Qwen3-1.7B whenever Turbo picks an
	// out-of-list language (e.g. Korean on short Hindi greetings) or mismatches script.
	models := t.availableCommitModels(preview)
	if models.turbo {
		text, heardLang := t.decodeWhisperWithCap(samples, "", "22", preview)
		normHeard := NormalizeLanguageCode(heardLang)
		if (normHeard == "hi" || normHeard == "en" || normHeard == "") && text != "" && !hasUnexpectedScript(text, "hinglish") {
			return text, "hinglish"
		}
		if models.qwenHi || models.qwen {
			if qTxt := stripDisallowedScriptTokens(t.decodeQwen3Hindi(samples, preview), []string{"hi", "en"}); qTxt != "" && !hasUnexpectedScript(qTxt, "hinglish") {
				return qTxt, "hinglish"
			}
		}
		if hiText, _ := t.decodeWhisperWithCap(samples, "hi", "22", preview); hiText != "" {
			return hiText, "hinglish"
		}
	}
	if models.qwenHi || models.qwen {
		if qTxt := stripDisallowedScriptTokens(t.decodeQwen3Hindi(samples, preview), []string{"hi", "en"}); qTxt != "" && !hasUnexpectedScript(qTxt, "hinglish") {
			return qTxt, "hinglish"
		}
	}
	text, heardLang := t.decodeWhisperRaw(samples, "", preview)
	normHeard := NormalizeLanguageCode(heardLang)
	if normHeard == "hi" || normHeard == "ur" || (text != "" && containsDevanagari(text)) || hasUnexpectedArabic(text, "hinglish") {
		hiText, _ := t.decodeWhisperRaw(samples, "hi", preview)
		if hiText != "" {
			return hiText, "hinglish"
		}
	}
	if normHeard == "en" && text != "" && !hasScriptMismatch(text, "en") {
		return text, "hinglish"
	}
	if slid := t.detectSpokenLanguage(samples, preview); NormalizeLanguageCode(slid) == "en" {
		if pTxt, ok := t.tryParakeet(samples, "en", preview); ok {
			return pTxt, "hinglish"
		}
		enTxt, _ := t.decodeWhisperRaw(samples, "en", preview)
		if enTxt != "" {
			return enTxt, "hinglish"
		}
	}
	hiText, _ := t.decodeWhisperRaw(samples, "hi", preview)
	if hiText != "" {
		return hiText, "hinglish"
	}
	return text, "hinglish"
}

func (t *Transcriber) decodeCTC(samples []float32) string {
	if !boundedOfflineInput(samples) {
		return ""
	}
	padded := make([]float32, len(samples)+trailingSilenceSamples)
	copy(padded, samples)
	t.offlineMu.Lock()
	defer t.offlineMu.Unlock()
	if t.ctc == nil {
		return ""
	}
	var text string
	t.native.do(func() {
		cs := sherpa.NewOfflineStream(t.ctc)
		defer sherpa.DeleteOfflineStream(cs)
		cs.AcceptWaveform(SampleRate, padded)
		t.ctc.Decode(cs)
		text = cs.GetResult().Text
	})
	return text
}

func dominantChunkLang(chunks []chunkResult, fallbackLang string) (string, bool) {
	counts := make(map[string]int)
	bestLang := ""
	bestCount := 0
	for _, ch := range chunks {
		if ch.fellBack || strings.TrimSpace(ch.text) == "" || ch.lang == "" || strings.EqualFold(ch.lang, "auto") {
			continue
		}
		counts[ch.lang]++
		if counts[ch.lang] > bestCount {
			bestCount = counts[ch.lang]
			bestLang = ch.lang
		}
	}
	if bestLang != "" {
		return bestLang, false
	}
	return fallbackLang, true
}

// Stop runs the commit pass using any pause-sealed background chunks plus the
// remaining tail, repairs question-mark chunk seams, trims silence/credits,
// strips fillers and stage tags, and applies tech-word and vocabulary normalization.
func (t *Transcriber) Stop() string {
	if t.chunks == nil {
		return ""
	}
	m := t.metrics.Load()
	var chunkDrainMS, previewJoinMS, assembleMS, postProcessMS float64
	if m != nil && m.trace {
		m.recordTrace(TraceEvent{
			Event:     "stop",
			Samples:   len(t.buf),
			DurationS: float64(len(t.buf)) / float64(SampleRate),
		})
	}

	var chunkResults []chunkResult
	var tailCuts []int
	sealedEnd := 0
	if t.live != nil {
		t.live.stopPending()
	}
	if t.chunks != nil {
		sealedEnd = t.chunks.sealedEnd
		tailCuts = t.chunks.pendingCuts
		var drainStart time.Time
		if m != nil {
			drainStart = time.Now()
		}
		chunkResults = t.chunks.finish()
		if m != nil {
			chunkDrainMS = msSince(drainStart)
		}
		t.chunks = nil
	}

	if t.live != nil {
		var joinStart time.Time
		if m != nil {
			joinStart = time.Now()
		}
		t.live.finish()
		if m != nil {
			previewJoinMS = msSince(joinStart)
		}
		t.live.mu.Lock()
		if len(chunkResults) == 0 && t.live.detectedLang != "" && !t.live.fellBack {
			t.sessionLang = t.live.detectedLang
			t.sessionFell = false
		}
		t.live.mu.Unlock()
		t.live = nil
	}
	t.releaseOnlineStream()

	buf := t.buf
	t.buf = t.buf[:0]
	defer func() {
		if len(t.sessionWords) > 0 {
			t.SetSessionVocabulary(nil)
		}
	}()

	if len(buf) < minCommitSamples || DigitalSilence(buf) {
		if m != nil {
			t.lastRawText = ""
			m.setStopTimings(len(buf), chunkDrainMS, previewJoinMS, 0, 0, len(chunkResults), false)
		}
		return ""
	}
	buf = NormalizeSpeech(buf)

	isAuto := strings.EqualFold(strings.TrimSpace(t.recordingPack), "auto")
	resolvedLang := t.recordingPack
	fellBack := false

	var text string
	var assembleStart time.Time
	if m != nil {
		assembleStart = time.Now()
	}
	if len(chunkResults) == 0 {
		var heardLang string
		if isAuto {
			text, heardLang, fellBack = t.decodeWholeAuto(buf)
			if heardLang != "" {
				resolvedLang = heardLang
			}
		} else {
			text, _ = t.decodeWholeIn(buf, resolvedLang)
		}
	} else {
		var ok bool
		if isAuto {
			resolvedLang, fellBack = dominantChunkLang(chunkResults, resolvedLang)
		}
		text, ok = t.assembleChunked(buf, sealedEnd, chunkResults, tailCuts, resolvedLang)
		if !ok {
			if isAuto {
				var heardLang string
				text, heardLang, fellBack = t.decodeWholeAuto(buf)
				if heardLang != "" {
					resolvedLang = heardLang
				}
			} else {
				text, _ = t.decodeWholeIn(buf, resolvedLang)
			}
		}
	}
	if m != nil {
		assembleMS = msSince(assembleStart)
	}

	if isAuto && resolvedLang != "" && !strings.EqualFold(resolvedLang, "auto") {
		t.sessionLang = resolvedLang
		t.sessionFell = fellBack
		if strings.TrimSpace(text) != "" {
			t.autoLang.Record(resolvedLang, fellBack)
		}
	} else if norm := NormalizeLanguageCode(t.recordingPack); norm != "" {
		t.sessionLang = norm
	}

	var postStart time.Time
	if m != nil {
		t.lastRawText = text
		postStart = time.Now()
	}
	finalText := t.postProcess(text, buf, resolvedLang)
	if m != nil {
		postProcessMS = msSince(postStart)
		m.setStopTimings(len(buf), chunkDrainMS, previewJoinMS, assembleMS, postProcessMS, len(chunkResults), fellBack || t.sessionFell)
		if m.trace {
			m.recordTrace(TraceEvent{
				Event:        "final",
				Stage:        "stop",
				DetectedLang: t.sessionLang,
				Samples:      len(buf),
				DurationS:    float64(len(buf)) / float64(SampleRate),
				ElapsedMS:    chunkDrainMS + previewJoinMS + assembleMS + postProcessMS,
				OutputRunes:  len([]rune(finalText)),
				ChunkIndex:   len(chunkResults),
			})
		}
	}
	return finalText
}

func (t *Transcriber) decodeWholeAuto(buf []float32) (string, string, bool) {
	if len(buf) > maxOfflineSamples {
		pieces := SplitAtQuietMidpoints(buf, maxOfflineSeconds, 14)
		var texts []string
		resolvedLang := ""
		fellBack := false
		for idx, p := range pieces {
			if len(p) < minCommitSamples {
				continue
			}
			var raw string
			if idx == 0 || resolvedLang == "" {
				var rLang string
				raw, rLang, fellBack = t.decodeAutoConstrained(p, nil)
				if rLang != "" {
					resolvedLang = rLang
				}
			} else {
				raw, _ = t.decodeCommitIn(p, resolvedLang, nil)
			}
			raw = StripStageTags(raw)
			if s := strings.TrimSpace(raw); s != "" {
				texts = append(texts, s)
			}
		}
		return strings.Join(texts, " "), resolvedLang, fellBack
	}
	trimmed, heard := t.vad.TrimWhisperEdges(buf)
	if !heard {
		return "", "", false
	}
	if len(trimmed) < minCommitSamples {
		trimmed = buf
	}
	raw, resolved, fellBack := t.decodeAutoConstrained(trimmed, nil)
	raw = StripStageTags(raw)
	return raw, resolved, fellBack
}

func (t *Transcriber) decodeWholeIn(buf []float32, lang string) (string, string) {
	if len(buf) > maxOfflineSamples {
		pieces := SplitAtQuietMidpoints(buf, maxOfflineSeconds, 14)
		var texts []string
		heardLang := ""
		for _, p := range pieces {
			if len(p) < minCommitSamples {
				continue
			}
			raw, hl := t.decodeCommitIn(p, lang, nil)
			if hl != "" {
				heardLang = hl
			}
			raw = StripStageTags(raw)
			if s := strings.TrimSpace(raw); s != "" {
				texts = append(texts, s)
			}
		}
		return strings.Join(texts, " "), heardLang
	}
	trimmed, heard := t.vad.TrimWhisperEdges(buf)
	if !heard {
		return "", ""
	}
	if len(trimmed) < minCommitSamples {
		trimmed = buf
	}
	raw, heardLang := t.decodeCommitIn(trimmed, lang, nil)
	raw = StripStageTags(raw)
	return raw, heardLang
}

func (t *Transcriber) decodeChunkTail(buf []float32, sealedEnd int, tailCuts []int, lang string) string {
	tail := TrimChunkEdges(buf[sealedEnd:])
	if len(tail) < minCommitSamples {
		return ""
	}
	if len(tail) > maxOfflineSamples {
		if len(tailCuts) > 0 && NormalizeLanguageCode(lang) == "hi" {
			models := t.availableCommitModels(nil)
			if models.qwenHi || models.qwen {
				// Keep the pause boundaries the live segmenter already found.
				// Re-splitting this Hindi tail can shift it into a phrase and
				// cause repeated output until Qwen hits its token limit.
				var text []string
				pieces := queuedTailPieces(buf, sealedEnd, tailCuts)
				if m := t.metrics.Load(); m != nil && m.trace {
					m.recordTrace(TraceEvent{
						Event:       "queued_tail",
						Stage:       "assemble",
						StartSample: sealedEnd,
						EndSample:   len(buf),
						ChunkIndex:  len(pieces),
						Reason:      "preserve_pause_cuts",
					})
				}
				for _, piece := range pieces {
					raw, _ := t.decodeWholeIn(piece, lang)
					text = append(text, raw)
				}
				return joinNonEmpty(text)
			}
		}
		text, _ := t.decodeWholeIn(tail, lang)
		return text
	}
	trimmed, heard := t.vad.TrimWhisperEdges(tail)
	if len(trimmed) < minCommitSamples {
		return ""
	}
	text, _ := t.decodeCommitIn(trimmed, lang, nil)
	return StripStageTags(DropSilencePhrase(!heard, text))
}

func (t *Transcriber) assembleChunked(buf []float32, sealedEnd int, chunks []chunkResult, tailCuts []int, lang string) (string, bool) {
	tailText := t.decodeChunkTail(buf, sealedEnd, tailCuts, lang)

	chunkTexts := make([]string, len(chunks))
	targetNorm := NormalizeLanguageCode(lang)
	for i, ch := range chunks {
		if targetNorm != "" && targetNorm != "auto" && NormalizeLanguageCode(ch.lang) != "" && NormalizeLanguageCode(ch.lang) != targetNorm && ch.end > ch.start && ch.end <= len(buf) {
			span := TrimChunkEdges(buf[ch.start:ch.end])
			if len(span) >= minCommitSamples {
				if m := t.metrics.Load(); m != nil && m.trace {
					m.recordTrace(TraceEvent{
						Event:         "outlier_retry",
						Stage:         "assemble",
						ChunkIndex:    i,
						StartSample:   ch.start,
						EndSample:     ch.end,
						RequestedLang: targetNorm,
						DetectedLang:  ch.lang,
						Reason:        "language_mismatch",
					})
				}
				raw, _ := t.decodeCommitIn(span, lang, nil)
				raw = StripStageTags(DropSilencePhrase(ch.unheard, raw))
				if strings.TrimSpace(raw) != "" {
					chunkTexts[i] = strings.TrimSpace(raw)
					continue
				}
			}
		}
		chunkTexts[i] = ch.text
	}
	tailNonEmpty := strings.TrimSpace(tailText) != ""
	windows := SeamWindows(chunkTexts, tailNonEmpty)
	if len(windows) == 0 {
		pieces := append(chunkTexts, tailText)
		return joinNonEmpty(pieces), true
	}

	pieces := make([]string, 0, len(chunks)+1)
	cursor := 0
	tailConsumed := false
	totalPieces := len(chunks)
	if tailNonEmpty {
		totalPieces++
	}

	pieceEnd := func(end int) int {
		if end > len(chunks) {
			return len(buf)
		}
		return chunks[end-1].end
	}
	for _, win := range windows {
		start, end := max(cursor, win[0]), win[1]
		if end-start < 2 || pieceEnd(end)-chunks[start].start > maxOfflineSamples {
			continue
		}
		for cursor < start {
			pieces = append(pieces, chunkTexts[cursor])
			cursor++
		}

		for {
			spanStart := chunks[start].start
			spanEnd := pieceEnd(end)
			spanAudio := TrimChunkEdges(buf[spanStart:spanEnd])
			winTrimmed, winHeard := t.vad.TrimWhisperEdges(spanAudio)
			if len(winTrimmed) < minCommitSamples {
				winTrimmed = spanAudio
			}
			if m := t.metrics.Load(); m != nil && m.trace {
				m.recordTrace(TraceEvent{
					Event:       "seam_retry",
					Stage:       "assemble",
					StartSample: spanStart,
					EndSample:   spanEnd,
					Samples:     len(winTrimmed),
					Reason:      "question_mark_seam",
				})
			}
			rawWin, _ := t.decodeCommitIn(winTrimmed, lang, nil)
			winText := StripStageTags(DropSilencePhrase(!winHeard, rawWin))
			if strings.TrimSpace(winText) == "" {
				// Fallback to whole clip rather than silently dropping a seam clause.
				return "", false
			}
			if end < totalPieces && AsksAtSeam(winText) && pieceEnd(end+1)-spanStart <= maxOfflineSamples {
				end++
				continue
			}
			pieces = append(pieces, winText)
			tailConsumed = end > len(chunks)
			break
		}
		cursor = end
	}

	for cursor < len(chunks) {
		pieces = append(pieces, chunkTexts[cursor])
		cursor++
	}
	if !tailConsumed && tailNonEmpty {
		pieces = append(pieces, tailText)
	}
	return joinNonEmpty(pieces), true
}

func joinNonEmpty(pieces []string) string {
	var kept []string
	for _, p := range pieces {
		if s := strings.TrimSpace(p); s != "" {
			kept = append(kept, s)
		}
	}
	return strings.Join(kept, " ")
}

func (t *Transcriber) polishPartial(text, lang string) string {
	text = StripStageTags(strings.TrimSpace(text))
	if text == "" {
		return ""
	}
	text = ApplySpokenFormatting(text)
	text = ApplySpokenSymbols(text, lang)
	if t.stripFillers.Load() {
		text = StripFillersForLanguage(text, lang)
	}
	text = CleanDisfluencies(text, lang)
	text = ApplyInverseTextNorm(text, lang)
	text = StripSubtitleCredits(text)
	text = strings.TrimSpace(text)
	if text == "" {
		return ""
	}
	var allWords []string
	vocab := t.mergedVocab.Load()
	if vocab != nil {
		allWords = vocab.Words()
	}
	text = ApplyTechWords(text, lang, allWords)
	if vocab != nil {
		text = vocab.Apply(text, "")
	}
	if strings.EqualFold(NormalizeLanguageCode(lang), "hinglish") {
		text = TransliterateDevanagariToHinglish(text)
		if vocab != nil {
			text = vocab.Apply(text, "")
		}
	} else if strings.EqualFold(NormalizeLanguageCode(lang), "hi") {
		text = NormalizeHindi(text)
	}
	text = ApplyEnglishCasing(text, lang, allWords)
	return strings.TrimSpace(text)
}

func (t *Transcriber) postProcess(text string, fullAudio []float32, lang string) string {
	text = StripStageTags(strings.TrimSpace(text))
	if text == "" {
		return ""
	}
	if lang == "" {
		lang = t.recordingPack
	}
	text = ApplySpokenFormatting(text)
	text = ApplySpokenSymbols(text, lang)
	if t.stripFillers.Load() {
		text = StripFillersForLanguage(text, lang)
	}
	text = CleanDisfluencies(text, lang)
	if strings.EqualFold(NormalizeLanguageCode(lang), "hinglish") {
		text = NormalizeHindi(text)
		text = TransliterateDevanagariToHinglish(text)
	}
	text = ApplyInverseTextNorm(text, lang)
	text = StripSubtitleCredits(text)
	text = strings.TrimSpace(text)
	if text == "" {
		return ""
	}
	var allWords []string
	vocab := t.mergedVocab.Load()
	if vocab != nil {
		allWords = vocab.Words()
	}
	text = ApplyTechWords(text, lang, allWords)
	if vocab != nil {
		var ctcHint string
		if t.ctc != nil && len(allWords) > 0 {
			var hints []string
			for _, piece := range SplitAtQuietMidpoints(fullAudio, maxOfflineSeconds, 14) {
				hints = append(hints, t.decodeCTC(piece))
			}
			ctcHint = joinNonEmpty(hints)
		}
		text = vocab.Apply(text, ctcHint)
	}
	if strings.EqualFold(NormalizeLanguageCode(lang), "hi") {
		text = NormalizeHindi(text)
	}
	text = ApplyEnglishCasing(text, lang, allWords)
	return strings.TrimSpace(text)
}

// Close releases all recognizers.
func (t *Transcriber) Close() {
	t.closed = true
	t.Cancel()
	if t.online != nil {
		sherpa.DeleteOnlineRecognizer(t.online)
		t.online = nil
	}
	t.offlineMu.Lock()
	if t.offline != nil {
		off := t.offline
		t.native.do(func() {
			sherpa.DeleteOfflineRecognizer(off)
		})
		t.offline = nil
	}
	t.parakeet.setDirOn(t.native, "")
	t.qwen3.setDirOn(t.native, "")
	t.qwen3Hi.setDirOn(t.native, "")
	t.offlineAudio = nil
	if t.ctc != nil {
		ctc := t.ctc
		t.native.do(func() {
			sherpa.DeleteOfflineRecognizer(ctc)
		})
		t.ctc = nil
	}
	t.offlineMu.Unlock()
	t.slidMu.Lock()
	if t.slid != nil {
		slid := t.slid
		t.native.do(func() {
			slid.close()
		})
		t.slid = nil
	}
	t.slidAttempted = true
	t.slidMu.Unlock()
	if t.vad != nil {
		t.vad.Close()
		t.vad = nil
	}
	t.native.close()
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
