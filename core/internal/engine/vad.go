package engine

import (
	"math"
	"os"
	"path/filepath"
	"sync"

	sherpa "github.com/k2-fsa/sherpa-onnx-go/v2/sherpa_onnx"
)

const (
	// FrameSamples is 20ms of 16 kHz mono audio used by adaptive frame scanning.
	FrameSamples = SampleRate / 50

	digitalSilencePeak = 1e-4

	speechMarginDB     = 12.0
	quietMarginDB      = 4.0
	minimumSpeechDB    = -55.0
	quietMinimumDB     = -70.0
	lowestFloorDB      = -90.0
	floorRiseDBPerFrame = 0.06

	sileroWindowSize             = 512
	sileroThreshold              = 0.34
	sileroMinSpeechSec           = 0.10
	sileroMinSilenceSec          = 0.35
	sileroMaxSpeechSec           = 30.0
	whisperStartMarginSamples    = SampleRate * 250 / 1000
	whisperEndMarginSamples      = SampleRate * 150 / 1000
)

// DigitalSilence reports whether every sample sits below ~-80 dBFS (a muted
// or disconnected microphone).
func DigitalSilence(samples []float32) bool {
	for _, s := range samples {
		if s >= digitalSilencePeak || s <= -digitalSilencePeak {
			return false
		}
	}
	return true
}

// NormalizeSpeech scales quiet microphone recordings (such as studio USB mics
// with high headroom) toward -6 dBFS peak (up to 12x gain) without amplifying
// dead-room silence, improving both VAD edge detection and ASR accuracy.
func NormalizeSpeech(samples []float32) []float32 {
	if len(samples) == 0 {
		return samples
	}
	var peak float32
	for _, s := range samples {
		a := s
		if a < 0 {
			a = -a
		}
		if a > peak {
			peak = a
		}
	}
	if peak < 0.002 || peak >= 0.35 {
		return samples
	}
	gain := float32(0.5) / peak
	if gain > 12.0 {
		gain = 12.0
	}
	out := make([]float32, len(samples))
	for i, s := range samples {
		v := s * gain
		if v > 1.0 {
			v = 1.0
		} else if v < -1.0 {
			v = -1.0
		}
		out[i] = v
	}
	return out
}

// FrameLevel summarizes whether one 20ms audio frame sits at the room noise
// floor or rises cleanly into speech.
type FrameLevel struct {
	Quiet  bool
	Speech bool
}

// SpeechFrames tracks a DC-removed adaptive room noise floor across consecutive
// 20ms frames. It falls quickly when noise drops and rises slowly (~3 dB/s) so
// inter-word pauses do not drag the floor up to speech volume.
type SpeechFrames struct {
	hasFloor bool
	floorDB  float64
}

// LevelDB returns DC-removed RMS energy in dBFS for a single audio frame.
func LevelDB(frame []float32) float64 {
	if len(frame) == 0 {
		return lowestFloorDB
	}
	var sum float64
	for _, s := range frame {
		sum += float64(s)
	}
	mean := sum / float64(len(frame))
	var energy float64
	for _, s := range frame {
		d := float64(s) - mean
		energy += d * d
	}
	energy /= float64(len(frame))
	if math.IsNaN(energy) || math.IsInf(energy, 0) {
		return 0
	}
	if energy < 1e-18 {
		energy = 1e-18
	}
	return 10.0 * math.Log10(energy)
}

// Classify updates the adaptive floor with frame (up to FrameSamples) and
// reports whether the frame is quiet or speech.
func (sf *SpeechFrames) Classify(frame []float32) FrameLevel {
	level := LevelDB(frame)
	floor := level
	if sf.hasFloor && level >= sf.floorDB {
		floor = sf.floorDB + floorRiseDBPerFrame
	} else if floor < lowestFloorDB {
		floor = lowestFloorDB
	}
	sf.hasFloor = true
	sf.floorDB = floor

	quietCap := floor
	if quietCap < lowestFloorDB {
		quietCap = lowestFloorDB
	}
	quietThreshold := quietCap + quietMarginDB
	if quietThreshold < quietMinimumDB {
		quietThreshold = quietMinimumDB
	}
	speechThreshold := floor + speechMarginDB
	if speechThreshold < minimumSpeechDB {
		speechThreshold = minimumSpeechDB
	}

	return FrameLevel{
		Quiet:  level <= quietThreshold,
		Speech: level > speechThreshold,
	}
}

// IsSpeech advances the classifier by one frame and reports speech activity.
func (sf *SpeechFrames) IsSpeech(frame []float32) bool {
	return sf.Classify(frame).Speech
}

// SpeechDetector wraps an optional Silero VAD model alongside deterministic
// digital-silence and adaptive-energy fallbacks.
type SpeechDetector struct {
	mu  sync.Mutex
	vad *sherpa.VoiceActivityDetector
}

