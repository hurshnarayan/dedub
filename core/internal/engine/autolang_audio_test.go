package engine

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func loadTestWAVPCM16(t *testing.T, path string) ([]float32, int) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	if len(data) < 44 || string(data[0:4]) != "RIFF" || string(data[8:12]) != "WAVE" {
		t.Fatalf("invalid wav header: %s", path)
	}
	pos := 12
	var sampleRate int
	for pos+8 <= len(data) {
		chunkID := string(data[pos : pos+4])
		chunkLen := int(binary.LittleEndian.Uint32(data[pos+4 : pos+8]))
		bodyStart := pos + 8
		bodyEnd := bodyStart + chunkLen
		if bodyEnd > len(data) {
			t.Fatalf("truncated chunk %q in %s", chunkID, path)
		}
		if chunkID == "fmt " && chunkLen >= 16 {
			sampleRate = int(binary.LittleEndian.Uint32(data[bodyStart+4 : bodyStart+8]))
		} else if chunkID == "data" {
			n := chunkLen / 2
			samples := make([]float32, n)
			for i := 0; i < n; i++ {
				s := int16(binary.LittleEndian.Uint16(data[bodyStart+i*2 : bodyStart+i*2+2]))
				samples[i] = float32(s) / 32768.0
			}
			return samples, sampleRate
		}
		pos = bodyEnd
		if chunkLen%2 == 1 {
			pos++
		}
	}
	t.Fatalf("missing data chunk in %s", path)
	return nil, 0
}

func runAutoClip(tr *Transcriber, samples []float32, rate int) (string, string) {
	tr.Begin()
	step := rate / 20
	if step <= 0 {
		step = 800
	}
	for i := 0; i < len(samples); i += step {
		end := i + step
		if end > len(samples) {
			end = len(samples)
		}
		_ = tr.Feed(samples[i:end], rate)
	}
	text := tr.Stop()
	return text, tr.LastDetectedLanguage()
}

func TestAutoLanguageRealAudioEnVsHi(t *testing.T) {
	modelsDir := filepath.Clean(filepath.Join("..", "..", "..", "models"))
	if _, err := os.Stat(filepath.Join(modelsDir, "whisper-turbo")); err != nil {
		if _, err2 := os.Stat(filepath.Join(modelsDir, "whisper")); err2 != nil {
			t.Skip("models directory absent on disk; skipping live audio integration test")
		}
	}

	autoDir := filepath.Clean(filepath.Join("..", "..", "..", "tests", "auto"))
	wavs, err := filepath.Glob(filepath.Join(autoDir, "*.wav"))
	if err != nil || len(wavs) == 0 {
		t.Fatalf("missing tests/auto/*.wav fixtures: err=%v count=%d", err, len(wavs))
	}

	tr, err := NewWithLanguage(modelsDir, "auto")
	if err != nil {
		t.Fatalf("NewWithLanguage(auto): %v", err)
	}
	defer tr.Close()
	if err := tr.SetAllowedLanguages([]string{"en", "hi"}); err != nil {
		t.Fatal(err)
	}

	for _, wav := range wavs {
		base := strings.TrimSuffix(wav, ".wav")
		name := filepath.Base(base)
		expectedLangBytes, err := os.ReadFile(base + ".lang")
		if err != nil {
			t.Fatalf("read %s.lang: %v", name, err)
		}
		expectedLang := strings.TrimSpace(string(expectedLangBytes))
		expectedTextBytes, err := os.ReadFile(base + ".txt")
		if err != nil {
			t.Fatalf("read %s.txt: %v", name, err)
		}
		expectedText := strings.TrimSpace(string(expectedTextBytes))

		samples, rate := loadTestWAVPCM16(t, wav)
		gotText, gotLang := runAutoClip(tr, samples, rate)

		t.Run(name, func(t *testing.T) {
			if gotLang != expectedLang {
				t.Fatalf("%s: expected detected language %q, got %q (text=%q)", name, expectedLang, gotLang, gotText)
			}
			if expectedLang == "en" && containsDevanagari(gotText) {
				t.Fatalf("%s: English speech leaked Devanagari text %q", name, gotText)
			}
			if expectedLang == "hi" && (!containsDevanagari(gotText) || hasUnexpectedArabic(gotText, "hi")) {
				t.Fatalf("%s: Hindi speech expected clean Devanagari (no Arabic/Urdu), got %q", name, gotText)
			}
			if hasUnexpectedCyrillic(gotText, expectedLang) {
				t.Fatalf("%s: unexpected Cyrillic in %q", name, gotText)
			}
			if strings.TrimSpace(gotText) == "" {
				t.Fatalf("%s: empty transcription (expected %q)", name, expectedText)
			}
			t.Logf("%s: lang=%s text=%q (ref=%q)", name, gotLang, gotText, expectedText)
		})
	}

	// Regression: even after Hindi was just spoken and recorded as fallback,
	// subsequent Indian-English audio must cleanly detect English instead of staying stuck in Hindi.
	t.Run("recovers_from_prior_hindi_fallback_to_indian_english", func(t *testing.T) {
		tr.autoLang.Record("hi", false)
		for _, fx := range []string{"03_en_in_aman_quiet_noise.wav", "04_en_in_rishi_lambo_fast.wav"} {
			samples, rate := loadTestWAVPCM16(t, filepath.Join(autoDir, fx))
			gotText, gotLang := runAutoClip(tr, samples, rate)
			if gotLang != "en" || containsDevanagari(gotText) {
				t.Fatalf("%s after hi fallback: expected en Latin text, got lang=%q text=%q", fx, gotLang, gotText)
			}
		}
	})
}

