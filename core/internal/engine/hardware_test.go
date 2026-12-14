package engine

import (
	"os"
	"path/filepath"
	"testing"
)

func TestProfileForTiers(t *testing.T) {
	const gb = uint64(1024 * 1024 * 1024)

	high := ProfileFor(36*gb, 14, 10)
	if high.Tier != TierHigh || high.Threads != 5 || high.ModelProfile != "quality" {
		t.Fatalf("unexpected high profile: %+v", high)
	}

	med := ProfileFor(8*gb, 8, 4)
	if med.Tier != TierMedium || med.Threads != 4 || med.ModelProfile != "balanced" {
		t.Fatalf("unexpected medium profile: %+v", med)
	}

	low := ProfileFor(4*gb, 6, 2)
	if low.Tier != TierCompact || low.Threads != 2 || low.ModelProfile != "compact" {
		t.Fatalf("unexpected compact profile: %+v", low)
	}
}

func TestResolveWhisperDirRespectsModeAndTier(t *testing.T) {
	tmp := t.TempDir()
	for _, sub := range []string{"whisper", "whisper-turbo"} {
		dir := filepath.Join(tmp, sub)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		for _, f := range []string{"m-tokens.txt", "m-encoder.onnx", "m-decoder.onnx"} {
			if err := os.WriteFile(filepath.Join(dir, f), []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}

	high := HardwareProfile{Tier: TierHigh, Threads: 5}
	compact := HardwareProfile{Tier: TierCompact, Threads: 2}

	if got := ResolveWhisperDir(tmp, "auto", high); got != filepath.Join(tmp, "whisper-turbo") {
		t.Fatalf("high auto expected whisper-turbo, got %s", got)
	}
	if got := ResolveWhisperDir(tmp, "auto", compact); got != filepath.Join(tmp, "whisper") {
		t.Fatalf("compact auto expected whisper, got %s", got)
	}
	if got := ResolveWhisperDir(tmp, "compact", high); got != filepath.Join(tmp, "whisper") {
		t.Fatalf("compact mode expected whisper, got %s", got)
	}
	if got := ResolveWhisperDir(tmp, "quality", compact); got != filepath.Join(tmp, "whisper-turbo") {
		t.Fatalf("quality mode expected whisper-turbo, got %s", got)
	}
}

func TestResolveQwen3HiDirAndExternalDataCheck(t *testing.T) {
	const gb = uint64(1024 * 1024 * 1024)
	tmp := t.TempDir()
	q17 := filepath.Join(tmp, "qwen3-asr-1.7b")
	tok := filepath.Join(q17, "tokenizer")
	if err := os.MkdirAll(tok, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{
		filepath.Join(q17, "conv_frontend.onnx"),
		filepath.Join(q17, "encoder.int8.onnx"),
		filepath.Join(q17, "decoder.int8.onnx"),
		filepath.Join(tok, "vocab.json"),
	} {
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	high36 := HardwareProfile{TotalRAMBytes: 36 * gb, Tier: TierHigh, Threads: 5}
	high16 := HardwareProfile{TotalRAMBytes: 16 * gb, Tier: TierHigh, Threads: 4}

	// External-weight wrapper without .data file must NOT resolve.
	if got := ResolveQwen3HiDir(tmp, "auto", high36); got != "" {
		t.Fatalf("expected missing .data to block resolve, got %s", got)
	}
	if err := os.WriteFile(filepath.Join(q17, "decoder.int8.onnx.data"), []byte("weights"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := ResolveQwen3HiDir(tmp, "auto", high36); got != q17 {
		t.Fatalf("36GB auto expected 1.7B dir, got %s", got)
	}
	if got := ResolveQwen3HiDir(tmp, "auto", high16); got != "" {
		t.Fatalf("16GB auto expected empty 1.7B dir, got %s", got)
	}
	if got := ResolveQwen3HiDir(tmp, "quality", high16); got != q17 {
		t.Fatalf("explicit quality mode expected 1.7B dir, got %s", got)
	}
	if got := stripQwenASRPrefix("language Hindi<asr_text>आज मौसम अच्छा है"); got != "आज मौसम अच्छा है" {
		t.Fatalf("stripQwenASRPrefix failed: %q", got)
	}
}
