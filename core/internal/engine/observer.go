package engine

import (
	"path/filepath"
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
	Qwen3Model              string   `json:"qwen3Model,omitempty"`
	Qwen3HiModel            string   `json:"qwen3HiModel,omitempty"`
	SileroVADLoaded         bool     `json:"sileroVadLoaded"`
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

// SessionMetrics captures optional per-utterance timing and model-usage
// breakdown when metrics instrumentation is enabled.
type SessionMetrics struct {
	AudioSamples      int               `json:"audioSamples"`
	VADTrimSamples    int               `json:"vadTrimSamples,omitempty"`
	ChunkDrainMS      float64           `json:"chunkDrainMs"`
	PreviewJoinMS     float64           `json:"previewJoinMs"`
	AssembleMS        float64           `json:"assembleMs"`
	PostProcessMS     float64           `json:"postProcessMs"`
	ChunkCount        int               `json:"chunkCount"`
	FallbackUsed      bool              `json:"fallbackUsed"`
	TruncationWarning bool              `json:"truncationWarning,omitempty"`
	ModelSequence     []string          `json:"modelSequence,omitempty"`
	ModelCalls        []ModelCallMetric `json:"modelCalls,omitempty"`
}

type metricsCollector struct {
	mu      sync.Mutex
	enabled bool
	current SessionMetrics
}

func (m *metricsCollector) reset() {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.current = SessionMetrics{}
	m.mu.Unlock()
}

func (m *metricsCollector) recordCall(call ModelCallMetric) {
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

func (m *metricsCollector) snapshot() SessionMetrics {
	if m == nil {
		return SessionMetrics{}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := m.current
	cp.ModelSequence = append([]string(nil), m.current.ModelSequence...)
	cp.ModelCalls = append([]ModelCallMetric(nil), m.current.ModelCalls...)
	return cp
}

func msSince(start time.Time) float64 {
	return float64(time.Since(start)) / float64(time.Millisecond)
}

func modelLabelFromDir(dir string) string {
	if dir == "" {
		return ""
	}
	return filepath.Base(strings.TrimRight(dir, "/"))
}