func tryNewSpeechDetector(modelsDir string) *SpeechDetector {
	path := filepath.Join(modelsDir, "vad", "silero_vad.onnx")
	if info, err := os.Stat(path); err != nil || info.IsDir() {
		return &SpeechDetector{}
	}
	cfg := sherpa.VadModelConfig{
		SileroVad: sherpa.SileroVadModelConfig{
			Model:              path,
			Threshold:          sileroThreshold,
			MinSpeechDuration:  sileroMinSpeechSec,
			MinSilenceDuration: sileroMinSilenceSec,
			WindowSize:         sileroWindowSize,
			MaxSpeechDuration:  sileroMaxSpeechSec,
		},
		SampleRate: SampleRate,
		NumThreads: 1,
		Provider:   "cpu",
	}
	vad := sherpa.NewVoiceActivityDetector(&cfg, 30.0)
	return &SpeechDetector{vad: vad}
}

// Close frees native VAD resources if loaded.
func (d *SpeechDetector) Close() {
	if d == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.vad != nil {
		sherpa.DeleteVoiceActivityDetector(d.vad)
		d.vad = nil
	}
}

// HoldsNoSpeech reports whether samples are confirmed digital silence or
// rejected by Silero VAD when available.
func (d *SpeechDetector) HoldsNoSpeech(samples []float32) bool {
	if DigitalSilence(samples) {
		return true
	}
	if d != nil && d.hasSilero() {
		_, _, ok := d.sileroBounds(samples)
		return !ok
	}
	_, _, ok := energySpeechBounds(samples)
	return !ok
}

// TrimWhisperEdges trims leading and trailing near-silence before passing audio
// to Whisper so 30s internal window padding does not hallucinate words in room
// noise. It returns the audio slice to decode and whether speech was heard.
func (d *SpeechDetector) TrimWhisperEdges(samples []float32) ([]float32, bool) {
	if len(samples) == 0 || DigitalSilence(samples) {
		return nil, false
	}

	var (
		start int
		end   int
		heard bool
	)
	if d != nil && d.hasSilero() {
		start, end, heard = d.sileroBounds(samples)
	} else {
		start, end, heard = energySpeechBounds(samples)
	}
	if !heard {
		return samples, false
	}

	start -= whisperStartMarginSamples
	if start < 0 {
		start = 0
	}
	end += whisperEndMarginSamples
	if end > len(samples) {
		end = len(samples)
	}
	if start >= end {
		return samples, true
	}
	return samples[start:end], true
}

func (d *SpeechDetector) hasSilero() bool {
	if d == nil {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.vad != nil
}

func (d *SpeechDetector) sileroBounds(samples []float32) (int, int, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.vad == nil || len(samples) < sileroWindowSize {
		return 0, len(samples), len(samples) > 0
	}

	d.vad.Reset()
	d.vad.Clear()

	for offset := 0; offset+sileroWindowSize <= len(samples); offset += sileroWindowSize {
		d.vad.AcceptWaveform(samples[offset : offset+sileroWindowSize])
	}
	if rem := len(samples) % sileroWindowSize; rem > 0 {
		tail := make([]float32, sileroWindowSize)
		copy(tail, samples[len(samples)-rem:])
		d.vad.AcceptWaveform(tail)
	}
	d.vad.Flush()

	first := -1
	last := 0
	for !d.vad.IsEmpty() {
		seg := d.vad.Front()
		d.vad.Pop()
		if seg == nil {
			continue
		}
		segStart := int(seg.Start)
		segEnd := segStart + len(seg.Samples)
		if first < 0 || segStart < first {
			first = segStart
		}
		if segEnd > last {
			last = segEnd
		}
	}
	if first < 0 {
		return 0, 0, false
	}
	if first < 0 {
		first = 0
	}
	if last > len(samples) {
		last = len(samples)
	}
	if first >= last {
		return 0, 0, false
	}
	return first, last, true
}

// energySpeechBounds locates the first and last non-quiet frames above the
// noise floor as a lightweight fallback when Silero VAD is not installed.
func energySpeechBounds(samples []float32) (int, int, bool) {
	if len(samples) == 0 || DigitalSilence(samples) {
		return 0, 0, false
	}
	var scanner SpeechFrames
	// Prime floor with the quietest opening frames so immediate-onset WAVs
	// still calibrate a realistic floor.
	minOpeningDB := 0.0
	for i := 0; i+FrameSamples <= len(samples) && i < FrameSamples*5; i += FrameSamples {
		db := LevelDB(samples[i : i+FrameSamples])
		if i == 0 || db < minOpeningDB {
			minOpeningDB = db
		}
	}
	if minOpeningDB < minimumSpeechDB {
		scanner.hasFloor = true
		scanner.floorDB = minOpeningDB
	}

	first := -1
	last := 0
	for i := 0; i+FrameSamples <= len(samples); i += FrameSamples {
		frame := samples[i : i+FrameSamples]
		lvl := LevelDB(frame)
		cls := scanner.Classify(frame)
		// Treat sustained above-minimum-speech audio even without room pre-roll as audible.
		if cls.Speech || (lvl > minimumSpeechDB+12.0 && !cls.Quiet) {
			if first < 0 {
				first = i
			}
			last = i + FrameSamples
		}
	}
	if first < 0 {
		return 0, 0, false
	}
	return first, last, true
}
