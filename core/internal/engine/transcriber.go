// Package engine implements dedub's two-pass transcription (ARCHITECTURE.md §2):
// a streaming Zipformer recognizer emits live partial text while the user
// speaks, and a best-model commit pass re-decodes the whole utterance on
// stop to produce the final text.
//
// Both recognizers come from sherpa-onnx (k2-fsa). On darwin the Go module
// bundles prebuilt dylibs, so no manual library vendoring is needed.
package engine

import (
	"context"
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
	modelsDir       string
	hw              HardwareProfile
	qualityMode     string
	language        string
	packLanguage    string
	recordingPack   string
	autoLang        *AutoLanguageTracker
	onlineMu        sync.Mutex
	online          *sherpa.OnlineRecognizer
	native          *nativeThread
	offlineMu       sync.Mutex
	offlineAudio    []float32 // reusable padded input, owned by offlineMu
	whisper         optionalOfflineModel
	parakeet        optionalOfflineModel
	qwen3           optionalOfflineModel
	qwen3Hi         optionalOfflineModel
	ctc             *sherpa.OfflineRecognizer
	slidMu          sync.Mutex
	slid            *nativeSLID
	slidAttempted   bool
	vad             *SpeechDetector
	stream          *sherpa.OnlineStream
	closed          atomic.Bool
	committed       string    // text finalized by endpoint rules within the utterance
	buf             []float32 // full utterance audio at SampleRate, for commit/seam passes
	chunks          *chunkSession
	live            *liveSession
	sessionLang     string
	sessionFell     bool
	vocab           *Vocabulary
	sessionWords    []string
	mergedVocab     atomic.Pointer[Vocabulary]
	stripFillers    atomic.Bool
	cleanupMode     atomic.Value
	smartCleaner    *SmartCleaner
	cleanupMu       sync.Mutex
	cleanupCancel   context.CancelFunc
	lastCleanup     atomic.Pointer[SmartCleanOutcome]
	diagnostics     atomic.Bool
	metrics         atomic.Pointer[metricsCollector]
	lastRawText     string
	activeSession   atomic.Bool
	stopPending     atomic.Bool
	idleMu          sync.Mutex
	idleTimeout     time.Duration
	deepIdleTimeout time.Duration
	idleTimer       *time.Timer
	deepIdleTimer   *time.Timer
	smartIdleTimer  *time.Timer
	idleGen         uint64
	warmWg          sync.WaitGroup
	idleWg          sync.WaitGroup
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

type langSegment struct {
	text string
	lang string
}

type chunkResult struct {
	index    int
	start    int
	end      int
	text     string
	lang     string
	segments []langSegment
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
	if !hasWhisperModel(whisperDir) {
		return nil, fmt.Errorf("commit recognizer: no whisper model in %s (run `just models`?)", whisperDir)
	}
	lightIdle, deepIdle := hw.IdleUnloadDelays()
	t := &Transcriber{
		modelsDir:       modelsDir,
		hw:              hw,
		qualityMode:     qualityMode,
		language:        whisperLang(language),
		packLanguage:    language,
		autoLang:        NewAutoLanguageTracker(allowedLanguages),
		native:          newNativeThread(),
		whisper:         optionalOfflineModel{dir: whisperDir},
		parakeet:        optionalOfflineModel{dir: ResolveParakeetDir(modelsDir, qualityMode, hw)},
		qwen3:           optionalOfflineModel{dir: ResolveQwen3Dir(modelsDir, qualityMode, hw)},
		qwen3Hi:         optionalOfflineModel{dir: ResolveQwen3HiDir(modelsDir, qualityMode, hw)},
		smartCleaner:    NewSmartCleaner(modelsDir, hw.Threads),
		idleTimeout:     lightIdle,
		deepIdleTimeout: deepIdle,
	}
	t.cleanupMode.Store(CleanupModeDeterministic)
	if err := t.warmOnlineForPack(language, t.autoLang.Allowed()); err != nil {
		t.native.close()
		return nil, err
	}
	t.native.do(func() {
		t.ctc = tryNewCTC(filepath.Join(modelsDir, "ctc"), hw.Threads)
	})
	t.vad = tryNewSpeechDetector(modelsDir)
	t.offlineMu.Lock()
	t.warmPackModels()
	t.offlineMu.Unlock()
	t.stripFillers.Store(true)
	t.scheduleIdleTimers()
	return t, nil
}

func needsEnglishStreaming(pack string, allowed []string) bool {
	pack = strings.TrimSpace(pack)
	return strings.EqualFold(pack, "en") || strings.EqualFold(pack, "auto") && AllParakeetEuropean(allowed)
}

func (t *Transcriber) warmOnlineForPack(pack string, allowed []string) error {
	t.onlineMu.Lock()
	defer t.onlineMu.Unlock()
	if t.closed.Load() {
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

func tryNewWhisper(dir string, threads int) *sherpa.OfflineRecognizer {
	rec, err := newOffline(dir, threads)
	if err != nil {
		return nil
	}
	return rec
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
func (t *Transcriber) qwen3Loaded() bool {
	return t.qwen3.rec != nil
}

func (t *Transcriber) qwen3HiLoaded() bool {
	return t.qwen3Hi.rec != nil
}

func (t *Transcriber) warmPackModels() {
	t.warmPackModelsWithOptions(nil, false)
}

func (t *Transcriber) warmPackModelsWithOptions(abortFn func() bool, manageLock bool) {
	withLock := func(fn func()) {
		if manageLock {
			t.offlineMu.Lock()
			defer t.offlineMu.Unlock()
		}
		fn()
	}
	aborted := func() bool {
		return abortFn != nil && abortFn()
	}
	pack := NormalizeLanguageCode(t.packLanguage)
	if strings.EqualFold(strings.TrimSpace(t.packLanguage), "auto") {
		allowed := t.autoLang.Allowed()
		if len(allowed) == 1 {
			pack = allowed[0]
		} else {
			isEuroOnly := false
			withLock(func() {
				if len(allowed) == 0 || slices.ContainsFunc(allowed, IsParakeetEuropean) || slicesContains(allowed, "hinglish") {
					t.parakeet.loadOn(t.native, t.hw.Threads, tryNewParakeet, nil)
				} else {
					t.parakeet.unloadOn(t.native)
				}
				if t.parakeet.rec != nil && AllParakeetEuropean(allowed) {
					t.whisper.unloadOn(t.native)
					t.qwen3Hi.unloadOn(t.native)
					t.qwen3.unloadOn(t.native)
					isEuroOnly = true
				}
			})
			if isEuroOnly {
				t.slidMu.Lock()
				t.loadSLID()
				t.slidMu.Unlock()
				return
			}
			if aborted() {
				return
			}
			withLock(func() {
				t.qwen3.loadOn(t.native, t.hw.Threads, tryNewQwen3, nil)
			})
			if aborted() {
				return
			}
			withLock(func() {
				// Adaptive Auto residency: defer Qwen3-1.7B at cold startup unless Hindi
				// was already selected or the allowed set excludes Hindi/Hinglish. Keep an
				// already-warm 1.7B resident across alternating English/Hindi turns; idle
				// timers handle inactivity unloading.
				wantsHi := len(allowed) == 0 || slicesContains(allowed, "hi") || slicesContains(allowed, "hinglish")
				if t.autoLang.LastPicked() == "hi" && wantsHi {
					t.qwen3Hi.loadOn(t.native, t.hw.Threads, tryNewQwen3, nil)
				} else if !wantsHi {
					t.qwen3Hi.unloadOn(t.native)
				}
				if t.qwen3.rec == nil && t.qwen3Hi.rec == nil {
					t.whisper.loadOn(t.native, t.hw.Threads, tryNewWhisper, nil)
				} else {
					t.whisper.unloadOn(t.native)
				}
			})
			return
		}
	}
	if !IsParakeetEuropean(pack) && pack != "hinglish" {
		withLock(func() {
			t.parakeet.unloadOn(t.native)
		})
	}
	switch pack {
	case "hi":
		t.unloadSLID()
		withLock(func() {
			t.whisper.unloadOn(t.native)
			if t.qwen3Hi.dir != "" {
				t.qwen3Hi.loadOn(t.native, t.hw.Threads, tryNewQwen3, nil)
				t.qwen3.unloadOn(t.native)
			} else if t.qwen3.dir != "" {
				t.qwen3.loadOn(t.native, t.hw.Threads, tryNewQwen3, nil)
			} else {
				t.whisper.loadOn(t.native, t.hw.Threads, tryNewWhisper, nil)
			}
		})
	case "hinglish":
		t.unloadSLID()
		withLock(func() {
			// Defer Whisper Turbo until a multi-clause/long (>2.2s) Hinglish clause
			// needs mixed Romanized decoding, while keeping an already-loaded Turbo
			// resident until idle unload or a pack switch. On >=24 GiB Macs use
			// Qwen3-1.7B as the sole Qwen model (eliminating 0.6B + 1.7B simultaneous
			// residency), and load it first so short post-idle wakeups never block Stop().
			if t.qwen3Hi.dir != "" {
				t.qwen3.unloadOn(t.native)
				t.qwen3Hi.loadOn(t.native, t.hw.Threads, tryNewQwen3, nil)
			} else if t.qwen3.dir != "" {
				t.qwen3.loadOn(t.native, t.hw.Threads, tryNewQwen3, nil)
			} else {
				t.whisper.loadOn(t.native, t.hw.Threads, tryNewWhisper, nil)
			}
		})
		if aborted() {
			return
		}
		withLock(func() {
			t.parakeet.loadOn(t.native, t.hw.Threads, tryNewParakeet, nil)
		})
	case "en":
		t.unloadSLID()
		withLock(func() {
			t.parakeet.loadOn(t.native, t.hw.Threads, tryNewParakeet, nil)
			if t.parakeet.rec == nil {
				t.qwen3.loadOn(t.native, t.hw.Threads, tryNewQwen3, nil)
				if t.qwen3.rec == nil {
					t.whisper.loadOn(t.native, t.hw.Threads, tryNewWhisper, nil)
				} else {
					t.whisper.unloadOn(t.native)
				}
			} else {
				t.whisper.unloadOn(t.native)
				t.qwen3Hi.unloadOn(t.native)
				t.qwen3.unloadOn(t.native)
			}
		})
	default:
		withLock(func() {
			if IsParakeetEuropean(pack) {
				t.parakeet.loadOn(t.native, t.hw.Threads, tryNewParakeet, nil)
			}
			if IsParakeetEuropean(pack) && t.parakeet.rec != nil {
				t.whisper.unloadOn(t.native)
				t.qwen3Hi.unloadOn(t.native)
				t.qwen3.unloadOn(t.native)
			} else {
				t.whisper.loadOn(t.native, t.hw.Threads, tryNewWhisper, nil)
			}
		})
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
	if t.closed.Load() {
		return
	}
	t.cancelIdleTimers()
	t.stopPending.Store(false)
	t.activeSession.Store(true)
	t.recordingPack = t.packLanguage
	t.sessionLang = NormalizeLanguageCode(t.recordingPack)
	_ = t.warmOnlineForPack(t.recordingPack, t.autoLang.Allowed())
	t.chunks = t.newChunkSession()
	t.live = t.newLiveSession()
	t.onlineMu.Lock()
	if t.online != nil && t.useFastEnglishStream() {
		t.stream = sherpa.NewOnlineStream(t.online)
	}
	t.onlineMu.Unlock()
	t.startAsyncWarm()
}

// Cancel discards recording work and joins workers before releasing session
// resources. A decode already inside sherpa-onnx must return on its own.
func (t *Transcriber) Cancel() {
	t.activeSession.Store(false)
	t.cancelActiveCleanup()
	t.cancelIdleTimers()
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
	if !t.closed.Load() {
		t.scheduleIdleTimers()
	}
}

func (t *Transcriber) releaseOnlineStream() {
	t.onlineMu.Lock()
	if t.stream != nil {
		sherpa.DeleteOnlineStream(t.stream)
		t.stream = nil
	}
	t.onlineMu.Unlock()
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

	t.onlineMu.Lock()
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
	t.onlineMu.Unlock()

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

	t.onlineMu.Lock()
	if liveTail == "" && t.useFastEnglishStream() && t.online != nil && t.stream != nil {
		rawFast := strings.TrimSpace(t.committed + " " + t.online.GetResult(t.stream).Text)
		if rawFast != "" {
			liveTail = t.polishPartial(formatZipformerLive(rawFast), "en")
		}
	}
	t.onlineMu.Unlock()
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
		hiStreak := 0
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
			var segs []langSegment
			fellBack := false
			if len(trimmed) >= minCommitSamples {
				if strings.EqualFold(strings.TrimSpace(language), "auto") {
					segs, lang, fellBack = t.decodeAutoConstrainedSegmentsWithHint(trimmed, nil, 0, hiStreak > 0)
					text = joinSegmentTexts(segs)
					if lang == "hi" && strings.TrimSpace(text) != "" {
						hiStreak++
					} else {
						hiStreak = 0
					}
				} else {
					text, _ = t.decodeCommitIn(trimmed, language, nil)
				}
				text = DropSilencePhrase(!heard, text)
				text = StripStageTags(text)
				if len(segs) > 0 {
					segs = cleanSegmentsSilenceAndTags(segs, !heard)
					text = joinSegmentTexts(segs)
				}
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
				segments: segs,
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

// SetDiagnosticsEnabled toggles collection of extra local comparison strings
// (such as deterministic alongside Smart Cleanup) for opt-in user diagnostics.
func (t *Transcriber) SetDiagnosticsEnabled(enabled bool) {
	t.diagnostics.Store(enabled)
}

// SetCleanupMode sets the post-ASR cleanup mode ("deterministic", "smart_local", or "off").
// Switching to "smart_local" prewarms the offline llama-server asynchronously when idle;
// switching away unloads it to reclaim memory.
func (t *Transcriber) SetCleanupMode(mode string) {
	norm := NormalizeCleanupMode(mode)
	t.cleanupMode.Store(norm)
	if t.smartCleaner == nil {
		return
	}
	if norm == CleanupModeSmartLocal {
		if !t.activeSession.Load() && !t.stopPending.Load() && !t.closed.Load() {
			t.smartCleaner.PrewarmAsync()
		}
	} else {
		t.smartCleaner.Unload()
	}
}

// CleanupMode returns the active post-ASR cleanup mode.
func (t *Transcriber) CleanupMode() string {
	if v, ok := t.cleanupMode.Load().(string); ok && v != "" {
		return v
	}
	return CleanupModeDeterministic
}

// SmartCleanupAvailable reports whether offline experimental Smart Cleanup
// runtime and GGUF checkpoint are available on disk.
func (t *Transcriber) SmartCleanupAvailable() bool {
	return t.smartCleaner != nil && t.smartCleaner.Available()
}

// SmartCleanupModel returns the resolved Smart Cleanup GGUF checkpoint label.
func (t *Transcriber) SmartCleanupModel() string {
	if t.smartCleaner == nil {
		return ""
	}
	return t.smartCleaner.ModelLabel()
}

// LastCleanupOutcome returns the raw text and Smart Cleanup outcome from the most recent Stop().
func (t *Transcriber) LastCleanupOutcome() (rawText string, outcome SmartCleanOutcome, ok bool) {
	p := t.lastCleanup.Load()
	if p == nil {
		return "", SmartCleanOutcome{}, false
	}
	return t.lastRawText, *p, true
}

func (t *Transcriber) setActiveCleanupCancel(cancel context.CancelFunc) {
	t.cleanupMu.Lock()
	t.cleanupCancel = cancel
	t.cleanupMu.Unlock()
}

func (t *Transcriber) cancelActiveCleanup() {
	t.cleanupMu.Lock()
	cancel := t.cleanupCancel
	t.cleanupCancel = nil
	t.cleanupMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// SetAllowedLanguages sets the subset of languages Auto mode is permitted to infer.
func (t *Transcriber) SetAllowedLanguages(codes []string) error {
	if err := t.warmOnlineForPack(t.packLanguage, normalizeLanguageList(codes)); err != nil {
		return err
	}
	t.autoLang.SetAllowed(codes)
	if strings.EqualFold(strings.TrimSpace(t.packLanguage), "auto") {
		t.cancelIdleTimers()
		t.offlineMu.Lock()
		t.warmPackModels()
		t.offlineMu.Unlock()
		t.scheduleIdleTimers()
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
	hasTurbo := strings.Contains(filepath.Base(t.whisper.dir), "turbo")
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
		WhisperModel:            modelLabelFromDir(t.whisper.dir),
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
	if !hasWhisperModel(nextWhisper) {
		return fmt.Errorf("commit recognizer: no whisper model in %s", nextWhisper)
	}
	nextParakeet := ResolveParakeetDir(t.modelsDir, norm, t.hw)
	nextQwen3 := ResolveQwen3Dir(t.modelsDir, norm, t.hw)
	nextQwen3Hi := ResolveQwen3HiDir(t.modelsDir, norm, t.hw)

	t.cancelIdleTimers()
	t.offlineMu.Lock()
	defer func() {
		t.offlineMu.Unlock()
		t.scheduleIdleTimers()
	}()

	if nextWhisper != t.whisper.dir {
		t.whisper.setDirOn(t.native, nextWhisper)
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
	t.cancelIdleTimers()
	t.offlineMu.Lock()
	t.packLanguage = language
	t.language = whisperLang(language)
	t.warmPackModels()
	t.offlineMu.Unlock()
	t.scheduleIdleTimers()
	return nil
}

func (t *Transcriber) loadSLID() {
	if !t.slidAttempted {
		t.slidAttempted = true
		// SLID prefers the 80-mel Whisper Small models. Turbo uses 128 mel bins.
		t.native.do(func() {
			t.slid = tryNewSLID(filepath.Join(t.modelsDir, "whisper"), t.whisper.dir, t.hw.Threads)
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
	native := t.native
	native.do(func() {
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
	whisperRec := t.whisper.loadOn(t.native, t.hw.Threads, tryNewWhisper, preview)
	if whisperRec == nil || preview.stopped() {
		return "", ""
	}
	padded := t.paddedOfflineAudio(samples, SampleRate/100)
	var decodeStart time.Time
	if m != nil {
		decodeStart = time.Now()
	}
	var r *sherpa.OfflineRecognizerResult
	t.native.do(func() {
		s := sherpa.NewOfflineStream(whisperRec)
		defer sherpa.DeleteOfflineStream(s)
		if langOpt != "" {
			s.SetOption("language", langOpt)
		}
		// Devanagari, CJK, and rapid speech exceed Whisper's default 6 tokens/sec cap.
		s.SetOption("max_tokens_per_second", maxTokPerSec)
		s.SetOption("max_context_tokens", "224")
		// Ten milliseconds of leading silence preserve onset alignment.
		s.AcceptWaveform(SampleRate, padded)
		whisperRec.Decode(s)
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
		modelName := modelLabelFromDir(t.whisper.dir)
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
	return SuppressAIEchoes(strings.TrimSpace(r.Text), samples, len(r.Tokens), 224), lang
}

func joinSegmentTexts(segs []langSegment) string {
	var parts []string
	for _, s := range segs {
		if t := strings.TrimSpace(s.text); t != "" {
			parts = append(parts, t)
		}
	}
	return strings.Join(parts, " ")
}

func cleanSegmentsSilenceAndTags(segs []langSegment, unheard bool) []langSegment {
	out := make([]langSegment, 0, len(segs))
	for _, s := range segs {
		txt := strings.TrimSpace(StripStageTags(DropSilencePhrase(unheard, s.text)))
		if txt == "" {
			continue
		}
		out = append(out, langSegment{text: txt, lang: s.lang})
	}
	return out
}

func summarizeSegmentLang(segs []langSegment, fallback string) string {
	hasEn := false
	hasHi := false
	hasHinglish := false
	first := ""
	counts := make(map[string]int)
	bestLang := ""
	bestCount := 0
	for _, s := range segs {
		if strings.TrimSpace(s.text) == "" {
			continue
		}
		norm := NormalizeLanguageCode(s.lang)
		if norm == "" || norm == "auto" {
			continue
		}
		if first == "" {
			first = norm
		}
		switch norm {
		case "en":
			hasEn = true
		case "hi":
			hasHi = true
		case "hinglish":
			hasHinglish = true
		}
		counts[norm]++
		if counts[norm] > bestCount {
			bestCount = counts[norm]
			bestLang = norm
		}
	}
	if hasHinglish {
		return "hinglish"
	}
	if hasHi && hasEn {
		return "hi"
	}
	if bestLang != "" {
		return bestLang
	}
	if first != "" {
		return first
	}
	return fallback
}

func (t *Transcriber) decodeAutoConstrained(samples []float32, preview *liveSession) (string, string, bool) {
	segs, lang, fellBack := t.decodeAutoConstrainedSegments(samples, preview, 0)
	return joinSegmentTexts(segs), lang, fellBack
}

func (t *Transcriber) decodeAutoConstrainedSegments(samples []float32, preview *liveSession, depth int) ([]langSegment, string, bool) {
	return t.decodeAutoConstrainedSegmentsWithHint(samples, preview, depth, false)
}

func (t *Transcriber) decodeAutoConstrainedSegmentsWithHint(samples []float32, preview *liveSession, depth int, preferHiDirect bool) ([]langSegment, string, bool) {
	if len(samples) < minCommitSamples || preview.stopped() {
		return nil, "", false
	}
	allowed := t.autoLang.Allowed()
	if len(allowed) == 1 {
		txt, _ := t.decodeCommitIn(samples, allowed[0], preview)
		if strings.TrimSpace(txt) == "" {
			return nil, allowed[0], false
		}
		return []langSegment{{text: txt, lang: allowed[0]}}, allowed[0], false
	}
	models := t.availableCommitModels(preview)
	if len(allowed) >= 2 && AllParakeetEuropean(allowed) && models.parakeet {
		rawLang := t.detectSpokenLanguage(samples, preview)
		resolved, _, fellBack := t.autoLang.Resolve(rawLang)
		txt, _ := t.decodeCommitIn(samples, resolved, preview)
		if strings.TrimSpace(txt) == "" {
			return nil, resolved, fellBack
		}
		return []langSegment{{text: txt, lang: resolved}}, resolved, fellBack
	}

	if preferHiDirect && preview == nil && depth == 0 && models.qwenHi && slicesContains(allowed, "hi") {
		hiClean := stripDisallowedScriptTokens(t.decodeQwen3Hindi(samples, preview), allowed)
		if containsDevanagari(hiClean) {
			if segs, lang, ok := t.acceptQwenHiResult(hiClean, allowed); ok {
				return segs, lang, false
			}
		}
	}

	if models.qwen {
		if segs, lang, fellBack, handled := t.decodeQwenAutoSegments(samples, allowed, models, preview, depth); handled {
			return segs, lang, fellBack
		}
	}

	// Fallback when Qwen3-ASR is unavailable (e.g., compact tier): let
	// Whisper Large v3 Turbo detect and decode directly in one pass.
	text, heardLang := t.decodeWhisperRaw(samples, "", preview)
	resolved, opt, fellBack := t.autoLang.Resolve(heardLang)

	if resolved == "hi" && slicesContains(allowed, "en") && hasOnlyLatinLetters(text) {
		if pTxt, ok, _ := t.tryParakeetChecked(samples, "en", preview); ok {
			return []langSegment{{text: pTxt, lang: "en"}}, "en", false
		}
		return []langSegment{{text: text, lang: "en"}}, "en", false
	}

	remapped := resolved != "" && resolved != heardLang
	scriptMismatch := text != "" && hasScriptMismatch(text, resolved)

	if remapped && opt != "" {
		redecoded, _ := t.decodeCommitIn(samples, opt, preview)
		if redecoded != "" && !hasScriptMismatch(redecoded, resolved) {
			return []langSegment{{text: redecoded, lang: resolved}}, resolved, false
		}
	}

	if fellBack || text == "" || scriptMismatch {
		if slidLang := t.detectSpokenLanguage(samples, preview); slidLang != "" {
			sResolved, sOpt, sFell := t.autoLang.Resolve(slidLang)
			if !sFell && sResolved != "" {
				redecoded, _ := t.decodeCommitIn(samples, sOpt, preview)
				if redecoded != "" && !hasScriptMismatch(redecoded, sResolved) {
					return []langSegment{{text: redecoded, lang: sResolved}}, sResolved, false
				}
			}
		}
	}

	if !fellBack && !scriptMismatch && !remapped && resolved != "" {
		if IsParakeetEuropean(resolved) && !strings.EqualFold(resolved, "hinglish") {
			if pTxt, ok, ran := t.tryParakeetChecked(samples, resolved, preview); ran {
				if ok {
					return []langSegment{{text: pTxt, lang: resolved}}, resolved, false
				}
				return nil, resolved, false
			}
		}
		return []langSegment{{text: text, lang: resolved}}, resolved, false
	}
	if opt != "" || resolved != "" {
		redecoded, _ := t.decodeCommitIn(samples, opt, preview)
		if redecoded != "" && !hasScriptMismatch(redecoded, resolved) {
			return []langSegment{{text: redecoded, lang: resolved}}, resolved, fellBack || scriptMismatch
		}
		if hasScriptMismatch(text, resolved) {
			return nil, resolved, true
		}
	}
	if strings.TrimSpace(text) == "" {
		return nil, resolved, fellBack
	}
	return []langSegment{{text: text, lang: resolved}}, resolved, fellBack
}

func (t *Transcriber) decodeQwenAutoSegments(samples []float32, allowed []string, models commitModelAvailability, preview *liveSession, depth int) ([]langSegment, string, bool, bool) {
	probe := samples
	probedPrefix := false
	if len(samples) > 3*SampleRate+SampleRate/2 {
		probe = samples[:3*SampleRate]
		probedPrefix = true
	}

	headRaw := t.decodeQwen3(probe, preview)
	headTxt := stripDisallowedScriptTokens(headRaw, allowed)
	headLang := inferQwenAutoLang(headTxt, allowed)

	// On non-provisional chunks where a European-only decoder might drop trailing
	// Hindi (>= 4.5s) or long >= 10s chunks may switch into English, check tail
	// (and midpoint on >= 12s European chunks) so switches are never overridden.
	needTailProbe := preview == nil && probedPrefix &&
		((IsParakeetEuropean(headLang) && len(samples) >= 4*SampleRate+SampleRate/2) ||
			((headLang == "hinglish" || (headLang == "hi" && slicesContains(allowed, "hinglish"))) && len(samples) >= 10*SampleRate))
	if needTailProbe {
		tailStart := len(samples) - 2*SampleRate
		tailTxt := stripDisallowedScriptTokens(t.decodeQwen3(samples[tailStart:], preview), allowed)
		tailLang := inferQwenAutoLang(tailTxt, allowed)

		midLang := ""
		if IsParakeetEuropean(headLang) && len(samples) >= 12*SampleRate && headLang == tailLang {
			midStart := len(samples)/2 - SampleRate
			midTxt := stripDisallowedScriptTokens(t.decodeQwen3(samples[midStart:midStart+2*SampleRate], preview), allowed)
			midLang = inferQwenAutoLang(midTxt, allowed)
		}

		switchDetected := (headLang != "" && tailLang != "" && headLang != tailLang) ||
			(midLang != "" && headLang != "" && midLang != headLang)
		if switchDetected {
			if depth < 2 {
				if splitAt, ok := FindBestPauseSplit(samples, SampleRate*3/2); ok {
					left := TrimChunkEdges(samples[:splitAt])
					right := TrimChunkEdges(samples[splitAt:])
					if len(left) >= minCommitSamples && len(right) >= minCommitSamples {
						lSegs, _, lFell := t.decodeAutoConstrainedSegments(left, nil, depth+1)
						rSegs, _, rFell := t.decodeAutoConstrainedSegments(right, nil, depth+1)
						combined := append(lSegs, rSegs...)
						if len(combined) > 0 {
							return combined, summarizeSegmentLang(combined, headLang), lFell || rFell, true
						}
					}
				}
			}
			// Continuous switch without a quiet pause: decode with a multilingual model, never Parakeet.
			if segs, lang, ok := t.decodeMixedMultilingual(samples, allowed, models, headLang, tailLang, midLang, preview); ok {
				return segs, lang, false, true
			}
		}
	}

	if headTxt != "" && headLang != "" && !hasScriptMismatchForAllowed(headTxt, headLang, allowed) {
		if headLang == "hinglish" {
			txt, _ := t.decodeHinglish(samples, preview)
			txt = stripDisallowedScriptTokens(txt, allowed)
			if txt != "" {
				txt = TransliterateDevanagariToHinglish(txt)
				return []langSegment{{text: txt, lang: "hinglish"}}, "hinglish", false, true
			}
		}
		if headLang == "hi" && models.qwenHi {
			hiClean := stripDisallowedScriptTokens(t.decodeQwen3Hindi(samples, preview), allowed)
			if segs, lang, ok := t.acceptQwenHiResult(hiClean, allowed); ok {
				return segs, lang, false, true
			}
		}
		if headLang == "hi" && probedPrefix {
			fullClean := stripDisallowedScriptTokens(t.decodeQwen3(samples, preview), allowed)
			if segs, lang, ok := t.acceptQwenHiResult(fullClean, allowed); ok {
				return segs, lang, false, true
			}
		}
		if IsParakeetEuropean(headLang) {
			if pTxt, ok, ran := t.tryParakeetChecked(samples, headLang, preview); ran {
				if ok {
					return []langSegment{{text: pTxt, lang: headLang}}, headLang, false, true
				}
				return nil, headLang, false, true
			}
		}
		outTxt := headTxt
		if probedPrefix {
			outTxt = stripDisallowedScriptTokens(t.decodeQwen3(samples, preview), allowed)
		}
		if outTxt != "" && !hasScriptMismatchForAllowed(outTxt, headLang, allowed) {
			if headLang == "hinglish" {
				outTxt = TransliterateDevanagariToHinglish(outTxt)
			}
			return []langSegment{{text: outTxt, lang: headLang}}, headLang, false, true
		}
	}

	// If 0.6B probe emitted Arabic/Urdu or empty while Hindi is allowed, prefer 1.7B before Whisper.
	// Never force Whisper on sub-1s empty segments where Qwen already heard no speech.
	if (hasUnexpectedArabic(headTxt, "hi") || headTxt == "") && slicesContains(allowed, "hi") {
		if models.qwenHi {
			hiClean := stripDisallowedScriptTokens(t.decodeQwen3Hindi(samples, preview), allowed)
			if segs, lang, ok := t.acceptQwenHiResult(hiClean, allowed); ok {
				return segs, lang, false, true
			}
		}
		if hasUnexpectedArabic(headTxt, "hi") || len(samples) >= SampleRate {
			hiTxt, _ := t.decodeWhisperRaw(samples, "hi", preview)
			hiTxt = stripDisallowedScriptTokens(hiTxt, allowed)
			if hiTxt != "" && !hasUnexpectedScript(hiTxt, "hi") {
				return []langSegment{{text: hiTxt, lang: "hi"}}, "hi", false, true
			}
		}
	}

	if len(samples) < SampleRate && headRaw == "" {
		return nil, "", false, true
	}

	if probedPrefix && headRaw == "" {
		if fullTxt := stripDisallowedScriptTokens(t.decodeQwen3(samples, preview), allowed); fullTxt != "" {
			if qLang := inferQwenAutoLang(fullTxt, allowed); qLang != "" && !hasScriptMismatchForAllowed(fullTxt, qLang, allowed) {
				if IsParakeetEuropean(qLang) {
					if pTxt, ok, ran := t.tryParakeetChecked(samples, qLang, preview); ran {
						if ok {
							return []langSegment{{text: pTxt, lang: qLang}}, qLang, false, true
						}
						return nil, qLang, false, true
					}
				}
				if (qLang == "hi" || qLang == "hinglish") && models.qwenHi {
					hiTxt := stripDisallowedScriptTokens(t.decodeQwen3Hindi(samples, preview), allowed)
					if segs, lang, ok := t.acceptQwenHiResult(hiTxt, allowed); ok {
						return segs, lang, false, true
					}
				}
				if qLang == "hinglish" {
					return []langSegment{{text: TransliterateDevanagariToHinglish(fullTxt), lang: "hinglish"}}, "hinglish", false, true
				}
				return []langSegment{{text: fullTxt, lang: qLang}}, qLang, false, true
			}
		}
	}
	return nil, "", false, false
}

func (t *Transcriber) acceptQwenHiResult(txt string, allowed []string) ([]langSegment, string, bool) {
	if txt == "" || hasUnexpectedScript(txt, "hi") {
		return nil, "", false
	}
	if containsDevanagari(txt) {
		if slicesContains(allowed, "hinglish") && hasUnmistakableEnglishLoanword(txt) {
			return []langSegment{{text: TransliterateDevanagariToHinglish(txt), lang: "hinglish"}}, "hinglish", true
		}
		return []langSegment{{text: txt, lang: "hi"}}, "hi", true
	}
	if slicesContains(allowed, "hinglish") && containsLatinLetter(txt) {
		return []langSegment{{text: txt, lang: "hinglish"}}, "hinglish", true
	}
	if slicesContains(allowed, "en") && containsLatinLetter(txt) {
		return []langSegment{{text: txt, lang: "en"}}, "en", true
	}
	return nil, "", false
}

func (t *Transcriber) decodeMixedMultilingual(samples []float32, allowed []string, models commitModelAvailability, headLang, tailLang, midLang string, preview *liveSession) ([]langSegment, string, bool) {
	if slicesContains(allowed, "hinglish") && (headLang == "hinglish" || tailLang == "hinglish" || midLang == "hinglish") {
		txt, _ := t.decodeHinglish(samples, preview)
		txt = stripDisallowedScriptTokens(txt, allowed)
		if txt != "" {
			txt = TransliterateDevanagariToHinglish(txt)
			return []langSegment{{text: txt, lang: "hinglish"}}, "hinglish", true
		}
	}
	if models.qwenHi {
		hiClean := stripDisallowedScriptTokens(t.decodeQwen3Hindi(samples, preview), allowed)
		if hiClean != "" && !hasUnexpectedScript(hiClean, "hi") {
			if containsDevanagari(hiClean) {
				if slicesContains(allowed, "hinglish") && hasUnmistakableEnglishLoanword(hiClean) {
					return []langSegment{{text: TransliterateDevanagariToHinglish(hiClean), lang: "hinglish"}}, "hinglish", true
				}
				return []langSegment{{text: hiClean, lang: "hi"}}, "hi", true
			}
			if slicesContains(allowed, "hinglish") {
				return []langSegment{{text: hiClean, lang: "hinglish"}}, "hinglish", true
			}
			return []langSegment{{text: hiClean, lang: "en"}}, "en", true
		}
	}
	full := stripDisallowedScriptTokens(t.decodeQwen3(samples, preview), allowed)
	if full != "" && !hasUnexpectedScript(full, "hi") {
		if containsDevanagari(full) {
			return []langSegment{{text: full, lang: "hi"}}, "hi", true
		}
		return []langSegment{{text: full, lang: "en"}}, "en", true
	}
	return nil, "", false
}

func hasScriptMismatchForAllowed(text, lang string, allowed []string) bool {
	if hasUnexpectedScript(text, lang) {
		return true
	}
	if NormalizeLanguageCode(lang) == "hi" && strings.TrimSpace(text) != "" && !containsDevanagari(text) {
		if (slicesContains(allowed, "en") || slicesContains(allowed, "hinglish")) && containsLatinLetter(text) {
			return false
		}
		return true
	}
	return false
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
		turbo:    t.whisper.available() && strings.Contains(strings.ToLower(t.whisper.dir), "turbo"),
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
	return SuppressAIEchoes(qwenTranscript(r, preview != nil), samples, len(r.Tokens), qwenMaxNewTokens)
}

func inferQwenAutoLang(text string, allowed []string) string {
	if containsDevanagari(text) {
		if slicesContains(allowed, "hinglish") {
			if !slicesContains(allowed, "hi") || hasUnmistakableEnglishLoanword(text) {
				return "hinglish"
			}
		}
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
	txt, ok, _ := t.tryParakeetChecked(samples, lang, preview)
	return txt, ok
}

func (t *Transcriber) tryParakeetChecked(samples []float32, lang string, preview *liveSession) (string, bool, bool) {
	if !boundedOfflineInput(samples) || preview.stopped() {
		return "", false, false
	}
	m := t.metrics.Load()
	var lockStart time.Time
	if m != nil {
		lockStart = time.Now()
	}
	if !t.lockOfflineFor(preview) {
		return "", false, false
	}
	defer t.offlineMu.Unlock()
	var lockWaitMS float64
	if m != nil {
		lockWaitMS = msSince(lockStart)
	}
	parakeet := t.parakeet.loadOn(t.native, t.hw.Threads, tryNewParakeet, preview)
	if parakeet == nil || preview.stopped() {
		return "", false, false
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
	if hasUnexpectedCyrillic(txt, lang) {
		return "", false, false
	}
	if txt == "" {
		return "", false, true
	}
	return txt, true, true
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
			// Keep live previews strictly on fast models; avoid heavy Turbo/1.7B blocking Stop().
			if models.qwen {
				return "", "", false
			}
			return t.decodeAutoConstrained(samples, preview)
		}
	}
	if IsParakeetEuropean(norm) {
		if pTxt, ok := t.tryParakeet(samples, norm, preview); ok {
			return pTxt, norm, false
		}
	}
	if (norm == "hi" || norm == "hinglish") && (models.qwen || models.qwenHi) {
		// On >=24 GiB Hindi/Hinglish with Qwen3-1.7B active, avoid loading an
		// extra 2.15 GiB Qwen3-0.6B instance solely for provisional live previews.
		if models.qwenHi {
			t.offlineMu.Lock()
			qwenLoaded := t.qwen3.rec != nil
			t.offlineMu.Unlock()
			if !qwenLoaded {
				return "", norm, false
			}
		}
		if !models.qwen {
			return "", norm, false
		}
		allowed := []string{norm}
		if norm == "hinglish" {
			allowed = []string{"hi", "en"}
		}
		if qTxt := stripDisallowedScriptTokens(t.decodeQwen3(samples, preview), allowed); qTxt != "" {
			return qTxt, norm, false
		}
		return "", norm, false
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
		if txt, ok, ran := t.tryParakeetChecked(samples, lang, preview); ran {
			if ok {
				return txt, ""
			}
			// Do not trigger fallback Qwen/Whisper loads when Parakeet cleanly
			// returns empty on a short trailing noise span or fixed English pack.
			if len(samples) < SampleRate || NormalizeLanguageCode(t.recordingPack) == "en" {
				return "", ""
			}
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
	// For longer Hinglish chunks (> 5s), split at genuine inter-clause pauses
	// (>= 360ms) so Whisper Turbo never locks one language across alternating
	// Hindi/Hinglish and English sentences without breaking mid-sentence breaths.
	if preview == nil && len(samples) > 5*SampleRate {
		clauses := SplitAtPauses(samples, SampleRate*12/10, 14, 8*SampleRate)
		if len(clauses) > 1 {
			var out []string
			for _, cl := range clauses {
				trimmed := TrimChunkEdges(cl)
				if len(trimmed) < minCommitSamples {
					continue
				}
				vt, heard := t.vad.TrimWhisperEdges(trimmed)
				if !heard || len(vt) < minCommitSamples {
					continue
				}
				txt, _ := t.decodeHinglishClause(vt, nil, true)
				txt = strings.TrimSpace(StripStageTags(DropSilencePhrase(!heard, txt)))
				if txt != "" {
					out = append(out, txt)
				}
			}
			if len(out) > 0 {
				return strings.Join(out, " "), "hinglish"
			}
		}
	}
	return t.decodeHinglishClause(samples, preview, false)
}

func (t *Transcriber) qwenSaysPureEnglish(samples []float32, preview *liveSession) (isEnglish bool, hasDeva bool, fullText string, usedLarge bool) {
	probe := samples
	probedPrefix := false
	if len(samples) > 3*SampleRate+SampleRate/2 {
		probe = samples[:3*SampleRate]
		probedPrefix = true
	}
	t.offlineMu.Lock()
	preferLarge := t.qwen3.rec == nil && t.qwen3Hi.dir != "" && strings.EqualFold(NormalizeLanguageCode(t.recordingPack), "hinglish")
	t.offlineMu.Unlock()
	qTxt := stripDisallowedScriptTokens(t.decodeQwen3With(probe, preferLarge, preview), []string{"en", "hi"})
	if qTxt == "" {
		return false, false, "", preferLarge
	}
	if !probedPrefix {
		fullText = qTxt
	}
	if containsDevanagari(qTxt) {
		return false, true, fullText, preferLarge
	}
	if preview == nil && len(samples) >= 7*SampleRate {
		tailTxt := stripDisallowedScriptTokens(t.decodeQwen3With(samples[len(samples)-2*SampleRate:], preferLarge, preview), []string{"en", "hi"})
		if containsDevanagari(tailTxt) || containsCommonHinglishLatin(tailTxt) {
			return false, containsDevanagari(tailTxt), "", preferLarge
		}
	}
	if (hasOnlyLatinLetters(qTxt) || containsLatinLetter(qTxt)) && !containsCommonHinglishLatin(qTxt) {
		if len(samples) < 2*SampleRate && !hasLikelyEnglishWord(qTxt) {
			return false, false, fullText, preferLarge
		}
		return true, false, fullText, preferLarge
	}
	return false, false, fullText, preferLarge
}

var shortClauseEnglishMarkers = map[string]struct{}{
	"the": {}, "a": {}, "an": {}, "is": {}, "are": {}, "was": {}, "were": {},
	"be": {}, "been": {}, "have": {}, "has": {}, "had": {}, "do": {}, "does": {},
	"did": {}, "can": {}, "could": {}, "will": {}, "would": {}, "should": {},
	"this": {}, "that": {}, "these": {}, "those": {}, "with": {}, "from": {},
	"for": {}, "and": {}, "but": {}, "not": {}, "what": {}, "where": {},
	"when": {}, "why": {}, "how": {}, "who": {}, "which": {}, "you": {},
	"your": {}, "my": {}, "we": {}, "they": {}, "please": {}, "thank": {},
	"thanks": {}, "hello": {}, "good": {}, "morning": {}, "evening": {},
	"check": {}, "open": {}, "close": {}, "send": {}, "read": {}, "write": {},
	"make": {}, "build": {}, "test": {}, "run": {}, "start": {}, "stop": {},
	"today": {}, "tomorrow": {}, "meeting": {}, "time": {}, "call": {}, "file": {},
}

func hasLikelyEnglishWord(text string) bool {
	for _, tok := range strings.Fields(text) {
		_, core, _ := splitPunct(tok)
		if core == "" {
			continue
		}
		if _, ok := shortClauseEnglishMarkers[strings.ToLower(core)]; ok {
			return true
		}
	}
	return false
}

func (t *Transcriber) decodeHinglishClause(samples []float32, preview *liveSession, multiClause bool) (string, string) {
	// Route code-switched Hinglish through Whisper Large v3 Turbo (auto language)
	// first when a Turbo model is loaded, while routing pure-English clauses to
	// Parakeet and rescuing Whisper Hindi->English translations via Qwen3-1.7B.
	models := t.availableCommitModels(preview)
	probedQwen := false
	qwenDeva := false
	qwenProbeText := ""
	qwenUsedLarge := false
	if preview == nil && (models.qwen || models.qwenHi) && models.parakeet && (multiClause || len(samples) >= SampleRate) {
		probedQwen = true
		var isEng bool
		isEng, qwenDeva, qwenProbeText, qwenUsedLarge = t.qwenSaysPureEnglish(samples, preview)
		if isEng {
			if pTxt, ok, ran := t.tryParakeetChecked(samples, "en", preview); ran {
				if ok {
					return pTxt, "hinglish"
				}
				return "", "hinglish"
			}
		}
	}

	// Short (<2.2s) Devanagari clauses confuse Whisper Turbo into English translations
	// or foreign-language drift (e.g. "ko"). When Qwen3-1.7B is eligible (>=24 GiB),
	// use it to preserve exact Devanagari morphology; reuse qwenProbeText when 1.7B
	// already decoded the probe or on 8-23 GiB systems without 1.7B.
	if probedQwen && qwenDeva && len(samples) < SampleRate*22/10 && (models.qwenHi || models.qwen) {
		if (qwenUsedLarge || !models.qwenHi) && qwenProbeText != "" && !hasUnexpectedScript(qwenProbeText, "hinglish") {
			return qwenProbeText, "hinglish"
		}
		var qRaw string
		if models.qwenHi {
			qRaw = t.decodeQwen3Hindi(samples, preview)
		} else {
			qRaw = t.decodeQwen3(samples, preview)
		}
		if qTxt := stripDisallowedScriptTokens(qRaw, []string{"hi", "en"}); qTxt != "" && !hasUnexpectedScript(qTxt, "hinglish") {
			return qTxt, "hinglish"
		}
	}

	if models.turbo {
		text, heardLang := t.decodeWhisperWithCap(samples, "", "22", preview)
		normHeard := NormalizeLanguageCode(heardLang)
		if (normHeard == "hi" || normHeard == "en" || normHeard == "") && text != "" && !hasUnexpectedScript(text, "hinglish") {
			// Guard against Whisper Turbo collapsing genuine repeated spoken clauses
			// inside a multi-burst audio chunk into a single phrase.
			if preview == nil && len(samples) >= 3*SampleRate {
				if recovered, ok := t.recoverWhisperDroppedSpeech(samples, text, models); ok {
					return recovered, "hinglish"
				}
			}
			// Guard against Whisper Turbo translating a Hindi/Hinglish clause into broken English.
			if normHeard == "en" && !containsDevanagari(text) && !containsCommonHinglishLatin(text) && (models.qwenHi || models.qwen) {
				if !probedQwen {
					_, qwenDeva, qwenProbeText, qwenUsedLarge = t.qwenSaysPureEnglish(samples, preview)
				}
				if qwenDeva {
					if (qwenUsedLarge || !models.qwenHi) && qwenProbeText != "" && !hasUnexpectedScript(qwenProbeText, "hinglish") {
						return qwenProbeText, "hinglish"
					}
					var qRaw string
					if models.qwenHi {
						qRaw = t.decodeQwen3Hindi(samples, preview)
					} else {
						qRaw = t.decodeQwen3(samples, preview)
					}
					if qTxt := stripDisallowedScriptTokens(qRaw, []string{"hi", "en"}); qTxt != "" && !hasUnexpectedScript(qTxt, "hinglish") {
						return qTxt, "hinglish"
					}
				}
			}
			return text, "hinglish"
		}
		if models.qwenHi || models.qwen {
			var qRaw string
			if models.qwenHi {
				qRaw = t.decodeQwen3Hindi(samples, preview)
			} else {
				qRaw = t.decodeQwen3(samples, preview)
			}
			if qTxt := stripDisallowedScriptTokens(qRaw, []string{"hi", "en"}); qTxt != "" && !hasUnexpectedScript(qTxt, "hinglish") {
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

func (t *Transcriber) recoverWhisperDroppedSpeech(samples []float32, whisperText string, models commitModelAvailability) (string, bool) {
	activeSec, bursts := speechTimingEvidence(samples)
	wCount := len(strings.Fields(whisperText))
	if activeSec < 2.2 || bursts < 2 || float64(wCount)/activeSec >= 1.55 {
		return "", false
	}
	if models.qwen || models.qwenHi {
		var qRaw string
		t.offlineMu.Lock()
		useLarge := models.qwenHi && t.qwen3.rec == nil
		t.offlineMu.Unlock()
		if useLarge {
			qRaw = t.decodeQwen3Hindi(samples, nil)
		} else if models.qwen {
			qRaw = t.decodeQwen3(samples, nil)
		} else {
			qRaw = t.decodeQwen3Hindi(samples, nil)
		}
		qTxt := stripDisallowedScriptTokens(qRaw, []string{"hi", "en"})
		if qTxt != "" && !hasUnexpectedScript(qTxt, "hinglish") && len(strings.Fields(qTxt)) >= max(wCount*2, 6) {
			return qTxt, true
		}
	}
	subClauses := SplitAtPauses(samples, SampleRate, 10, 2*SampleRate)
	if len(subClauses) > 1 {
		var parts []string
		for _, sub := range subClauses {
			trimmed := TrimChunkEdges(sub)
			if len(trimmed) < minCommitSamples {
				continue
			}
			vt, heard := t.vad.TrimWhisperEdges(trimmed)
			if !heard || len(vt) < minCommitSamples {
				continue
			}
			subTxt, _ := t.decodeWhisperWithCap(vt, "", "22", nil)
			subTxt = strings.TrimSpace(StripStageTags(DropSilencePhrase(!heard, subTxt)))
			if subTxt != "" && !hasUnexpectedScript(subTxt, "hinglish") {
				parts = append(parts, subTxt)
			}
		}
		joined := strings.Join(parts, " ")
		if len(strings.Fields(joined)) >= max(wCount*2, 6) {
			return joined, true
		}
	}
	return "", false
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

func allChunksFellBack(chunks []chunkResult, tailFellBack bool) bool {
	any := false
	for _, ch := range chunks {
		if strings.TrimSpace(ch.text) == "" {
			continue
		}
		any = true
		if !ch.fellBack {
			return false
		}
	}
	if !any {
		return tailFellBack
	}
	return tailFellBack
}

// Stop runs the commit pass using any pause-sealed background chunks plus the
// remaining tail, repairs question-mark chunk seams, trims silence/credits,
// strips fillers and stage tags, and applies tech-word and vocabulary normalization.
func (t *Transcriber) Stop() string {
	if t.chunks == nil {
		return ""
	}
	t.stopPending.Store(true)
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
		t.activeSession.Store(false)
		if len(t.sessionWords) > 0 {
			t.SetSessionVocabulary(nil)
		}
		if !t.closed.Load() {
			if memoryPressureLevel() >= 2 {
				t.schedulePressureUnload()
			} else {
				t.scheduleIdleTimers()
			}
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
	var segs []langSegment
	var assembleStart time.Time
	if m != nil {
		assembleStart = time.Now()
	}
	if len(chunkResults) == 0 {
		if isAuto {
			var heardLang string
			segs, heardLang, fellBack = t.decodeWholeAutoSegments(buf)
			text = joinSegmentTexts(segs)
			if heardLang != "" {
				resolvedLang = heardLang
			}
		} else {
			text, _ = t.decodeWholeIn(buf, resolvedLang)
		}
	} else {
		var ok bool
		assembleLang := resolvedLang
		if isAuto {
			assembleLang = "auto"
		}
		var tailFell bool
		segs, ok, tailFell = t.assembleChunkedSegments(buf, sealedEnd, chunkResults, tailCuts, assembleLang)
		if !ok {
			if isAuto {
				var heardLang string
				segs, heardLang, fellBack = t.decodeWholeAutoSegments(buf)
				text = joinSegmentTexts(segs)
				if heardLang != "" {
					resolvedLang = heardLang
				}
			} else {
				text, _ = t.decodeWholeIn(buf, resolvedLang)
			}
		} else {
			text = joinSegmentTexts(segs)
			if isAuto {
				resolvedLang = summarizeSegmentLang(segs, resolvedLang)
				fellBack = allChunksFellBack(chunkResults, tailFell)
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

	t.lastRawText = strings.TrimSpace(StripStageTags(text))
	t.lastCleanup.Store(nil)
	mode := t.CleanupMode()
	var postStart time.Time
	postStart = time.Now()
	var finalText string
	var cleanRes SmartCleanOutcome
	switch mode {
	case CleanupModeOff:
		finalText = t.lastRawText
		detText := ""
		if t.diagnostics.Load() && finalText != "" {
			detText = t.postProcessSegments(segs, text, buf, resolvedLang)
		}
		cleanRes = SmartCleanOutcome{Text: finalText, DeterministicText: detText, Used: false}
	case CleanupModeSmartLocal:
		if t.lastRawText == "" {
			finalText = ""
			cleanRes = SmartCleanOutcome{Text: "", Used: false}
		} else {
			smartInput := t.lastRawText
			if strings.EqualFold(NormalizeLanguageCode(resolvedLang), "hinglish") {
				smartInput = strings.TrimSpace(TransliterateDevanagariToHinglish(NormalizeHindi(smartInput)))
			}
			cCtx, cCancel := context.WithCancel(context.Background())
			t.setActiveCleanupCancel(cCancel)
			var vocabWords []string
			if v := t.mergedVocab.Load(); v != nil {
				vocabWords = v.Words()
			}
			detCached := ""
			cleanRes = t.smartCleaner.Clean(cCtx, smartInput, resolvedLang, vocabWords, func() string {
				detCached = t.postProcessSegments(segs, text, buf, resolvedLang)
				return detCached
			})
			t.setActiveCleanupCancel(nil)
			cancelled := cCtx.Err() != nil
			cCancel()
			if cancelled || t.closed.Load() {
				return ""
			}
			if t.diagnostics.Load() && cleanRes.DeterministicText == "" {
				if detCached != "" {
					cleanRes.DeterministicText = detCached
				} else {
					cleanRes.DeterministicText = t.postProcessSegments(segs, text, buf, resolvedLang)
				}
			}
			finalText = cleanRes.Text
		}
	default:
		finalText = t.postProcessSegments(segs, text, buf, resolvedLang)
		cleanRes = SmartCleanOutcome{Text: finalText, DeterministicText: finalText, Used: false}
	}
	t.lastCleanup.Store(&cleanRes)
	if m != nil {
		postProcessMS = msSince(postStart)
		m.setStopTimings(len(buf), chunkDrainMS, previewJoinMS, assembleMS, postProcessMS, len(chunkResults), fellBack || t.sessionFell)
		m.setCleanupOutcome(mode, cleanRes)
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
	segs, lang, fellBack := t.decodeWholeAutoSegments(buf)
	return joinSegmentTexts(segs), lang, fellBack
}

func (t *Transcriber) decodeWholeAutoSegments(buf []float32) ([]langSegment, string, bool) {
	return t.decodeWholeAutoSegmentsWithHint(buf, false)
}

func (t *Transcriber) decodeWholeAutoSegmentsWithHint(buf []float32, preferHi bool) ([]langSegment, string, bool) {
	if len(buf) > maxOfflineSamples {
		pieces := SplitAtQuietMidpoints(buf, maxOfflineSeconds, 14)
		var segs []langSegment
		anySuccess := false
		allFellBack := true
		hiStreak := 0
		if preferHi {
			hiStreak = 1
		}
		for _, p := range pieces {
			if len(p) < minCommitSamples {
				continue
			}
			pSegs, pLang, pFell := t.decodeAutoConstrainedSegmentsWithHint(p, nil, 0, hiStreak > 0)
			pSegs = cleanSegmentsSilenceAndTags(pSegs, false)
			if len(pSegs) > 0 {
				anySuccess = true
				if !pFell {
					allFellBack = false
				}
				if pLang == "hi" {
					hiStreak++
				} else {
					hiStreak = 0
				}
				segs = append(segs, pSegs...)
			} else {
				hiStreak = 0
			}
		}
		return segs, summarizeSegmentLang(segs, ""), anySuccess && allFellBack
	}
	trimmed, heard := t.vad.TrimWhisperEdges(buf)
	if !heard {
		return nil, "", false
	}
	if len(trimmed) < minCommitSamples {
		trimmed = buf
	}
	segs, resolved, fellBack := t.decodeAutoConstrainedSegmentsWithHint(trimmed, nil, 0, preferHi)
	segs = cleanSegmentsSilenceAndTags(segs, false)
	return segs, resolved, fellBack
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

func (t *Transcriber) decodeChunkTailAuto(buf []float32, sealedEnd int, tailCuts []int, lang string, preferHi bool) ([]langSegment, bool) {
	tail := TrimChunkEdges(buf[sealedEnd:])
	if len(tail) < minCommitSamples {
		return nil, false
	}
	isAuto := strings.EqualFold(strings.TrimSpace(lang), "auto") || NormalizeLanguageCode(lang) == ""
	if len(tail) > maxOfflineSamples {
		tailNorm := NormalizeLanguageCode(lang)
		if len(tailCuts) > 0 && (isAuto || tailNorm == "hi" || tailNorm == "hinglish") {
			models := t.availableCommitModels(nil)
			if isAuto || models.qwenHi || models.qwen || models.turbo {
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
				var segs []langSegment
				anySuccess := false
				allFellBack := true
				hiStreak := 0
				if preferHi {
					hiStreak = 1
				}
				for _, piece := range pieces {
					if isAuto {
						pSegs, pLang, pFell := t.decodeWholeAutoSegmentsWithHint(piece, hiStreak > 0)
						if len(pSegs) > 0 {
							anySuccess = true
							if !pFell {
								allFellBack = false
							}
							if pLang == "hi" {
								hiStreak++
							} else {
								hiStreak = 0
							}
							segs = append(segs, pSegs...)
						} else {
							hiStreak = 0
						}
					} else {
						raw, _ := t.decodeWholeIn(piece, lang)
						if s := strings.TrimSpace(raw); s != "" {
							segs = append(segs, langSegment{text: s, lang: lang})
						}
					}
				}
				return segs, anySuccess && allFellBack
			}
		}
		if isAuto {
			segs, _, fell := t.decodeWholeAutoSegmentsWithHint(tail, preferHi)
			return segs, fell
		}
		text, _ := t.decodeWholeIn(tail, lang)
		if strings.TrimSpace(text) == "" {
			return nil, false
		}
		return []langSegment{{text: strings.TrimSpace(text), lang: lang}}, false
	}
	trimmed, heard := t.vad.TrimWhisperEdges(tail)
	if len(trimmed) < minCommitSamples {
		return nil, false
	}
	if isAuto {
		segs, _, fell := t.decodeAutoConstrainedSegmentsWithHint(trimmed, nil, 0, preferHi)
		return cleanSegmentsSilenceAndTags(segs, !heard), fell
	}
	text, _ := t.decodeCommitIn(trimmed, lang, nil)
	clean := strings.TrimSpace(StripStageTags(DropSilencePhrase(!heard, text)))
	if clean == "" {
		return nil, false
	}
	return []langSegment{{text: clean, lang: lang}}, false
}

func (t *Transcriber) assembleChunked(buf []float32, sealedEnd int, chunks []chunkResult, tailCuts []int, lang string) (string, bool) {
	segs, ok, _ := t.assembleChunkedSegments(buf, sealedEnd, chunks, tailCuts, lang)
	return joinSegmentTexts(segs), ok
}

func (t *Transcriber) verifyHindiOutlierChunk(span []float32, chunkIdx int, ch chunkResult, allowed []string) (string, string, bool) {
	models := t.availableCommitModels(nil)
	if !models.qwenHi && !models.qwen {
		return "", "", false
	}
	if m := t.metrics.Load(); m != nil && m.trace {
		m.recordTrace(TraceEvent{
			Event:         "outlier_retry",
			Stage:         "assemble",
			ChunkIndex:    chunkIdx,
			StartSample:   ch.start,
			EndSample:     ch.end,
			RequestedLang: "hi",
			DetectedLang:  ch.lang,
			Reason:        "verify_potential_hindi_misroute",
		})
	}
	var raw string
	if models.qwenHi {
		raw = t.decodeQwen3Hindi(span, nil)
	} else {
		raw = t.decodeQwen3(span, nil)
	}
	raw = stripDisallowedScriptTokens(raw, allowed)
	raw = StripStageTags(DropSilencePhrase(ch.unheard, raw))
	// Only replace the English chunk if Qwen actually emits Devanagari (meaning
	// the speaker spoke Hindi and Parakeet mangled it); keep genuine English.
	if strings.TrimSpace(raw) != "" && containsDevanagari(raw) && !hasUnexpectedScript(raw, "hi") {
		return strings.TrimSpace(raw), "hi", true
	}
	return "", "", false
}

func (t *Transcriber) assembleChunkedSegments(buf []float32, sealedEnd int, chunks []chunkResult, tailCuts []int, lang string) ([]langSegment, bool, bool) {
	hiChunkPrior := 0
	for _, ch := range chunks {
		if NormalizeLanguageCode(ch.lang) == "hi" && strings.TrimSpace(ch.text) != "" {
			hiChunkPrior++
		}
	}
	tailSegs, tailFell := t.decodeChunkTailAuto(buf, sealedEnd, tailCuts, lang, hiChunkPrior > 0)
	tailText := joinSegmentTexts(tailSegs)
	isAuto := strings.EqualFold(strings.TrimSpace(lang), "auto") || NormalizeLanguageCode(lang) == ""

	chunkTexts := make([]string, len(chunks))
	chunkSegs := make([][]langSegment, len(chunks))
	hiCount := 0
	for _, ch := range chunks {
		if NormalizeLanguageCode(ch.lang) == "hi" && strings.TrimSpace(ch.text) != "" {
			hiCount++
		}
	}
	for _, ts := range tailSegs {
		if NormalizeLanguageCode(ts.lang) == "hi" && strings.TrimSpace(ts.text) != "" {
			hiCount++
		}
	}

	targetNorm := NormalizeLanguageCode(lang)
	var allowed []string
	if isAuto && t.autoLang != nil {
		allowed = t.autoLang.Allowed()
	}
	for i, ch := range chunks {
		if !isAuto && targetNorm != "" && targetNorm != "auto" && NormalizeLanguageCode(ch.lang) != "" && NormalizeLanguageCode(ch.lang) != targetNorm && ch.end > ch.start && ch.end <= len(buf) {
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
					chunkSegs[i] = []langSegment{{text: chunkTexts[i], lang: lang}}
					continue
				}
			}
		} else if isAuto && hiCount >= 2 && IsParakeetEuropean(ch.lang) && len(ch.segments) <= 1 && ch.end > ch.start && ch.end <= len(buf) {
			// Guard predominantly Hindi Auto recordings from an isolated Parakeet false-positive
			// without ever dropping genuine English chunks.
			span := TrimChunkEdges(buf[ch.start:ch.end])
			if len(span) >= minCommitSamples {
				if hiTxt, hiLang, ok := t.verifyHindiOutlierChunk(span, i, ch, allowed); ok {
					chunkTexts[i] = hiTxt
					chunkSegs[i] = []langSegment{{text: hiTxt, lang: hiLang}}
					continue
				}
			}
		}
		chunkTexts[i] = ch.text
		if len(ch.segments) > 0 {
			chunkSegs[i] = ch.segments
		} else if strings.TrimSpace(ch.text) != "" {
			cLang := ch.lang
			if cLang == "" {
				cLang = lang
			}
			chunkSegs[i] = []langSegment{{text: ch.text, lang: cLang}}
		}
	}

	tailNonEmpty := strings.TrimSpace(tailText) != ""
	windows := SeamWindows(chunkTexts, tailNonEmpty)
	if len(windows) == 0 {
		out := make([]langSegment, 0, len(chunks)+len(tailSegs))
		for i := range chunks {
			out = append(out, chunkSegs[i]...)
		}
		out = append(out, tailSegs...)
		return out, true, tailFell
	}

	var out []langSegment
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
	pieceLang := func(idx int) string {
		if idx < len(chunks) {
			return NormalizeLanguageCode(chunks[idx].lang)
		}
		return summarizeSegmentLang(tailSegs, "")
	}
	windowSameLang := func(start, end int) (string, bool) {
		first := pieceLang(start)
		for k := start + 1; k < end; k++ {
			if pieceLang(k) != first {
				return "", false
			}
		}
		return first, true
	}

	for _, win := range windows {
		start, end := max(cursor, win[0]), win[1]
		if end-start < 2 || pieceEnd(end)-chunks[start].start > maxOfflineSamples {
			continue
		}
		if isAuto {
			if _, same := windowSameLang(start, end); !same {
				// A "?" right before a language switch is a sentence boundary, not a broken clause.
				continue
			}
		}
		for cursor < start {
			out = append(out, chunkSegs[cursor]...)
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
			seamLang := lang
			if isAuto {
				if shared, same := windowSameLang(start, end); same && shared != "" {
					seamLang = shared
				}
			}
			var winText string
			var winSegs []langSegment
			if isAuto && (seamLang == "" || strings.EqualFold(seamLang, "auto")) {
				var decLang string
				winSegs, decLang, _ = t.decodeAutoConstrainedSegments(winTrimmed, nil, 0)
				winSegs = cleanSegmentsSilenceAndTags(winSegs, !winHeard)
				winText = joinSegmentTexts(winSegs)
				if decLang != "" {
					seamLang = decLang
				}
			} else {
				rawWin, _ := t.decodeCommitIn(winTrimmed, seamLang, nil)
				winText = strings.TrimSpace(StripStageTags(DropSilencePhrase(!winHeard, rawWin)))
				if winText != "" {
					winSegs = []langSegment{{text: winText, lang: seamLang}}
				}
			}
			if strings.TrimSpace(winText) == "" {
				// Fallback to whole clip rather than silently dropping a seam clause.
				return nil, false, tailFell
			}
			if end < totalPieces && AsksAtSeam(winText) && pieceEnd(end+1)-spanStart <= maxOfflineSamples {
				if !isAuto || pieceLang(end) == pieceLang(start) {
					end++
					continue
				}
			}
			out = append(out, winSegs...)
			tailConsumed = end > len(chunks)
			break
		}
		cursor = end
	}

	for cursor < len(chunks) {
		out = append(out, chunkSegs[cursor]...)
		cursor++
	}
	if !tailConsumed && tailNonEmpty {
		out = append(out, tailSegs...)
	}
	return out, true, tailFell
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
	return t.postProcessText(text, lang, "", true)
}

func (t *Transcriber) postProcessSegments(segs []langSegment, joinedText string, fullAudio []float32, resolvedLang string) string {
	if len(segs) <= 1 {
		return t.postProcess(joinedText, fullAudio, resolvedLang)
	}
	firstLang := ""
	mixed := false
	for _, s := range segs {
		if strings.TrimSpace(s.text) == "" {
			continue
		}
		n := NormalizeLanguageCode(s.lang)
		if n == "" {
			continue
		}
		if firstLang == "" {
			firstLang = n
		} else if n != firstLang {
			mixed = true
			break
		}
	}
	if !mixed {
		return t.postProcess(joinedText, fullAudio, resolvedLang)
	}
	ctcHint := t.computeCTCHint(fullAudio)
	var polished []string
	for _, s := range segs {
		segLang := NormalizeLanguageCode(s.lang)
		if segLang == "" {
			segLang = resolvedLang
		}
		if out := t.postProcessText(s.text, segLang, ctcHint, false); out != "" {
			polished = append(polished, out)
		}
	}
	joined := joinNonEmpty(polished)
	if joined == "" {
		return ""
	}
	joined = CleanDisfluencies(joined, resolvedLang)
	joined = StripSubtitleCredits(joined)
	return strings.TrimSpace(joined)
}

func (t *Transcriber) computeCTCHint(fullAudio []float32) string {
	vocab := t.mergedVocab.Load()
	if vocab == nil || t.ctc == nil || len(vocab.Words()) == 0 || len(fullAudio) == 0 {
		return ""
	}
	var hints []string
	for _, piece := range SplitAtQuietMidpoints(fullAudio, maxOfflineSeconds, 14) {
		hints = append(hints, t.decodeCTC(piece))
	}
	return joinNonEmpty(hints)
}

func (t *Transcriber) postProcess(text string, fullAudio []float32, lang string) string {
	if lang == "" {
		lang = t.recordingPack
	}
	return t.postProcessText(text, lang, t.computeCTCHint(fullAudio), false)
}

func (t *Transcriber) postProcessText(text, lang, ctcHint string, partial bool) string {
	if lang == "" {
		lang = t.recordingPack
	}
	return PostProcessDeterministic(text, lang, ctcHint, t.mergedVocab.Load(), t.stripFillers.Load(), partial)
}

// PostProcessDeterministic runs Dedub's deterministic post-ASR text cleanup
// pipeline (stage tags, spoken formatting, fillers, disfluency cleanup,
// Hindi/Hinglish normalization, ITN, tech words, vocabulary, and casing).
func PostProcessDeterministic(text, lang, ctcHint string, vocab *Vocabulary, stripFillers, partial bool) string {
	text = StripStageTags(strings.TrimSpace(text))
	if text == "" {
		return ""
	}
	text = ApplySpokenFormatting(text)
	text = ApplySpokenSymbols(text, lang)
	if stripFillers {
		text = StripFillersForLanguage(text, lang)
	}
	text = CleanDisfluencies(text, lang)
	if !partial && strings.EqualFold(NormalizeLanguageCode(lang), "hinglish") {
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
	if vocab != nil {
		allWords = vocab.Words()
	}
	text = ApplyTechWords(text, lang, allWords)
	if vocab != nil {
		text = vocab.Apply(text, ctcHint)
	}
	if partial && strings.EqualFold(NormalizeLanguageCode(lang), "hinglish") {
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

// SetIdleUnloadDelays overrides the light and deep inactivity timeouts (<= 0 disables that timer).
func (t *Transcriber) SetIdleUnloadDelays(light, deep time.Duration) {
	t.idleMu.Lock()
	t.idleTimeout = light
	t.deepIdleTimeout = deep
	t.idleMu.Unlock()
	if !t.activeSession.Load() && !t.closed.Load() {
		t.scheduleIdleTimers()
	}
}

func (t *Transcriber) cancelIdleTimers() {
	t.idleMu.Lock()
	t.idleGen++
	if t.idleTimer != nil {
		t.idleTimer.Stop()
		t.idleTimer = nil
	}
	if t.deepIdleTimer != nil {
		t.deepIdleTimer.Stop()
		t.deepIdleTimer = nil
	}
	if t.smartIdleTimer != nil {
		t.smartIdleTimer.Stop()
		t.smartIdleTimer = nil
	}
	t.idleMu.Unlock()
}

func (t *Transcriber) scheduleIdleTimers() {
	t.idleMu.Lock()
	defer t.idleMu.Unlock()
	t.idleGen++
	gen := t.idleGen
	if t.idleTimer != nil {
		t.idleTimer.Stop()
		t.idleTimer = nil
	}
	if t.deepIdleTimer != nil {
		t.deepIdleTimer.Stop()
		t.deepIdleTimer = nil
	}
	if t.smartIdleTimer != nil {
		t.smartIdleTimer.Stop()
		t.smartIdleTimer = nil
	}
	if t.closed.Load() || t.activeSession.Load() {
		return
	}
	if t.idleTimeout > 0 {
		t.idleTimer = time.AfterFunc(t.idleTimeout, func() {
			t.unloadIdleIfGen(gen, false)
		})
		smartDelay := max(t.idleTimeout*2, 3*time.Minute)
		if t.deepIdleTimeout > 0 && smartDelay > t.deepIdleTimeout {
			smartDelay = t.deepIdleTimeout
		}
		t.smartIdleTimer = time.AfterFunc(smartDelay, func() {
			t.unloadSmartCleanerIfGen(gen)
		})
	}
	if t.deepIdleTimeout > 0 {
		t.deepIdleTimer = time.AfterFunc(t.deepIdleTimeout, func() {
			t.unloadIdleIfGen(gen, true)
		})
	}
}

func (t *Transcriber) unloadSmartCleanerIfGen(gen uint64) {
	t.idleMu.Lock()
	stale := t.closed.Load() || t.activeSession.Load() || gen != t.idleGen
	t.idleMu.Unlock()
	if stale || t.smartCleaner == nil {
		return
	}
	t.smartCleaner.Unload()
}

func (t *Transcriber) schedulePressureUnload() {
	t.idleMu.Lock()
	gen := t.idleGen
	closed := t.closed.Load()
	t.idleMu.Unlock()
	if closed {
		return
	}
	time.AfterFunc(50*time.Millisecond, func() {
		t.unloadIdleIfGen(gen, true)
	})
}

func (t *Transcriber) unloadIdleIfGen(gen uint64, deep bool) {
	t.idleMu.Lock()
	stale := t.closed.Load() || t.activeSession.Load() || gen != t.idleGen
	t.idleMu.Unlock()
	if stale {
		return
	}
	t.UnloadIdle(deep)
}

// UnloadIdle releases heavy offline recognizers (and optionally the online
// streaming previewer when deep is true) while keeping Silero VAD resident.
// Safe to call concurrently; no-ops if a dictation session is active.
func (t *Transcriber) UnloadIdle(deep bool) {
	t.idleMu.Lock()
	if t.closed.Load() || t.activeSession.Load() {
		t.idleMu.Unlock()
		return
	}
	t.idleWg.Add(1)
	t.idleMu.Unlock()
	defer t.idleWg.Done()

	t.offlineMu.Lock()
	if t.closed.Load() || t.activeSession.Load() {
		t.offlineMu.Unlock()
		return
	}
	t.slidMu.Lock()
	unloadedHeavy := t.parakeet.rec != nil || t.whisper.rec != nil || t.qwen3.rec != nil || t.qwen3Hi.rec != nil || t.slid != nil
	t.parakeet.unloadOn(t.native)
	t.whisper.unloadOn(t.native)
	t.qwen3.unloadOn(t.native)
	t.qwen3Hi.unloadOn(t.native)
	if t.slid != nil {
		slid := t.slid
		t.native.do(func() {
			slid.close()
		})
		t.slid = nil
	}
	t.slidAttempted = false
	if unloadedHeavy && t.native != nil {
		prev := t.native
		t.native = newNativeThread()
		t.slidMu.Unlock()
		t.offlineMu.Unlock()
		prev.close()
	} else {
		t.slidMu.Unlock()
		t.offlineMu.Unlock()
	}
	if deep {
		t.onlineMu.Lock()
		if !t.activeSession.Load() && !t.closed.Load() && t.online != nil && t.stream == nil && t.chunks == nil {
			sherpa.DeleteOnlineRecognizer(t.online)
			t.online = nil
		}
		t.onlineMu.Unlock()
		if t.smartCleaner != nil {
			t.smartCleaner.Unload()
		}
	} else if t.smartCleaner != nil && t.hw.TotalRAMBytes < 24*1024*1024*1024 {
		t.smartCleaner.Unload()
	}
	if unloadedHeavy || deep {
		releaseRuntimeMemoryToOS()
	}
}

func (t *Transcriber) startAsyncWarm() {
	t.idleMu.Lock()
	if t.closed.Load() {
		t.idleMu.Unlock()
		return
	}
	gen := t.idleGen
	t.warmWg.Add(1)
	t.idleMu.Unlock()
	go func() {
		defer t.warmWg.Done()
		abort := func() bool {
			t.idleMu.Lock()
			res := t.closed.Load() || !t.activeSession.Load() || t.stopPending.Load() || gen != t.idleGen
			t.idleMu.Unlock()
			return res
		}
		if abort() {
			return
		}
		t.warmPackModelsWithOptions(abort, true)
		if !abort() && t.CleanupMode() == CleanupModeSmartLocal && t.smartCleaner != nil {
			t.smartCleaner.PrewarmAsync()
		}
	}()
}

// Close releases all recognizers.
func (t *Transcriber) Close() {
	t.idleMu.Lock()
	t.closed.Store(true)
	t.idleGen++
	if t.idleTimer != nil {
		t.idleTimer.Stop()
		t.idleTimer = nil
	}
	if t.deepIdleTimer != nil {
		t.deepIdleTimer.Stop()
		t.deepIdleTimer = nil
	}
	if t.smartIdleTimer != nil {
		t.smartIdleTimer.Stop()
		t.smartIdleTimer = nil
	}
	t.idleMu.Unlock()
	t.Cancel()
	t.warmWg.Wait()
	t.idleWg.Wait()
	if t.smartCleaner != nil {
		t.smartCleaner.Close()
	}
	t.onlineMu.Lock()
	if t.online != nil {
		sherpa.DeleteOnlineRecognizer(t.online)
		t.online = nil
	}
	t.onlineMu.Unlock()
	t.offlineMu.Lock()
	t.whisper.setDirOn(t.native, "")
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
