// dedub-core is the dedub brain: a JSON-lines server over stdio.
// Shells (SwiftUI today, gomobile later) spawn it and speak JSON.
//
// Protocol: hello→ready, start (optionally carrying sampleRate)→Begin,
// audio→partial, stop→final, ping→pong.
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"flag"
	"os"

	"dedub/core/internal/engine"
)

type msg struct {
	Type       string    `json:"type"`
	PCM        []float32 `json:"pcm,omitempty"`
	Text       string    `json:"text,omitempty"`
	SampleRate int       `json:"sampleRate,omitempty"`
}

func main() {
	modelsDir := flag.String("models", "models", "directory holding streaming/ and whisper/ model dirs")
	flag.Parse()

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
			if tr == nil {
				var err error
				tr, err = engine.New(*modelsDir)
				if err != nil {
					emit(msg{Type: "error", Text: err.Error()})
					continue
				}
				defer tr.Close()
			}
			emit(msg{Type: "ready"})
		case "start":
			if tr == nil {
				emit(msg{Type: "error", Text: "engine not loaded"})
				continue
			}
			if m.SampleRate > 0 {
				srcRate = m.SampleRate
			}
			lastPartial = ""
			tr.Begin()
		case "audio":
			if tr == nil {
				continue
			}
			text := tr.Feed(m.PCM, srcRate)
			if text != lastPartial {
				lastPartial = text
				emit(msg{Type: "partial", Text: text})
			}
		case "stop":
			if tr == nil {
				emit(msg{Type: "final", Text: ""})
				continue
			}
			lastPartial = ""
			emit(msg{Type: "final", Text: tr.Stop()})
		case "ping":
			emit(msg{Type: "pong"})
		default:
			emit(msg{Type: "error", Text: "unknown message type: " + m.Type})
		}
	}
}