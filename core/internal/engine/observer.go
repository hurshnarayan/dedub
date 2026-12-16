package engine

import (
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// ResolvedConfig captures the actual runtime configuration and loaded model
// directories resolved by a Transcriber instance.
type ResolvedConfig struct {
	PackLanguage            string   `json:"packLanguage"`
	AllowedLanguages        []string `json:"allowedLanguages"`
	QualityMode             string   `json:"qualityMode"`
	ModelPolicy             string   `json:"modelPolicy"`
	Threads                 int      `json:"threads"`
	StripFillers            bool     `json:"stripFillers"`
	StreamingModel          string   `json:"streamingModel,omitempty"`
	WhisperModel            string   `json:"whisperModel,omitempty"`
	ParakeetModel           string   `json:"parakeetModel,omitempty"`
	Qwen3Model              string            `json:"qwen3Model,omitempty"`
	Qwen3HiModel            string            `json:"qwen3HiModel,omitempty"`
	Models                  map[string]string `json:"models,omitempty"`
	SileroVADLoaded         bool              `json:"sileroVadLoaded"`
	SileroThreshold         float64  `json:"sileroThreshold"`
	MaxOfflineSeconds       int      `json:"maxOfflineSeconds"`
	QwenMaxTotalLen         int      `json:"qwenMaxTotalLen"`
	QwenMaxNewTokens        int      `json:"qwenMaxNewTokens"`
	WhisperMaxContextTokens int      `json:"whisperMaxContextTokens"`
	LIDPrefixMaxSeconds     float64  `json:"lidPrefixMaxSeconds"`
}

// ModelCallMetric records a single native decoder or language-ID invocation
// during a benchmarked utterance.
type ModelCallMetric struct {
	Model          string  `json:"model"`
	Stage          string  `json:"stage"`
	Samples        int     `json:"samples"`
	LockWaitMS     float64 `json:"lockWaitMs"`
	DecodeMS       float64 `json:"decodeMs"`
	Tokens         int     `json:"tokens"`
	TruncationWarn bool    `json:"truncationWarning,omitempty"`
	Provisional    bool    `json:"provisional,omitempty"`
	DetectedLang   string  `json:"detectedLang,omitempty"`
}

// TraceEvent captures a privacy-safe execution milestone or native decoder call
// during a session when detailed tracing is enabled. Never stores spoken text.
type TraceEvent struct {
	Event             string  `json:"event"`
	TMS               float64 `json:"tMs"`
	Stage             string  `json:"stage,omitempty"`
	Model             string  `json:"model,omitempty"`
	RequestedLang     string  `json:"requestedLang,omitempty"`
	DetectedLang      string  `json:"detectedLang,omitempty"`
	ChunkIndex        int     `json:"chunkIndex,omitempty"`
	StartSample       int     `json:"startSample,omitempty"`
	EndSample         int     `json:"endSample,omitempty"`
	Samples           int     `json:"samples,omitempty"`
	DurationS         float64 `json:"durationS,omitempty"`
	LockWaitMS        float64 `json:"lockWaitMs,omitempty"`
	DecodeMS          float64 `json:"decodeMs,omitempty"`
	ElapsedMS         float64 `json:"elapsedMs,omitempty"`
	Tokens            int     `json:"tokens,omitempty"`
	DecoderLimit      int     `json:"decoderLimit,omitempty"`
	OutputRunes       int     `json:"outputRunes,omitempty"`
	TruncationWarning bool    `json:"truncationWarning,omitempty"`
	Provisional       bool    `json:"provisional,omitempty"`
	Accepted          *bool   `json:"accepted,omitempty"`
	Reason            string  `json:"reason,omitempty"`
}

// SessionMetrics captures optional per-utterance timing and model-usage
// breakdown when metrics instrumentation is enabled.
type SessionMetrics struct {
	AudioSamples         int               `json:"audioSamples"`
	VADTrimSamples       int               `json:"vadTrimSamples,omitempty"`
	ChunkDrainMS         float64           `json:"chunkDrainMs"`
	PreviewJoinMS        float64           `json:"previewJoinMs"`
	AssembleMS           float64           `json:"assembleMs"`
	PostProcessMS        float64           `json:"postProcessMs"`
	CleanupMode          string            `json:"cleanupMode,omitempty"`
	CleanupModel         string            `json:"cleanupModel,omitempty"`
	CleanupMS            float64           `json:"cleanupMs,omitempty"`
	ValidationMS         float64           `json:"validationMs,omitempty"`
	CleanupUsed          bool              `json:"cleanupUsed,omitempty"`
	CleanupFallback      bool              `json:"cleanupFallback,omitempty"`
	CleanupRejectReasons []string          `json:"cleanupRejectReasons,omitempty"`
	ChunkCount           int               `json:"chunkCount"`
	FallbackUsed         bool              `json:"fallbackUsed"`
	TruncationWarning    bool              `json:"truncationWarning,omitempty"`
	ModelSequence        []string          `json:"modelSequence,omitempty"`
	ModelCalls           []ModelCallMetric `json:"modelCalls,omitempty"`
	Traces               []TraceEvent      `json:"traces,omitempty"`
}

type metricsCollector struct {
	mu      sync.Mutex
	enabled bool
	trace   bool
	epoch   time.Time
	current SessionMetrics
}

func (m *metricsCollector) reset() {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.current = SessionMetrics{}
	m.epoch = time.Now()
	m.mu.Unlock()
}

func (m *metricsCollector) recordTrace(ev TraceEvent) {
	if m == nil {
		return
	}
	m.mu.Lock()
	if m.trace {
		if m.epoch.IsZero() {
			m.epoch = time.Now()
		}
		ev.TMS = float64(time.Since(m.epoch)) / float64(time.Millisecond)
		m.current.Traces = append(m.current.Traces, ev)
	}
	m.mu.Unlock()
}

func (m *metricsCollector) recordCall(call ModelCallMetric, ev *TraceEvent) {
	if m == nil {
		return
	}
	m.mu.Lock()
	if call.TruncationWarn && !call.Provisional {
		m.current.TruncationWarning = true
	}
	m.current.ModelCalls = append(m.current.ModelCalls, call)
	if !call.Provisional {
		m.current.ModelSequence = append(m.current.ModelSequence, call.Model)
	}
	if m.trace && ev != nil {
		if m.epoch.IsZero() {
			m.epoch = time.Now()
		}
		cp := *ev
		cp.TMS = float64(time.Since(m.epoch)) / float64(time.Millisecond)
		m.current.Traces = append(m.current.Traces, cp)
	}
	m.mu.Unlock()
}

func (m *metricsCollector) setStopTimings(samples int, chunkDrainMS, previewJoinMS, assembleMS, postProcessMS float64, chunkCount int, fellBack bool) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.current.AudioSamples = samples
	m.current.ChunkDrainMS = chunkDrainMS
	m.current.PreviewJoinMS = previewJoinMS
	m.current.AssembleMS = assembleMS
	m.current.PostProcessMS = postProcessMS
	m.current.ChunkCount = chunkCount
	m.current.FallbackUsed = fellBack
	m.mu.Unlock()
}

