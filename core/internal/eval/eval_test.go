package eval

import (
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"testing"
)

func TestWERAndCER(t *testing.T) {
	edits, total, wer := WER("Yet these thoughts affected Hester Prynne.", "yet these thoughts affected hester prynne")
	if edits != 0 || total != 6 || wer != 0 {
		t.Fatalf("expected 0 WER, got edits=%d total=%d wer=%f", edits, total, wer)
	}

	edits, total, wer = WER("one two three four", "one too three")
	if edits != 2 || total != 4 || math.Abs(wer-0.5) > 1e-6 {
		t.Fatalf("unexpected WER: edits=%d total=%d wer=%f", edits, total, wer)
	}

	_, _, cer := CER("hello", "helo")
	if math.Abs(cer-0.2) > 1e-6 {
		t.Fatalf("unexpected CER: %f", cer)
	}
}

func TestLoadWAVPCM16(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "tone.wav")

	// Minimal 16kHz mono PCM16 WAV with 4 samples.
	samples := []int16{0, 16384, -16384, 32767}
	dataBytes := len(samples) * 2
	buf := make([]byte, 44+dataBytes)
	copy(buf[0:4], "RIFF")
	binary.LittleEndian.PutUint32(buf[4:8], uint32(36+dataBytes))
	copy(buf[8:12], "WAVE")
	copy(buf[12:16], "fmt ")
	binary.LittleEndian.PutUint32(buf[16:20], 16)
	binary.LittleEndian.PutUint16(buf[20:22], 1)
	binary.LittleEndian.PutUint16(buf[22:24], 1)
	binary.LittleEndian.PutUint32(buf[24:28], 16000)
	binary.LittleEndian.PutUint32(buf[28:32], 32000)
	binary.LittleEndian.PutUint16(buf[32:34], 2)
	binary.LittleEndian.PutUint16(buf[34:36], 16)
	copy(buf[36:40], "data")
	binary.LittleEndian.PutUint32(buf[40:44], uint32(dataBytes))
	for i, s := range samples {
		binary.LittleEndian.PutUint16(buf[44+i*2:46+i*2], uint16(s))
	}
	if err := os.WriteFile(path, buf, 0644); err != nil {
		t.Fatal(err)
	}

	got, rate, err := LoadWAV(path)
	if err != nil {
		t.Fatal(err)
	}
	if rate != 16000 || len(got) != 4 {
		t.Fatalf("unexpected wav header: rate=%d len=%d", rate, len(got))
	}
	if math.Abs(float64(got[1])-0.5) > 1e-4 {
		t.Fatalf("expected ~0.5 at sample 1, got %f", got[1])
	}
}
