// dedub-core is the dedub brain: a JSON-lines server over stdio.
// Shells (SwiftUI today, gomobile later) spawn it and speak JSON.
//
// Protocol: hello→ready, start (optionally carrying sampleRate)→Begin,
// audio→partial, stop→final, cancel discards a recording, ping→pong.
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"syscall"

	"dedub/core/internal/engine"
	"dedub/core/internal/packs"
	"dedub/core/internal/version"
)

func resolveDiagnosticsFlag(requested bool) bool {
	return experimentalDiagnosticsBuild && requested
}

type runtimeStats struct {
	HeapAlloc   uint64  `json:"heapAlloc"`
	HeapInuse   uint64  `json:"heapInuse"`
	HeapSys     uint64  `json:"heapSys"`
	StackInuse  uint64  `json:"stackInuse"`
	NumGC       uint32  `json:"numGC"`
	Goroutines  int     `json:"goroutines"`
	UserCPUMS   float64 `json:"userCpuMs"`
	SysCPUMS    float64 `json:"sysCpuMs"`
	MaxRSSBytes int64   `json:"maxRssBytes"`
	MinFlt      int64   `json:"minFlt"`
	MajFlt      int64   `json:"majFlt"`
	Inblock     int64   `json:"inblock"`
	Oublock     int64   `json:"oublock"`
}

type msg struct {
	Type                  string                    `json:"type"`
	PCM                   []float32                 `json:"pcm,omitempty"`
	Text                  string                    `json:"text,omitempty"`
	RawText               string                    `json:"rawText,omitempty"`
	SampleRate            int                       `json:"sampleRate,omitempty"`
	Words                 []string                  `json:"words,omitempty"`
	Languages             []string                  `json:"languages,omitempty"`
	Language              string                    `json:"language,omitempty"`
	Lang                  string                    `json:"lang,omitempty"`
	Mode                  string                    `json:"mode,omitempty"`
	CleanupMode           string                    `json:"cleanupMode,omitempty"`
	Model                 string                    `json:"model,omitempty"`
	SmartCleanupAvailable *bool                     `json:"smartCleanupAvailable,omitempty"`
	SmartCleanupModel     string                    `json:"smartCleanupModel,omitempty"`
	Cleanup               *engine.SmartCleanOutcome `json:"cleanup,omitempty"`
	Hardware              *engine.HardwareProfile   `json:"hardware,omitempty"`
	Version               string                    `json:"version,omitempty"`
	Enabled               *bool                     `json:"enabled,omitempty"`
	MetricsFlag           *bool                     `json:"metrics,omitempty"`
	TraceFlag             *bool                     `json:"trace,omitempty"`
	DiagnosticsFlag       *bool                     `json:"diagnostics,omitempty"`
	Threads               *int                      `json:"threads,omitempty"`
	StripFillers          *bool                     `json:"stripFillers,omitempty"`
	StatsFlag             bool                      `json:"stats,omitempty"`
	Build                 *version.BuildInfo        `json:"build,omitempty"`
	Config                *engine.ResolvedConfig    `json:"config,omitempty"`
	Metrics               *engine.SessionMetrics    `json:"metricsData,omitempty"`
	Stats                 *runtimeStats             `json:"statsData,omitempty"`
}