func TestScriptMismatchHelpers(t *testing.T) {
	if !hasUnexpectedDevanagari("और दिर्फ", "en") {
		t.Fatal("expected Devanagari in en to trigger script mismatch")
	}
	if hasUnexpectedDevanagari("आज क्या है", "hi") {
		t.Fatal("Devanagari in hi must be valid")
	}
	if !hasOnlyLatinLetters("What is for dinner today?") {
		t.Fatal("expected ASCII sentence to pass hasOnlyLatinLetters")
	}
	if hasOnlyLatinLetters("आज खाने में क्या है") {
		t.Fatal("expected Devanagari sentence not to pass hasOnlyLatinLetters")
	}
}

func TestAutoLanguageCodeSwitchPreservesAllSpeech(t *testing.T) {
	modelsDir := filepath.Clean(filepath.Join("..", "..", "..", "models"))
	if _, err := os.Stat(filepath.Join(modelsDir, "qwen3-asr")); err != nil {
		t.Skip("qwen3-asr model absent on disk; skipping code-switch integration test")
	}
	robDir := filepath.Clean(filepath.Join("..", "..", "..", "tests", "robustness"))

	tr, err := NewWithLanguage(modelsDir, "auto")
	if err != nil {
		t.Fatalf("NewWithLanguage(auto): %v", err)
	}
	defer tr.Close()

	t.Run("FAIL-007_en_to_hi_switch", func(t *testing.T) {
		if err := tr.SetAllowedLanguages([]string{"en", "hi"}); err != nil {
			t.Fatal(err)
		}
		samples, rate := loadTestWAVPCM16(t, filepath.Join(robDir, "en_hi_code_switch_pair.wav"))
		gotText, gotLang := runAutoClip(tr, samples, rate)
		if gotLang != "hi" {
			t.Fatalf("expected detected lang hi, got %q (text=%q)", gotLang, gotText)
		}
		lower := strings.ToLower(gotText)
		if !strings.Contains(lower, "early nightfall") || !containsDevanagari(gotText) || !strings.Contains(gotText, "लेखा") {
			t.Fatalf("expected both English and Devanagari Hindi preserved, got %q", gotText)
		}
	})

	t.Run("FAIL-001_hinglish_opening_switch", func(t *testing.T) {
		if err := tr.SetAllowedLanguages([]string{"en", "hi", "hinglish"}); err != nil {
			t.Fatal(err)
		}
		samples, rate := loadTestWAVPCM16(t, filepath.Join(robDir, "hinglish_opening_switch_fail001.wav"))
		gotText, gotLang := runAutoClip(tr, samples, rate)
		if gotLang != "hinglish" {
			t.Fatalf("expected detected lang hinglish, got %q (text=%q)", gotLang, gotText)
		}
		lower := strings.ToLower(gotText)
		if !strings.Contains(lower, "dinner mein kya hai") || !strings.Contains(lower, "tum kaise ho") || !strings.Contains(lower, "lovely child") {
			t.Fatalf("expected opening Hinglish and trailing English preserved, got %q", gotText)
		}
	})

	t.Run("FAIL-008_intentional_spoken_repetitions", func(t *testing.T) {
		hinglishDir := filepath.Clean(filepath.Join("..", "..", "..", "tests", "hinglish"))
		clip, rate := loadTestWAVPCM16(t, filepath.Join(hinglishDir, "code-switch-01.wav"))
		const reps = 8
		repeated := make([]float32, 0, len(clip)*reps)
		for i := 0; i < reps; i++ {
			repeated = append(repeated, clip...)
		}
		if err := tr.SetLanguage("hinglish"); err != nil {
			t.Fatal(err)
		}
		gotText, _ := runAutoClip(tr, repeated, rate)
		count := strings.Count(strings.ToLower(gotText), "dinner mein kya hai")
		if count != reps {
			t.Fatalf("expected %d spoken repetitions preserved in Hinglish, got %d (%q)", reps, count, gotText)
		}
	})
}
