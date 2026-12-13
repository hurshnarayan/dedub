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
	"sort"
	"strings"
	"sync"
	"sync/atomic"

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

// Transcriber owns both recognizer passes (and optional CTC vocabulary spotter
// and Silero VAD detector) for the lifetime of the process.
type Transcriber struct {
	modelsDir    string
	language     string
	packLanguage string
	online       *sherpa.OnlineRecognizer
	offlineMu    sync.Mutex
	offline      *sherpa.OfflineRecognizer
	ctc          *sherpa.OfflineRecognizer
	vad          *SpeechDetector
	stream       *sherpa.OnlineStream
	committed    string    // text finalized by endpoint rules within the utterance
	buf          []float32 // full utterance audio at SampleRate, for commit/seam passes
	chunks       *chunkSession
	vocab        *Vocabulary
	sessionWords []string
	mergedVocab  *Vocabulary
	stripFillers bool
}

type chunkJob struct {
	index   int
	start   int
	end     int
	samples []float32
}

type chunkResult struct {
	index   int
	start   int
	end     int
	text    string
	unheard bool
}

type chunkSession struct {
	segmenter *PauseSegmenter
	sealedEnd int
	nextIndex int
	jobs      chan chunkJob
	inFlight  atomic.Int32
	mu        sync.Mutex
	results   []chunkResult
	closed    bool
	wg        sync.WaitGroup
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
	vad := tryNewSpeechDetector(modelsDir)
	return &Transcriber{
		modelsDir:    modelsDir,
		language:     whisperLang(language),
		packLanguage: language,
		online:       online,
		offline:      offline,
		ctc:          ctc,
		vad:          vad,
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

// Begin starts a new utterance: a fresh online stream, empty buffer,
// cleared temporary screen vocabulary, and a background pause-chunk worker.
func (t *Transcriber) Begin() {
	if t.chunks != nil {
		t.chunks.finish()
		t.chunks = nil
	}
	t.sessionWords = nil
	t.rebuildMergedVocab()
	t.stream = sherpa.NewOnlineStream(t.online)
	t.committed = ""
	t.buf = t.buf[:0]
	t.chunks = t.newChunkSession()
}

// Feed accepts one chunk of microphone audio captured at srcRate, buffers it,
// decodes it on the streaming recognizer, queues completed pause chunks in
// the background on long utterances, and returns live partial text.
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
	t.observePauseChunks(rs)
	return strings.TrimSpace(t.committed + " " + t.online.GetResult(t.stream).Text)
}

func (t *Transcriber) observePauseChunks(rs []float32) {
	s := t.chunks
	if s == nil || len(rs) == 0 {
		return
	}
	for _, cut := range s.segmenter.Push(rs) {
		if cut <= s.sealedEnd || cut > len(t.buf) {
			continue
		}
		if int(s.inFlight.Load()) >= maxInFlightChunks {
			s.segmenter.SetPieceStart(s.sealedEnd)
			continue
		}
		chunk := make([]float32, cut-s.sealedEnd)
		copy(chunk, t.buf[s.sealedEnd:cut])
		trimmed := TrimChunkEdges(chunk)
		if len(trimmed) < minCommitSamples {
			idx := s.nextIndex
			s.nextIndex++
			s.record(chunkResult{index: idx, start: s.sealedEnd, end: cut, text: "", unheard: true})
			s.sealedEnd = cut
			continue
		}
		idx := s.nextIndex
		job := chunkJob{index: idx, start: s.sealedEnd, end: cut, samples: trimmed}
		s.inFlight.Add(1)
		if s.enqueue(job) {
			s.nextIndex++
			s.sealedEnd = cut
		} else {
			s.inFlight.Add(-1)
			s.segmenter.SetPieceStart(s.sealedEnd)
		}
	}
}

func (t *Transcriber) newChunkSession() *chunkSession {
	s := &chunkSession{
		segmenter: NewDictationSegmenter(),
		jobs:      make(chan chunkJob, maxInFlightChunks),
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		for job := range s.jobs {
			trimmed, heard := t.vad.TrimWhisperEdges(job.samples)
			text := ""
			if len(trimmed) >= minCommitSamples {
				text = t.decodeWhisper(trimmed)
				text = DropSilencePhrase(!heard, text)
			}
			s.record(chunkResult{
				index:   job.index,
				start:   job.start,
				end:     job.end,
				text:    strings.TrimSpace(text),
				unheard: !heard,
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
	t.stripFillers = enabled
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
		t.mergedVocab = nil
		return
	}
	t.mergedVocab = NewVocabulary(merged)
}

// SetLanguage switches the Whisper commit recognizer language if changed.
func (t *Transcriber) SetLanguage(language string) error {
	t.packLanguage = language
	target := whisperLang(language)
	t.offlineMu.Lock()
	defer t.offlineMu.Unlock()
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

func (t *Transcriber) decodeWhisper(samples []float32) string {
	if len(samples) < minCommitSamples {
		return ""
	}
	padded := make([]float32, len(samples)+trailingSilenceSamples)
	copy(padded, samples)
	t.offlineMu.Lock()
	defer t.offlineMu.Unlock()
	if t.offline == nil {
		return ""
	}
	s := sherpa.NewOfflineStream(t.offline)
	defer sherpa.DeleteOfflineStream(s)
	s.AcceptWaveform(SampleRate, padded)
	t.offline.Decode(s)
	return strings.TrimSpace(s.GetResult().Text)
}

func (t *Transcriber) decodeCTC(samples []float32) string {
	if len(samples) < minCommitSamples {
		return ""
	}
	padded := make([]float32, len(samples)+trailingSilenceSamples)
	copy(padded, samples)
	t.offlineMu.Lock()
	defer t.offlineMu.Unlock()
	if t.ctc == nil {
		return ""
	}
	cs := sherpa.NewOfflineStream(t.ctc)
	defer sherpa.DeleteOfflineStream(cs)
	cs.AcceptWaveform(SampleRate, padded)
	t.ctc.Decode(cs)
	return cs.GetResult().Text
}

// Stop runs the commit pass using any pause-sealed background chunks plus the
// remaining tail, repairs question-mark chunk seams, trims silence/credits,
// strips fillers, and applies tech-word and vocabulary normalization.
func (t *Transcriber) Stop() string {
	t.stream = nil
	t.committed = ""

	var chunkResults []chunkResult
	sealedEnd := 0
	if t.chunks != nil {
		sealedEnd = t.chunks.sealedEnd
		chunkResults = t.chunks.finish()
		t.chunks = nil
	}

	buf := t.buf
	t.buf = t.buf[:0]
	defer func() {
		t.sessionWords = nil
		t.rebuildMergedVocab()
	}()

	if len(buf) < minCommitSamples || DigitalSilence(buf) {
		return ""
	}

	var text string
	if len(chunkResults) == 0 {
		text = t.decodeWhole(buf)
	} else {
		var ok bool
		text, ok = t.assembleChunked(buf, sealedEnd, chunkResults)
		if !ok {
			text = t.decodeWhole(buf)
		}
	}
	return t.postProcess(text, buf)
}

func (t *Transcriber) decodeWhole(buf []float32) string {
	trimmed, heard := t.vad.TrimWhisperEdges(buf)
	if !heard {
		if t.vad.HoldsNoSpeech(buf) {
			return ""
		}
		trimmed = buf
	}
	if len(trimmed) < minCommitSamples {
		trimmed = buf
	}
	raw := t.decodeWhisper(trimmed)
	return DropSilencePhrase(!heard, raw)
}

func (t *Transcriber) assembleChunked(buf []float32, sealedEnd int, chunks []chunkResult) (string, bool) {
	tailText := ""
	if sealedEnd < len(buf) {
		if tail := TrimChunkEdges(buf[sealedEnd:]); len(tail) >= minCommitSamples {
			trimmedTail, tailHeard := t.vad.TrimWhisperEdges(tail)
			if len(trimmedTail) >= minCommitSamples {
				tailText = DropSilencePhrase(!tailHeard, t.decodeWhisper(trimmedTail))
			}
		}
	}

	chunkTexts := make([]string, len(chunks))
	for i, ch := range chunks {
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

	for _, win := range windows {
		start, end := win[0], win[1]
		for cursor < start {
			pieces = append(pieces, chunkTexts[cursor])
			cursor++
		}

		for {
			spanStart := chunks[start].start
			var spanEnd int
			if end > len(chunks) {
				spanEnd = len(buf)
				tailConsumed = true
			} else {
				spanEnd = chunks[end-1].end
			}
			spanAudio := TrimChunkEdges(buf[spanStart:spanEnd])
			winTrimmed, winHeard := t.vad.TrimWhisperEdges(spanAudio)
			if len(winTrimmed) < minCommitSamples {
				winTrimmed = spanAudio
			}
			winText := DropSilencePhrase(!winHeard, t.decodeWhisper(winTrimmed))
			if strings.TrimSpace(winText) == "" {
				// Fallback to whole clip rather than silently dropping a seam clause.
				return "", false
			}
			if end < totalPieces && AsksAtSeam(winText) {
				end++
				continue
			}
			pieces = append(pieces, winText)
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

func (t *Transcriber) postProcess(text string, fullAudio []float32) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return ""
	}
	if t.stripFillers {
		text = StripFillers(text)
	}
	text = StripSubtitleCredits(text)
	text = strings.TrimSpace(text)
	if text == "" {
		return ""
	}
	var allWords []string
	if t.mergedVocab != nil {
		allWords = t.mergedVocab.Words()
	}
	text = ApplyTechWords(text, t.packLanguage, allWords)
	if t.mergedVocab != nil {
		var ctcHint string
		if t.ctc != nil && len(allWords) > 0 {
			ctcHint = t.decodeCTC(fullAudio)
		}
		text = t.mergedVocab.Apply(text, ctcHint)
	}
	return strings.TrimSpace(text)
}

// Close releases all recognizers.
func (t *Transcriber) Close() {
	if t.chunks != nil {
		t.chunks.finish()
		t.chunks = nil
	}
	if t.online != nil {
		sherpa.DeleteOnlineRecognizer(t.online)
		t.online = nil
	}
	t.offlineMu.Lock()
	if t.offline != nil {
		sherpa.DeleteOfflineRecognizer(t.offline)
		t.offline = nil
	}
	if t.ctc != nil {
		sherpa.DeleteOfflineRecognizer(t.ctc)
		t.ctc = nil
	}
	t.offlineMu.Unlock()
	if t.vad != nil {
		t.vad.Close()
		t.vad = nil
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