func main() {
	modelsDir := flag.String("models", "models", "directory holding streaming/ and whisper/ model dirs")
	packsDir := flag.String("packs", "packs", "directory containing language pack manifests")
	defaultLang := flag.String("pack", "en", "initial language pack")
	policyMode := flag.String("model-policy", "", "print model eligibility for a quality mode and exit")
	showVersion := flag.Bool("version", false, "print version and exit")
	showBuildInfo := flag.Bool("build-info", false, "print JSON build provenance and exit")
	flag.Parse()

	if *showVersion {
		fmt.Printf("dedub-core %s\n", version.Version)
		return
	}
	if *showBuildInfo {
		_ = json.NewEncoder(os.Stdout).Encode(version.Info())
		return
	}
	if *policyMode != "" {
		fmt.Println(engine.DetectHardware().ModelPolicy(*policyMode))
		return
	}

	in := bufio.NewScanner(os.Stdin)
	in.Buffer(make([]byte, 0, 1<<20), 4<<20)
	out := bufio.NewWriter(os.Stdout)

	emit := func(m msg) {
		_ = json.NewEncoder(out).Encode(m)
		out.Flush()
	}

	buildPongMsg := func(withStats bool) msg {
		outMsg := msg{Type: "pong"}
		if withStats {
			var mem runtime.MemStats
			runtime.ReadMemStats(&mem)
			var ru syscall.Rusage
			_ = syscall.Getrusage(syscall.RUSAGE_SELF, &ru)
			maxRSS := int64(ru.Maxrss)
			if runtime.GOOS != "darwin" {
				maxRSS *= 1024
			}
			outMsg.Stats = &runtimeStats{
				HeapAlloc:   mem.HeapAlloc,
				HeapInuse:   mem.HeapInuse,
				HeapSys:     mem.HeapSys,
				StackInuse:  mem.StackInuse,
				NumGC:       mem.NumGC,
				Goroutines:  runtime.NumGoroutine(),
				UserCPUMS:   float64(ru.Utime.Sec)*1000.0 + float64(ru.Utime.Usec)/1000.0,
				SysCPUMS:    float64(ru.Stime.Sec)*1000.0 + float64(ru.Stime.Usec)/1000.0,
				MaxRSSBytes: maxRSS,
				MinFlt:      int64(ru.Minflt),
				MajFlt:      int64(ru.Majflt),
				Inblock:     int64(ru.Inblock),
				Oublock:     int64(ru.Oublock),
			}
		}
		return outMsg
	}

	var tr *engine.Transcriber
	srcRate := engine.SampleRate
	lastPartial := ""
	lastPartialLang := ""
	activeLang := *defaultLang
	stripFillers := true
	cleanupMode := engine.CleanupModeDeterministic
	metricsEnabled := false
	traceEnabled := false
	diagnosticsEnabled := false
	modelQuality := "auto"
	var allowedLanguages []string
	var packWords []string
	var customWords []string

	emitReady := func() {
		hw := tr.Hardware()
		smartAvail := tr.SmartCleanupAvailable()
		outMsg := msg{
			Type:                  "ready",
			Language:              activeLang,
			Model:                 tr.ActiveModelName(),
			CleanupMode:           tr.CleanupMode(),
			SmartCleanupAvailable: &smartAvail,
			SmartCleanupModel:     tr.SmartCleanupModel(),
			Hardware:              &hw,
			Version:               version.Version,
		}
		bi := version.Info()
		outMsg.Build = &bi
		if metricsEnabled {
			cfg := tr.ResolvedConfig()
			outMsg.Config = &cfg
		}
		emit(outMsg)
	}

	applyPack := func(lang string) error {
		p, err := packs.FindByLanguage(*packsDir, lang)
		var nextWords []string
		if err == nil {
			lang = p.Language
		if p.BoostingDict != "" {
			dictPath := p.BoostingDict
			if !filepath.IsAbs(dictPath) {
				dictPath = filepath.Join(filepath.Dir(*packsDir), dictPath)
			}
			if words, err := packs.LoadDict(dictPath); err == nil {
					nextWords = words
			}
			}
		}
		if tr != nil {
			if err := tr.SetLanguage(lang); err != nil {
				return err
			}
			merged := append(append([]string(nil), nextWords...), customWords...)
			tr.SetVocabulary(merged)
		}
		activeLang, packWords = lang, nextWords
		return nil
	}

	for in.Scan() {
		line := bytes.TrimSpace(in.Bytes())
		if len(line) == 0 {
			continue
		}
		var m msg
		if err := json.Unmarshal(line, &m); err != nil {
			emit(msg{Type: "error", Text: "bad json: " + err.Error()})
			continue
		}
		switch m.Type {
		case "hello":
			if err := applyPack(activeLang); err != nil {
				emit(msg{Type: "error", Text: err.Error()})
				continue
			}
			if m.TraceFlag != nil {
				traceEnabled = *m.TraceFlag
				if traceEnabled {
					metricsEnabled = true
				}
			}
			if m.MetricsFlag != nil {
				metricsEnabled = *m.MetricsFlag || traceEnabled
			}
			if m.DiagnosticsFlag != nil {
				diagnosticsEnabled = resolveDiagnosticsFlag(*m.DiagnosticsFlag)
			}
			if m.CleanupMode != "" {
				cleanupMode = engine.NormalizeCleanupMode(m.CleanupMode)
			}
			if tr == nil {
				var err error
				if m.Mode != "" {
					modelQuality = m.Mode
				}
				threadsOverride := 0
				if (metricsEnabled || traceEnabled) && m.Threads != nil && *m.Threads > 0 {
					threadsOverride = *m.Threads
				}
				if (metricsEnabled || traceEnabled) && m.StripFillers != nil {
					stripFillers = *m.StripFillers
				}
				tr, err = engine.NewWithQualityAndThreads(*modelsDir, activeLang, modelQuality, threadsOverride, allowedLanguages)
				if err != nil {
					emit(msg{Type: "error", Text: err.Error()})
					continue
				}
				defer tr.Close()
				tr.SetMetricsEnabled(metricsEnabled || traceEnabled || diagnosticsEnabled)
				tr.SetTraceEnabled(traceEnabled)
				tr.SetDiagnosticsEnabled(diagnosticsEnabled)
				tr.SetStripFillers(stripFillers)
				tr.SetCleanupMode(cleanupMode)
				merged := append(append([]string(nil), packWords...), customWords...)
				tr.SetVocabulary(merged)
			} else {
				if m.MetricsFlag != nil || m.TraceFlag != nil || m.DiagnosticsFlag != nil {
					tr.SetMetricsEnabled(metricsEnabled || traceEnabled || diagnosticsEnabled)
					tr.SetTraceEnabled(traceEnabled)
					tr.SetDiagnosticsEnabled(diagnosticsEnabled)
				}
				if m.CleanupMode != "" {
					tr.SetCleanupMode(cleanupMode)
				}
			}
			emitReady()
		case "fillers":
			if m.Enabled != nil {
				stripFillers = *m.Enabled
				if tr != nil {
					tr.SetStripFillers(stripFillers)
				}
			}
		case "cleanup_mode":
			nextMode := m.CleanupMode
			if nextMode == "" {
				nextMode = m.Mode
			}
			cleanupMode = engine.NormalizeCleanupMode(nextMode)
			if tr != nil {
				tr.SetCleanupMode(cleanupMode)
				emitReady()
			}
		case "diagnostics":
			if m.Enabled != nil {
				diagnosticsEnabled = resolveDiagnosticsFlag(*m.Enabled)
				if tr != nil {
					tr.SetDiagnosticsEnabled(diagnosticsEnabled)
					tr.SetMetricsEnabled(metricsEnabled || traceEnabled || diagnosticsEnabled)
				}
			}
		case "allowed_languages":
			if tr != nil {
				if err := tr.SetAllowedLanguages(m.Languages); err != nil {
					emit(msg{Type: "error", Text: err.Error()})
					continue
				}
			}
			allowedLanguages = append([]string(nil), m.Languages...)
		case "model_quality":
			if m.Mode != "" {
				modelQuality = m.Mode
				if tr != nil {
					if err := tr.SetModelQuality(modelQuality); err != nil {
						emit(msg{Type: "error", Text: err.Error()})
						continue
					}
					emitReady()
				}
			}
		case "pack":
			lang := m.Language
			if lang == "" {
				lang = m.Text
			}
			if err := applyPack(lang); err != nil {
				emit(msg{Type: "error", Text: err.Error()})
				continue
			}
			if tr != nil {
				emitReady()
			} else {
				emit(msg{Type: "ready", Language: activeLang, Version: version.Version})
			}
		case "vocab":
			customWords = append([]string(nil), m.Words...)
			if tr != nil {
				merged := append(append([]string(nil), packWords...), customWords...)
				tr.SetVocabulary(merged)
			}
		case "session_vocab":
			if tr != nil {
				tr.SetSessionVocabulary(m.Words)
			}
		case "start":
			if tr == nil {
				emit(msg{Type: "error", Text: "engine not loaded"})
				continue
			}
			if m.SampleRate > 0 {
				srcRate = m.SampleRate
			}
			lastPartial = ""
			lastPartialLang = ""
			tr.Begin()
			if len(m.Words) > 0 {
				tr.SetSessionVocabulary(m.Words)
			}
		case "audio":
			if tr == nil {
				continue
			}
			text := tr.Feed(m.PCM, srcRate)
			lang := tr.LastDetectedLanguage()
			if text != lastPartial || lang != lastPartialLang {
				lastPartial = text
				lastPartialLang = lang
				emit(msg{Type: "partial", Text: text, Lang: lang})
			}
		case "cancel":
			if tr != nil {
				tr.Cancel()
			}
			lastPartial = ""
			lastPartialLang = ""
		case "stop":
			if tr == nil {
				emit(msg{Type: "final", Text: ""})
				continue
			}
			lastPartial = ""
			lastPartialLang = ""
			finalText := tr.Stop()
			outMsg := msg{
				Type:        "final",
				Text:        finalText,
				Lang:        tr.LastDetectedLanguage(),
				CleanupMode: tr.CleanupMode(),
			}
			if rawText, cleanOut, ok := tr.LastCleanupOutcome(); ok {
				meta := cleanOut
				meta.Text = ""
				if !diagnosticsEnabled {
					meta.GeneratedText = ""
					meta.DeterministicText = ""
				} else {
					outMsg.RawText = rawText
				}
				if cleanOut.Used || diagnosticsEnabled || tr.CleanupMode() != engine.CleanupModeDeterministic {
					outMsg.Cleanup = &meta
				}
			}
			if metricsEnabled || diagnosticsEnabled {
				if sm, raw, ok := tr.LastMetrics(); ok {
					outMsg.RawText = raw
					outMsg.Metrics = &sm
				}
			}
			emit(outMsg)
		case "ping":
			outMsg := buildPongMsg(m.StatsFlag)
			emit(outMsg)
		case "idle_unload":
			if tr != nil {
				tr.UnloadIdle(m.Mode == "deep")
			}
			emit(buildPongMsg(m.StatsFlag))
		default:
			emit(msg{Type: "error", Text: "unknown message type: " + m.Type})
		}
	}
}
