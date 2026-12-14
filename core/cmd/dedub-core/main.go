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

	"dedub/core/internal/engine"
	"dedub/core/internal/packs"
	"dedub/core/internal/version"
)

type msg struct {
	Type       string                  `json:"type"`
	PCM        []float32               `json:"pcm,omitempty"`
	Text       string                  `json:"text,omitempty"`
	SampleRate int                     `json:"sampleRate,omitempty"`
	Words      []string                `json:"words,omitempty"`
	Languages  []string                `json:"languages,omitempty"`
	Language   string                  `json:"language,omitempty"`
	Lang       string                  `json:"lang,omitempty"`
	Mode       string                  `json:"mode,omitempty"`
	Model      string                  `json:"model,omitempty"`
	Hardware   *engine.HardwareProfile `json:"hardware,omitempty"`
	Version    string                  `json:"version,omitempty"`
	Enabled    *bool                   `json:"enabled,omitempty"`
}

func main() {
	modelsDir := flag.String("models", "models", "directory holding streaming/ and whisper/ model dirs")
	packsDir := flag.String("packs", "packs", "directory containing language pack manifests")
	defaultLang := flag.String("pack", "en", "initial language pack")
	policyMode := flag.String("model-policy", "", "print model eligibility for a quality mode and exit")
	showVersion := flag.Bool("version", false, "print version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Printf("dedub-core %s\n", version.Version)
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

	var tr *engine.Transcriber
	srcRate := engine.SampleRate
	lastPartial := ""
	lastPartialLang := ""
	activeLang := *defaultLang
	stripFillers := true
	modelQuality := "auto"
	var allowedLanguages []string
	var packWords []string
	var customWords []string

	emitReady := func() {
		hw := tr.Hardware()
		emit(msg{
			Type:     "ready",
			Language: activeLang,
			Model:    tr.ActiveModelName(),
			Hardware: &hw,
			Version:  version.Version,
		})
	}

	applyPack := func(lang string) error {
		p, err := packs.FindByLanguage(*packsDir, lang)
		if err != nil {
			packWords = nil
			activeLang = lang
			if tr != nil {
				if err := tr.SetLanguage(lang); err != nil {
					return err
				}
				tr.SetVocabulary(customWords)
			}
			return nil
		}
		activeLang = p.Language
		if p.BoostingDict != "" {
			dictPath := p.BoostingDict
			if !filepath.IsAbs(dictPath) {
				dictPath = filepath.Join(filepath.Dir(*packsDir), dictPath)
			}
			if words, err := packs.LoadDict(dictPath); err == nil {
				packWords = words
			} else {
				packWords = nil
			}
		} else {
			packWords = nil
		}
		if tr != nil {
			if err := tr.SetLanguage(p.Language); err != nil {
				return err
			}
			merged := append(append([]string(nil), packWords...), customWords...)
			tr.SetVocabulary(merged)
		}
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
			_ = applyPack(activeLang)
			if tr == nil {
				var err error
				if m.Mode != "" {
					modelQuality = m.Mode
				}
				tr, err = engine.NewWithQuality(*modelsDir, activeLang, modelQuality)
				if err != nil {
					emit(msg{Type: "error", Text: err.Error()})
					continue
				}
				defer tr.Close()
				tr.SetStripFillers(stripFillers)
				tr.SetAllowedLanguages(allowedLanguages)
				merged := append(append([]string(nil), packWords...), customWords...)
				tr.SetVocabulary(merged)
			}
			emitReady()
		case "fillers":
			if m.Enabled != nil {
				stripFillers = *m.Enabled
				if tr != nil {
					tr.SetStripFillers(stripFillers)
				}
			}
		case "allowed_languages":
			allowedLanguages = append([]string(nil), m.Languages...)
			if tr != nil {
				tr.SetAllowedLanguages(allowedLanguages)
			}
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
			emit(msg{Type: "final", Text: finalText, Lang: tr.LastDetectedLanguage()})
		case "ping":
			emit(msg{Type: "pong"})
		default:
			emit(msg{Type: "error", Text: "unknown message type: " + m.Type})
		}
	}
}
