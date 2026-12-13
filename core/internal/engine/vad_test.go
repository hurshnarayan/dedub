package engine

import (
	"math"
	"testing"
)

func synthTone(samples int, amp float32) []float32 {
	out := make([]float32, samples)
	for i := range out {
		out[i] = amp * float32(math.Sin(2*math.Pi*440*float64(i)/SampleRate))
	}
	return out
}

func TestDigitalSilenceAndEdgeTrim(t *testing.T) {
	silent := make([]float32, SampleRate*2)
	if !DigitalSilence(silent) {
		t.Fatal("expected zero buffer to be digital silence")
	}

	det := &SpeechDetector{}
	if !det.HoldsNoSpeech(silent) {
		t.Fatal("expected detector to flag digital silence as no speech")
	}

	// Build 1.5s leading silence + 1s tone + 1.5s trailing silence.
	clip := make([]float32, SampleRate*4)
	tone := synthTone(SampleRate, 0.2)
	copy(clip[SampleRate*3/2:], tone)

	trimmed, heard := det.TrimWhisperEdges(clip)
	if !heard {
		t.Fatal("expected audible tone span to count as heard speech")
	}
	if len(trimmed) >= len(clip) {
		t.Fatalf("expected edges trimmed below %d, got %d", len(clip), len(trimmed))
	}
	// Tone spans 1.0s + 2*350ms edge margins ~= 1.7s -> comfortably < 2.2s.
	if len(trimmed) > SampleRate*22/10 {
		t.Fatalf("trimmed length %d larger than expected speech + margins", len(trimmed))
	}
}
