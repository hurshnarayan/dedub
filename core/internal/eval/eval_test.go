package eval

import (
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"testing"
)

func TestWERAndCER(t *testing.T) {
	first := Compare("Yet these thoughts affected Hester Prynne.", "yet these thoughts affected hester prynne")
	if first.Normalized.WordEdits != 0 || first.Normalized.RefWords != 6 || first.Normalized.WER() != 0 {
		t.Fatalf("expected 0 normalized WER, got %+v", first)
	}

	second := Compare("one two three four", "one too three").Normalized
	if second.WordEdits != 2 || second.RefWords != 4 || second.WER() != 0.5 {
		t.Fatalf("unexpected normalized WER: %+v", second)
	}

	third := Compare("hello", "helo").Normalized
	if math.Abs(third.CER()-0.2) > 1e-6 {
		t.Fatalf("unexpected CER: %f", third.CER())
	}
}

func TestScoringPreservesMeaningfulUnicode(t *testing.T) {
	cases := []struct {
		name, reference, hypothesis string
		want                        EditCounts
	}{
		{"vowel substitution", "दिन", "दीन", EditCounts{1, 1, 1, 3}},
		{"nukta substitution", "क़ल", "कल", EditCounts{1, 1, 1, 3}},
		{"canonical nukta and Latin accent", "क़ल Café", "क़ल Cafe\u0301", EditCounts{0, 2, 0, 8}},
		{"virama", "क्ति", "कति", EditCounts{1, 1, 1, 4}},
		{"word insertion", "कल", "कल ही", EditCounts{1, 1, 3, 2}},
		{"word deletion", "कल ही", "कल", EditCounts{1, 2, 3, 5}},
		{"mixed punctuation and case", "API  कल।\n₹25.50", "api कल ₹25.50!", EditCounts{0, 3, 0, 13}},
		{"currency replacement", "₹25.50", "$25.50", EditCounts{1, 1, 1, 6}},
		{"decimal removal", "₹25.50", "₹2550", EditCounts{1, 1, 1, 6}},
		{"Romanization stays distinct", "mein", "main", EditCounts{1, 1, 1, 4}},
		{"empty reference", " ", "उम", EditCounts{1, 0, 2, 0}},
		{"empty hypothesis", "दिन", "", EditCounts{1, 1, 3, 3}},
		{"empty pair", "", "", EditCounts{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Compare(tc.reference, tc.hypothesis).Normalized; got != tc.want {
				t.Fatalf("counts = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestScoringMethodsRemainSeparate(t *testing.T) {
	vowels := Compare("दिन", "दीन")
	if vowels.Legacy.WER() != 0 || vowels.Legacy.CER() != 0 ||
		vowels.Normalized.WER() != 1 || vowels.Normalized.CER() != 1.0/3 {
		t.Fatalf("unexpected vowel scores: %+v", vowels)
	}
	formatting := Compare("API\tकल।", "api कल")
	if formatting.Strict != (EditCounts{2, 2, 4, 7}) ||
		formatting.Normalized.WER() != 0 || formatting.Normalized.CER() != 0 {
		t.Fatalf("unexpected strict and normalized scores: %+v", formatting)
	}
	empty := Compare("", "उम").Normalized
	if empty.WER() != 1 || empty.CER() != 1 {
		t.Fatalf("unexpected empty-reference convention: %+v", empty)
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
