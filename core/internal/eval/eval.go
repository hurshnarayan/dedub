// Package eval implements dedub's WER/CER evaluation harness and WAV fixture
// loader for language-pack quality gates (ARCHITECTURE.md §9).
package eval

import (
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"dedub/core/internal/packs"
)

// FixtureResult holds the score for one evaluated WAV fixture.
type FixtureResult struct {
	Audio    string
	Expected string
	Actual   string
	Edits    int
	RefWords int
	WER      float64
	CER      float64
}

// PackResult holds the aggregate evaluation gate outcome for one language pack.
type PackResult struct {
	Pack     *packs.Pack
	Fixtures []FixtureResult
	Skipped  int
	WER      float64
	CER      float64
	Passed   bool
}

// TranscribeFunc transcribes mono samples captured at sampleRate.
type TranscribeFunc func(samples []float32, sampleRate int) (string, error)

// NormalizeText lowercases and strips punctuation so WER compares spoken words
// rather than formatting differences.
func NormalizeText(s string) string {
	var b strings.Builder
	lastSpace := true
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			lastSpace = false
		} else if !lastSpace {
			b.WriteByte(' ')
			lastSpace = true
		}
	}
	return strings.TrimSpace(b.String())
}

// WER computes word error rate between reference and hypothesis strings.
func WER(ref, hyp string) (edits, refWords int, rate float64) {
	rw := strings.Fields(NormalizeText(ref))
	hw := strings.Fields(NormalizeText(hyp))
	refWords = len(rw)
	if refWords == 0 {
		if len(hw) == 0 {
			return 0, 0, 0
		}
		return len(hw), 0, 1
	}
	edits = levenshteinStrings(rw, hw)
	return edits, refWords, float64(edits) / float64(refWords)
}

// CER computes character error rate between normalized reference and hypothesis.
func CER(ref, hyp string) (edits, refRunes int, rate float64) {
	rr := []rune(NormalizeText(ref))
	hr := []rune(NormalizeText(hyp))
	refRunes = len(rr)
	if refRunes == 0 {
		if len(hr) == 0 {
			return 0, 0, 0
		}
		return len(hr), 0, 1
	}
	edits = levenshteinRunes(rr, hr)
	return edits, refRunes, float64(edits) / float64(refRunes)
}

// RunPack evaluates all available fixtures for p against p.WERThreshold.
// When strict is true, a missing fixture WAV returns an error instead of skipping.
func RunPack(p *packs.Pack, rootDir string, strict bool, fn TranscribeFunc) (*PackResult, error) {
	res := &PackResult{Pack: p}
	totalWordEdits, totalRefWords := 0, 0
	totalCharEdits, totalRefRunes := 0, 0

	for _, fix := range p.TestFixtures {
		audioPath := fix.Audio
		if !filepath.IsAbs(audioPath) {
			audioPath = filepath.Join(rootDir, audioPath)
		}
		if _, err := os.Stat(audioPath); err != nil {
			if strict {
				return nil, fmt.Errorf("pack %s: missing fixture %s", p.Language, audioPath)
			}
			res.Skipped++
			continue
		}
		expected, err := packs.ResolveExpected(rootDir, fix)
		if err != nil {
			return nil, fmt.Errorf("pack %s: fixture %s expected transcript: %w", p.Language, fix.Audio, err)
		}
		samples, rate, err := LoadWAV(audioPath)
		if err != nil {
			return nil, fmt.Errorf("pack %s: load %s: %w", p.Language, fix.Audio, err)
		}
		actual, err := fn(samples, rate)
		if err != nil {
			return nil, fmt.Errorf("pack %s: transcribe %s: %w", p.Language, fix.Audio, err)
		}

		wEdits, rWords, wer := WER(expected, actual)
		cEdits, rRunes, cer := CER(expected, actual)
		totalWordEdits += wEdits
		totalRefWords += rWords
		totalCharEdits += cEdits
		totalRefRunes += rRunes

		res.Fixtures = append(res.Fixtures, FixtureResult{
			Audio:    fix.Audio,
			Expected: expected,
			Actual:   actual,
			Edits:    wEdits,
			RefWords: rWords,
			WER:      wer,
			CER:      cer,
		})
	}

	if totalRefWords > 0 {
		res.WER = float64(totalWordEdits) / float64(totalRefWords)
	}
	if totalRefRunes > 0 {
		res.CER = float64(totalCharEdits) / float64(totalRefRunes)
	}
	if len(res.Fixtures) == 0 {
		if strict {
			return nil, fmt.Errorf("pack %s has no runnable fixtures", p.Language)
		}
		res.Passed = true
		return res, nil
	}
	res.Passed = res.WER <= p.WERThreshold
	return res, nil
}

