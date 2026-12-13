// dedub-core is the dedub brain: a JSON-lines server over stdio.
// Shells (SwiftUI today, gomobile later) spawn it and speak JSON.
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
)

type msg struct {
	Type string    `json:"type"`
	PCM  []float32 `json:"pcm,omitempty"`
	Text string    `json:"text,omitempty"`
}

func main() {
	in := bufio.NewScanner(os.Stdin)
	in.Buffer(make([]byte, 0, 1<<20), 4<<20)
	out := bufio.NewWriter(os.Stdout)

	emit := func(m msg) {
		_ = json.NewEncoder(out).Encode(m)
		out.Flush()
	}

	var samples, chunks int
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
			emit(msg{Type: "ready"})
		case "start":
			samples, chunks = 0, 0
		case "audio":
			chunks++
			samples += len(m.PCM)
		case "stop":
			emit(msg{Type: "final", Text: fmt.Sprintf("stub transcript — %d samples in %d chunks. Real engine (sherpa-onnx) lands next.", samples, chunks)})
		case "ping":
			emit(msg{Type: "pong"})
		default:
			emit(msg{Type: "error", Text: "unknown message type: " + m.Type})
		}
	}
}