func (m *metricsCollector) setCleanupOutcome(mode string, res SmartCleanOutcome) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.current.CleanupMode = mode
	m.current.CleanupModel = res.Model
	m.current.CleanupMS = res.LatencyMS
	m.current.ValidationMS = res.ValidationMS
	m.current.CleanupUsed = res.Used
	m.current.CleanupFallback = res.Fallback
	m.current.CleanupRejectReasons = append([]string(nil), res.RejectReasons...)
	m.mu.Unlock()
}

func (m *metricsCollector) snapshot() SessionMetrics {
	if m == nil {
		return SessionMetrics{}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := m.current
	cp.CleanupRejectReasons = append([]string(nil), m.current.CleanupRejectReasons...)
	cp.ModelSequence = append([]string(nil), m.current.ModelSequence...)
	cp.ModelCalls = append([]ModelCallMetric(nil), m.current.ModelCalls...)
	cp.Traces = append([]TraceEvent(nil), m.current.Traces...)
	return cp
}

func inferTraceStage(provisional bool) string {
	if provisional {
		return "preview"
	}
	pcs := make([]uintptr, 12)
	n := runtime.Callers(2, pcs)
	frames := runtime.CallersFrames(pcs[:n])
	for {
		fr, more := frames.Next()
		fn := fr.Function
		switch {
		case strings.Contains(fn, "newChunkSession"):
			return "chunk"
		case strings.Contains(fn, "assembleChunked"), strings.Contains(fn, "decodeChunkTail"):
			return "assemble"
		case strings.Contains(fn, "newLiveSession"):
			return "preview"
		case strings.Contains(fn, "decodeWhole"):
			return "final"
		}
		if !more {
			break
		}
	}
	return "commit"
}

func boolPtr(v bool) *bool { return &v }

func msSince(start time.Time) float64 {
	return float64(time.Since(start)) / float64(time.Millisecond)
}

func modelLabelFromDir(dir string) string {
	if dir == "" {
		return ""
	}
	return filepath.Base(strings.TrimRight(dir, "/"))
}