// LoadWAV reads a PCM16 or IEEE-Float32 RIFF/WAV file and mixes channels to mono.
func LoadWAV(path string) ([]float32, int, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, 0, err
	}
	if len(raw) < 12 || string(raw[0:4]) != "RIFF" || string(raw[8:12]) != "WAVE" {
		return nil, 0, fmt.Errorf("not a RIFF/WAVE file")
	}

	var audioFmt uint16
	var channels uint16
	var sampleRate uint32
	var bitsPerSample uint16
	var data []byte

	pos := 12
	for pos+8 <= len(raw) {
		id := string(raw[pos : pos+4])
		size := int(binary.LittleEndian.Uint32(raw[pos+4 : pos+8]))
		pos += 8
		if size < 0 || pos+size > len(raw) {
			return nil, 0, fmt.Errorf("truncated chunk %q", id)
		}
		chunk := raw[pos : pos+size]
		switch id {
		case "fmt ":
			if len(chunk) < 16 {
				return nil, 0, fmt.Errorf("short fmt chunk")
			}
			audioFmt = binary.LittleEndian.Uint16(chunk[0:2])
			channels = binary.LittleEndian.Uint16(chunk[2:4])
			sampleRate = binary.LittleEndian.Uint32(chunk[4:8])
			bitsPerSample = binary.LittleEndian.Uint16(chunk[14:16])
		case "data":
			data = chunk
		}
		pos += size
		if size%2 == 1 && pos < len(raw) {
			pos++
		}
	}

	if sampleRate == 0 || channels == 0 || len(data) == 0 {
		return nil, 0, fmt.Errorf("missing fmt or data chunk")
	}
	ch := int(channels)

	switch {
	case audioFmt == 1 && bitsPerSample == 16:
		frameBytes := 2 * ch
		frames := len(data) / frameBytes
		out := make([]float32, frames)
		for i := 0; i < frames; i++ {
			var sum float32
			for c := 0; c < ch; c++ {
				off := i*frameBytes + c*2
				s := int16(binary.LittleEndian.Uint16(data[off : off+2]))
				sum += float32(s) / 32768.0
			}
			out[i] = sum / float32(ch)
		}
		return out, int(sampleRate), nil
	case audioFmt == 3 && bitsPerSample == 32:
		frameBytes := 4 * ch
		frames := len(data) / frameBytes
		out := make([]float32, frames)
		for i := 0; i < frames; i++ {
			var sum float32
			for c := 0; c < ch; c++ {
				off := i*frameBytes + c*4
				bits := binary.LittleEndian.Uint32(data[off : off+4])
				sum += math.Float32frombits(bits)
			}
			out[i] = sum / float32(ch)
		}
		return out, int(sampleRate), nil
	default:
		return nil, 0, fmt.Errorf("unsupported wav format %d (%d-bit)", audioFmt, bitsPerSample)
	}
}

func levenshteinStrings(a, b []string) int {
	prev := make([]int, len(b)+1)
	curr := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i, sa := range a {
		curr[0] = i + 1
		for j, sb := range b {
			cost := 1
			if sa == sb {
				cost = 0
			}
			m := curr[j] + 1
			if prev[j+1]+1 < m {
				m = prev[j+1] + 1
			}
			if prev[j]+cost < m {
				m = prev[j] + cost
			}
			curr[j+1] = m
		}
		prev, curr = curr, prev
	}
	return prev[len(b)]
}

func levenshteinRunes(a, b []rune) int {
	prev := make([]int, len(b)+1)
	curr := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i, ca := range a {
		curr[0] = i + 1
		for j, cb := range b {
			cost := 1
			if ca == cb {
				cost = 0
			}
			m := curr[j] + 1
			if prev[j+1]+1 < m {
				m = prev[j+1] + 1
			}
			if prev[j]+cost < m {
				m = prev[j] + cost
			}
			curr[j+1] = m
		}
		prev, curr = curr, prev
	}
	return prev[len(b)]
}
